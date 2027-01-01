import { html } from "./html.js";
import { StoreProvider, parseHash, useStore } from "./store.js";
import { NearbyView } from "./views/NearbyView.js";
import { SearchView } from "./views/SearchView.js";
import { LineView } from "./views/LineView.js";
import { StationView } from "./views/StationView.js";
import { FavoritesView } from "./views/FavoritesView.js";
import { SettingsView } from "./views/SettingsView.js";
import { CitySheet } from "./components/CitySheet.js";
import { BackIcon, BellIcon, BusIcon, GearIcon, SearchIcon, StarIcon } from "./components/Icons.js";
import { useState } from "preact/hooks";
function Shell({ account, onLogout, logoutBusy, logoutError, onSessionChange }) {
    const { page, navigate, back, city, toast, reminderAlert, dismissReminderAlert } = useStore();
    const [sheet, setSheet] = useState(false);
    const isDetail = page.kind === "line" || page.kind === "station";
    const tab = isDetail ? "" : page.kind;
    return (html `<div class="app">
      <header class="topbar">
        ${isDetail ? (html `<button class="icon-btn" onClick=${back} aria-label="返回">
            <${BackIcon} />
          </button>`) : null}
        <h1>
          ${page.kind === "line"
        ? page.lineName || "线路详情"
        : page.kind === "station"
            ? "站点详情"
            : page.kind === "search"
                ? "搜索"
                : page.kind === "fav"
                    ? "我的关注"
                    : page.kind === "settings"
                        ? "设置"
                        : "车来了 · 开放版"}
        </h1>
        ${!isDetail ? (html `<button class="city-btn" onClick=${() => setSheet(true)}>
            ${city?.cityName ?? "选择城市"} ▾
          </button>`) : null}
      </header>

      <main class="content">
        ${page.kind === "near" ? html `<${NearbyView} onChooseCity=${() => setSheet(true)} />` : null}
        ${page.kind === "search" ? html `<${SearchView} />` : null}
        ${page.kind === "line" ? html `<${LineView} key=${page.cityId + ":" + page.lineId + ":" + (page.direction ?? 0)} page=${page} />` : null}
        ${page.kind === "station" ? html `<${StationView} page=${page} />` : null}
        ${page.kind === "fav" ? html `<${FavoritesView} />` : null}
        ${page.kind === "settings" ? html`<${SettingsView} onChooseCity=${() => setSheet(true)} account=${account}
          onLogout=${onLogout} logoutBusy=${logoutBusy} logoutError=${logoutError} onSessionChange=${onSessionChange} />` : null}
      </main>

      <nav class="tabbar">
        <button class=${tab === "near" ? "active" : ""} onClick=${() => navigate({ kind: "near" })}>
          <span class="glyph"><${BusIcon} /></span>
          附近
        </button>
        <button class=${tab === "search" ? "active" : ""} onClick=${() => navigate({ kind: "search" })}>
          <span class="glyph"><${SearchIcon} /></span>
          搜索
        </button>
        <button class=${tab === "fav" ? "active" : ""} onClick=${() => navigate({ kind: "fav" })}>
          <span class="glyph"><${StarIcon} filled=${tab === "fav"} /></span>
          关注
        </button>
        <button class=${tab === "settings" ? "active" : ""} onClick=${() => navigate({ kind: "settings" })}>
          <span class="glyph"><${GearIcon} /></span>
          设置
        </button>
      </nav>

      <${CitySheet} open=${sheet} onClose=${() => setSheet(false)} />
      ${reminderAlert ? (html `<div class="reminder-banner" role="alert">
          <span class="reminder-banner-icon">
            <${BellIcon} size=${18} />
          </span>
          <div class="reminder-banner-body">
            <div class="t">${reminderAlert.title}</div>
            ${reminderAlert.body ? html `<div class="d">${reminderAlert.body}</div>` : null}
          </div>
          <div class="reminder-banner-actions">
            <button
              class="banner-open"
              onClick=${() => {
        const url = reminderAlert.url;
        dismissReminderAlert();
        if (url) {
            try {
                const parsed = new URL(url, location.origin);
                const target = parsed.hash.startsWith("#/line/") ? parseHash(parsed.hash) : null;
                if (target)
                    navigate(target);
            }
            catch {
                // ignore malformed url
            }
        }
    }}
            >
              查看
            </button>
            <button class="banner-close" aria-label="关闭提醒" onClick=${dismissReminderAlert}>
              ✕
            </button>
          </div>
        </div>`) : null}
      <div role="status">${toast ? html `<div class="toast">${toast}</div>` : null}</div>
    </div>`);
}
export default function App(props) {
    return (html `<${StoreProvider} key=${props.account.id}>
      <${Shell} ...${props} />
    </>`);
}
