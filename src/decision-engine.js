const { randomUUID } = require("node:crypto");
const { isNightLocked, parseEventTime } = require("./time");
const { normalizeRfid } = require("./rfid");

class DecisionEngine {
    constructor({ db, logger }) {
        this.db = db;
        this.logger = logger;
    }

    evaluate({ participant, direction, eventTime, deviceSn, logIndex, rawPayload }) {
        const happenedAt = parseEventTime(eventTime);

        if (!participant) {
            return this.buildResult({
                allow: false,
                reason: "UNKNOWN_CARD",
                message: "Ukjent bånd",
                participant: null,
                direction,
                happenedAt,
                deviceSn,
                logIndex,
                rawPayload,
                oldStatus: null,
                newStatus: null,
            });
        }

        const oldStatus = Number(participant.status);

        if (Number(participant.stop) === 1) {
            return this.buildResult({
                allow: false,
                reason: "STOP_ACTIVE",
                message: "Kontakt vaktene",
                participant,
                direction,
                happenedAt,
                deviceSn,
                logIndex,
                rawPayload,
                oldStatus,
                newStatus: oldStatus,
            });
        }

        if (direction === "entry") {
            if (oldStatus === 1) {
                return this.buildResult({
                    allow: false,
                    reason: "ALREADY_INSIDE",
                    message: "Allerede inne",
                    participant,
                    direction,
                    happenedAt,
                    deviceSn,
                    logIndex,
                    rawPayload,
                    oldStatus,
                    newStatus: oldStatus,
                });
            }

            if (![0, 2].includes(oldStatus)) {
                return this.buildResult({
                    allow: false,
                    reason: "INVALID_STATUS_FOR_ENTRY",
                    message: "Ugyldig status for innslipp",
                    participant,
                    direction,
                    happenedAt,
                    deviceSn,
                    logIndex,
                    rawPayload,
                    oldStatus,
                    newStatus: oldStatus,
                });
            }

            this.db.updateParticipantStatus(participant.checkin_id, 1);
            return this.buildResult({
                allow: true,
                reason: "OK",
                message: "Velkommen inn",
                participant,
                direction,
                happenedAt,
                deviceSn,
                logIndex,
                rawPayload,
                oldStatus,
                newStatus: 1,
            });
        }

        if (direction === "exit") {
            if (oldStatus !== 1) {
                return this.buildResult({
                    allow: false,
                    reason: "NOT_INSIDE",
                    message: "Deltaker er ikke registrert inne",
                    participant,
                    direction,
                    happenedAt,
                    deviceSn,
                    logIndex,
                    rawPayload,
                    oldStatus,
                    newStatus: oldStatus,
                });
            }

            if (isNightLocked(Number(participant.access_rule) === 1, happenedAt)) {
                return this.buildResult({
                    allow: false,
                    reason: "NIGHT_LOCK",
                    message: "Kan ikke forlate hallen nå",
                    participant,
                    direction,
                    happenedAt,
                    deviceSn,
                    logIndex,
                    rawPayload,
                    oldStatus,
                    newStatus: oldStatus,
                });
            }

            this.db.updateParticipantStatus(participant.checkin_id, 0);
            return this.buildResult({
                allow: true,
                reason: "OK",
                message: "Ha det",
                participant,
                direction,
                happenedAt,
                deviceSn,
                logIndex,
                rawPayload,
                oldStatus,
                newStatus: 0,
            });
        }

        return this.buildResult({
            allow: false,
            reason: "UNKNOWN_DIRECTION",
            message: "Ukjent retning",
            participant,
            direction,
            happenedAt,
            deviceSn,
            logIndex,
            rawPayload,
            oldStatus,
            newStatus: oldStatus,
        });
    }

    buildResult({ allow, reason, message, participant, direction, happenedAt, deviceSn, logIndex, rawPayload, oldStatus, newStatus }) {
        const event = {
            eventId: randomUUID(),
            checkinId: participant?.checkin_id ?? null,
            rfid: normalizeRfid(participant?.rfid ?? null),
            deviceSn,
            direction,
            decision: allow ? "allow" : "deny",
            reason,
            oldStatus,
            newStatus,
            happenedAt: happenedAt.toISOString(),
            uploadStatus: "pending",
            logIndex: logIndex ?? null,
            rawPayload,
        };

        this.db.insertEvent(event);

        this.logger.info("Access decision", {
            eventId: event.eventId,
            checkinId: event.checkinId,
            direction,
            decision: event.decision,
            reason,
            deviceSn,
        });

        return {
            allow,
            reason,
            message,
            participant,
            event,
        };
    }
}

module.exports = { DecisionEngine };
