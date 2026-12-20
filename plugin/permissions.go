package plugin

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cybtachyon/sheidan/ticks"
)

// ErrPermissionDenied is matched by errors.Is for every denial from
// an Enforcer. Use errors.As with *DeniedError for the details.
var ErrPermissionDenied = errors.New("plugin: permission denied")

// Action identifies the bus operation a permission check guards.
type Action string

const (
	// ActionPublish guards outbound publishes.
	ActionPublish Action = "publish"
	// ActionSubscribe guards inbound subscriptions.
	ActionSubscribe Action = "subscribe"
)

// DeniedError reports a publish or subscription outside a plugin's
// manifest allowlists.
type DeniedError struct {
	// Plugin is the manifest id that was refused.
	Plugin string
	// Action is publish or subscribe.
	Action Action
	// Subject is the concrete or requested subject that was refused.
	Subject string
}

// Error implements error.
func (e *DeniedError) Error() string {
	return fmt.Sprintf("plugin %q: %s %q is not allowed by manifest permissions", e.Plugin, e.Action, e.Subject)
}

// Is reports whether target is ErrPermissionDenied.
func (e *DeniedError) Is(target error) bool { return target == ErrPermissionDenied }

// Enforcer checks bus operations against one plugin's manifest
// allowlists. It is safe for concurrent use and is the runtime
// enforcement point: hosts and accelerators check before touching
// the bus rather than trusting the manifest by inspection.
type Enforcer struct {
	pluginID  string
	publish   []string
	subscribe []string
	timeout   time.Duration
}

// NewEnforcer returns an Enforcer for m, validating m first so a
// malformed manifest cannot mint a permissive checker.
func NewEnforcer(m Manifest) (*Enforcer, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return newEnforcer(m), nil
}

func newEnforcer(m Manifest) *Enforcer {
	return &Enforcer{
		pluginID:  m.ID,
		publish:   append([]string(nil), m.Permissions.NATSPublish...),
		subscribe: append([]string(nil), m.Permissions.NATSSubscribe...),
		timeout:   m.Timeout(),
	}
}

// CheckPublish reports whether subject may be published. The subject
// must be concrete (no wildcards) and covered by a natsPublish
// pattern. A refusal is a *DeniedError matching ErrPermissionDenied.
func (e *Enforcer) CheckPublish(subject string) error {
	return e.check(ActionPublish, subject, e.publish)
}

// CheckSubscribe reports whether subject may be subscribed to.
// The requested pattern must be covered by a natsSubscribe pattern:
// subscribing more broadly than an allowlist entry is refused, so
// "telemetry.>" does not satisfy an allowlist of
// "telemetry.smartctl.>".
func (e *Enforcer) CheckSubscribe(subject string) error {
	return e.check(ActionSubscribe, subject, e.subscribe)
}

// check validates subject as a NATS pattern and reports whether any
// allowlist pattern covers it. Publish subjects must additionally be
// concrete, without wildcards.
func (e *Enforcer) check(action Action, subject string, patterns []string) error {
	if err := ticks.ValidateSubject(subject); err != nil {
		return fmt.Errorf("plugin %q: %s subject %q: %w", e.pluginID, action, subject, err)
	}
	if action == ActionPublish && strings.ContainsAny(subject, "*>") {
		return fmt.Errorf("plugin %q: publish subject %q must be concrete, without wildcards", e.pluginID, subject)
	}
	for _, pattern := range patterns {
		if patternCovers(pattern, subject) {
			return nil
		}
	}
	return &DeniedError{Plugin: e.pluginID, Action: action, Subject: subject}
}

// AllowPublish reports whether CheckPublish would succeed.
func (e *Enforcer) AllowPublish(subject string) bool { return e.CheckPublish(subject) == nil }

// AllowSubscribe reports whether CheckSubscribe would succeed.
func (e *Enforcer) AllowSubscribe(subject string) bool { return e.CheckSubscribe(subject) == nil }

// Timeout returns the per-invocation execution timeout from the
// manifest, for callers building a pool for this plugin.
func (e *Enforcer) Timeout() time.Duration { return e.timeout }

// PluginID returns the manifest id this Enforcer was built from.
func (e *Enforcer) PluginID() string { return e.pluginID }

// patternCovers reports whether every subject matched by requested
// is also matched by allowed, under NATS wildcard semantics: "*"
// matches one token and ">" matches one or more tokens as the last
// token. Both patterns must already be valid (ticks.ValidateSubject).
func patternCovers(allowed, requested string) bool {
	aTokens := strings.Split(allowed, ".")
	rTokens := strings.Split(requested, ".")
	for i, a := range aTokens {
		if i >= len(rTokens) {
			return false
		}
		if a == ">" {
			// ">" matches one or more remaining tokens; at
			// least one requested token remains here.
			return true
		}
		r := rTokens[i]
		if r == ">" {
			// A requested ">" is broader than a literal or "*".
			return false
		}
		if a == "*" {
			continue
		}
		if a != r {
			return false
		}
	}
	return len(aTokens) == len(rTokens)
}
