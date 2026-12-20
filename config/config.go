// Package config loads and validates sheidan.yaml files.
//
// A monolith configuration needs no external services: it boots an
// embedded NATS server and defaults the database to a local file: DSN.
// A distributed configuration must name an external NATS URL and
// enable at least one role. Environment variables override file
// values after parsing: SHEIDAN_MODE, SHEIDAN_ADDRESS,
// SHEIDAN_PORT, SHEIDAN_NATS_URL, SHEIDAN_DB, and SHEIDAN_DEBUG
// (the last following the draft convention of "1" for enabled).
package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/cybtachyon/sheidan/internal/strictyaml"
)

// Mode selects how the host reaches its bus.
type Mode string

const (
	// ModeMonolith boots an embedded NATS server (DontListen) and
	// keeps all roles in one process.
	ModeMonolith Mode = "monolith"
	// ModeDistributed connects to an external NATS/JetStream
	// cluster and runs only the enabled roles.
	ModeDistributed Mode = "distributed"
)

// Roles toggles the work a distributed host performs. In monolith
// mode all roles run in the single process regardless of these
// values, but the defaults enable all three.
type Roles struct {
	Gateway   bool `yaml:"gateway"`
	ECSWorker bool `yaml:"ecs_worker"`
	Persister bool `yaml:"persister"`
}

// Any reports whether at least one role is enabled.
func (r Roles) Any() bool {
	return r.Gateway || r.ECSWorker || r.Persister
}

// NATSConfig names the external bus used in distributed mode. An
// empty URL means the embedded server in monolith mode.
type NATSConfig struct {
	URL string `yaml:"url"`
}

// DBConfig names the persistence target handled by the db package.
// DSN is a file: local SQLite DSN or a libsql://, http://,
// https://, ws://, or wss:// remote DSN. AuthToken is only used
// for remote DSNs.
type DBConfig struct {
	DSN       string `yaml:"dsn"`
	AuthToken string `yaml:"auth_token,omitempty"`
}

// Config is the validated contents of a sheidan.yaml file.
type Config struct {
	Mode    Mode       `yaml:"mode"`
	Address string     `yaml:"address"`
	Port    int        `yaml:"port"`
	NATS    NATSConfig `yaml:"nats"`
	Roles   Roles      `yaml:"roles"`
	DB      DBConfig   `yaml:"db"`
	Debug   bool       `yaml:"debug"`
}

// Default returns a monolith configuration runnable with no file
// and no external services.
func Default() Config {
	return Config{
		Mode:    ModeMonolith,
		Address: "127.0.0.1",
		Port:    8080,
		Roles: Roles{
			Gateway:   true,
			ECSWorker: true,
			Persister: true,
		},
		DB: DBConfig{DSN: "file:./data/sheidan.db"},
	}
}

// IsMonolith reports whether the host runs embedded.
func (c Config) IsMonolith() bool { return c.Mode == ModeMonolith }

// IsDistributed reports whether the host connects externally.
func (c Config) IsDistributed() bool { return c.Mode == ModeDistributed }

// Addr returns the HTTP listen address as host:port.
func (c Config) Addr() string {
	return net.JoinHostPort(c.Address, strconv.Itoa(c.Port))
}

// Load reads and validates the sheidan.yaml file at path.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read %s: %w", path, err)
	}
	cfg, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("config: parse %s: %w", path, err)
	}
	return cfg, nil
}

// Parse decodes and validates sheidan.yaml contents. Unknown fields
// are rejected so a misspelled key fails loudly instead of being
// silently ignored.
func Parse(data []byte) (*Config, error) {
	var raw configFile
	if err := strictyaml.Decode(data, &raw, "config"); err != nil {
		return nil, err
	}
	cfg := raw.config()
	if err := cfg.applyEnv(); err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Validate checks mode, address, port, bus, roles, and DSN shape.
// It does not probe any service.
func (c *Config) Validate() error {
	switch c.Mode {
	case ModeMonolith, ModeDistributed:
	default:
		return fmt.Errorf("config: mode %q is unknown, want %q or %q", c.Mode, ModeMonolith, ModeDistributed)
	}
	if strings.TrimSpace(c.Address) == "" {
		return errors.New("config: address must not be empty")
	}
	if strings.ContainsAny(c.Address, " \t:") {
		return fmt.Errorf("config: address %q must be a host without a port", c.Address)
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("config: port %d out of range 1-65535", c.Port)
	}
	if err := validateDSN(c.DB.DSN); err != nil {
		return err
	}
	if c.IsMonolith() {
		if c.NATS.URL != "" {
			return errors.New("config: nats.url must be empty in monolith mode, the embedded server is used")
		}
		return nil
	}
	if c.NATS.URL == "" {
		return errors.New("config: nats.url is required in distributed mode")
	}
	if err := validateNATSURL(c.NATS.URL); err != nil {
		return err
	}
	if !c.Roles.Any() {
		return errors.New("config: distributed mode requires at least one role enabled")
	}
	return nil
}

func validateNATSURL(raw string) error {
	if err := NATSURLProblem(raw); err != nil {
		return fmt.Errorf("config: nats.url %q: %w", raw, err)
	}
	return nil
}

// NATSURLProblem reports why raw is not a usable external NATS URL
// (unparseable, a scheme other than nats or tls, or no host), or nil
// when it is. The error carries no package prefix so other packages
// (bus) can surface the same grammar under their own prefix; the
// scheme grammar lives here only.
func NATSURLProblem(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid: %w", err)
	}
	if u.Scheme != "nats" && u.Scheme != "tls" {
		return fmt.Errorf("scheme %q is not nats or tls", u.Scheme)
	}
	if u.Host == "" {
		return errors.New("has no host")
	}
	return nil
}

