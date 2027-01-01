import { html } from "../html.js";
import { useEffect, useMemo, useState } from "preact/hooks";
import { StarIcon, BusIcon, BellIcon } from "../components/Icons.js";
import { ReminderSheet } from "../components/ReminderSheet.js";
import { api } from "../api.js";
import { useStore } from "../store.js";
import { useRefresh } from "../lib/refresh.js";
import { nearestIndex } from "../lib/geo.js";
import { formatClock, formatDistance, lineTitle, operationWindow } from "../transit/index.js";
export function LineView({ page }) {
    const { geo, geoMeta, isFavorite, toggleFavorite, showToast, city, reminders, refreshSeconds } = useStore();
    const [route, setRoute] = useState(null);
    const [detail, setDetail] = useState(null);
    const [error, setError] = useState(null);
    const [updatedAt, setUpdatedAt] = useState(null);
    const [autoRefresh, setAutoRefresh] = useState(true);
    const [tick, refreshNow] = useRefresh({ preference: refreshSeconds, enabled: autoRefresh });
    const [reminderStation, setReminderStation] = useState(null);
    const direction = page.direction ?? 0;
    const cityId = page.cityId || city?.cityId || "241";
    useEffect(() => {
        let alive = true;
        api
            .lineRoute(page.lineId, cityId)
            .then((data) => alive && setRoute(data))
            .catch((err) => alive && setError(err.message));
        return () => {
            alive = false;
        };
    }, [page.lineId, cityId]);
    const localPosition = cityId === city?.cityId && !geoMeta?.needsCity ? geo : null;
    const targetIndex = useMemo(() => (route && localPosition ? nearestIndex(route.stations, localPosition) : 0), [route, localPosition]);
    useEffect(() => {
        if (!route || route.stations.length === 0)
            return;
        const target = route.stations[Math.min(targetIndex, route.stations.length - 1)];
        const next = route.stations[Math.min(targetIndex + 1, route.stations.length - 1)];
        let alive = true;
        api
            .lineDetail({
            lineId: page.lineId,
            lineName: page.lineName || String(route.line.name ?? ""),
            direction,
            stationName: target.sn,
            nextStationName: next.sn,
            targetOrder: target.order,
            cityId
        })
            .then((data) => {
            if (!alive)
                return;
            setDetail(data);
            setUpdatedAt(new Date());
            setError(null);
        })
            .catch((err) => alive && setError(err.message));
        return () => {
            alive = false;
        };
    }, [route, targetIndex, page.lineId, page.lineName, cityId, direction, tick]);
    const stations = route?.stations ?? detail?.stations ?? [];
    const info = detail?.line;
    const favorite = isFavorite(page.lineId, cityId, direction);
    const busOrders = new Set((detail?.buses ?? []).map((b) => Number(b.order)).filter((n) => Number.isFinite(n)));
    const status = info ? String(info.shortDesc || info.desc || "") : "";
    const assist = info?.assistDesc ? String(info.assistDesc) : "";
    const nextOp = info?.nextOperationTimeDesc ? String(info.nextOperationTimeDesc) : "";
    const displayLineName = page.lineName || String(info?.name ?? route?.line?.name ?? "线路");
    const remindedOrders = new Set(reminders
        .filter((r) => r.cityId === cityId &&
        r.lineId === page.lineId &&
        r.direction === direction &&
        r.status === "active")
        .map((r) => r.stationOrder));
    const openReminder = (station, nextSn) => {
        setReminderStation({ sn: station.sn, order: Number(station.order), nextSn });
    };
    return (html `<div>
      <div class="card line-hero">
        <div class="h">
          <span class="badge">${page.lineName || info?.name || "?"}</span>
          <div style=${{ flex: 1 }}>
            <div class="dir">${info ? lineTitle(info) : page.startSn + " → " + page.endSn}</div>
            <div class="meta">
              ${info?.price ? info.price + " · " : ""}
              ${info ? operationWindow(info) : ""}
              ${info?.stationsNum ? " · 共 " + info.stationsNum + " 站" : ""}
            </div>
          </div>
          <button class="icon-btn" title="收藏" onClick=${() => {
        toggleFavorite({
            lineId: page.lineId,
            lineName: page.lineName || String(info?.name ?? ""),
            startSn: page.startSn || String(info?.startSn ?? ""),
            endSn: page.endSn || String(info?.endSn ?? ""),
            cityId,
            direction
        });
        showToast(favorite ? "已取消关注" : "已加入关注");
    }}>
            <${StarIcon} size=${20} filled=${favorite} />
          </button>
        </div>

        <div class="pill-row">
          <span class=${"pill " + (detail?.realData ? "live" : "")}>${detail?.realData ? "实时数据" : "预测/静态"}</span>
          ${status ? html `<span class="pill">${status}</span>` : null}
          ${assist ? html `<span class="pill live">${assist}</span>` : null}
          ${nextOp ? html `<span class="pill">${nextOp}</span>` : null}
          <button
            class="pill reminder-pill"
            onClick=${() => {
        const target = stations[targetIndex];
        if (!target)
            return;
        const nextSn = stations[Math.min(targetIndex + 1, stations.length - 1)]?.sn ?? target.sn;
        openReminder(target, nextSn);
    }}
          >
            <${BellIcon} size=${13} />
            到站提醒
          </button>
        </div>

        <div style=${{ display: "flex", justifyContent: "space-between", marginTop: 14, fontSize: 12, color: "var(--text-tertiary)" }}>
          <span>
            最近站：${stations[targetIndex]?.sn ?? "—"}
            ${stations[targetIndex]?.distanceToSp ? " · " + formatDistance(stations[targetIndex].distanceToSp) : ""}
          </span>
          <span>
            ${updatedAt ? "更新于 " + formatClock(updatedAt) : "加载中…"}
            ${autoRefresh ? " · 自动刷新" : ""}
          </span>
        </div>
      </div>

      ${error ? (html `<div class="card">
          <div class="empty">⚠️ ${error}</div>
        </div>`) : null}

      <div class="section-title">
        <span>途经站点</span>
        <span>${stations.length} 站</span>
      </div>
      <div class="station-tip">点击站点查看到站 / 下车提醒选项</div>

      <div class="card timeline">
        ${stations.map((station, index) => {
        const isTarget = index === targetIndex;
        const order = Number(station.order);
        const hasBus = busOrders.has(order);
        const passed = busOrders.size > 0 && order < Math.min(...busOrders);
        const nextSn = stations[Math.min(index + 1, stations.length - 1)]?.sn ?? station.sn;
        const reminded = remindedOrders.has(order);
        return (html `<button
              type="button"
              key=${station.sId + "-" + index}
              class=${"tl-item" + (isTarget ? " target" : "") + (passed ? " passed" : "")}
              onClick=${() => openReminder(station, nextSn)}
              aria-label=${"为 " + station.sn + " 设置提醒"}
            >
              <span class="rail" />
              <span class="dot" style=${hasBus ? { background: "var(--success)", borderColor: "var(--success)" } : undefined} />
              <span>
                <span class="sn">${station.sn}</span>
                ${station.metros && station.metros.length > 0 ? (html `<div class="metro">地铁 ${station.metros.map((m) => m.fullName ?? m.lineNo).join(" / ")}</div>`) : null}
              </span>
              <span class="ord">
                ${hasBus ? html `<${BusIcon} size=${13} />` : station.distanceToSp ? formatDistance(station.distanceToSp) : ""}
                ${reminded ? html `<span class="reminder-tag">提醒中</span>` : null}
              </span>
            </button>`);
    })}
        ${stations.length === 0 ? html `<div class="empty">暂无站点数据</div>` : null}
      </div>

      ${reminderStation && (html `<${ReminderSheet}
          key=${JSON.stringify([cityId, page.lineId, reminderStation.order, reminderStation.sn])}
          onClose=${() => setReminderStation(null)}
          lineId=${page.lineId}
          lineName=${displayLineName}
          cityId=${cityId}
          direction=${direction}
          station=${reminderStation}
        />`)}

      <div class="footer-note">
        到站时间仅供参考，实际以车辆运行为准。
        <br />
        <button style=${{ color: "var(--accent)", fontSize: 12 }} onClick=${refreshNow}>
          立即刷新
        </button>
        <span style=${{ margin: "0 8px" }}>·</span>
        <button style=${{ color: "var(--accent)", fontSize: 12 }} onClick=${() => setAutoRefresh((v) => !v)}>
          ${autoRefresh ? "关闭自动刷新" : "开启自动刷新"}
        </button>
      </div>
    </div>`);
}
