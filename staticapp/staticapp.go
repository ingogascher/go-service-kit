// Package staticapp serves a built single-page app: its files, and the page of the app for every path that is a page.
package staticapp

import (
	"io/fs"
	"net/http"
)

// Handler serves the app in files; notPages are the paths (with everything below) that never answer with its page.
func Handler(files fs.FS, notPages []string) (http.Handler, error) { panic("not implemented") }

// Main is the command: serve (the default) or healthcheck. It does not return.
func Main() { panic("not implemented") }
