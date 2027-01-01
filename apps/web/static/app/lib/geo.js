import { stationToWgs } from "../transit/index.js";

export function validPosition({ lat, lng }) {
    return Number.isFinite(lat) && Math.abs(lat) <= 90 && Number.isFinite(lng) && Math.abs(lng) <= 180;
}

export async function browserPosition({ secure = window.isSecureContext, geolocation = navigator.geolocation } = {}) {
    if (!secure) throw new Error("定位需要 HTTPS 或本机 localhost；你也可以手动选择城市。");
    if (!geolocation) throw new Error("此浏览器不支持定位，请手动选择城市。");
    return new Promise((resolve, reject) => {
        geolocation.getCurrentPosition(({ coords }) => {
            const point = { lat: coords.latitude, lng: coords.longitude };
            if (validPosition(point)) resolve(point);
            else reject(new Error("浏览器返回了无效坐标，请重新定位或手动选城。"));
        }, ({ code }) => {
            const messages = {
                1: "定位权限未开启。请在浏览器站点设置中允许定位，或手动选择城市。",
                2: "暂时无法获取位置。请检查设备定位服务，或手动选择城市。",
                3: "定位超时，请重试或手动选择城市。"
            };
            reject(new Error(messages[code] ?? "定位失败，请手动选择城市。"));
        }, { timeout: 8000, maximumAge: 60_000, enableHighAccuracy: false });
    });
}

export function haversine(a, b) {
    const R = 6371000;
    const toRad = (d) => (d * Math.PI) / 180;
    const dLat = toRad(b.lat - a.lat);
    const dLng = toRad(b.lng - a.lng);
    const lat1 = toRad(a.lat);
    const lat2 = toRad(b.lat);
    const h = Math.sin(dLat / 2) ** 2 + Math.cos(lat1) * Math.cos(lat2) * Math.sin(dLng / 2) ** 2;
    return 2 * R * Math.asin(Math.sqrt(h));
}
/**
 * 在站序里找到离用户最近的一站，返回其下标。
 *
 * 注意坐标系：lineRoute 返回的是 BD-09，用户坐标是 WGS-84，
 * 直接比较会偏几百米，所以先用 stationToWgs 统一（有 wgsLat 时优先）。
 */
export function nearestIndex(stations, geo) {
    let best = 0;
    let bestDist = Infinity;
    stations.forEach((s, i) => {
        if (!s.lat || !s.lng)
            return;
        const d = haversine(geo, stationToWgs(s));
        if (d < bestDist) {
            bestDist = d;
            best = i;
        }
    });
    return best;
}
