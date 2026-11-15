package db

import (
	"database/sql"
	"errors"

	"github.com/MrTugen/turnstile-edge/internal/edgetime"
	"github.com/MrTugen/turnstile-edge/internal/rfid"
)

const participantSelectColumns = `
  checkin_id, ticket_id, first_name, last_name, birthday, image, rfid,
  access_rule, stop, status, source_version, source_updated_at, synced_at,
  last_device_sync_at, last_device_sync_hash
`

func scanParticipant(s scanner) (*Participant, error) {
	p := &Participant{}
	err := s.Scan(
		&p.CheckinID,
		&p.TicketID,
		&p.FirstName,
		&p.LastName,
		&p.Birthday,
		&p.Image,
		&p.RFID,
		&p.AccessRule,
		&p.Stop,
		&p.Status,
		&p.SourceVersion,
		&p.SourceUpdatedAt,
		&p.SyncedAt,
		&p.LastDeviceSyncAt,
		&p.LastDeviceSyncHash,
	)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// scanner is satisfied by both *sql.Row and *sql.Rows so the helpers above can
// be used in either context.
type scanner interface {
	Scan(dest ...any) error
}

// GetParticipantByEnrollID returns the participant or (nil, nil) if missing.
func (e *EdgeDB) GetParticipantByEnrollID(checkinID int64) (*Participant, error) {
	row := e.db.QueryRow(`SELECT `+participantSelectColumns+` FROM participants WHERE checkin_id = ?`, checkinID)
	p, err := scanParticipant(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return p, err
}

// GetParticipantByRFID returns the participant matching a normalised RFID, or
// (nil, nil) if not found / input is empty.
func (e *EdgeDB) GetParticipantByRFID(value string) (*Participant, error) {
	normalized := rfid.Normalize(value)
	if normalized == "" {
		return nil, nil
	}
	row := e.db.QueryRow(`SELECT `+participantSelectColumns+` FROM participants WHERE rfid = ?`, normalized)
	p, err := scanParticipant(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return p, err
}

// ListParticipantsForDeviceSync returns every participant with a non-empty
// RFID, ordered by checkin_id ascending. This is the input set for the
// per-device enrollment loop.
func (e *EdgeDB) ListParticipantsForDeviceSync() ([]*Participant, error) {
	rows, err := e.db.Query(`
		SELECT ` + participantSelectColumns + `
		FROM participants
		WHERE rfid IS NOT NULL AND rfid != ''
		ORDER BY checkin_id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*Participant
	for rows.Next() {
		p, err := scanParticipant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UpdateParticipantStatus sets a single participant's status column. Used by
// the decision engine when an entry/exit is granted.
func (e *EdgeDB) UpdateParticipantStatus(checkinID, newStatus int64) error {
	_, err := e.db.Exec(`UPDATE participants SET status = ? WHERE checkin_id = ?`, newStatus, checkinID)
	return err
}

// UpdateParticipantDeviceSync stores the most recent successful device-sync
// hash for a participant, used to skip unchanged entries on the next pass.
func (e *EdgeDB) UpdateParticipantDeviceSync(checkinID int64, hash string) error {
	_, err := e.db.Exec(
		`UPDATE participants SET last_device_sync_hash = ?, last_device_sync_at = ? WHERE checkin_id = ?`,
		hash, edgetime.NowSQL(), checkinID,
	)
	return err
}

// ApplySnapshot is the transactional full-replace used by SyncService. Every
// row in `rows` is upserted; existing participants whose checkin_id is not in
// the snapshot are deleted; sync_meta is updated atomically with the rest.
func (e *EdgeDB) ApplySnapshot(rows []SnapshotParticipant, sourceVersion string) error {
	ts := edgetime.NowSQL()

	return e.withTx(func(tx *sql.Tx) error {
		existingRows, err := tx.Query(`SELECT checkin_id FROM participants`)
		if err != nil {
			return err
		}
		existing := make(map[int64]struct{})
		for existingRows.Next() {
			var id int64
			if err := existingRows.Scan(&id); err != nil {
				existingRows.Close()
				return err
			}
			existing[id] = struct{}{}
		}
		existingRows.Close()
		if err := existingRows.Err(); err != nil {
			return err
		}

		upsert, err := tx.Prepare(`
			INSERT INTO participants (
				checkin_id, ticket_id, first_name, last_name, birthday, image, rfid,
				access_rule, stop, status, source_version, source_updated_at, synced_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(checkin_id) DO UPDATE SET
				ticket_id = excluded.ticket_id,
				first_name = excluded.first_name,
				last_name = excluded.last_name,
				birthday = excluded.birthday,
				image = excluded.image,
				rfid = excluded.rfid,
				access_rule = excluded.access_rule,
				stop = excluded.stop,
				source_version = excluded.source_version,
				source_updated_at = excluded.source_updated_at,
				synced_at = excluded.synced_at
		`)
		if err != nil {
			return err
		}
		defer upsert.Close()

		incoming := make(map[int64]struct{}, len(rows))
		for _, row := range rows {
			incoming[row.ID] = struct{}{}

			version := strFromPtr(row.Version)
			if version == "" {
				version = sourceVersion
			}

			normalizedRFID := normalizedRFIDValue(row.RFID)

			if _, err := upsert.Exec(
				row.ID,
				nullInt64FromPtr(row.TicketID),
				row.FirstName,
				row.LastName,
				nullStringFromPtr(row.Birthday),
				nullStringFromPtr(row.Image),
				normalizedRFID,
				int64(row.AccessRule),
				int64(row.Stop),
				int64(row.Status),
				version,
				nullStringFromPtr(row.UpdatedAt),
				ts,
			); err != nil {
				return err
			}
		}

		deleteStmt, err := tx.Prepare(`DELETE FROM participants WHERE checkin_id = ?`)
		if err != nil {
			return err
		}
		defer deleteStmt.Close()
		for id := range existing {
			if _, present := incoming[id]; present {
				continue
			}
			if _, err := deleteStmt.Exec(id); err != nil {
				return err
			}
		}

		if err := setMetaTx(tx, "last_snapshot_at", ts, ts); err != nil {
			return err
		}
		if sourceVersion != "" {
			if err := setMetaTx(tx, "last_snapshot_version", sourceVersion, ts); err != nil {
				return err
			}
		}
		return nil
	})
}

// normalizedRFIDValue returns either a non-empty normalised RFID or NULL,
// matching the JS behaviour where `normalizeRfid()` falls through to null.
func normalizedRFIDValue(in *string) any {
	if in == nil {
		return nil
	}
	v := rfid.Normalize(*in)
	if v == "" {
		return nil
	}
	return v
}

func strFromPtr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func nullStringFromPtr(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullInt64FromPtr(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}
