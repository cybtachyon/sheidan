package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"text/template"
)

// The embedded template below is a minimal placeholder, written
// before examples/notes (TASK-013/014) existed: a Go module, a
// monolith sheidan.yaml, and a main that boots sheidan.New, plus
// one valid TS plugin. TASK-014 must regenerate/refresh this
// template from the finished examples/notes example. Until then
// the scaffolded README carries the same handoff note, so a
// project generated here is honestly described as a bootable
// skeleton, not the notes app.

// projectNamePattern restricts project names to a single path
// element that is also usable as a plugin id and a module path
// element: starting with a letter or digit, then letters, digits,
// '.', '_' or '-'.
var projectNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// templateData is substituted into every scaffolded file.
type templateData struct {
	// Name is the project name, e.g. "myapp".
	Name string
	// Module is the scaffolded Go module path, "example.com/<Name>".
	Module string
	// PluginID is the scaffolded plugin's id, equal to Name.
	PluginID string
	// SheidanPath is the sheidan checkout the scaffolded go.mod
	// replaces the framework module with, or "" when this binary
	// was not built from a checkout (then `go mod tidy` must fetch
	// a published sheidan version).
	SheidanPath string
}

// HasSheidanPath reports whether the template should emit a
// replace directive.
func (d templateData) HasSheidanPath() bool { return d.SheidanPath != "" }

// templateFile is one scaffolded file: a slash-separated relative
// path and its template body.
type templateFile struct {
	path string
	body string
}

// newCmd scaffolds a project named args[0] in ./<name>. It refuses
// to overwrite a non-empty directory or a regular file, returns
// exitUsage for a missing, extra, or invalid name, and exitError
// when writing fails.
func newCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintf(stderr, "Usage: sheidan new <name>\n")
		return exitUsage
	}
	name := args[0]
	if !projectNamePattern.MatchString(name) {
		fmt.Fprintf(stderr, "sheidan new: invalid project name %q: want a single path element of letters, digits, '.', '_' or '-', starting with a letter or digit\n", name)
		return exitUsage
	}
	target := name
	created := false
	if info, err := os.Stat(target); err == nil {
		if !info.IsDir() {
			fmt.Fprintf(stderr, "sheidan new: %s exists and is not a directory; refusing to overwrite\n", target)
			return exitError
		}
		entries, err := os.ReadDir(target)
		if err != nil {
			fmt.Fprintf(stderr, "sheidan new: read %s: %v\n", target, err)
			return exitError
		}
		if len(entries) > 0 {
			fmt.Fprintf(stderr, "sheidan new: %s already exists and is not empty; refusing to overwrite\n", target)
			return exitError
		}
	} else if os.IsNotExist(err) {
		created = true
	} else {
		fmt.Fprintf(stderr, "sheidan new: stat %s: %v\n", target, err)
		return exitError
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		fmt.Fprintf(stderr, "sheidan new: create %s: %v\n", target, err)
		return exitError
	}
	data := templateData{
		Name:        name,
		Module:      "example.com/" + name,
		PluginID:    name,
		SheidanPath: sheidanCheckoutRoot(),
	}
	if err := scaffold(target, data); err != nil {
		if created {
			// A failed scaffold must not leave a half-written
			// project behind. Best effort: the original error
			// is what matters.
			_ = os.RemoveAll(target)
		}
		fmt.Fprintf(stderr, "sheidan new: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "created %s\n", name)
	fmt.Fprintf(stdout, "next steps:\n  cd %s\n  go mod tidy\n  go build ./...\n  sheidan build\n  sheidan run\n", name)
	return exitOK
}

// scaffold writes every template file under target.
func scaffold(target string, data templateData) error {
	for _, f := range templateFiles(data) {
		path := filepath.Join(target, filepath.FromSlash(f.path))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return fmt.Errorf("create %s: %w", filepath.Dir(path), err)
		}
		rendered, err := renderTemplate(f.path, f.body, data)
		if err != nil {
			return err
		}
		if err := os.WriteFile(path, rendered, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", path, err)
		}
	}
	return nil
}

func renderTemplate(name, body string, data templateData) ([]byte, error) {
	tmpl, err := template.New(name).Option("missingkey=error").Parse(body)
	if err != nil {
		return nil, fmt.Errorf("template %s: %w", name, err)
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("template %s: %w", name, err)
	}
	return buf.Bytes(), nil
}

// sheidanCheckoutRoot returns the absolute path of the sheidan
// checkout this binary was built from, verified by its go.mod,
// or "" when no such checkout can be located (for example an
// installed binary). The scaffolded go.mod uses it as a replace
// target so a freshly scaffolded project builds before sheidan
// has a published version.
func sheidanCheckoutRoot() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return ""
	}
	// This file lives in <root>/cmd/sheidan/new.go.
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil || !bytes.Contains(data, []byte("module github.com/cybtachyon/sheidan")) {
		return ""
	}
	// go.mod replace directives use forward slashes on every OS.
	return filepath.ToSlash(root)
}

