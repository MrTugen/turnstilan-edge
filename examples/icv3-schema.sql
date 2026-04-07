CREATE TABLE IF NOT EXISTS turnstile_edge_events (
  id BIGINT NOT NULL AUTO_INCREMENT,
  eventId VARCHAR(64) NOT NULL,
  checkinId INT DEFAULT NULL,
  rfid VARCHAR(255) DEFAULT NULL,
  deviceSn VARCHAR(64) NOT NULL,
  direction ENUM('entry','exit') NOT NULL,
  decision ENUM('allow','deny') NOT NULL,
  reason VARCHAR(64) NOT NULL,
  oldStatus TINYINT DEFAULT NULL,
  newStatus TINYINT DEFAULT NULL,
  happenedAt DATETIME NOT NULL,
  receivedAt DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY uniq_turnstile_edge_event (eventId),
  KEY idx_turnstile_edge_checkin (checkinId),
  KEY idx_turnstile_edge_happened (happenedAt)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin;
