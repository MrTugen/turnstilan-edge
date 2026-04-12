// Package wsserver implements the ACCR WebSocket server that listens for
// turnstile device connections on the WS port. It is a port of
// src/ws-server.js, preserving the exact JSON message shapes so devices see no
// difference at the cutover.
package wsserver

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/MrTugen/turnstile-edge/internal/config"
	"github.com/MrTugen/turnstile-edge/internal/db"
	"github.com/MrTugen/turnstile-edge/internal/decision"
	"github.com/MrTugen/turnstile-edge/internal/edgetime"
	"github.com/MrTugen/turnstile-edge/internal/registry"
	"github.com/MrTugen/turnstile-edge/internal/rfid"
)

// Server wraps the HTTP server that upgrades to WebSocket for ACCR devices.
type Server struct {
	cfg    *config.Config
	db     *db.EdgeDB
	reg    *registry.Registry
	engine *decision.Engine
	logger *slog.Logger

	httpSrv *http.Server
}

// New constructs a Server.
func New(cfg *config.Config, store *db.EdgeDB, reg *registry.Registry, engine *decision.Engine, logger *slog.Logger) *Server {
	s := &Server{
		cfg:    cfg,
		db:     store,
		reg:    reg,
		engine: engine,
		logger: logger,
	}
	s.httpSrv = &http.Server{
		Addr:    fmt.Sprintf("%s:%d", cfg.WS.Host, cfg.WS.Port),
		Handler: http.HandlerFunc(s.handleUpgrade),
	}
	return s
}

// ListenAndServe starts listening. Blocks until the server stops.
func (s *Server) ListenAndServe() error {
	s.logger.Info("WebSocket server listening", "host", s.cfg.WS.Host, "port", s.cfg.WS.Port)
	return s.httpSrv.ListenAndServe()
}

// Shutdown gracefully shuts down the HTTP server.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.httpSrv.Shutdown(ctx)
}

func (s *Server) handleUpgrade(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // ACCR devices don't send Origin
	})
	if err != nil {
		s.logger.Warn("WebSocket upgrade failed", "error", err.Error())
		return
	}

	remoteIP := remoteAddr(r)
	s.handleConnection(r.Context(), ws, remoteIP)
}

func (s *Server) handleConnection(ctx context.Context, ws *websocket.Conn, remoteIP string) {
	var deviceSN string
	var conn *registry.Connection

	defer func() {
		if deviceSN != "" {
			_ = s.db.MarkDeviceOffline(deviceSN)
			s.reg.Unregister(deviceSN)
			s.logger.Warn("Device disconnected", "sn", deviceSN)
		}
		ws.CloseNow()
	}()

	for {
		_, raw, err := ws.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) != -1 || ctx.Err() != nil {
				// Normal close or server shutdown — not an error.
				return
			}
			s.logger.Warn("WebSocket read error", "sn", deviceSN, "error", err.Error())
			return
		}

		var payload json.RawMessage = raw

		// Try to resolve a pending command first.
		if conn != nil && conn.MaybeResolve(payload) {
			continue
		}

		var hdr struct {
			Cmd      string           `json:"cmd"`
			SN       string           `json:"sn"`
			Count    *int64           `json:"count"`
			LogIndex *int64           `json:"logindex"`
			Record   json.RawMessage  `json:"record"`
			DevInfo  *json.RawMessage `json:"devinfo"`
			// senduser fields
			BackupNum *int64           `json:"backupnum"`
			EnrollID  *int64           `json:"enrollid"`
		}
		if err := json.Unmarshal(raw, &hdr); err != nil {
			s.logger.Warn("Invalid JSON from device", "error", err.Error(), "raw", string(raw))
			continue
		}

		switch hdr.Cmd {
		case "reg":
			deviceSN = hdr.SN
			conn = s.reg.Register(deviceSN, &wsSender{ws: ws})

			s.upsertDevice(hdr.SN, hdr.DevInfo, raw, remoteIP)
			s.sendJSON(ws, map[string]any{
				"ret":        "reg",
				"result":     true,
				"cloudtime":  edgetime.CloudTime(),
				"nosenduser": true,
			})

			s.logger.Info("Device registered", "sn", deviceSN, "ip", remoteIP)

			go s.initializeDevice(ctx, conn)

		case "sendlog":
			s.handleSendlog(ctx, ws, conn, hdr.SN, hdr.Count, hdr.LogIndex, hdr.Record, raw)

		case "senduser":
			var rfidVal *string
			if hdr.BackupNum != nil && *hdr.BackupNum == 11 {
				r := rfid.Normalize(extractRecord(hdr.Record))
				if r != "" {
					rfidVal = &r
				}
			}
			s.logger.Info("Device reported local user enrollment",
				"sn", hdr.SN,
				"enrollid", hdr.EnrollID,
				"rfid", rfidVal,
			)
			s.sendJSON(ws, map[string]any{
				"ret":       "senduser",
				"result":    true,
				"cloudtime": edgetime.CloudTime(),
			})

		default:
			s.logger.Debug("Unhandled device payload", "cmd", hdr.Cmd, "raw", string(raw))
		}
	}
}

