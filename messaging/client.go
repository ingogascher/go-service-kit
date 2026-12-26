package messaging

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/ingogascher/go-service-kit/observability"
)

// confirmTimeout is how long a publish waits for the broker's confirmation.
const confirmTimeout = 10 * time.Second

// Headers a consumer adds to an event it hands to its own wait queue.
const (
	// attemptHeader carries the attempt.
	attemptHeader = "x-attempt"
	// senderHeader carries the sender: RabbitMQ accepts only the consumer itself as user ID of the retry.
	senderHeader = "x-sender"
)

var tracer = otel.Tracer("bausteine/messaging")

// Client is the connection of a service to RabbitMQ. It connects in the background and reconnects by itself after a
// loss (every failed attempt is an error in the log); consumers resume after a reconnect.
type Client struct {
	cfg    Config
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once

	mu   sync.Mutex
	conn *amqp.Connection
	subs []subscription

	pubMu sync.Mutex
	pub   *amqp.Channel
	// pubClosed reports why the publish channel closed (e.g. a refused publish).
	pubClosed chan *amqp.Error
}

type subscription struct {
	event   string
	handler Handler
}

// Connect starts the client; it returns at once, also while RabbitMQ is not reachable.
func Connect(ctx context.Context, cfg Config) *Client {
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	c := &Client{cfg: cfg.withDefaults(), ctx: ctx, cancel: cancel, done: make(chan struct{})}
	go c.run()
	return c
}

// run keeps the connection: connect, start the consumers, wait for the loss, again — until Close.
func (c *Client) run() {
	defer close(c.done)
	for c.ctx.Err() == nil {
		conn, err := c.dial()
		if err != nil {
			observability.Error(c.ctx, c.cfg.Logger, "connecting to RabbitMQ failed; next attempt after the retry interval", err,
				"event.name", "messaging.connection_failed", "retry_interval", c.cfg.RetryInterval.String())
			c.sleep(c.cfg.RetryInterval)
			continue
		}
		closed := conn.NotifyClose(make(chan *amqp.Error, 1))
		c.mu.Lock()
		c.conn = conn
		subs := append([]subscription(nil), c.subs...)
		c.mu.Unlock()
		// The publish channel opens with the connection, so a publish never waits for a channel.
		c.pubMu.Lock()
		_, _, err = c.publisher()
		c.pubMu.Unlock()
		if err != nil {
			observability.Error(c.ctx, c.cfg.Logger, "opening the publish channel failed; reconnecting", err,
				"event.name", "messaging.connection_failed", "retry_interval", c.cfg.RetryInterval.String())
			c.drop(conn)
			c.sleep(c.cfg.RetryInterval)
			continue
		}
		for _, s := range subs {
			c.consume(conn, s)
		}
		c.cfg.Logger.InfoContext(c.ctx, "connected to RabbitMQ", "event.name", "messaging.connected")
		select {
		case <-c.ctx.Done():
			closeQuickly(conn)
		case reason := <-closed:
			observability.Error(c.ctx, c.cfg.Logger, "connection to RabbitMQ lost; reconnecting", amqpError(reason),
				"event.name", "messaging.connection_lost")
		}
		c.drop(conn)
	}
}

// drop forgets the connection and its publish channel and closes it.
func (c *Client) drop(conn *amqp.Connection) {
	c.mu.Lock()
	if c.conn == conn {
		c.conn = nil
	}
	c.mu.Unlock()
	closeQuickly(conn) // first: a publish waiting for its confirmation ends with the channel
	c.resetPublisher()
}

// closeQuickly closes the connection without waiting long for the broker's answer (it may never come).
func closeQuickly(conn *amqp.Connection) {
	if conn != nil && !conn.IsClosed() {
		_ = conn.CloseDeadline(time.Now().Add(time.Second))
	}
}

func (c *Client) dial() (*amqp.Connection, error) {
	u, err := url.Parse(c.cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("RABBITMQ_URL: %w", err)
	}
	u.User = url.UserPassword(c.cfg.User, c.cfg.Password)
	props := amqp.NewConnectionProperties()
	props.SetClientConnectionName(c.cfg.User)
	return amqp.DialConfig(u.String(), amqp.Config{
		Heartbeat: 10 * time.Second, Properties: props, Dial: amqp.DefaultDial(5 * time.Second),
	})
}

func (c *Client) sleep(d time.Duration) {
	select {
	case <-c.ctx.Done():
	case <-time.After(d):
	}
}

func amqpError(e *amqp.Error) error {
	if e == nil {
		return errors.New("connection closed")
	}
	return e
}

