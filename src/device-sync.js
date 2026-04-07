const { createHash } = require("node:crypto");

function hexToBytes(hex) {
    const cleaned = String(hex).replace(/[^a-fA-F0-9]/g, "");
    if (!cleaned) return [];
    const padded = cleaned.length % 2 === 1 ? "0" + cleaned : cleaned;
    const bytes = [];
    for (let i = 0; i < padded.length; i += 2) {
        bytes.push(parseInt(padded.slice(i, i + 2), 16));
    }
    return bytes;
}

/**
 * Wiegand-26 conversion for ACCR devices that do NFC anti-collision.
 *
 * For 7-byte UIDs (like NTAG/DESFire), the reader does Level 1 anti-collision
 * and gets: [0x88 (cascade tag), UID[0], UID[1], UID[2]].
 * It reads this as a little-endian value and takes the lower 24 bits.
 *
 * For 4-byte UIDs (like Mifare Classic), the reader gets all 4 bytes
 * and reads them as a little-endian 32-bit value.
 */
function hexRfidToWiegand26(hex) {
    if (!hex) return null;
    const bytes = hexToBytes(hex);
    if (bytes.length === 0) return null;

    if (bytes.length <= 4) {
        // 4-byte UID: read as little-endian 32-bit
        let value = 0;
        for (let i = bytes.length - 1; i >= 0; i--) {
            value = value * 256 + bytes[i];
        }
        return value;
    }

    // 7-byte UID: cascade Level 1 = [0x88, UID[0], UID[1], UID[2]]
    // Lower 24 bits of LE32 = cascade_tag + UID[0]*256 + UID[1]*65536
    return 0x88 + bytes[0] * 256 + bytes[1] * 65536;
}

/**
 * Wiegand-34 conversion: 32 data bits (+ 2 parity).
 * Same cascade Level 1 bytes, but uses all 4: [0x88, UID[0], UID[1], UID[2]] as LE32.
 */
function hexRfidToWiegand34(hex) {
    if (!hex) return null;
    const bytes = hexToBytes(hex);
    if (bytes.length === 0) return null;

    if (bytes.length <= 4) {
        // 4-byte UID: read as little-endian 32-bit (same as wiegand26)
        let value = 0;
        for (let i = bytes.length - 1; i >= 0; i--) {
            value = value * 256 + bytes[i];
        }
        return value;
    }

    // 7-byte UID: cascade Level 1 = [0x88, UID[0], UID[1], UID[2]] as full LE32
    return 0x88 + bytes[0] * 256 + bytes[1] * 65536 + bytes[2] * 16777216;
}

function hexRfidToDeviceNumber(hex, rfidFormat = "wiegand34") {
    if (!hex) return null;
    const cleaned = String(hex).replace(/[^a-fA-F0-9]/g, "");
    if (!cleaned) return null;

    if (rfidFormat === "wiegand34") {
        return hexRfidToWiegand34(cleaned);
    }

    if (rfidFormat === "wiegand26") {
        return hexRfidToWiegand26(cleaned);
    }

    // rfidFormat === "hex": use full hex value as decimal
    try {
        const bigintValue = BigInt(`0x${cleaned}`);
        if (bigintValue > BigInt(Number.MAX_SAFE_INTEGER)) {
            throw new Error(`RFID value 0x${cleaned} exceeds MAX_SAFE_INTEGER. ` + `Use RFID_FORMAT=wiegand26 for ACCR devices with Wiegand readers.`);
        }
        return Number(bigintValue);
    } catch (error) {
        if (error.message.includes("MAX_SAFE_INTEGER")) throw error;
        return null;
    }
}

function participantSyncHash(participant) {
    return createHash("sha1")
        .update(
            JSON.stringify({
                id: participant.checkin_id,
                name: `${participant.first_name} ${participant.last_name}`.trim(),
                rfid: participant.rfid,
                stop: participant.stop,
            }),
        )
        .digest("hex");
}

function buildSetUserPayload(participant, displayName, rfidDecimal) {
    return {
        cmd: "setuserinfo",
        enrollid: Number(participant.checkin_id),
        name: displayName || `ID-${participant.checkin_id}`,
        backupnum: 11,
        admin: 0,
        record: rfidDecimal,
    };
}

