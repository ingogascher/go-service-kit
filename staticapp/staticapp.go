// Package staticapp serves a built single-page app: its files, and the page of the app for every path that is a page.
// The command static-app is the whole server of a frontend; it logs after the log contract and continues the trace of
// the gateway in front of it.
package staticapp

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
)

const (
	indexFile = "index.html"
	// policy lets the browser load everything only from the address of the app. Styles may stand in the page: frameworks
	// insert the styles of a component when they show it. Scripts may not.
	policy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; " +
		"object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"
)

// hostName is a plain name with at least one dot: nothing in it can end a directive or stand for more than one host.
var hostName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

// site is the app in memory.
type site struct {
	files    map[string]file // by URL path
	index    file
	notPages []string
}

// Handler serves the app in files, read once; notPages are the paths (with everything below) that never answer with
// its page. A path whose last part has an extension is a file, every other one a page. GET /healthz answers 200.
// The browser may also load audio and video, nothing else, from mediaHosts over https (video.example.org).
func Handler(files fs.FS, notPages []string, mediaHosts ...string) (http.Handler, error) {
	for _, p := range notPages {
		if !strings.HasPrefix(p, "/") || p != path.Clean(p) || p == "/" {
			return nil, fmt.Errorf("path %q that is no page: it begins with / and does not end with it", p)
		}
	}
	allowed, err := policyWith(mediaHosts)
	if err != nil {
		return nil, err
	}
	loaded, err := load(files)
	if err != nil {
		return nil, err
	}
	index, ok := loaded["/"+indexFile]
	if !ok {
		return nil, errors.New("the app has no " + indexFile)
	}
	s := &site{files: loaded, index: index, notPages: notPages}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /", s.serve)
	return withSecurityHeaders(allowed, mux), nil
}

// policyWith is the policy that also lets audio and video come from these hosts.
func policyWith(mediaHosts []string) (string, error) {
	if len(mediaHosts) == 0 {
		return policy, nil
	}
	allowed := policy + "; media-src 'self'"
	for _, host := range mediaHosts {
		if !hostName.MatchString(host) {
			return "", fmt.Errorf("media host %q: it is a plain name like video.example.org", host)
		}
		allowed += " https://" + host
	}
	return allowed, nil
}

func withSecurityHeaders(policy string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", policy)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func (s *site) serve(w http.ResponseWriter, r *http.Request) {
	f, ok := s.files[r.URL.Path]
	switch {
	case ok:
	case s.isPage(r.URL.Path):
		f = s.index
	default:
		http.NotFound(w, r)
		return
	}
	f.serve(w, r)
}

func (s *site) isPage(p string) bool {
	for _, not := range s.notPages {
		if p == not || strings.HasPrefix(p, not+"/") {
			return false
		}
	}
	return path.Ext(p) == ""
}

// serve answers with the file, compressed if the client takes it; an unchanged file is a 304.
func (f file) serve(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", f.contentType)
	h.Set("Cache-Control", f.cacheControl)
	content, tag := f.content, f.tag
	if f.compressed != nil {
		h.Add("Vary", "Accept-Encoding")
		if acceptsGzip(r) {
			h.Set("Content-Encoding", "gzip")
			content, tag = f.compressed, f.tag+"-gzip"
		}
	}
	h.Set("ETag", `"`+tag+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(content))
}

// acceptsGzip reads Accept-Encoding; a coding with q=0 is refused.
func acceptsGzip(r *http.Request) bool {
	for _, coding := range strings.Split(strings.Join(r.Header.Values("Accept-Encoding"), ","), ",") {
		name, quality, _ := strings.Cut(strings.ReplaceAll(coding, " ", ""), ";")
		if strings.EqualFold(name, "gzip") {
			return strings.Trim(strings.TrimPrefix(quality, "q="), "0.") != "" || quality == ""
		}
	}
	return false
}
