package rabbitmqsetup

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// managementAPI is the HTTP API of RabbitMQ, as the administrator.
type managementAPI struct {
	base, user, password string
}

var client = &http.Client{Timeout: 10 * time.Second}

// escape is a name as one segment of a path of the API.
func escape(name string) string { return url.PathEscape(name) }

func (a *managementAPI) put(ctx context.Context, path string, body any) error {
	return a.do(ctx, http.MethodPut, path, body, nil)
}

func (a *managementAPI) post(ctx context.Context, path string, body any) error {
	return a.do(ctx, http.MethodPost, path, body, nil)
}

func (a *managementAPI) delete(ctx context.Context, path string) error {
	return a.do(ctx, http.MethodDelete, path, nil, nil)
}

func (a *managementAPI) get(ctx context.Context, path string, out any) error {
	return a.do(ctx, http.MethodGet, path, nil, out)
}

// do sends the request; an answer other than 2xx is an error with status and text of the answer.
func (a *managementAPI) do(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, reader)
	if err != nil {
		return err
	}
	req.SetBasicAuth(a.user, a.password)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req) //nolint:gosec // G704: the address is the configuration of the setup
	if err != nil {
		return fmt.Errorf("RabbitMQ API %s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		text, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("RabbitMQ API %s %s: %s: %s", method, path, resp.Status, bytes.TrimSpace(text))
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

// await waits until the API answers as the administrator, at most the timeout; the error names the last reason.
func (a *managementAPI) await(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		err := a.get(ctx, "/api/overview", nil)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("RabbitMQ at %s not reachable within %v: %w", a.base, timeout, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}
