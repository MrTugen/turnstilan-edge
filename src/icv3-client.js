class Icv3Client {
    constructor({ config, logger }) {
        this.config = config;
        this.logger = logger;
    }

    headers() {
        return {
            "content-type": "application/json",
            "x-edge-id": this.config.edgeId,
            "x-edge-secret": this.config.edgeSecret,
        };
    }

    async fetchJson(path, options = {}, timeoutMs = 20000) {
        const controller = new AbortController();
        const timer = setTimeout(() => controller.abort(), timeoutMs);

        try {
            const response = await fetch(`${this.config.icv3.baseUrl}${path}`, {
                ...options,
                headers: {
                    ...this.headers(),
                    ...(options.headers ?? {}),
                },
                signal: controller.signal,
            });

            if (!response.ok) {
                const text = await response.text();
                throw new Error(`ICv3 ${response.status}: ${text}`);
            }

            return await response.json();
        } catch (error) {
            if (error?.name === "AbortError") {
                const timeoutError = new Error(`ICv3 request aborted after ${timeoutMs} ms for ${path}`);
                timeoutError.name = "AbortError";
                throw timeoutError;
            }
            throw error;
        } finally {
            clearTimeout(timer);
        }
    }

    async fetchFullSnapshot() {
        return this.fetchJson(this.config.icv3.snapshotFullPath, { method: "GET" }, this.config.icv3.snapshotTimeoutMs);
    }

    async uploadEvents(events) {
        return this.fetchJson(
            this.config.icv3.eventsBatchPath,
            {
                method: "POST",
                body: JSON.stringify({
                    edgeId: this.config.edgeId,
                    events: events.map((event) => ({
                        eventId: event.event_id,
                        checkinId: event.checkin_id,
                        rfid: event.rfid,
                        deviceSn: event.device_sn,
                        direction: event.direction,
                        decision: event.decision,
                        reason: event.reason,
                        oldStatus: event.old_status,
                        newStatus: event.new_status,
                        happenedAt: event.happened_at,
                        logIndex: event.log_index,
                    })),
                }),
            },
            this.config.icv3.eventUploadTimeoutMs,
        );
    }
}

module.exports = { Icv3Client };
