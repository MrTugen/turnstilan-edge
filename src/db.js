const fs = require("node:fs");
const path = require("node:path");
const { DatabaseSync } = require("node:sqlite");
const { nowSql } = require("./time");
const { normalizeRfid } = require("./rfid");

function ensureDir(filePath) {
    fs.mkdirSync(path.dirname(path.resolve(filePath)), { recursive: true });
}

class EdgeDb {
    constructor(filePath) {
        ensureDir(filePath);
        this.db = new DatabaseSync(filePath);
        this.db.exec("PRAGMA journal_mode = WAL;");
        this.db.exec("PRAGMA foreign_keys = ON;");
        this.migrate();
    }

    migrate() {
        this.db.exec(`
      CREATE TABLE IF NOT EXISTS participants (
        checkin_id INTEGER PRIMARY KEY,
        ticket_id INTEGER,
        first_name TEXT NOT NULL,
        last_name TEXT NOT NULL,
        birthday TEXT,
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
    `);
    }

    transaction(fn) {
        this.db.exec("BEGIN");
        try {
            const result = fn();
            this.db.exec("COMMIT");
            return result;
        } catch (error) {
            try {
                this.db.exec("ROLLBACK");
            } catch (rollbackError) {
                console.error("Rollback failed:", rollbackError);
            }
            throw error;
        }
    }

    upsertDevice({ sn, direction, devinfo, ipAddress, rawPayload }) {
        const stmt = this.db.prepare(`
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
    `);

        stmt.run(sn, direction, devinfo?.modelname ?? null, devinfo?.firmware ?? null, nowSql(), ipAddress ?? null, JSON.stringify(rawPayload ?? {}));
    }

    markDeviceOffline(sn) {
        this.db.prepare("UPDATE devices SET online = 0 WHERE sn = ?").run(sn);
    }

    getDevices() {
        return this.db.prepare("SELECT * FROM devices ORDER BY sn").all();
    }

    getParticipantByEnrollId(checkinId) {
        return this.db.prepare("SELECT * FROM participants WHERE checkin_id = ?").get(checkinId) ?? null;
    }

    getParticipantByRfid(rfid) {
        const normalized = normalizeRfid(rfid);
        if (!normalized) return null;
        return this.db.prepare("SELECT * FROM participants WHERE rfid = ?").get(normalized) ?? null;
    }

    listParticipantsForDeviceSync() {
        return this.db
            .prepare(
                `
      SELECT * FROM participants
      WHERE rfid IS NOT NULL AND rfid != ''
      ORDER BY checkin_id ASC
    `,
            )
            .all();
    }

    applySnapshot(rows, sourceVersion = null) {
        const ts = nowSql();
        const existingIds = new Set(
            this.db
                .prepare("SELECT checkin_id FROM participants")
                .all()
                .map((row) => row.checkin_id),
        );
        const incomingIds = new Set();

        const upsert = this.db.prepare(`
      INSERT INTO participants (
        checkin_id, ticket_id, first_name, last_name, birthday, rfid,
        access_rule, stop, status, source_version, source_updated_at, synced_at
      )
      VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
      ON CONFLICT(checkin_id) DO UPDATE SET
        ticket_id = excluded.ticket_id,
        first_name = excluded.first_name,
        last_name = excluded.last_name,
        birthday = excluded.birthday,
        rfid = excluded.rfid,
        access_rule = excluded.access_rule,
        stop = excluded.stop,
        source_version = excluded.source_version,
        source_updated_at = excluded.source_updated_at,
        synced_at = excluded.synced_at
    `);

        const deleteStmt = this.db.prepare("DELETE FROM participants WHERE checkin_id = ?");

        this.transaction(() => {
            for (const row of rows) {
                incomingIds.add(row.id);
                upsert.run(
                    row.id,
                    row.ticketId ?? null,
                    row.firstName ?? "",
                    row.lastName ?? "",
                    row.birthday ?? null,
                    normalizeRfid(row.rfid),
                    Number(row.accessRule ?? 0),
                    Number(row.stop ?? 0),
                    Number(row.status ?? 2),
                    String(row.version ?? sourceVersion ?? ""),
                    row.updatedAt ?? null,
                    ts,
                );
            }

            for (const id of existingIds) {
                if (!incomingIds.has(id)) {
                    deleteStmt.run(id);
                }
            }

            this.setMeta("last_snapshot_at", ts);
            if (sourceVersion !== null && sourceVersion !== undefined) {
                this.setMeta("last_snapshot_version", String(sourceVersion));
            }
        });
    }

