import { api, state } from "../runtime.js";
import {
  icon, esc, toast, setBusy, showFormError, hideFormError, bindCopyButtons, initials, openModal, showCredentials, confirmDialog, fmtDateTime,
} from "../ui.js";

const ENV_SNIPPET = `# /etc/vpsdeck/vpsdeck.env
VPSDECK_ADDR=:8080
VPSDECK_DATA_DIR=/var/lib/vpsdeck
VPSDECK_WEB_ROOT=/var/www/vpsdeck
VPSDECK_CADDYFILE=/etc/caddy/Caddyfile
VPSDECK_CADDY_SITES_DIR=/etc/caddy/vpsdeck
VPSDECK_DNS_ZONES_DIR=/var/lib/bind/vpsdeck
VPSDECK_DNS_CONF_DIR=/etc/bind/vpsdeck
# VPSDECK_DRY_RUN=1   # generate configs without reloading services`;

function kvRows(s) {
  const rows = [
    ["Panel version", s.version],
    ["Listen address", s.addr],
    ["Data directory", s.data_dir],
    ["Website root", s.web_root],
    ["Caddyfile", s.caddyfile],
    ["Caddy site directory", s.caddy_sites_dir],
    ["BIND zone directory", s.dns_zones_dir],
    ["BIND config directory", s.dns_conf_dir],
    ["Mail container", s.mail_container],
    ["Dry-run mode", s.dry_run ? "enabled" : "disabled"],
    ["External site roots", s.allow_external_dirs ? "allowed" : "blocked (web root only)"],
  ];
  return rows.map(([k, v]) => `<div class="kv-row"><span class="kv-key">${esc(k)}</span><span class="kv-val">${esc(v)}</span></div>`).join("");
}

const TOKEN_SCOPES = {
  read: { label: "Read-only", badge: "badge-teal", desc: "GET access to all panel data" },
  sites: { label: "Sites", badge: "badge-blue", desc: "Websites, files, domains, DNS, cron, apps" },
  backups: { label: "Backups", badge: "badge-amber", desc: "Create, download, restore, off-site backups" },
  cloud: { label: "Cloud", badge: "badge-violet", desc: "Cloudflare, cloud providers, remote servers" },
};

function scopesBadges(scopes) {
  const list = Array.isArray(scopes) ? scopes : [];
  if (!list.length) return `<span class="muted">—</span>`;
  return `<div class="row wrap" style="gap:4px">${list.map((s) => { const info = TOKEN_SCOPES[s]; return `<span class="badge ${info?.badge || "badge-mono"}" title="${esc(info?.desc || s)}">${esc(info?.label || s)}</span>`; }).join("")}</div>`;
}

function sessionsHTML(items, canViewAll) {
  if (!items || items.length === 0) return `<p class="form-note">No active sessions.</p>`;
  return `<div class="table-wrap" style="border:1px solid var(--line);border-radius:10px"><table class="data">
    <thead><tr>${canViewAll ? "<th>User</th>" : ""}<th>Device / browser</th><th>IP address</th><th>Signed in</th><th>Expires</th><th class="right">Actions</th></tr></thead>
    <tbody>${items.map((s) => `<tr>
      ${canViewAll ? `<td><span class="cell-title">${esc(s.username)}</span></td>` : ""}
      <td><span class="mono" style="font-size:11px;display:block;max-width:300px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap" title="${esc(s.user_agent || "")}">${esc(s.user_agent || "Unknown device")}</span></td>
      <td><code class="mono">${esc(s.ip || "—")}</code></td>
      <td><span class="muted nowrap">${esc(fmtDateTime(s.created_at))}</span></td>
      <td><span class="muted nowrap">${esc(fmtDateTime(s.expires_at))}</span></td>
      <td><div class="row-actions">${s.current ? `<span class="badge badge-green">This device</span>` : `<button type="button" class="btn btn-sm" data-session-revoke="${esc(s.id)}" data-session-user="${esc(s.username)}">Revoke</button>`}</div></td>
    </tr>`).join("")}</tbody></table></div>`;
}

