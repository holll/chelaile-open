import { html } from "../html.js";
import { useEffect, useState } from "preact/hooks";
import { api } from "../api.js";
import { useStore } from "../store.js";
import { LineRow } from "../components/LineRow.js";
import { LocationControls } from "../components/LocationControls.js";
import { closestDirection, directionOf, groupDirections } from "../lib/directions.js";
import { stationPage } from "../lib/stations.js";
import { useRefresh } from "../lib/refresh.js";
import { formatDistance } from "../transit/index.js";
export function NearbyView({ onChooseCity }) {
    const { city, citiesLoading, citiesError, retryCities, geo, geoMeta, navigate, refreshTick, refreshSeconds } = useStore();
    const ready = Boolean(city && geo && !geoMeta?.needsCity);
    const [lines, setLines] = useState(null);
    const [stations, setStations] = useState(null);
    const [mode, setMode] = useState("lines");
    const [directionDisplay, setDirectionDisplay] = useState("all");
    const [loadedFor, setLoadedFor] = useState(null);
    const [loading, setLoading] = useState(true);
    const [error, setError] = useState(null);
    const [tick, refreshNow] = useRefresh({ preference: refreshSeconds, minimum: 20, enabled: ready });
    useEffect(() => {
        if (!ready) {
            setLines(null);
            setStations(null);
            setError(null);
            setLoading(false);
            return;
        }
        let alive = true;
        setLoading(true);
        Promise.all([api.nearbyLines(city.cityId, geo.lat, geo.lng), api.nearbyStations(city.cityId, geo.lat, geo.lng)])
            .then(([nearLines, nearStations]) => {
            if (!alive)
                return;
            setLoadedFor({ cityId: city.cityId, geo });
            setLines(nearLines);
            setStations(nearStations);
            setError(null);
        })
            .catch((err) => alive && setError(err.message))
            .finally(() => alive && setLoading(false));
        return () => {
            alive = false;
        };
    }, [city?.cityId, geo, ready, refreshTick, tick]);
    const samePosition = ready && loadedFor?.cityId === city.cityId && loadedFor.geo === geo;
    const groups = samePosition ? (lines?.nearLines ?? []).filter((group) => group.lines?.length > 0) : [];
    const stops = samePosition ? (stations?.nearStations ?? []) : [];
    const renderLine = (near, index, showBadge = true) => html`<${LineRow}
        key=${String(near.line.lineId) + ":" + directionOf(near.line) + ":" + index} near=${near} showStop=${false} showBadge=${showBadge}
        onClick=${() => navigate({ kind: "line", lineId: String(near.line.lineId), direction: directionOf(near.line),
            lineName: near.line.name, startSn: near.line.startSn ?? "", endSn: near.line.endSn ?? "", cityId: city.cityId })} />`;
    const renderGroup = (rows) => {
        const valid = rows.filter((row) => row?.line?.lineId);
        if (directionDisplay === "all") return valid.map((row, index) => renderLine(row, index));
        return groupDirections(valid).map((dirs, index) => directionDisplay === "nearest"
            ? renderLine(closestDirection(dirs), index)
            : dirs.length === 1 ? renderLine(dirs[0], index) : html`<div class="merged-directions" key=${index}>
                <div class="stop-head"><span class="name">${dirs[0].line.name}</span><span class="dist">双方向</span></div>
                ${dirs.map((row, i) => renderLine(row, i, false))}
              </div>`);
    };
    return (html `<div>
      <${LocationControls} onChooseCity=${onChooseCity}>${ready ? (stops[0]?.sn ?? groups[0]?.lines?.[0]?.targetStation?.sn ?? "附近公交") : null}</>
      ${city && !ready ? html`<p class="location-guidance">不想授权定位？手动选城后仍可搜索线路；如已知坐标，可在设置中填写。</p>` : null}

      ${!city && citiesError ? (html `<div class="card">
          <div class="empty">
            <div class="big">⚠️</div>
            城市列表加载失败：${citiesError}
            <div style=${{ marginTop: 12 }}>
              <button class="chip" onClick=${retryCities}>重试</button>
            </div>
          </div>
        </div>`) : null}

      ${!city && !citiesError && citiesLoading ? (html `
          <div class="skeleton" />
          <div class="skeleton" />
        `) : null}

      ${!city && !citiesError && !citiesLoading ? (html `<div class="card">
          <div class="empty">
            <div class="big">🏙️</div>
            请先在右上角选择城市
          </div>
        </div>`) : null}

      ${ready ? (html `<div class="chip-row">
        <button class=${"chip " + (mode === "lines" ? "active" : "")} onClick=${() => setMode("lines")}>
          附近线路 ${mode === "lines" ? "·" + groups.reduce((n, g) => n + g.lines.length, 0) : ""}
        </button>
        <button class=${"chip " + (mode === "stops" ? "active" : "")} onClick=${() => setMode("stops")}>
          附近站点 ${mode === "stops" ? "·" + stops.length : ""}
        </button>
      </div>`) : null}

      ${ready && mode === "lines" && groups.length ? html`<div class="direction-control">
        <label for="direction-display">附近线路方向</label>
        <select id="direction-display" value=${directionDisplay} onChange=${(event) => setDirectionDisplay(event.target.value)}>
          <option value="all">全部方向</option><option value="nearest">每条线路显示最近方向</option><option value="merged">合并双方向</option>
        </select>
      </div>` : null}

      ${ready && error ? (html `<div class="card">
          <div class="empty" role="status">
            ${error}
            <div style=${{ marginTop: 12 }}><button class="chip" onClick=${refreshNow}>重试附近查询</button></div>
          </div>
        </div>`) : null}

      ${ready && loading && !samePosition ? (html `
          <div class="skeleton" />
          <div class="skeleton" />
          <div class="skeleton" />
        `) : null}

      ${mode === "lines"
        ? groups.map((group, gi) => (html `<div class="card stop-group" key=${gi}>
              <div class="stop-head">
                <span class="name">${group.lines[0]?.targetStation?.sn ?? "附近站点"}</span>
                <span class="dist">${formatDistance(group.distance)}</span>
              </div>
              ${renderGroup(group.lines)}
            </div>`))
        : stops.map((stop) => {
            const page = stationPage(stop, city.cityId);
            return html`<div class="card" key=${stop.sId}>
              <button class="line-row" disabled=${!page} onClick=${() => navigate(page)}>
                <span class="line-badge" style=${{ background: "var(--bg-sunken)", color: "var(--text-secondary)" }}>站</span>
                <span class="line-body">
                  <span class="line-name">${stop.sn}</span>
                  <span class="line-sub">${page ? "查看本站线路" : "暂无站台详情"}</span>
                </span>
                <span class="arrival">
                  <span class="primary idle">${formatDistance(stop.distance)}</span>
                </span>
              </button>
             </div>`;
        })}

      ${ready && !loading && !error && (mode === "lines" ? groups.length === 0 : stops.length === 0) ? (html `<div class="card">
          <div class="empty">附近没有找到${mode === "lines" ? "公交线路" : "公交站点"}。试试重新定位或在设置中填写坐标。</div>
        </div>`) : null}

      <div class="footer-note">
        ${ready ? html`<button class="link-btn" type="button" onClick=${refreshNow}>刷新附近公交</button><br />` : null}
        数据来源：公交数据网关
        <br />
        本应用与「车来了」官方无关，仅供学习研究
      </div>
    </div>`);
}
