// Nearby search results have different identifiers for the logical stop and its physical platform.
// Only use the physical ID for station detail; a missing platform must never open a different stop.
export function stationPage(stop, cityId) {
    const id = stop?.physicalStId;
    if ((typeof id !== "string" && typeof id !== "number") || !/^[\w-]{1,128}$/.test(String(id))) return null;
    return { kind: "station", physicalStId: String(id), name: stop.sn || "公交站", cityId };
}

export function stationMatches(stations, keyword) {
    const query = keyword.trim().toLowerCase();
    if (!query) return [];
    return stations.filter((stop) => typeof stop?.sn === "string" && stop.sn.toLowerCase().includes(query));
}