// Publish sends the event to the events exchange and waits for the broker's confirmation. Without a connection,
// without the right to publish the event (registry) or without confirmation it returns an error and logs it with
// name and ID of the event. The sending stands in the trace the event came about in (e.Trace), without one in the
// trace of ctx; the receivers stand under the sending.
func (c *Client) Publish(ctx context.Context, e Event) error {
	ctx = otel.GetTextMapPropagator().Extract(ctx, propagation.MapCarrier(e.Trace))
	ctx, span := tracer.Start(ctx, "send "+e.Name, trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(attribute.String("messaging.system", "rabbitmq"),
			attribute.String("messaging.destination.name", EventsExchange), attribute.String("messaging.message.id", e.ID)))
	defer span.End()
	headers := amqp.Table{}
	otel.GetTextMapPropagator().Inject(ctx, tableCarrier(headers))
	e.User.writeTo(tableCarrier(headers))
	err := c.send(ctx, EventsExchange, e.Name, amqp.Publishing{
		MessageId: e.ID, Type: e.Name, Timestamp: e.OccurredAt, DeliveryMode: amqp.Persistent,
		ContentType: "application/json", UserId: c.cfg.User, Headers: headers, Body: e.Body,
	})
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
		observability.Error(ctx, c.cfg.Logger, "event not sent", err, "event.name", "messaging.publish_failed",
			"messaging.message.id", e.ID, "messaging.destination.name", EventsExchange, "event", e.Name, "publisher", c.cfg.User)
		return fmt.Errorf("messaging: %s %s not sent: %w", e.Name, e.ID, err)
	}
	return nil
}

// send publishes one message and waits for its confirmation (one at a time).
func (c *Client) send(ctx context.Context, exchange, key string, msg amqp.Publishing) error {
	c.pubMu.Lock()
	defer c.pubMu.Unlock()
	ch, closed, err := c.publisher()
	if err != nil {
		return err
	}
	confirm, err := ch.PublishWithDeferredConfirmWithContext(ctx, exchange, key, false, false, msg)
	if err != nil {
		return err
	}
	waitCtx, cancel := context.WithTimeout(ctx, confirmTimeout)
	defer cancel()
	acked, err := confirm.WaitContext(waitCtx)
	if err != nil {
		c.pub = nil // a confirmation may still arrive on this channel; the next publish opens a new one
		if ctx.Err() == nil {
			// No answer within the time: the connection is unusable; the loop connects again.
			c.mu.Lock()
			conn := c.conn
			c.mu.Unlock()
			go closeQuickly(conn)
		} else {
			go func() { _ = ch.Close() }()
		}
		return fmt.Errorf("no confirmation from RabbitMQ: %w", err)
	}
	if !acked {
		select {
		case reason := <-closed:
			return fmt.Errorf("refused by RabbitMQ: %w", amqpError(reason))
		case <-time.After(100 * time.Millisecond):
			return errors.New("refused by RabbitMQ (negative confirmation)")
		}
	}
	return nil
}

// publisher is the open publish channel in confirm mode (opened on demand); pubMu is held.
func (c *Client) publisher() (*amqp.Channel, chan *amqp.Error, error) {
	if c.pub != nil && !c.pub.IsClosed() {
		return c.pub, c.pubClosed, nil
	}
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil || conn.IsClosed() {
		return nil, nil, ErrNotConnected
	}
	ch, err := openConfirmChannel(conn)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrNotConnected, err)
	}
	c.pub, c.pubClosed = ch, ch.NotifyClose(make(chan *amqp.Error, 1))
	return c.pub, c.pubClosed, nil
}

// openConfirmChannel opens a channel in confirm mode; without an answer in time the connection is closed (the loop
// connects again), since amqp091-go waits for the answer without a deadline.
func openConfirmChannel(conn *amqp.Connection) (*amqp.Channel, error) {
	type opened struct {
		ch  *amqp.Channel
		err error
	}
	result := make(chan opened, 1)
	go func() {
		ch, err := conn.Channel()
		if err == nil {
			if err = ch.Confirm(false); err != nil {
				go func() { _ = ch.Close() }()
			}
		}
		result <- opened{ch, err}
	}()
	select {
	case r := <-result:
		return r.ch, r.err
	case <-time.After(confirmTimeout):
		closeQuickly(conn)
		return nil, errors.New("no answer from RabbitMQ when opening a channel")
	}
}

func (c *Client) resetPublisher() {
	c.pubMu.Lock()
	defer c.pubMu.Unlock()
	c.pub = nil
}

