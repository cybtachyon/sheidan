// Package entity defines the canonical EntityID form used to key
// ECS state, Pinia projections, and persistence rows.
//
// An EntityID is urn:dc:<region>:<segment>:... with at least one
// segment after the region. The segment after the region is the
// plugin namespace when the ID was built with NewForPlugin.
package entity

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// Prefix is the fixed head of every canonical EntityID.
const Prefix = "urn:dc:"

// EntityID is a validated canonical URN. The zero value is invalid;
// construct with Parse, New, or NewForPlugin.
type EntityID string

// Parse validates s as a canonical EntityID.
func Parse(s string) (EntityID, error) {
	if !strings.HasPrefix(s, Prefix) {
		return "", fmt.Errorf("entity: %q does not start with %q", s, Prefix)
	}
	segments := strings.Split(strings.TrimPrefix(s, Prefix), ":")
	if len(segments) < 2 {
		return "", fmt.Errorf("entity: %q needs a region and at least one more segment", s)
	}
	for _, segment := range segments {
		if err := validateSegment(segment); err != nil {
			return "", fmt.Errorf("entity: %q: %w", s, err)
		}
	}
	return EntityID(s), nil
}

// New builds an EntityID from a region and one or more segments.
func New(region string, parts ...string) (EntityID, error) {
	if len(parts) == 0 {
		return "", errors.New("entity: New needs at least one segment after the region")
	}
	segments := append([]string{region}, parts...)
	if err := validateSegments(segments); err != nil {
		return "", err
	}
	return EntityID(Prefix + strings.Join(segments, ":")), nil
}

// NewForPlugin builds an EntityID scoped to a plugin: the plugin
// name is the first segment after the region, followed by one or
// more entity segments. For example NewForPlugin("notes", "iad1",
// "note-1") returns urn:dc:iad1:notes:note-1.
func NewForPlugin(plugin, region string, parts ...string) (EntityID, error) {
	if len(parts) == 0 {
		return "", errors.New("entity: NewForPlugin needs at least one segment after the plugin")
	}
	segments := append([]string{region, plugin}, parts...)
	if err := validateSegments(segments); err != nil {
		return "", err
	}
	return EntityID(Prefix + strings.Join(segments, ":")), nil
}

// String returns the canonical URN form.
func (id EntityID) String() string { return string(id) }

// Valid reports whether id is a canonical EntityID.
func (id EntityID) Valid() bool {
	_, err := Parse(string(id))
	return err == nil
}

// Segments returns the colon-separated segments after the prefix,
// or nil when id is invalid.
func (id EntityID) Segments() []string {
	if !id.Valid() {
		return nil
	}
	return strings.Split(strings.TrimPrefix(string(id), Prefix), ":")
}

// Region returns the first segment after the prefix, or "" when id
// is invalid.
func (id EntityID) Region() string {
	segments := id.Segments()
	if len(segments) == 0 {
		return ""
	}
	return segments[0]
}

// Plugin returns the second segment after the prefix, or "" when id
// is invalid or has no plugin segment.
func (id EntityID) Plugin() string {
	segments := id.Segments()
	if len(segments) < 2 {
		return ""
	}
	return segments[1]
}

// MarshalJSON encodes id as a JSON string, rejecting invalid ids.
func (id EntityID) MarshalJSON() ([]byte, error) {
	if !id.Valid() {
		return nil, fmt.Errorf("entity: cannot marshal invalid EntityID %q", string(id))
	}
	return json.Marshal(string(id))
}

// UnmarshalJSON decodes and validates a JSON string EntityID.
func (id *EntityID) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return fmt.Errorf("entity: decode EntityID: %w", err)
	}
	parsed, err := Parse(s)
	if err != nil {
		return err
	}
	*id = parsed
	return nil
}

// MarshalText encodes id as its canonical URN.
func (id EntityID) MarshalText() ([]byte, error) {
	if !id.Valid() {
		return nil, fmt.Errorf("entity: cannot marshal invalid EntityID %q", string(id))
	}
	return []byte(id), nil
}

// UnmarshalText decodes and validates a canonical URN.
func (id *EntityID) UnmarshalText(data []byte) error {
	parsed, err := Parse(string(data))
	if err != nil {
		return err
	}
	*id = parsed
	return nil
}

func validateSegments(segments []string) error {
	for _, segment := range segments {
		if err := validateSegment(segment); err != nil {
			return err
		}
	}
	return nil
}

func validateSegment(segment string) error {
	if segment == "" {
		return errors.New("empty segment")
	}
	if segment == "." || segment == ".." {
		return fmt.Errorf("segment %q is not allowed", segment)
	}
	for _, r := range segment {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return fmt.Errorf("segment %q contains whitespace or control characters", segment)
		}
	}
	if strings.ContainsAny(segment, "/?#\\%") {
		return fmt.Errorf("segment %q contains a reserved character", segment)
	}
	return nil
}
