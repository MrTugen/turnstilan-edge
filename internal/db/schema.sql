CREATE TABLE IF NOT EXISTS participants (
  checkin_id INTEGER PRIMARY KEY,
  ticket_id INTEGER,
  first_name TEXT NOT NULL,
  last_name TEXT NOT NULL,
  birthday TEXT,
  image TEXT,
  rfid TEXT,
  access_rule INTEGER NOT NULL DEFAULT 0,
  stop INTEGER NOT NULL DEFAULT 0,
  status INTEGER NOT NULL DEFAULT 2,
  source_version TEXT,
  source_updated_at TEXT,
  synced_at TEXT NOT NULL,
  last_device_sync_at TEXT,
  last_device_sync_hash TEXT
);

CREATE TABLE IF NOT EXISTS devices (
  sn TEXT PRIMARY KEY,
  direction TEXT,
  modelname TEXT,
  firmware TEXT,
  last_seen_at TEXT NOT NULL,
  ip_address TEXT,
  online INTEGER NOT NULL DEFAULT 0,
  raw_reg_payload TEXT
);

CREATE TABLE IF NOT EXISTS access_events (
  event_id TEXT PRIMARY KEY,
  checkin_id INTEGER,
  rfid TEXT,
  device_sn TEXT NOT NULL,
  direction TEXT NOT NULL,
  decision TEXT NOT NULL,
  reason TEXT NOT NULL,
  old_status INTEGER,
  new_status INTEGER,
  happened_at TEXT NOT NULL,
  uploaded_at TEXT,
  upload_status TEXT NOT NULL DEFAULT 'pending',
  retry_count INTEGER NOT NULL DEFAULT 0,
  log_index INTEGER,
  raw_payload TEXT
);

CREATE TABLE IF NOT EXISTS sync_meta (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL,
  updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_participants_rfid ON participants(rfid);
CREATE INDEX IF NOT EXISTS idx_access_events_upload_status ON access_events(upload_status, happened_at);
CREATE INDEX IF NOT EXISTS idx_access_events_recent ON access_events(happened_at DESC)
  WHERE decision = 'allow';
CREATE INDEX IF NOT EXISTS idx_access_events_participant_device ON access_events(checkin_id, device_sn);
