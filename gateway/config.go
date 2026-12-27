package gateway

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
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
	cfg.TrustedProxies = entries(getenv("GATEWAY_TRUSTED_PROXIES"))
	cfg.AdditionalOrigins, err = additionalOrigins(getenv("GATEWAY_ADDITIONAL_ORIGINS"))
	errs = append(errs, err)
	return cfg, errors.Join(errs...)
}

// entries splits a comma-separated setting; blanks around an entry and empty places do not count.
func entries(raw string) []string {
	var list []string
	for entry := range strings.SplitSeq(raw, ",") {
		if entry = strings.TrimSpace(entry); entry != "" {
			list = append(list, entry)
		}
	}
	return list
}

// originForm is what a browser sends as origin: http(s), a host in ASCII or an IPv6 address, and at most a port.
var originForm = regexp.MustCompile(`^(?i)https?://([a-z0-9._-]+|\[[0-9a-f:.]+\])(:[1-9][0-9]{0,4})?$`)

// defaultPorts are the ports a browser leaves out of an origin.
var defaultPorts = map[string]string{"http": "80", "https": "443"}

// additionalOrigins reads the comma-separated origins. An entry of another form would never match and only show up as a
// refused login, so it is an error.
func additionalOrigins(raw string) ([]*url.URL, error) {
	var origins []*url.URL
	var errs []error
	for _, entry := range entries(raw) {
		u, err := url.Parse(entry)
		if err != nil || !originForm.MatchString(entry) || u.Port() == defaultPorts[u.Scheme] {
			errs = append(errs, fmt.Errorf("GATEWAY_ADDITIONAL_ORIGINS: not an origin as a browser sends it (http(s)://host[:port], without a default port, a path or a wildcard, a host with umlauts as xn--…): %q", entry))
			continue
		}
		origins = append(origins, u)
	}
	return origins, errors.Join(errs...)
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
