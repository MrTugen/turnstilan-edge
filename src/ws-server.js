const { WebSocketServer } = require("ws");
const { normalizeRfid } = require("./rfid");

function cloudTime() {
    return new Date().toISOString().slice(0, 19).replace("T", " ");
}

function inferDirection(config, deviceSn, record) {
    const mapped = config.deviceDirections?.[deviceSn];
    if (mapped === "entry" || mapped === "exit") return mapped;
    if (Number(record?.inout) === 1) return "exit";
    return "entry";
}

function buildSetDevInfoPayload() {
    return {
        cmd: "setdevinfo",
        verifymode: 0,
    };
}

function buildSetDevLockPayload() {
    return {
        cmd: "setdevlock",
        opendelay: 1,
        doorsensor: 0,
        alarmdelay: 0,
        threat: 0,
        InputAlarm: 0,
        antpass: 0,
        interlock: 0,
        mutiopen: 0,
        tryalarm: 0,
        tamper: 0,
        wgformat: 1,
        wgoutput: 0,
        cardoutput: 0,
        dayzone: [
            {
                day: [{ section: "00:01~23:59" }],
            },
        ],
        weekzone: [
            {
                week: [{ day: 1 }, { day: 1 }, { day: 1 }, { day: 1 }, { day: 1 }, { day: 1 }, { day: 1 }],
            },
        ],
    };
}

async function initializeDevice(connection, logger) {
    // 1. Sync device clock first (protocol: "settime")
    const setTimePayload = { cmd: "settime", cloudtime: cloudTime() };
    try {
        const setTimeResponse = await connection.sendCommand(setTimePayload, "settime", 8000);
        logger.info("settime response", { sn: connection.sn, response: setTimeResponse });
    } catch (error) {
        logger.warn("settime failed during device init", { sn: connection.sn, error: error.message });
    }

    // 2. Set terminal parameters (verify mode etc.)
    const setDevInfoPayload = buildSetDevInfoPayload();
    try {
        const setDevInfoResponse = await connection.sendCommand(setDevInfoPayload, "setdevinfo", 8000);
        logger.info("setdevinfo response", {
            sn: connection.sn,
            payload: setDevInfoPayload,
            response: setDevInfoResponse,
        });
    } catch (error) {
        logger.warn("setdevinfo failed during device init", {
            sn: connection.sn,
            error: error.message,
            payload: setDevInfoPayload,
        });
    }

    // 3. Set access parameters (day/week zones, open delay etc.)
    const setDevLockPayload = buildSetDevLockPayload();
    try {
        const setDevLockResponse = await connection.sendCommand(setDevLockPayload, "setdevlock", 8000);
        logger.info("setdevlock response", {
            sn: connection.sn,
            payload: setDevLockPayload,
            response: setDevLockResponse,
        });
    } catch (error) {
        logger.warn("setdevlock failed during device init", {
            sn: connection.sn,
            error: error.message,
            payload: setDevLockPayload,
        });
    }
}

async function buildWsServer({ config, db, registry, decisionEngine, logger }) {
    const wss = new WebSocketServer({ host: config.ws.host, port: config.ws.port });

    wss.on("connection", (ws, request) => {
        let deviceSn = null;
        let connection = null;

        ws.on("message", async (raw) => {
            let payload;
            try {
                payload = JSON.parse(String(raw));
            } catch (error) {
                logger.warn("Invalid JSON from device", { error: error.message, raw: String(raw) });
                return;
            }

            if (connection?.maybeResolve(payload)) {
                return;
            }

            if (payload.cmd === "reg") {
                deviceSn = payload.sn;
                connection = registry.register(deviceSn, ws);
                db.upsertDevice({
                    sn: deviceSn,
                    direction: config.deviceDirections?.[deviceSn] ?? null,
                    devinfo: payload.devinfo ?? {},
                    ipAddress: request.socket.remoteAddress,
                    rawPayload: payload,
                });

                ws.send(
                    JSON.stringify({
                        ret: "reg",
                        result: true,
                        cloudtime: cloudTime(),
                        nosenduser: true,
                    }),
                );

                logger.info("Device registered", {
                    sn: deviceSn,
                    ip: request.socket.remoteAddress,
                    model: payload.devinfo?.modelname ?? null,
                });

                initializeDevice(connection, logger).catch((error) => {
                    logger.warn("Device initialization failed", { sn: deviceSn, error: error.message });
                });
                return;
            }

            if (payload.cmd === "sendlog") {
                const primaryRecord = Array.isArray(payload.record) ? payload.record[0] : null;

                logger.info("sendlog received", {
                    sn: payload.sn,
                    count: payload.count,
                    logindex: payload.logindex,
                    primaryRecord,
                    fullPayload: payload,
                });

                const direction = inferDirection(config, payload.sn, primaryRecord);
                const enrollId = primaryRecord?.enrollid ? Number(primaryRecord.enrollid) : null;
                const participant = enrollId ? db.getParticipantByEnrollId(enrollId) : null;

                logger.info("Participant lookup from sendlog", {
                    sn: payload.sn,
                    enrollid: enrollId,
                    participantFound: !!participant,
                    participantId: participant?.checkin_id ?? null,
                    participantRfid: participant?.rfid ?? null,
                });

                const decision = decisionEngine.evaluate({
                    participant,
                    direction,
                    eventTime: primaryRecord?.time,
                    deviceSn: payload.sn,
                    logIndex: payload.logindex ?? null,
                    rawPayload: payload,
                });

                const response = {
                    ret: "sendlog",
                    result: true,
                    count: payload.count ?? (Array.isArray(payload.record) ? payload.record.length : 0),
                    logindex: payload.logindex ?? 0,
                    cloudtime: cloudTime(),
                    access: decision.allow ? 1 : 0,
                    message: decision.message,
                };

                logger.info("sendlog response", {
                    sn: payload.sn,
                    response,
                });

                ws.send(JSON.stringify(response));

                if (decision.allow && config.useOpenDoorAfterAllow && connection) {
                    setTimeout(() => {
                        connection.sendCommand({ cmd: "opendoor" }, "opendoor").catch((error) => {
                            logger.warn("opendoor after allow failed", { sn: connection.sn, error: error.message });
                        });
                    }, config.openDoorDelayMs);
                }
                return;
            }

            if (payload.cmd === "senduser") {
                const rfid = payload.backupnum === 11 ? normalizeRfid(payload.record) : null;
                logger.info("Device reported local user enrollment", {
                    sn: payload.sn,
                    enrollid: payload.enrollid,
                    rfid,
                });
                ws.send(
                    JSON.stringify({
                        ret: "senduser",
                        result: true,
                        cloudtime: cloudTime(),
                    }),
                );
                return;
            }

            logger.debug("Unhandled device payload", payload);
        });

        ws.on("close", () => {
            if (deviceSn) {
                db.markDeviceOffline(deviceSn);
                registry.unregister(deviceSn);
                logger.warn("Device disconnected", { sn: deviceSn });
            }
        });

        ws.on("error", (error) => {
            logger.warn("WebSocket connection error", { sn: deviceSn, error: error.message });
        });
    });

    logger.info("WebSocket server listening", { host: config.ws.host, port: config.ws.port });
    return wss;
}

module.exports = { buildWsServer };
