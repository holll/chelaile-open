export class AccountError extends Error {
    constructor(status) {
        super(`Account request failed (${status})`);
        this.status = status;
    }
}

export function accountTransportAllowed() {
    const { protocol, hostname } = window.location;
    const loopback = hostname === "localhost" || hostname === "[::1]" || /^127(?:\.\d{1,3}){3}$/.test(hostname);
    return window.isSecureContext !== false && (protocol === "https:" || (protocol === "http:" && loopback));
}

async function request(path, body, { signal, accountID } = {}) {
    const controller = new AbortController();
    const abort = () => controller.abort();
    if (signal?.aborted) abort();
    else signal?.addEventListener("abort", abort, { once: true });
    const timeout = setTimeout(abort, 12000);
    try {
        const headers = { Accept: "application/json" };
        if (body !== undefined) headers["Content-Type"] = "application/json";
        if (accountID !== undefined && accountID !== null) headers["X-Chelaile-Account"] = String(accountID);
        const response = await fetch(`/api/account/${path}`, {
            method: body === undefined ? "GET" : "POST",
            headers,
            body: body === undefined ? undefined : JSON.stringify(body),
            cache: "no-store",
            mode: "same-origin",
            credentials: "same-origin",
            redirect: "error",
            signal: controller.signal
        });
        if (!response.ok) throw new AccountError(response.status);
        const result = await response.json().catch(() => null);
        if (result?.ok !== true) throw new AccountError(502);
        return result.data;
    } catch (error) {
        if (error instanceof AccountError) throw error;
        throw new AccountError(0);
    } finally {
        clearTimeout(timeout);
        signal?.removeEventListener("abort", abort);
    }
}

function readUser(user) {
    const validID = (typeof user?.id === "string" && user.id !== "") || Number.isSafeInteger(user?.id);
    if (!validID || typeof user.username !== "string" || typeof user.admin !== "boolean") throw new AccountError(502);
    return user;
}

export const accountHttp = {
    session: async (signal) => readUser(await request("session", undefined, { signal })),
    login: async (fields) => readUser(await request("login", fields)),
    register: async (fields) => readUser(await request("register", fields)),
    logout: (accountID) => request("logout", {}, { accountID }),
    invite: async (accountID) => {
        const result = await request("invites", {}, { accountID });
        if (typeof result?.path !== "string" || !result.path.startsWith("/#/register?invite=") || !Number.isFinite(Date.parse(result.expiresAt))) {
            throw new AccountError(502);
        }
        return { url: new URL(result.path, window.location.origin).href, expiresAt: result.expiresAt };
    }
};

export function accountErrorText(error, action) {
    switch (error?.status) {
        case 0: return "无法连接服务器，请检查网络后重试。";
        case 400: return action === "register" ? "注册信息不符合要求，请检查用户名、密码和邀请链接。" : "请求内容无效，请检查后重试。";
        case 401: return action === "login" ? "用户名或密码不正确，请重试。" : "登录已失效，请重新登录。";
        case 403: return action === "invite" ? "无权创建邀请，或此请求未通过安全验证。" : "请求未通过安全验证，请从本网站重新打开页面后重试。";
        case 409: return "该用户名已被使用，请换一个。";
        case 410: return "邀请链接已过期或已被使用，请向管理员索取新链接。";
        case 429: return "操作过于频繁，请稍后再试。";
        default: return "服务器暂时无法处理此请求，请稍后重试。";
    }
}