// templateFiles returns the scaffold in deterministic order.
func templateFiles(data templateData) []templateFile {
	return []templateFile{
		{path: "go.mod", body: goModTemplate},
		{path: "sheidan.yaml", body: sheidanYAMLTemplate},
		{path: "main.go", body: mainGoTemplate},
		{path: ".gitignore", body: gitignoreTemplate},
		{path: "README.md", body: readmeTemplate},
		{path: "plugins/" + data.PluginID + "/sheidan.plugin.yaml", body: pluginYAMLTemplate},
		{path: "plugins/" + data.PluginID + "/src/systems/hello.ts", body: helloTSTemplate},
		{path: "plugins/" + data.PluginID + "/src/components/.gitkeep", body: ""},
		{path: "plugins/" + data.PluginID + "/src/ui/.gitkeep", body: ""},
	}
}

const goModTemplate = `module {{.Module}}

go 1.27.5

require github.com/cybtachyon/sheidan v0.0.0
{{if .HasSheidanPath}}
// Generated by ` + "`sheidan new`" + ` from the checkout at {{.SheidanPath}}.
// Remove this replace once sheidan is fetched as a published version.
replace github.com/cybtachyon/sheidan => {{.SheidanPath}}
{{end}}
`

const sheidanYAMLTemplate = `# Sheidan host configuration for this project. Monolith mode runs
# with no external services: an embedded NATS server and a local
# SQLite file. Run with ` + "`sheidan run`" + `.
mode: monolith
address: 127.0.0.1
port: 8080

roles:
  gateway: true
  ecs_worker: true
  persister: true

db:
  dsn: file:./data/sheidan.db

debug: false
`

const mainGoTemplate = `// Command {{.Name}} is the Sheidan host for this project: it loads
// sheidan.yaml, builds the host with sheidan.New, and serves until
// interrupted.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/cybtachyon/sheidan"
	"github.com/cybtachyon/sheidan/config"
	"github.com/gin-gonic/gin"
)

func main() {
	gin.SetMode(gin.ReleaseMode)
	cfg, err := config.Load("sheidan.yaml")
	if err != nil {
		log.Fatalf("load sheidan.yaml: %v", err)
	}
	host, err := sheidan.New(cfg, sheidan.Options{})
	if err != nil {
		log.Fatalf("build host: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := host.Run(ctx); err != nil {
		log.Fatalf("serve: %v", err)
	}
}
`

const gitignoreTemplate = `data/
*.db
*.db-shm
*.db-wal
dist/
node_modules/
`

const pluginYAMLTemplate = `# Plugin manifest for the "{{.PluginID}}" plugin. ` + "`sheidan build`" + `
# scans plugins/ and generates internal/plugins/registry_gen.go
# from manifests like this one.
id: {{.PluginID}}
version: 0.1.0
permissions:
  natsSubscribe:
    - {{.PluginID}}.>
systems:
  - name: Hello
    entry: ./src/systems/hello.ts
    mode: onDemand
`

const helloTSTemplate = `import { Component, sync, server, client } from '@sheidan/core';

// Hello is the starter component scaffolded by ` + "`sheidan new`" + `.
// ` + "`sheidan build`" + ` splits it into client and server bundles.
@Component({ schemaVersion: 1 })
export class Hello {
  @sync({ persist: true }) greeting: string = 'hello';

  greet(name: string) {
    synced: {
      this.greeting = ` + "`hello, ${name}`" + `;
    }
    server: {
      console.log('greet', name);
    }
    client: {
      console.log('greet (client)', name);
    }
  }
}
`

const readmeTemplate = `# {{.Name}}

A Sheidan project scaffolded with ` + "`sheidan new {{.Name}}`" + `.

> **Template status (TASK-012 placeholder).** This scaffold is a
> minimal template written before ` + "`examples/notes`" + ` (TASK-013/014)
> existed: a Go module, a monolith ` + "`sheidan.yaml`" + `, a main that
> boots ` + "`sheidan.New`" + `, and one starter plugin. TASK-014 must
> regenerate/refresh this template from the finished
> ` + "`examples/notes`" + ` example. Until then, treat this as a bootable
> skeleton, not the notes app.

## Run

` + "```sh" + `
go mod tidy
go build ./...
sheidan build
sheidan run
` + "```" + `

## Layout

| Path | Purpose |
| --- | --- |
| ` + "`main.go`" + ` | Boots the host from ` + "`sheidan.yaml`" + `. |
| ` + "`sheidan.yaml`" + ` | Host configuration (monolith by default). |
| ` + "`plugins/{{.PluginID}}/`" + ` | Starter plugin: manifest, systems, components, UI. |
| ` + "`internal/plugins/registry_gen.go`" + ` | Generated by ` + "`sheidan build`" + `; do not edit. |
| ` + "`dist/<plugin>/<system>/`" + ` | Generated client/server bundles from ` + "`sheidan build`" + `. |
`
