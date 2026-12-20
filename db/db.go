// Package db opens GORM connections for Sheidan hosts and persists
// ECS state as (entity_id, component_type) rows with JSON payloads
// and schema_version columns.
//
// A DSN names either a local SQLite file (file: scheme, served by
// the mattn/go-sqlite3 driver through the libsql client's file
// delegation) or a remote Turso or sqld database (libsql://,
// http://, https://, ws://, or wss://, served by
// tursodatabase/libsql-client-go). The connection is handed to the
// morelj/gorm-sqlite-libsql GORM dialector, which knows both.
//
// The DSN and auth-token handling follow the pattern proven by the
// sheidan-draft, reimplemented here: the libsql driver rejects auth
// tokens carried in the DSN, so WithAuthToken applies the token to
// a libsql connector instead of the DSN text.
package db

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	sqlite "codeberg.org/morelj/gorm-sqlite-libsql"
	// Registers "sqlite3", the driver the libsql client delegates
	// file: DSNs to.
	_ "github.com/mattn/go-sqlite3"
	"github.com/tursodatabase/libsql-client-go/libsql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// dsnKind classifies a DSN for driver selection.
type dsnKind int

const (
	dsnKindUnknown dsnKind = iota
	dsnKindFile
	dsnKindRemote
)

// Option configures Open.
type Option func(*openConfig)

// openConfig holds the applied Open options.
type openConfig struct {
	authToken string
	migrate   bool
}

// WithAuthToken sets the auth token for a remote connection. The
// libsql driver rejects auth tokens in the DSN, so the token is
// applied to the connector instead. Local file: connections ignore
// it.
func WithAuthToken(token string) Option {
	return func(c *openConfig) {
		c.authToken = token
	}
}

// WithMigrate requests AutoMigrate of the ECS and metadata models
// (see Migrate) as part of Open. Without it, Open only connects;
// the host migrates explicitly.
func WithMigrate(enabled bool) Option {
	return func(c *openConfig) {
		c.migrate = enabled
	}
}

// Open opens a GORM connection for the given DSN.
//
// A file: DSN opens a local SQLite file, creating its parent
// directory when needed. A libsql://, http://, https://, ws://, or
// wss:// DSN opens a remote Turso or sqld database. Any other DSN
// is rejected before a driver is consulted.
func Open(dsn string, opts ...Option) (*gorm.DB, error) {
	cfg := openConfig{}
	for _, opt := range opts {
		opt(&cfg)
	}
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("db: DSN must not be empty")
	}
	kind, err := classifyDSN(dsn)
	if err != nil {
		return nil, err
	}
	if kind == dsnKindFile {
		if err := prepareFileDir(dsn); err != nil {
			return nil, err
		}
	}
	dialector, err := dialectorFor(dsn, kind, cfg)
	if err != nil {
		return nil, err
	}
	gdb, err := gorm.Open(dialector, &gorm.Config{
		// Warn level keeps routine ErrRecordNotFound probes (the
		// repository's normal "absent" answer) out of the logs
		// while surfacing real faults.
		Logger: logger.Default.LogMode(logger.Warn),
	})
	if err != nil {
		return nil, fmt.Errorf("db: open %q: %w", dsn, err)
	}
	if kind == dsnKindFile {
		// A single connection keeps the local SQLite file free of
		// writer locks between the flush writer and readers.
		if sqlDB, err := gdb.DB(); err == nil {
			sqlDB.SetMaxOpenConns(1)
		}
	}
	if cfg.migrate {
		if err := Migrate(gdb); err != nil {
			return nil, err
		}
	}
	return gdb, nil
}

// Close closes the underlying *sql.DB of gdb.
func Close(gdb *gorm.DB) error {
	if gdb == nil {
		return nil
	}
	sqlDB, err := gdb.DB()
	if err != nil {
		return fmt.Errorf("db: close: %w", err)
	}
	return sqlDB.Close()
}

// classifyDSN reports whether dsn is a local file DSN or a remote
// DSN, rejecting schemes Open does not serve.
func classifyDSN(dsn string) (dsnKind, error) {
	switch {
	case strings.HasPrefix(dsn, "file:"):
		return dsnKindFile, nil
	case strings.HasPrefix(dsn, "libsql://"),
		strings.HasPrefix(dsn, "http://"),
		strings.HasPrefix(dsn, "https://"),
		strings.HasPrefix(dsn, "ws://"),
		strings.HasPrefix(dsn, "wss://"):
		return dsnKindRemote, nil
	default:
		return dsnKindUnknown, fmt.Errorf("db: DSN %q has an unsupported scheme, want file:, libsql://, http(s)://, or ws(s)://", dsn)
	}
}

// dialectorFor selects the GORM dialector for a DSN. A remote DSN
// with an auth token uses a libsql connector, because the libsql
// driver rejects auth tokens in the DSN. A file: DSN ignores the
// auth token entirely.
func dialectorFor(dsn string, kind dsnKind, cfg openConfig) (gorm.Dialector, error) {
	if kind == dsnKindRemote && cfg.authToken != "" {
		connector, err := libsql.NewConnector(dsn, libsql.WithAuthToken(cfg.authToken))
		if err != nil {
			return nil, fmt.Errorf("db: libsql connector for %q: %w", dsn, err)
		}
		return sqlite.New(sqlite.Config{Conn: sql.OpenDB(connector)}), nil
	}
	return sqlite.Open(dsn), nil
}

// prepareFileDir creates the parent directory of a file: DSN, so
// the mattn driver can create the database file. In-memory DSNs and
// DSNs whose parent already exists on the path need no work.
func prepareFileDir(dsn string) error {
	path := strings.TrimPrefix(dsn, "file:")
	path = strings.TrimPrefix(path, "//")
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}
	if path == "" || path == ":memory:" {
		return nil
	}
	dir := filepath.Dir(path)
	if dir == "" || dir == "." {
		return nil
	}
	return os.MkdirAll(dir, 0o755)
}
