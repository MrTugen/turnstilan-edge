const fs = require("node:fs");
const path = require("node:path");

function loadDotEnv() {
    const envPath = path.resolve(process.cwd(), ".env");
    if (!fs.existsSync(envPath)) return;
    const raw = fs.readFileSync(envPath, "utf8");
    for (const line of raw.split(/\r?\n/)) {
        if (!line || line.trim().startsWith("#")) continue;
        const idx = line.indexOf("=");
        if (idx === -1) continue;
        const key = line.slice(0, idx).trim();
        const value = line.slice(idx + 1).trim();
        if (!(key in process.env)) process.env[key] = value;
    }
}

loadDotEnv();

function required(name, fallback) {
    const value = process.env[name] ?? fallback;
    if (value === undefined || value === "") {
        throw new Error(`Missing required env var: ${name}`);
    }
    return value;
}

function bool(name, fallback = false) {
    const value = process.env[name];
    if (value === undefined) return fallback;
    return ["1", "true", "yes", "on"].includes(String(value).toLowerCase());
}

function int(name, fallback) {
    const value = process.env[name];
    if (value === undefined) return fallback;
    const parsed = Number.parseInt(value, 10);
    if (Number.isNaN(parsed)) {
        throw new Error(`Invalid integer for ${name}: ${value}`);
    }
    return parsed;
}

function json(name, fallback) {
    const value = process.env[name];
    if (!value) return fallback;
    try {
        return JSON.parse(value);
    } catch (error) {
        throw new Error(`Invalid JSON for ${name}: ${error.message}`);
    }
}

const config = {
    nodeEnv: process.env.NODE_ENV ?? "development",
    logLevel: process.env.LOG_LEVEL ?? "info",
    http: {
        host: process.env.HTTP_HOST ?? "0.0.0.0",
        port: int("HTTP_PORT", 8080),
    },
    ws: {
        host: process.env.WS_HOST ?? "0.0.0.0",
        port: int("WS_PORT", 7788),
    },
    dbPath: required("DB_PATH", "./data/edge.sqlite"),
    edgeId: required("EDGE_ID", "turnstilan-edge-01"),
    edgeSecret: required("EDGE_SECRET"),
    icv3: {
        baseUrl: required("ICV3_BASE_URL", "https://icv3.example.no").replace(/\/$/, ""),
        snapshotFullPath: process.env.ICV3_SNAPSHOT_FULL_PATH ?? "/internal/edge/snapshot/full",
        eventsBatchPath: process.env.ICV3_EVENTS_BATCH_PATH ?? "/internal/edge/events/batch",
        healthPath: process.env.ICV3_HEALTH_PATH ?? "/internal/edge/health",
        snapshotTimeoutMs: int("SNAPSHOT_TIMEOUT_MS", 20000),
        eventUploadTimeoutMs: int("EVENT_UPLOAD_TIMEOUT_MS", 10000),
    },
    syncIntervalMs: int("SYNC_INTERVAL_MS", 15000),
    outboxIntervalMs: int("OUTBOX_INTERVAL_MS", 5000),
    deviceDirections: json("DEVICE_DIRECTIONS", {}),
    useOpenDoorAfterAllow: bool("USE_OPENDOOR_AFTER_ALLOW", false),
    openDoorDelayMs: int("OPENDOOR_DELAY_MS", 150),
    rfidFormat: process.env.RFID_FORMAT ?? "wiegand34",
};

module.exports = { config };
