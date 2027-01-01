import { html } from "../html.js";
import { useStore } from "../store.js";
export function FavoritesView() {
    const { favorites, navigate, toggleFavorite, showToast, city } = useStore();
    return (html `<div>
      <div class="section-title">
        <span>我的关注</span>
        <span>${favorites.length} 条线路</span>
      </div>

      ${favorites.length === 0 ? (html `<div class="card">
          <div class="empty">
            <div class="big">☆</div>
            还没有关注的线路
            <div style=${{ marginTop: 8, fontSize: 12 }}>在线路详情页点右上角星标即可加入关注。</div>
          </div>
        </div>`) : (html `<div class="card">
          ${favorites.map((f) => (html `<div key=${f.cityId + ":" + f.lineId + ":" + (f.direction ?? 0)} class="line-row" style=${{ cursor: "default" }}>
              <button
                class="line-badge"
                onClick=${() => navigate({ kind: "line", lineId: f.lineId, direction: f.direction, lineName: f.lineName, startSn: f.startSn, endSn: f.endSn, cityId: f.cityId })}
              >
                ${f.lineName}
              </button>
              <button
                class="line-body"
                style=${{ textAlign: "left" }}
                onClick=${() => navigate({ kind: "line", lineId: f.lineId, direction: f.direction, lineName: f.lineName, startSn: f.startSn, endSn: f.endSn, cityId: f.cityId })}
              >
                <span class="line-name">
                  ${f.startSn} → ${f.endSn}
                </span>
                <span class="line-sub">
                  ${f.cityId === city?.cityId ? "当前城市" : "城市 " + f.cityId} · 关注于${" "}
                  ${new Date(f.addedAt).toLocaleDateString("zh-CN")}
                </span>
              </button>
              <button
                class="arrival"
                onClick=${() => {
        toggleFavorite(f);
        showToast("已取消关注 " + f.lineName);
    }}
              >
                <span class="secondary">移除</span>
              </button>
            </div>`))}
        </div>`)}

      <div class="footer-note">
        关注列表保存在浏览器本地（localStorage），不会上传到任何服务器。
      </div>
    </div>`);
}
