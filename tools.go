//go:build tools

// Package sheidan pins the direct dependencies used by later tasks.
// This file is excluded from normal builds; it exists so that
// `go mod tidy` retains the pins verified in TASK-001. Verify any
// API used against the pinned version in go.mod, not from memory.
package sheidan

import (
	_ "codeberg.org/morelj/gorm-sqlite-libsql"
	_ "github.com/gin-gonic/gin"
	_ "github.com/grafana/sobek"
	_ "github.com/mattn/go-sqlite3"
	_ "github.com/nats-io/nats-server/v2/server"
	_ "github.com/nats-io/nats.go"
	_ "github.com/tursodatabase/libsql-client-go/libsql"
	_ "gopkg.in/yaml.v3"
	_ "gorm.io/gorm"
)
