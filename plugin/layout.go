package plugin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Loaded is one plugin found by Scan or LoadDir: its validated
// manifest, the directory it was loaded from, and any non-fatal
// layout warnings (missing optional directories).
type Loaded struct {
	Manifest Manifest
	Dir      string
	Warnings []string
}

// RequiredDirs are plugin directories that must exist as directories.
var RequiredDirs = []string{"src/components", "src/systems", "src/ui"}

// OptionalDirs are plugin directories whose absence is a warning,
// not an error: pkg/accel for plugins without Go accelerators and
// migrations for plugins without database changes.
var OptionalDirs = []string{"pkg/accel", "migrations"}

// LoadDir loads the manifest in dir and validates its layout. A
// layout error is returned with no Loaded value; warnings about
// missing optional directories accompany a successful load.
func LoadDir(dir string) (Loaded, error) {
	m, err := Load(filepath.Join(dir, ManifestFileName))
	if err != nil {
		return Loaded{}, err
	}
	warnings, err := CheckLayout(dir)
	if err != nil {
		return Loaded{}, err
	}
	return Loaded{Manifest: *m, Dir: dir, Warnings: warnings}, nil
}

// CheckLayout validates the directory shape from
// docs/architecture.md: a manifest file plus the required src/
// directories. Missing optional directories produce warnings;
// missing required directories or a missing manifest are errors.
func CheckLayout(dir string) (warnings []string, err error) {
	info, statErr := os.Stat(filepath.Join(dir, ManifestFileName))
	if statErr != nil {
		return nil, fmt.Errorf("plugin: %s: manifest %s not found: %w", dir, ManifestFileName, statErr)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("plugin: %s: %s is not a regular file", dir, ManifestFileName)
	}
	var missing []string
	for _, rel := range RequiredDirs {
		present, err := checkPluginDir(dir, rel)
		if err != nil {
			return nil, err
		}
		if present == dirMissing {
			missing = append(missing, rel)
		} else if present == dirNotDir {
			return nil, fmt.Errorf("plugin: %s: required path %s is not a directory", dir, rel)
		}
	}
	for _, rel := range OptionalDirs {
		present, err := checkPluginDir(dir, rel)
		if err != nil {
			return warnings, err
		}
		switch present {
		case dirMissing:
			warnings = append(warnings, fmt.Sprintf("plugin: %s: optional directory %s not present", dir, rel))
		case dirNotDir:
			return warnings, fmt.Errorf("plugin: %s: optional path %s is not a directory", dir, rel)
		}
	}
	if len(missing) > 0 {
		return warnings, fmt.Errorf("plugin: %s: missing required directories: %s", dir, strings.Join(missing, ", "))
	}
	return warnings, nil
}

// dirPresence is the outcome of probing one plugin directory.
type dirPresence int

const (
	dirOK dirPresence = iota
	dirMissing
	dirNotDir
)

// checkPluginDir reports whether dir/rel exists as a directory.
// A stat failure other than absence is an error.
func checkPluginDir(dir, rel string) (dirPresence, error) {
	info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
	if errors.Is(err, os.ErrNotExist) {
		return dirMissing, nil
	}
	if err != nil {
		return dirOK, fmt.Errorf("plugin: %s: stat %s: %w", dir, rel, err)
	}
	if !info.IsDir() {
		return dirNotDir, nil
	}
	return dirOK, nil
}

// Scan loads every plugin under root. If root itself contains a
// manifest it is treated as one plugin directory; otherwise each
// immediate subdirectory containing sheidan.plugin.yaml is a
// plugin and other directories are skipped. Results are in sorted
// directory order, duplicate plugin ids are an error, and no
// plugins found is an error.
func Scan(root string) ([]Loaded, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("plugin: scan %s: %w", root, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("plugin: scan %s: not a directory", root)
	}
	if _, err := os.Stat(filepath.Join(root, ManifestFileName)); err == nil {
		loaded, err := LoadDir(root)
		if err != nil {
			return nil, err
		}
		return []Loaded{loaded}, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("plugin: scan %s: %w", root, err)
	}
	var loaded []Loaded
	seen := make(map[string]string)
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		if _, err := os.Stat(filepath.Join(dir, ManifestFileName)); err != nil {
			continue
		}
		p, err := LoadDir(dir)
		if err != nil {
			return nil, err
		}
		if prev, dup := seen[p.Manifest.ID]; dup {
			return nil, fmt.Errorf("plugin: duplicate plugin id %q in %s and %s", p.Manifest.ID, prev, dir)
		}
		seen[p.Manifest.ID] = dir
		loaded = append(loaded, p)
	}
	sort.Slice(loaded, func(i, j int) bool { return loaded[i].Dir < loaded[j].Dir })
	if len(loaded) == 0 {
		return nil, fmt.Errorf("plugin: no plugins found under %q (expected subdirectories containing %s)", root, ManifestFileName)
	}
	return loaded, nil
}
