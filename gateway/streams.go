package gateway

import (
	"context"
	"io"
	"mime"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ingogascher/go-service-kit/server"
)

// eventStream is the content type of an event stream (Server-Sent Events).
const eventStream = "text/event-stream"

// stopWriteGrace is how long a forwarded event stream may still write to its client after the stop: enough for the
// end of the answer to a client that reads, a write to one that takes nothing more is broken off after it.
const stopWriteGrace = time.Second

// clientAnswerKey keeps the answer to the client in the context of a forwarded request.
type clientAnswerKey struct{}

// withClientAnswer keeps the answer to the client in the request, so a forwarded event stream can break off a write
// to the client when the gateway stops.
func withClientAnswer(r *http.Request, w http.ResponseWriter) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), clientAnswerKey{}, http.NewResponseController(w)))
}

// endEventStreamOnStop lets a forwarded event stream end when the server of the gateway stops: an event stream never
// ends by itself, the stop would wait its whole timeout. Other answers run to their end.
//
// Closing the stream of the service ends the forwarding only while it reads; while it hangs in a write to a client
// that takes nothing more (full TCP buffer), the write deadline of the client's answer breaks it off. No test case
// covers this: a TCP buffer cannot be filled deterministically.
func endEventStreamOnStop(res *http.Response) error {
	if !isEventStream(res.Header.Get("Content-Type")) {
		return nil
	}
	client, _ := res.Request.Context().Value(clientAnswerKey{}).(*http.ResponseController)
	body := &stoppableBody{ReadCloser: res.Body, closed: make(chan struct{})}
	res.Body = body
	go func() {
		select {
		case <-server.Stopping(res.Request.Context()):
			body.stop(client)
		case <-body.closed:
		}
	}()
	return nil
}

// isEventStream tells whether the content type is text/event-stream (parameters aside).
func isEventStream(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	return err == nil && mediaType == eventStream
}

// stoppableBody is the body of a forwarded event stream: after the stop it ends like a stream the service closed, so
// the client gets a complete answer (a browser then connects again).
type stoppableBody struct {
	io.ReadCloser
	stopped atomic.Bool
	closed  chan struct{}

	mu sync.Mutex
	// done is true once the forwarding closed the body: its answer is finished, nothing touches it any more.
	done bool
}

// stop ends the stream of the service and gives a write to the client stopWriteGrace before it is broken off.
func (b *stoppableBody) stop(client *http.ResponseController) {
	b.stopped.Store(true)
	_ = b.ReadCloser.Close()
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.done && client != nil {
		_ = client.SetWriteDeadline(time.Now().Add(stopWriteGrace))
	}
}

func (b *stoppableBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if b.stopped.Load() {
		return n, io.EOF
	}
	return n, err
}

func (b *stoppableBody) Close() error {
	b.mu.Lock()
	if !b.done {
		b.done = true
		close(b.closed)
	}
	b.mu.Unlock()
	return b.ReadCloser.Close()
}