func (s *Server) handleSendlog(ctx context.Context, ws *websocket.Conn, conn *registry.Connection, sn string, count, logIndex *int64, recordRaw json.RawMessage, fullRaw json.RawMessage) {
	primaryRecord := parsePrimaryRecord(recordRaw)

	s.logger.Info("sendlog received",
		"sn", sn,
		"count", count,
		"logindex", logIndex,
	)

	direction := inferDirection(s.cfg, sn, primaryRecord)
	enrollID := extractEnrollID(primaryRecord)

	var participant *db.Participant
	if enrollID != nil {
		p, err := s.db.GetParticipantByEnrollID(*enrollID)
		if err != nil {
			s.logger.Warn("Participant lookup failed", "error", err.Error())
		}
		participant = p
	}

	eventTime := edgetime.ParseEventTime(extractTime(primaryRecord))

	result := s.engine.Evaluate(decision.Input{
		Participant: participant,
		Direction:   direction,
		EventTime:   eventTime,
		DeviceSN:    sn,
		LogIndex:    logIndex,
		RawPayload:  string(fullRaw),
	})

	access := 0
	if result.Allow {
		access = 1
	}

	responseCount := int64(0)
	if count != nil {
		responseCount = *count
	}
	responseLogIndex := int64(0)
	if logIndex != nil {
		responseLogIndex = *logIndex
	}

	resp := map[string]any{
		"ret":       "sendlog",
		"result":    true,
		"count":     responseCount,
		"logindex":  responseLogIndex,
		"cloudtime": edgetime.CloudTime(),
		"access":    access,
		"message":   result.Message,
	}

	s.logger.Info("sendlog response", "sn", sn, "response", resp)
	s.sendJSON(ws, resp)

	if result.Allow && s.cfg.UseOpenDoorAfterAllow && conn != nil {
		go func() {
			time.Sleep(time.Duration(s.cfg.OpenDoorDelayMs) * time.Millisecond)
			_, err := conn.SendCommand(ctx, mustJSON(map[string]any{"cmd": "opendoor"}), "opendoor")
			if err != nil {
				s.logger.Warn("opendoor after allow failed", "sn", conn.SN(), "error", err.Error())
			}
		}()
	}
}

func (s *Server) upsertDevice(sn string, devInfo *json.RawMessage, rawPayload json.RawMessage, ip string) {
	d := db.DeviceUpsert{
		SN:         sn,
		IPAddress:  &ip,
		RawPayload: string(rawPayload),
	}

	dir := s.cfg.DeviceDirections[sn]
	if dir != "" {
		d.Direction = &dir
	}

	if devInfo != nil {
		var info struct {
			ModelName *string `json:"modelname"`
			Firmware  *string `json:"firmware"`
		}
		if json.Unmarshal(*devInfo, &info) == nil {
			d.ModelName = info.ModelName
			d.Firmware = info.Firmware
		}
	}

	if err := s.db.UpsertDevice(d); err != nil {
		s.logger.Warn("UpsertDevice failed", "error", err.Error(), "sn", sn)
	}
}

