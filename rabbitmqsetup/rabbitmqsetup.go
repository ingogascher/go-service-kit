// Package rabbitmqsetup builds the RabbitMQ topology of a stack from the event registry of the contract repository
// (schemas/event-registry.yaml): per event and consumer a durable queue, a wait queue per retry and its dead-letter
// queue; per service of the registry its own user without administrator rights that may publish only its events and
// read only its queues. It runs once at the start of the stack (command rabbitmq-setup), before the services that send or
// receive events.
package rabbitmqsetup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/ingogascher/go-service-kit/messaging"
	"github.com/ingogascher/go-service-kit/observability"
)

// Registry is the event registry: per event name its publisher and its consumers.
type Registry struct {
	Events map[string]Entry `yaml:"events"`
}

// Entry is one event of the registry.
type Entry struct {
	Publisher string   `yaml:"publisher"`
	Consumers []string `yaml:"consumers"`
}

// ParseRegistry reads a registry (YAML). The gate of the contract repository checks its content; here only what the
// setup cannot do without is checked: each event has one publisher.
func ParseRegistry(data []byte) (Registry, error) {
	var reg Registry
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&reg); err != nil && !errors.Is(err, io.EOF) {
		return Registry{}, fmt.Errorf("event registry: %w", err)
	}
	for name, e := range reg.Events {
		if e.Publisher == "" {
			return Registry{}, fmt.Errorf("event registry: %s has no publisher", name)
		}
	}
	return reg, nil
}

// LoadRegistry reads the registry file.
func LoadRegistry(path string) (Registry, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: the path is the configuration of the setup
	if err != nil {
		return Registry{}, fmt.Errorf("event registry: %w", err)
	}
	return ParseRegistry(data)
}

