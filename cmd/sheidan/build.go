package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	buildpkg "github.com/cybtachyon/sheidan/internal/build"
	"github.com/cybtachyon/sheidan/plugin"
)

// buildUsage is the usage text for `sheidan build`.
const buildUsage = `Usage: sheidan build [-plugins <dir>] [-out <path>] [-dist <dir>] [-node <exe>] [dir]

Generate internal/plugins/registry_gen.go from the plugins in
<dir>/<plugins> (default plugins dir: plugins) and write each
system's client.js, server.js, and descriptor.json under
<dir>/<dist>/<plugin-id>/<system> (default dist dir: dist).
The registry file is written before any bundle is built, so a
bundle failure still leaves a current registry behind.
`

// bundleFunc splits one system entry into client/server bundles.
// It is a package variable so tests can substitute a fake; the
// default drives internal/build.Build (Node + esbuild, never the
// Go esbuild API).
var bundleFunc = func(ctx context.Context, node, entry, pluginID, out string) error {
	_, err := buildpkg.Build(ctx, buildpkg.Options{
		Entry:  entry,
		Plugin: pluginID,
		Out:    out,
		Node:   node,
	})
	return err
}

// buildCmd runs plugin.Build for the project's plugins and then
// bundles every declared system. It returns exitOK on success,
// exitError when codegen or a bundle fails, and exitUsage for bad
// flags or argument counts.
func buildCmd(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, buildUsage) }
	pluginsDir := fs.String("plugins", "plugins", "directory containing plugin subdirectories")
	out := fs.String("out", filepath.Join("internal", "plugins", "registry_gen.go"), "registry file to generate")
	dist := fs.String("dist", "dist", "directory that receives per-system bundles")
	node := fs.String("node", "", "Node executable (default: node on PATH)")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if fs.NArg() > 1 {
		fmt.Fprint(stderr, buildUsage)
		return exitUsage
	}
	dir := "."
	if fs.NArg() == 1 {
		dir = fs.Arg(0)
	}
	scanRoot := filepath.Join(dir, *pluginsDir)
	if info, err := os.Stat(scanRoot); err != nil || !info.IsDir() {
		fmt.Fprintf(stderr, "sheidan build: no plugins directory at %s (run in a sheidan project or pass -plugins)\n", scanRoot)
		return exitError
	}
	outPath := filepath.Join(dir, *out)
	if err := plugin.Build(scanRoot, outPath); err != nil {
		fmt.Fprintf(stderr, "sheidan build: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "sheidan: wrote %s\n", outPath)
	loaded, err := plugin.Scan(scanRoot)
	if err != nil {
		fmt.Fprintf(stderr, "sheidan build: %v\n", err)
		return exitError
	}
	for _, l := range loaded {
		for _, system := range l.Manifest.Systems {
			entry := filepath.Join(l.Dir, filepath.FromSlash(system.Entry))
			bundleOut := filepath.Join(dir, *dist, l.Manifest.ID, system.Name)
			if err := bundleFunc(ctx, *node, entry, l.Manifest.ID, bundleOut); err != nil {
				fmt.Fprintf(stderr, "sheidan build: bundle %s/%s: %v\n", l.Manifest.ID, system.Name, err)
				return exitError
			}
			fmt.Fprintf(stdout, "sheidan: bundled %s/%s to %s\n", l.Manifest.ID, system.Name, bundleOut)
		}
	}
	return exitOK
}
