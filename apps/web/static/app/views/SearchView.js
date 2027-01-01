import { html } from "../html.js";
import { useEffect, useRef, useState } from "preact/hooks";
import { api } from "../api.js";
import { StationSearch } from "./StationSearch.js";
import { directionOf } from "../lib/directions.js";
import { SearchIcon } from "../components/Icons.js";
import { useStore } from "../store.js";
export function SearchView() {
    const [mode, setMode] = useState("lines");
    return html`<div>
      <div class="chip-row" aria-label="搜索类型">
        <button type="button" class=${"chip " + (mode === "lines" ? "active" : "")} aria-pressed=${mode === "lines"} onClick=${() => setMode("lines")}>线路</button>
        <button type="button" class=${"chip " + (mode === "stations" ? "active" : "")} aria-pressed=${mode === "stations"} onClick=${() => setMode("stations")}>附近公交站</button>
      </div>
      ${mode === "lines" ? html`<${LineSearch} />` : html`<${StationSearch} />`}
    </div>`;
}

function LineSearch() {
    const { city, navigate, favorites, lastSearch, setLastSearch } = useStore();
    const [keyword, setKeyword] = useState(lastSearch);
    const [results, setResults] = useState([]);
    const [loading, setLoading] = useState(false);
    const [error, setError] = useState(null);
    const inputRef = useRef(null);
    useEffect(() => {
        inputRef.current?.focus();
    }, []);
    useEffect(() => {
        const kw = keyword.trim();
        if (!city || !kw) {
            setResults([]);
            setError(null);
            setLoading(false);
            return;
        }
        let alive = true;
        setLoading(true);
        const timer = window.setTimeout(() => {
            api
                .searchLines(city.cityId, kw, 40)
                .then((rows) => alive && (setResults(rows), setError(null)))
                .catch((err) => alive && setError(err.message))
                .finally(() => alive && setLoading(false));
        }, 220);
        return () => {
            alive = false;
            window.clearTimeout(timer);
        };
    }, [keyword, city?.cityId]);
    const hotKeywords = ["1 路", "2 路", "5 路", "10 路", "38 路", "快线", "夜班", "机场"];
    return (html `<div>
      <div class="searchbar">
        <span style=${{ color: "var(--text-tertiary)", display: "inline-flex" }}><${SearchIcon} size=${18} /></span>
        <input
          ref=${inputRef}
          type="search" maxlength="80" aria-label="线路名称或线路号"
          value=${keyword}
          onInput=${(e) => {
        setKeyword(e.target.value);
        setLastSearch(e.target.value);
    }}
          placeholder=${"在 " + (city?.cityName ?? "全部城市") + " 搜索线路"}
          enterKeyHint="search"
        />
        ${keyword ? (html `<button
            onClick=${() => {
        setKeyword("");
        setLastSearch("");
    }}
            aria-label="清空搜索" style=${{ color: "var(--text-tertiary)" }}
          >
            ✕
          </button>`) : null}
      </div>

      ${!keyword ? (html `
          <div class="section-title">热门搜索</div>
          <div class="chip-row">
            ${hotKeywords.map((k) => (html `<button
                key=${k}
                class="chip"
                onClick=${() => {
        setKeyword(k);
        setLastSearch(k);
    }}
              >
                ${k}
              </button>`))}
          </div>
          ${favorites.length > 0 ? (html `
              <div class="section-title">我的关注</div>
              <div class="card">
                ${favorites.slice(0, 5).map((f) => (html `<button
                    key=${f.lineId}
                    class="line-row"
                    onClick=${() => navigate({ kind: "line", lineId: f.lineId, direction: f.direction, lineName: f.lineName, startSn: f.startSn, endSn: f.endSn, cityId: f.cityId })}
                  >
                    <span class="line-badge">${f.lineName}</span>
                    <span class="line-body">
                      <span class="line-name">
                        ${f.startSn} → ${f.endSn}
                      </span>
                    </span>
                    <span class="chevron" aria-hidden="true">›</span>
                  </button>`))}
              </div>
            `) : null}
        `) : null}

      ${loading ? html `<div class="skeleton" style=${{ marginTop: 12 }} />` : null}
      ${error ? html `<div class="empty">${error}</div>` : null}

      ${results.length > 0 ? (html `<div class="card" style=${{ marginTop: 12 }}>
          ${results.map((line) => (html `<button
              key=${line.lineId}
              class="line-row"
              onClick=${() => navigate({
        kind: "line",
        lineId: line.lineId,
        direction: directionOf(line),
        lineName: line.lineName,
        startSn: line.startStopName,
        endSn: line.endStopName,
        cityId: city?.cityId ?? ""
    })}
            >
              <span class="line-badge">${line.lineName}</span>
              <span class="line-body">
                <span class="line-name">
                  ${line.startStopName} → ${line.endStopName}
                </span>
                <span class="line-sub">
                  ${line.firstTime ?? ""}
                  ${line.firstTime ? "–" : ""}
                  ${line.lastTime ?? ""}
                </span>
              </span>
              <span class="chevron" aria-hidden="true">›</span>
            </button>`))}
        </div>`) : null}

      ${!loading && keyword && results.length === 0 && !error ? (html `<div class="empty">
          <div class="big"><${SearchIcon} size=${40} /></div>
          没有找到「${keyword}」相关线路
        </div>`) : null}
    </div>`);
}
