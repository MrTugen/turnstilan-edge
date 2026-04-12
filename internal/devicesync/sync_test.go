package devicesync

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/MrTugen/turnstile-edge/internal/db"
	"github.com/MrTugen/turnstile-edge/internal/logger"
	"github.com/MrTugen/turnstile-edge/internal/rfid"
)

// --- fakes ---

type fakeDevice struct {
	sn       string
	commands []sentCmd
	respFn   func(cmd json.RawMessage) (json.RawMessage, error)
}

type sentCmd struct {
	payload     json.RawMessage
	expectedRet string
}

func (d *fakeDevice) SN() string { return d.sn }
func (d *fakeDevice) SendCommand(_ context.Context, cmd json.RawMessage, expectedRet string) (json.RawMessage, error) {
	d.commands = append(d.commands, sentCmd{cmd, expectedRet})
	if d.respFn != nil {
		return d.respFn(cmd)
	}
	return json.RawMessage(`{"ret":"` + expectedRet + `","result":true}`), nil
}

type fakeStore struct {
	participants []*db.Participant
	synced       map[int64]string // checkinID → hash
}

func newFakeStore(ps ...*db.Participant) *fakeStore {
	return &fakeStore{participants: ps, synced: make(map[int64]string)}
}

func (s *fakeStore) ListParticipantsForDeviceSync() ([]*db.Participant, error) {
	return s.participants, nil
}
func (s *fakeStore) UpdateParticipantDeviceSync(id int64, hash string) error {
	s.synced[id] = hash
	return nil
}

type fakeRegistry struct{ devs []DeviceConn }

func (r *fakeRegistry) List() []DeviceConn { return r.devs }

// --- tests ---

func TestSyncAllNoDevicesIsNoop(t *testing.T) {
	store := newFakeStore(&db.Participant{
		CheckinID: 1,
		FirstName: "A",
		LastName:  "B",
		RFID:      sql.NullString{String: "aabb", Valid: true},
	})
	reg := &fakeRegistry{}
	syncer := New(store, reg, logger.Discard(), rfid.FormatWiegand34)

	if err := syncer.SyncAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.synced) != 0 {
		t.Error("should not have synced anything without devices")
	}
}

func TestSyncAllSendsTriplePerParticipant(t *testing.T) {
	store := newFakeStore(
		&db.Participant{
			CheckinID: 42,
			FirstName: "Ola",
			LastName:  "N",
			RFID:      sql.NullString{String: "aabbccdd", Valid: true},
		},
	)
	dev := &fakeDevice{sn: "ZX01"}
	reg := &fakeRegistry{devs: []DeviceConn{dev}}
	syncer := New(store, reg, logger.Discard(), rfid.FormatWiegand34)

	if err := syncer.SyncAll(context.Background()); err != nil {
		t.Fatal(err)
	}

	if len(dev.commands) != 3 {
		t.Fatalf("commands = %d, want 3", len(dev.commands))
	}
	if dev.commands[0].expectedRet != "setuserinfo" {
		t.Errorf("[0] = %q", dev.commands[0].expectedRet)
	}
	if dev.commands[1].expectedRet != "setuserlock" {
		t.Errorf("[1] = %q", dev.commands[1].expectedRet)
	}
	if dev.commands[2].expectedRet != "enableuser" {
		t.Errorf("[2] = %q", dev.commands[2].expectedRet)
	}

	// Hash should be persisted.
	if _, ok := store.synced[42]; !ok {
		t.Error("hash not persisted for checkin_id 42")
	}
}

func TestSyncAllSkipsUnchangedHash(t *testing.T) {
	p := &db.Participant{
		CheckinID: 42,
		FirstName: "Ola",
		LastName:  "N",
		RFID:      sql.NullString{String: "aabbccdd", Valid: true},
	}
	// Pre-compute the hash so the participant looks "already synced".
	p.LastDeviceSyncHash = sql.NullString{String: ParticipantSyncHash(p), Valid: true}

	store := newFakeStore(p)
	dev := &fakeDevice{sn: "ZX01"}
	reg := &fakeRegistry{devs: []DeviceConn{dev}}
	syncer := New(store, reg, logger.Discard(), rfid.FormatWiegand34)

	if err := syncer.SyncAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(dev.commands) != 0 {
		t.Errorf("commands = %d, want 0 (unchanged hash)", len(dev.commands))
	}
}

func TestSyncAllDeviceRejectStopsSequence(t *testing.T) {
	store := newFakeStore(
		&db.Participant{
			CheckinID: 42,
			FirstName: "Ola",
			LastName:  "N",
			RFID:      sql.NullString{String: "aabbccdd", Valid: true},
		},
	)
	dev := &fakeDevice{
		sn: "ZX01",
		respFn: func(cmd json.RawMessage) (json.RawMessage, error) {
			// Reject the first command.
			return json.RawMessage(`{"ret":"setuserinfo","result":false,"reason":"full"}`), nil
		},
	}
	reg := &fakeRegistry{devs: []DeviceConn{dev}}
	syncer := New(store, reg, logger.Discard(), rfid.FormatWiegand34)

	if err := syncer.SyncAll(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Only 1 command should be sent (setuserinfo), then sequence aborts.
	if len(dev.commands) != 1 {
		t.Errorf("commands = %d, want 1", len(dev.commands))
	}
	// Hash should NOT be persisted.
	if _, ok := store.synced[42]; ok {
		t.Error("hash should not be persisted on reject")
	}
}

func TestSyncAllMultipleDevices(t *testing.T) {
	store := newFakeStore(
		&db.Participant{
			CheckinID: 1,
			FirstName: "A",
			LastName:  "B",
			RFID:      sql.NullString{String: "aabb", Valid: true},
		},
	)
	dev1 := &fakeDevice{sn: "ZX01"}
	dev2 := &fakeDevice{sn: "ZX02"}
	reg := &fakeRegistry{devs: []DeviceConn{dev1, dev2}}
	syncer := New(store, reg, logger.Discard(), rfid.FormatWiegand34)

	if err := syncer.SyncAll(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Each device should get the triple.
	if len(dev1.commands) != 3 || len(dev2.commands) != 3 {
		t.Errorf("dev1=%d dev2=%d, want 3 each", len(dev1.commands), len(dev2.commands))
	}
}
