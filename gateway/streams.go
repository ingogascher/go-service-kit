package gateway

import (
	"io"
	"mime"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/ingogascher/go-service-kit/server"
)

// eventStream is the content type of an event stream (Server-Sent Events).
const eventStream = "text/event-stream"

// endEventStreamOnStop lets a forwarded event stream end when the server of the gateway stops: an event stream never
// ends by itself, the stop would wait its whole timeout. Other answers run to their end.
func endEventStreamOnStop(res *http.Response) error {
	if !isEventStream(res.Header.Get("Content-Type")) {
		return nil
	}
	body := &stoppableBody{ReadCloser: res.Body, closed: make(chan struct{})}
	res.Body = body
	go func() {
		select {
		case <-server.Stopping(res.Request.Context()):
			body.stopped.Store(true)
			_ = body.ReadCloser.Close()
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
	once    sync.Once
}

func (b *stoppableBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if b.stopped.Load() {
		return n, io.EOF
	}
	return n, err
}

func (b *stoppableBody) Close() error {
	b.once.Do(func() { close(b.closed) })
	return b.ReadCloser.Close()
}
