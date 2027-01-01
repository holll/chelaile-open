// 只用于清理曾随旧版应用保存的样例，不参与数据源选择。
export function isRemovedSampleId(id) {
    return typeof id === "string" && id.startsWith("demo-");
}

export function clearObsoletePreferences() {
    try {
        for (const key of ["chelaile.geo", "chelaile.geoMeta", "chelaile.demo", "chelaile.demoReminders"]) {
            localStorage.removeItem(key);
        }
    } catch {
        // 浏览器禁止持久化时，当前页面仍可使用。
    }
}
