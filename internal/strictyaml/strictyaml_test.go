package strictyaml

import (
	"strings"
	"testing"
)

type sample struct {
	Name string `yaml:"name"`
}

func TestDecode(t *testing.T) {
	var v sample
	if err := Decode([]byte("name: sheidan\n"), &v, "config"); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if v.Name != "sheidan" {
		t.Fatalf("Name = %q, want sheidan", v.Name)
	}
}

func TestDecodeEmptyInput(t *testing.T) {
	var v sample
	if err := Decode(nil, &v, "config"); err != nil {
		t.Fatalf("Decode(nil) = %v, want nil", err)
	}
}

func TestDecodeRejectsUnknownField(t *testing.T) {
	var v sample
	err := Decode([]byte("nmae: typo\n"), &v, "plugin")
	if err == nil || !strings.Contains(err.Error(), "plugin: decode yaml") {
		t.Fatalf("Decode = %v, want plugin decode error", err)
	}
}

func TestDecodeRejectsSecondDocument(t *testing.T) {
	var v sample
	err := Decode([]byte("name: one\n---\nname: two\n"), &v, "config")
	if err == nil || !strings.Contains(err.Error(), "multiple YAML documents") {
		t.Fatalf("Decode = %v, want multiple-documents error", err)
	}
}
