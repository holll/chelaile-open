import { kvDelete, kvGet, kvSet } from "./pwaDb.js";
import { accountStorageKey, browserAccount } from "./lib/browserAccount.js";
export class ApiClientError extends Error {
    status;
    constructor(message, status) {
        super(message);
        this.name = "ApiClientError";
        this.status = status;
    }
}
function sessionError(message) {
    const err = new ApiClientError(message, 401);
    err.accountSession = true;
    return err;
}
const DEFAULT_TIMEOUT_MS = 15_000;
const clientStates = new Map();
function stateFor(id) {
    if (!id) throw sessionError("请先登录");
    let state = clientStates.get(id);
    if (!state) {
        state = { id, key: accountStorageKey("clientAuth", id), cached: null, memoryOnly: false, refreshes: new Map() };
        clientStates.set(id, state);
    }
    return state;
}
function validClientAuth(value) {
    return typeof value?.clientId === "string" && value.clientId !== "" && typeof value?.token === "string" && value.token !== "";
}
async function loadClientAuth(state) {
    try {
        const auth = await kvGet(state.key);
        if (validClientAuth(auth)) {
            state.cached = auth;
            state.memoryOnly = false;
        } else if (!state.memoryOnly) {
            state.cached = null;
        }
    } catch {
        // IndexedDB 被禁用时只在当前页面使用；不读取旧版共用凭据。
    }
    return state.cached;
}
async function saveClientAuth(state, auth) {
    state.cached = auth;
    state.memoryOnly = true;
    try {
        await kvSet(state.key, auth);
        state.memoryOnly = false;
    } catch { /* 仅保留在内存中 */ }
}
async function clearClientAuth(state) {
    state.cached = null;
    state.memoryOnly = false;
    await kvDelete(state.key).catch(() => undefined);
}
export function getClientAuth() {
    return loadClientAuth(stateFor(browserAccount()?.id));
}
async function registerClient(state) {
    const data = await request("POST", "/api/client/register", {}, {}, { accountId: state.id });
    if (!validClientAuth(data)) throw new ApiClientError("客户端注册响应无效", 502);
    const auth = { clientId: data.clientId, token: data.token };
    await saveClientAuth(state, auth);
    return auth;
}
async function withAuthLock(state, run) {
    let entered = false;
    try {
        if (navigator.locks) {
            return await navigator.locks.request(state.key, () => {
                entered = true;
                return run();
            });
        }
    } catch (err) {
        if (entered || !(err instanceof DOMException && err.name === "SecurityError")) throw err;
    }
    return run();
}
export async function ensureClientAuth(id = browserAccount()?.id) {
    const state = stateFor(id);
    const existing = await loadClientAuth(state);
    if (existing) return existing;
    if (!state.registering) {
        state.registering = withAuthLock(state, async () => (await loadClientAuth(state)) ?? registerClient(state)).finally(() => {
            state.registering = null;
        });
    }
    return state.registering;
}
async function performRefresh(state, failedToken) {
    try {
        const data = await request("POST", "/api/client/refresh", {}, {}, {
            accountId: state.id, bearerToken: failedToken, timeoutMs: 10_000
        });
        if (!validClientAuth(data)) throw new ApiClientError("客户端刷新响应无效", 502);
        const auth = { clientId: data.clientId, token: data.token };
        await saveClientAuth(state, auth);
        return auth;
    } catch (err) {
        if (err instanceof ApiClientError && !err.accountSession && (err.status === 401 || err.status === 403)) return null;
        throw err;
    }
}
async function refreshClientAuth(state, failedToken) {
    const latest = await loadClientAuth(state);
    if (latest && latest.token !== failedToken) return latest;
    const pending = state.refreshes.get(failedToken);
    if (pending) return pending;
    const promise = withAuthLock(state, async () => {
        const current = await loadClientAuth(state);
        if (current?.token !== failedToken) return current;
        const refreshed = await performRefresh(state, failedToken);
        if (!refreshed && (await loadClientAuth(state))?.token === failedToken) await clearClientAuth(state);
        return refreshed;
    }).finally(() => {
        if (state.refreshes.get(failedToken) === promise) state.refreshes.delete(failedToken);
    });
    state.refreshes.set(failedToken, promise);
    return promise;
}
export async function request(method, path, params = {}, payload, options = {}) {
    const qs = new URLSearchParams();
    for (const [k, v] of Object.entries(params)) {
        if (v !== undefined && v !== null && v !== "")
            qs.set(k, String(v));
    }
    const url = path + (qs.toString() ? "?" + qs.toString() : "");
    const id = options.accountId ?? browserAccount()?.id;
    if (!id || browserAccount()?.id !== id) throw sessionError("请先登录");
    const auth = options.auth ? await ensureClientAuth(id) : null;
    if (browserAccount()?.id !== id) throw sessionError("登录账号已变更");
    const headers = { Accept: "application/json", "X-Chelaile-Account": id };
    if (payload !== undefined)
        headers["Content-Type"] = "application/json";
    if (auth)
        headers.Authorization = `Bearer ${auth.token}`;
    else if (options.bearerToken)
        headers.Authorization = `Bearer ${options.bearerToken}`;
    const controller = new AbortController();
    const timeout = window.setTimeout(() => controller.abort(), options.timeoutMs ?? DEFAULT_TIMEOUT_MS);
    let res;
    let text;
    try {
        res = await fetch(url, {
            method,
            headers,
            mode: "same-origin",
            credentials: "same-origin",
            redirect: "error",
            body: payload !== undefined ? JSON.stringify(payload) : undefined,
            signal: controller.signal
        });
        // 超时定时器要覆盖响应体读取，避免服务端响应头很快但 body 长时间不结束时无限等待。
        text = await res.text();
    }
    catch (err) {
        if (controller.signal.aborted)
            throw new ApiClientError("请求超时，请检查网络后重试", 408);
        throw new ApiClientError(err instanceof Error ? "网络请求失败：" + err.message : "网络请求失败", 0);
    }
    finally {
        window.clearTimeout(timeout);
    }
    // 客户端令牌过期/轮换：优先用原 token 调刷新接口，保留同一 clientId（服务端提醒归属不变）。
    // 只有刷新接口明确返回 401/403 才清理凭证并重新注册；瞬时故障抛错并保留原凭证。
    // 并发 401 时若其他请求已换到新 token，直接重试即可。
    if (browserAccount()?.id !== id) throw sessionError("登录账号已变更");
    if (res.status === 401 && res.headers.get("X-Chelaile-Session") === "required") {
        window.dispatchEvent(new Event("chelaile:session-maybe-expired"));
        // 网页会话和独立提醒服务的令牌是两回事。重新登录不应丢失提醒归属。
        throw sessionError("登录已失效，请重新登录");
    }
    if (options.auth && res.status === 401 && !options.retried) {
        const state = stateFor(id);
        const latest = await loadClientAuth(state);
        if (auth && latest && latest.token === auth.token) {
            await refreshClientAuth(state, auth.token);
        }
        return request(method, path, params, payload, {
            auth: true,
            accountId: id,
            retried: true,
            timeoutMs: options.timeoutMs
        });
    }
    let body;
    try {
        body = JSON.parse(text);
    }
    catch {
        throw new ApiClientError("服务返回了非 JSON 内容（" + res.status + "）", res.status);
    }
    if (!res.ok || body.ok === false)
        throw new ApiClientError(body.error ?? "请求失败", res.status);
    return body.data;
}
async function get(path, params = {}, options = {}) {
    return request("GET", path, params, undefined, options);
}
async function post(path, payload, options = {}) {
    return request("POST", path, {}, payload, options);
}
async function del(path, params = {}, options = {}) {
    return request("DELETE", path, params, undefined, options);
}
export const api = {
    health: () => get("/api/health"),
    cities: () => get("/api/cities"),
    locate: (lat, lng) => get("/api/locate", { lat, lng }),
    pushVapidPublicKey: () => get("/api/push/vapid-public-key"),
    pushTest: (subscription) => post("/api/push/test", subscription, { auth: true }),
    listReminders: () => get("/api/reminders", {}, { auth: true }),
    prepareUpgrade: () => post("/api/reminder-upgrades", {}, { auth: true }),
    cancelUpgrade: (id) => del("/api/reminder-upgrades/" + encodeURIComponent(id), {}, { auth: true }),
    claimUpgrade: (id) => post("/api/reminder-upgrades/" + encodeURIComponent(id) + "/claim", {}, { auth: true }),
    createReminder: (payload) => post("/api/reminders", payload, { auth: true }),
    deleteReminder: (id) => del("/api/reminders/" + encodeURIComponent(id), {}, { auth: true }),
    refreshSubscription: (payload) => post("/api/push/refresh-subscription", payload, { auth: true }),
    searchLines: (cityId, q, limit = 40) => get("/api/lines", { cityId, q, limit }),
    lineRoute: (lineId, cityId) => get("/api/line/" + encodeURIComponent(lineId) + "/route", { cityId }),
    lineDetail: (p) => get("/api/line/" + encodeURIComponent(p.lineId) + "/detail", { ...p }),
    nearbyLines: (cityId, lat, lng) => get("/api/nearby/lines", { cityId, lat, lng }),
    nearbyStations: (cityId, lat, lng) => get("/api/nearby/stations", { cityId, lat, lng }),
    stationDetail: (physicalStId, name, cityId) => get("/api/station/" + encodeURIComponent(physicalStId), { name, cityId })
};
