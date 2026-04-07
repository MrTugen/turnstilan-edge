// Example routes to mount into your existing Express app.
// Requires: mysql2/promise and express.json() middleware.

const EDGE_SECRET = process.env.EDGE_SECRET;

function normalizeRfid(value) {
    if (value === null || value === undefined) return null;
    const normalized = String(value)
        .trim()
        .toLowerCase()
        .replace(/[^0-9a-f]/g, "");
    return normalized || null;
}

function edgeAuth(req, res, next) {
    if (req.headers["x-edge-secret"] !== EDGE_SECRET) {
        return res.status(401).json({ ok: false, error: "Unauthorized" });
    }
    next();
}

function installEdgeRoutes(app, pool) {
    app.get("/internal/edge/snapshot/full", edgeAuth, async (req, res) => {
        const [rows] = await pool.query(`
      SELECT
        id,
        ticketId,
        firstName,
        lastName,
        birthday,
        accessRule,
        status,
        stop,
        rfid,
        UNIX_TIMESTAMP() AS version,
        NOW() AS updatedAt
      FROM checkins
      WHERE rfid IS NOT NULL
    `);

        res.json({
            version: String(Date.now()),
            participants: rows,
        });
    });

    app.post("/internal/edge/events/batch", edgeAuth, async (req, res) => {
        const events = Array.isArray(req.body.events) ? req.body.events : [];
        const acceptedEventIds = [];

        const conn = await pool.getConnection();
        try {
            await conn.beginTransaction();

            for (const event of events) {
                const [existing] = await conn.query("SELECT id FROM turnstile_edge_events WHERE eventId = ? LIMIT 1", [event.eventId]);
                if (existing.length > 0) {
                    acceptedEventIds.push(event.eventId);
                    continue;
                }

                await conn.query(
                    `INSERT INTO turnstile_edge_events
           (eventId, checkinId, rfid, deviceSn, direction, decision, reason, oldStatus, newStatus, happenedAt)
           VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
                    [
                        event.eventId,
                        event.checkinId ?? null,
                        normalizeRfid(event.rfid),
                        event.deviceSn,
                        event.direction,
                        event.decision,
                        event.reason,
                        event.oldStatus ?? null,
                        event.newStatus ?? null,
                        event.happenedAt.replace("T", " ").slice(0, 19),
                    ],
                );

                if (event.decision === "allow" && event.checkinId) {
                    await conn.query("UPDATE checkins SET status = ? WHERE id = ?", [event.newStatus, event.checkinId]);
                }

                acceptedEventIds.push(event.eventId);
            }

            await conn.commit();
            res.json({ ok: true, acceptedEventIds });
        } catch (error) {
            await conn.rollback();
            res.status(500).json({ ok: false, error: error.message });
        } finally {
            conn.release();
        }
    });
}

module.exports = { installEdgeRoutes };
