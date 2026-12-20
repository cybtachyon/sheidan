package entity

import (
	"encoding/json"
	"testing"
)

func TestParseValid(t *testing.T) {
	cases := []string{
		"urn:dc:iad1:rack-04:srv-12",
		"urn:dc:iad1:notes:note-1",
		"urn:dc:eu_west.1:plugin_x:item.2",
	}
	for _, raw := range cases {
		id, err := Parse(raw)
		if err != nil {
			t.Errorf("Parse(%q): %v", raw, err)
			continue
		}
		if id.String() != raw || !id.Valid() {
			t.Errorf("Parse(%q) = %q Valid=%v", raw, id, id.Valid())
		}
	}
}

func TestParseInvalid(t *testing.T) {
	cases := []string{
		"",
		"iad1:rack-04:srv-12",
		"urn:dc",
		"urn:dc:",
		"urn:dc:iad1",
		"urn:dc::rack-04",
		"urn:dc:iad1:",
		"urn:dc:iad1::srv-12",
		"URN:DC:iad1:rack-04",
		"urn:DC:iad1:rack-04",
		"urn:dc:iad1:rack 04",
		"urn:dc:iad1:rack/04",
		"urn:dc:iad1:rack?x",
		"urn:dc:iad1:rack#x",
		"urn:dc:iad1:..",
		"urn:dc:iad1:.",
		"urn:dc:iad1:rack%20",
		"http://example.com/iad1",
	}
	for _, raw := range cases {
		if id, err := Parse(raw); err == nil {
			t.Errorf("Parse(%q) = %q, want error", raw, id)
		}
	}
}

func TestNew(t *testing.T) {
	id, err := New("iad1", "rack-04", "srv-12")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if id.String() != "urn:dc:iad1:rack-04:srv-12" {
		t.Fatalf("New = %q", id)
	}
	if id.Region() != "iad1" {
		t.Fatalf("Region() = %q", id.Region())
	}
	if got := id.Segments(); len(got) != 3 || got[0] != "iad1" || got[2] != "srv-12" {
		t.Fatalf("Segments() = %v", got)
	}
	for _, args := range [][]string{
		{""},
		{"iad1"},
		{"iad1", ""},
		{"iad1", "bad segment"},
		{"", "srv-1"},
	} {
		if _, err := New(args[0], args[1:]...); err == nil {
			t.Errorf("New(%q) succeeded, want error", args)
		}
	}
}

func TestNewForPlugin(t *testing.T) {
	id, err := NewForPlugin("notes", "iad1", "note-1")
	if err != nil {
		t.Fatalf("NewForPlugin: %v", err)
	}
	if id.String() != "urn:dc:iad1:notes:note-1" {
		t.Fatalf("NewForPlugin = %q", id)
	}
	if id.Plugin() != "notes" || id.Region() != "iad1" {
		t.Fatalf("Plugin=%q Region=%q", id.Plugin(), id.Region())
	}
	if _, err := NewForPlugin("notes", "iad1"); err == nil {
		t.Fatal("NewForPlugin without entity segment succeeded")
	}
	if _, err := NewForPlugin("", "iad1", "note-1"); err == nil {
		t.Fatal("NewForPlugin with empty plugin succeeded")
	}
}

func TestAccessorsOnInvalid(t *testing.T) {
	var id EntityID = "not-a-urn"
	if id.Valid() || id.Region() != "" || id.Plugin() != "" || id.Segments() != nil {
		t.Fatalf("invalid id accessors: Valid=%v Region=%q Plugin=%q Segments=%v",
			id.Valid(), id.Region(), id.Plugin(), id.Segments())
	}
}

func TestJSONRoundTrip(t *testing.T) {
	id, _ := NewForPlugin("notes", "iad1", "note-1")
	data, err := json.Marshal(id)
	if err != nil {
		t.Fatalf("MarshalJSON: %v", err)
	}
	if string(data) != `"urn:dc:iad1:notes:note-1"` {
		t.Fatalf("MarshalJSON = %s", data)
	}
	var back EntityID
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatalf("UnmarshalJSON: %v", err)
	}
	if back != id {
		t.Fatalf("round trip = %q, want %q", back, id)
	}
	var bad EntityID
	if err := json.Unmarshal([]byte(`"urn:dc:iad1"`), &bad); err == nil {
		t.Fatal("UnmarshalJSON accepted invalid id")
	}
	if _, err := EntityID("bogus").MarshalJSON(); err == nil {
		t.Fatal("MarshalJSON accepted invalid id")
	}
}
