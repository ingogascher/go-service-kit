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
// start and the error names the variable. Each upstream (and always the auth service) has its address in
// <NAME>_URL (name in upper case, "-" as "_"; e.g. AUTH_SERVICE_URL), default http://<name>:8080.
func LoadConfig(getenv func(string) string, upstreams ...string) (Config, error) {
	var errs []error
	project, err := projectURL(getenv("PROJECT_URL"))
	if err != nil {
		errs = append(errs, err)
	}
	cfg := Config{ProjectURL: project, Upstreams: map[string]*url.URL{}, Issuer: orDefault(getenv("AUTH_TOKEN_ISSUER"), "auth-service")}
	seen := map[string]bool{}
	for _, name := range append([]string{UpstreamAuth}, upstreams...) {
		if seen[name] {
			continue
		}
		seen[name] = true
		variable := UpstreamVariable(name)
		raw := orDefault(getenv(variable), "http://"+name+":8080")
		u, err := url.Parse(raw)
		if err != nil || u.Scheme == "" || u.Hostname() == "" {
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
	cfg.AdditionalOrigins, err = additionalOrigins(getenv("GATEWAY_ADDITIONAL_ORIGINS"))
	errs = append(errs, err)
	return cfg, errors.Join(errs...)
}

// additionalOrigins reads the comma-separated origins. An entry no browser sends as origin would never match and only
// show up as a refused login, so it is an error.
func additionalOrigins(raw string) ([]*url.URL, error) {
	var origins []*url.URL
	var errs []error
	for entry := range strings.SplitSeq(raw, ",") {
		if entry = strings.TrimSpace(entry); entry == "" {
			continue
		}
		u, err := url.Parse(entry)
		if err != nil || !isOrigin(u) {
			errs = append(errs, fmt.Errorf("GATEWAY_ADDITIONAL_ORIGINS: not an origin (http(s)://host[:port], without a default port, a path or a wildcard): %q", entry))
			continue
		}
		origins = append(origins, u)
	}
	return origins, errors.Join(errs...)
}

// defaultPorts are the ports a browser leaves out of an origin.
var defaultPorts = map[string]string{"http": "80", "https": "443"}

// isOrigin tells whether the address consists of nothing but http(s), a host and a port other than the default one.
func isOrigin(u *url.URL) bool {
	port, web := defaultPorts[u.Scheme]
	bare := url.URL{Scheme: u.Scheme, Host: u.Host}
	return web && u.Hostname() != "" && u.Port() != port && !strings.Contains(u.Host, "*") && *u == bare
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

// UpstreamVariable is the environment variable with the address of an upstream service: AUTH_SERVICE_URL for
// auth-service.
func UpstreamVariable(name string) string {
	return strings.ToUpper(strings.ReplaceAll(name, "-", "_")) + "_URL"
}
