package db

import (
	"github.com/MrTugen/turnstile-edge/internal/edgetime"
)

// DeviceUpsert is the parameter bag for UpsertDevice. Mirrors the JS object
// argument {sn, direction, devinfo, ipAddress, rawPayload}.
type DeviceUpsert struct {
	SN          string
	Direction   *string
	ModelName   *string
	Firmware    *string
	IPAddress   *string
	RawPayload  string // already JSON-encoded; pass "" for none
}

// UpsertDevice inserts or updates a device row, marking it online and stamping
// last_seen_at with the current time.
func (e *EdgeDB) UpsertDevice(d DeviceUpsert) error {
	rawPayload := d.RawPayload
	if rawPayload == "" {
		rawPayload = "{}"
	}
	_, err := e.db.Exec(`
		INSERT INTO devices (sn, direction, modelname, firmware, last_seen_at, ip_address, online, raw_reg_payload)
		VALUES (?, ?, ?, ?, ?, ?, 1, ?)
		ON CONFLICT(sn) DO UPDATE SET
			direction = excluded.direction,
			modelname = excluded.modelname,
			firmware = excluded.firmware,
			last_seen_at = excluded.last_seen_at,
			ip_address = excluded.ip_address,
			online = 1,
			raw_reg_payload = excluded.raw_reg_payload
	`,
		d.SN,
		nullStringFromPtr(d.Direction),
		nullStringFromPtr(d.ModelName),
		nullStringFromPtr(d.Firmware),
		edgetime.NowSQL(),
		nullStringFromPtr(d.IPAddress),
		rawPayload,
	)
	return err
}

// MarkDeviceOffline flips the device's online flag to 0. Called when a
// WebSocket connection closes.
func (e *EdgeDB) MarkDeviceOffline(sn string) error {
	_, err := e.db.Exec(`UPDATE devices SET online = 0 WHERE sn = ?`, sn)
	return err
}

// GetDevices returns every device in serial-number order.
func (e *EdgeDB) GetDevices() ([]*Device, error) {
	rows, err := e.db.Query(`
		SELECT sn, direction, modelname, firmware, last_seen_at, ip_address, online, raw_reg_payload
		FROM devices
		ORDER BY sn
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*Device
	for rows.Next() {
		d := &Device{}
		if err := rows.Scan(
			&d.SN,
			&d.Direction,
			&d.ModelName,
			&d.Firmware,
			&d.LastSeenAt,
			&d.IPAddress,
			&d.Online,
			&d.RawRegPayload,
		); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
