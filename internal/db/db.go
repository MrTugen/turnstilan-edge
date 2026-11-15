// Package db wraps the local SQLite cache used by the edge daemon. It owns
// the schema, all queries, and the transactional snapshot-apply logic. The
// SQL is intentionally identical to the Node.js implementation in src/db.js
// so existing on-disk databases survive the cutover unchanged.
package db

import (
	"database/sql"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

// EdgeDB is the handle to the local SQLite store. All methods are safe to call
// from multiple goroutines; the underlying *sql.DB has its own mutex pool.
type EdgeDB struct {
	db *sql.DB
}

// Open opens (or creates) the SQLite file at path, ensures the parent
// directory exists, enables WAL + foreign keys, and runs the schema migration.
func Open(path string) (*EdgeDB, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create db directory: %w", err)
		}
	}

	sqlDB, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// modernc.org/sqlite serialises writes through a single connection, so we
	// keep the pool small to avoid SQLITE_BUSY surprises under contention.
	sqlDB.SetMaxOpenConns(1)

	if _, err := sqlDB.Exec("PRAGMA journal_mode = WAL;"); err != nil {
		return nil, fmt.Errorf("set journal_mode: %w", err)
	}
	if _, err := sqlDB.Exec("PRAGMA foreign_keys = ON;"); err != nil {
		return nil, fmt.Errorf("set foreign_keys: %w", err)
	}
	if _, err := sqlDB.Exec(schemaSQL); err != nil {
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	// Existing edge databases predate participant photos. Add the nullable
	// column once, preserving the participant cache and event outbox.
	if err := ensureParticipantImage(sqlDB); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("migrate participant image: %w", err)
	}

	return &EdgeDB{db: sqlDB}, nil
}

func ensureParticipantImage(store *sql.DB) error {
	rows, err := store.Query(`PRAGMA table_info(participants)`)
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			_ = rows.Close()
			return err
		}
		found = found || name == "image"
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil || found {
		return err
	}
	_, err = store.Exec(`ALTER TABLE participants ADD COLUMN image TEXT`)
	return err
}

// Close releases the underlying *sql.DB.
func (e *EdgeDB) Close() error {
	return e.db.Close()
}

// withTx runs fn inside a transaction, committing on success and rolling back
// on any error. Mirrors the Node.js `transaction(fn)` helper.
func (e *EdgeDB) withTx(fn func(*sql.Tx) error) error {
	tx, err := e.db.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
