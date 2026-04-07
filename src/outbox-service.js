class OutboxService {
    constructor({ db, apiClient, logger }) {
        this.db = db;
        this.apiClient = apiClient;
        this.logger = logger;
        this.running = false;
    }

    async runOnce() {
        if (this.running) return;
        this.running = true;
        try {
            const events = this.db.listPendingEvents(100);
            if (events.length === 0) return;
            const result = await this.apiClient.uploadEvents(events);
            const acceptedIds = Array.isArray(result.acceptedEventIds) && result.acceptedEventIds.length > 0 ? result.acceptedEventIds : events.map((event) => event.event_id);
            this.db.markEventsUploaded(acceptedIds);
            this.logger.info("Uploaded access events", { count: acceptedIds.length });
        } catch (error) {
            const pending = this.db.listPendingEvents(100).map((row) => row.event_id);
            if (pending.length > 0) this.db.markEventsRetry(pending);
            this.logger.warn("Event upload failed; retained in outbox", { error: error.message });
        } finally {
            this.running = false;
        }
    }
}

module.exports = { OutboxService };
