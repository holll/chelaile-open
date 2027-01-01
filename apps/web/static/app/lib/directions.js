// Match only pairs that can safely be displayed as the same route.
export function groupDirections(lines) {
    const byName = new Map();
    const groups = [];
    for (const row of lines) {
        const line = row?.line;
        if (!line) continue;
        const name = String(line.name ?? "").trim();
        const number = String(line.lineNo ?? "").trim();
        const label = name || number;
        const key = JSON.stringify([label || line.lineId, number || name]);
        const buckets = byName.get(key) ?? [];
        const bucket = label && buckets.find((entries) => {
            const other = entries[0].line;
            const dir = directionOf(line, null);
            const reverseDir = directionOf(other, null);
            if (entries.length !== 1 || dir === null || reverseDir === null || dir === reverseDir) return false;
            const from = line.startSn?.trim(), to = line.endSn?.trim();
            const reverseFrom = other.startSn?.trim(), reverseTo = other.endSn?.trim();
            return !(from && to && reverseFrom && reverseTo) || (from === reverseTo && to === reverseFrom);
        });
        if (bucket) bucket.push(row);
        else {
            const entries = [row];
            buckets.push(entries);
            groups.push(entries);
            byName.set(key, buckets);
        }
    }
    return groups;
}

export function closestDirection(rows) {
    let best = rows[0], distance = Infinity;
    for (const row of rows) {
        const value = Number(row.targetStation?.distanceToSp);
        if (value > 0 && value < distance) {
            best = row;
            distance = value;
        }
    }
    return best;
}

export function directionOf(line, fallback = 0) {
    const value = line?.direction;
    if ((typeof value !== "number" && typeof value !== "string") || String(value).trim() === "") return fallback;
    const direction = Number(value);
    return Number.isInteger(direction) && direction >= 0 && direction <= 20 ? direction : fallback;
}
