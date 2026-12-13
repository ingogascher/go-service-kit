package observability

import (
	"context"
	"net"
	"net/http"
	"time"
)

// Healthcheck asks the own health endpoint (for the container health check of an image without shell or curl);
// 0 if it answers 200, otherwise 1. listenAddress is LISTEN_ADDRESS of the service (default :8080).
func Healthcheck(listenAddress string) int {
	_, port, err := net.SplitHostPort(listenAddress)
	if err != nil || port == "" {
		port = "8080"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+port+"/healthz", nil)
	if err != nil {
		return 1
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 1
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
