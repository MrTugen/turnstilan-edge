// Package httpapi implements the admin HTTP API on port 8080. It is a port of
// src/http-api.js, preserving every route path and response shape so existing
// dashboards and tooling keep working.
package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/MrTugen/turnstile-edge/internal/config"
	"github.com/MrTugen/turnstile-edge/internal/db"
	"github.com/MrTugen/turnstile-edge/internal/decision"
	"github.com/MrTugen/turnstile-edge/internal/devicesync"
	"github.com/MrTugen/turnstile-edge/internal/edgetime"
	"github.com/MrTugen/turnstile-edge/internal/registry"
	"github.com/MrTugen/turnstile-edge/internal/rfid"
)

// SyncRunner runs one sync or outbox cycle on demand.
type SyncRunner interface {
	RunOnce(ctx context.Context)
}

// Server is the admin HTTP API.
type Server struct {
	cfg     *config.Config
	db      *db.EdgeDB
	reg     *registry.Registry
	engine  *decision.Engine
	sync    SyncRunner
	outbox  SyncRunner
	logger  *slog.Logger
	httpSrv *http.Server
}

// New constructs a Server.
func New(cfg *config.Config, store *db.EdgeDB, reg *registry.Registry, engine *decision.Engine, syncSvc SyncRunner, outboxSvc SyncRunner, logger *slog.Logger) *Server {
	s := &Server{
		cfg:    cfg,
		db:     store,
		reg:    reg,
		engine: engine,
		sync:   syncSvc,
		outbox: outboxSvc,
		logger: logger,
	}

	r := chi.NewRouter()
	r.Get("/", s.handleLivePage)
	r.Get("/favicon.svg", s.handleLiveAsset)
	r.Get("/live.css", s.handleLiveAsset)
	r.Get("/live.js", s.handleLiveAsset)
	r.Get("/api/passages", s.handlePassages)
	r.Get("/health", s.handleHealth)
	r.Post("/scan", s.handleAgentScan)
	r.Post("/passage-cancel", s.handlePassageCancel)
	r.Get("/participants/{id}", s.handleGetParticipant)
	r.Post("/devices/{sn}/open", s.handleDeviceOpen)
	r.Get("/devices/{sn}/info", s.handleDeviceInfo)
	r.Get("/devices/{sn}/users", s.handleDeviceUsers)
	r.Post("/devices/{sn}/sync-user/{checkinId}", s.handleSyncUser)
	r.Get("/devices/{sn}/user/{enrollid}", s.handleGetDeviceUser)
	r.Post("/devices/{sn}/reinit", s.handleReinit)
	r.Post("/sync/full", s.handleSyncFull)
	r.Post("/outbox/flush", s.handleOutboxFlush)

	s.httpSrv = &http.Server{
		Addr:    fmt.Sprintf("%s:%d", cfg.HTTP.Host, cfg.HTTP.Port),
		Handler: r,
	}
	return s
}

// ListenAndServe starts the HTTP server. Blocks until stopped.
func (s *Server) ListenAndServe() error {
	s.logger.Info("HTTP API listening", "host", s.cfg.HTTP.Host, "port", s.cfg.HTTP.Port)
	return s.httpSrv.ListenAndServe()
}

// Shutdown gracefully shuts down the server.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.httpSrv.Shutdown(ctx)
}

// --- handlers ---

// agentScanRequest is the payload sent by turnstile-agent on each RFID scan.
type agentScanRequest struct {
	UID        string `json:"uid"`
	DeviceName string `json:"deviceName"`
	Timestamp  int64  `json:"timestamp"` // Unix milliseconds; 0 means use server time
	Direction  string `json:"direction"` // "entry" or "exit"; falls back to DEVICE_DIRECTIONS config
}

func (s *Server) handleAgentScan(w http.ResponseWriter, r *http.Request) {
	var req agentScanRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid JSON"})
		return
	}
	if req.UID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "uid is required"})
		return
	}

	// Resolve direction: request body → DEVICE_DIRECTIONS config → default "entry".
	dir := req.Direction
	if dir == "" {
		if d, ok := s.cfg.DeviceDirections[req.DeviceName]; ok {
			dir = d
		} else {
			dir = decision.DirectionEntry
		}
	}

	// Resolve event time.
	eventTime := time.Now()
	if req.Timestamp > 0 {
		eventTime = time.UnixMilli(req.Timestamp)
	}

	// Look up participant by RFID (normalises the UID internally).
	participant, err := s.db.GetParticipantByRFID(req.UID)
	if err != nil {
		s.logger.Error("Agent scan: DB lookup failed", "uid", req.UID, "error", err.Error())
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "database error"})
		return
	}

	result := s.engine.Evaluate(decision.Input{
		Participant: participant,
		Direction:   dir,
		EventTime:   eventTime,
		DeviceSN:    req.DeviceName,
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"granted": result.Allow,
		"reason":  result.Reason,
		"message": result.Message,
	})
}

