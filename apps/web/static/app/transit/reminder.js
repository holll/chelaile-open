/**
 * 根据线路实时详情里的车辆列表判断是否触发提醒。
 *
 * 与 Android 端一致：只看尚未越过目标站（order ≤ stationOrder）的车辆，
 * 取离目标站最近的一辆（order 最大），剩余站数 ≤ advance 时触发。
 * 这样提前 1 站时，车辆还有 1 站或已到目标站都会提醒。
 */
export function evaluateReminder(buses, rule) {
    if (!Number.isFinite(rule.stationOrder) || rule.stationOrder <= 0)
        return { fire: false };
    const advanceRaw = Number(rule.advance);
    const advance = Number.isFinite(advanceRaw) ? Math.max(0, Math.trunc(advanceRaw)) : 0;
    let closest;
    for (const bus of buses) {
        const order = typeof bus.order === "number" ? bus.order : Number(bus.order);
        if (!Number.isFinite(order) || order <= 0 || order > rule.stationOrder)
            continue;
        if (!closest || order > Number(closest.order))
            closest = bus;
    }
    if (!closest)
        return { fire: false };
    const left = rule.stationOrder - Number(closest.order);
    if (left > advance)
        return { fire: false };
    const rawToSc = Number(closest.distanceToSc);
    const rawDistance = Number(closest.distance);
    const distanceMeters = Number.isFinite(rawToSc) && rawToSc > 0
        ? rawToSc
        : Number.isFinite(rawDistance) && rawDistance >= 0
            ? rawDistance
            : undefined;
    const alight = rule.kind === "alight";
    const lineName = rule.lineName || "线路";
    const title = lineName + (alight ? " 下车提醒" : " 到站提醒");
    let body;
    if (left <= 0) {
        body = alight
            ? `即将到达「${rule.stationName}」，请准备下车`
            : `车辆即将到站「${rule.stationName}」，请准备上车`;
    }
    else {
        body =
            `还有 ${left} 站到「${rule.stationName}」` +
                (alight ? "，请准备下车" : "") +
                (distanceMeters !== undefined ? `，约 ${Math.round(distanceMeters)} 米` : "");
    }
    return { fire: true, left, distanceMeters, title, body };
}
