const { config } = require("./config");
const { createLogger } = require("./logger");
const { EdgeDb } = require("./db");
const { DecisionEngine } = require("./decision-engine");
const { DeviceRegistry } = require("./device-registry");
const { Icv3Client } = require("./icv3-client");
const { SyncService } = require("./sync-service");
const { OutboxService } = require("./outbox-service");
const { buildWsServer } = require("./ws-server");
const { buildHttpApi } = require("./http-api");

async function main() {
    const logger = createLogger(config.logLevel);
    const db = new EdgeDb(config.dbPath);
    const registry = new DeviceRegistry({ logger });
    const decisionEngine = new DecisionEngine({ db, logger });
    const icv3Client = new Icv3Client({ config, logger });
    const syncService = new SyncService({ db, icv3Client, registry, logger, config });
    const outboxService = new OutboxService({ db, icv3Client, logger });

    const wss = await buildWsServer({ config, db, registry, decisionEngine, logger });
    const httpApi = await buildHttpApi({
        config,
        db,
        registry,
        logger,
        syncService,
        outboxService,
    });

    await syncService.runOnce();
    await outboxService.runOnce();

    const syncTimer = setInterval(() => {
        syncService.runOnce().catch((error) => logger.error("Sync timer failed", { error: error.message }));
    }, config.syncIntervalMs);

    const outboxTimer = setInterval(() => {
        outboxService.runOnce().catch((error) => logger.error("Outbox timer failed", { error: error.message }));
    }, config.outboxIntervalMs);

    async function shutdown(signal) {
        logger.warn("Shutting down", { signal });
        clearInterval(syncTimer);
        clearInterval(outboxTimer);
        await httpApi.close();
        wss.close();
        process.exit(0);
    }

    process.on("SIGINT", () => shutdown("SIGINT"));
    process.on("SIGTERM", () => shutdown("SIGTERM"));
}

main().catch((error) => {
    console.error(error);
    process.exit(1);
});
