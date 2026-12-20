package build

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// VueSSROptions selects one Node-side Vue SSR build run.
type VueSSROptions struct {
	// Entry is the .vue view to compile. Only <script setup> SFCs
	// are supported (see vue.mjs).
	Entry string
	// Plugin is the plugin id baked into the client mount default
	// and recorded in the descriptor.
	Plugin string
	// View is the name the server bundle registers the view under
	// (globalThis.__sheidanViews[View]). Empty means the entry
	// file's base name without the .vue suffix.
	View string
	// Out is the directory that receives server.js (IIFE, for the
	// Sobek pool), client.js (ESM), and descriptor.json. It is
	// created when missing.
	Out string
	// Node is the Node executable to run; empty means "node" on PATH.
	Node string
}

// BuildVueSSR runs vue-ssr.mjs for opts.Entry, writing server.js,
// client.js, and descriptor.json into opts.Out, and returns the
// validated descriptor. The Node dependencies (vue,
// @vue/compiler-sfc, @vue/server-renderer, pinia, esbuild) must
// be installed first with `pnpm install --dir internal/build`.
func BuildVueSSR(ctx context.Context, opts VueSSROptions) (*Descriptor, error) {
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
	if filepath.Ext(entry) != ".vue" && filepath.Ext(entry) != ".Vue" {
		return nil, fmt.Errorf("build: entry %s is not a .vue file", entry)
	}
	out, err := filepath.Abs(opts.Out)
	if err != nil {
		return nil, fmt.Errorf("build: out %q: %w", opts.Out, err)
	}
	dir, err := packageDir()
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(dir, "node_modules", "@vue", "compiler-sfc", "package.json")); err != nil {
		return nil, fmt.Errorf("build: Node dependencies are not installed in %s: run `pnpm install --dir %s` first", dir, dir)
	}
	node := opts.Node
	if node == "" {
		node = "node"
	}
	args := []string{filepath.Join(dir, "vue-ssr.mjs"), "--entry", entry}
	if opts.Plugin != "" {
		args = append(args, "--plugin", opts.Plugin)
	}
	if opts.View != "" {
		args = append(args, "--view", opts.View)
	}
	args = append(args, "--out", out)
	cmd := exec.CommandContext(ctx, node, args...)
	cmd.Dir = dir
	combined, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("build: node vue-ssr.mjs: %w\n%s", err, combined)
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
