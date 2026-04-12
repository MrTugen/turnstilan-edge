package devicesync

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"

	"github.com/MrTugen/turnstile-edge/internal/db"
)

// ParticipantSyncHash computes the SHA-1 hash used to detect whether a
// participant needs re-enrollment on a device. The JSON input must be
// byte-identical to the Node.js implementation in src/device-sync.js:
//
//	JSON.stringify({ id, name, rfid, stop })
//
// Critically: `rfid` may be the JSON literal `null`, and `name` is
// `(first_name + " " + last_name).trim()`.
func ParticipantSyncHash(p *db.Participant) string {
	name := fullName(p.FirstName, p.LastName)

	var rfidJSON string
	if p.RFID.Valid && p.RFID.String != "" {
		rfidJSON = fmt.Sprintf("%q", p.RFID.String) // JSON string with quotes
	} else {
		rfidJSON = "null"
	}

	// Build JSON by hand to guarantee byte-identical output with JS.
	// JS JSON.stringify produces: {"id":42,"name":"Ola Nordmann","rfid":"aabbccdd","stop":0}
	payload := fmt.Sprintf(`{"id":%d,"name":%q,"rfid":%s,"stop":%d}`,
		p.CheckinID, name, rfidJSON, p.Stop,
	)

	sum := sha1.Sum([]byte(payload))
	return hex.EncodeToString(sum[:])
}

// fullName replicates `(first_name + " " + last_name).trim()`.
func fullName(first, last string) string {
	combined := first + " " + last
	// Use a simple loop to trim leading/trailing spaces.
	start, end := 0, len(combined)
	for start < end && combined[start] == ' ' {
		start++
	}
	for end > start && combined[end-1] == ' ' {
		end--
	}
	return combined[start:end]
}
