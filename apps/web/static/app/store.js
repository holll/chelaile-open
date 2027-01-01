import { html } from "./html.js";
import { createContext } from "preact";
import { useCallback, useContext, useEffect, useMemo, useRef, useState } from "preact/hooks";
import { useSyncExternalStore } from "preact/compat";
import { api, ApiClientError } from "./api.js";
import { ensurePushSubscription, getPushEnvironment, PushFallbackError } from "./push.js";
import { createServerReminderList, ruleKey } from "./lib/serverReminderList.js";
import { createLocalReminderStore } from "./lib/localReminderStore.js";
import { createLocalPollQueue, dismissAlert, firstAlert, notifyLocal, pollLocalReminders, startAlertTimer } from "./lib/localReminders.js";
import { directionOf } from "./lib/directions.js";
import { refreshChoices } from "./lib/refresh.js";
import { browserPosition, validPosition } from "./lib/geo.js";
import { isRemovedSampleId } from "./lib/legacyStorage.js";
import { accountStorageKey, browserAccount } from "./lib/browserAccount.js";

const LS = {
    city: "chelaile.city",
    favs: "chelaile.favs",
    lastPage: "chelaile.lastPage",
    lastSearch: "chelaile.lastSearch",
    keepAwake: "chelaile.keepAwake",
    refreshSeconds: "chelaile.refreshSeconds"
};
function readPreference(key, fallback) {
    try {
        const raw = localStorage.getItem(key);
        return raw ? JSON.parse(raw) : fallback;
    }
    catch {
        return fallback;
    }
}
function writePreference(key, value) {
    try {
        localStorage.setItem(key, JSON.stringify(value));
    }
    catch {
        // 隐私模式或存储已满时忽略
    }
}
function safeDecodePart(value) {
    try {
        return decodeURIComponent(value);
    }
    catch {
        return value;
    }
}
function initialFavorites(readJson, writeJson) {
    const saved = readJson(LS.favs, []);
    if (!Array.isArray(saved)) return [];
    const favorites = saved.filter((entry) => typeof entry?.lineId === "string" && !isRemovedSampleId(entry.lineId));
    if (favorites.length !== saved.length) writeJson(LS.favs, favorites);
    return favorites;
}
export function parseHash(hash) {
    const clean = hash.replace(/^#\/?/, "");
    const [path, query] = clean.split("?");
    const params = new URLSearchParams(query ?? "");
    const parts = path.split("/").filter(Boolean);
    if (parts[0] === "line" && parts[1]) {
        if (isRemovedSampleId(safeDecodePart(parts[1]))) return { kind: "near" };
        return {
            kind: "line",
            lineId: safeDecodePart(parts[1]),
            direction: directionOf({ direction: params.get("dir") }),
            lineName: params.get("name") ?? "",
            startSn: params.get("start") ?? "",
            endSn: params.get("end") ?? "",
            cityId: params.get("cityId") ?? ""
        };
    }
    if (parts[0] === "station" && parts[1]) {
        if (isRemovedSampleId(safeDecodePart(parts[1]))) return { kind: "near" };
        return {
            kind: "station",
            physicalStId: safeDecodePart(parts[1]),
            name: params.get("name") ?? "",
            cityId: params.get("cityId") ?? ""
        };
    }
    if (parts[0] === "search")
        return { kind: "search" };
    if (parts[0] === "fav")
        return { kind: "fav" };
    if (parts[0] === "settings")
        return { kind: "settings" };
    return { kind: "near" };
}
export function toHash(page) {
    switch (page.kind) {
        case "line": {
            const q = new URLSearchParams({ name: page.lineName, start: page.startSn, end: page.endSn, cityId: page.cityId });
            if (directionOf(page)) q.set("dir", String(directionOf(page)));
            return "#/line/" + encodeURIComponent(page.lineId) + "?" + q.toString();
        }
        case "station": {
            const q = new URLSearchParams({ name: page.name, cityId: page.cityId });
            return "#/station/" + encodeURIComponent(page.physicalStId) + "?" + q.toString();
        }
        case "search":
            return "#/search";
        case "fav":
            return "#/fav";
        case "settings":
            return "#/settings";
        default:
            return "#/near";
    }
}
function isPage(value) {
    if (!value || typeof value !== "object")
        return false;
    const page = value;
    if (page.kind === "near" || page.kind === "search" || page.kind === "fav" || page.kind === "settings")
        return true;
    if (page.kind === "line") {
        return (typeof page.lineId === "string" &&
            page.lineId.length > 0 &&
            !isRemovedSampleId(page.lineId) &&
            typeof page.lineName === "string" &&
            typeof page.startSn === "string" &&
            typeof page.endSn === "string" &&
            typeof page.cityId === "string");
    }
    if (page.kind === "station") {
        return (typeof page.physicalStId === "string" &&
            page.physicalStId.length > 0 &&
            !isRemovedSampleId(page.physicalStId) &&
            typeof page.name === "string" &&
            typeof page.cityId === "string");
    }
    return false;
}
function samePage(a, b) {
    if (a.kind !== b.kind)
        return false;
    if (a.kind === "line" && b.kind === "line") {
        return (a.lineId === b.lineId &&
            directionOf(a) === directionOf(b) &&
            a.cityId === b.cityId &&
            a.lineName === b.lineName &&
            a.startSn === b.startSn &&
            a.endSn === b.endSn);
    }
    if (a.kind === "station" && b.kind === "station") {
        return a.physicalStId === b.physicalStId && a.cityId === b.cityId && a.name === b.name;
    }
    return true;
}
/** 启动时：URL 有明确路由则用 URL；从主屏幕/根路径打开则恢复上次的线路/站点/页面。 */
function initialPage(readJson, writeJson) {
    const hash = typeof location !== "undefined" ? location.hash : "";
    const fromHash = parseHash(hash);
    // 只要 URL 带着具体路由（包括 /#/near 与主屏幕快捷方式）就以 URL 为准；
    // 只有从根路径 / 打开（无 hash）时才恢复上次页面。
    const hasExplicitRoute = Boolean(hash && hash !== "#" && hash !== "#/");
    const saved = readJson(LS.lastPage, null);
    if (isRemovedSampleId(saved?.lineId) || isRemovedSampleId(saved?.physicalStId)) {
        writeJson(LS.lastPage, { kind: "near" });
        return fromHash;
    }
    if (hasExplicitRoute)
        return fromHash;
    if (isPage(saved) && (saved.kind === "line" || saved.kind === "station" || saved.kind === "search" || saved.kind === "fav")) {
        return saved;
    }
    return fromHash;
}
function mapServerReminder(r) {
    return {
        id: r.id,
        upgradeId: r.upgradeId,
        serverRuleVersion: r.ruleVersion,
        lineId: r.lineId,
        lineName: r.lineName,
        cityId: r.cityId,
        direction: r.direction,
        stationName: r.stationName,
        nextStationName: r.nextStationName ?? "",
        stationOrder: r.stationOrder,
        advance: r.advance,
        kind: r.kind,
        createdAt: r.createdAt,
        expiresAt: r.expiresAt,
        mode: "push",
        status: r.status,
        lastCheckedAt: r.lastCheckedAt,
        lastAttemptAt: r.lastAttemptAt,
        lastError: r.lastError,
        firedAt: r.firedAt
    };
}
async function loadServerReminders() {
    const data = await api.listReminders();
    return { reminders: data.reminders.map(mapServerReminder), ruleVersions: data.ruleVersions ?? {} };
}
const StoreContext = createContext(null);
export function StoreProvider({ children }) {
    const accountId = browserAccount().id;
    const readJson = (key, fallback) => readPreference(accountStorageKey(key, accountId), fallback);
    const writeJson = (key, value) => writePreference(accountStorageKey(key, accountId), value);
    const [page, setPage] = useState(() => initialPage(readJson, writeJson));
    const pageRef = useRef(page);
    pageRef.current = page;
    const [history, setHistory] = useState([]);
    const [cities, setCities] = useState([]);
    const [citiesLoading, setCitiesLoading] = useState(true);
    const [citiesError, setCitiesError] = useState(null);
    const [citiesTick, setCitiesTick] = useState(0);
    const [city, setCityState] = useState(() => readJson(LS.city, null));
    const [geo, setGeoState] = useState(null);
    const [geoMeta, setGeoMetaState] = useState(null);
    const [locationMessage, setLocationMessage] = useState("");
    const locationRun = useRef(null);
    const [favorites, setFavorites] = useState(() => initialFavorites(readJson, writeJson));
    const [gateway, setGateway] = useState();
    const pushConfigured = gateway?.pushConfigured === true;
    useEffect(() => {
        let active = true;
        void api.health().then((status) => {
            if (active)
                setGateway(status);
        }).catch(() => { });
        return () => { active = false; };
    }, [citiesTick]);
    const [lastSearch, setLastSearchState] = useState(() => readJson(LS.lastSearch, ""));
    const [locating, setLocating] = useState(false);
    const [refreshTick, setRefreshTick] = useState(0);
    const [toast, setToast] = useState(null);
    const [localStore] = useState(createLocalReminderStore);
    const localReminders = useSyncExternalStore(localStore.subscribe, localStore.snapshot);
    const [serverReminders, setServerReminders] = useState([]);
    const [serverList] = useState(() => createServerReminderList(setServerReminders, localStore));
    const reminderAlert = firstAlert(localReminders);
    const [refreshSeconds, setRefreshState] = useState(() => {
        const saved = readJson(LS.refreshSeconds, -1);
        return refreshChoices.some((choice) => choice.seconds === saved) ? saved : -1;
    });
    const setRefreshSeconds = useCallback((seconds) => {
        if (!refreshChoices.some((choice) => choice.seconds === seconds)) return;
        setRefreshState(seconds);
        writeJson(LS.refreshSeconds, seconds);
    }, []);
    const [keepAwake, setKeepAwakeState] = useState(() => readJson(LS.keepAwake, false));
    // hash 路由：浏览器前进/后退也能工作；恢复上次页面时把 hash 同步回去
    useEffect(() => {
        const initialHash = toHash(pageRef.current);
        if (location.hash !== initialHash)
            location.replace(initialHash);
        const onHash = () => {
            if (location.hash === "#/register" || location.hash.startsWith("#/register?")) return;
            const next = parseHash(location.hash);
            if (next.kind === "near" && location.hash !== "#/near")
                location.replace("#/near");
            if (samePage(pageRef.current, next))
                return;
            setPage(next);
            // 浏览器后退与内部返回栈同步：如果目标正好是栈顶，则弹出一层。
            setHistory((h) => {
                const last = h[h.length - 1];
                return last && samePage(last, next) ? h.slice(0, -1) : h;
            });
        };
        window.addEventListener("hashchange", onHash);
        return () => window.removeEventListener("hashchange", onHash);
    }, []);
    // 记住上次页面（设置页除外），下次从主屏幕打开直接回到线路/站点
    useEffect(() => {
        if (page.kind !== "settings")
            writeJson(LS.lastPage, page);
    }, [page]);
    const navigate = useCallback((next) => {
        setHistory((h) => [...h.slice(-20), page]);
        location.hash = toHash(next);
        setPage(next);
        window.scrollTo({ top: 0 });
    }, [page]);
    const back = useCallback(() => {
        setHistory((h) => {
            if (h.length === 0) {
                location.hash = toHash({ kind: "near" });
                setPage({ kind: "near" });
                return h;
            }
            const prev = h[h.length - 1];
            location.hash = toHash(prev);
            setPage(prev);
            return h.slice(0, -1);
        });
    }, []);
    const rememberCity = useCallback((next) => {
        setCityState(next);
        writeJson(LS.city, next);
    }, []);
    const cancelLocate = useCallback(() => {
        locationRun.current = null;
        setLocating(false);
    }, []);
    const setCity = useCallback((next) => {
        cancelLocate();
        rememberCity(next);
        if (geoMeta?.needsCity) {
            setGeoMetaState({ ...geoMeta, needsCity: false });
            setLocationMessage("已选择 " + next.cityName + "，将使用本次页面的位置查询附近公交。");
        } else if (next.cityId !== city?.cityId) {
            setGeoState(null);
            setGeoMetaState(null);
            setLocationMessage("");
        } else {
            setLocationMessage("");
        }
    }, [cancelLocate, rememberCity, geoMeta, city]);
    const setGeo = useCallback((next) => {
        if (!validPosition(next) || !city) return false;
        cancelLocate();
        setGeoState(next);
        setGeoMetaState({ updatedAt: Date.now(), source: "manual", needsCity: false });
        setLocationMessage("当前页面已使用手动坐标查询附近公交。");
        return true;
    }, [cancelLocate, city]);
    const setLastSearch = useCallback((keyword) => {
        setLastSearchState(keyword);
        writeJson(LS.lastSearch, keyword);
    }, []);
    const toggleFavorite = useCallback((entry) => {
        setFavorites((prev) => {
            const matches = (f) => f.lineId === entry.lineId && f.cityId === entry.cityId && directionOf(f) === directionOf(entry);
            const next = prev.some(matches) ? prev.filter((f) => !matches(f)) : [...prev, { ...entry, addedAt: Date.now() }];
            writeJson(LS.favs, next);
            return next;
        });
    }, []);
    const showToast = useCallback((message) => {
        setToast(message);
        window.setTimeout(() => setToast((cur) => (cur === message ? null : cur)), 2400);
    }, []);
    const locate = useCallback(async () => {
        if (locationRun.current) return;
        const run = {};
        locationRun.current = run;
        setLocating(true);
        setLocationMessage("");
        try {
            const point = await browserPosition();
            if (locationRun.current !== run) return;
            const result = await api.locate(point.lat, point.lng).catch(() => null);
            if (locationRun.current !== run) return;
            const found = result?.city;
            if (found?.cityId && found.cityName) {
                rememberCity(found);
                setGeoState(point);
                setGeoMetaState({ source: "locate", updatedAt: Date.now(), needsCity: false });
                setLocationMessage("已定位到 " + found.cityName + "。");
            } else {
                setGeoState(point);
                setGeoMetaState({ source: "locate", updatedAt: Date.now(), needsCity: true });
                setLocationMessage("已获取位置，但未能识别公交城市。请手动选择城市后查询附近公交。");
            }
        } catch (err) {
            if (locationRun.current === run) setLocationMessage(err instanceof Error ? err.message : "定位失败，请手动选择城市。");
        } finally {
            if (locationRun.current === run) cancelLocate();
        }
    }, [cancelLocate, rememberCity]);
    // ---------- 提醒 ----------
    const refreshReminders = useCallback(async () => {
        if (!pushConfigured)
            return;
        try {
            await serverList.refresh(loadServerReminders);
        }
        catch {
            // 离线或服务端不可用时保留上次状态
        }
    }, [pushConfigured, serverList]);
    useEffect(() => {
        if (!pushConfigured) {
            serverList.clear();
            return;
        }
        void refreshReminders();
        const sync = () => {
            if (document.visibilityState === "visible")
                void refreshReminders();
        };
        const timer = window.setInterval(sync, 30_000);
        document.addEventListener("visibilitychange", sync);
        window.addEventListener("focus", sync);
        return () => {
            window.clearInterval(timer);
            document.removeEventListener("visibilitychange", sync);
            window.removeEventListener("focus", sync);
        };
    }, [pushConfigured, refreshReminders, serverList]);
    const changeLocal = localStore.change;
    const upsertLocal = useCallback((record) => {
        return changeLocal((prev) => {
            const index = prev.findIndex((r) => r.status === "active" && ruleKey(r) === ruleKey(record));
            if (index < 0)
                return [...prev, record].slice(-50);
            if (prev[index].pendingUpgrade)
                throw new Error("后台提醒状态尚未确认，请联网后重试或取消");
            const next = prev.slice();
            next[index] = { ...record, id: prev[index].id, createdAt: prev[index].createdAt };
            return next;
        });
    }, [changeLocal]);
    const createReminder = useCallback(async (input) => {
        const direction = input.direction ?? 0;
        const ttlMinutes = input.ttlMinutes ?? 90;
        const makeLocal = (reason) => {
            const now = Date.now();
            const id = "local-" + Math.random().toString(36).slice(2, 10) + now.toString(36);
            return {
                id,
                ruleVersion: id,
                ruleSetAt: now,
                lineId: input.lineId,
                lineName: input.lineName,
                cityId: input.cityId,
                direction,
                stationName: input.stationName,
                nextStationName: input.nextStationName,
                stationOrder: input.stationOrder,
                advance: input.advance,
                kind: input.kind,
                createdAt: now,
                expiresAt: now + ttlMinutes * 60_000,
                mode: "local",
                status: "active",
                lastError: reason
            };
        };
        if (!pushConfigured) {
            await upsertLocal(makeLocal());
            return { mode: "local", message: "后台推送未开启，已设置前台提醒" };
        }
        const result = await serverList.create(input, loadServerReminders, async (save) => {
            const env = getPushEnvironment();
            let reason = env.reason ?? "当前环境不支持 Web Push";
            if (env.supported) {
                try {
                    const subscription = await ensurePushSubscription();
                    const mapped = await save(async (expectedId, upgradeId, expectedRuleVersion) => {
                        const response = await api.createReminder({
                            ...input, expectedId, expectedRuleVersion, upgradeId, subscription, direction, ttlMinutes
                        });
                        return mapServerReminder(response.reminder);
                    });
                    if (!mapped)
                        return null;
                    return {
                        mode: "push",
                        message: "已开启后台提醒：服务端每 15 秒检查一次，应用退到后台也会推送"
                    };
                }
                catch (err) {
                    if (err instanceof ApiClientError && err.status === 409)
                        await refreshReminders();
                    // 网络或注册错误不能伪装成“推送未开启”。
                    if (!(err instanceof PushFallbackError))
                        throw err;
                    reason = err.message || "推送不可用";
                }
            }
            await upsertLocal(makeLocal(reason));
            return {
                mode: "local",
                message: env.supported
                    ? `系统推送未开启（${reason}），已改用本地提醒：应用在前台时每 15 秒检查一次`
                    : `已开启本地提醒：${reason}。应用在前台时每 15 秒检查一次`
            };
        });
        return result ?? null;
    }, [pushConfigured, upsertLocal, serverList, refreshReminders]);
    const cancelReminder = useCallback(async (record) => {
        return !!(await serverList.cancel(record, api.deleteReminder));
    }, [serverList]);
    // 浏览器可能轮换推送订阅（pushsubscriptionchange）：启动时与 SW 通知时同步到服务端
    useEffect(() => {
        if (!pushConfigured)
            return;
        let cancelled = false;
        const sync = async (oldEndpoint) => {
            const env = getPushEnvironment();
            if (!env.supported || env.permission !== "granted")
                return;
            try {
                const subscription = await ensurePushSubscription();
                if (cancelled)
                    return;
                const res = await api.refreshSubscription({
                    subscription,
                    oldEndpoint
                });
                // 页面侧补偿同步成功后通知 SW 清理待同步订阅。
                if ("serviceWorker" in navigator) {
                    const reg = await navigator.serviceWorker.getRegistration();
                    reg?.active?.postMessage({ type: "PUSH_REFRESH_SYNCED", subscription });
                }
                if (!cancelled && res.updated > 0)
                    await refreshReminders();
            }
            catch {
                // 同步失败不影响现有提醒
            }
        };
        void sync();
        const onMessage = (event) => {
            const data = event.data;
            if (data?.type !== "pushsubscriptionchange")
                return;
            if (data.synced)
                void refreshReminders();
            else
                void sync();
        };
        if ("serviceWorker" in navigator)
            navigator.serviceWorker.addEventListener("message", onMessage);
        return () => {
            cancelled = true;
            if ("serviceWorker" in navigator)
                navigator.serviceWorker.removeEventListener("message", onMessage);
        };
    }, [pushConfigured, refreshReminders]);
    // 本地提醒监控：前台每 15 秒检查一次，回到前台立即检查（系统推送不可用时的兜底）
    useEffect(() => {
        let disposed = false;
        const queue = createLocalPollQueue();
        const check = async () => {
            if (document.visibilityState !== "visible")
                return;
            await pollLocalReminders({
                current: () => disposed ? [] : localStore.current(),
                change: changeLocal,
                query: async (r, maxAgeMs) => {
                    const detail = await api.lineDetail({
                        lineId: r.lineId,
                        lineName: r.lineName,
                        direction: r.direction,
                        stationName: r.stationName,
                        nextStationName: r.nextStationName,
                        targetOrder: r.stationOrder,
                        maxAgeMs,
                        cityId: r.cityId
                    });
                    return detail.buses ?? [];
                },
                confirm: (record) => serverList.confirmLocal(record, loadServerReminders),
                notify: notifyLocal
            }, queue);
        };
        void check();
        const timer = window.setInterval(() => void check(), 15_000);
        const onVisible = () => {
            if (document.visibilityState === "visible")
                void check();
        };
        document.addEventListener("visibilitychange", onVisible);
        return () => {
            disposed = true;
            window.clearInterval(timer);
            document.removeEventListener("visibilitychange", onVisible);
        };
    }, [localStore, changeLocal, serverList]);
    const dismissReminderAlert = useCallback(() => {
        if (reminderAlert)
            void changeLocal((list) => dismissAlert(list, reminderAlert));
    }, [changeLocal, reminderAlert]);
    useEffect(() => {
        if (reminderAlert)
            return startAlertTimer(dismissReminderAlert);
    }, [reminderAlert, dismissReminderAlert]);
    const reminders = useMemo(() => {
        const all = [...serverReminders, ...localReminders];
        const rank = { active: 0, fired: 1, error: 2, expired: 3 };
        return all.sort((a, b) => rank[a.status] - rank[b.status] || b.createdAt - a.createdAt);
    }, [serverReminders, localReminders]);
    // 开启时尽量保持屏幕常亮（对本地/前台提醒更稳）
    const setKeepAwake = useCallback((on) => {
        setKeepAwakeState(on);
        writeJson(LS.keepAwake, on);
    }, []);
    useEffect(() => {
        let sentinel = null;
        let disposed = false;
        const acquire = async () => {
            if (!keepAwake || disposed || document.visibilityState !== "visible")
                return;
            const wakeLock = navigator.wakeLock;
            if (!wakeLock)
                return;
            try {
                sentinel = await wakeLock.request("screen");
            }
            catch {
                // 电量不足或策略限制时忽略
            }
        };
        const onVisibility = () => {
            if (document.visibilityState === "visible")
                void acquire();
        };
        if (keepAwake) {
            void acquire();
            document.addEventListener("visibilitychange", onVisibility);
        }
        return () => {
            disposed = true;
            document.removeEventListener("visibilitychange", onVisibility);
            void sentinel?.release().catch(() => undefined);
        };
    }, [keepAwake]);
    const value = useMemo(() => ({
        page,
        navigate,
        back,
        cities,
        citiesLoading,
        citiesError,
        retryCities: () => setCitiesTick((n) => n + 1),
        city,
        setCity,
        geo,
        geoMeta,
        locationMessage,
        setGeo,
        locate,
        locating,
        favorites,
        isFavorite: (lineId, cityId, direction) => favorites.some((f) => f.lineId === lineId && f.cityId === cityId && directionOf(f) === direction),
        toggleFavorite,
        lastSearch,
        setLastSearch,
        pushConfigured,
        refreshTick,
        refresh: () => setRefreshTick((n) => n + 1),
        toast,
        showToast,
        reminders,
        createReminder,
        cancelReminder,
        refreshReminders,
        reminderAlert,
        dismissReminderAlert,
        keepAwake,
        setKeepAwake,
        refreshSeconds,
        setRefreshSeconds
    }), [
        page,
        navigate,
        back,
        cities,
        citiesLoading,
        citiesError,
        citiesTick,
        city,
        setCity,
        geo,
        geoMeta,
        locationMessage,
        setGeo,
        locate,
        locating,
        favorites,
        toggleFavorite,
        lastSearch,
        setLastSearch,
        pushConfigured,
        refreshTick,
        toast,
        showToast,
        reminders,
        createReminder,
        cancelReminder,
        refreshReminders,
        reminderAlert,
        dismissReminderAlert,
        keepAwake,
        setKeepAwake,
        refreshSeconds,
        setRefreshSeconds
    ]);
    // 城市列表在启动或手动重试时加载，不因切换城市重复请求
    useEffect(() => {
        let alive = true;
        const chooseCity = (list) => {
            setCityState((cur) => {
                const next = list.find((item) => item.cityId === cur?.cityId) ??
                    list.find((c) => c.cityId === "241") ?? list[0] ?? null;
                writeJson(LS.city, next);
                return next;
            });
        };
        setCitiesLoading(true);
        setCitiesError(null);
        api
            .cities()
            .then((list) => {
            if (!alive)
                return;
            setCities(list);
            chooseCity(list);
            setCitiesError(null);
        })
            .catch((err) => {
            if (!alive)
                return;
            setCitiesError(err instanceof Error ? err.message : "城市列表加载失败");
        })
            .finally(() => {
            if (alive)
                setCitiesLoading(false);
        });
        return () => {
            alive = false;
        };
    }, [citiesTick]);
    return html `<${StoreContext.Provider} value=${value}>${children}</>`;
}
export function useStore() {
    const ctx = useContext(StoreContext);
    if (!ctx)
        throw new Error("useStore 必须在 StoreProvider 内使用");
    return ctx;
}