function tokensHTML(items) {
  if (!items || items.length === 0) return `<p class="form-note">No API tokens yet. Tokens are shown once at creation and stored only as SHA-256 hashes.</p>`;
  return `<div class="table-wrap" style="border:1px solid var(--line);border-radius:10px"><table class="data">
    <thead><tr><th>Name</th><th>Token prefix</th><th>Permissions</th><th>Created</th><th>Last used</th><th>Expires</th><th class="right">Actions</th></tr></thead>
    <tbody>${items.map((t) => `<tr>
      <td><span class="cell-title">${esc(t.name)}</span></td>
      <td><code class="mono">vpsd_${esc(t.prefix)}…</code></td>
      <td>${scopesBadges(t.scopes)}</td>
      <td><span class="muted nowrap">${esc(fmtDateTime(t.created_at))}</span></td>
      <td><span class="muted nowrap">${t.last_used_at ? esc(fmtDateTime(t.last_used_at)) : "Never"}</span></td>
      <td><span class="muted nowrap">${t.expires_at ? esc(fmtDateTime(t.expires_at)) : "Never"}</span></td>
      <td><div class="row-actions"><button type="button" class="btn btn-sm btn-icon btn-ghost" data-token-delete="${t.id}" data-token-name="${esc(t.name)}" title="Revoke token" aria-label="Revoke token ${esc(t.name)}" style="color:var(--red)">${icon("trash")}</button></div></td>
    </tr>`).join("")}</tbody>
  </table></div>`;
}

