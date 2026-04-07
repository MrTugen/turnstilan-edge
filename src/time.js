function isNightLocked(accessRule, eventDate) {
    if (!accessRule) return false;
    const hour = eventDate.getHours();
    return hour >= 23 || hour < 8;
}

function nowSql() {
    return new Date().toISOString();
}

function parseEventTime(value) {
    if (!value) return new Date();
    const isoLike = String(value).replace(" ", "T");
    const parsed = new Date(isoLike);
    if (Number.isNaN(parsed.getTime())) return new Date();
    return parsed;
}

module.exports = {
    isNightLocked,
    nowSql,
    parseEventTime,
};
