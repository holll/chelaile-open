import { html } from "../html.js";
import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import { useStore } from "../store.js";
import { SearchIcon } from "./Icons.js";

export function CitySheet({ open, onClose }) {
    const { cities, city, setCity, citiesLoading, citiesError, retryCities } = useStore();
    const dialog = useRef(null);
    const [keyword, setKeyword] = useState("");
    const list = useMemo(() => {
        const query = keyword.trim().toLowerCase();
        return query ? cities.filter((entry) => entry.cityName.includes(query) || entry.pinyin?.toLowerCase().includes(query)) : cities;
    }, [cities, keyword]);
    useEffect(() => {
        if (open && !dialog.current.open) dialog.current.showModal();
        if (!open && dialog.current.open) dialog.current.close();
    }, [open]);
    return html`<dialog ref=${dialog} class="city-dialog" aria-labelledby="city-dialog-title" onClose=${() => { setKeyword(""); onClose(); }}>
      <div class="sheet-head">
        <strong id="city-dialog-title">选择城市</strong>
        <form method="dialog"><button type="submit">关闭</button></form>
      </div>
      <div class="field">
        <label for="city-filter">城市名或拼音</label>
        <div class="searchbar">
          <${SearchIcon} size=${18} />
          <input id="city-filter" type="search" value=${keyword} onInput=${(event) => setKeyword(event.target.value)} autocomplete="off" autofocus />
        </div>
      </div>
      <div class="sheet-body" aria-busy=${citiesLoading}>
        ${list.map((entry) => html`<button
          type="button" key=${entry.cityId} class=${entry.hot ? "city-item hot" : "city-item"}
          onClick=${() => { setCity(entry); dialog.current.close(); }}>
          <span>${entry.cityName}</span>
          <span class="location-label">${entry.cityId === city?.cityId ? "当前城市" : entry.supportSubway ? "地铁" : ""}</span>
        </button>`)}
        <div role="status">${citiesError ? html`<div class="empty">城市列表加载失败。<button class="chip" type="button" onClick=${retryCities}>重试</button></div>`
            : citiesLoading ? html`<div class="empty">正在加载城市…</div>`
            : !list.length ? html`<div class="empty">没有找到该城市</div>` : null}</div>
      </div>
    </dialog>`;
}
