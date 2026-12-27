package postgres

import (
	"fmt"
	"regexp"
)

const (
	DefaultInstancesTable = "saga_instances"
	DefaultLocksTable     = "saga_locks"
)

var validSQLIdentifier = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*(\.[a-zA-Z_][a-zA-Z0-9_]*)?$`)

func sanitizeTableName(name, fallback string) string {
	if name == "" {
		return fallback
	}
	if !validSQLIdentifier.MatchString(name) {
		panic(fmt.Sprintf("saga/postgres: invalid SQL table identifier %q", name))
	}
	return name
}

// InstancesSchemaSQL returns the PostgreSQL DDL statements to create the saga instances table and indexes.
func InstancesSchemaSQL(table string) string {
	tbl := sanitizeTableName(table, DefaultInstancesTable)
	idxName := "idx_" + replaceDot(tbl) + "_name_status_updated"
	return fmt.Sprintf(`
CREATE TABLE IF NOT EXISTS %s (
	id                   TEXT PRIMARY KEY,
	name                 TEXT NOT NULL,
	definition_version   INTEGER NOT NULL DEFAULT 0,
	status               TEXT NOT NULL,
	current_step         INTEGER NOT NULL DEFAULT 0,
	revision             INTEGER NOT NULL DEFAULT 0,
	failure_reason       TEXT NOT NULL DEFAULT '',
	input                JSONB NOT NULL DEFAULT '{}'::jsonb,
	state                JSONB NULL,
	steps                JSONB NOT NULL DEFAULT '[]'::jsonb,
	metadata             JSONB NOT NULL DEFAULT '{}'::jsonb,
	next_retry_at        TIMESTAMPTZ NULL,
	wait_correlation_key TEXT NOT NULL DEFAULT '',
	wait_deadline        TIMESTAMPTZ NULL,
	created_at           TIMESTAMPTZ NOT NULL,
	updated_at           TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS %s ON %s (name, status, updated_at);
`, tbl, idxName, tbl)
}

// LocksSchemaSQL returns the PostgreSQL DDL statements to create the distributed saga locks table.
func LocksSchemaSQL(table string) string {
	tbl := sanitizeTableName(table, DefaultLocksTable)
	idxName := "idx_" + replaceDot(tbl) + "_expires_at"
	return fmt.Sprintf(`
CREATE TABLE IF NOT EXISTS %s (
	lock_key    TEXT PRIMARY KEY,
	owner_token TEXT NOT NULL,
	expires_at  TIMESTAMPTZ NULL
);
CREATE INDEX IF NOT EXISTS %s ON %s (expires_at);
`, tbl, idxName, tbl)
}

func replaceDot(s string) string {
	out := make([]byte, len(s))
	for i := range len(s) {
		if s[i] == '.' {
			out[i] = '_'
		} else {
			out[i] = s[i]
		}
	}
	return string(out)
}
