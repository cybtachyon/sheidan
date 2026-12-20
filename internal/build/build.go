package build

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// Options selects one Node-side build run.
type Options struct {
	// Entry is the TS/TSX/Vue entry point to split into client and
	// server bundles.
	Entry string
	// Plugin is the plugin id baked into RPC subjects and recorded
	// in the descriptor; empty means subjects are "<Class>.<method>".
	Plugin string
	// Out is the directory that receives client.js, server.js, and
	// descriptor.json. It is created when missing.
	Out string
	// Node is the Node executable to run; empty means "node" on PATH.
	Node string
}

// Build runs build.mjs for opts.Entry, writing client.js,
// server.js, and descriptor.json into opts.Out, and returns the
// validated descriptor. The Node dependencies (esbuild and
// typescript) must be installed first with
// `pnpm install --dir internal/build`; a missing install is
// reported before any build is attempted.
func Build(ctx context.Context, opts Options) (*Descriptor, error) {
	if opts.Entry == "" {
		return nil, fmt.Errorf("build: Entry is required")
	}
	if opts.Out == "" {
		return nil, fmt.Errorf("build: Out is required")
	}
	entry, err := filepath.Abs(opts.Entry)
	if err != nil {
		return nil, fmt.Errorf("build: entry %q: %w", opts.Entry, err)
	}
	if st, err := os.Stat(entry); err != nil || st.IsDir() {
		return nil, fmt.Errorf("build: entry %s does not exist", entry)
	}
	out, err := filepath.Abs(opts.Out)
	if err != nil {
		return nil, fmt.Errorf("build: out %q: %w", opts.Out, err)
	}
	dir, err := packageDir()
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(dir, "node_modules", "esbuild", "package.json")); err != nil {
		return nil, fmt.Errorf("build: Node dependencies are not installed in %s: run `pnpm install --dir %s` first", dir, dir)
	}
	node := opts.Node
	if node == "" {
		node = "node"
	}
	args := []string{filepath.Join(dir, "build.mjs"), "--entry", entry}
	if opts.Plugin != "" {
		args = append(args, "--plugin", opts.Plugin)
	}
	args = append(args, "--out", out)
	cmd := exec.CommandContext(ctx, node, args...)
	cmd.Dir = dir
	combined, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("build: node build.mjs: %w\n%s", err, combined)
	}
	data, err := os.ReadFile(filepath.Join(out, "descriptor.json"))
	if err != nil {
		return nil, fmt.Errorf("build: read descriptor.json: %w", err)
	}
	descriptor, err := ParseDescriptor(data)
	if err != nil {
		return nil, err
	}
	return descriptor, nil
}

// packageDir returns the directory containing this package's
// build.mjs, resolved from the source file location.
func packageDir() (string, error) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "", fmt.Errorf("build: cannot locate package directory")
	}
	return filepath.Dir(file), nil
}
