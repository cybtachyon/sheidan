package db_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/cybtachyon/sheidan/db"
)

func TestOpenFileCreatesParentDirAndMigrates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "deeper", "test.db")
	gdb, err := db.Open("file:"+path, db.WithMigrate(true))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close(gdb) })
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("database file not created: %v", err)
	}
	if !gdb.Migrator().HasTable(&db.ComponentRow{}) {
		t.Fatal("ecs_components table missing after WithMigrate")
	}
	if !gdb.Migrator().HasTable(&db.SchemaRegistry{}) {
		t.Fatal("schema_registry table missing after WithMigrate")
	}
}

func TestOpenFileWithoutMigrateCreatesNoTables(t *testing.T) {
	gdb, err := db.Open("file:" + filepath.Join(t.TempDir(), "plain.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close(gdb) })
	if gdb.Migrator().HasTable(&db.ComponentRow{}) {
		t.Fatal("ecs_components exists without WithMigrate, want no migration")
	}
}

func TestOpenMemoryDSN(t *testing.T) {
	gdb, err := db.Open("file::memory:", db.WithMigrate(true))
	if err != nil {
		t.Fatalf("Open memory: %v", err)
	}
	t.Cleanup(func() { _ = db.Close(gdb) })
	if !gdb.Migrator().HasTable(&db.ComponentRow{}) {
		t.Fatal("ecs_components missing for in-memory DSN")
	}
}

func TestOpenRejectsUnsupportedDSN(t *testing.T) {
	for _, dsn := range []string{
		"",
		"   ",
		"postgres://db.example.com/app",
		"sqlite:./local.db",
		"./relative.db",
		"mongodb://db.example.com/app",
	} {
		if gdb, err := db.Open(dsn); err == nil {
			_ = db.Close(gdb)
			t.Errorf("Open(%q) = nil error, want unsupported-scheme error", dsn)
		}
	}
}

func TestOpenAuthTokenInDSNRejected(t *testing.T) {
	// The libsql driver forbids auth tokens in the DSN; Open must
	// surface that instead of silently connecting unauthenticated.
	// The rejection happens during connector construction, before
	// any network I/O.
	if gdb, err := db.Open("libsql://db.example.com?auth_token=secret"); err == nil {
		_ = db.Close(gdb)
		t.Fatal("Open with auth_token in DSN = nil error, want rejection")
	}
}

func TestOpenWithAuthTokenRemoteConnectorFailsLocally(t *testing.T) {
	// WithAuthToken must route through libsql.NewConnector, which
	// rejects an empty token during connector construction, before
	// any network I/O. The sqlite.Open path would instead try to
	// connect, so an instant error proves the connector branch.
	if gdb, err := db.Open("libsql://db.example.com", db.WithAuthToken("")); err == nil {
		_ = db.Close(gdb)
		t.Fatal("Open with empty auth token = nil error, want connector error")
	}
}

func TestOpenWithAuthTokenIgnoredForFileDSN(t *testing.T) {
	gdb, err := db.Open("file:"+filepath.Join(t.TempDir(), "token.db"),
		db.WithAuthToken("ignored"), db.WithMigrate(true))
	if err != nil {
		t.Fatalf("Open file: with auth token: %v", err)
	}
	t.Cleanup(func() { _ = db.Close(gdb) })
	if !gdb.Migrator().HasTable(&db.ComponentRow{}) {
		t.Fatal("ecs_components missing after file: open with auth token")
	}
}

func TestCloseNilIsNoop(t *testing.T) {
	if err := db.Close(nil); err != nil {
		t.Fatalf("Close(nil) = %v, want nil", err)
	}
}