export async function render(view) {
  const [s, tfa, tokenData, sessionData] = await Promise.all([api("/settings"), api("/auth/2fa"), api("/tokens"), api("/sessions")]);
  const tokens = tokenData.items || [];
  const sessions = sessionData.items || [];
  const canViewAllSessions = Boolean(sessionData.can_view_all);
  const u = state.user || {};
  const theme = document.documentElement.getAttribute("data-theme") === "dark" ? "dark" : "light";
  view.innerHTML = `
    <div class="page-head">
      <div><h1>Settings</h1><p class="page-sub">Your profile, password, appearance and the server paths VPSDeck is wired to.</p></div>
    </div>
    <div class="grid-2">
      <div class="stack">
        <section class="panel">
          <div class="panel-head"><div class="panel-title-row"><div class="panel-title">Profile</div><div class="panel-sub">How your name appears in the panel and audit log</div></div></div>
          <div class="panel-body">
            <form id="profile-form" novalidate>
              <div class="form-error" id="profile-error" role="alert"></div>
              <div class="form-grid">
                <div class="field"><label for="pf-name">Full name</label><input class="input" id="pf-name" value="${esc(u.name || "")}" maxlength="80" autocomplete="name"></div>
                <div class="field"><label for="pf-email">Email</label><input class="input" id="pf-email" type="email" value="${esc(u.email || "")}" autocomplete="email"></div>
                <div class="field span-2"><label for="pf-username">Username</label><input class="input mono" id="pf-username" value="${esc(u.username || "")}" disabled><div class="hint">The username is fixed after setup.</div></div>
              </div>
              <div class="form-actions" style="margin-top:16px"><button type="submit" class="btn btn-primary" id="profile-save">Save profile</button></div>
            </form>
          </div>
        </section>

        <section class="panel">
          <div class="panel-head"><div class="panel-title-row"><div class="panel-title">Password</div><div class="panel-sub">Use at least 12 characters. Changing it signs out your other sessions.</div></div></div>
          <div class="panel-body">
            <form id="password-form" novalidate>
              <div class="form-error" id="password-error" role="alert"></div>
              <div class="form-grid one">
                <div class="field"><label for="pw-current">Current password</label><input class="input" id="pw-current" type="password" autocomplete="current-password"></div>
                <div class="form-grid">
                  <div class="field"><label for="pw-new">New password</label><input class="input" id="pw-new" type="password" autocomplete="new-password"></div>
                  <div class="field"><label for="pw-confirm">Confirm new password</label><input class="input" id="pw-confirm" type="password" autocomplete="new-password"></div>
                </div>
              </div>
              <div class="form-actions" style="margin-top:16px"><button type="submit" class="btn btn-primary" id="password-save">Update password</button></div>
            </form>
          </div>
        </section>

        <section class="panel" id="twofa-panel">
          <div class="panel-head"><div class="panel-title-row"><div class="panel-title">Two-factor authentication</div><div class="panel-sub">Protect sign-in with a TOTP authenticator app and one-time recovery codes</div></div><span class="badge ${tfa.enabled ? "badge-green" : "badge-amber"}">${tfa.enabled ? "Enabled" : "Disabled"}</span></div>
          <div class="panel-body">
            <p class="form-note" style="line-height:1.55">${tfa.enabled ? `Two-factor authentication is active for <strong>${esc(u.username || "your account")}</strong>. You will need a 6-digit code from your authenticator app (or a recovery code) each time you sign in.${tfa.recovery_codes_remaining ? ` Recovery codes remaining: <strong>${tfa.recovery_codes_remaining}</strong>.` : " No recovery codes remain — consider disabling and re-enrolling to get new codes."}` : "Add a 6-digit TOTP code from Google Authenticator, Bitwarden, 1Password, Aegis or any compatible app. Recovery codes let you sign in if you lose your device."}</p>
            <div class="row wrap" style="margin-top:12px;gap:8px">
              ${tfa.enabled ? `<button type="button" class="btn btn-sm" data-2fa-disable>${icon("shield")}Disable 2FA</button>` : `<button type="button" class="btn btn-sm btn-primary" data-2fa-setup>${icon("lock")}Set up 2FA</button>`}
            </div>
            ${tfa.is_admin ? `<div class="sec-rule" style="margin-top:14px;gap:10px">
              <label class="check" style="flex:1"><input type="checkbox" id="tfa-require-admins" ${tfa.required_for_admins ? "checked" : ""}><span class="check-text"><span>Require two-factor authentication for all administrators</span><span class="check-sub">Administrators without 2FA set it up at their next sign-in. Your own account must have 2FA enabled to turn this on.</span></span></label>
              <button type="button" class="btn btn-sm" data-2fa-require-save>${icon("save")}Save</button>
            </div>` : ""}
          </div>
        </section>

        <section class="panel" id="tokens-panel">
          <div class="panel-head"><div class="panel-title-row"><div class="panel-title">API tokens</div><div class="panel-sub">Bearer tokens for automation and scripts — scoped to the permissions you choose, further limited by your role (${esc((u.role || "admin").toLowerCase())})</div></div><span class="badge badge-mono">${tokens.length} token${tokens.length === 1 ? "" : "s"}</span></div>
          <div class="panel-body">
            <div class="row wrap" style="margin-bottom:12px;gap:8px">
              <button type="button" class="btn btn-sm btn-primary" data-token-create>${icon("plus")}Create API token</button>
              <span class="form-note">Send as <code>Authorization: Bearer vpsd_…</code>. Scopes control which endpoints the token can use; revoke here at any time.</span>
            </div>
            ${tokensHTML(tokens)}
          </div>
        </section>

        <section class="panel" id="sessions-panel">
          <div class="panel-head"><div class="panel-title-row"><div class="panel-title">Active sessions</div><div class="panel-sub">${canViewAllSessions ? "Signed-in browsers and devices across all users" : "Your signed-in browsers and devices"}</div></div><span class="badge badge-mono">${sessions.length} active</span></div>
          <div class="panel-body">
            <div class="row wrap" style="margin-bottom:12px;gap:8px">
              <button type="button" class="btn btn-sm" data-sessions-revoke-others>${icon("logout")}Sign out other sessions</button>
              <span class="form-note">Revoking a session signs that browser/device out immediately.</span>
            </div>
            ${sessionsHTML(sessions, canViewAllSessions)}
          </div>
        </section>

        <section class="panel">
          <div class="panel-head"><div class="panel-title-row"><div class="panel-title">Appearance</div><div class="panel-sub">Your choice is saved in this browser</div></div></div>
          <div class="panel-body">
            <div class="theme-choices">
              <button type="button" class="theme-choice ${theme === "light" ? "active" : ""}" data-set-theme="light"><div class="theme-preview"><div class="tp-side"></div><div class="tp-body"><i></i><i></i><i></i></div></div><b>${icon("sun")}Light</b><span>Cool mist canvas with an ink sidebar.</span></button>
              <button type="button" class="theme-choice dark ${theme === "dark" ? "active" : ""}" data-set-theme="dark"><div class="theme-preview"><div class="tp-side" style="background:#07131b"></div><div class="tp-body"><i></i><i></i><i></i></div></div><b>${icon("moon")}Dark</b><span>Low-light teal and ink for late shifts.</span></button>
            </div>
          </div>
        </section>
      </div>

      <div class="stack">
        <section class="panel">
          <div class="panel-head"><div class="panel-title-row"><div class="panel-title">Server paths</div><div class="panel-sub">Read-only values from the running service</div></div>${s.dry_run ? `<span class="badge badge-amber">Dry-run</span>` : `<span class="badge badge-green">Live</span>`}</div>
          <div class="panel-body"><div class="kv-list">${kvRows(s)}</div></div>
          <div class="panel-foot">${icon("info")}<span>These come from environment variables. Edit them in the service environment file and restart VPSDeck to change a path.</span></div>
        </section>
        <section class="panel">
          <div class="panel-head"><div class="panel-title-row"><div class="panel-title">Configuration reference</div><div class="panel-sub">Defaults used by <code>vpsdeck serve</code></div></div><button type="button" class="btn btn-sm" data-copy="${esc(ENV_SNIPPET)}">${icon("copy")}Copy</button></div>
          <div class="panel-body"><pre class="code-block" style="max-height:none">${esc(ENV_SNIPPET)}</pre></div>
        </section>
      </div>
    </div>`;

  bindCopyButtons(view);

  // Theme cards
  view.querySelectorAll("[data-set-theme]").forEach((btn) => btn.addEventListener("click", () => {
    const next = btn.dataset.setTheme;
    document.documentElement.setAttribute("data-theme", next);
    try { localStorage.setItem("vpsdeck_theme", next); } catch (err) { /* ignore */ }
    view.querySelectorAll("[data-set-theme]").forEach((b) => b.classList.toggle("active", b.dataset.setTheme === next));
    document.querySelectorAll("[data-theme-toggle]").forEach((b) => { b.innerHTML = icon(next === "dark" ? "sun" : "moon"); });
    toast(`${next === "dark" ? "Dark" : "Light"} theme applied.`, "success", 1600);
  }));

  // Profile
  const profileForm = view.querySelector("#profile-form");
  const profileErr = view.querySelector("#profile-error");
  const profileSave = view.querySelector("#profile-save");
  profileForm.addEventListener("submit", async (e) => {
    e.preventDefault();
    hideFormError(profileErr);
    const payload = { name: view.querySelector("#pf-name").value.trim(), email: view.querySelector("#pf-email").value.trim() };
    if (!payload.name) return showFormError(profileErr, "Enter your name.");
    if (!payload.email) return showFormError(profileErr, "Enter your email address.");
    setBusy(profileSave, true, "Saving…");
    try {
      const res = await api("/auth/profile", { method: "PUT", body: payload });
      if (res.user) {
        state.user = { ...state.user, ...res.user };
        const nameEl = document.getElementById("side-user-name");
        const avEl = document.getElementById("side-avatar");
        if (nameEl) nameEl.textContent = res.user.name || res.user.username;
        if (avEl) avEl.textContent = initials(res.user.name || res.user.username);
      }
      toast(res.message || "Profile saved.");
    } catch (err) {
      showFormError(profileErr, err.message);
    } finally {
      setBusy(profileSave, false);
    }
  });

  // Password
  const pwForm = view.querySelector("#password-form");
  const pwErr = view.querySelector("#password-error");
  const pwSave = view.querySelector("#password-save");
  pwForm.addEventListener("submit", async (e) => {
    e.preventDefault();
    hideFormError(pwErr);
    const current = view.querySelector("#pw-current").value;
    const next = view.querySelector("#pw-new").value;
    const confirm = view.querySelector("#pw-confirm").value;
    if (!current) return showFormError(pwErr, "Enter your current password.");
    if (next.length < 12) return showFormError(pwErr, "Use a new password with at least 12 characters.");
    if (next !== confirm) return showFormError(pwErr, "The new passwords do not match.");
    setBusy(pwSave, true, "Updating password…");
    try {
      const res = await api("/auth/password", { method: "POST", body: { current_password: current, new_password: next } });
      pwForm.reset();
      toast(res.message || "Password updated.");
    } catch (err) {
      showFormError(pwErr, err.message);
    } finally {
      setBusy(pwSave, false);
    }
  });

  // Two-factor authentication + API tokens (bind once per view; re-renders keep the same element)
  if (!view.dataset.settingsActionsBound) {
    view.dataset.settingsActionsBound = "1";
    view.addEventListener("click", async (e) => {
      const btn = e.target.closest("button");
      if (!btn) return;
      if (btn.matches("[data-2fa-setup]")) await open2FASetup(view);
      if (btn.matches("[data-2fa-disable]")) await open2FADisable(view);
      if (btn.matches("[data-2fa-require-save]")) {
        const box = view.querySelector("#tfa-require-admins");
        setBusy(btn, true, "Saving…");
        try {
          const res = await api("/auth/2fa/require", { method: "PUT", body: { required: box.checked } });
          toast(res.message || "Two-factor policy updated.");
          await render(view);
        } catch (ex) { setBusy(btn, false); toast(ex.message, "error"); }
        return;
      }
      if (btn.matches("[data-token-create]")) openTokenCreate(view);
      if (btn.matches("[data-token-delete]")) await deleteToken(view, btn.dataset.tokenDelete, btn.dataset.tokenName);
      if (btn.matches("[data-session-revoke]")) await revokeSession(view, btn.dataset.sessionRevoke, btn.dataset.sessionUser);
      if (btn.matches("[data-sessions-revoke-others]")) await revokeOtherSessions(view);
    });
  }
}

