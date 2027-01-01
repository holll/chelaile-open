import { isRemovedSampleId } from "./legacyStorage.js";
import { accountStorageKey } from "./browserAccount.js";
function parseList(raw) {
    if (!raw)
        return [];
    try {
        const list = JSON.parse(raw);
        return Array.isArray(list) ? list.filter((r) => typeof r?.lineId === "string") : [];
    }
    catch {
        return [];
    }
}
function reconcile(prev, next) {
    // 保留未变化记录的引用，其他标签页增删无关记录时不打断正在进行的查询。
    const byId = new Map(prev.map((r) => [r.id, r]));
    return next.map((r) => {
        const old = byId.get(r.id);
        return old && JSON.stringify(old) === JSON.stringify(r) ? old : r;
    });
}
async function withWriteLock(key, write) {
    // 只串行化读改写，不持锁等待线路请求或系统通知。
    try {
        if (navigator.locks)
            return await navigator.locks.request(key, async () => write());
    }
    catch (err) {
        // 隐私模式可能同时禁用 Web Locks 与持久化存储。
        if (!(err instanceof DOMException && err.name === "SecurityError"))
            throw err;
    }
    write();
}
export function createLocalReminderStore() {
    const KEY = accountStorageKey("chelaile.localReminders");
    let rows = [];
    let rawStored = null;
    const listeners = new Set();
    const publish = (next) => {
        rows = next;
        for (const listener of listeners)
            listener();
    };
    function sync() {
        let raw;
        try {
            raw = localStorage.getItem(KEY);
        }
        catch {
            return;
        }
        if (raw === rawStored)
            return;
        rawStored = raw;
        const next = parseList(raw).filter((r) => !isRemovedSampleId(r.lineId));
        publish(reconcile(rows, next));
    }
    sync();
    function onStorage(event) {
        if (event.key === null || event.key === KEY)
            sync();
    }
    return {
        snapshot: () => rows,
        subscribe(listener) {
            listeners.add(listener);
            window.addEventListener("storage", onStorage);
            sync();
            if (parseList(rawStored).some((r) => isRemovedSampleId(r.lineId))) {
                void withWriteLock(KEY, () => {
                    sync(); // 迁移前再次读取，保留其他标签页新保存的提醒。
                    if (!parseList(rawStored).some((r) => isRemovedSampleId(r.lineId))) return;
                    const raw = JSON.stringify(rows);
                    localStorage.setItem(KEY, raw);
                    rawStored = raw;
                }).catch(() => { /* 存储不可用时仍在内存中过滤。 */ });
            }
            return () => {
                listeners.delete(listener);
                if (!listeners.size)
                    window.removeEventListener("storage", onStorage);
            };
        },
        current() {
            sync();
            return rows;
        },
        change(edit, requireStorage = false) {
            return withWriteLock(KEY, () => {
                sync();
                const prev = rows;
                const next = edit(prev);
                if (next === prev || rows !== prev)
                    return;
                try {
                    const raw = JSON.stringify(next);
                    localStorage.setItem(KEY, raw);
                    rawStored = raw;
                }
                catch {
                    // 未保存升级 ID 时其他标签页无法撤销请求，不能继续发 POST。
                    if (requireStorage)
                        throw new Error("无法保存提醒状态，请检查浏览器存储权限和空间");
                    // 隐私模式或存储已满时保留本页的内存状态。
                }
                publish(next);
            });
        }
    };
}
