package auth

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ingogascher/go-service-kit/auth/internal/shared/tokens"
)

// Config is the configuration of the service from the environment (LoadConfig): token lifetime (AUTH_TOKEN_TTL,
// default 30m), idle timeout (AUTH_IDLE_TIMEOUT, 60m) and maximum session age (AUTH_SESSION_MAX_AGE, 168h), each
// positive, and the settings of the README.
type Config struct {
	databaseURL     string
	projectURL      *url.URL
	current         tokens.Key
	previous        *tokens.Key
	issuer          string
	TokenTTL        time.Duration
	IdleTimeout     time.Duration
	SessionMaxAge   time.Duration
	adminName       string
	adminPassword   string
	trustedProxies  []string
	failuresPerName int
	failuresPerAddr int
	failureWindow   time.Duration
	maxConcurrent   int
}

// LoadConfig reads the configuration; every problem is named with its variable, all at once.
func LoadConfig(getenv func(string) string) (Config, error) {
	r := reader{getenv: getenv}
	c := Config{
		databaseURL:     r.required("DATABASE_URL"),
		issuer:          r.text("AUTH_TOKEN_ISSUER", "auth-service"),
		TokenTTL:        r.duration("AUTH_TOKEN_TTL", 30*time.Minute),
		IdleTimeout:     r.duration("AUTH_IDLE_TIMEOUT", 60*time.Minute),
		SessionMaxAge:   r.duration("AUTH_SESSION_MAX_AGE", 7*24*time.Hour),
		adminName:       getenv("AUTH_INITIAL_ADMIN_NAME"),
		adminPassword:   getenv("AUTH_INITIAL_ADMIN_PASSWORD"),
		failuresPerName: r.number("AUTH_LOGIN_MAX_FAILURES_PER_NAME", 5),
		failuresPerAddr: r.number("AUTH_LOGIN_MAX_FAILURES_PER_ADDRESS", 20),
		failureWindow:   r.duration("AUTH_LOGIN_FAILURE_WINDOW", 15*time.Minute),
		maxConcurrent:   r.number("AUTH_LOGIN_MAX_CONCURRENT", 4),
	}
	if raw := r.required("PROJECT_URL"); raw != "" {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			r.fail(fmt.Errorf("PROJECT_URL: not an http(s) address: %q", raw))
		}
		c.projectURL = u
	}
	c.current = r.key("AUTH_SIGNING_KEY", "AUTH_SIGNING_KEY_ID", true)
	if prev := r.key("AUTH_PREVIOUS_SIGNING_KEY", "AUTH_PREVIOUS_SIGNING_KEY_ID", false); prev.Private != nil {
		if prev.ID == c.current.ID {
			r.fail(errors.New("AUTH_PREVIOUS_SIGNING_KEY_ID: must differ from AUTH_SIGNING_KEY_ID"))
		}
		c.previous = &prev
	}
	for _, p := range strings.Split(getenv("AUTH_TRUSTED_PROXIES"), ",") {
		if p = strings.TrimSpace(p); p != "" {
			c.trustedProxies = append(c.trustedProxies, p)
		}
	}
	return c, errors.Join(r.errs...)
}

// reader collects the problems of the environment.
type reader struct {
	getenv func(string) string
	errs   []error
}

func (r *reader) fail(err error) { r.errs = append(r.errs, err) }

func (r *reader) required(name string) string {
	v := r.getenv(name)
	if v == "" {
		r.fail(fmt.Errorf("%s is required", name))
	}
	return v
}

func (r *reader) text(name, def string) string {
	if v := r.getenv(name); v != "" {
		return v
	}
	return def
}

func (r *reader) duration(name string, def time.Duration) time.Duration {
	raw := r.getenv(name)
	if raw == "" {
		return def
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		r.fail(fmt.Errorf("%s: not a positive duration (e.g. 30m): %q", name, raw))
		return def
	}
	return d
}

func (r *reader) number(name string, def int) int {
	raw := r.getenv(name)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		r.fail(fmt.Errorf("%s: not a positive number: %q", name, raw))
		return def
	}
	return n
}

// key reads a signing key and its ID; both or none (required: both).
func (r *reader) key(keyVar, idVar string, required bool) tokens.Key {
	raw, id := r.getenv(keyVar), r.getenv(idVar)
	if raw == "" && id == "" && !required {
		return tokens.Key{}
	}
	if raw == "" || id == "" {
		r.fail(fmt.Errorf("%s and %s are required (Ed25519, PKCS #8 DER base64; README of the auth service)", keyVar, idVar))
		return tokens.Key{}
	}
	k, err := tokens.ParseKey(id, raw)
	if err != nil {
		r.fail(fmt.Errorf("%s: %w", keyVar, err))
	}
	return k
}
