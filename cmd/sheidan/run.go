package main

import (
	"context"
	"fmt"
	"io"
	"path/filepath"

	"github.com/cybtachyon/sheidan"
	"github.com/cybtachyon/sheidan/config"
)

// runUsage is the usage line for `sheidan run`.
const runUsage = "Usage: sheidan run [dir]\n\nLoad <dir>/sheidan.yaml (default dir: .) and serve the host.\n"

// runCmd loads sheidan.yaml from dir, builds the host with
// sheidan.New, and serves until ctx is done. It returns exitOK on a
// clean shutdown via ctx cancellation, exitError when the config,
// host construction, or serving fails, and exitUsage for bad
// arguments.
func runCmd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) > 1 {
		fmt.Fprint(stderr, runUsage)
		return exitUsage
	}
	dir := "."
	if len(args) == 1 {
		dir = args[0]
	}
	cfgPath := filepath.Join(dir, "sheidan.yaml")
	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Fprintf(stderr, "sheidan run: %v\n", err)
		return exitError
	}
	host, err := sheidan.New(cfg, sheidan.Options{})
	if err != nil {
		fmt.Fprintf(stderr, "sheidan run: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "sheidan: serving %s\n", cfg.Addr())
	if err := host.Run(ctx); err != nil {
		fmt.Fprintf(stderr, "sheidan run: %v\n", err)
		return exitError
	}
	return exitOK
}