// CheckQueue waits for the connection and checks that the service's own queue for the event (<user>.<event>)
// exists; it fails naming the queue if the registry does not name the service as consumer of the event.
// Without a connection it tries again after the retry interval until ctx ends. It asks with a passive declare,
// which needs no right on an existing queue of the user.
func (c *Client) CheckQueue(ctx context.Context, event string) error {
	queue := QueueName(c.cfg.User, event)
	for {
		exists, err := c.queueExists(queue)
		if err == nil && !exists {
			return fmt.Errorf("messaging: queue %s does not exist: the event registry does not name %s as consumer of %s",
				queue, c.cfg.User, event)
		}
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("messaging: queue %s not checked: %w (last: %w)", queue, ctx.Err(), err)
		case <-time.After(c.cfg.RetryInterval):
		}
	}
}

// errNoConnection is the state before the client is connected.
var errNoConnection = errors.New("no connection to RabbitMQ yet")

// queueExists asks the broker whether the queue exists (passive declare on a channel of its own).
func (c *Client) queueExists(queue string) (bool, error) {
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil || conn.IsClosed() {
		return false, errNoConnection
	}
	ch, err := conn.Channel()
	if err != nil {
		return false, err
	}
	_, err = ch.QueueDeclarePassive(queue, true, false, false, false, nil)
	var amqpErr *amqp.Error
	// A queue the registry does not give the service: RabbitMQ answers 404, or 403 when the name is not one of the
	// queues the user may read — both close the channel.
	if errors.As(err, &amqpErr) && (amqpErr.Code == amqp.NotFound || amqpErr.Code == amqp.AccessRefused) {
		return false, nil
	}
	_ = ch.Close()
	return err == nil, err
}

// Subscribe receives the event from the service's own queue (<user>.<event>) with the handler, from now on and after
// every reconnect.
func (c *Client) Subscribe(event string, h Handler) {
	s := subscription{event: event, handler: h}
	c.mu.Lock()
	c.subs = append(c.subs, s)
	conn := c.conn
	c.mu.Unlock()
	if conn != nil && !conn.IsClosed() {
		c.consume(conn, s)
	}
}

// consume receives the subscription on the connection until the connection ends. A failed start (e.g. the queue is
// missing or not readable) closes only its own channel — publishing and the other consumers go on — and is tried
// again after the retry interval, as is a consumer the broker cancels.
func (c *Client) consume(conn *amqp.Connection, s subscription) {
	queue := QueueName(c.cfg.User, s.event)
	go func() {
		for c.ctx.Err() == nil && !conn.IsClosed() {
			ch, deliveries, err := c.openConsumer(conn, queue)
			if err != nil {
				if !conn.IsClosed() {
					observability.Error(c.ctx, c.cfg.Logger, "receiving from the queue failed; next attempt after the retry interval", err,
						"event.name", "messaging.consume_failed", "messaging.destination.name", queue,
						"retry_interval", c.cfg.RetryInterval.String())
				}
			} else {
				for d := range deliveries {
					c.process(queue, s, d)
				}
				_ = ch.Close()
			}
			c.sleep(c.cfg.RetryInterval)
		}
	}()
}

// openConsumer opens a channel with the prefetch and starts consuming the queue on it; on an error the channel is
// closed.
func (c *Client) openConsumer(conn *amqp.Connection, queue string) (*amqp.Channel, <-chan amqp.Delivery, error) {
	ch, err := conn.Channel()
	if err != nil {
		return nil, nil, err
	}
	deliveries, err := func() (<-chan amqp.Delivery, error) {
		if err := ch.Qos(c.cfg.Prefetch, 0, false); err != nil {
			return nil, err
		}
		return ch.ConsumeWithContext(c.ctx, queue, "", false, false, false, false, nil)
	}()
	if err != nil {
		_ = ch.Close()
		return nil, nil, err
	}
	return ch, deliveries, nil
}

