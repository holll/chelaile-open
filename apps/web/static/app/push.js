/**
 * Web Push / PWA 辅助：
 * - Service Worker 注册与能力检测（iOS 需要 16.4+ 且从主屏幕独立窗口打开）
 * - 订阅推送（VAPID）、发送测试通知
 * - 安装到主屏幕提示的捕获与调用
 * - 提醒规则与状态的文案
 */
import { api, ensureClientAuth } from "./api.js";
import { kvGet, kvSet, kvUpdate, nextPushVersion } from "./pwaDb.js";
import { accountStorageKey, browserAccount } from "./lib/browserAccount.js";
/** 环境/权限类的推送不可用；与网络、服务端请求失败区分开，后者不应降级为本地提醒。 */
export class PushFallbackError extends Error {
    code;
    constructor(message, code) {
        super(message);
        this.name = "PushFallbackError";
        this.code = code;
    }
}
export function getPushEnvironment() {
    if (typeof window === "undefined") {
        return {
            isIOS: false,
            isStandalone: false,
            isSecure: false,
            hasSW: false,
            hasPush: false,
            hasNotification: false,
            permission: "unsupported",
            supported: false,
            reason: "非浏览器环境"
        };
    }
    const nav = navigator;
    const isIOS = /iPad|iPhone|iPod/.test(navigator.userAgent) || (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
    const isStandalone = (typeof window.matchMedia === "function" && window.matchMedia("(display-mode: standalone)").matches) ||
        nav.standalone === true;
    const isSecure = window.isSecureContext;
    const hasSW = "serviceWorker" in navigator;
    const hasPush = "PushManager" in window;
    const hasNotification = "Notification" in window;
    const permission = hasNotification ? Notification.permission : "unsupported";
    let reason = null;
    if (!isSecure)
        reason = "需要 HTTPS（localhost 除外）";
    else if (!hasNotification)
        reason = "浏览器不支持系统通知";
    else if (!hasSW || !hasPush)
        reason = "浏览器不支持 Web Push";
    else if (isIOS && !isStandalone)
        reason = "iPhone / iPad 需先添加到主屏幕，并从主屏幕图标打开";
    return { isIOS, isStandalone, isSecure, hasSW, hasPush, hasNotification, permission, supported: reason === null, reason };
}
let swRegisterPromise = null;
// register 成功只代表开始安装，预缓存失败时 ready 可能永远不返回。
async function waitForActiveWorker(reg) {
    const installing = reg.installing;
    let timer;
    let onChange;
    try {
        const failure = new Promise((_, reject) => {
            timer = setTimeout(() => reject(new Error("Service Worker 启动超时")), 10_000);
            onChange = () => {
                if (!reg.active && installing?.state === "redundant")
                    reject(new Error("Service Worker 安装失败"));
            };
            installing?.addEventListener("statechange", onChange);
            onChange();
        });
        return await Promise.race([navigator.serviceWorker.ready, failure]);
    }
    finally {
        clearTimeout(timer);
        if (onChange)
            installing?.removeEventListener("statechange", onChange);
    }
}
/** 注册 Service Worker（同源 /sw.js，作用域 /），只缓存成功激活的注册。 */
export function registerServiceWorker() {
    if (swRegisterPromise)
        return swRegisterPromise;
    if (typeof navigator === "undefined" || !("serviceWorker" in navigator) || !window.isSecureContext) {
        swRegisterPromise = Promise.resolve(null);
        return swRegisterPromise;
    }
    swRegisterPromise = navigator.serviceWorker
        .register("/sw.js", { scope: "/" })
        .then((reg) => {
        // 有新版本时提示等待中的 worker 立即接管
        if (reg.waiting)
            reg.waiting.postMessage({ type: "SKIP_WAITING" });
        reg.addEventListener("updatefound", () => {
            const next = reg.installing;
            if (!next)
                return;
            next.addEventListener("statechange", () => {
                if (next.state === "installed" && navigator.serviceWorker.controller) {
                    next.postMessage({ type: "SKIP_WAITING" });
                }
            });
        });
        return waitForActiveWorker(reg);
    })
        .catch((err) => {
        console.warn("Service Worker 注册失败", err);
        // 失败不永久缓存，下次用户操作仍可重试注册。
        swRegisterPromise = null;
        return null;
    });
    return swRegisterPromise;
}
function arrayBufferToBase64Url(buffer) {
    const bytes = new Uint8Array(buffer);
    let binary = "";
    for (let i = 0; i < bytes.length; i += 1)
        binary += String.fromCharCode(bytes[i]);
    return btoa(binary).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/g, "");
}
function urlBase64ToUint8Array(value) {
    const padding = "=".repeat((4 - (value.length % 4)) % 4);
    const base64 = (value + padding).replace(/-/g, "+").replace(/_/g, "/");
    const raw = atob(base64);
    const bytes = new Uint8Array(new ArrayBuffer(raw.length));
    for (let i = 0; i < raw.length; i += 1)
        bytes[i] = raw.charCodeAt(i);
    return bytes;
}
function subscriptionToPayload(subscription) {
    const json = subscription.toJSON();
    const endpoint = json.endpoint ?? subscription.endpoint;
    const p256dh = json.keys?.p256dh;
    const auth = json.keys?.auth;
    if (!endpoint || !p256dh || !auth)
        throw new Error("浏览器没有返回完整的推送订阅信息");
    return { endpoint, keys: { p256dh, auth } };
}
function sameSubscriptionPayload(a, b) {
    return a.endpoint === b.endpoint && a.keys.p256dh === b.keys.p256dh && a.keys.auth === b.keys.auth;
}
const PENDING_REFRESH_KEY = "pendingPushRefresh";
const LAST_SUBSCRIPTION_KEY = "lastPushSubscription";
function previousEndpoints(pending) {
    return pending.oldEndpoints ?? (pending.oldEndpoint ? [pending.oldEndpoint] : []);
}
function pendingVersion(pending) {
    return pending.waitingVersion ?? pending.subscription?.version ?? 0;
}
// A→B 的同步可能已提交但丢失响应。再次换钥时，A 和 B 都要迁移到 C。
function migrationSources(pending, endpoint) {
    if (!pending)
        return endpoint ? { oldEndpoint: endpoint } : {};
    const previous = previousEndpoints(pending);
    if (!previous.length)
        return {}; // 沿用按客户端同步全部规则的任务
    const sources = new Set(previous);
    if (pending.subscription)
        sources.add(pending.subscription.endpoint);
    if (endpoint)
        sources.add(endpoint);
    return { oldEndpoints: [...sources] };
}
function matchesPending(pending, subscription) {
    const saved = pending?.subscription;
    return saved?.endpoint === subscription.endpoint && saved.keys.p256dh === subscription.keys.p256dh &&
        saved.keys.auth === subscription.keys.auth && (saved.version ?? 0) <= (subscription.version ?? 0);
}
async function stageReplacement(oldEndpoint, version, id) {
    if (!version)
        throw new Error("无法保存旧订阅，请检查浏览器存储权限后重试");
    const pending = await kvUpdate(accountStorageKey(PENDING_REFRESH_KEY, id), (prev) => {
        if (prev && pendingVersion(prev) > version)
            return prev;
        return { waitingVersion: version, ...migrationSources(prev, oldEndpoint) };
    });
    if (pending?.waitingVersion !== version)
        throw new Error("推送订阅正在更新，请重试");
}
async function syncReplacement(subscription, reg, id) {
    const version = subscription.version;
    if (!version)
        return;
    let ready = false;
    const pending = await kvUpdate(accountStorageKey(PENDING_REFRESH_KEY, id), (prev) => {
        if (!prev || pendingVersion(prev) > version || matchesPending(prev, subscription))
            return prev;
        ready = true;
        return { subscription, ...migrationSources(prev) };
    });
    if (!pending || !matchesPending(pending, subscription))
        return;
    const endpoints = previousEndpoints(pending);
    try {
        for (const oldEndpoint of endpoints.length ? endpoints : [undefined]) {
            await api.refreshSubscription({ subscription, oldEndpoint });
        }
    }
    catch (err) {
        // 只在任务首次就绪时唤醒 SW，避免页面与 SW 在离线时互相触发重试。
        if (ready)
            reg.active?.postMessage({ type: "RETRY_PUSH_REFRESH" });
        throw err;
    }
    await kvUpdate(accountStorageKey(PENDING_REFRESH_KEY, id), (current) => current && matchesPending(current, subscription) && pendingVersion(current) === pendingVersion(pending) &&
        JSON.stringify(previousEndpoints(current)) === JSON.stringify(endpoints) ? undefined : current)
        .catch(() => undefined);
}
/**
 * 申请通知权限并拿到当前浏览器对该 VAPID 公钥的推送订阅。
 * 必须由用户点击触发（iOS 要求用户手势）。
 */
