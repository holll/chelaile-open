import { html } from "../html.js";
import { useEffect, useState } from "preact/hooks";
import { useStore } from "../store.js";
import { reminderWriteKey } from "../lib/serverReminderList.js";
import { LocationControls } from "../components/LocationControls.js";
import { AccountSettings } from "../components/AccountSettings.js";
import { refreshChoices } from "../lib/refresh.js";
import { validPosition } from "../lib/geo.js";
import { enablePushAndTest, getPushEnvironment, hasInstallPrompt, promptInstall, reminderRuleText, reminderStatusText } from "../push.js";
function formatTime(ts) {
    const d = new Date(ts);
    const pad = (n) => String(n).padStart(2, "0");
    return `${d.getMonth() + 1}/${d.getDate()} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}
export function SettingsView({ onChooseCity, account, onLogout, logoutBusy, logoutError, onSessionChange }) {
    const { city, geo, pushConfigured, setGeo, showToast, favorites, reminders, cancelReminder, refreshReminders, keepAwake, setKeepAwake, refreshSeconds, setRefreshSeconds } = useStore();
    const [lat, setLat] = useState(geo ? String(geo.lat) : "");
    const [lng, setLng] = useState(geo ? String(geo.lng) : "");
    const [coordinateError, setCoordinateError] = useState("");
    const [canceling, setCanceling] = useState([]);
    const [testing, setTesting] = useState(false);
    const [, setRevision] = useState(0);
    const [, setInstallTick] = useState(0);
    // 定位/手动应用后同步输入框；切换城市后清空不再适用的坐标。
    useEffect(() => {
        setLat(geo ? String(geo.lat) : "");
        setLng(geo ? String(geo.lng) : "");
        setCoordinateError("");
    }, [geo, city?.cityId]);
    // 浏览器支持 beforeinstallprompt 时捕获安装事件
    useEffect(() => {
        const bump = () => setInstallTick((n) => n + 1);
        window.addEventListener("chelaile:installprompt", bump);
        return () => window.removeEventListener("chelaile:installprompt", bump);
    }, []);
    // 进入设置页时刷新一次服务端提醒列表
    useEffect(() => {
        void refreshReminders();
    }, [refreshReminders]);
    const env = getPushEnvironment();
    const hasPrompt = hasInstallPrompt();
    const activeCount = reminders.filter((r) => r.status === "active").length;
    const onTestPush = async () => {
        setTesting(true);
        try {
            const res = await enablePushAndTest();
            showToast(res.message);
        }
        finally {
            setTesting(false);
            setRevision((n) => n + 1);
        }
    };
    const onInstall = async () => {
        const outcome = await promptInstall();
        if (outcome === "accepted")
            showToast("已添加到主屏幕，请从主屏幕图标打开");
        else if (outcome === "dismissed")
            showToast("已取消添加到主屏幕");
        else
            showToast("请用浏览器菜单选择“添加到主屏幕”");
        setInstallTick((n) => n + 1);
    };
    const onCancelReminder = async (record) => {
        const key = reminderWriteKey(record);
        setCanceling((keys) => [...keys, key]);
        try {
            const ok = await cancelReminder(record);
            if (ok)
                showToast(record.status === "active" ? "已取消提醒" : "已删除提醒");
        }
        catch (err) {
            showToast(err instanceof Error ? err.message : "取消提醒失败");
        }
        finally {
            setCanceling((keys) => keys.filter((k) => k !== key));
        }
    };
    let pushTitle;
    let pushDesc;
    if (!pushConfigured) {
        pushTitle = "后台推送未启用";
        pushDesc = "配置后台提醒服务后才可使用系统推送。";
    }
    else if (env.supported) {
        if (env.permission === "granted") {
            pushTitle = "系统推送已就绪";
            pushDesc = "已授权通知，应用退到后台后由服务端检查并通过系统通知提醒你";
        }
        else if (env.permission === "denied") {
            pushTitle = "通知权限已被拒绝";
            pushDesc = "请到浏览器或系统设置中重新允许通知，再回来开启推送";
        }
        else {
            pushTitle = "系统推送可用";
            pushDesc = "点击下方按钮授权通知，并发送一条测试通知确认能收到";
        }
    }
    else if (env.isIOS && !env.isStandalone) {
        pushTitle = "iOS 需先添加到主屏幕";
        pushDesc = "在 Safari 点「分享」→「添加到主屏幕」，再从主屏幕图标打开本页（需 iOS 16.4 及以上）";
    }
    else {
        pushTitle = "系统推送不可用";
        pushDesc = env.reason ?? "当前浏览器不支持后台推送";
    }
    return html`<div>
      <${AccountSettings} account=${account} onLogout=${onLogout} logoutBusy=${logoutBusy} logoutError=${logoutError} onSessionChange=${onSessionChange} />
      <div class="section-title">通用</div>
      <${LocationControls} onChooseCity=${onChooseCity} />

      <div class="card field">
        <label for="auto-refresh">页面自动刷新</label>
        <select id="auto-refresh" value=${refreshSeconds} onChange=${(event) => setRefreshSeconds(Number(event.target.value))}>
          ${refreshChoices.map((item) => html`<option key=${item.seconds} value=${item.seconds}>${item.label}</option>`)}
        </select>
        <p class="field-note">用于附近、线路与站点页；不改变到站提醒的检查频率。</p>
      </div>

      <div class="section-title">到站提醒与推送</div>
      <div class="card">
        <div class="push-status">
          <div class="t">${pushTitle}</div>
          <div class="d">${pushDesc}</div>
          ${pushConfigured && env.isIOS && !env.isStandalone ? (html `<div class="d">提示：添加到主屏幕后，从图标打开并返回这里授权通知。</div>`) : null}
        </div>
        <div class="settings-actions">
          ${pushConfigured && env.supported ? (html `<button class="action-btn primary" disabled=${testing} onClick=${() => void onTestPush()}>
              ${testing ? "正在申请并发送…" : env.permission === "granted" ? "发送测试通知" : "开启推送并发送测试通知"}
            </button>`) : null}
          ${!env.isStandalone ? (hasPrompt ? (html `<button class="action-btn" onClick=${() => void onInstall()}>
                添加到主屏幕
              </button>`) : (html `<div class="install-hint">
                ${env.isIOS
        ? "安装方法：Safari 底部「分享」→「添加到主屏幕」，再从主屏幕图标打开。"
        : "安装方法：浏览器菜单 →「添加到主屏幕」或「安装应用」。"}
              </div>`)) : (html `<div class="install-hint ok">已从主屏幕运行</div>`)}
        </div>
        <div class="switch-row">
          <div>
            <div class="t">保持屏幕常亮</div>
            <div class="d">仅在前台生效，用于本地提醒更稳定；后台提醒请依赖系统推送</div>
          </div>
          <button
            class=${"switch " + (keepAwake ? "on" : "")}
            onClick=${() => setKeepAwake(!keepAwake)}
            aria-label="保持屏幕常亮"
          />
        </div>
      </div>

      <div class="section-title">我的提醒${activeCount > 0 ? `（${activeCount} 条进行中）` : ""}</div>
      <div class="card">
        ${reminders.length === 0 ? (html `<div class="reminder-empty">还没有提醒。进入线路详情，点击站点可设置到站或下车提醒。</div>`) : (html `<div class="reminder-list">
            ${reminders.map((r) => {
        const active = r.status === "active";
        const pending = canceling.includes(reminderWriteKey(r));
        return (html `<div class="reminder-manage" key=${r.id}>
                  <div class="reminder-main">
                    <div class="reminder-title">
                      <span class="line-name">${r.lineName}</span>
                      <span class=${"reminder-badge " + r.status}>${reminderStatusText(r.status)}</span>
                      <span class="reminder-mode">${r.mode === "push" ? "服务端推送" : "本地检查"}</span>
                    </div>
                    <div class="reminder-rule">
                      ${r.stationName} · ${reminderRuleText(r)}
                    </div>
                    <div class="reminder-meta">
                      有效期至 ${formatTime(r.expiresAt)}
                      ${r.lastCheckedAt ? ` · 上次检查 ${formatTime(r.lastCheckedAt)}` : ""}
                      ${r.mode === "local" && active ? " · 仅应用前台" : ""}
                    </div>
                    ${r.lastError && (r.status === "error" || r.mode === "local") ? (html `<div class="reminder-reason">${r.lastError}</div>`) : null}
                  </div>
                  <button
                    class="reminder-action"
                    disabled=${pending}
                    onClick=${() => void onCancelReminder(r)}
                  >
                    ${pending ? "处理中" : active ? "取消" : "删除"}
                  </button>
                </div>`);
    })}
          </div>`)}
      </div>

      <div class="section-title">手动坐标</div>
      <form class="card" novalidate onSubmit=${(event) => {
          event.preventDefault();
          const point = { lat: lat.trim() ? Number(lat) : NaN, lng: lng.trim() ? Number(lng) : NaN };
          if (!validPosition(point)) {
              setCoordinateError("请输入有效坐标：纬度 −90 至 90，经度 −180 至 180。");
          } else if (!setGeo(point)) {
              setCoordinateError("请先手动选择城市。");
          } else {
              setCoordinateError("");
              showToast("已应用坐标，仅本页面有效");
          }
      }}>
        <p class="field field-note" id="manual-location-hint">使用 WGS‑84 坐标查询当前城市的附近公交。刷新网页后需要重新定位或填写。</p>
        <div class="field">
          <label for="manual-latitude">纬度</label>
          <input id="manual-latitude" value=${lat} onInput=${(e) => setLat(e.target.value)} inputmode="decimal" autocomplete="off" aria-describedby="manual-location-hint" required />
        </div>
        <div class="field">
          <label for="manual-longitude">经度</label>
          <input id="manual-longitude" value=${lng} onInput=${(e) => setLng(e.target.value)} inputmode="decimal" autocomplete="off" aria-describedby="manual-location-hint" required />
        </div>
        <div class="field">
          <p class="field-error" role="status">${coordinateError}</p>
          <button type="submit" class="action-btn primary">应用坐标</button>
        </div>
      </form>

      <div class="section-title">关于</div>
      <div class="card">
        <div class="field">
          <label>项目</label>
          <div>车来了 · 开放版（chelaile-open）</div>
        </div>
        <div class="field">
          <label>说明</label>
          <div style=${{ fontSize: 13, color: "var(--text-secondary)", lineHeight: 1.7 }}>
            公交数据来自同源网关，联网后可查询。
          </div>
        </div>
        <div class="field">
          <label>本地缓存</label>
          <div style=${{ fontSize: 13, color: "var(--text-secondary)" }}>
            关注线路 ${favorites.length} 条 · 提醒 ${reminders.length} 条。保留城市和使用偏好，不保存精确坐标或实时公交数据。
          </div>
        </div>
      </div>

      <div class="footer-note">MIT License · 由社区维护</div>
    </div>`;
}
