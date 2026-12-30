package staticapp_test

import (
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ingogascher/go-service-kit/staticapp"
)

const (
	page       = "<!doctype html><title>App</title>"
	hashedFile = "/main-5XKQ2ABC.js"
	hashedPart = "/chunk-7x2LAd_t.js"
	fixedFile  = "/appearance.js"
	forever    = "public, max-age=31536000, immutable"
	revalidate = "no-cache"
)

var script = strings.Repeat("console.log('app');\n", 200)

func builtApp() fstest.MapFS {
	return fstest.MapFS{
		"index.html":        {Data: []byte(page)},
		hashedFile[1:]:      {Data: []byte(script)},
		hashedPart[1:]:      {Data: []byte(script)},
		fixedFile[1:]:       {Data: []byte(script)},
		"media/icon.svg":    {Data: []byte("<svg/>")},
		"plan-20261226.txt": {Data: []byte("plan")},
	}
}

// Frontend 001 TC-036 — pages, files and paths that are neither.
func TestPagesFilesAndPathsThatAreNeither(t *testing.T) {
	cases := []struct {
		name         string
		method, path string
		gzip         bool
		wantStatus   int
		wantBody     string // "": not the page of the app
		wantCache    string // "": not checked
	}{
		{"start page", http.MethodGet, "/", false, http.StatusOK, page, revalidate},
		{"unknown page", http.MethodGet, "/unbekannt", false, http.StatusOK, page, revalidate},
		{"unknown page below a folder of files", http.MethodGet, "/media/unbekannt", false, http.StatusOK, page, revalidate},
		{"file with a hash in its name", http.MethodGet, hashedFile, false, http.StatusOK, script, forever},
		{"part of the app that is loaded later, with a hash of another kind", http.MethodGet, hashedPart, false, http.StatusOK, script, forever},
		{"file with a hash, compressed", http.MethodGet, hashedFile, true, http.StatusOK, script, forever},
		{"file without a hash", http.MethodGet, fixedFile, false, http.StatusOK, script, revalidate},
		{"file with a date in its name", http.MethodGet, "/plan-20261226.txt", false, http.StatusOK, "plan", revalidate},
		{"path that is no page", http.MethodGet, "/api", false, http.StatusNotFound, "", ""},
		{"below a path that is no page", http.MethodGet, "/api/x", false, http.StatusNotFound, "", ""},
		{"page whose name only begins like one", http.MethodGet, "/apiary", false, http.StatusOK, page, revalidate},
		{"missing file", http.MethodGet, "/fehlt.js", false, http.StatusNotFound, "", ""},
		{"no way to send something", http.MethodPost, "/", false, http.StatusMethodNotAllowed, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given
			handler, err := staticapp.Handler(builtApp(), []string{"/api"})
			if err != nil {
				t.Fatalf("given: %v", err)
			}
			r := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.gzip {
				r.Header.Set("Accept-Encoding", "gzip, br")
			}
			w := httptest.NewRecorder()

			// when
			handler.ServeHTTP(w, r)

			// then
			if w.Code != tc.wantStatus {
				t.Fatalf("status %d, want %d", w.Code, tc.wantStatus)
			}
			body := content(t, w, tc.gzip)
			if tc.wantBody != "" && body != tc.wantBody {
				t.Errorf("body %.60q, want %.60q", body, tc.wantBody)
			}
			if tc.wantBody == "" && strings.Contains(body, page) {
				t.Error("answered with the page of the app")
			}
			if got := w.Header().Get("Cache-Control"); tc.wantCache != "" && got != tc.wantCache {
				t.Errorf("Cache-Control %q, want %q", got, tc.wantCache)
			}
			if policy := w.Header().Get("Content-Security-Policy"); !strings.Contains(policy, "default-src 'self'") {
				t.Errorf("Content-Security-Policy %q", policy)
			}
		})
	}
}

// content is the body, unpacked; a compressed answer is required exactly when wanted.
func content(t *testing.T, w *httptest.ResponseRecorder, compressed bool) string {
	t.Helper()
	if got := w.Header().Get("Content-Encoding") == "gzip"; got != compressed {
		t.Fatalf("compressed %t, want %t", got, compressed)
	}
	if !compressed {
		return w.Body.String()
	}
	reader, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// Frontend 001 TC-036 — a link to a folder, as in a mounted volume, does not keep the app from starting.
func TestLinkToAFolderIsSkipped(t *testing.T) {
	// given
	app := builtApp()
	app["link"] = &fstest.MapFile{Data: []byte("media"), Mode: fs.ModeSymlink}

	// when
	_, err := staticapp.Handler(app, nil)

	// then
	if err != nil {
		t.Fatal(err)
	}
}

// Frontend 001 TC-036 — an app without its page does not start.
func TestAppWithoutItsPageIsAnError(t *testing.T) {
	// given
	app := builtApp()
	delete(app, "index.html")

	// when
	_, err := staticapp.Handler(app, nil)

	// then
	if err == nil || !strings.Contains(err.Error(), "index.html") {
		t.Fatalf("error %v, want one that names index.html", err)
	}
}

// Audio and video may come from the named hosts, everything else only from the address of the app.
func TestMediaHosts(t *testing.T) {
	cases := []struct {
		name  string
		hosts []string
		want  string // "": no directive of its own, so default-src applies
	}{
		{"none", nil, ""},
		{"two", []string{"video.example.org", "audio.example.org"}, "media-src 'self' https://video.example.org https://audio.example.org"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// given
			handler, err := staticapp.Handler(builtApp(), nil, tc.hosts...)
			if err != nil {
				t.Fatalf("given: %v", err)
			}
			w := httptest.NewRecorder()

			// when
			handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))

			// then
			var got string
			for _, directive := range strings.Split(w.Header().Get("Content-Security-Policy"), "; ") {
				if strings.HasPrefix(directive, "media-src") {
					got = directive
				}
			}
			if got != tc.want {
				t.Errorf("media-src %q, want %q", got, tc.want)
			}
		})
	}
}

// What is no plain host name could loosen the policy, so the server does not start.
func TestMediaHostThatIsNone(t *testing.T) {
	for _, host := range []string{"", "*", "*.example.org", "https://video.example.org", "video.example.org/a", "a.example; script-src *", "video example.org"} {
		t.Run(host, func(t *testing.T) {
			// given
			app := builtApp()

			// when
			_, err := staticapp.Handler(app, nil, host)

			// then
			if err == nil {
				t.Errorf("host %q is taken", host)
			}
		})
	}
}
