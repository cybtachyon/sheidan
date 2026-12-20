// Package build is the Go half of the TASK-007 AST splitting step.
//
// The splitting itself runs in Node: an esbuild JS plugin
// (plugin.mjs) driven by build.mjs rewrites TS/TSX/Vue sources for
// a client or a server target using the TypeScript compiler API,
// never the Go esbuild API. This package only orchestrates that
// Node build and validates the machine-readable descriptor it
// emits, so @sheidan/core (TASK-008) and the Vue SSR host
// (TASK-010) can consume the same metadata the bundles were
// generated from.
package build

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// DescriptorVersion is the only descriptor schema version the
// Node transform currently emits.
const DescriptorVersion = 1

// Descriptor is the machine-readable description of every
// @Component found in the sources a build processed, in source
// order. It is the JSON written to descriptor.json by build.mjs.
type Descriptor struct {
	// Version is the schema version; only DescriptorVersion is valid.
	Version int `json:"version"`
	// Plugin is the plugin id the build was invoked with, when any.
	Plugin string `json:"plugin,omitempty"`
	// Components are the @Component classes in source order.
	Components []Component `json:"components"`
}

// Component describes one @Component class: its fields by
// visibility and its methods by labeled-block layout.
type Component struct {
	// Name is the exported class name.
	Name string `json:"name"`
	// SchemaVersion is the @Component schemaVersion, defaulting to 1.
	SchemaVersion int `json:"schemaVersion"`
	// Fields are the visibility-decorated fields in declaration order.
	Fields []Field `json:"fields"`
	// Methods are the class methods in declaration order.
	Methods []Method `json:"methods"`
}

// Field describes one @sync / @server / @client field.
type Field struct {
	// Name is the field identifier.
	Name string `json:"name"`
	// Type is the TypeScript type annotation, empty when the source
	// omitted one (only possible for @server and @client fields).
	Type string `json:"type"`
	// Visibility is "sync", "server", or "client".
	Visibility string `json:"visibility"`
	// Persist reports persist:true in the decorator; always false
	// for @client fields.
	Persist bool `json:"persist"`
}

// Method describes one class method and its labeled blocks.
type Method struct {
	// Name is the method name.
	Name string `json:"name"`
	// Async reports whether the method is declared async.
	Async bool `json:"async"`
	// Blocks are the synced:/server:/client: blocks in source order.
	Blocks []Block `json:"blocks"`
}

// Block describes one labeled block inside a method.
type Block struct {
	// Kind is "synced", "server", or "client".
	Kind string `json:"kind"`
	// Line is the 1-based source line of the label.
	Line int `json:"line"`
	// Subject is the NATS RPC subject for server: blocks; empty for
	// synced: and client: blocks.
	Subject string `json:"subject,omitempty"`
}

// Component returns the component with the given name, or ok false.
func (d *Descriptor) Component(name string) (Component, bool) {
	for _, c := range d.Components {
		if c.Name == name {
			return c, true
		}
	}
	return Component{}, false
}

// ParseDescriptor decodes and validates descriptor.json contents.
// Unknown JSON fields are rejected so a schema drift between the
// Node transform and this package fails loudly.
func ParseDescriptor(data []byte) (*Descriptor, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var d Descriptor
	if err := dec.Decode(&d); err != nil {
		return nil, fmt.Errorf("build: decode descriptor: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("build: descriptor contains more than one JSON value")
		}
		return nil, fmt.Errorf("build: decode descriptor: %w", err)
	}
	if err := d.Validate(); err != nil {
		return nil, err
	}
	return &d, nil
}

// Validate reports whether d is a well-formed descriptor.
func (d *Descriptor) Validate() error {
	if d.Version != DescriptorVersion {
		return fmt.Errorf("build: descriptor version %d, want %d", d.Version, DescriptorVersion)
	}
	seen := make(map[string]struct{}, len(d.Components))
	for _, c := range d.Components {
		if err := c.Validate(); err != nil {
			return err
		}
		if _, dup := seen[c.Name]; dup {
			return fmt.Errorf("build: duplicate component %q", c.Name)
		}
		seen[c.Name] = struct{}{}
	}
	return nil
}

// Validate reports whether c is a well-formed component descriptor.
func (c Component) Validate() error {
	if strings.TrimSpace(c.Name) == "" {
		return errors.New("build: component name must not be empty")
	}
	if c.SchemaVersion < 1 {
		return fmt.Errorf("build: component %q: schemaVersion %d must be at least 1", c.Name, c.SchemaVersion)
	}
	fields := make(map[string]struct{}, len(c.Fields))
	for _, f := range c.Fields {
		if err := f.Validate(c.Name); err != nil {
			return err
		}
		if _, dup := fields[f.Name]; dup {
			return fmt.Errorf("build: component %q: duplicate field %q", c.Name, f.Name)
		}
		fields[f.Name] = struct{}{}
	}
	methods := make(map[string]struct{}, len(c.Methods))
	for _, m := range c.Methods {
		if err := m.Validate(c.Name); err != nil {
			return err
		}
		if _, dup := methods[m.Name]; dup {
			return fmt.Errorf("build: component %q: duplicate method %q", c.Name, m.Name)
		}
		methods[m.Name] = struct{}{}
	}
	return nil
}

// Validate reports whether f is a well-formed field descriptor.
func (f Field) Validate(component string) error {
	if strings.TrimSpace(f.Name) == "" {
		return fmt.Errorf("build: component %q: field name must not be empty", component)
	}
	switch f.Visibility {
	case "sync":
		if strings.TrimSpace(f.Type) == "" {
			return fmt.Errorf("build: component %q: sync field %q requires a type", component, f.Name)
		}
	case "server":
	case "client":
		if f.Persist {
			return fmt.Errorf("build: component %q: client field %q cannot be persistable", component, f.Name)
		}
	default:
		return fmt.Errorf("build: component %q: field %q has unknown visibility %q, want sync, server, or client", component, f.Name, f.Visibility)
	}
	return nil
}

// Validate reports whether m is a well-formed method descriptor.
func (m Method) Validate(component string) error {
	if strings.TrimSpace(m.Name) == "" {
		return fmt.Errorf("build: component %q: method name must not be empty", component)
	}
	for _, b := range m.Blocks {
		if err := b.Validate(component, m.Name); err != nil {
			return err
		}
	}
	return nil
}

// Validate reports whether b is a well-formed block descriptor.
func (b Block) Validate(component, method string) error {
	switch b.Kind {
	case "synced", "client":
		if b.Subject != "" {
			return fmt.Errorf("build: component %q method %q: %s block must not have a subject", component, method, b.Kind)
		}
	case "server":
		if b.Subject == "" {
			return fmt.Errorf("build: component %q method %q: server block requires an RPC subject", component, method)
		}
	default:
		return fmt.Errorf("build: component %q method %q: unknown block kind %q, want synced, server, or client", component, method, b.Kind)
	}
	if b.Line < 1 {
		return fmt.Errorf("build: component %q method %q: block line %d must be at least 1", component, method, b.Line)
	}
	return nil
}
