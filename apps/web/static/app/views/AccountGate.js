import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { html } from "../html.js";
import { BusIcon } from "../components/Icons.js";
import { accountErrorText, accountHttp, accountTransportAllowed } from "../lib/accountHttp.js";
import { setBrowserAccount } from "../lib/browserAccount.js";

const accountSignalKey = "chelaile.account-changed";
const sessionEvent = "chelaile:session-maybe-expired";

function invitationRoute(hash) {
    const path = "#/register";
    if (hash === path) return { invite: "" };
    if (!hash.startsWith(`${path}?`)) return null;
    const tokens = new URLSearchParams(hash.slice(path.length + 1)).getAll("invite");
    return { invite: tokens.length === 1 ? tokens[0] : "" };
}

function AccountPage({ title, description, children }) {
    const heading = useRef(null);
    useEffect(() => {
        if (document.activeElement === document.body) heading.current?.focus({ preventScroll: true });
    }, [title]);
    return html`<main class="account-gate" aria-labelledby="account-title">
      <div class="account-layout">
        <header class="account-brand">
          <div class="account-brand-lockup">
            <span class="account-brand-icon"><${BusIcon} size=${26} /></span>
            <div>车来了<span>开放版 · 网页公交</span></div>
          </div>
          <p class="account-brand-headline">查公交，<br />少等一会儿。</p>
          <ul class="account-route" aria-label="公交服务">
            <li>附近线路</li><li>实时到站</li><li>到站提醒</li>
          </ul>
        </header>
        <section class="account-panel" aria-labelledby="account-title">
          <h1 id="account-title" ref=${heading} tabindex="-1">${title}</h1>
          <p class="account-description">${description}</p>
          ${children}
        </section>
      </div>
    </main>`;
}

function CredentialsForm({ invite, onAuthenticate }) {
    const isRegistration = invite !== null;
    const action = isRegistration ? "register" : "login";
    const [error, setError] = useState(null);
    const [busy, setBusy] = useState(false);
    const [showPassword, setShowPassword] = useState(false);
    const submitting = useRef(false);
    const usernameRef = useRef(null);
    const passwordRef = useRef(null);
    const errorRef = useRef(null);
    const wrongPassword = action === "login" && error?.status === 401;
    const nameTaken = action === "register" && error?.status === 409;
    const passwordInvalid = wrongPassword || error?.field === "password";

    useEffect(() => {
        if (!error) return;
        const target = nameTaken ? usernameRef : passwordInvalid ? passwordRef : errorRef;
        target.current?.focus();
    }, [error, nameTaken, passwordInvalid]);

    async function submit(event) {
        event.preventDefault();
        if (submitting.current) return;
        const data = new FormData(event.currentTarget);
        const fields = { username: data.get("username"), password: data.get("password") };
        if (isRegistration) {
            if ([...fields.password].length < 15 || new TextEncoder().encode(fields.password).length > 1024) {
                setError({ field: "password", message: "密码至少需要 15 个字符，且 UTF-8 编码不可超过 1024 字节。" });
                return;
            }
            fields.invite = invite;
        }
        submitting.current = true;
        setBusy(true);
        setError(null);
        setShowPassword(false);
        try {
            await onAuthenticate(action, fields);
        } catch (err) {
            setError(err);
        } finally {
            submitting.current = false;
            setBusy(false);
        }
    }

    return html`<form class="account-form" id="account-${action}-form" method="POST" action="/api/account/${action}" aria-labelledby="account-title" onSubmit=${submit}>
      <div class="account-input-group">
        <label for="account-username">用户名</label>
        <input ref=${usernameRef} class="account-input" id="account-username" name="username" type="text" autocomplete="username"
          autocapitalize="none" autocorrect="off" spellcheck="false" enterkeyhint="next" required
          pattern=${isRegistration ? "[A-Za-z0-9][A-Za-z0-9._\\-]{2,31}" : undefined}
          aria-invalid=${wrongPassword || nameTaken ? "true" : undefined}
          aria-describedby=${[isRegistration && "account-username-hint", (wrongPassword || nameTaken) && "account-form-error"].filter(Boolean).join(" ") || undefined}
          onInput=${() => setError(null)} />
        ${isRegistration ? html`<small id="account-username-hint">3–32 个字母（A–Z）、数字、点、下划线或连字符，以字母或数字开头。</small>` : null}
      </div>
      <div class="account-input-group">
        <label for="account-password">${isRegistration ? "设置密码" : "密码"}</label>
        <div class="account-password-control">
          <input ref=${passwordRef} class="account-input" id="account-password" name="password" type=${showPassword ? "text" : "password"}
            autocomplete=${isRegistration ? "new-password" : "current-password"} autocapitalize="none" autocorrect="off" spellcheck="false"
            enterkeyhint="done" required minlength=${isRegistration ? 15 : undefined} maxlength=${isRegistration ? 1024 : undefined}
            aria-invalid=${passwordInvalid ? "true" : undefined}
            aria-describedby=${[isRegistration && "account-password-hint", passwordInvalid && "account-form-error"].filter(Boolean).join(" ") || undefined}
            onInput=${() => setError(null)} />
          <button class="account-password-toggle" type="button" aria-controls="account-password"
            aria-pressed=${String(showPassword)} onClick=${() => setShowPassword(!showPassword)}>显示密码</button>
        </div>
        ${isRegistration ? html`<small id="account-password-hint">至少 15 个字符。可使用密码管理器生成密码。</small>` : null}
      </div>
      <p class="account-error" id="account-form-error" ref=${errorRef} tabindex="-1" role="alert">${error ? error.field ? error.message : accountErrorText(error, action) : ""}</p>
      <button class="account-button account-button-primary" type="submit" disabled=${busy}>
        ${busy ? (isRegistration ? "正在创建账号…" : "正在登录…") : (isRegistration ? "创建账号" : "登录")}
      </button>
    </form>`;
}

