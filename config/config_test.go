package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseMonolithDefaults(t *testing.T) {
	cfg, err := Parse([]byte(""))
	if err != nil {
		t.Fatalf("Parse empty: %v", err)
	}
	want := Default()
	if *cfg != want {
		t.Fatalf("Parse empty = %+v, want defaults %+v", *cfg, want)
	}
	if cfg.Addr() != "127.0.0.1:8080" {
		t.Fatalf("Addr() = %q, want 127.0.0.1:8080", cfg.Addr())
	}
	if !cfg.IsMonolith() || cfg.IsDistributed() {
		t.Fatalf("IsMonolith=%v IsDistributed=%v, want monolith only", cfg.IsMonolith(), cfg.IsDistributed())
	}
}

func TestParseMonolithFile(t *testing.T) {
	cfg, err := Parse([]byte(`
mode: monolith
address: 0.0.0.0
port: 9090
roles:
  gateway: false
db:
  dsn: file:./data/test.db
debug: true
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.Port != 9090 || cfg.Address != "0.0.0.0" || !cfg.Debug {
		t.Fatalf("unexpected values: %+v", cfg)
	}
	if cfg.Roles.Gateway || !cfg.Roles.ECSWorker {
		t.Fatalf("role overlay not applied: %+v", cfg.Roles)
	}
	if cfg.DB.DSN != "file:./data/test.db" {
		t.Fatalf("DSN = %q", cfg.DB.DSN)
	}
	if cfg.NATS.URL != "" {
		t.Fatalf("NATS.URL = %q, want empty in monolith", cfg.NATS.URL)
	}
}

func TestParseFlatAliases(t *testing.T) {
	cfg, err := Parse([]byte(`
mode: distributed
nats_url: nats://nats.example:4222
db_dsn: libsql://example.turso.io
roles:
  persister: true
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.NATS.URL != "nats://nats.example:4222" {
		t.Fatalf("NATS.URL = %q", cfg.NATS.URL)
	}
	if cfg.DB.DSN != "libsql://example.turso.io" {
		t.Fatalf("DB.DSN = %q", cfg.DB.DSN)
	}
}

func TestParseDistributedValid(t *testing.T) {
	cfg, err := Parse([]byte(`
mode: distributed
nats:
  url: tls://nats.example:4222
roles:
  gateway: true
  ecs_worker: false
  persister: false
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !cfg.IsDistributed() || !cfg.Roles.Any() {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestParseValidationFailures(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{"unknown mode", "mode: clustered\n", "unknown"},
		{"empty mode", "mode: \"\"\n", "unknown"},
		{"port too low", "port: 0\n", "port"},
		{"port too high", "port: 65536\n", "port"},
		{"address with port", "address: 127.0.0.1:8080\n", "host without a port"},
		{"empty address", "address: \"\"\n", "address"},
		{"empty dsn", "db:\n  dsn: \"\"\n", "db.dsn"},
		{"bad dsn scheme", "db:\n  dsn: postgres://x\n", "unsupported scheme"},
		{"monolith with nats url", "mode: monolith\nnats:\n  url: nats://x:4222\n", "must be empty in monolith"},
		{"distributed missing nats", "mode: distributed\n", "nats.url is required"},
		{"distributed bad nats scheme", "mode: distributed\nnats:\n  url: http://x:4222\n", "scheme"},
		{"distributed nats no host", "mode: distributed\nnats:\n  url: nats://\n", "no host"},
		{"distributed no roles", "mode: distributed\nnats:\n  url: nats://x:4222\nroles:\n  gateway: false\n  ecs_worker: false\n  persister: false\n", "at least one role"},
		{"malformed yaml", "mode: [unclosed\n", "decode yaml"},
		{"unknown field", "mod: monolith\n", "not found"},
		{"second document", "mode: monolith\n---\nmode: distributed\n", "multiple YAML documents"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("SHEIDAN_MODE", "")
			t.Setenv("SHEIDAN_ADDRESS", "")
			t.Setenv("SHEIDAN_PORT", "")
			t.Setenv("SHEIDAN_NATS_URL", "")
			t.Setenv("SHEIDAN_DB", "")
			t.Setenv("SHEIDAN_DEBUG", "")
			// Setenv with "" leaves the key present; applyEnv treats
			// empty as unset, so this also covers that branch.
			_, err := Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("Parse(%q) succeeded, want error containing %q", tc.yaml, tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse(%q) error = %v, want substring %q", tc.yaml, err, tc.want)
			}
		})
	}
}

func TestEnvOverrides(t *testing.T) {
	t.Setenv("SHEIDAN_DB", "file:./data/env.db")
	t.Setenv("SHEIDAN_DEBUG", "1")
	t.Setenv("SHEIDAN_PORT", "1234")
	t.Setenv("SHEIDAN_ADDRESS", "localhost")
	cfg, err := Parse([]byte("mode: monolith\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.DB.DSN != "file:./data/env.db" || !cfg.Debug || cfg.Port != 1234 || cfg.Address != "localhost" {
		t.Fatalf("env overrides not applied: %+v", cfg)
	}
}

func TestEnvOverridesDistributed(t *testing.T) {
	t.Setenv("SHEIDAN_MODE", "distributed")
	t.Setenv("SHEIDAN_NATS_URL", "nats://env.example:4222")
	cfg, err := Parse([]byte(""))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !cfg.IsDistributed() || cfg.NATS.URL != "nats://env.example:4222" {
		t.Fatalf("env distributed overrides not applied: %+v", cfg)
	}
}

func TestEnvOverrideErrors(t *testing.T) {
	t.Setenv("SHEIDAN_PORT", "not-a-port")
	if _, err := Parse([]byte("")); err == nil {
		t.Fatal("bad SHEIDAN_PORT accepted")
	}
	t.Setenv("SHEIDAN_PORT", "")
	t.Setenv("SHEIDAN_DEBUG", "maybe")
	if _, err := Parse([]byte("")); err == nil {
		t.Fatal("bad SHEIDAN_DEBUG accepted")
	}
}

func TestLoadFileAndMissing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sheidan.yaml")
	if err := os.WriteFile(path, []byte("port: 7777\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Port != 7777 || cfg.Mode != ModeMonolith {
		t.Fatalf("Load = %+v", cfg)
	}
	if _, err := Load(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Fatal("Load of missing file succeeded")
	}
}