export async function ensurePushSubscription() {
    const id = browserAccount()?.id;
    if (!id) throw new PushFallbackError("请先登录", "account");
    const env = getPushEnvironment();
    if (!env.supported)
        throw new PushFallbackError(env.reason ?? "当前环境不支持 Web Push", "unsupported");
    if (Notification.permission !== "granted") {
        const permission = await Notification.requestPermission();
        if (permission !== "granted") {
            throw new PushFallbackError(permission === "denied" ? "通知权限被拒绝，请在浏览器/系统设置中开启" : "未授予通知权限", "permission");
        }
    }
    const setup = () => setupPushSubscription(id);
    return navigator.locks ? navigator.locks.request("chelaile.push-setup", setup) : setup();
}

async function setupPushSubscription(id) {
    if (browserAccount()?.id !== id) throw new PushFallbackError("登录账号已变更", "account");
    const reg = await registerServiceWorker();
    if (!reg) throw new PushFallbackError("浏览器无法启用后台推送", "worker");
    const { publicKey } = await api.pushVapidPublicKey();
    // 同一 Service Worker 注册只能使用一个订阅，禁止把其他账号的提醒绑定进来。
    let owner;
    try {
        owner = await kvUpdate("pushOwner", (saved) => saved ?? { id, ready: false });
    } catch {
        throw new PushFallbackError("无法安全保存推送归属，可使用前台提醒", "storage");
    }
    if (owner?.id !== id) throw new PushFallbackError("此浏览器的后台推送已绑定其他账号，请使用前台提醒或独立浏览器配置", "account");
    await ensureClientAuth(id);
    await kvSet(accountStorageKey("vapidPublicKey", id), publicKey);
    if (!owner.ready) {
        // 旧版本没有账户归属；退订其旧端点，不把已有提醒迁移到新账号。
        const legacy = await reg.pushManager.getSubscription();
        if (legacy && !await legacy.unsubscribe()) {
            throw new Error("无法移除旧推送订阅，请重试");
        }
        owner = await kvUpdate("pushOwner", (saved) => saved?.id === id ? { id, ready: true } : saved);
        if (owner?.id !== id || !owner.ready) throw new Error("推送归属已变更，请重试");
    }
    if (browserAccount()?.id !== id) throw new PushFallbackError("登录账号已变更", "account");
    // 先取版本再读取订阅，避免旧快照在异步等待后拿到比新轮换更大的版本。
    const version = await nextPushVersion().catch(() => undefined);
    const last = await kvGet(accountStorageKey(LAST_SUBSCRIPTION_KEY, id)).catch(() => undefined);
    let subscription = await reg.pushManager.getSubscription();
    let lostSubscription = false;
    if (subscription) {
        const currentKey = subscription.options.applicationServerKey
            ? arrayBufferToBase64Url(subscription.options.applicationServerKey)
            : "";
        // 服务端 VAPID 密钥变了：旧订阅无法再推送，需要重新订阅
        if (currentKey && currentKey !== publicKey) {
            await stageReplacement(subscription.endpoint, version, id);
            await subscription.unsubscribe();
            subscription = null;
        }
    }
    else {
        lostSubscription = true;
    }
    if (!subscription) {
        if (lostSubscription && version) {
            // 浏览器订阅在页面打开期间丢失：退订事件不会到达页面，先保存旧端点/迁移任务再重订阅。
            await stageReplacement(last?.endpoint, version, id);
        }
        subscription = await reg.pushManager.subscribe({
            userVisibleOnly: true,
            applicationServerKey: urlBase64ToUint8Array(publicKey)
        });
    }
    const payload = { ...subscriptionToPayload(subscription), version };
    // 浏览器可能未派发 pushsubscriptionchange 就换到新订阅：覆盖缓存前按端点与两项密钥
    // 发现变化并登记旧端点，让现有提醒也迁移到新订阅；同步失败时保留待同步任务。
    if (version && last && !sameSubscriptionPayload(last, payload)) {
        await stageReplacement(last.endpoint, version, id);
    }
    await kvSet(accountStorageKey(LAST_SUBSCRIPTION_KEY, id), payload).catch(() => undefined);
    await syncReplacement(payload, reg, id);
    return payload;
}
/** 开启推送订阅并让服务端发一条测试通知。 */
export async function enablePushAndTest() {
    try {
        const subscription = await ensurePushSubscription();
        // VAPID 轮换或重新订阅后，把现有服务端提醒迁移到当前 endpoint，再做测试推送。
        await api.refreshSubscription({ subscription });
        await api.pushTest(subscription);
        return { ok: true, message: "测试通知已发送，请留意系统通知栏" };
    }
    catch (err) {
        return { ok: false, message: err instanceof Error ? err.message : "推送测试失败" };
    }
}
/** 打开页面时尝试同步一次通知权限状态（某些浏览器支持读取权限）。 */
export function readNotificationPermission() {
    if (typeof window === "undefined" || !("Notification" in window))
        return "unsupported";
    return Notification.permission;
}
let deferredInstallPrompt = null;
if (typeof window !== "undefined") {
    window.addEventListener("beforeinstallprompt", (event) => {
        event.preventDefault();
        deferredInstallPrompt = event;
        window.dispatchEvent(new Event("chelaile:installprompt"));
    });
    window.addEventListener("appinstalled", () => {
        deferredInstallPrompt = null;
        window.dispatchEvent(new Event("chelaile:installprompt"));
    });
}
export function hasInstallPrompt() {
    return deferredInstallPrompt !== null;
}
export async function promptInstall() {
    const event = deferredInstallPrompt;
    if (!event)
        return "unavailable";
    try {
        await event.prompt();
        const choice = await event.userChoice;
        deferredInstallPrompt = null;
        window.dispatchEvent(new Event("chelaile:installprompt"));
        return choice.outcome;
    }
    catch {
        return "unavailable";
    }
}
// ---------- 提醒相关文案 ----------
export function reminderRuleText(rule) {
    if (rule.kind === "alight") {
        return rule.advance <= 0 ? "到站时提醒下车" : `提前 ${rule.advance} 站提醒下车`;
    }
    return rule.advance <= 0 ? "车辆到站时提醒" : `提前 ${rule.advance} 站提醒到站`;
}
export function reminderStatusText(status) {
    switch (status) {
        case "active":
            return "进行中";
        case "fired":
            return "已触发";
        case "expired":
            return "已过期";
        case "error":
            return "异常";
    }
}
export function reminderUrlFor(record) {
    const q = new URLSearchParams({
        name: record.lineName,
        start: record.stationName,
        cityId: record.cityId
    });
    return `/#/line/${encodeURIComponent(record.lineId)}?${q.toString()}`;
}
export function isServerReminder(r) {
    return !r.id.startsWith("local-");
}
