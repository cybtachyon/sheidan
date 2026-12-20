// Package plugin parses and validates sheidan.plugin.yaml manifests,
// enforces their NATS permissions, and generates the
// internal/plugins/registry_gen.go file that `sheidan build` writes.
//
// Manifests follow docs/architecture.md: an id, a semver version, an
// optional Go module for accelerators, permission allowlists with an
// execTimeoutMs (default 50), and systems scheduled by the ticks
// policies from TASK-004. Tick rules (subject required for onStream
// and throttled, maxHz > 0 for throttled) are not re-implemented
// here: each system is converted to a ticks.Policy and validated by
// ticks.Policy.Validate.
package plugin

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/cybtachyon/sheidan/ticks"
	"gopkg.in/yaml.v3"
)

// ManifestFileName is the file every plugin directory must contain.
const ManifestFileName = "sheidan.plugin.yaml"

// DefaultExecTimeoutMs is the per-invocation Sobek interrupt
// threshold when a manifest does not set permissions.execTimeoutMs,
// matching the default in docs/architecture.md and sdk.DefaultTimeout.
const DefaultExecTimeoutMs = 50

// DefaultExecTimeout is DefaultExecTimeoutMs as a duration.
const DefaultExecTimeout = DefaultExecTimeoutMs * time.Millisecond

// Manifest is the validated contents of one sheidan.plugin.yaml.
type Manifest struct {
	// ID is the unique plugin namespace prefix, e.g. "smartctl" or
	// "notes". It is a single NATS subject token.
	ID string `yaml:"id"`
	// Version is a strict semver string, e.g. "1.2.0".
	Version string `yaml:"version"`
	// GoModule is the optional import path of the plugin's Go module,
	// whose pkg/accel package exports Register for its accelerators.
	GoModule string `yaml:"goModule,omitempty"`
	// Permissions is the NATS allowlist and execution timeout.
	Permissions Permissions `yaml:"permissions"`
	// Systems declares the plugin's TS systems.
	Systems []System `yaml:"systems"`
}

// Permissions bounds what a plugin may do on the bus and how long a
// system invocation may run before the Sobek interrupt fires.
type Permissions struct {
	// NATSPublish allows outbound publishes to matching subjects.
	NATSPublish []string `yaml:"natsPublish,omitempty"`
	// NATSSubscribe allows inbound subscriptions to matching subjects.
	NATSSubscribe []string `yaml:"natsSubscribe,omitempty"`
	// ExecTimeoutMs is the per-invocation interrupt threshold in
	// milliseconds. Zero means DefaultExecTimeoutMs.
	ExecTimeoutMs int `yaml:"execTimeoutMs,omitempty"`
}

// Timeout returns the effective per-invocation execution timeout:
// ExecTimeoutMs when positive, otherwise DefaultExecTimeout.
func (p Permissions) Timeout() time.Duration {
	if p.ExecTimeoutMs > 0 {
		return time.Duration(p.ExecTimeoutMs) * time.Millisecond
	}
	return DefaultExecTimeout
}

// System is one TS system declared by a manifest.
type System struct {
	// Name uniquely identifies the system within its plugin.
	Name string `yaml:"name"`
	// Entry is the relative TS export path, e.g. "./src/systems/ingest.ts".
	Entry string `yaml:"entry"`
	// GoAccel is the optional Go symbol name bound via vm.Set().
	GoAccel string `yaml:"goAccel,omitempty"`
	// Mode is onDemand, onStream, or throttled.
	Mode ticks.Mode `yaml:"mode"`
	// Subject is the trigger subject; required for onStream and throttled.
	Subject string `yaml:"subject,omitempty"`
	// MaxHz caps executions per second; required (> 0) for throttled.
	MaxHz int `yaml:"maxHz,omitempty"`
}

// Policy converts the system to the ticks scheduling policy that
// validates and runs it.
func (s System) Policy() ticks.Policy {
	return ticks.Policy{Name: s.Name, Mode: s.Mode, Subject: s.Subject, MaxHz: s.MaxHz}
}

// Timeout returns the plugin's per-invocation execution timeout,
// which applies to every system of the plugin.
func (m Manifest) Timeout() time.Duration { return m.Permissions.Timeout() }

// TimeoutForSystem returns the execution timeout for the named
// system, which is the plugin-wide permissions timeout. ok is false
// when the plugin declares no system with that name.
func (m Manifest) TimeoutForSystem(name string) (time.Duration, bool) {
	for _, s := range m.Systems {
		if s.Name == name {
			return m.Timeout(), true
		}
	}
	return 0, false
}

// Parse decodes and validates sheidan.plugin.yaml contents. Unknown
// fields are rejected so a misspelled key fails loudly.
func Parse(data []byte) (*Manifest, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var m Manifest
	if err := dec.Decode(&m); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("plugin: decode yaml: %w", err)
	}
	// A second document would be silently dropped by Decode; reject it.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, errors.New("plugin: multiple YAML documents are not supported")
		}
		return nil, fmt.Errorf("plugin: decode yaml: %w", err)
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

// Load reads and validates the manifest at path.
func Load(path string) (*Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("plugin: read %s: %w", path, err)
	}
	m, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("plugin: parse %s: %w", path, err)
	}
	return m, nil
}

