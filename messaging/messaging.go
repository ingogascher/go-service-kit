// Package messaging lets a Go service publish and receive events over RabbitMQ: at least once, with the trace
// and the user who caused the event in the message headers, bounded unacknowledged deliveries, retries with growing
// waits and a dead-letter queue per consumer. Queues, users and rights come from the event registry of the contract
// repository (package rabbitmqsetup at the start of the stack); a service never declares anything itself.
package messaging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

// Names of the topology every service shares (created by rabbitmqsetup).
const (
	// EventsExchange is the topic exchange every event is published to; its routing key is the event name.
	EventsExchange = "events"
	// RetryExchange is the topic exchange a consumer hands a failed event to; the routing key is its wait queue.
	RetryExchange = "events.retry"
)

// QueueName is the queue of a consumer for one event: <service>.<event>.
func QueueName(service, event string) string { return service + "." + event }

// WaitQueueName is where an event waits before the given attempt (2 … Attempts): <service>.<event>.wait.<attempt>.
// One wait queue per attempt, so every message in it waits equally long: RabbitMQ expires messages only at the head
// of a queue, a short wait behind a long one would last as long as the long one.
func WaitQueueName(service, event string, attempt int) string {
	return QueueName(service, event) + ".wait." + strconv.Itoa(attempt)
}

// DeadLetterQueueName is the dead-letter queue of a consumer for one event: <service>.<event>.dlq.
func DeadLetterQueueName(service, event string) string { return QueueName(service, event) + ".dlq" }

// Defaults of the configuration.
const (
	// DefaultPrefetch is how many unacknowledged events a consumer holds at most; further ones wait in RabbitMQ.
	DefaultPrefetch = 10
	// DefaultRetryInterval is the wait between two connection attempts and between two resends of the outbox.
	DefaultRetryInterval = 5 * time.Second
)

// Errors of the package.
var (
	// ErrUnreadable marks an event that cannot be read or does not follow its schema: it goes to the dead-letter
	// queue without a further attempt.
	ErrUnreadable = errors.New("messaging: event unreadable")
	// ErrNotConnected is the error of a publish while there is no connection to RabbitMQ.
	ErrNotConnected = errors.New("messaging: not connected to RabbitMQ")
)

// Config is how a service connects to RabbitMQ.
type Config struct {
	// URL is the broker without user and password, e.g. amqp://rabbitmq:5672/ (RABBITMQ_URL).
	URL string
	// User is the service's own RabbitMQ user (RABBITMQ_USER) — also its name in the event registry.
	User string
	// Password is the password of the user (RABBITMQ_PASSWORD).
	Password string
	// Logger writes the log lines of connections, publishes, retries and dead letters.
	Logger *slog.Logger
	// Prefetch bounds the unacknowledged events per consumer (0: DefaultPrefetch).
	Prefetch int
	// RetryInterval is the wait between connection attempts and resends of the outbox (RABBITMQ_RETRY_INTERVAL,
	// 0: DefaultRetryInterval).
	RetryInterval time.Duration
	// Retry is the plan of attempts of a consumer (zero: DefaultRetryPlan). The setup (rabbitmqsetup) builds the wait
	// queues and the delivery limit after DefaultRetryPlan: a plan may wait shorter, not longer, and try at most as
	// often.
	Retry RetryPlan
}

// ConfigFromEnv reads RABBITMQ_URL, RABBITMQ_USER, RABBITMQ_PASSWORD (required) and RABBITMQ_RETRY_INTERVAL
// (optional, Go duration); every problem is named with its variable.
func ConfigFromEnv(getenv func(string) string, logger *slog.Logger) (Config, error) {
	cfg := Config{URL: getenv("RABBITMQ_URL"), User: getenv("RABBITMQ_USER"), Password: getenv("RABBITMQ_PASSWORD"), Logger: logger}
	var problems []error
	for _, v := range []struct{ name, value string }{
		{"RABBITMQ_URL", cfg.URL}, {"RABBITMQ_USER", cfg.User}, {"RABBITMQ_PASSWORD", cfg.Password},
	} {
		if v.value == "" {
			problems = append(problems, fmt.Errorf("missing setting: %s", v.name))
		}
	}
	if cfg.URL != "" {
		if u, err := url.Parse(cfg.URL); err != nil || (u.Scheme != "amqp" && u.Scheme != "amqps") || u.User != nil {
			problems = append(problems, errors.New("RABBITMQ_URL: want amqp://host:port/ without user and password"))
		}
	}
	if v := getenv("RABBITMQ_RETRY_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			problems = append(problems, fmt.Errorf("RABBITMQ_RETRY_INTERVAL: want a positive duration such as 5s, got %q", v))
		}
		cfg.RetryInterval = d
	}
	return cfg, errors.Join(problems...)
}

