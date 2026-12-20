// Command sheidan is the Sheidan CLI: it scaffolds projects,
// generates plugin registries and bundles, and boots hosts.
//
// Exit codes are stable and documented for TASK-016:
//
//	0 success
//	1 operational error (bad config, refused overwrite, build or
//	  boot failure)
//	2 usage error (unknown subcommand, wrong argument count, bad
//	  flag, or invalid project name)
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
)

// Exit codes returned by run and passed to os.Exit by main.
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

// usageText is printed for help and for usage errors. Keep it in
// sync with the subcommand handlers below.
const usageText = `Usage: sheidan <command> [arguments]

Commands:
  new <name>   Scaffold a new Sheidan project in ./<name>.
  build [dir]  Generate internal/plugins/registry_gen.go from the
               plugins in <dir>/plugins and write client/server
               bundles under <dir>/dist (default dir: .).
  run [dir]    Load <dir>/sheidan.yaml and serve the host
               (default dir: .).
  help         Print this usage text.

Exit codes: 0 success, 1 error, 2 usage error.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run dispatches one CLI invocation and returns its exit code.
// stdout receives normal output, stderr diagnostics and usage.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return exitUsage
	}
	switch args[0] {
	case "help", "-h", "--help":
		if len(args) != 1 {
			fmt.Fprintf(stderr, "sheidan: %s takes no arguments\n", args[0])
			fmt.Fprint(stderr, usageText)
			return exitUsage
		}
		fmt.Fprint(stdout, usageText)
		return exitOK
	case "new":
		return newCmd(args[1:], stdout, stderr)
	case "build":
		return buildCmd(context.Background(), args[1:], stdout, stderr)
	case "run":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return runCmd(ctx, args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "sheidan: unknown subcommand %q\n", args[0])
		fmt.Fprint(stderr, usageText)
		return exitUsage
	}
}
