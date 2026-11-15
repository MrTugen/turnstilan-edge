package db

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
)

// flexInt64 unmarshals JSON numbers or quoted-number strings into an int64.
// The central API occasionally serialises integer fields as strings.
type flexInt64 int64

func (f *flexInt64) UnmarshalJSON(b []byte) error {
	if len(b) >= 2 && b[0] == '"' {
		s, err := strconv.Unquote(string(b))
		if err != nil {
			return fmt.Errorf("flexInt64: %w", err)
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return fmt.Errorf("flexInt64: %w", err)
		}
		*f = flexInt64(n)
		return nil
	}
	var n int64
	if err := json.Unmarshal(b, &n); err != nil {
		return fmt.Errorf("flexInt64: %w", err)
	}
	*f = flexInt64(n)
	return nil
}

// Participant mirrors a row in the participants table. Nullable columns use
// sql.Null* so callers can distinguish "missing" from "empty".
type Participant struct {
	CheckinID          int64
	TicketID           sql.NullInt64
	FirstName          string
	LastName           string
	Birthday           sql.NullString
	Image              sql.NullString
	RFID               sql.NullString
	AccessRule         int64
	Stop               int64
	Status             int64
	SourceVersion      sql.NullString
	SourceUpdatedAt    sql.NullString
	SyncedAt           string
	LastDeviceSyncAt   sql.NullString
	LastDeviceSyncHash sql.NullString
}

// Device mirrors a row in the devices table.
type Device struct {
	SN            string
	Direction     sql.NullString
	ModelName     sql.NullString
	Firmware      sql.NullString
	LastSeenAt    string
	IPAddress     sql.NullString
	Online        int64
	RawRegPayload sql.NullString
}

// AccessEvent mirrors a row in the access_events table.
type AccessEvent struct {
	EventID      string
	CheckinID    sql.NullInt64
	RFID         sql.NullString
	DeviceSN     string
	Direction    string
	Decision     string
	Reason       string
	OldStatus    sql.NullInt64
	NewStatus    sql.NullInt64
	HappenedAt   string
	UploadedAt   sql.NullString
	UploadStatus string
	RetryCount   int64
	LogIndex     sql.NullInt64
	RawPayload   sql.NullString
}

// SnapshotParticipant is the input shape for ApplySnapshot. It mirrors the
// JSON the central API emits in /internal/edge/snapshot/full.
type SnapshotParticipant struct {
	ID         int64     `json:"id"`
	TicketID   *int64    `json:"ticketId,omitempty"`
	FirstName  string    `json:"firstName"`
	LastName   string    `json:"lastName"`
	Birthday   *string   `json:"birthday,omitempty"`
	Image      *string   `json:"image,omitempty"`
	RFID       *string   `json:"rfid,omitempty"`
	AccessRule flexInt64 `json:"accessRule"`
	Stop       flexInt64 `json:"stop"`
	Status     flexInt64 `json:"status"`
	Version    *string   `json:"version,omitempty"`
	UpdatedAt  *string   `json:"updatedAt,omitempty"`
}

// Stats is the aggregate row used by /health.
type Stats struct {
	Participants        int64
	PendingEvents       int64
	DevicesOnline       int64
	LastSnapshotAt      sql.NullString
	LastSnapshotVersion sql.NullString
}
