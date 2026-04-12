// Package decision implements the entry/exit access state machine. Derived
// from the original Node.js src/decision-engine.js with the following
// behavioural changes:
//
//   - ALREADY_INSIDE (entry while status=inside) is now ALLOW — the status is
//     set to inside (idempotent) and the participant passes through.
//   - NOT_INSIDE (exit while status≠inside) is now ALLOW — the status is set
//     to outside and the participant passes through. This handles edge cases
//     where a participant left without scanning and needs to self-correct.
package decision

import (
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/MrTugen/turnstile-edge/internal/db"
	"github.com/MrTugen/turnstile-edge/internal/edgetime"
	"github.com/MrTugen/turnstile-edge/internal/rfid"
)

// Direction values accepted by Evaluate.
const (
	DirectionEntry = "entry"
	DirectionExit  = "exit"
)

// Reason codes stored in access_events.reason.
const (
	ReasonOK                    = "OK"
	ReasonUnknownCard           = "UNKNOWN_CARD"
	ReasonStopActive            = "STOP_ACTIVE"
	ReasonInvalidStatusForEntry = "INVALID_STATUS_FOR_ENTRY"
	ReasonNightLock             = "NIGHT_LOCK"
	ReasonUnknownDirection      = "UNKNOWN_DIRECTION"
)

// Participant status values stored in the participants table.
const (
	StatusOutside = 0
	StatusInside  = 1
	StatusUnknown = 2
)

// Store is the subset of *db.EdgeDB the engine needs. Splitting it out lets
// the unit tests use a fake without spinning up SQLite.
type Store interface {
	UpdateParticipantStatus(checkinID, newStatus int64) error
	InsertEvent(ev db.EventInsert) error
}

// Engine evaluates RFID scans against participant state.
type Engine struct {
	store  Store
	logger *slog.Logger
}

// New constructs an Engine. The logger is used for one structured info entry
// per decision.
func New(store Store, logger *slog.Logger) *Engine {
	return &Engine{store: store, logger: logger}
}

// Input bundles everything the engine needs about a single scan.
type Input struct {
	Participant *db.Participant
	Direction   string
	EventTime   time.Time
	DeviceSN    string
	LogIndex    *int64
	RawPayload  string // pre-encoded JSON; "" becomes "{}" in storage
}

// Result is the engine's verdict.
type Result struct {
	Allow       bool
	Reason      string
	Message     string
	Participant *db.Participant
	Event       db.EventInsert
}

// Evaluate runs the access state machine and returns a Result. As a side
// effect it inserts an access_events row and, on allow, updates the
// participant's status. The order of the checks (and the exact Norwegian
// messages) match the JS implementation.
func (e *Engine) Evaluate(in Input) Result {
	if in.Participant == nil {
		return e.build(decisionInput{
			allow:      false,
			reason:     ReasonUnknownCard,
			message:    "Ukjent bånd",
			oldStatus:  nil,
			newStatus:  nil,
			input:      in,
		})
	}

	oldStatus := in.Participant.Status

	if in.Participant.Stop == 1 {
		return e.build(decisionInput{
			allow:     false,
			reason:    ReasonStopActive,
			message:   "Kontakt vaktene",
			oldStatus: &oldStatus,
			newStatus: &oldStatus,
			input:     in,
		})
	}

	switch in.Direction {
	case DirectionEntry:
		if oldStatus != StatusOutside && oldStatus != StatusUnknown && oldStatus != StatusInside {
			return e.build(decisionInput{
				allow:     false,
				reason:    ReasonInvalidStatusForEntry,
				message:   "Ugyldig status for innslipp",
				oldStatus: &oldStatus,
				newStatus: &oldStatus,
				input:     in,
			})
		}

		if err := e.store.UpdateParticipantStatus(in.Participant.CheckinID, StatusInside); err != nil {
			e.logger.Warn("UpdateParticipantStatus failed", "error", err.Error(), "checkinId", in.Participant.CheckinID)
		}
		newStatus := int64(StatusInside)
		return e.build(decisionInput{
			allow:     true,
			reason:    ReasonOK,
			message:   "Velkommen inn",
			oldStatus: &oldStatus,
			newStatus: &newStatus,
			input:     in,
		})

	case DirectionExit:
		if edgetime.IsNightLocked(in.Participant.AccessRule == 1, in.EventTime) {
			return e.build(decisionInput{
				allow:     false,
				reason:    ReasonNightLock,
				message:   "Kan ikke forlate hallen nå",
				oldStatus: &oldStatus,
				newStatus: &oldStatus,
				input:     in,
			})
		}

		if err := e.store.UpdateParticipantStatus(in.Participant.CheckinID, StatusOutside); err != nil {
			e.logger.Warn("UpdateParticipantStatus failed", "error", err.Error(), "checkinId", in.Participant.CheckinID)
		}
		newStatus := int64(StatusOutside)
		return e.build(decisionInput{
			allow:     true,
			reason:    ReasonOK,
			message:   "Ha det",
			oldStatus: &oldStatus,
			newStatus: &newStatus,
			input:     in,
		})
	}

	return e.build(decisionInput{
		allow:     false,
		reason:    ReasonUnknownDirection,
		message:   "Ukjent retning",
		oldStatus: &oldStatus,
		newStatus: &oldStatus,
		input:     in,
	})
}

type decisionInput struct {
	allow     bool
	reason    string
	message   string
	oldStatus *int64
	newStatus *int64
	input     Input
}

func (e *Engine) build(d decisionInput) Result {
	in := d.input

	var checkinID *int64
	var rfidStr *string
	if in.Participant != nil {
		id := in.Participant.CheckinID
		checkinID = &id
		if in.Participant.RFID.Valid {
			normalized := rfid.Normalize(in.Participant.RFID.String)
			if normalized != "" {
				rfidStr = &normalized
			}
		}
	}

	decisionStr := "deny"
	if d.allow {
		decisionStr = "allow"
	}

	ev := db.EventInsert{
		EventID:      uuid.NewString(),
		CheckinID:    checkinID,
		RFID:         rfidStr,
		DeviceSN:     in.DeviceSN,
		Direction:    in.Direction,
		Decision:     decisionStr,
		Reason:       d.reason,
		OldStatus:    d.oldStatus,
		NewStatus:    d.newStatus,
		HappenedAt:   edgetime.FormatSQL(in.EventTime),
		UploadStatus: "pending",
		LogIndex:     in.LogIndex,
		RawPayload:   in.RawPayload,
	}

	if err := e.store.InsertEvent(ev); err != nil {
		e.logger.Warn("InsertEvent failed", "error", err.Error(), "eventId", ev.EventID)
	}

	e.logger.Info("Access decision",
		"eventId", ev.EventID,
		"checkinId", checkinID,
		"direction", in.Direction,
		"decision", decisionStr,
		"reason", d.reason,
		"deviceSn", in.DeviceSN,
	)

	return Result{
		Allow:       d.allow,
		Reason:      d.reason,
		Message:     d.message,
		Participant: in.Participant,
		Event:       ev,
	}
}