// passageCancelRequest is the payload sent by turnstile-agent when a granted
// scan was not followed by a physical passage within the timeout window.
type passageCancelRequest struct {
	UID        string `json:"uid"`
	DeviceName string `json:"deviceName"`
}

func (s *Server) handlePassageCancel(w http.ResponseWriter, r *http.Request) {
	var req passageCancelRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid JSON"})
		return
	}
	if req.UID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "uid is required"})
		return
	}

	participant, err := s.db.GetParticipantByRFID(req.UID)
	if err != nil {
		s.logger.Error("Passage cancel: DB lookup failed", "uid", req.UID, "error", err.Error())
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "database error"})
		return
	}
	if participant == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "unknown card"})
		return
	}

	// Run through the exit path of the decision engine — this sets status back
	// to outside (0) and writes an access_events row with reason "OK" so the
	// event log reflects what actually happened.
	result := s.engine.Evaluate(decision.Input{
		Participant: participant,
		Direction:   decision.DirectionExit,
		EventTime:   time.Now(),
		DeviceSN:    req.DeviceName,
		RawPayload:  `{"trigger":"passage_cancelled"}`,
	})

	s.logger.Info("Passage cancelled — status rolled back",
		"uid", req.UID,
		"device", req.DeviceName,
		"checkinId", participant.CheckinID,
		"reason", result.Reason,
	)

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"reason": result.Reason,
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	stats, err := s.db.GetStats()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	devices, err := s.db.GetDevices()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"edgeId":  s.cfg.EdgeID,
		"stats":   stats,
		"devices": devices,
	})
}

func (s *Server) handleGetParticipant(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid id"})
		return
	}
	p, err := s.db.GetParticipantByEnrollID(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if p == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "Not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "participant": p})
}

func (s *Server) handleDeviceOpen(w http.ResponseWriter, r *http.Request) {
	sn := chi.URLParam(r, "sn")
	conn := s.reg.Get(sn)
	if conn == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "Device not connected"})
		return
	}
	resp, err := conn.SendCommand(r.Context(), mustJSON(map[string]any{"cmd": "opendoor"}), "opendoor")
	if err != nil {
		s.logger.Warn("Manual open failed", "sn", sn, "error", err.Error())
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": json.RawMessage(resp)})
}

func (s *Server) handleDeviceInfo(w http.ResponseWriter, r *http.Request) {
	sn := chi.URLParam(r, "sn")
	conn := s.reg.Get(sn)
	if conn == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "Device not connected"})
		return
	}
	resp, err := conn.SendCommandTimeout(r.Context(), mustJSON(map[string]any{"cmd": "getdevinfo"}), "getdevinfo", 10000)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": json.RawMessage(resp)})
}

func (s *Server) handleDeviceUsers(w http.ResponseWriter, r *http.Request) {
	sn := chi.URLParam(r, "sn")
	conn := s.reg.Get(sn)
	if conn == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "Device not connected"})
		return
	}

	var allRecords []json.RawMessage

	first, err := conn.SendCommandTimeout(r.Context(), mustJSON(map[string]any{"cmd": "getuserlist", "stn": true}), "getuserlist", 15000)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	var page struct {
		Result bool              `json:"result"`
		Count  int               `json:"count"`
		Record []json.RawMessage `json:"record"`
	}
	if json.Unmarshal(first, &page) != nil || !page.Result {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": "getuserlist failed", "response": json.RawMessage(first)})
		return
	}
	allRecords = append(allRecords, page.Record...)

	for len(page.Record) >= 40 && page.Count > 0 {
		next, err := conn.SendCommandTimeout(r.Context(), mustJSON(map[string]any{"cmd": "getuserlist", "stn": false}), "getuserlist", 15000)
		if err != nil {
			break
		}
		page = struct {
			Result bool              `json:"result"`
			Count  int               `json:"count"`
			Record []json.RawMessage `json:"record"`
		}{}
		if json.Unmarshal(next, &page) != nil || !page.Result || len(page.Record) == 0 {
			break
		}
		allRecords = append(allRecords, page.Record...)
	}

	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(allRecords), "records": allRecords})
}