// Validate reports whether m is a well-formed plugin manifest. Cross
// plugin checks (duplicate ids) belong to NewRegistry and Scan.
func (m Manifest) Validate() error {
	if err := validatePluginID(m.ID); err != nil {
		return err
	}
	if err := validateSemver(m.Version); err != nil {
		return fmt.Errorf("plugin %q: %w", m.ID, err)
	}
	if err := validateGoModule(m.GoModule); err != nil {
		return fmt.Errorf("plugin %q: %w", m.ID, err)
	}
	if err := m.Permissions.Validate(m.ID); err != nil {
		return err
	}
	if len(m.Systems) == 0 {
		return fmt.Errorf("plugin %q: at least one system is required", m.ID)
	}
	names := make(map[string]struct{}, len(m.Systems))
	accels := make(map[string]struct{}, len(m.Systems))
	for _, s := range m.Systems {
		if err := validateSystemName(s.Name); err != nil {
			return fmt.Errorf("plugin %q: %w", m.ID, err)
		}
		if _, dup := names[s.Name]; dup {
			return fmt.Errorf("plugin %q: duplicate system name %q", m.ID, s.Name)
		}
		names[s.Name] = struct{}{}
		if err := validateEntry(s.Entry); err != nil {
			return fmt.Errorf("plugin %q: system %q: %w", m.ID, s.Name, err)
		}
		if s.GoAccel != "" {
			if !identifierPattern.MatchString(s.GoAccel) {
				return fmt.Errorf("plugin %q: system %q: goAccel %q is not a valid Go/JS identifier", m.ID, s.Name, s.GoAccel)
			}
			if m.GoModule == "" {
				return fmt.Errorf("plugin %q: system %q: goAccel %q requires goModule", m.ID, s.Name, s.GoAccel)
			}
			if _, dup := accels[s.GoAccel]; dup {
				return fmt.Errorf("plugin %q: duplicate goAccel %q", m.ID, s.GoAccel)
			}
			accels[s.GoAccel] = struct{}{}
		}
		if err := s.Policy().Validate(); err != nil {
			return fmt.Errorf("plugin %q: %w", m.ID, err)
		}
	}
	return nil
}

// Validate reports whether the permission block of plugin id is
// well-formed: a non-negative timeout and valid NATS patterns.
func (p Permissions) Validate(id string) error {
	if p.ExecTimeoutMs < 0 {
		return fmt.Errorf("plugin %q: execTimeoutMs %d must not be negative", id, p.ExecTimeoutMs)
	}
	for _, pattern := range p.NATSPublish {
		if err := ticks.ValidateSubject(pattern); err != nil {
			return fmt.Errorf("plugin %q: natsPublish %q: %w", id, pattern, err)
		}
	}
	for _, pattern := range p.NATSSubscribe {
		if err := ticks.ValidateSubject(pattern); err != nil {
			return fmt.Errorf("plugin %q: natsSubscribe %q: %w", id, pattern, err)
		}
	}
	return nil
}

var (
	// semverPattern is the official semver 2.0.0 grammar, without
	// the "v" prefix.
	semverPattern     = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-((?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*)(?:\.(?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*))*))?(?:\+([0-9a-zA-Z-]+(?:\.[0-9a-zA-Z-]+)*))?$`)
	identifierPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

func validatePluginID(id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("plugin: id must not be empty")
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return fmt.Errorf("plugin: id %q must be a single subject token of letters, digits, '-' or '_'", id)
		}
	}
	return nil
}

func validateSemver(version string) error {
	if version == "" {
		return errors.New("version must not be empty")
	}
	if !semverPattern.MatchString(version) {
		return fmt.Errorf("version %q is not a semver version like 1.2.0", version)
	}
	return nil
}

// validateGoModule checks an optional Go import path prefix. An
// empty value is allowed: the plugin then has no Go accelerators.
func validateGoModule(module string) error {
	if module == "" {
		return nil
	}
	if strings.ContainsAny(module, " \t\r\n\\") {
		return fmt.Errorf("goModule %q must not contain whitespace or backslashes", module)
	}
	if strings.Contains(module, "://") {
		return fmt.Errorf("goModule %q must be a Go import path, not a URL", module)
	}
	if strings.HasPrefix(module, "/") || strings.HasSuffix(module, "/") {
		return fmt.Errorf("goModule %q must not start or end with '/'", module)
	}
	parts := strings.Split(module, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return fmt.Errorf("goModule %q has an empty or dot path element", module)
		}
		for _, r := range part {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.', r == '~':
			default:
				return fmt.Errorf("goModule %q contains illegal character %q", module, r)
			}
		}
	}
	if !strings.Contains(parts[0], ".") {
		return fmt.Errorf("goModule %q: first path element must contain a dot, as in a Go module path", module)
	}
	return nil
}

func validateSystemName(name string) error {
	if name == "" {
		return errors.New("system name must not be empty")
	}
	if !identifierPattern.MatchString(name) {
		return fmt.Errorf("system name %q must be a valid identifier", name)
	}
	return nil
}

// validateEntry requires a relative path inside the plugin: no
// absolute paths, no backslashes, no ".." escape, no empty tokens.
func validateEntry(entry string) error {
	if strings.TrimSpace(entry) == "" {
		return errors.New("entry must not be empty")
	}
	if strings.Contains(entry, "\\") {
		return fmt.Errorf("entry %q must use '/' separators", entry)
	}
	if strings.HasPrefix(entry, "/") {
		return fmt.Errorf("entry %q must be relative to the plugin directory", entry)
	}
	for _, part := range strings.Split(entry, "/") {
		switch part {
		case "", "..":
			return fmt.Errorf("entry %q has an empty or '..' path element", entry)
		}
	}
	return nil
}
