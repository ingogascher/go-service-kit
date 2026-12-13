package gateway

import "net/http"

// The security headers on every answer of the gateway (README, "Gateway"): a service cannot change them.
const (
	contentTypeOptions = "nosniff"
	referrerPolicy     = "no-referrer"
	// noStore is the Cache-Control of every answer whose service named none (and of every own answer).
	noStore = "no-store"
)

// securityHeaders sets X-Content-Type-Options and Referrer-Policy on every answer, replacing a value of the service,
// and Cache-Control: no-store unless the answer already carries a Cache-Control with a value (one of the service).
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&headerWriter{ResponseWriter: w}, r)
	})
}

// headerWriter sets the security headers when the answer starts.
type headerWriter struct {
	http.ResponseWriter
	started bool
}

func (h *headerWriter) WriteHeader(status int) {
	// 1xx answers (100 Continue, 103 Early Hints) come before the answer; the headers go on the answer itself.
	if !h.started && status >= http.StatusOK {
		h.started = true
		header := h.Header()
		header.Set("X-Content-Type-Options", contentTypeOptions)
		header.Set("Referrer-Policy", referrerPolicy)
		if header.Get("Cache-Control") == "" {
			header.Set("Cache-Control", noStore)
		}
	}
	h.ResponseWriter.WriteHeader(status)
}

func (h *headerWriter) Write(b []byte) (int, error) {
	if !h.started {
		h.WriteHeader(http.StatusOK)
	}
	return h.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the writer below (flushing of the reverse proxy).
func (h *headerWriter) Unwrap() http.ResponseWriter { return h.ResponseWriter }
