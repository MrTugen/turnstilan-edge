package db

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecentPassagesOrderLimitAndUploadedEvents(t *testing.T) {
	d := openTestDB(t)
	if err := d.ApplySnapshot([]SnapshotParticipant{{ID: 1, FirstName: "Ada", LastName: "Lovelace", Image: ptr("ada.jpg")}}, "v1"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		if err := d.InsertEvent(EventInsert{
			EventID: fmt.Sprintf("event-%02d", i), CheckinID: ptr(int64(1)),
			DeviceSN: "gate-1", Direction: "entry", Decision: "allow", Reason: "OK",
			HappenedAt: fmt.Sprintf("2026-11-15T12:00:%02d.000Z", i), UploadStatus: "uploaded",
		}); err != nil {
			t.Fatal(err)
		}
	}
	// A denial and an unknown participant must not displace an allowed scan.
	for _, ev := range []EventInsert{
		{EventID: "deny", CheckinID: ptr(int64(1)), Decision: "deny", Direction: "entry"},
		{EventID: "unknown", Decision: "allow", Direction: "entry"},
	} {
		ev.HappenedAt = "2026-11-15T13:00:00.000Z"
		if err := d.InsertEvent(ev); err != nil {
			t.Fatal(err)
		}
	}
	passages, err := d.ListRecentPassages(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(passages) != 10 || passages[0].EventID != "event-11" || passages[9].EventID != "event-02" {
		t.Fatalf("unexpected history: %+v", passages)
	}
	if passages[0].FirstName != "Ada" || passages[0].Image != "ada.jpg" {
		t.Fatalf("participant projection: %+v", passages[0])
	}
}

func TestRecentPassagesCancellationAndTimestampTies(t *testing.T) {
	d := openTestDB(t)
	events := []EventInsert{
		{EventID: "old-entry", Direction: "entry", Decision: "allow"},
		{EventID: "cancelled-entry", Direction: "entry", Decision: "allow"},
		{EventID: "cancel", Direction: "exit", Decision: "allow", RawPayload: `{"trigger":"passage_cancelled"}`},
		{EventID: "next-entry", Direction: "entry", Decision: "allow"},
		{EventID: "exit", Direction: "exit", Decision: "allow"},
	}
	for _, ev := range events {
		ev.CheckinID, ev.DeviceSN = ptr(int64(42)), "gate-1"
		ev.HappenedAt = "2026-11-15T12:00:00.000Z"
		if err := d.InsertEvent(ev); err != nil {
			t.Fatal(err)
		}
	}
	passages, err := d.ListRecentPassages(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(passages) != 3 || passages[0].EventID != "exit" || passages[1].EventID != "next-entry" || passages[2].EventID != "old-entry" {
		t.Fatalf("unexpected history after cancel: %+v", passages)
	}
	// Participant 42 is absent from the current snapshot, but history remains.
	if passages[0].CheckinID != 42 || passages[0].FirstName != "" {
		t.Fatalf("missing participant projection: %+v", passages[0])
	}
}

func TestImageMigrationPreservesExistingDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old-edge.sqlite")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	// Use the previous schema, then reopen it through the real upgrade path.
	if _, err := old.Exec(strings.Replace(strings.ReplaceAll(schemaSQL, "\r\n", "\n"), "  image TEXT,\n", "", 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO participants (checkin_id, first_name, last_name, synced_at, status) VALUES (1, 'Ada', 'Lovelace', '2026-11-15', 1)`); err != nil {
		t.Fatal(err)
	}
	_ = old.Close()
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	participant, err := d.GetParticipantByEnrollID(1)
	if err != nil || participant == nil || participant.FirstName != "Ada" || participant.Status != 1 || participant.Image.Valid {
		t.Fatalf("old participant: %+v, err: %v", participant, err)
	}
	if err := d.ApplySnapshot([]SnapshotParticipant{{ID: 1, FirstName: "Ada", LastName: "Lovelace", Image: ptr("new.jpg"), Status: 0}}, "v2"); err != nil {
		t.Fatal(err)
	}
	participant, err = d.GetParticipantByEnrollID(1)
	if err != nil || participant.Image.String != "new.jpg" || participant.Status != 1 {
		t.Fatalf("updated participant: %+v, err: %v", participant, err)
	}
	if err := d.ApplySnapshot([]SnapshotParticipant{{ID: 1, FirstName: "Ada", LastName: "Lovelace"}}, "v3"); err != nil {
		t.Fatal(err)
	}
	participant, err = d.GetParticipantByEnrollID(1)
	if err != nil || participant.Image.Valid {
		t.Fatalf("image removal: %+v, err: %v", participant, err)
	}
}
