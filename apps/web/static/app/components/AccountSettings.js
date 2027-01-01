import { useRef, useState } from "preact/hooks";
import { html } from "../html.js";
import { accountErrorText, accountHttp } from "../lib/accountHttp.js";

const expiryFormat = new Intl.DateTimeFormat("zh-CN", {
    year: "numeric", month: "long", day: "numeric", hour: "2-digit", minute: "2-digit", timeZoneName: "short"
});

function InvitationPanel({ accountID, onSessionChange }) {
    const [invitation, setInvitation] = useState(null);
    const [creating, setCreating] = useState(false);
    const [error, setError] = useState("");
    const [feedback, setFeedback] = useState("");
    const busy = useRef(false);
    const urlField = useRef(null);

    async function createInvitation() {
        if (busy.current) return;
        busy.current = true;
        setCreating(true);
        setInvitation(null);
        setError("");
        setFeedback("");
        try {
            setInvitation(await accountHttp.invite(accountID));
            setFeedback("邀请链接已生成。");
        } catch (err) {
            setError(accountErrorText(err, "invite"));
            if (err.status === 401 || err.status === 403) onSessionChange();
        } finally {
            busy.current = false;
            setCreating(false);
        }
    }

    async function copyInvitation() {
        try {
            await navigator.clipboard.writeText(invitation.url);
            setFeedback("已复制邀请链接。");
        } catch {
            urlField.current?.focus();
            urlField.current?.select();
            setFeedback("无法自动复制，已选中链接，请手动复制。");
        }
    }

    return html`<section class="account-settings-invites" aria-labelledby="account-invites-title">
      <h3 id="account-invites-title">邀请注册</h3>
      <p>生成一次性邀请链接。链接生成后 24 小时失效，请只分享给受邀用户。</p>
      <button class="account-button account-button-primary" id="account-create-invite" type="button" disabled=${creating} onClick=${createInvitation}>
        ${creating ? "正在生成…" : "生成邀请链接"}
      </button>
      ${invitation ? html`<div class="account-invite-result">
        <label for="account-invite-url">邀请链接</label>
        <input ref=${urlField} class="account-input" id="account-invite-url" type="url" value=${invitation.url} readonly
          autocomplete="off" spellcheck="false" aria-describedby="account-invite-expiry" />
        <p id="account-invite-expiry">失效时间：<time datetime=${invitation.expiresAt}>${expiryFormat.format(new Date(invitation.expiresAt))}</time></p>
        <button class="account-button" id="account-copy-invite" type="button" onClick=${copyInvitation}>复制邀请链接</button>
      </div>` : null}
      <p class="account-error" role="alert">${error}</p>
      <p class="account-feedback" role="status">${feedback}</p>
    </section>`;
}

export function AccountSettings({ account, onLogout, logoutBusy, logoutError, onSessionChange }) {
    return html`<section class="card account-settings" aria-labelledby="account-settings-title">
      <h2 id="account-settings-title">账号</h2>
      <div class="account-settings-summary">
        <div class="account-settings-user">
          <span>当前登录</span>
          <strong>${account.username}</strong>
          ${account.admin ? html`<span class="account-role">管理员</span>` : null}
        </div>
        <button class="account-button" id="account-logout" type="button" disabled=${logoutBusy} onClick=${onLogout}>
          ${logoutBusy ? "正在退出…" : "退出登录"}
        </button>
      </div>
      <p class="account-error" role="alert">${logoutError}</p>
      ${account.admin ? html`<${InvitationPanel} accountID=${account.id} onSessionChange=${onSessionChange} />` : null}
    </section>`;
}
