package db

import "context"

// Passage is the small, public projection used by the live display. It never
// exposes RFID, birthdays, access rules or the event's raw device payload.
type Passage struct {
	EventID    string `json:"eventId"`
	CheckinID  int64  `json:"checkinId"`
	FirstName  string `json:"firstName"`
	LastName   string `json:"lastName"`
	Image      string `json:"-"`
	ImageURL   string `json:"imageUrl"`
	DeviceSN   string `json:"deviceSn"`
	Direction  string `json:"direction"`
	HappenedAt string `json:"happenedAt"`
}

// ListRecentPassages returns the ten latest allowed scans, including uploaded
// events. The agent does not report successful physical passages. Its cancel
// event is a synthetic exit: hide that event and its nearest preceding allowed
// entry for the same participant and device, without modifying the outbox.
func (e *EdgeDB) ListRecentPassages(ctx context.Context) ([]Passage, error) {
	rows, err := e.db.QueryContext(ctx, `
		SELECT e.event_id, e.checkin_id,
		       COALESCE(p.first_name, ''), COALESCE(p.last_name, ''), COALESCE(p.image, ''),
		       e.device_sn, e.direction, e.happened_at
		FROM access_events e
		LEFT JOIN participants p ON p.checkin_id = e.checkin_id
		WHERE e.decision = 'allow' AND e.checkin_id IS NOT NULL
		  AND e.direction IN ('entry', 'exit')
		  AND COALESCE(e.raw_payload, '') != '{"trigger":"passage_cancelled"}'
		  AND (e.direction != 'entry' OR NOT EXISTS (
		      SELECT 1 FROM access_events c
		      WHERE c.checkin_id = e.checkin_id AND c.device_sn = e.device_sn
		        AND c.rowid > e.rowid
		        AND c.raw_payload = '{"trigger":"passage_cancelled"}'
		        AND e.rowid = (
		            SELECT prior.rowid FROM access_events prior
		            WHERE prior.checkin_id = c.checkin_id AND prior.device_sn = c.device_sn
		              AND prior.decision = 'allow' AND prior.direction = 'entry'
		              AND prior.rowid < c.rowid
		            ORDER BY prior.rowid DESC LIMIT 1
		        )
		  ))
		ORDER BY e.happened_at DESC, e.rowid DESC
		LIMIT 10
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	passages := make([]Passage, 0, 10)
	for rows.Next() {
		var p Passage
		if err := rows.Scan(&p.EventID, &p.CheckinID, &p.FirstName, &p.LastName,
			&p.Image, &p.DeviceSN, &p.Direction, &p.HappenedAt); err != nil {
			return nil, err
		}
		passages = append(passages, p)
	}
	return passages, rows.Err()
}
