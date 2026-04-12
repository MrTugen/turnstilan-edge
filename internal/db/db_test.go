package db

import (
	"path/filepath"
	"testing"
)

func openTestDB(t *testing.T) *EdgeDB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "edge.sqlite")
	d, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func ptr[T any](v T) *T { return &v }

func TestSchemaIdempotent(t *testing.T) {
	// Opening the same file twice must be a no-op (CREATE TABLE IF NOT EXISTS).
	path := filepath.Join(t.TempDir(), "edge.sqlite")
	d1, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := d1.Close(); err != nil {
		t.Fatal(err)
	}
	d2, err := Open(path)
	if err != nil {
		t.Fatalf("re-open: %v", err)
	}
	defer d2.Close()
	stats, err := d2.GetStats()
	if err != nil {
		t.Fatalf("GetStats: %v", err)
	}
	if stats.Participants != 0 {
		t.Errorf("expected 0 participants, got %d", stats.Participants)
	}
}

func TestUpsertDeviceAndOnlineFlag(t *testing.T) {
	d := openTestDB(t)

	if err := d.UpsertDevice(DeviceUpsert{
		SN:        "ZX0006827500",
		Direction: ptr("entry"),
		ModelName: ptr("TH900"),
		Firmware:  ptr("1.2.3"),
		IPAddress: ptr("10.0.0.5"),
	}); err != nil {
		t.Fatal(err)
	}

	devices, err := d.GetDevices()
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 {
		t.Fatalf("len = %d", len(devices))
	}
	if devices[0].Online != 1 {
		t.Errorf("Online = %d, want 1", devices[0].Online)
	}

	if err := d.MarkDeviceOffline("ZX0006827500"); err != nil {
		t.Fatal(err)
	}
	devices, _ = d.GetDevices()
	if devices[0].Online != 0 {
		t.Errorf("Online after offline = %d, want 0", devices[0].Online)
	}

	// Re-upsert flips it back to 1.
	if err := d.UpsertDevice(DeviceUpsert{SN: "ZX0006827500"}); err != nil {
		t.Fatal(err)
	}
	devices, _ = d.GetDevices()
	if devices[0].Online != 1 {
		t.Errorf("Online after re-upsert = %d, want 1", devices[0].Online)
	}
}

func TestApplySnapshotInsertsAndUpdates(t *testing.T) {
	d := openTestDB(t)

	rfid := "0a1b2c3d"
	rows := []SnapshotParticipant{
		{ID: 1, FirstName: "Ada", LastName: "Lovelace", RFID: &rfid, AccessRule: 1, Stop: 0, Status: 0},
		{ID: 2, FirstName: "Alan", LastName: "Turing", AccessRule: 0, Stop: 0, Status: 2},
	}
	if err := d.ApplySnapshot(rows, "v1"); err != nil {
		t.Fatal(err)
	}

	stats, err := d.GetStats()
	if err != nil {
		t.Fatal(err)
	}
	if stats.Participants != 2 {
		t.Errorf("Participants = %d", stats.Participants)
	}
	if !stats.LastSnapshotVersion.Valid || stats.LastSnapshotVersion.String != "v1" {
		t.Errorf("LastSnapshotVersion = %+v", stats.LastSnapshotVersion)
	}

	p, err := d.GetParticipantByEnrollID(1)
	if err != nil {
		t.Fatal(err)
	}
	if p == nil {
		t.Fatal("participant 1 not found")
	}
	if p.FirstName != "Ada" || !p.RFID.Valid || p.RFID.String != "0a1b2c3d" || p.AccessRule != 1 {
		t.Errorf("participant 1 = %+v", p)
	}
}

func TestApplySnapshotDeletesMissing(t *testing.T) {
	d := openTestDB(t)

	if err := d.ApplySnapshot([]SnapshotParticipant{
		{ID: 1, FirstName: "A", LastName: "B"},
		{ID: 2, FirstName: "C", LastName: "D"},
	}, "v1"); err != nil {
		t.Fatal(err)
	}

	// Snapshot 2 omits id=1, which must be deleted.
	if err := d.ApplySnapshot([]SnapshotParticipant{
		{ID: 2, FirstName: "C", LastName: "D"},
	}, "v2"); err != nil {
		t.Fatal(err)
	}

	if p, _ := d.GetParticipantByEnrollID(1); p != nil {
		t.Error("participant 1 should have been deleted")
	}
	if p, _ := d.GetParticipantByEnrollID(2); p == nil {
		t.Error("participant 2 should still exist")
	}
}

func TestGetParticipantByRFIDNormalises(t *testing.T) {
	d := openTestDB(t)
	rfidValue := "AA:BB:CC:DD"
	if err := d.ApplySnapshot([]SnapshotParticipant{
		{ID: 7, FirstName: "X", LastName: "Y", RFID: &rfidValue},
	}, "v1"); err != nil {
		t.Fatal(err)
	}

	p, err := d.GetParticipantByRFID("aa-bb cc:DD")
	if err != nil {
		t.Fatal(err)
	}
	if p == nil || p.CheckinID != 7 {
		t.Errorf("lookup by normalised rfid failed: %+v", p)
	}

	if p, _ := d.GetParticipantByRFID(""); p != nil {
		t.Error("empty input should return nil")
	}
}

