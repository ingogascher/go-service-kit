package overview

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"strings"
	"testing/fstest"
	"time"

	"github.com/ingogascher/go-service-kit/auth/events"
	"github.com/ingogascher/go-service-kit/rabbitmqsetup"
)

// ModulePath is the module go-service-kit: its packages count as Go building blocks, like a copy under bausteine/
// did in projects before the module.
const ModulePath = "github.com/ingogascher/go-service-kit"

// moduleAuth is the auth part of the module; a service whose command imports it is the module's auth service.
const moduleAuth = ModulePath + "/auth"

// projectMigrations is where the auth service of a project keeps its own migrations (auth.Options.Migrations), in the
// directory of its command.
const projectMigrations = "migrations"

// buildingBlock is the Go building block an import path names ("messaging"), "" for none: a package of the module
// or of the copy bausteine/ of projects before the module.
func buildingBlock(imp string) string {
	for _, prefix := range []string{ModulePath + "/", "bausteine/"} {
		if rest, ok := strings.CutPrefix(imp, prefix); ok {
			block, _, _ := strings.Cut(rest, "/")
			return block
		}
	}
	return ""
}

// isTokencheck: the import path is the package tokencheck of the module or of the copy bausteine/.
func isTokencheck(imp string) bool {
	return buildingBlock(imp) == "tokencheck" && path.Base(imp) == "tokencheck"
}

// usesModuleAuth: a Go file of the command imports the auth part of the module.
func usesModuleAuth(fsys fs.FS, command string) bool {
	files, _ := fs.Glob(fsys, path.Join("cmd", command, "*.go"))
	for _, f := range files {
		raw, err := fs.ReadFile(fsys, f)
		if err == nil && bytes.Contains(raw, []byte(`"`+moduleAuth+`"`)) {
			return true
		}
	}
	return false
}

// moduleDir is the directory of the module version the repository at root builds with (go list: a replace or the
// module cache).
func moduleDir(root string) (string, error) {
	cmd := exec.CommandContext(context.Background(), "go", "list", "-m", "-json", ModulePath)
	cmd.Dir = root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("übersicht: Modul %s nicht gefunden (go list): %w: %s", ModulePath, err, strings.TrimSpace(stderr.String()))
	}
	var m struct{ Dir string }
	if err := json.Unmarshal(out, &m); err != nil || m.Dir == "" {
		return "", fmt.Errorf("übersicht: Modul %s ist nicht heruntergeladen (go mod download)", ModulePath)
	}
	return m.Dir, nil
}

// overlay serves internal/ from the auth part of the module and everything else from the repository.
type overlay struct {
	repo, module fs.FS
}

func (o overlay) Open(name string) (fs.File, error) {
	if name == "internal" || strings.HasPrefix(name, "internal/") {
		return o.module.Open(name)
	}
	return o.repo.Open(name)
}

// moduleAuthView is the repository of an auth service from the module as the reader of a service sees it: the slices
// and shared packages of the module's auth part under internal/, its route table under internal/app, its migrations
// and those of the project (cmd/<command>/migrations) under internal/.
func moduleAuthView(repo fs.FS, root, command string) (fs.FS, error) {
	dir, err := moduleDir(root)
	if err != nil {
		return nil, err
	}
	auth := os.DirFS(path.Join(dir, "auth"))
	view := fstest.MapFS{}
	add := func(from fs.FS, src, dst string) error {
		raw, err := fs.ReadFile(from, src)
		if err != nil {
			return err
		}
		view[dst] = &fstest.MapFile{Data: raw, Mode: 0o444, ModTime: time.Time{}}
		return nil
	}
	top, _ := fs.Glob(auth, "*.go")
	for _, f := range top {
		if !strings.HasSuffix(f, "_test.go") {
			if err := add(auth, f, "internal/app/"+f); err != nil {
				return nil, err
			}
		}
	}
	err = fs.WalkDir(auth, "internal", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		return add(auth, p, p)
	})
	if err != nil {
		return nil, err
	}
	own, _ := fs.Glob(repo, path.Join("cmd", command, projectMigrations, "*"))
	for _, f := range own {
		if !isMigration(f) {
			continue
		}
		if err := add(repo, f, "internal/project/migrations/"+path.Base(f)); err != nil {
			return nil, err
		}
	}
	return overlay{repo: repo, module: view}, nil
}

// withModuleEvents adds the events of the module's auth part, sent by the service, that the registry does not name.
func withModuleEvents(r rabbitmqsetup.Registry, service string) rabbitmqsetup.Registry {
	out := rabbitmqsetup.Registry{Events: maps.Clone(r.Events)}
	if out.Events == nil {
		out.Events = map[string]rabbitmqsetup.Entry{}
	}
	for _, name := range events.Names {
		if _, ok := out.Events[name]; !ok {
			out.Events[name] = rabbitmqsetup.Entry{Publisher: service}
		}
	}
	return out
}

// moduleEventSchemas are the event schemas of the module where the reader of a service looks for those of the
// contract repository.
func moduleEventSchemas() fs.FS {
	view := fstest.MapFS{}
	names, _ := fs.Glob(events.Files, "*.schema.json")
	for _, n := range names {
		raw, _ := fs.ReadFile(events.Files, n) // embedded: cannot fail
		view[path.Join(contractDir, "events", n)] = &fstest.MapFile{Data: raw, Mode: 0o444}
	}
	return view
}