func (s *Server) initializeDevice(ctx context.Context, conn *registry.Connection) {
	sn := conn.SN()

	// 1. settime
	setTime := mustJSON(map[string]any{"cmd": "settime", "cloudtime": edgetime.CloudTime()})
	resp, err := conn.SendCommandTimeout(ctx, setTime, "settime", 8000)
	if err != nil {
		s.logger.Warn("settime failed during device init", "sn", sn, "error", err.Error())
	} else {
		s.logger.Info("settime response", "sn", sn, "response", string(resp))
	}

	// 2. setdevinfo
	setDevInfo := mustJSON(map[string]any{"cmd": "setdevinfo", "verifymode": 0})
	resp, err = conn.SendCommandTimeout(ctx, setDevInfo, "setdevinfo", 8000)
	if err != nil {
		s.logger.Warn("setdevinfo failed during device init", "sn", sn, "error", err.Error())
	} else {
		s.logger.Info("setdevinfo response", "sn", sn, "response", string(resp))
	}

	// 3. setdevlock
	setDevLock := mustJSON(buildSetDevLockPayload())
	resp, err = conn.SendCommandTimeout(ctx, setDevLock, "setdevlock", 8000)
	if err != nil {
		s.logger.Warn("setdevlock failed during device init", "sn", sn, "error", err.Error())
	} else {
		s.logger.Info("setdevlock response", "sn", sn, "response", string(resp))
	}
}

func (s *Server) sendJSON(ws *websocket.Conn, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		s.logger.Warn("JSON marshal failed", "error", err.Error())
		return
	}
	if err := ws.Write(context.Background(), websocket.MessageText, data); err != nil {
		s.logger.Warn("WebSocket write failed", "error", err.Error())
	}
}

// --- helpers ---

func buildSetDevLockPayload() map[string]any {
	return map[string]any{
		"cmd":        "setdevlock",
		"opendelay":  1,
		"doorsensor": 0,
		"alarmdelay": 0,
		"threat":     0,
		"InputAlarm": 0,
		"antpass":    0,
		"interlock":  0,
		"mutiopen":   0,
		"tryalarm":   0,
		"tamper":     0,
		"wgformat":   1,
		"wgoutput":   0,
		"cardoutput": 0,
		"dayzone": []map[string]any{
			{
				"day": []map[string]any{
					{"section": "00:01~23:59"},
				},
			},
		},
		"weekzone": []map[string]any{
			{
				"week": []map[string]any{
					{"day": 1}, {"day": 1}, {"day": 1}, {"day": 1}, {"day": 1}, {"day": 1}, {"day": 1},
				},
			},
		},
	}
}

func inferDirection(cfg *config.Config, deviceSN string, record map[string]any) string {
	if dir, ok := cfg.DeviceDirections[deviceSN]; ok {
		if dir == "entry" || dir == "exit" {
			return dir
		}
	}
	if record != nil {
		if inout, ok := record["inout"]; ok {
			if asFloat, ok := inout.(float64); ok && asFloat == 1 {
				return "exit"
			}
		}
	}
	return "entry"
}

func parsePrimaryRecord(raw json.RawMessage) map[string]any {
	if len(raw) == 0 {
		return nil
	}
	var arr []map[string]any
	if json.Unmarshal(raw, &arr) == nil && len(arr) > 0 {
		return arr[0]
	}
	return nil
}

func extractEnrollID(record map[string]any) *int64 {
	if record == nil {
		return nil
	}
	v, ok := record["enrollid"]
	if !ok {
		return nil
	}
	switch n := v.(type) {
	case float64:
		i := int64(n)
		return &i
	}
	return nil
}

func extractTime(record map[string]any) string {
	if record == nil {
		return ""
	}
	if v, ok := record["time"].(string); ok {
		return v
	}
	return ""
}

func extractRecord(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return ""
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic("wsserver: marshal: " + err.Error())
	}
	return b
}

func remoteAddr(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return strings.TrimPrefix(host, "::ffff:")
}

// wsSender adapts *websocket.Conn to the registry.Sender interface.
type wsSender struct {
	ws *websocket.Conn
}

func (s *wsSender) Send(msg []byte) error {
	return s.ws.Write(context.Background(), websocket.MessageText, msg)
}

func (s *wsSender) IsOpen() bool {
	// The coder/websocket library doesn't expose a readyState check like the
	// JS `ws` library. We assume the connection is open until a Write/Read
	// returns an error, at which point the pump will handle it.
	return true
}
