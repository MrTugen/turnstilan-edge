package decision

import (
	"database/sql"
	"testing"
	"time"

	"github.com/MrTugen/turnstile-edge/internal/db"
	"github.com/MrTugen/turnstile-edge/internal/logger"
)

type fakeStore struct {
	statusCalls []statusCall
	events      []db.EventInsert
}

type statusCall struct {
	checkinID int64
	newStatus int64
}

func (f *fakeStore) UpdateParticipantStatus(checkinID, newStatus int64) error {
	f.statusCalls = append(f.statusCalls, statusCall{checkinID, newStatus})
	return nil
}

func (f *fakeStore) InsertEvent(ev db.EventInsert) error {
	f.events = append(f.events, ev)
	return nil
}

func newEngine() (*Engine, *fakeStore) {
	store := &fakeStore{}
	return New(store, logger.Discard()), store
}

func participant(id int64, status, accessRule, stop int64) *db.Participant {
	return &db.Participant{
		CheckinID:  id,
		FirstName:  "First",
		LastName:   "Last",
		Status:     status,
		AccessRule: accessRule,
		Stop:       stop,
		RFID:       sql.NullString{String: "0a1b2c3d", Valid: true},
	}
}

// fixedAfternoon is a deterministic mid-day time well outside the night-lock
// window in any reasonable timezone.
var fixedAfternoon = time.Date(2024, 6, 15, 14, 30, 0, 0, time.UTC)

func TestUnknownCardDeny(t *testing.T) {
	e, store := newEngine()
	res := e.Evaluate(Input{
		Participant: nil,
		Direction:   DirectionEntry,
		EventTime:   fixedAfternoon,
		DeviceSN:    "ZX01",
	})
	if res.Allow {
		t.Error("expected deny")
	}
	if res.Reason != ReasonUnknownCard || res.Message != "Ukjent bånd" {
		t.Errorf("got %s/%q", res.Reason, res.Message)
	}
	if len(store.statusCalls) != 0 {
		t.Errorf("status should not change on unknown card, got %d calls", len(store.statusCalls))
	}
	if len(store.events) != 1 {
		t.Errorf("expected 1 event, got %d", len(store.events))
	}
	if store.events[0].Decision != "deny" {
		t.Errorf("event decision = %q", store.events[0].Decision)
	}
}

func TestStopActiveDeny(t *testing.T) {
	e, store := newEngine()
	res := e.Evaluate(Input{
		Participant: participant(1, StatusOutside, 0, 1),
		Direction:   DirectionEntry,
		EventTime:   fixedAfternoon,
		DeviceSN:    "ZX01",
	})
	if res.Allow || res.Reason != ReasonStopActive || res.Message != "Kontakt vaktene" {
		t.Errorf("got %+v", res)
	}
	if len(store.statusCalls) != 0 {
		t.Error("stop should not change status")
	}
}

func TestEntryAlreadyInsideAllows(t *testing.T) {
	e, store := newEngine()
	res := e.Evaluate(Input{
		Participant: participant(1, StatusInside, 0, 0),
		Direction:   DirectionEntry,
		EventTime:   fixedAfternoon,
		DeviceSN:    "ZX01",
	})
	if !res.Allow || res.Reason != ReasonOK || res.Message != "Velkommen inn" {
		t.Errorf("got %+v", res)
	}
	// Status should be (re)set to inside (idempotent).
	if len(store.statusCalls) != 1 || store.statusCalls[0].newStatus != StatusInside {
		t.Errorf("status calls = %+v", store.statusCalls)
	}
}

func TestEntryInvalidStatusDeny(t *testing.T) {
	e, _ := newEngine()
	res := e.Evaluate(Input{
		Participant: participant(1, 99, 0, 0),
		Direction:   DirectionEntry,
		EventTime:   fixedAfternoon,
		DeviceSN:    "ZX01",
	})
	if res.Allow || res.Reason != ReasonInvalidStatusForEntry {
		t.Errorf("got %+v", res)
	}
}

func TestEntryAllowFromOutside(t *testing.T) {
	e, store := newEngine()
	res := e.Evaluate(Input{
		Participant: participant(42, StatusOutside, 0, 0),
		Direction:   DirectionEntry,
		EventTime:   fixedAfternoon,
		DeviceSN:    "ZX01",
	})
	if !res.Allow || res.Reason != ReasonOK || res.Message != "Velkommen inn" {
		t.Errorf("got %+v", res)
	}
	if len(store.statusCalls) != 1 || store.statusCalls[0] != (statusCall{42, StatusInside}) {
		t.Errorf("status calls = %+v", store.statusCalls)
	}
	if store.events[0].NewStatus == nil || *store.events[0].NewStatus != StatusInside {
		t.Errorf("event NewStatus = %v", store.events[0].NewStatus)
	}
}

