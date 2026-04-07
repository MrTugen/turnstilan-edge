function normalizeRfid(value) {
    if (value === null || value === undefined) return null;
    const normalized = String(value)
        .trim()
        .toLowerCase()
        .replace(/[^0-9a-f]/g, "");
    return normalized || null;
}

function displayRfid(value) {
    const normalized = normalizeRfid(value);
    if (!normalized) return null;
    return normalized.match(/.{1,2}/g)?.join(":") ?? normalized;
}

module.exports = {
    normalizeRfid,
    displayRfid,
};
