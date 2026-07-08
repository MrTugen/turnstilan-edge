// Package devicesync pushes participant enrollments to connected ACCR
// turnstile devices over the proprietary WebSocket protocol. It is a port of
// src/device-sync.js.
//
// The sync loop:
//  1. Lists participants with a non-empty RFID from the local DB.
//  2. For each online device, for each participant whose sync hash has
//     changed, sends: setuserinfo → setuserlock → enableuser.
//  3. On success, persists the new hash so the participant is skipped next
//     time.
package devicesync

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"

	"github.com/MrTugen/turnstile-edge/internal/db"
	"github.com/MrTugen/turnstile-edge/internal/rfid"
)

// DeviceConn is the interface a single registered device exposes for sending
// commands. Implemented by *registry.Connection in production.
type DeviceConn interface {
	SN() string
	SendCommand(ctx context.Context, cmd json.RawMessage, expectedRet string) (json.RawMessage, error)
}

// Store is the DB surface the sync loop needs.
type Store interface {
	ListParticipantsForDeviceSync() ([]*db.Participant, error)
	UpdateParticipantDeviceSync(checkinID int64, hash string) error
}

// Registry provides the list of currently connected devices.
type Registry interface {
	List() []DeviceConn
}

// Syncer pushes participant state to connected devices.
type Syncer struct {
	store      Store
	registry   Registry
	logger     *slog.Logger
	rfidFormat rfid.Format
}

// New constructs a Syncer.
func New(store Store, registry Registry, logger *slog.Logger, rfidFormat rfid.Format) *Syncer {
	return &Syncer{
		store:      store,
		registry:   registry,
		logger:     logger,
		rfidFormat: rfidFormat,
	}
}

// SyncAll implements syncsvc.DeviceSyncer. It pushes all changed participants
// to every connected device.
func (s *Syncer) SyncAll(ctx context.Context) error {
	participants, err := s.store.ListParticipantsForDeviceSync()
	if err != nil {
		return err
	}

	devices := s.registry.List()
	if len(devices) == 0 {
		s.logger.Debug("No connected devices, skipping participant sync")
		return nil
	}

	s.logger.Info("Starting participant sync",
		"participantCount", len(participants),
		"deviceCount", len(devices),
	)

	for _, dev := range devices {
		s.logger.Info("Syncing to device", "sn", dev.SN())
		s.syncDevice(ctx, dev, participants)
	}
	return nil
}

func (s *Syncer) syncDevice(ctx context.Context, dev DeviceConn, participants []*db.Participant) {
	for _, p := range participants {
		hash := ParticipantSyncHash(p)
		if p.LastDeviceSyncHash.Valid && p.LastDeviceSyncHash.String == hash {
			continue
		}

		displayName := truncate(fullName(p.FirstName, p.LastName), 31)

		rfidDecimal, ok, err := rfid.HexToDeviceNumber(p.RFID.String, s.rfidFormat)
		if err != nil {
			s.logger.Warn("Skipping participant with unsupported RFID size",
				"sn", dev.SN(),
				"enrollid", p.CheckinID,
				"rfid", p.RFID.String,
				"error", err.Error(),
			)
			continue
		}
		if !ok {
			s.logger.Warn("Skipping participant with invalid RFID",
				"sn", dev.SN(),
				"enrollid", p.CheckinID,
				"rfid", p.RFID.String,
			)
			continue
		}

		s.logger.Info("Syncing participant to device",
			"sn", dev.SN(),
			"enrollid", p.CheckinID,
			"name", displayName,
			"rfidHex", p.RFID.String,
			"rfidDecimal", rfidDecimal,
			"rfidFormat", string(s.rfidFormat),
			"stop", p.Stop,
		)

		if err := s.sendTriple(ctx, dev, p, displayName, rfidDecimal, hash); err != nil {
			s.logger.Warn("Device sync failed",
				"sn", dev.SN(),
				"checkinId", p.CheckinID,
				"error", err.Error(),
			)
			continue
		}
	}
}

// sendTriple sends the three-command enrollment sequence and persists the hash
// on success.
func (s *Syncer) sendTriple(ctx context.Context, dev DeviceConn, p *db.Participant, displayName string, rfidDecimal int64, hash string) error {
	sn := dev.SN()

	// 1. setuserinfo
	resp, err := dev.SendCommand(ctx, SetUserPayload(p, displayName, rfidDecimal), "setuserinfo")
	if err != nil {
		return err
	}
	if !respOK(resp) {
		s.logger.Warn("setuserinfo REJECTED by device", "sn", sn, "enrollid", p.CheckinID, "response", string(resp))
		return nil
	}
	s.logger.Info("setuserinfo OK", "sn", sn, "enrollid", p.CheckinID)

	// 2. setuserlock
	resp, err = dev.SendCommand(ctx, SetUserLockPayload(p), "setuserlock")
	if err != nil {
		return err
	}
	if !respOK(resp) {
		s.logger.Warn("setuserlock REJECTED by device", "sn", sn, "enrollid", p.CheckinID, "response", string(resp))
		return nil
	}
	s.logger.Info("setuserlock OK", "sn", sn, "enrollid", p.CheckinID)

	// 3. enableuser
	resp, err = dev.SendCommand(ctx, EnablePayload(p), "enableuser")
	if err != nil {
		return err
	}
	if !respOK(resp) {
		s.logger.Warn("enableuser REJECTED by device", "sn", sn, "enrollid", p.CheckinID, "response", string(resp))
		return nil
	}
	s.logger.Info("enableuser OK", "sn", sn, "enrollid", p.CheckinID)

	// All three accepted — persist hash.
	if err := s.store.UpdateParticipantDeviceSync(p.CheckinID, hash); err != nil {
		s.logger.Warn("UpdateParticipantDeviceSync failed", "error", err.Error(), "checkinId", p.CheckinID)
	}
	return nil
}

// respOK checks the ACCR `result` field in the device response.
func respOK(raw json.RawMessage) bool {
	var m struct {
		Result bool `json:"result"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return false
	}
	return m.Result
}

// TruncateName builds the display name and truncates to maxLen runes.
func TruncateName(first, last string, maxLen int) string {
	return truncate(fullName(first, last), maxLen)
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	// Truncate at rune boundary to avoid splitting a multibyte character.
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return strings.TrimRight(string(r[:maxLen]), " ")
}