    setMeta(key, value) {
        this.db
            .prepare(
                `
      INSERT INTO sync_meta (key, value, updated_at)
      VALUES (?, ?, ?)
      ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
    `,
            )
            .run(key, String(value), nowSql());
    }

    getMeta(key) {
        const row = this.db.prepare("SELECT value FROM sync_meta WHERE key = ?").get(key);
        return row?.value ?? null;
    }

    updateParticipantStatus(checkinId, newStatus) {
        this.db.prepare("UPDATE participants SET status = ? WHERE checkin_id = ?").run(newStatus, checkinId);
    }

    updateParticipantDeviceSync(checkinId, hash) {
        this.db.prepare("UPDATE participants SET last_device_sync_hash = ?, last_device_sync_at = ? WHERE checkin_id = ?").run(hash, nowSql(), checkinId);
    }

    insertEvent(event) {
        this.db
            .prepare(
                `
      INSERT OR IGNORE INTO access_events (
        event_id, checkin_id, rfid, device_sn, direction, decision, reason,
        old_status, new_status, happened_at, uploaded_at, upload_status,
        retry_count, log_index, raw_payload
      ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
    `,
            )
            .run(
                event.eventId,
                event.checkinId ?? null,
                event.rfid ?? null,
                event.deviceSn,
                event.direction,
                event.decision,
                event.reason,
                event.oldStatus ?? null,
                event.newStatus ?? null,
                event.happenedAt,
                event.uploadedAt ?? null,
                event.uploadStatus ?? "pending",
                event.retryCount ?? 0,
                event.logIndex ?? null,
                JSON.stringify(event.rawPayload ?? {}),
            );
    }

    listPendingEvents(limit = 100) {
        return this.db
            .prepare(
                `
      SELECT * FROM access_events
      WHERE upload_status IN ('pending', 'retry')
      ORDER BY happened_at ASC
      LIMIT ?
    `,
            )
            .all(limit);
    }

    markEventsUploaded(eventIds) {
        if (!Array.isArray(eventIds) || eventIds.length === 0) return;

        const stmt = this.db.prepare("UPDATE access_events SET upload_status = 'uploaded', uploaded_at = ? WHERE event_id = ?");

        this.transaction(() => {
            const uploadedAt = nowSql();
            for (const id of eventIds) {
                stmt.run(uploadedAt, id);
            }
        });
    }

    markEventsRetry(eventIds) {
        if (!Array.isArray(eventIds) || eventIds.length === 0) return;

        const stmt = this.db.prepare("UPDATE access_events SET upload_status = 'retry', retry_count = retry_count + 1 WHERE event_id = ?");

        this.transaction(() => {
            for (const id of eventIds) {
                stmt.run(id);
            }
        });
    }

    getStats() {
        const participants = this.db.prepare("SELECT COUNT(*) AS count FROM participants").get().count;
        const pendingEvents = this.db.prepare("SELECT COUNT(*) AS count FROM access_events WHERE upload_status IN ('pending','retry')").get().count;
        const devicesOnline = this.db.prepare("SELECT COUNT(*) AS count FROM devices WHERE online = 1").get().count;

        return {
            participants,
            pendingEvents,
            devicesOnline,
            lastSnapshotAt: this.getMeta("last_snapshot_at"),
            lastSnapshotVersion: this.getMeta("last_snapshot_version"),
        };
    }
}

module.exports = { EdgeDb };