function openTokenCreate(view) {
  const body = `<form id="token-form" novalidate>
    <div class="form-error" id="token-error" role="alert"></div>
    <div class="field"><label for="tok-name">Token name</label><input class="input" id="tok-name" maxlength="60" placeholder="e.g. deploy script, monitoring" autocomplete="off"><div class="hint">A label to recognise where this token is used.</div></div>
    <div class="field"><label for="tok-expires">Expires</label><select class="input" id="tok-expires"><option value="30">30 days</option><option value="90" selected>90 days</option><option value="365">1 year</option><option value="0">Never</option></select></div>
    <div class="field"><span class="field-label">Permissions</span>
      <div class="stack" style="gap:8px;margin-top:6px">
        ${Object.entries(TOKEN_SCOPES).map(([id, info]) => `<label class="check"><input type="checkbox" name="tok-scope" value="${id}" ${id === "read" ? "checked" : ""}><span><strong>${esc(info.label)}</strong> — ${esc(info.desc)}</span></label>`).join("")}
      </div>
      <div class="hint">Choose at least one permission. Token access is also limited by your account role (viewer stays read-only).</div>
    </div>
  </form>`;
  const m = openModal({
    title: "Create API token",
    sub: "The token is shown once; copy it before closing the next dialog",
    body,
    footer: `<button type="button" class="btn" data-cancel>Cancel</button><button type="button" class="btn btn-primary" id="tok-save">${icon("plus")}Create token</button>`,
  });
  const err = m.bodyEl.querySelector("#token-error");
  const save = m.footerEl.querySelector("#tok-save");
  m.footerEl.querySelector("[data-cancel]").addEventListener("click", m.close);
  setTimeout(() => m.bodyEl.querySelector("#tok-name").focus(), 60);
  save.addEventListener("click", async () => {
    hideFormError(err);
    const name = m.bodyEl.querySelector("#tok-name").value.trim();
    if (!name) { showFormError(err, "Enter a name for the token."); return; }
    const scopes = [...m.bodyEl.querySelectorAll('input[name="tok-scope"]:checked')].map((x) => x.value);
    if (!scopes.length) { showFormError(err, "Select at least one permission."); return; }
    setBusy(save, true, "Creating…");
    try {
      const res = await api("/tokens", { method: "POST", body: { name, expires_days: Number(m.bodyEl.querySelector("#tok-expires").value), scopes } });
      m.close();
      await render(view);
      showCredentials({
        title: "API token created",
        sub: "Copy this token now — it will not be shown again.",
        rows: [{ label: "Name", value: res.item?.name || name }, { label: "Token", value: res.token }],
        note: "Use it as: Authorization: Bearer <token>. It has the same permissions as your account role and can be revoked in Settings.",
      });
    } catch (e) {
      setBusy(save, false);
      showFormError(err, e.message || "Could not create the token.");
    }
  });
}