export function AccountGate({ App }) {
    const secure = accountTransportAllowed();
    const [session, setSession] = useState({ phase: "checking", user: null });
    const [hash, setHash] = useState(location.hash);
    const [logoutBusy, setLogoutBusy] = useState(false);
    const [logoutError, setLogoutError] = useState("");
    const user = useRef(null);
    const currentRead = useRef(null);
    const writing = useRef(false);
    const announce = useRef(() => {});
    const lastTransitHash = useRef(invitationRoute(location.hash) ? "#/near" : location.hash);
    const registration = invitationRoute(hash);

    const applySession = useCallback((next, phase) => {
        const previous = user.current;
        if (previous?.id !== next?.id || previous?.admin !== next?.admin || previous?.username !== next?.username) {
            setBrowserAccount(next);
            user.current = next;
        }
        setSession({ phase, user: next });
    }, []);

    const cancelCheck = useCallback(() => {
        currentRead.current?.abort();
        currentRead.current = null;
    }, []);

    const checkSession = useCallback(async ({ showLoading = false } = {}) => {
        if (currentRead.current || writing.current || !secure) return;
        if (showLoading && !user.current) setSession({ phase: "checking", user: null });
        const controller = new AbortController();
        currentRead.current = controller;
        try {
            const verified = await accountHttp.session(controller.signal);
            if (currentRead.current === controller) applySession(verified, "active");
        } catch (error) {
            if (currentRead.current !== controller) return;
            if (error.status === 401) applySession(null, "signed-out");
            else if (!user.current) applySession(null, "unavailable");
        } finally {
            if (currentRead.current === controller) currentRead.current = null;
        }
    }, [applySession, secure]);

    const recheck = useCallback(() => { void checkSession(); }, [checkSession]);

    useEffect(() => {
        const updateHash = () => {
            if (!invitationRoute(location.hash)) lastTransitHash.current = location.hash;
            setHash(location.hash);
        };
        window.addEventListener("hashchange", updateHash);
        return () => window.removeEventListener("hashchange", updateHash);
    }, []);

    useEffect(() => {
        if (!secure) return;
        recheck();
        const onVisible = () => { if (document.visibilityState === "visible") recheck(); };
        const onPageShow = (event) => { if (event.persisted) recheck(); };
        const onChanged = () => {
            if (writing.current) return; // The mutation is followed by a fresh session check or logout.
            cancelCheck();
            // An explicit same-origin tab signal means the cookie may belong to a different
            // user. Hide and clear the mounted scope until the server verifies it again.
            if (user.current) applySession(null, "checking");
            recheck();
        };
        const onStorage = (event) => { if (event.key === accountSignalKey && event.newValue) onChanged(); };
        let channel;
        try { channel = new BroadcastChannel(accountSignalKey); } catch { /* storage fallback */ }
        if (channel) channel.onmessage = (event) => { if (event.data === "changed") onChanged(); };
        announce.current = () => {
            try {
                if (channel) channel.postMessage("changed");
                else {
                    localStorage.setItem(accountSignalKey, "changed");
                    localStorage.removeItem(accountSignalKey);
                }
            } catch { /* focus/visibility also revalidate */ }
        };
        window.addEventListener("storage", onStorage);
        window.addEventListener("focus", recheck);
        window.addEventListener("pageshow", onPageShow);
        window.addEventListener("online", recheck);
        window.addEventListener(sessionEvent, recheck);
        document.addEventListener("visibilitychange", onVisible);
        return () => {
            cancelCheck();
            channel?.close();
            announce.current = () => {};
            window.removeEventListener("storage", onStorage);
            window.removeEventListener("focus", recheck);
            window.removeEventListener("pageshow", onPageShow);
            window.removeEventListener("online", recheck);
            window.removeEventListener(sessionEvent, recheck);
            document.removeEventListener("visibilitychange", onVisible);
        };
    }, [applySession, cancelCheck, recheck, secure]);

    function leaveInvitation(event) {
        event?.preventDefault();
        const next = lastTransitHash.current;
        history.replaceState(history.state, "", location.pathname + location.search + next);
        setHash(location.hash);
    }

    async function authenticate(action, fields) {
        if (writing.current) return;
        writing.current = true;
        cancelCheck();
        try {
            await accountHttp[action](fields);
            if (action === "register" && invitationRoute(location.hash)) leaveInvitation();
            announce.current();
        } finally {
            writing.current = false;
        }
        await checkSession({ showLoading: true });
    }

    async function logout() {
        if (writing.current) return;
        writing.current = true;
        cancelCheck();
        setLogoutBusy(true);
        setLogoutError("");
        let needsCheck = false;
        try {
            await accountHttp.logout(user.current?.id);
        } catch (error) {
            if (error.status !== 401) {
                setLogoutError(accountErrorText(error, "logout"));
                return;
            }
            needsCheck = true;
        } finally {
            writing.current = false;
            setLogoutBusy(false);
        }
        if (needsCheck) {
            applySession(null, "checking");
            await checkSession({ showLoading: true });
        } else {
            applySession(null, "signed-out");
            announce.current();
        }
    }

    if (!secure) return html`<${AccountPage} title="需要安全连接" description="为保护账号密码，请使用 HTTPS 打开本网站。本机开发可使用 HTTP 回环地址。" />`;
    if (session.phase === "checking") return html`<${AccountPage} title="正在检查登录状态" description="正在连接服务器，请稍候。"><progress class="account-progress" aria-label="正在检查登录状态" /></>`;
    if (session.phase === "unavailable") return html`<${AccountPage} title="暂时无法确认登录状态" description="请检查网络连接后重试，确认登录后才能查询公交。">
      <button class="account-button account-button-primary" type="button" onClick=${() => void checkSession({ showLoading: true })}>重试</button>
    </>`;
    if (registration) {
        const link = html`<a class="account-link" href=${lastTransitHash.current || "/"} onClick=${leaveInvitation}>${session.user ? "返回公交应用" : "返回登录"}</a>`;
        if (!registration.invite) return html`<${AccountPage} title="需要邀请链接" description="注册仅限受邀用户。请向管理员索取有效链接。">${link}</>`;
        if (session.user) return html`<${AccountPage} title="使用邀请链接" description="你已登录当前账号。请先退出，再使用此邀请创建新账号。">
          <p class="account-error" role="alert">${logoutError}</p>
          <button class="account-button account-button-primary" type="button" disabled=${logoutBusy} onClick=${logout}>${logoutBusy ? "正在退出…" : "退出当前账号"}</button>
          ${link}
        </>`;
        return html`<${AccountPage} title="通过邀请注册" description="邀请链接仅可使用一次，生成后 24 小时失效。">
          <${CredentialsForm} key=${registration.invite} invite=${registration.invite} onAuthenticate=${authenticate} />
          ${link}
        </>`;
    }
    if (session.user) return html`<${App} key=${session.user.id} account=${session.user} onLogout=${logout} logoutBusy=${logoutBusy} logoutError=${logoutError} onSessionChange=${recheck} />`;
    return html`<${AccountPage} title="登录" description="登录后查看附近线路、实时公交和到站提醒。">
      <${CredentialsForm} key="login" invite=${null} onAuthenticate=${authenticate} />
      <p class="account-help">新用户请联系管理员获取邀请链接。</p>
    </>`;
}