// withDefaults fills what the configuration leaves open.
func (c Config) withDefaults() Config {
	if c.Prefetch <= 0 {
		c.Prefetch = DefaultPrefetch
	}
	if c.RetryInterval <= 0 {
		c.RetryInterval = DefaultRetryInterval
	}
	if c.Retry.Attempts <= 0 || c.Retry.First <= 0 {
		c.Retry = DefaultRetryPlan()
	}
	if c.Logger == nil {
		c.Logger = slog.New(slog.DiscardHandler)
	}
	return c
}

// RetryPlan is when a consumer tries a failed event again: the wait before the second attempt is First, each further
// wait doubles; after Attempts failed attempts the event goes to the dead-letter queue.
type RetryPlan struct {
	First    time.Duration
	Attempts int
}

// DefaultRetryPlan is five attempts, the waits 30 s, 1 min, 2 min, 4 min — so a deploy (a few minutes) does not end
// in the dead-letter queue.
func DefaultRetryPlan() RetryPlan {
	return RetryPlan{First: 30 * time.Second, Attempts: 5}
}

// Delay is the wait before the given attempt (2 … Attempts).
func (p RetryPlan) Delay(attempt int) time.Duration {
	if attempt < 2 {
		return 0
	}
	return p.First << (attempt - 2)
}

// Event is an event to publish.
type Event struct {
	// ID is unique per event; every delivery of the event carries it.
	ID string
	// Name is the name with version from the registry, e.g. auth.user_changed.v1.
	Name string
	// OccurredAt is when the event came about.
	OccurredAt time.Time
	// Body is the payload as JSON.
	Body []byte
	// Trace is the W3C trace context of the call the event came about in (traceparent, tracestate).
	Trace map[string]string
	// User is who caused the event; the zero User if nobody did.
	User User
}

// NewEvent builds an event of the name with a new ID, the current time, the payload as JSON, the trace of ctx and the
// user behind ctx (UserFrom): pass on the context of the request or of the handler.
func NewEvent(ctx context.Context, name string, payload any) (Event, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return Event{}, fmt.Errorf("messaging: payload of %s: %w", name, err)
	}
	trace := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, trace)
	user, _ := UserFrom(ctx)
	return Event{ID: uuid.NewString(), Name: name, OccurredAt: time.Now().UTC(), Body: body, Trace: trace, User: user}, nil
}

// Delivery is an event as a consumer receives it.
type Delivery struct {
	ID         string
	Name       string
	OccurredAt time.Time
	// Attempt counts the attempts of this consumer, starting at 1.
	Attempt int
	Body    []byte
}

// Handler processes one delivery. nil acknowledges it; an error wrapping ErrUnreadable sends it to the dead-letter
// queue at once; any other error tries it again after the wait of the retry plan. UserFrom(ctx) is who caused the event;
// an event built with ctx carries the same user.
type Handler func(ctx context.Context, d Delivery) error

// Typed decodes the body into T before calling handle: unknown fields are ignored; a body that is no JSON, a field of
// the wrong type or a failed Validate (when T has one) is unreadable — handle is not called.
func Typed[T any](handle func(ctx context.Context, d Delivery, payload T) error) Handler {
	return func(ctx context.Context, d Delivery) error {
		var payload T
		if err := json.Unmarshal(d.Body, &payload); err != nil {
			return fmt.Errorf("%w: %s", ErrUnreadable, describeDecodeError(err))
		}
		if v, ok := any(payload).(Validator); ok {
			if err := v.Validate(); err != nil {
				return fmt.Errorf("%w: %w", ErrUnreadable, err)
			}
		}
		return handle(ctx, d, payload)
	}
}

// describeDecodeError names what is wrong without a value of the content (S-016).
func describeDecodeError(err error) string {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		return fmt.Sprintf("field %q has the wrong type (%s instead of %s)", typeErr.Field, typeErr.Value, typeErr.Type)
	}
	return "content is no JSON object of the expected form"
}

// Validator is implemented by a payload that checks its required fields.
type Validator interface {
	Validate() error
}
