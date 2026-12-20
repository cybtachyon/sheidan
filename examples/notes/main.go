// Command notes is the runnable Sheidan example app: it loads
// sheidan.yaml, builds the notes plugin's bundles, and serves SSR
// pages plus JSON CRUD endpoints in monolith mode with no external
// services. Run it from this directory with `go run .`, or from the
// repository root with `go run ./examples/notes`.
package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/cybtachyon/sheidan/config"
	"github.com/cybtachyon/sheidan/examples/notes/app"
	"github.com/gin-gonic/gin"
)

func main() {
	gin.SetMode(gin.ReleaseMode)
	configPath := findConfig()
	cfg, err := config.Load(configPath)
	if err != nil {
		log.Fatalf("load sheidan.yaml: %v", err)
	}
	// A relative file: DSN in sheidan.yaml is relative to the config
	// file, not the working directory, so `go run ./examples/notes`
	// from the repo root and `go run .` from here open the same
	// database. SHEIDAN_DB overrides are left exactly as given.
	if os.Getenv("SHEIDAN_DB") == "" {
		if dir := filepath.Dir(configPath); dir != "." && strings.HasPrefix(cfg.DB.DSN, "file:") {
			if rest := strings.TrimPrefix(cfg.DB.DSN, "file:"); !filepath.IsAbs(rest) && rest != ":memory:" {
				cfg.DB.DSN = "file:" + filepath.Join(dir, rest)
			}
		}
	}
	sourceDir := sourceDir()
	notesApp, err := app.New(cfg, app.Options{
		PluginDir: filepath.Join(sourceDir, "plugin"),
		DistDir:   filepath.Join(sourceDir, "dist"),
	})
	if err != nil {
		log.Fatalf("build notes app: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := notesApp.Serve(ctx); err != nil {
		log.Fatalf("serve: %v", err)
	}
}

// findConfig returns ./sheidan.yaml when present, else the
// sheidan.yaml beside this source file, so the example runs from
// either the repo root or its own directory.
func findConfig() string {
	if _, err := os.Stat("sheidan.yaml"); err == nil {
		return "sheidan.yaml"
	}
	return filepath.Join(sourceDir(), "sheidan.yaml")
}

// sourceDir returns the directory containing this file
// (examples/notes), whether built or run via `go run`.
func sourceDir() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "."
	}
	return filepath.Dir(file)
}
