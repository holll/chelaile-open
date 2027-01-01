import { html } from "../html.js";
import { useEffect, useState } from "preact/hooks";
import { api } from "../api.js";
import { stationMatches, stationPage } from "../lib/stations.js";
import { formatDistance } from "../transit/index.js";
import { useStore } from "../store.js";

export function StationSearch() {
    const { city, geo, geoMeta, navigate } = useStore();
    const [keyword, setKeyword] = useState("");
    const [snapshot, setSnapshot] = useState(null);
    const [retry, setRetry] = useState(0);
    const ready = Boolean(city && geo && !geoMeta?.needsCity);
    const current = snapshot?.cityId === city?.cityId && snapshot?.geo === geo && snapshot?.retry === retry;
    const results = ready && current ? stationMatches(snapshot.stations, keyword) : [];
    const error = ready && current ? snapshot.error : null;
    useEffect(() => {
        if (!ready) return;
        let active = true;
        const commit = (stations, error) => {
            if (active) setSnapshot({ cityId: city.cityId, geo, retry, stations, error });
        };
        api.nearbyStations(city.cityId, geo.lat, geo.lng).then(
            (data) => commit(data.nearStations ?? [], null),
            (err) => commit([], err.message)
        );
        return () => { active = false; };
    }, [ready, city?.cityId, geo, retry]);
    return html`<section aria-label="按站名搜索附近公交站">
      <label class="search-label" for="station-keyword">附近站点名称</label>
      <div class="searchbar">
        <input type="search" id="station-keyword" value=${keyword} onInput=${(event) => setKeyword(event.target.value)} placeholder="输入站名" autocomplete="off" disabled=${!ready} />
      </div>
      <p class="location-guidance">只搜索当前位置附近的公交站，可查看经过本站的线路；不做全城地名搜索。</p>
      ${!ready ? html`<button class="action-btn" onClick=${() => navigate({ kind: "near" })}>前往附近页定位</button>` : null}
      <div role="status">${error ? html`<p class="field-error">${error} <button class="chip" onClick=${() => setRetry((n) => n + 1)}>重试</button></p>`
          : ready && !current ? "正在加载附近站点…"
          : ready && keyword.trim() && !results.length ? "附近没有找到此站。" : null}</div>
      ${results.length ? html`<div class="card">${results.map((stop, index) => {
          const page = stationPage(stop, city.cityId);
          return html`<button class="line-row" type="button" key=${page?.physicalStId ?? index} disabled=${!page} onClick=${() => navigate(page)}>
            <span class="line-badge">站</span>
            <span class="line-body"><span class="line-name">${stop.sn}</span><span class="line-sub">${page ? "查看本站线路" : "暂无站台详情"}</span></span>
            <span class="arrival">${formatDistance(stop.distance)}</span>
          </button>`;
      })}</div>` : null}
    </section>`;
}
