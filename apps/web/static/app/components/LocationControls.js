import { html } from "../html.js";
import { useStore } from "../store.js";
import { LocateIcon } from "./Icons.js";

export function LocationControls({ onChooseCity, children }) {
    const { city, geo, geoMeta, locate, locating, locationMessage } = useStore();
    return html`<section class="card location-card" aria-label="位置与城市">
      <div class="location-copy">
        <div class="location-label">公交城市 · ${city?.cityName ?? "未选择"}</div>
        <div class="location-title">${children || (geo && !geoMeta?.needsCity ? "当前页面已定位" : "查找附近公交")}</div>
        <p class="location-note" id="location-purpose">点击定位后，位置仅用于识别城市和查询附近公交，不会保存在浏览器。</p>
      </div>
      <div class="location-actions">
        <button type="button" class="action-btn primary" aria-describedby="location-purpose" disabled=${locating} onClick=${locate}>
          <${LocateIcon} size=${18} /> ${locating ? "定位中…" : geo ? "重新定位" : "使用浏览器定位"}
        </button>
        <button type="button" class="action-btn" onClick=${onChooseCity}>手动选城</button>
      </div>
      <p class="location-status" role="status" aria-atomic="true">${locationMessage}</p>
    </section>`;
}