func (s *Server) handleSyncUser(w http.ResponseWriter, r *http.Request) {
	sn := chi.URLParam(r, "sn")
	conn := s.reg.Get(sn)
	if conn == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "Device not connected"})
		return
	}

	checkinID, err := strconv.ParseInt(chi.URLParam(r, "checkinId"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid checkinId"})
		return
	}

	p, err := s.db.GetParticipantByEnrollID(checkinID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if p == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "Participant not found"})
		return
	}
	if !p.RFID.Valid || p.RFID.String == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Participant has no RFID"})
		return
	}

	rfidFormat := rfid.Format(s.cfg.RFIDFormat)
	rfidDecimal, ok, convErr := rfid.HexToDeviceNumber(p.RFID.String, rfidFormat)
	if convErr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": fmt.Sprintf("RFID conversion failed: %s", convErr.Error())})
		return
	}
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Invalid RFID"})
		return
	}

	displayName := devicesync.TruncateName(p.FirstName, p.LastName, 31)
	results := map[string]any{}

	// setuserinfo
	setUserResp, err := conn.SendCommandTimeout(r.Context(), devicesync.SetUserPayload(p, displayName, rfidDecimal), "setuserinfo", 10000)
	if err != nil {
		results["setuserinfo"] = map[string]any{"error": err.Error()}
	} else {
		results["setuserinfo"] = json.RawMessage(setUserResp)
	}

	// setuserlock
	setLockResp, err := conn.SendCommandTimeout(r.Context(), devicesync.SetUserLockPayload(p), "setuserlock", 10000)
	if err != nil {
		results["setuserlock"] = map[string]any{"error": err.Error()}
	} else {
		results["setuserlock"] = json.RawMessage(setLockResp)
	}

	// enableuser
	enableResp, err := conn.SendCommandTimeout(r.Context(), devicesync.EnablePayload(p), "enableuser", 10000)
	if err != nil {
		results["enableuser"] = map[string]any{"error": err.Error()}
	} else {
		results["enableuser"] = json.RawMessage(enableResp)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true,
		"participant": map[string]any{
			"checkinId":   p.CheckinID,
			"name":        displayName,
			"rfidHex":     p.RFID.String,
			"rfidDecimal": rfidDecimal,
			"rfidFormat":  string(rfidFormat),
			"stop":        p.Stop,
		},
		"results": results,
	})
}

func (s *Server) handleGetDeviceUser(w http.ResponseWriter, r *http.Request) {
	sn := chi.URLParam(r, "sn")
	conn := s.reg.Get(sn)
	if conn == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "Device not connected"})
		return
	}
	enrollid, err := strconv.ParseInt(chi.URLParam(r, "enrollid"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid enrollid"})
		return
	}
	resp, err := conn.SendCommandTimeout(r.Context(), mustJSON(map[string]any{"cmd": "getuserinfo", "enrollid": enrollid, "backupnum": 11}), "getuserinfo", 10000)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": json.RawMessage(resp)})
}

func (s *Server) handleReinit(w http.ResponseWriter, r *http.Request) {
	sn := chi.URLParam(r, "sn")
	conn := s.reg.Get(sn)
	if conn == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "Device not connected"})
		return
	}

	results := map[string]any{}
	cloudtime := edgetime.CloudTime()

	// settime
	resp, err := conn.SendCommandTimeout(r.Context(), mustJSON(map[string]any{"cmd": "settime", "cloudtime": cloudtime}), "settime", 8000)
	if err != nil {
		results["settime"] = map[string]any{"error": err.Error()}
	} else {
		results["settime"] = json.RawMessage(resp)
	}

	// setdevinfo
	resp, err = conn.SendCommandTimeout(r.Context(), mustJSON(map[string]any{"cmd": "setdevinfo", "verifymode": 0}), "setdevinfo", 8000)
	if err != nil {
		results["setdevinfo"] = map[string]any{"error": err.Error()}
	} else {
		results["setdevinfo"] = json.RawMessage(resp)
	}

	// setdevlock (note: reinit uses opendelay:5 per JS source)
	setDevLock := map[string]any{
		"cmd": "setdevlock", "opendelay": 5, "doorsensor": 0,
		"alarmdelay": 0, "threat": 0, "InputAlarm": 0, "antpass": 0,
		"interlock": 0, "mutiopen": 0, "tryalarm": 0, "tamper": 0,
		"wgformat": 0, "wgoutput": 0, "cardoutput": 0,
		"dayzone":  []map[string]any{{"day": []map[string]any{{"section": "00:01~23:59"}}}},
		"weekzone": []map[string]any{{"week": []map[string]any{{"day": 1}, {"day": 1}, {"day": 1}, {"day": 1}, {"day": 1}, {"day": 1}, {"day": 1}}}},
	}
	resp, err = conn.SendCommandTimeout(r.Context(), mustJSON(setDevLock), "setdevlock", 8000)
	if err != nil {
		results["setdevlock"] = map[string]any{"error": err.Error()}
	} else {
		results["setdevlock"] = json.RawMessage(resp)
	}

	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "results": results})
}

func (s *Server) handleSyncFull(w http.ResponseWriter, r *http.Request) {
	s.sync.RunOnce(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleOutboxFlush(w http.ResponseWriter, r *http.Request) {
	s.outbox.RunOnce(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- helpers ---

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v) //nolint:errcheck
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic("httpapi: marshal: " + err.Error())
	}
	return b
}
