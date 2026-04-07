const { syncParticipantsToConnectedDevices } = require("./device-sync");

class SyncService {
    constructor({ db, icv3Client, registry, logger, config }) {
        this.db = db;
        this.icv3Client = icv3Client;
        this.registry = registry;
        this.logger = logger;
        this.config = config;
        this.running = false;
    }

    async runOnce() {
        if (this.running) return;
        this.running = true;

        try {
            const snapshot = await this.icv3Client.fetchFullSnapshot();
            const participants = Array.isArray(snapshot.participants) ? snapshot.participants : [];
            this.db.applySnapshot(participants, snapshot.version ?? null);
            this.logger.info("Snapshot applied", {
                count: participants.length,
                version: snapshot.version ?? null,
            });

            await syncParticipantsToConnectedDevices({
                db: this.db,
                registry: this.registry,
                logger: this.logger,
                rfidFormat: this.config?.rfidFormat ?? "wiegand26",
            });
        } catch (error) {
            if (error?.name === "AbortError") {
                this.logger.warn("Snapshot sync aborted; keeping local state", {
                    error: error.message,
                });
            } else {
                this.logger.warn("Snapshot sync failed; keeping local state", {
                    error: error.message,
                });
            }
        } finally {
            this.running = false;
        }
    }
}

module.exports = { SyncService };