function buildSetUserLockPayload(participant) {
    return {
        cmd: "setuserlock",
        count: 1,
        record: [
            {
                enrollid: Number(participant.checkin_id),
                weekzone: 1,
                weekzone2: 1,
                weekzone3: 1,
                weekzone4: 1,
                group: 0,
                starttime: "2024-01-01 00:00:00",
                endtime: "2099-12-31 23:59:00",
            },
        ],
    };
}

function buildEnablePayload(participant) {
    return {
        cmd: "enableuser",
        enrollid: Number(participant.checkin_id),
        enflag: Number(participant.stop) === 1 ? 0 : 1,
    };
}

async function syncParticipantsToConnectedDevices({ db, registry, logger, rfidFormat = "wiegand26" }) {
    const participants = db.listParticipantsForDeviceSync();
    const devices = registry.list();

    if (devices.length === 0) {
        logger.info("No connected devices, skipping participant sync");
        return;
    }

    logger.info("Starting participant sync", {
        participantCount: participants.length,
        deviceCount: devices.length,
    });

    for (const device of devices) {
        logger.info("Syncing to device", { sn: device.sn });

        for (const participant of participants) {
            const hash = participantSyncHash(participant);
            if (participant.last_device_sync_hash === hash) {
                continue;
            }

            const displayName = `${participant.first_name} ${participant.last_name}`.trim().slice(0, 31);

            let rfidDecimal;
            try {
                rfidDecimal = hexRfidToDeviceNumber(participant.rfid, rfidFormat);
            } catch (error) {
                logger.warn("Skipping participant with unsupported RFID size", {
                    sn: device.sn,
                    enrollid: participant.checkin_id,
                    rfid: participant.rfid,
                    error: error.message,
                });
                continue;
            }

            if (rfidDecimal === null) {
                logger.warn("Skipping participant with invalid RFID", {
                    sn: device.sn,
                    enrollid: participant.checkin_id,
                    rfid: participant.rfid,
                });
                continue;
            }

            const setUserPayload = buildSetUserPayload(participant, displayName, rfidDecimal);
            const setUserLockPayload = buildSetUserLockPayload(participant);
            const enablePayload = buildEnablePayload(participant);

            logger.info("Syncing participant to device", {
                sn: device.sn,
                enrollid: participant.checkin_id,
                name: displayName || `ID-${participant.checkin_id}`,
                rfidHex: participant.rfid,
                rfidDecimal,
                rfidFormat,
                stop: participant.stop,
            });

            try {
                const setUserResponse = await device.sendCommand(setUserPayload, "setuserinfo");
                if (!setUserResponse?.result) {
                    logger.warn("setuserinfo REJECTED by device", {
                        sn: device.sn,
                        enrollid: participant.checkin_id,
                        reason: setUserResponse?.reason ?? "unknown",
                        response: setUserResponse,
                        payload: setUserPayload,
                    });
                    continue;
                }
                logger.info("setuserinfo OK", {
                    sn: device.sn,
                    enrollid: participant.checkin_id,
                });

                const setUserLockResponse = await device.sendCommand(setUserLockPayload, "setuserlock");
                if (!setUserLockResponse?.result) {
                    logger.warn("setuserlock REJECTED by device", {
                        sn: device.sn,
                        enrollid: participant.checkin_id,
                        reason: setUserLockResponse?.reason ?? "unknown",
                        response: setUserLockResponse,
                        payload: setUserLockPayload,
                    });
                    continue;
                }
                logger.info("setuserlock OK", {
                    sn: device.sn,
                    enrollid: participant.checkin_id,
                });

                const enableResponse = await device.sendCommand(enablePayload, "enableuser");
                if (!enableResponse?.result) {
                    logger.warn("enableuser REJECTED by device", {
                        sn: device.sn,
                        enrollid: participant.checkin_id,
                        reason: enableResponse?.reason ?? "unknown",
                        response: enableResponse,
                        payload: enablePayload,
                    });
                    continue;
                }
                logger.info("enableuser OK", {
                    sn: device.sn,
                    enrollid: participant.checkin_id,
                });

                db.updateParticipantDeviceSync(participant.checkin_id, hash);
            } catch (error) {
                logger.warn("Device sync failed", {
                    sn: device.sn,
                    checkinId: participant.checkin_id,
                    error: error.message,
                    setUserPayload,
                    setUserLockPayload,
                    enablePayload,
                });
                continue;
            }
        }
    }
}

module.exports = { syncParticipantsToConnectedDevices, hexRfidToDeviceNumber };
