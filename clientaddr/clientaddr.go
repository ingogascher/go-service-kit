// Package clientaddr determines the client address of a request: the sender, or — if the sender is a registered
// proxy — the last address of its X-Forwarded-For header. A proxy may be registered by name; the name is resolved
// at every request, so it follows a restart with a new address.
package clientaddr

import (
	"context"
	"net"
	"net/http"
	"strings"
)

// Resolver knows the registered proxies (IP addresses or host names).
type Resolver struct {
	TrustedProxies []string
	// LookupHost resolves a host name (default net.DefaultResolver.LookupHost).
	LookupHost func(ctx context.Context, host string) ([]string, error)
}

// ClientAddress returns the client address of the request.
func (r Resolver) ClientAddress(req *http.Request) string {
	sender := Sender(req)
	if !r.trusted(req.Context(), sender) {
		return sender
	}
	forwarded := req.Header.Values("X-Forwarded-For")
	if len(forwarded) == 0 {
		return sender
	}
	parts := strings.Split(forwarded[len(forwarded)-1], ",")
	last := strings.TrimSpace(parts[len(parts)-1])
	if ip := net.ParseIP(last); ip != nil {
		return ip.String()
	}
	return sender
}

// Sender is the address the request came from (without port).
func Sender(req *http.Request) string {
	host, _, err := net.SplitHostPort(req.RemoteAddr)
	if err != nil {
		return req.RemoteAddr
	}
	return host
}

// trusted tells whether the sender is a registered proxy; names are resolved now.
func (r Resolver) trusted(ctx context.Context, sender string) bool {
	senderIP := net.ParseIP(sender)
	if senderIP == nil {
		return false
	}
	lookup := r.LookupHost
	if lookup == nil {
		lookup = net.DefaultResolver.LookupHost
	}
	for _, proxy := range r.TrustedProxies {
		proxy = strings.TrimSpace(proxy)
		if proxy == "" {
			continue
		}
		if ip := net.ParseIP(proxy); ip != nil {
			if ip.Equal(senderIP) {
				return true
			}
			continue
		}
		addrs, err := lookup(ctx, proxy)
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ip := net.ParseIP(a); ip != nil && ip.Equal(senderIP) {
				return true
			}
		}
	}
	return false
}
