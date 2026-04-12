package db

import (
	"database/sql"

	"github.com/MrTugen/turnstile-edge/internal/edgetime"
)

// EventInsert is the parameter bag for InsertEvent. Mirrors the JS object the
// decision engine builds in src/decision-engine.js.
type EventInsert struct {
	EventID      string
	CheckinID    *int64
	RFID         *string
	DeviceSN     string
	Direction    string
	Decision     string
	Reason       string
	OldStatus    *int64
	NewStatus    *int64
	HappenedAt   string
	UploadedAt   *string
	UploadStatus string // defaults to "pending" when empty
	RetryCount   int64
	LogIndex     *int64
	RawPayload   string // pre-encoded JSON; "{}" if empty
}

// InsertEvent stores an access event idempotently — duplicate event_id values
// are silently ignored, matching the JS `INSERT OR IGNORE`.
func (e *EdgeDB) InsertEvent(ev EventInsert) error {
	uploadStatus := ev.UploadStatus
	if uploadStatus == "" {
		uploadStatus = "pending"
	}
	rawPayload := ev.RawPayload
	if rawPayload == "" {
		rawPayload = "{}"
	}

	_, err := e.db.Exec(`
		INSERT OR IGNORE INTO access_events (
			event_id, checkin_id, rfid, device_sn, direction, decision, reason,
			old_status, new_status, happened_at, uploaded_at, upload_status,
			retry_count, log_index, raw_payload
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		ev.EventID,
		nullInt64FromPtr(ev.CheckinID),
		nullStringFromPtr(ev.RFID),
		ev.DeviceSN,
		ev.Direction,
		ev.Decision,
		ev.Reason,
		nullInt64FromPtr(ev.OldStatus),
		nullInt64FromPtr(ev.NewStatus),
		ev.HappenedAt,
		nullStringFromPtr(ev.UploadedAt),
		uploadStatus,
		ev.RetryCount,
		nullInt64FromPtr(ev.LogIndex),
		rawPayload,
	)
	return err
}

// ListPendingEvents returns up to `limit` events whose upload_status is
// pending or retry, oldest first.
func (e *EdgeDB) ListPendingEvents(limit int) ([]*AccessEvent, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := e.db.Query(`
		SELECT event_id, checkin_id, rfid, device_sn, direction, decision, reason,
		       old_status, new_status, happened_at, uploaded_at, upload_status,
		       retry_count, log_index, raw_payload
		FROM access_events
		WHERE upload_status IN ('pending', 'retry')
		ORDER BY happened_at ASC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*AccessEvent
	for rows.Next() {
		ev := &AccessEvent{}
		if err := rows.Scan(
			&ev.EventID,
			&ev.CheckinID,
			&ev.RFID,
			&ev.DeviceSN,
			&ev.Direction,
			&ev.Decision,
			&ev.Reason,
			&ev.OldStatus,
			&ev.NewStatus,
			&ev.HappenedAt,
			&ev.UploadedAt,
			&ev.UploadStatus,
			&ev.RetryCount,
			&ev.LogIndex,
			&ev.RawPayload,
		); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// MarkEventsUploaded marks every event_id in ids as uploaded with the current
// timestamp. No-op for empty input.
func (e *EdgeDB) MarkEventsUploaded(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	uploadedAt := edgetime.NowSQL()
	return e.withTx(func(tx *sql.Tx) error {
		stmt, err := tx.Prepare(`UPDATE access_events SET upload_status = 'uploaded', uploaded_at = ? WHERE event_id = ?`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, id := range ids {
			if _, err := stmt.Exec(uploadedAt, id); err != nil {
				return err
			}
		}
		return nil
	})
}

// MarkEventsRetry flips every event_id in ids back to retry status and
// increments retry_count.
func (e *EdgeDB) MarkEventsRetry(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	return e.withTx(func(tx *sql.Tx) error {
		stmt, err := tx.Prepare(`UPDATE access_events SET upload_status = 'retry', retry_count = retry_count + 1 WHERE event_id = ?`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, id := range ids {
			if _, err := stmt.Exec(id); err != nil {
				return err
			}
		}
		return nil
	})
}