func TestUpdateParticipantStatusAndDeviceSync(t *testing.T) {
	d := openTestDB(t)
	if err := d.ApplySnapshot([]SnapshotParticipant{
		{ID: 5, FirstName: "Foo", LastName: "Bar", Status: 0},
	}, "v1"); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateParticipantStatus(5, 1); err != nil {
		t.Fatal(err)
	}
	p, _ := d.GetParticipantByEnrollID(5)
	if p.Status != 1 {
		t.Errorf("status = %d", p.Status)
	}

	if err := d.UpdateParticipantDeviceSync(5, "abc123"); err != nil {
		t.Fatal(err)
	}
	p, _ = d.GetParticipantByEnrollID(5)
	if !p.LastDeviceSyncHash.Valid || p.LastDeviceSyncHash.String != "abc123" {
		t.Errorf("LastDeviceSyncHash = %+v", p.LastDeviceSyncHash)
	}
}

func TestInsertEventIdempotent(t *testing.T) {
	d := openTestDB(t)

	ev := EventInsert{
		EventID:    "11111111-1111-1111-1111-111111111111",
		DeviceSN:   "ZX01",
		Direction:  "entry",
		Decision:   "allow",
		Reason:     "OK",
		HappenedAt: "2024-06-15T12:00:00.000Z",
	}
	if err := d.InsertEvent(ev); err != nil {
		t.Fatal(err)
	}
	if err := d.InsertEvent(ev); err != nil {
		t.Fatalf("duplicate insert errored: %v", err)
	}

	pending, err := d.ListPendingEvents(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 {
		t.Errorf("len(pending) = %d, want 1 (idempotency)", len(pending))
	}
}

func TestListPendingEventsOrderingAndMarkUploaded(t *testing.T) {
	d := openTestDB(t)

	for i, ts := range []string{
		"2024-06-15T12:00:02.000Z",
		"2024-06-15T12:00:00.000Z",
		"2024-06-15T12:00:01.000Z",
	} {
		if err := d.InsertEvent(EventInsert{
			EventID:    "evt-" + string(rune('A'+i)),
			DeviceSN:   "ZX01",
			Direction:  "entry",
			Decision:   "allow",
			Reason:     "OK",
			HappenedAt: ts,
		}); err != nil {
			t.Fatal(err)
		}
	}

	pending, _ := d.ListPendingEvents(10)
	if len(pending) != 3 {
		t.Fatalf("len = %d", len(pending))
	}
	if pending[0].HappenedAt > pending[1].HappenedAt || pending[1].HappenedAt > pending[2].HappenedAt {
		t.Errorf("not sorted ascending: %v", []string{pending[0].HappenedAt, pending[1].HappenedAt, pending[2].HappenedAt})
	}

	if err := d.MarkEventsUploaded([]string{pending[0].EventID, pending[1].EventID}); err != nil {
		t.Fatal(err)
	}
	remaining, _ := d.ListPendingEvents(10)
	if len(remaining) != 1 {
		t.Errorf("after upload, pending len = %d, want 1", len(remaining))
	}
}

func TestMarkEventsRetryIncrementsCount(t *testing.T) {
	d := openTestDB(t)
	if err := d.InsertEvent(EventInsert{
		EventID:    "retry-1",
		DeviceSN:   "ZX01",
		Direction:  "entry",
		Decision:   "allow",
		Reason:     "OK",
		HappenedAt: "2024-06-15T12:00:00.000Z",
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.MarkEventsRetry([]string{"retry-1"}); err != nil {
		t.Fatal(err)
	}
	if err := d.MarkEventsRetry([]string{"retry-1"}); err != nil {
		t.Fatal(err)
	}
	pending, _ := d.ListPendingEvents(10)
	if len(pending) != 1 || pending[0].RetryCount != 2 || pending[0].UploadStatus != "retry" {
		t.Errorf("after two retries: %+v", pending[0])
	}
}

func TestGetStatsAggregates(t *testing.T) {
	d := openTestDB(t)

	if err := d.ApplySnapshot([]SnapshotParticipant{
		{ID: 1, FirstName: "A", LastName: "B"},
		{ID: 2, FirstName: "C", LastName: "D"},
	}, "v9"); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertDevice(DeviceUpsert{SN: "ZX01"}); err != nil {
		t.Fatal(err)
	}
	if err := d.InsertEvent(EventInsert{
		EventID:    "stats-1",
		DeviceSN:   "ZX01",
		Direction:  "entry",
		Decision:   "allow",
		Reason:     "OK",
		HappenedAt: "2024-06-15T12:00:00.000Z",
	}); err != nil {
		t.Fatal(err)
	}

	s, err := d.GetStats()
	if err != nil {
		t.Fatal(err)
	}
	if s.Participants != 2 || s.PendingEvents != 1 || s.DevicesOnline != 1 {
		t.Errorf("stats = %+v", s)
	}
	if !s.LastSnapshotVersion.Valid || s.LastSnapshotVersion.String != "v9" {
		t.Errorf("LastSnapshotVersion = %+v", s.LastSnapshotVersion)
	}
	if !s.LastSnapshotAt.Valid {
		t.Error("LastSnapshotAt should be set")
	}
}
