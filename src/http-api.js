const Fastify = require("fastify");
const { hexRfidToDeviceNumber } = require("./device-sync");

async function buildHttpApi({ config, db, registry, logger, syncService, outboxService }) {
    const app = Fastify({ logger: false });

    app.get("/health", async () => ({
        ok: true,
        edgeId: config.edgeId,
        stats: db.getStats(),
        devices: db.getDevices(),
    }));

    app.get("/participants/:id", async (request, reply) => {
        const participant = db.getParticipantByEnrollId(Number(request.params.id));
        if (!participant) return reply.code(404).send({ ok: false, error: "Not found" });
        return { ok: true, participant };
    });

    app.post("/devices/:sn/open", async (request, reply) => {
        const device = registry.get(request.params.sn);
        if (!device) return reply.code(404).send({ ok: false, error: "Device not connected" });
        try {
            const result = await device.sendCommand({ cmd: "opendoor" }, "opendoor");
            return { ok: true, result };
        } catch (error) {
            logger.warn("Manual open failed", { sn: device.sn, error: error.message });
            return reply.code(500).send({ ok: false, error: error.message });
        }
    });

    // Get device info (getdevinfo) from a connected ACCR
    app.get("/devices/:sn/info", async (request, reply) => {
        const device = registry.get(request.params.sn);
        if (!device) return reply.code(404).send({ ok: false, error: "Device not connected" });
        try {
            const result = await device.sendCommand({ cmd: "getdevinfo" }, "getdevinfo", 10000);
            return { ok: true, result };
        } catch (error) {
            return reply.code(500).send({ ok: false, error: error.message });
        }
    });

    // Get user list from a connected ACCR device (paginated protocol)
    // Protocol: send stn:true for first page, stn:false to acknowledge and get next page.
    // Each page has max 40 records. Stop when record.length < 40 or count === 0.
    app.get("/devices/:sn/users", async (request, reply) => {
        const device = registry.get(request.params.sn);
        if (!device) return reply.code(404).send({ ok: false, error: "Device not connected" });
        try {
            const allRecords = [];
            const first = await device.sendCommand({ cmd: "getuserlist", stn: true }, "getuserlist", 15000);
            if (!first?.result) return { ok: false, error: "getuserlist failed", response: first };
            if (Array.isArray(first.record)) allRecords.push(...first.record);

            // If first page is full (40 records), keep requesting next pages
            let lastCount = first.count ?? 0;
            let lastRecordLen = Array.isArray(first.record) ? first.record.length : 0;
            while (lastRecordLen >= 40 && lastCount > 0) {
                const next = await device.sendCommand({ cmd: "getuserlist", stn: false }, "getuserlist", 15000);
                if (!next?.result) break;
                const records = Array.isArray(next.record) ? next.record : [];
                if (records.length === 0) break;
                allRecords.push(...records);
                lastCount = next.count ?? 0;
                lastRecordLen = records.length;
            }

            return { ok: true, count: allRecords.length, records: allRecords };
        } catch (error) {
            return reply.code(500).send({ ok: false, error: error.message });
        }
    });

    // Test sync a single participant to a device
    app.post("/devices/:sn/sync-user/:checkinId", async (request, reply) => {
        const device = registry.get(request.params.sn);
        if (!device) return reply.code(404).send({ ok: false, error: "Device not connected" });

        const participant = db.getParticipantByEnrollId(Number(request.params.checkinId));
        if (!participant) return reply.code(404).send({ ok: false, error: "Participant not found" });
        if (!participant.rfid) return reply.code(400).send({ ok: false, error: "Participant has no RFID" });

        const rfidFormat = config.rfidFormat ?? "wiegand26";
        let rfidDecimal;
        try {
            rfidDecimal = hexRfidToDeviceNumber(participant.rfid, rfidFormat);
        } catch (error) {
            return reply.code(400).send({ ok: false, error: `RFID conversion failed: ${error.message}` });
        }
        if (rfidDecimal === null) return reply.code(400).send({ ok: false, error: "Invalid RFID" });

        const displayName = `${participant.first_name} ${participant.last_name}`.trim().slice(0, 31);
        const results = {};

        try {
            const setUserPayload = {
                cmd: "setuserinfo",
                enrollid: Number(participant.checkin_id),
                name: displayName || `ID-${participant.checkin_id}`,
                backupnum: 11,
                admin: 0,
                record: rfidDecimal,
            };
            results.setuserinfo = await device.sendCommand(setUserPayload, "setuserinfo", 10000);
            results.setUserPayload = setUserPayload;
        } catch (error) {
            results.setuserinfo = { error: error.message };
        }

        try {
            const setUserLockPayload = {
                cmd: "setuserlock",
                count: 1,
                record: [
                    {
                        enrollid: Number(participant.checkin_id),
                        weekzone: 1,
                        group: 0,
                        starttime: "2024-01-01 00:00:00",
                        endtime: "2099-12-31 23:59:00",
                    },
                ],
            };
            results.setuserlock = await device.sendCommand(setUserLockPayload, "setuserlock", 10000);
        } catch (error) {
            results.setuserlock = { error: error.message };
        }

        try {
            const enablePayload = {
                cmd: "enableuser",
                enrollid: Number(participant.checkin_id),
                enflag: Number(participant.stop) === 1 ? 0 : 1,
            };
            results.enableuser = await device.sendCommand(enablePayload, "enableuser", 10000);
        } catch (error) {
            results.enableuser = { error: error.message };
        }

        return {
            ok: true,
            participant: {
                checkinId: participant.checkin_id,
                name: displayName,
                rfidHex: participant.rfid,
                rfidDecimal,
                rfidFormat,
                stop: participant.stop,
            },
            results,
        };
    });

    // Read what card number TH900 actually has stored for a user (getuserinfo backupnum=11)
    app.get("/devices/:sn/user/:enrollid", async (request, reply) => {
        const device = registry.get(request.params.sn);
        if (!device) return reply.code(404).send({ ok: false, error: "Device not connected" });
        try {
            const result = await device.sendCommand({ cmd: "getuserinfo", enrollid: Number(request.params.enrollid), backupnum: 11 }, "getuserinfo", 10000);
            return { ok: true, result };
        } catch (error) {
            return reply.code(500).send({ ok: false, error: error.message });
        }
    });

    // Re-initialize a device (settime + setdevinfo + setdevlock)
    app.post("/devices/:sn/reinit", async (request, reply) => {
        const device = registry.get(request.params.sn);
        if (!device) return reply.code(404).send({ ok: false, error: "Device not connected" });

        const results = {};
        const cloudtime = new Date().toISOString().slice(0, 19).replace("T", " ");

        try {
            results.settime = await device.sendCommand({ cmd: "settime", cloudtime }, "settime", 8000);
        } catch (error) {
            results.settime = { error: error.message };
        }
        try {
            results.setdevinfo = await device.sendCommand({ cmd: "setdevinfo", verifymode: 0 }, "setdevinfo", 8000);
        } catch (error) {
            results.setdevinfo = { error: error.message };
        }
        try {
            results.setdevlock = await device.sendCommand(
                {
                    cmd: "setdevlock",
                    opendelay: 5,
                    doorsensor: 0,
                    alarmdelay: 0,
                    threat: 0,
                    InputAlarm: 0,
                    antpass: 0,
                    interlock: 0,
                    mutiopen: 0,
                    tryalarm: 0,
                    tamper: 0,
                    wgformat: 0,
                    wgoutput: 0,
                    cardoutput: 0,
                    dayzone: [{ day: [{ section: "00:01~23:59" }] }],
                    weekzone: [{ week: [{ day: 1 }, { day: 1 }, { day: 1 }, { day: 1 }, { day: 1 }, { day: 1 }, { day: 1 }] }],
                },
                "setdevlock",
                8000,
            );
        } catch (error) {
            results.setdevlock = { error: error.message };
        }

        return { ok: true, results };
    });

    app.post("/sync/full", async () => {
        await syncService.runOnce();
        return { ok: true };
    });

    app.post("/outbox/flush", async () => {
        await outboxService.runOnce();
        return { ok: true };
    });

    await app.listen({ host: config.http.host, port: config.http.port });
    logger.info("HTTP API listening", { host: config.http.host, port: config.http.port });
    return app;
}

module.exports = { buildHttpApi };
