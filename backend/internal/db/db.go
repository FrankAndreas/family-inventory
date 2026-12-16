// Package db opens the SQLite database and brings it to the schema of version 0002, the last migration (Alembic) of
// the Python backend this one replaced. The Go backend does not migrate: an empty database gets the schema, a
// database at 0002 is used as it is, anything else is refused.
package db

import (
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "github.com/mattn/go-sqlite3"
)

// Head is the schema version this backend works on (in the table alembic_version, named by the tool that began it).
const Head = "0002"

// create_0002.sql holds the statements Alembic ran, so a new database has the same schema as an older one.
//
//go:embed create_0002.sql
var createSchema string

// Open opens the database of a URL (sqlite:///relative.db, sqlite:////absolute.db), creating its
// folder. Every connection enforces foreign keys; there is exactly one connection, which serialises all access
// (SQLite allows one writer anyway, and the default rollback journal blocks readers during a write: one handle
// avoids "database is locked" without retries). No WAL.
func Open(url string) (*sql.DB, error) {
	const prefix = "sqlite:///"
	path, ok := strings.CutPrefix(url, prefix)
	if !ok || path == "" {
		return nil, fmt.Errorf("db: DATABASE_URL %q is not a sqlite:/// URL", url)
	}
	dsn := "file::memory:"
	if path != ":memory:" {
		// A path with "?" or "#" is not supported (the driver would read it as DSN options)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, fmt.Errorf("db: %w", err)
		}
		dsn = "file:" + path
	}
	conn, err := sql.Open("sqlite3", dsn+"?_foreign_keys=on&_busy_timeout=5000")
	if err != nil {
		return nil, fmt.Errorf("db: %w", err)
	}
	conn.SetMaxOpenConns(1)
	if err := conn.Ping(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("db: %w", err)
	}
	return conn, nil
}

// Setup creates the schema in an empty database (and records version 0002), accepts a database at 0002 and refuses
// everything else with an error naming what it found.
func Setup(conn *sql.DB) error {
	var versioned, tables int
	if err := conn.QueryRow(`SELECT
			coalesce(sum(name = 'alembic_version'), 0), count(*)
		FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite\_%' ESCAPE '\'`).Scan(&versioned, &tables); err != nil {
		return fmt.Errorf("db: %w", err)
	}
	switch {
	case tables == 0:
		return create(conn)
	case versioned == 0:
		return errors.New("db: the database has tables but no alembic_version: not an inventory database")
	}
	var versions []string
	rows, err := conn.Query("SELECT version_num FROM alembic_version")
	if err != nil {
		return fmt.Errorf("db: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return fmt.Errorf("db: %w", err)
		}
		versions = append(versions, v)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("db: %w", err)
	}
	if len(versions) != 1 || versions[0] != Head {
		return fmt.Errorf("db: the database is at version %q, this backend needs %s", strings.Join(versions, ","), Head)
	}
	return nil
}

func create(conn *sql.DB) error {
	tx, err := conn.Begin()
	if err != nil {
		return fmt.Errorf("db: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(createSchema); err != nil {
		return fmt.Errorf("db: creating the schema: %w", err)
	}
	if _, err := tx.Exec("INSERT INTO alembic_version (version_num) VALUES (?)", Head); err != nil {
		return fmt.Errorf("db: %w", err)
	}
	return tx.Commit()
}
