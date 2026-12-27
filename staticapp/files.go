package staticapp

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strings"
)

const (
	forever    = "public, max-age=31536000, immutable"
	revalidate = "no-cache"
	// minCompressed: below about 1 KB the overhead outweighs the saving.
	minCompressed = 1024
)

// hashedName is a file the build names after its content (main-5XKQ2ABC.js): it never changes under this name. The hash is
// written in base32.
var hashedName = regexp.MustCompile(`-([2-7A-Z]{8})\.[0-9a-z.]+$`)

// hashedPart is a part of the app that is loaded later (chunk-7x2LAd_t.js), whose hash the build may write in base64.
var hashedPart = regexp.MustCompile(`^chunk-[0-9A-Za-z_-]{8}\.js(\.map)?$`)

// isHashed tells whether the name carries a hash; digits alone are a date (plan-20261226.pdf).
func isHashed(name string) bool {
	if hashedPart.MatchString(path.Base(name)) {
		return true
	}
	match := hashedName.FindStringSubmatch(name)
	return match != nil && strings.Trim(match[1], "234567") != ""
}

// contentTypes are the ones the standard library does not know without the tables of the system.
var contentTypes = map[string]string{
	".ico":         "image/x-icon",
	".map":         "application/json",
	".txt":         "text/plain; charset=utf-8",
	".webmanifest": "application/manifest+json",
	".woff2":       "font/woff2",
}

// file is a file of the app, ready to be served.
type file struct {
	content      []byte
	compressed   []byte // nil: not worth it
	contentType  string
	cacheControl string
	tag          string
}

// load reads every file of the app, by URL path. A link to a file is read, a link to a folder skipped: a mounted volume
// keeps such links for itself.
func load(files fs.FS) (map[string]file, error) {
	loaded := map[string]file{}
	err := fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		target, err := fs.Stat(files, name)
		if err != nil || target.IsDir() {
			return err
		}
		content, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		loaded["/"+name], err = newFile(name, content)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("read the app: %w", err)
	}
	return loaded, nil
}

func newFile(name string, content []byte) (file, error) {
	sum := sha256.Sum256(content)
	f := file{content: content, contentType: contentType(name, content), cacheControl: revalidate, tag: hex.EncodeToString(sum[:16])}
	if isHashed(name) {
		f.cacheControl = forever
	}
	if len(content) < minCompressed || !isText(f.contentType) {
		return f, nil
	}
	var packed bytes.Buffer
	writer, err := gzip.NewWriterLevel(&packed, gzip.BestCompression)
	if err != nil {
		return f, err
	}
	if _, err := writer.Write(content); err != nil {
		return f, err
	}
	if err := writer.Close(); err != nil {
		return f, err
	}
	f.compressed = packed.Bytes()
	return f, nil
}

func contentType(name string, content []byte) string {
	extension := path.Ext(name)
	if known, ok := contentTypes[extension]; ok {
		return known
	}
	if known := mime.TypeByExtension(extension); known != "" {
		return known
	}
	return http.DetectContentType(content)
}

func isText(contentType string) bool {
	for _, part := range []string{"text/", "javascript", "json", "xml"} {
		if strings.Contains(contentType, part) {
			return true
		}
	}
	return false
}
