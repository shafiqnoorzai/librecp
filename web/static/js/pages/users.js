import { api, state } from "../runtime.js";
import {
  icon, esc, toast, openModal, confirmDialog, setBusy, showFormError, hideFormError, fmtDateTime,
} from "../ui.js";

const ROLES = {
  admin: { label: "Administrator", desc: "Full access including users, security and updates", badge: "badge-teal" },
  operator: { label: "Operator", desc: "Manages websites, apps, backups and logs; cannot manage users or security", badge: "badge-blue" },
  viewer: { label: "Viewer", desc: "Read-only access; can manage own profile, 2FA and tokens", badge: "badge-amber" },
};

let viewEl = null;
let users = [];

function tableHTML() {
  const me = state.user || {};
  const rows = users.map((u) => {
    const role = ROLES[u.role] || { label: u.role || "admin", badge: "badge-teal" };
    const self = String(u.id) === String(me.id);
    const roleCell = self ? `<span class="badge ${role.badge}">${esc(role.label)}</span>` : `<select class="input" data-user-role="${u.id}" aria-label="Role for ${esc(u.username)}" style="min-width:130px">${Object.entries(ROLES).map(([k, r]) => `<option value="${k}" ${u.role === k ? "selected" : ""}>${esc(r.label)}</option>`).join("")}</select>`;
    return `<tr>
      <td><div class="cell-text"><span class="cell-title">${esc(u.name)} ${self ? `<span class="badge badge-blue">You</span>` : ""}</span><span class="cell-sub mono">${esc(u.username)} · ${esc(u.email)}</span></div></td>
      <td>${roleCell}</td>
      <td><span class="muted nowrap">${u.last_login_at ? esc(fmtDateTime(u.last_login_at)) : "Never"}</span></td>
      <td><span class="muted nowrap">${esc(fmtDateTime(u.created_at))}</span></td>
      <td><div class="row-actions">${self ? "" : `<button type="button" class="btn btn-sm btn-icon btn-ghost" data-user-delete="${u.id}" title="Delete user" aria-label="Delete ${esc(u.username)}" style="color:var(--red)">${icon("trash")}</button>`}</div></td>
    </tr>`;
  }).join("");
  return `<div class="table-wrap"><table class="data">
    <thead><tr><th>User</th><th>Role</th><th>Last sign-in</th><th>Created</th><th class="right">Actions</th></tr></thead>
    <tbody>${rows}</tbody></table></div>`;
}

function paint() {
  const el = viewEl?.querySelector("#users-area");
  if (el) el.innerHTML = tableHTML();
}

async function reload() {
  const d = await api("/users");
  users = d.items || [];
  paint();
}

function openCreateUser() {
  const body = `<form id="user-form" novalidate>
    <div class="form-error" id="user-error" role="alert"></div>
    <div class="form-grid">
      <div class="field"><label for="nu-name">Full name</label><input class="input" id="nu-name" maxlength="80" autocomplete="off"></div>
      <div class="field"><label for="nu-username">Username</label><input class="input mono" id="nu-username" maxlength="32" autocomplete="off" spellcheck="false" autocapitalize="off"><div class="hint">3–32 letters, digits, dot, dash or underscore.</div></div>
      <div class="field"><label for="nu-email">Email</label><input class="input" id="nu-email" type="email" autocomplete="off"></div>
      <div class="field"><label for="nu-role">Role</label><select class="input" id="nu-role">${Object.entries(ROLES).map(([k, r]) => `<option value="${k}" ${k === "viewer" ? "selected" : ""}>${esc(r.label)} — ${esc(r.desc)}</option>`).join("")}</select></div>
      <div class="field span-2"><label for="nu-password">Password</label><input class="input mono" id="nu-password" type="text" placeholder="At least 12 characters" autocomplete="new-password" spellcheck="false"><div class="hint">Share it securely; the user can change it in Settings.</div></div>
    </div>
  </form>`;
  const m = openModal({
    title: "Create user",
    sub: "New accounts can sign in immediately with the role you choose",
    size: "wide",
    body,
    footer: `<button type="button" class="btn" data-cancel>Cancel</button><button type="button" class="btn btn-primary" id="nu-save">${icon("plus")}Create user</button>`,
  });
  const q = (id) => m.bodyEl.querySelector(id);
  const err = q("#user-error");
  const save = m.footerEl.querySelector("#nu-save");
  m.footerEl.querySelector("[data-cancel]").addEventListener("click", m.close);
  setTimeout(() => q("#nu-name").focus(), 60);
  save.addEventListener("click", async () => {
    hideFormError(err);
    const payload = {
      name: q("#nu-name").value.trim(), username: q("#nu-username").value.trim(), email: q("#nu-email").value.trim(),
      role: q("#nu-role").value, password: q("#nu-password").value,
    };
    if (!payload.name) { showFormError(err, "Enter the user's full name."); return; }
    if (!payload.username) { showFormError(err, "Enter a username."); return; }
    if (!payload.email) { showFormError(err, "Enter an email address."); return; }
    if (payload.password.length < 12) { showFormError(err, "Use a password with at least 12 characters."); return; }
    setBusy(save, true, "Creating…");
    try {
      await api("/users", { method: "POST", body: payload });
      m.close();
      toast(`User ${payload.username} created as ${ROLES[payload.role].label}.`);
      await reload();
    } catch (e) {
      setBusy(save, false);
      showFormError(err, e.message);
    }
  });
}

export async function render(view) {
  viewEl = view;
  const d = await api("/users");
  users = d.items || [];
  view.innerHTML = `
    <div class="page-head">
      <div><h1>Users</h1><p class="page-sub">Panel accounts and roles. Administrators have full access; operators manage hosting; viewers are read-only.</p></div>
      <div class="page-actions"><button type="button" class="btn btn-primary" data-user-create>${icon("plus")}Create user</button></div>
    </div>
    <div class="notice dns-info" style="margin-bottom:14px">${icon("info")}<div><strong>Roles:</strong> ${Object.entries(ROLES).map(([k, r]) => `<strong>${esc(r.label)}</strong> — ${esc(r.desc)}`).join(" · ")}</div></div>
    <section class="panel"><div id="users-area">${tableHTML()}</div></section>`;

  view.addEventListener("click", async (e) => {
    const btn = e.target.closest("button");
    if (!btn) return;
    if (btn.matches("[data-user-create]")) { openCreateUser(); return; }
    if (btn.matches("[data-user-delete]")) {
      const id = btn.dataset.userDelete;
      const u = users.find((x) => String(x.id) === String(id));
      if (!u) return;
      const ok = await confirmDialog({
        title: "Delete user?",
        message: `Delete <strong>${esc(u.name)}</strong> (<code>${esc(u.username)}</code>)? Their sessions and API tokens will stop working immediately. This cannot be undone.`,
        confirmText: "Delete user",
        danger: true,
      });
      if (!ok) return;
      try { const res = await api(`/users/${id}`, { method: "DELETE" }); toast(res.message || "User deleted."); await reload(); }
      catch (err) { toast(err.message || "Could not delete user.", "error"); }
    }
  });
  view.addEventListener("change", async (e) => {
    const sel = e.target.closest("[data-user-role]");
    if (!sel) return;
    const id = sel.dataset.userRole;
    const role = sel.value;
    const u = users.find((x) => String(x.id) === String(id));
    try {
      const res = await api(`/users/${id}`, { method: "PUT", body: { role } });
      toast(res.message || "Role updated.");
      await reload();
    } catch (err) {
      toast(err.message || "Could not update role.", "error");
      await reload().catch(() => {});
    }
  });
}