// process hands one delivery to the handler and acknowledges, retries or dead-letters it. The event is the one of the
// subscription: a sender without the Go package may leave out the type property.
func (c *Client) process(queue string, s subscription, d amqp.Delivery) {
	attempt := attemptOf(queue, d.Headers)
	name := d.Type
	if name == "" {
		name = s.event
	}
	ctx := otel.GetTextMapPropagator().Extract(c.ctx, tableCarrier(d.Headers))
	ctx = context.WithValue(ctx, eventUserKey{}, readUser(tableCarrier(d.Headers)))
	ctx, span := tracer.Start(ctx, "process "+name, trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(attribute.String("messaging.system", "rabbitmq"),
			attribute.String("messaging.destination.name", queue), attribute.String("messaging.message.id", d.MessageId),
			attribute.Int("messaging.rabbitmq.attempt", attempt)))
	defer span.End()
	sender := senderOf(d)
	if sender != "" {
		span.SetAttributes(attribute.String("messaging.sender", sender))
	}
	delivery := Delivery{ID: d.MessageId, Name: name, OccurredAt: d.Timestamp, Attempt: attempt, Body: d.Body}
	err := s.handler(ctx, delivery)
	if err == nil {
		_ = d.Ack(false)
		return
	}
	span.SetStatus(codes.Error, err.Error())
	attrs := []any{"messaging.message.id", d.MessageId, "messaging.destination.name", queue, "event", name, "attempt", attempt}
	if errors.Is(err, ErrUnreadable) || attempt >= c.cfg.Retry.Attempts {
		observability.Error(ctx, c.cfg.Logger, "event moved to the dead-letter queue", err,
			append(attrs, "event.name", "messaging.dead_lettered")...)
		_ = d.Reject(false)
		return
	}
	delay := c.cfg.Retry.Delay(attempt + 1)
	retry := amqp.Publishing{
		MessageId: d.MessageId, Type: name, Timestamp: d.Timestamp, DeliveryMode: amqp.Persistent,
		ContentType: d.ContentType, Headers: retryHeaders(d.Headers, attempt+1, sender), Body: d.Body,
		Expiration: strconv.FormatInt(delay.Milliseconds(), 10),
	}
	if sendErr := c.send(ctx, RetryExchange, WaitQueueName(c.cfg.User, s.event, attempt+1), retry); sendErr != nil {
		observability.Error(ctx, c.cfg.Logger, "event could not wait for its retry; RabbitMQ delivers it again", sendErr,
			append(attrs, "event.name", "messaging.retry_failed")...)
		_ = d.Reject(true)
		return
	}
	c.cfg.Logger.WarnContext(ctx, "processing failed; the event comes again after the wait",
		append(attrs, "event.name", "messaging.retry_scheduled", "retry_in", delay.String(),
			"exception.type", fmt.Sprintf("%T", err), "exception.message", err.Error())...)
	_ = d.Ack(false)
}

// attemptOf is the attempt of a delivery from the queue: the header x-attempt of a retry, 1 for a new event. An event
// RabbitMQ dead-lettered from this very queue (x-death names it) was given back from the dead-letter queue: it starts
// again at the first attempt.
func attemptOf(queue string, headers amqp.Table) int {
	if deadLetteredFrom(queue, headers) {
		return 1
	}
	switch n := headers[attemptHeader].(type) {
	case int32:
		if n > 0 {
			return int(n)
		}
	case int64:
		if n > 0 {
			return int(n)
		}
	}
	return 1
}

// deadLetteredFrom tells whether the x-death header of RabbitMQ names the queue. A retry carries no x-death of its
// own queue: retryHeaders drops it, the wait queue adds only its own.
func deadLetteredFrom(queue string, headers amqp.Table) bool {
	deaths, _ := headers["x-death"].([]any)
	for _, death := range deaths {
		if t, ok := death.(amqp.Table); ok && t["queue"] == queue {
			return true
		}
	}
	return false
}

// senderOf is the service that sent the event: the user ID of the message, which RabbitMQ checks against the user of the
// connection, for a retry the header the consumer noted it in; "" if the message names none.
func senderOf(d amqp.Delivery) string {
	if d.UserId != "" {
		return d.UserId
	}
	sender, _ := d.Headers[senderHeader].(string)
	return sender
}

// retryHeaders are the headers of a retried event: the trace, the user, the next attempt and the sender, without RabbitMQ's own.
func retryHeaders(in amqp.Table, attempt int, sender string) amqp.Table {
	out := amqp.Table{}
	for k, v := range in {
		switch k {
		case "x-death", "x-first-death-exchange", "x-first-death-queue", "x-first-death-reason",
			"x-last-death-exchange", "x-last-death-queue", "x-last-death-reason", "x-delivery-count":
		default:
			out[k] = v
		}
	}
	out[attemptHeader] = int32(attempt) //nolint:gosec // G115: attempts are a handful
	if sender != "" {
		out[senderHeader] = sender
	}
	return out
}

// Close ends the consumers and the connection.
func (c *Client) Close() {
	c.once.Do(func() {
		c.cancel()
		c.mu.Lock()
		conn := c.conn
		c.mu.Unlock()
		closeQuickly(conn)
		<-c.done
	})
}

// tableCarrier carries the trace context and the user in the AMQP headers.
type tableCarrier amqp.Table

func (t tableCarrier) Get(key string) string {
	v, _ := t[key].(string)
	return v
}

func (t tableCarrier) Set(key, value string) { t[key] = value }

func (t tableCarrier) Keys() []string {
	keys := make([]string, 0, len(t))
	for k := range t {
		keys = append(keys, k)
	}
	return keys
}
