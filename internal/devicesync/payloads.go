package devicesync

import (
	"encoding/json"
	"fmt"

	"github.com/MrTugen/turnstile-edge/internal/db"
)

// SetUserPayload builds the "setuserinfo" command for a single participant.
// Matches src/device-sync.js buildSetUserPayload.
func SetUserPayload(p *db.Participant, displayName string, rfidDecimal int64) json.RawMessage {
	if displayName == "" {
		displayName = fmt.Sprintf("ID-%d", p.CheckinID)
	}
	return mustJSON(map[string]any{
		"cmd":       "setuserinfo",
		"enrollid":  p.CheckinID,
		"name":      displayName,
		"backupnum": 11,
		"admin":     0,
		"record":    rfidDecimal,
	})
}

// SetUserLockPayload builds the "setuserlock" command. Matches JS
// buildSetUserLockPayload.
func SetUserLockPayload(p *db.Participant) json.RawMessage {
	return mustJSON(map[string]any{
		"cmd":   "setuserlock",
		"count": 1,
		"record": []map[string]any{
			{
				"enrollid":  p.CheckinID,
				"weekzone":  1,
				"weekzone2": 1,
				"weekzone3": 1,
				"weekzone4": 1,
				"group":     0,
				"starttime": "2024-01-01 00:00:00",
				"endtime":   "2099-12-31 23:59:00",
			},
		},
	})
}

// EnablePayload builds the "enableuser" command. Matches JS buildEnablePayload.
func EnablePayload(p *db.Participant) json.RawMessage {
	enflag := 1
	if p.Stop == 1 {
		enflag = 0
	}
	return mustJSON(map[string]any{
		"cmd":      "enableuser",
		"enrollid": p.CheckinID,
		"enflag":   enflag,
	})
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic("devicesync: marshal: " + err.Error())
	}
	return b
}