async function revokeSession(view, id, username) {
  const ok = await confirmDialog({
    title: "Revoke session?",
    message: `Sign out this session${username ? ` for <strong>${esc(username)}</strong>` : ""}? That browser/device will need to sign in again immediately.`,
    confirmText: "Revoke session",
    danger: true,
  });
  if (!ok) return;
  try {
    const res = await api(`/sessions/${id}`, { method: "DELETE" });
    toast(res.message || "Session revoked.");
    await render(view);
  } catch (e) {
    toast(e.message || "Could not revoke session.", "error");
  }
}

async function revokeOtherSessions(view) {
  const ok = await confirmDialog({
    title: "Sign out other sessions?",
    message: "All other signed-in browsers/devices for your account will be signed out. Your current session stays active.",
    confirmText: "Sign out others",
    danger: true,
  });
  if (!ok) return;
  try {
    const res = await api("/sessions/revoke-others", { method: "POST", body: {} });
    toast(res.message || "Other sessions signed out.");
    await render(view);
  } catch (e) {
    toast(e.message || "Could not revoke other sessions.", "error");
  }
}

async function deleteToken(view, id, name) {
  const ok = await confirmDialog({
    title: "Revoke API token?",
    message: `Revoke <strong>${esc(name || "this token")}</strong>? Any script or integration using it will stop working immediately.`,
    confirmText: "Revoke token",
    danger: true,
  });
  if (!ok) return;
  try {
    const res = await api(`/tokens/${id}`, { method: "DELETE" });
    toast(res.message || "API token revoked.");
    await render(view);
  } catch (e) {
    toast(e.message || "Could not revoke token.", "error");
  }
}

