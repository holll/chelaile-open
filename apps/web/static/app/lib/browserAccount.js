// localStorage 仅保存分账号的界面偏好和前台提醒；登录证明只在 HttpOnly Cookie 中。
let current = null;

export function setBrowserAccount(user) {
    current = user ?? null;
}

export function browserAccount() {
    return current;
}

export function accountStorageKey(key, id = current?.id) {
    if (!id) throw new Error("请先登录");
    return `${key}.account.${id}`;
}
