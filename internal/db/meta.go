package db

import (
	"database/sql"
	"errors"

	"github.com/MrTugen/turnstile-edge/internal/edgetime"
)

// SetMeta upserts a sync_meta row outside of any caller transaction.
func (e *EdgeDB) SetMeta(key, value string) error {
	_, err := e.db.Exec(`
		INSERT INTO sync_meta (key, value, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
	`, key, value, edgetime.NowSQL())
	return err
}

// setMetaTx upserts a sync_meta row inside an existing transaction. Used by
// ApplySnapshot to keep the meta update atomic with the participant changes.
func setMetaTx(tx *sql.Tx, key, value, ts string) error {
	_, err := tx.Exec(`
		INSERT INTO sync_meta (key, value, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
	`, key, value, ts)
	return err
}

// GetMeta returns the value associated with key, or "" if missing.
func (e *EdgeDB) GetMeta(key string) (string, error) {
	var value string
	err := e.db.QueryRow(`SELECT value FROM sync_meta WHERE key = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

// GetStats returns the aggregate row used by the /health endpoint.
func (e *EdgeDB) GetStats() (Stats, error) {
	var s Stats
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM participants`).Scan(&s.Participants); err != nil {
		return s, err
	}
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM access_events WHERE upload_status IN ('pending','retry')`).Scan(&s.PendingEvents); err != nil {
		return s, err
	}
	if err := e.db.QueryRow(`SELECT COUNT(*) FROM devices WHERE online = 1`).Scan(&s.DevicesOnline); err != nil {
		return s, err
	}
	if v, err := e.GetMeta("last_snapshot_at"); err != nil {
		return s, err
	} else if v != "" {
		s.LastSnapshotAt = sql.NullString{String: v, Valid: true}
	}
	if v, err := e.GetMeta("last_snapshot_version"); err != nil {
		return s, err
	} else if v != "" {
		s.LastSnapshotVersion = sql.NullString{String: v, Valid: true}
	}
	return s, nil
}