func TestEntryAllowFromUnknown(t *testing.T) {
	e, store := newEngine()
	res := e.Evaluate(Input{
		Participant: participant(7, StatusUnknown, 0, 0),
		Direction:   DirectionEntry,
		EventTime:   fixedAfternoon,
		DeviceSN:    "ZX01",
	})
	if !res.Allow {
		t.Errorf("expected allow, got %+v", res)
	}
	if len(store.statusCalls) != 1 || store.statusCalls[0].newStatus != StatusInside {
		t.Errorf("status calls = %+v", store.statusCalls)
	}
}

func TestExitNotInsideAllows(t *testing.T) {
	e, store := newEngine()
	res := e.Evaluate(Input{
		Participant: participant(1, StatusOutside, 0, 0),
		Direction:   DirectionExit,
		EventTime:   fixedAfternoon,
		DeviceSN:    "ZX01",
	})
	if !res.Allow || res.Reason != ReasonOK || res.Message != "Ha det" {
		t.Errorf("got %+v", res)
	}
	// Status should be set to outside (self-correcting).
	if len(store.statusCalls) != 1 || store.statusCalls[0].newStatus != StatusOutside {
		t.Errorf("status calls = %+v", store.statusCalls)
	}
}

func TestExitNightLockDeny(t *testing.T) {
	e, store := newEngine()
	loc, err := time.LoadLocation("Europe/Oslo")
	if err != nil {
		t.Skipf("Europe/Oslo unavailable: %v", err)
	}
	at := time.Date(2024, 6, 15, 2, 30, 0, 0, loc) // 02:30 local — locked
	res := e.Evaluate(Input{
		Participant: participant(1, StatusInside, 1, 0),
		Direction:   DirectionExit,
		EventTime:   at,
		DeviceSN:    "ZX01",
	})
	if res.Allow || res.Reason != ReasonNightLock || res.Message != "Kan ikke forlate hallen nå" {
		t.Errorf("got %+v", res)
	}
	if len(store.statusCalls) != 0 {
		t.Error("night lock should not change status")
	}
}

func TestExitAllow(t *testing.T) {
	e, store := newEngine()
	res := e.Evaluate(Input{
		Participant: participant(99, StatusInside, 0, 0),
		Direction:   DirectionExit,
		EventTime:   fixedAfternoon,
		DeviceSN:    "ZX01",
	})
	if !res.Allow || res.Reason != ReasonOK || res.Message != "Ha det" {
		t.Errorf("got %+v", res)
	}
	if len(store.statusCalls) != 1 || store.statusCalls[0] != (statusCall{99, StatusOutside}) {
		t.Errorf("status calls = %+v", store.statusCalls)
	}
}

func TestUnknownDirectionDeny(t *testing.T) {
	e, _ := newEngine()
	res := e.Evaluate(Input{
		Participant: participant(1, StatusInside, 0, 0),
		Direction:   "sideways",
		EventTime:   fixedAfternoon,
		DeviceSN:    "ZX01",
	})
	if res.Allow || res.Reason != ReasonUnknownDirection || res.Message != "Ukjent retning" {
		t.Errorf("got %+v", res)
	}
}

func TestEventCarriesNormalisedRFIDAndIDs(t *testing.T) {
	e, store := newEngine()
	p := participant(123, StatusOutside, 0, 0)
	p.RFID = sql.NullString{String: "AA:BB:CC:DD", Valid: true}

	e.Evaluate(Input{
		Participant: p,
		Direction:   DirectionEntry,
		EventTime:   fixedAfternoon,
		DeviceSN:    "ZX01",
	})

	ev := store.events[0]
	if ev.CheckinID == nil || *ev.CheckinID != 123 {
		t.Errorf("CheckinID = %v", ev.CheckinID)
	}
	if ev.RFID == nil || *ev.RFID != "aabbccdd" {
		t.Errorf("RFID = %v, want lowercase no separators", ev.RFID)
	}
	if ev.EventID == "" {
		t.Error("EventID should be a UUID, not empty")
	}
}
