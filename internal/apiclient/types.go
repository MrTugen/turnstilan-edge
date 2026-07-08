package apiclient

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/MrTugen/turnstile-edge/internal/db"
)

// flexString unmarshals a JSON string or bare number into a Go string.
// The central API occasionally serialises string fields as numbers.
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	if len(b) >= 2 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return fmt.Errorf("flexString: %w", err)
		}
		*f = flexString(s)
		return nil
	}
	// Bare number — convert to its decimal string representation.
	var n json.Number
	if err := json.Unmarshal(b, &n); err != nil {
		return fmt.Errorf("flexString: %w", err)
	}
	*f = flexString(strconv.FormatInt(mustInt(n), 10))
	return nil
}

func mustInt(n json.Number) int64 {
	v, _ := strconv.ParseInt(n.String(), 10, 64)
	return v
}

// SnapshotResponse is the body returned by GET /internal/edge/snapshot/full.
// The participants slice is decoded directly into db.SnapshotParticipant so it
// can be passed straight into EdgeDB.ApplySnapshot.
type SnapshotResponse struct {
	Version      flexString               `json:"version"`
	Participants []db.SnapshotParticipant `json:"participants"`
}

// EventBatchRequest is the body sent to POST /internal/edge/events/batch.
//
// IMPORTANT: field declaration order matches the Node.js JSON.stringify order
// from src/api-client.js so wire bytes stay byte-identical.
type EventBatchRequest struct {
	EdgeID string         `json:"edgeId"`
	Events []EventPayload `json:"events"`
}

// EventPayload mirrors the per-event object the JS client sends. Pointer types
// preserve the JS distinction between `null` and "0" for nullable columns.
type EventPayload struct {
	EventID    string  `json:"eventId"`
	CheckinID  *int64  `json:"checkinId"`
	RFID       *string `json:"rfid"`
	DeviceSN   string  `json:"deviceSn"`
	Direction  string  `json:"direction"`
	Decision   string  `json:"decision"`
	Reason     string  `json:"reason"`
	OldStatus  *int64  `json:"oldStatus"`
	NewStatus  *int64  `json:"newStatus"`
	HappenedAt string  `json:"happenedAt"`
	LogIndex   *int64  `json:"logIndex"`
}

// EventBatchResponse is the body the central API returns. acceptedEventIds may
// be empty/missing — the outbox treats that as "all uploaded".
type EventBatchResponse struct {
	OK               bool     `json:"ok"`
	AcceptedEventIDs []string `json:"acceptedEventIds"`
}

// EventFromAccessEvent converts a stored access_events row into the wire shape.
func EventFromAccessEvent(row *db.AccessEvent) EventPayload {
	out := EventPayload{
		EventID:    row.EventID,
		DeviceSN:   row.DeviceSN,
		Direction:  row.Direction,
		Decision:   row.Decision,
		Reason:     row.Reason,
		HappenedAt: row.HappenedAt,
	}
	if row.CheckinID.Valid {
		v := row.CheckinID.Int64
		out.CheckinID = &v
	}
	if row.RFID.Valid {
		v := row.RFID.String
		out.RFID = &v
	}
	if row.OldStatus.Valid {
		v := row.OldStatus.Int64
		out.OldStatus = &v
	}
	if row.NewStatus.Valid {
		v := row.NewStatus.Int64
		out.NewStatus = &v
	}
	if row.LogIndex.Valid {
		v := row.LogIndex.Int64
		out.LogIndex = &v
	}
	return out
}