func validateDSN(dsn string) error {
	if dsn == "" {
		return errors.New("config: db.dsn must not be empty")
	}
	if _, ok := ClassifyDSN(dsn); !ok {
		return fmt.Errorf("config: db.dsn %q has an unsupported scheme, want file:, libsql://, http(s)://, or ws(s)://", dsn)
	}
	return nil
}

// DSNKind classifies a database DSN for driver selection.
type DSNKind int

const (
	// DSNKindUnknown is a DSN with an unsupported scheme.
	DSNKindUnknown DSNKind = iota
	// DSNKindFile is a local file: SQLite DSN.
	DSNKindFile
	// DSNKindRemote is a libsql://, http://, https://, ws://, or
	// wss:// remote DSN.
	DSNKindRemote
)

// ClassifyDSN reports whether dsn is a local file DSN or a remote
// DSN. ok is false for an unsupported scheme. The scheme list lives
// here only; db.Open reuses it instead of enumerating the prefixes
// again.
func ClassifyDSN(dsn string) (DSNKind, bool) {
	switch {
	case strings.HasPrefix(dsn, "file:"):
		return DSNKindFile, true
	case strings.HasPrefix(dsn, "libsql://"),
		strings.HasPrefix(dsn, "http://"),
		strings.HasPrefix(dsn, "https://"),
		strings.HasPrefix(dsn, "ws://"),
		strings.HasPrefix(dsn, "wss://"):
		return DSNKindRemote, true
	default:
		return DSNKindUnknown, false
	}
}

// configFile is the on-disk shape. Pointer fields distinguish an
// unset key (default applies) from an explicitly set empty value
// (validation rejects it). Flat nats_url and db_dsn keys are
// accepted as aliases for the nested forms.
type configFile struct {
	Mode    *string `yaml:"mode"`
	Address *string `yaml:"address"`
	Port    *int    `yaml:"port"`
	Debug   *bool   `yaml:"debug"`
	NATSURL *string `yaml:"nats_url"`
	NATS    *struct {
		URL *string `yaml:"url"`
	} `yaml:"nats"`
	DBDSN *string `yaml:"db_dsn"`
	DB    *struct {
		DSN       *string `yaml:"dsn"`
		AuthToken *string `yaml:"auth_token"`
	} `yaml:"db"`
	Roles *struct {
		Gateway   *bool `yaml:"gateway"`
		ECSWorker *bool `yaml:"ecs_worker"`
		Persister *bool `yaml:"persister"`
	} `yaml:"roles"`
}

func (f configFile) config() *Config {
	cfg := Default()
	if f.Mode != nil {
		cfg.Mode = Mode(*f.Mode)
	}
	if f.Address != nil {
		cfg.Address = *f.Address
	}
	if f.Port != nil {
		cfg.Port = *f.Port
	}
	if f.Debug != nil {
		cfg.Debug = *f.Debug
	}
	if f.NATS != nil && f.NATS.URL != nil {
		cfg.NATS.URL = *f.NATS.URL
	} else if f.NATSURL != nil {
		cfg.NATS.URL = *f.NATSURL
	}
	if f.DB != nil && f.DB.DSN != nil {
		cfg.DB.DSN = *f.DB.DSN
	} else if f.DBDSN != nil {
		cfg.DB.DSN = *f.DBDSN
	}
	if f.DB != nil && f.DB.AuthToken != nil {
		cfg.DB.AuthToken = *f.DB.AuthToken
	}
	if f.Roles != nil {
		if f.Roles.Gateway != nil {
			cfg.Roles.Gateway = *f.Roles.Gateway
		}
		if f.Roles.ECSWorker != nil {
			cfg.Roles.ECSWorker = *f.Roles.ECSWorker
		}
		if f.Roles.Persister != nil {
			cfg.Roles.Persister = *f.Roles.Persister
		}
	}
	return &cfg
}

// applyEnv applies SHEIDAN_* overrides. Empty values are treated as
// unset, except SHEIDAN_DEBUG which follows the draft "1" pattern.
func (c *Config) applyEnv() error {
	if v, ok := os.LookupEnv("SHEIDAN_MODE"); ok && v != "" {
		c.Mode = Mode(v)
	}
	if v, ok := os.LookupEnv("SHEIDAN_ADDRESS"); ok && v != "" {
		c.Address = v
	}
	if v, ok := os.LookupEnv("SHEIDAN_PORT"); ok && v != "" {
		port, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("config: SHEIDAN_PORT %q is not an integer: %w", v, err)
		}
		c.Port = port
	}
	if v, ok := os.LookupEnv("SHEIDAN_NATS_URL"); ok && v != "" {
		c.NATS.URL = v
	}
	if v, ok := os.LookupEnv("SHEIDAN_DB"); ok && v != "" {
		c.DB.DSN = v
	}
	if v, ok := os.LookupEnv("SHEIDAN_DEBUG"); ok && v != "" {
		switch strings.ToLower(v) {
		case "1", "true", "yes":
			c.Debug = true
		case "0", "false", "no":
			c.Debug = false
		default:
			return fmt.Errorf("config: SHEIDAN_DEBUG %q is not a boolean, want 1, 0, true, or false", v)
		}
	}
	return nil
}
