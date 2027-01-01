import { PollQueue } from "../transit/pollQueue.js";
import { evaluateReminder } from "../transit/index.js";
import { reminderUrlFor } from "../push.js";
import { browserAccount } from "./browserAccount.js";
export function firstAlert(list) {
    const pending = list.filter((r) => r.status === "fired" && r.pendingAlert);
    pending.sort((a, b) => (a.firedAt ?? 0) - (b.firedAt ?? 0));
    return pending[0]?.pendingAlert ?? null;
}
export function dismissAlert(list, alert) {
    // 定时器与手动关闭可能同时到达，同一条横幅只能出队一次。
    if (firstAlert(list) !== alert)
        return list;
    return list.map((r) => r.pendingAlert === alert ? { ...r, pendingAlert: undefined } : r);
}
export function startAlertTimer(dismiss) {
    let remaining = 15_000;
    let started = 0;
    let timer;
    const sync = () => {
        if (timer !== undefined) {
            window.clearTimeout(timer);
            remaining -= performance.now() - started;
            timer = undefined;
        }
        if (document.visibilityState !== "visible")
            return;
        started = performance.now();
        timer = window.setTimeout(() => {
            if (document.visibilityState === "visible")
                dismiss();
        }, Math.max(0, remaining));
    };
    document.addEventListener("visibilitychange", sync);
    sync();
    return () => {
        window.clearTimeout(timer);
        document.removeEventListener("visibilitychange", sync);
    };
}
export function createLocalPollQueue() {
    return new PollQueue(4);
}
export async function pollLocalReminders({ current, change, query, confirm, notify }, queue = createLocalPollQueue()) {
    async function check(record, lookup) {
        // 旧版记录没有版本号，首次重设时会取得新版本。检查时间和错误不参与比较。
        const matches = (r) => r.id === record.id && r.ruleVersion === record.ruleVersion && r.createdAt === record.createdAt &&
            r.mode === "local" && r.status === "active";
        if (!matches(record) || !current().some(matches))
            return;
        // 等待写锁时也可能发生取消、过期或同 ID 重建。
        const update = (patch) => change((list) => {
            const latest = list.find(matches);
            if (!latest || !current().some(matches))
                return list;
            const changes = latest.expiresAt > Date.now()
                ? patch
                : { status: "expired", lastError: "提醒已过期" };
            return list.map((r) => r === latest ? { ...r, ...changes } : r);
        });
        if (record.expiresAt <= Date.now()) {
            await update({});
            return;
        }
        try {
            const buses = await lookup();
            const evaluation = evaluateReminder(buses, record);
            const now = Date.now();
            if (!evaluation.fire) {
                await update({ lastCheckedAt: now, lastError: undefined });
                return;
            }
            if (confirm && !(await confirm(record)))
                return;
            const alert = {
                id: record.id,
                title: evaluation.title ?? record.lineName,
                body: evaluation.body ?? "",
                url: reminderUrlFor(record)
            };
            // 同一次写入保存触发状态与待展示横幅，只有成功写入的页面发送系统通知。
            await update({ status: "fired", firedAt: now, lastCheckedAt: now, lastError: undefined, pendingAlert: alert });
            const active = () => current().some((r) => r.pendingAlert === alert && r.expiresAt > Date.now());
            if (notify && active())
                await notify(alert, active);
        }
        catch (err) {
            await update({
                lastCheckedAt: Date.now(),
                lastError: err instanceof Error ? err.message : "检查失败"
            });
        }
    }
    await queue.run(current().filter((r) => r.status === "active" && r.mode === "local"), (r) => JSON.stringify([r.cityId, r.lineId, r.lineName, r.direction, r.stationName, r.nextStationName, r.stationOrder]), async (group) => {
        // 查询可能晚于定时器启动，下一轮必须排除上次检查完成时已用过的快照（含同毫秒）。
        const since = Math.max(...group.map((r) => Math.max(r.ruleSetAt ?? r.createdAt, (r.lastCheckedAt ?? -1) + 1)));
        const maxAgeMs = Math.max(0, Date.now() - since);
        let result;
        await Promise.all(group.map((r) => check(r, () => result ??= query(r, maxAgeMs))));
    });
}
export async function notifyLocal({ id, title, body, url }, active) {
    const accountId = browserAccount()?.id;
    if (!accountId || !("Notification" in window) || Notification.permission !== "granted")
        return;
    try {
        const reg = "serviceWorker" in navigator ? await navigator.serviceWorker.getRegistration() : undefined;
        if (!active() || browserAccount()?.id !== accountId)
            return;
        const options = {
            body,
            icon: "/icons/icon-192.png",
            badge: "/icons/badge-96.png",
            tag: "chelaile-local-" + id,
            requireInteraction: true,
            data: { url, accountId }
        };
        if (reg)
            await reg.showNotification(title, options);
        else
            new Notification(title, options);
    }
    catch {
        if (!active() || browserAccount()?.id !== accountId)
            return;
        try {
            new Notification(title, { body });
        }
        catch {
            // 通知不可用时只显示应用内横幅
        }
    }
}
