package gateway

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// LoadConfig reads the configuration from the environment. PROJECT_URL is required; without it the gateway does not
// start and the error names the variable.
func LoadConfig(getenv func(string) string) (Config, error) {
	var errs []error
	project, err := projectURL(getenv("PROJECT_URL"))
	if err != nil {
		errs = append(errs, err)
	}
	cfg := Config{ProjectURL: project, Upstreams: map[string]*url.URL{}, Issuer: orDefault(getenv("AUTH_TOKEN_ISSUER"), "auth-service")}
	for name, variable := range map[string]string{UpstreamAuth: "AUTH_SERVICE_URL", UpstreamExample: "BEISPIEL_SERVICE_URL"} {
		raw := orDefault(getenv(variable), "http://"+name+":8080")
		u, err := url.Parse(raw)
		if err != nil || u.Scheme == "" || u.Host == "" {
			errs = append(errs, fmt.Errorf("%s: not a URL: %q", variable, raw))
			continue
		}
		cfg.Upstreams[name] = u
	}
	cfg.IdleTimeout, err = duration(getenv, "AUTH_IDLE_TIMEOUT", 60*time.Minute)
	errs = append(errs, err)
	cfg.KeyRefreshInterval, err = duration(getenv, "GATEWAY_KEY_REFRESH_INTERVAL", 5*time.Minute)
	errs = append(errs, err)
	cfg.MaxBodyBytes = 1 << 20
	if raw := getenv("GATEWAY_MAX_BODY_BYTES"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n <= 0 {
			errs = append(errs, fmt.Errorf("GATEWAY_MAX_BODY_BYTES: not a positive number: %q", raw))
		}
		cfg.MaxBodyBytes = n
	}
	for _, p := range strings.Split(getenv("GATEWAY_TRUSTED_PROXIES"), ",") {
		if p = strings.TrimSpace(p); p != "" {
			cfg.TrustedProxies = append(cfg.TrustedProxies, p)
		}
	}
	return cfg, errors.Join(errs...)
}

func projectURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, errors.New("PROJECT_URL is required (public address of the project, e.g. https://app.example)")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("PROJECT_URL: not an http(s) address: %q", raw)
	}
	return u, nil
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func duration(getenv func(string) string, variable string, def time.Duration) (time.Duration, error) {
	raw := getenv(variable)
	if raw == "" {
		return def, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return def, fmt.Errorf("%s: not a positive duration (e.g. 60m): %q", variable, raw)
	}
	return d, nil
}
