// Package strictyaml decodes YAML documents with the strictness
// Sheidan manifests require: unknown fields are rejected so a
// misspelled key fails loudly, and a second document is rejected
// instead of being silently dropped. config.Parse and plugin.Parse
// share this decoder; each passes its own error prefix.
package strictyaml

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"gopkg.in/yaml.v3"
)

// Decode decodes the single YAML document in data into v with
// KnownFields enabled. Errors carry the prefix (e.g. "config" or
// "plugin") as "<prefix>: decode yaml: ...". An empty input decodes
// to a zero v without error, matching yaml.Decoder's EOF behavior;
// callers then apply their own defaults and validation.
func Decode(data []byte, v any, prefix string) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("%s: decode yaml: %w", prefix, err)
	}
	// A second document would be silently dropped by Decode; reject it.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("%s: multiple YAML documents are not supported", prefix)
		}
		return fmt.Errorf("%s: decode yaml: %w", prefix, err)
	}
	return nil
}
