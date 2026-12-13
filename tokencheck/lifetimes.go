package tokencheck

import (
	"errors"
	"fmt"
	"time"
)

// Lifetimes are the lifetime of a token, the idle timeout and the maximum age of a session. Gateway and auth service
// need the same values (the gateway uses IdleTimeout: renewal window and cookie age). A zero field takes the value of
// the environment (AUTH_TOKEN_TTL, AUTH_IDLE_TIMEOUT, AUTH_SESSION_MAX_AGE; templates set these) or else its default
// (30m, 60m, 168h); a negative one is an error.
type Lifetimes struct {
	TokenTTL      time.Duration
	IdleTimeout   time.Duration
	SessionMaxAge time.Duration
}

// Resolve returns the lifetimes to run with: each field set in code, else the environment, else the default. A
// negative field or an environment value that is not a positive duration is an error naming the field or the variable.
func (l Lifetimes) Resolve(getenv func(string) string) (Lifetimes, error) {
	var errs []error
	pick := func(code time.Duration, variable string, def time.Duration) time.Duration {
		if code != 0 {
			return code
		}
		raw := getenv(variable)
		if raw == "" {
			return def
		}
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			errs = append(errs, fmt.Errorf("%s: not a positive duration (e.g. 30m): %q", variable, raw))
			return def
		}
		return d
	}
	out := Lifetimes{
		TokenTTL:      pick(l.TokenTTL, "AUTH_TOKEN_TTL", 30*time.Minute),
		IdleTimeout:   pick(l.IdleTimeout, "AUTH_IDLE_TIMEOUT", 60*time.Minute),
		SessionMaxAge: pick(l.SessionMaxAge, "AUTH_SESSION_MAX_AGE", 7*24*time.Hour),
	}
	return out, errors.Join(append(errs, l.Check())...)
}

// Check reports a negative field; the error names it.
func (l Lifetimes) Check() error {
	for _, f := range []struct {
		name string
		d    time.Duration
	}{{"TokenTTL", l.TokenTTL}, {"IdleTimeout", l.IdleTimeout}, {"SessionMaxAge", l.SessionMaxAge}} {
		if f.d < 0 {
			return fmt.Errorf("setting Lifetimes.%s must be positive, is %s", f.name, f.d)
		}
	}
	return nil
}