async function open2FASetup(view) {
  let setup;
  try {
    setup = await api("/auth/2fa/setup", { method: "POST", body: {} });
  } catch (err) {
    toast(err.message || "Could not start two-factor setup.", "error");
    return;
  }
  const body = `<div class="form-error" id="tfa-error" role="alert"></div>
    <div class="tfa-setup-top">
      <div class="tfa-qr-box">${setup.qr_data_url ? `<img class="tfa-qr" src="${esc(setup.qr_data_url)}" alt="Two-factor authentication QR code" width="200" height="200">` : ""}</div>
      <div>
        <p class="form-note" style="line-height:1.55;margin:0 0 8px"><strong>1. Scan this QR code</strong> with Google Authenticator, Bitwarden, 1Password, Aegis or another TOTP app.</p>
        <p class="form-note" style="line-height:1.55;margin:0">No camera? Choose <strong>Enter a setup key</strong> in the app and use the secret below (time-based, 6 digits, 30 seconds).</p>
      </div>
    </div>
    <div class="creds-box" style="margin:10px 0">
      <div class="cred-row"><span>Account</span><code>${esc(setup.issuer)}:${esc(setup.account)}</code></div>
      <div class="cred-row"><span>Secret</span><code>${esc(setup.secret)}</code><button type="button" class="btn btn-sm" data-copy="${esc(setup.secret)}">${icon("copy")}Copy</button></div>
    </div>
    <details style="margin-bottom:12px"><summary class="form-note" style="cursor:pointer">Show otpauth:// URI</summary><code style="display:block;word-break:break-all;font-size:11px;margin-top:6px">${esc(setup.otpauth_uri)}</code></details>
    <div class="field"><label for="tfa-setup-code">2. Enter the 6-digit code shown in the app</label><input class="input mono" id="tfa-setup-code" inputmode="numeric" maxlength="6" autocomplete="one-time-code" placeholder="123456" spellcheck="false"></div>`;
  const m = openModal({
    title: "Set up two-factor authentication",
    sub: "Scan the QR code with your authenticator app, then confirm a code",
    size: "wide",
    body,
    footer: `<button type="button" class="btn" data-cancel>Cancel</button><button type="button" class="btn btn-primary" id="tfa-enable">${icon("shield")}Enable 2FA</button>`,
  });
  bindCopyButtons(m.bodyEl);
  const err = m.bodyEl.querySelector("#tfa-error");
  const codeInput = m.bodyEl.querySelector("#tfa-setup-code");
  const save = m.footerEl.querySelector("#tfa-enable");
  m.footerEl.querySelector("[data-cancel]").addEventListener("click", m.close);
  setTimeout(() => codeInput.focus(), 60);
  save.addEventListener("click", async () => {
    hideFormError(err);
    const code = codeInput.value.replace(/\s+/g, "");
    if (!/^\d{6}$/.test(code)) { showFormError(err, "Enter the 6-digit code from your authenticator app."); codeInput.focus(); return; }
    setBusy(save, true, "Verifying…");
    try {
      const res = await api("/auth/2fa/enable", { method: "POST", body: { code } });
      m.close();
      if (state.user) state.user.two_factor_enabled = true;
      await render(view);
      showCredentials({
        title: "Two-factor authentication enabled",
        sub: "Save these recovery codes somewhere safe. Each code works once if you lose access to your authenticator app.",
        rows: (res.recovery_codes || []).map((c, i) => ({ label: `Recovery code ${i + 1}`, value: c })),
        note: "You will be asked for a 6-digit authenticator code (or one recovery code) each time you sign in.",
      });
    } catch (e) {
      setBusy(save, false);
      showFormError(err, e.message || "Could not enable two-factor authentication.");
    }
  });
}