// Services are the services the registry names (publishers and consumers), sorted.
func (r Registry) Services() []string {
	seen := map[string]bool{}
	for _, e := range r.Events {
		seen[e.Publisher] = true
		for _, c := range e.Consumers {
			seen[c] = true
		}
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// events are the event names, sorted.
func (r Registry) events() []string {
	out := make([]string, 0, len(r.Events))
	for name := range r.Events {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// PasswordVariable is the variable of the project environment with the RabbitMQ password of a service:
// <SERVICE>_RABBITMQ_PASSWORD (upper case, - becomes _).
func PasswordVariable(service string) string {
	return strings.ReplaceAll(strings.ToUpper(service), "-", "_") + "_RABBITMQ_PASSWORD"
}

// Config is how the setup reaches RabbitMQ and what it knows about the stack.
type Config struct {
	// ManagementURL is the HTTP API of RabbitMQ, e.g. http://rabbitmq:15672.
	ManagementURL string
	// AdminUser and AdminPassword are the administrator (RABBITMQ_DEFAULT_USER, RABBITMQ_DEFAULT_PASS).
	AdminUser     string
	AdminPassword string
	// Passwords are the passwords of the services by name.
	Passwords map[string]string
	// StackServices are the services the stack has; a service of the registry outside it is named in the log.
	StackServices []string
	Logger        *slog.Logger
}

// Apply brings exchanges, queues, bindings, users and rights to the state of the registry. Queues of consumers the
// registry no longer names stay with their content and are named in the log; users of services it no longer names are
// deleted. Every missing password is reported before anything changes.
func Apply(ctx context.Context, cfg Config, reg Registry) error {
	if err := checkServices(cfg, reg); err != nil {
		return err
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	api := &managementAPI{base: strings.TrimSuffix(cfg.ManagementURL, "/"), user: cfg.AdminUser, password: cfg.AdminPassword}
	for _, exchange := range []string{messaging.EventsExchange, messaging.RetryExchange} {
		if err := api.put(ctx, "/api/exchanges/%2F/"+escape(exchange), map[string]any{"type": "topic", "durable": true}); err != nil {
			return err
		}
	}
	wanted := map[string]bool{}
	for _, event := range reg.events() {
		for _, consumer := range reg.Events[event].Consumers {
			if err := declareConsumer(ctx, api, consumer, event); err != nil {
				return err
			}
			for _, q := range consumerQueues(consumer, event) {
				wanted[q] = true
			}
		}
	}
	if err := unbindStale(ctx, api, logger, wanted); err != nil {
		return err
	}
	for _, service := range reg.Services() {
		if err := grant(ctx, api, service, cfg.Passwords[service], reg); err != nil {
			return err
		}
		if !slices.Contains(cfg.StackServices, service) {
			logger.WarnContext(ctx, "the registry names a service this stack does not have; its user and queues are ready",
				"event.name", "rabbitmq.setup.service_not_in_stack", "service", service)
		}
	}
	if err := removeStaleUsers(ctx, api, logger, reg); err != nil {
		return err
	}
	logger.InfoContext(ctx, "RabbitMQ set up from the event registry", "event.name", "rabbitmq.setup.done",
		"events", len(reg.Events), "services", len(reg.Services()))
	return nil
}

// checkServices finds every missing password and a service named like the administrator.
func checkServices(cfg Config, reg Registry) error {
	var missing []string
	for _, service := range reg.Services() {
		if service == cfg.AdminUser {
			return fmt.Errorf("event registry: service %s has the name of the administrator (RABBITMQ_DEFAULT_USER)", service)
		}
		if cfg.Passwords[service] == "" {
			missing = append(missing, PasswordVariable(service))
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing RabbitMQ password of a service in the registry: %s", strings.Join(missing, ", "))
	}
	return nil
}

// declareConsumer declares the queue of the consumer for the event, a wait queue per retry and its dead-letter queue,
// and binds the queue to the event and each wait queue to its retry key.
func declareConsumer(ctx context.Context, api *managementAPI, consumer, event string) error {
	queue := messaging.QueueName(consumer, event)
	dlq := messaging.DeadLetterQueueName(consumer, event)
	plan := messaging.DefaultRetryPlan()
	if err := api.put(ctx, "/api/queues/%2F/"+escape(dlq), queueSettings(map[string]any{"x-queue-type": "quorum"})); err != nil {
		return err
	}
	if err := api.put(ctx, "/api/queues/%2F/"+escape(queue),
		queueSettings(deadLettering(dlq, map[string]any{"x-delivery-limit": plan.Attempts - 1}))); err != nil {
		return err
	}
	if err := api.post(ctx, "/api/bindings/%2F/e/"+escape(messaging.EventsExchange)+"/q/"+escape(queue), map[string]any{"routing_key": event}); err != nil {
		return err
	}
	// One wait queue per attempt with the wait of the plan as its message TTL (an upper bound: a consumer may set a
	// shorter expiration per message). RabbitMQ expires messages only at the head of a queue; with equal waits in a
	// queue no short wait lies behind a long one.
	for _, attempt := range retries(plan) {
		wait := messaging.WaitQueueName(consumer, event, attempt)
		ttl := map[string]any{"x-message-ttl": plan.Delay(attempt).Milliseconds()}
		if err := api.put(ctx, "/api/queues/%2F/"+escape(wait), queueSettings(deadLettering(queue, ttl))); err != nil {
			return err
		}
		if err := api.post(ctx, "/api/bindings/%2F/e/"+escape(messaging.RetryExchange)+"/q/"+escape(wait), map[string]any{"routing_key": wait}); err != nil {
			return err
		}
	}
	return nil
}

// retries are the attempts after the first one (2 … Attempts) — one wait queue each.
func retries(plan messaging.RetryPlan) []int {
	out := make([]int, 0, plan.Attempts-1)
	for attempt := 2; attempt <= plan.Attempts; attempt++ {
		out = append(out, attempt)
	}
	return out
}

// queueSettings is the body that declares a durable queue with the arguments.
func queueSettings(args map[string]any) map[string]any {
	return map[string]any{"durable": true, "arguments": args}
}

// consumerQueues are the queues of the consumer for the event: its queue, its wait queues and its dead-letter queue.
func consumerQueues(consumer, event string) []string {
	out := []string{messaging.QueueName(consumer, event), messaging.DeadLetterQueueName(consumer, event)}
	for _, attempt := range retries(messaging.DefaultRetryPlan()) {
		out = append(out, messaging.WaitQueueName(consumer, event, attempt))
	}
	return out
}

// deadLettering are the arguments of a quorum queue whose dead letters go at least once to the target queue.
func deadLettering(target string, extra map[string]any) map[string]any {
	args := map[string]any{
		"x-queue-type":              "quorum",
		"x-dead-letter-exchange":    "",
		"x-dead-letter-routing-key": target,
		"x-dead-letter-strategy":    "at-least-once",
		"x-overflow":                "reject-publish",
	}
	for k, v := range extra {
		args[k] = v
	}
	return args
}

// unbindStale removes the bindings of the events exchange the registry no longer names (no new events reach those
// queues) and names every queue of a consumer the setup no longer uses — of a consumer the registry no longer has, or
// the one shared wait queue <queue>.wait of earlier versions; the queues stay with their content.
func unbindStale(ctx context.Context, api *managementAPI, logger *slog.Logger, wanted map[string]bool) error {
	var bindings []struct {
		Destination     string `json:"destination"`
		DestinationType string `json:"destination_type"`
		PropertiesKey   string `json:"properties_key"`
	}
	if err := api.get(ctx, "/api/exchanges/%2F/"+escape(messaging.EventsExchange)+"/bindings/source", &bindings); err != nil {
		return err
	}
	for _, b := range bindings {
		if b.DestinationType != "queue" || wanted[b.Destination] {
			continue
		}
		if err := api.delete(ctx, "/api/bindings/%2F/e/"+escape(messaging.EventsExchange)+"/q/"+escape(b.Destination)+"/"+escape(b.PropertiesKey)); err != nil {
			return err
		}
	}
	var queues []struct {
		Name      string         `json:"name"`
		Messages  int            `json:"messages"`
		Arguments map[string]any `json:"arguments"`
	}
	if err := api.get(ctx, "/api/queues/%2F?columns=name,messages,arguments", &queues); err != nil {
		return err
	}
	for _, q := range queues {
		key, _ := q.Arguments["x-dead-letter-routing-key"].(string)
		ours := consumerQueueSuffix.MatchString(q.Name) || key == q.Name+".dlq"
		if ours && !wanted[q.Name] {
			logger.WarnContext(ctx, "queue the setup no longer uses (consumer not in the registry, or an old wait queue); kept with its content — delete it by hand once it is empty (docs/web-microservices.md, Events zwischen Services)",
				"event.name", "rabbitmq.setup.queue_not_in_registry", "messaging.destination.name", q.Name, "messages", q.Messages)
		}
	}
	return nil
}

// consumerQueueSuffix matches the dead-letter and wait queues of a consumer (also <queue>.wait of earlier versions).
var consumerQueueSuffix = regexp.MustCompile(`\.(dlq|wait(\.[0-9]+)?)$`)

// grant creates or updates the user of the service and gives it exactly the rights of the registry.
func grant(ctx context.Context, api *managementAPI, service, password string, reg Registry) error {
	var publishes, reads, waits []string
	for _, event := range reg.events() {
		e := reg.Events[event]
		if e.Publisher == service {
			publishes = append(publishes, event)
		}
		if slices.Contains(e.Consumers, service) {
			reads = append(reads, messaging.QueueName(service, event))
			for _, attempt := range retries(messaging.DefaultRetryPlan()) {
				waits = append(waits, messaging.WaitQueueName(service, event, attempt))
			}
		}
	}
	user := "/api/users/" + escape(service)
	if err := api.put(ctx, user, map[string]any{"password": password, "tags": managedTag}); err != nil {
		return err
	}
	if err := api.put(ctx, "/api/permissions/%2F/"+escape(service), map[string]any{
		"configure": "^$",
		"write":     anyOf([]string{messaging.EventsExchange, messaging.RetryExchange}),
		"read":      anyOf(reads),
	}); err != nil {
		return err
	}
	for exchange, keys := range map[string][]string{messaging.EventsExchange: publishes, messaging.RetryExchange: waits} {
		if err := api.put(ctx, "/api/topic-permissions/%2F/"+escape(service), map[string]any{
			"exchange": exchange, "write": anyOf(keys), "read": "^$",
		}); err != nil {
			return err
		}
	}
	return nil
}

// managedTag marks the users this setup creates (no rights in RabbitMQ itself): only they are removed when the registry
// no longer names their service — the administrator and users made by hand stay.
const managedTag = "event-registry"

// removeStaleUsers deletes the users of services the registry no longer names: they lose every right at once, RabbitMQ
// closes their connections.
func removeStaleUsers(ctx context.Context, api *managementAPI, logger *slog.Logger, reg Registry) error {
	var users []struct {
		Name string `json:"name"`
		Tags any    `json:"tags"` // a list since RabbitMQ 3.9, a comma-separated text before
	}
	if err := api.get(ctx, "/api/users", &users); err != nil {
		return err
	}
	services := reg.Services()
	for _, u := range users {
		if !hasTag(u.Tags, managedTag) || slices.Contains(services, u.Name) {
			continue
		}
		if err := api.delete(ctx, "/api/users/"+escape(u.Name)); err != nil {
			return err
		}
		logger.WarnContext(ctx, "user of a service the registry no longer names; deleted",
			"event.name", "rabbitmq.setup.user_removed", "service", u.Name)
	}
	return nil
}

func hasTag(tags any, tag string) bool {
	switch t := tags.(type) {
	case string:
		return slices.Contains(strings.Split(t, ","), tag)
	case []any:
		return slices.Contains(t, any(tag))
	}
	return false
}

// anyOf is a regular expression that matches exactly the names ("^$", matching nothing, for none).
func anyOf(names []string) string {
	if len(names) == 0 {
		return "^$"
	}
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = regexp.QuoteMeta(n)
	}
	return "^(" + strings.Join(quoted, "|") + ")$"
}

// DefaultTimeout is how long Run waits for the HTTP API of RabbitMQ (RABBITMQ_SETUP_TIMEOUT).
const DefaultTimeout = 60 * time.Second

// Run is the command: registry from EVENT_REGISTRY, broker from RABBITMQ_MANAGEMENT_URL with RABBITMQ_DEFAULT_USER
// and RABBITMQ_DEFAULT_PASS, the services of the stack from RABBITMQ_STACK_SERVICES, a password per service of the
// registry from its PasswordVariable; log after the log contract on out.
func Run(ctx context.Context, getenv func(string) string, out io.Writer) error {
	service, err := observability.ServiceFromEnv(getenv)
	if err != nil {
		return err
	}
	logger := observability.NewLogger(out, service)
	if err := run(ctx, getenv, logger); err != nil {
		observability.Error(ctx, logger, "RabbitMQ not set up", err, "event.name", "rabbitmq.setup.failed")
		return err
	}
	return nil
}

func run(ctx context.Context, getenv func(string) string, logger *slog.Logger) error {
	path := getenv("EVENT_REGISTRY")
	if path == "" {
		path = "/registry/event-registry.yaml"
	}
	reg, err := LoadRegistry(path)
	if err != nil {
		return err
	}
	cfg := Config{
		ManagementURL: getenv("RABBITMQ_MANAGEMENT_URL"), AdminUser: getenv("RABBITMQ_DEFAULT_USER"),
		AdminPassword: getenv("RABBITMQ_DEFAULT_PASS"), Passwords: map[string]string{},
		StackServices: strings.Fields(getenv("RABBITMQ_STACK_SERVICES")), Logger: logger,
	}
	if cfg.ManagementURL == "" {
		cfg.ManagementURL = "http://rabbitmq:15672"
	}
	if cfg.AdminUser == "" || cfg.AdminPassword == "" {
		return errors.New("missing setting: RABBITMQ_DEFAULT_USER and RABBITMQ_DEFAULT_PASS (the administrator)")
	}
	for _, s := range reg.Services() {
		cfg.Passwords[s] = getenv(PasswordVariable(s))
	}
	if err := checkServices(cfg, reg); err != nil {
		return err
	}
	timeout := DefaultTimeout
	if v := getenv("RABBITMQ_SETUP_TIMEOUT"); v != "" {
		if timeout, err = time.ParseDuration(v); err != nil {
			return fmt.Errorf("RABBITMQ_SETUP_TIMEOUT: %w", err)
		}
	}
	api := &managementAPI{base: strings.TrimSuffix(cfg.ManagementURL, "/"), user: cfg.AdminUser, password: cfg.AdminPassword}
	if err := api.await(ctx, timeout); err != nil {
		return err
	}
	return Apply(ctx, cfg, reg)
}
