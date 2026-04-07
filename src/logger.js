const levels = ["debug", "info", "warn", "error"];

function createLogger(level = "info") {
    const minIndex = Math.max(0, levels.indexOf(level));

    function write(targetLevel, message, meta) {
        const idx = levels.indexOf(targetLevel);
        if (idx < minIndex) return;
        const payload = {
            ts: new Date().toISOString(),
            level: targetLevel,
            msg: message,
            ...(meta ? { meta } : {}),
        };
        const line = JSON.stringify(payload);
        if (targetLevel === "error") console.error(line);
        else if (targetLevel === "warn") console.warn(line);
        else console.log(line);
    }

    return {
        debug: (message, meta) => write("debug", message, meta),
        info: (message, meta) => write("info", message, meta),
        warn: (message, meta) => write("warn", message, meta),
        error: (message, meta) => write("error", message, meta),
    };
}

module.exports = { createLogger };