async function open2FADisable(view) {
  const body = `<div class="form-error" id="tfa-disable-error" role="alert"></div>
    <p class="form-note" style="line-height:1.55;margin-bottom:12px">Confirm your current password and a valid 6-digit authenticator code (or a recovery code) to turn off two-factor authentication.</p>
    <div class="form-grid">
      <div class="field"><label for="tfa-disable-pw">Current password</label><input class="input" id="tfa-disable-pw" type="password" autocomplete="current-password"></div>
      <div class="field"><label for="tfa-disable-code">Authentication or recovery code</label><input class="input mono" id="tfa-disable-code" inputmode="text" autocomplete="one-time-code" placeholder="123456 or XXXXX-XXXXX" spellcheck="false"></div>
    </div>`;
  const m = openModal({
    title: "Disable two-factor authentication",
    sub: "Your account will only require a password to sign in",
    body,
    footer: `<button type="button" class="btn" data-cancel>Cancel</button><button type="button" class="btn btn-danger" id="tfa-disable-save">${icon("shield")}Disable 2FA</button>`,
  });
  const err = m.bodyEl.querySelector("#tfa-disable-error");
  const pwInput = m.bodyEl.querySelector("#tfa-disable-pw");
  const codeInput = m.bodyEl.querySelector("#tfa-disable-code");
  const save = m.footerEl.querySelector("#tfa-disable-save");
  m.footerEl.querySelector("[data-cancel]").addEventListener("click", m.close);
  save.addEventListener("click", async () => {
    hideFormError(err);
    if (!pwInput.value) { showFormError(err, "Enter your current password."); pwInput.focus(); return; }
    if (!codeInput.value.trim()) { showFormError(err, "Enter a 6-digit code or recovery code."); codeInput.focus(); return; }
    setBusy(save, true, "Disabling…");
    try {
      const res = await api("/auth/2fa/disable", { method: "POST", body: { password: pwInput.value, code: codeInput.value.trim() } });
      m.close();
      if (state.user) state.user.two_factor_enabled = false;
      toast(res.message || "Two-factor authentication disabled.");
      await render(view);
    } catch (e) {
      setBusy(save, false);
      showFormError(err, e.message || "Could not disable two-factor authentication.");
    }
  });
}
