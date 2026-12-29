import { api, addTimer, onCleanup } from "../runtime.js";
import {
  icon, esc, toast, openModal, confirmDialog, setBusy, showFormError, hideFormError, fmtDateTime, relTime,
} from "../ui.js";

let viewEl = null;
let data = { items: [], checked_at: 0, runs: [], busy: false, protected_services: [] };
let selected = new Set();
let pollId = null;

function securityCount() { return (data.items || []).filter((u) => u.security).length; }
function heldCount() { return (data.items || []).filter((u) => u.held).length; }

function tableHTML() {
  const items = data.items || [];
  if (!items.length) {
    return `<div class="empty"><div class="empty-icon">${icon("check")}</div><h3>No updates waiting</h3><p>${data.checked_at ? "Every installed package is up to date." : "Press Check now to look for package updates with apt."}</p></div>`;
  }
  const rows = items.map((u) => `<tr>
    <td><input type="checkbox" data-upd-check="${esc(u.package)}" ${selected.has(u.package) ? "checked" : ""}></td>
    <td><span class="mono" style="font-weight:600">${esc(u.package)}</span></td>
    <td><span class="mono muted">${esc(u.installed || "—")}</span></td>
    <td><span class="mono">${esc(u.candidate || "—")}</span></td>
    <td>${u.security ? `<span class="badge badge-red">Security</span>` : `<span class="badge badge-gray">Update</span>`}${u.held ? ` <span class="badge badge-amber">Held</span>` : ""}</td>
    <td><button type="button" class="btn btn-sm" data-upd-hold="${esc(u.package)}" data-hold="${u.held ? "0" : "1"}">${u.held ? "Let go" : "Hold"}</button></td>
  </tr>`).join("");
  return `<div class="table-wrap"><table class="data">
    <thead><tr><th style="width:28px"></th><th>Package</th><th>Installed</th><th>Candidate</th><th>Type</th><th>Hold</th></tr></thead>
    <tbody>${rows}</tbody></table></div>`;
}

function runsHTML() {
  const runs = data.runs || [];
  if (!runs.length) return `<p class="muted" style="margin:0">No install runs yet.</p>`;
  return `<div class="table-wrap"><table class="data">
    <thead><tr><th>Started</th><th>Packages</th><th>Status</th><th>Detail</th></tr></thead>
    <tbody>${runs.map((r) => `<tr>
      <td class="nowrap muted">${esc(fmtDateTime(r.started_at))}</td>
      <td><code class="mono" style="display:block;max-width:260px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap" title="${esc(r.packages)}">${esc(r.packages)}</code></td>
      <td><span class="badge ${r.status === "success" ? "badge-green" : r.status === "running" ? "badge-blue" : "badge-red"}">${esc(r.status)}</span></td>
      <td class="muted" style="max-width:360px;white-space:pre-wrap">${esc(r.detail || "")}</td>
    </tr>`).join("")}</tbody></table></div>`;
}

function paint() {
  const a = viewEl?.querySelector("#updates-area");
  if (a) a.innerHTML = tableHTML();
  const b = viewEl?.querySelector("#update-runs");
  if (b) b.innerHTML = runsHTML();
  const meta = viewEl?.querySelector("#update-meta");
  if (meta) meta.textContent = `${(data.items || []).length} waiting · ${securityCount()} security · ${heldCount()} held${data.checked_at ? " · checked " + relTime(data.checked_at) : " · never checked"}`;
  const note = viewEl?.querySelector("#update-protected");
  if (note) note.textContent = (data.protected_services || []).length ? (data.protected_services || []).join(", ") : "none";
  const busy = viewEl?.querySelector("#update-busy");
  if (busy) busy.classList.toggle("hidden", !data.busy);
  viewEl?.querySelectorAll("[data-upd-install],[data-upd-security]").forEach((b) => { if (b) b.disabled = data.busy; });
}

async function reload() {
  data = await api("/os-updates");
  for (const p of [...selected]) if (!(data.items || []).some((u) => u.package === p)) selected.delete(p);
  paint();
  if (data.busy && !pollId) {
    pollId = addTimer(setInterval(async () => {
      try { await reload(); } catch (err) { /* ignore */ }
      if (!data.busy && pollId) { clearInterval(pollId); pollId = null; }
    }, 3000));
  }
}

function openProtectedModal() {
  const body = `<form id="prot-form" novalidate>
    <div class="form-error" id="prot-error" role="alert"></div>
    <div class="field"><label for="prot-services">Protected services</label>
      <input class="input mono" id="prot-services" value="${esc((data.protected_services || []).join(", "))}" placeholder="postgresql.service, docker.service" autocomplete="off" spellcheck="false">
      <div class="hint">Comma-separated. Updates that may restart one of these services are skipped by one-click installs and must be confirmed with force.</div></div>
  </form>`;
  const modal = openModal({
    title: "Protected services", sub: "Keep databases and Docker out of automatic restarts.", size: "wide", body,
    footer: `<button type="button" class="btn" data-cancel>Cancel</button><button type="button" class="btn btn-primary" id="prot-save">${icon("save")}Save</button>`,
  });
  const err = modal.bodyEl.querySelector("#prot-error");
  modal.footerEl.querySelector("[data-cancel]").addEventListener("click", modal.close);
  modal.footerEl.querySelector("#prot-save").addEventListener("click", async () => {
    hideFormError(err);
    try {
      await api("/os-updates/settings", { method: "PUT", body: { protected_services: modal.bodyEl.querySelector("#prot-services").value } });
      modal.close(); toast("Protected services saved."); await reload();
    } catch (e) { showFormError(err, e.message || "Could not save."); }
  });
}

async function install(packages, opts = {}) {
  if (!packages.length) { toast("Choose at least one package.", "warn"); return; }
  const ok = await confirmDialog({
    title: opts.title || "Install updates?",
    message: `${packages.length} package(s): ${packages.slice(0, 8).join(", ")}${packages.length > 8 ? "…" : ""}\n\nThe packages are upgraded in place with apt-get. Services that belong to them may restart.`,
    confirmText: "Install now", danger: false,
  });
  if (!ok) return;
  try {
    const res = await api("/os-updates/install", { method: "POST", body: { packages, confirm: true, force: Boolean(opts.force) } });
    toast(`Installing ${res.packages.length} update(s)…`);
    await reload();
  } catch (e) {
    if (e.status === 400 && /protected or held/i.test(e.message || "")) {
      if (await confirmDialog({ title: "Install protected updates?", message: e.message, confirmText: "Install anyway", danger: true })) {
        try {
          await api("/os-updates/install", { method: "POST", body: { packages, confirm: true, force: true } });
          toast("Installing updates…"); await reload();
        } catch (e2) { toast(e2.message, "error"); }
      }
      return;
    }
    toast(e.message, "error");
  }
}

export async function render(view) {
  viewEl = view;
  selected = new Set();
  pollId = null;
  view.innerHTML = `
    <div class="page-head">
      <div><h1>Updates</h1><p class="page-sub">Operating system package updates for this server, with holds, protected services and install history.</p></div>
      <div class="page-actions">
        <button type="button" class="btn" data-upd-protected>${icon("shield")}Protected services</button>
        <button type="button" class="btn" data-upd-check>${icon("refresh")}Check now</button>
      </div>
    </div>
    <div class="notice hidden" id="update-busy" style="margin-bottom:14px">${icon("info")}<div><strong>Installing updates…</strong> This runs in the background. The page refreshes itself when it finishes.</div></div>
    <section class="panel">
      <div class="panel-head"><h2>Waiting updates</h2><span class="muted" id="update-meta">Loading…</span></div>
      <div class="row wrap" style="gap:8px;margin-bottom:12px">
        <button type="button" class="btn btn-primary" data-upd-install disabled>${icon("download")}Install selected</button>
        <button type="button" class="btn" data-upd-security>${icon("shield")}Install security updates</button>
        <button type="button" class="btn" data-upd-hold-selected="1">Hold selected</button>
        <button type="button" class="btn" data-upd-hold-selected="0">Let go selected</button>
      </div>
      <div id="updates-area">Loading…</div>
      <p class="muted" style="margin:12px 0 0;font-size:12.5px">Protected services: <span id="update-protected">—</span></p>
    </section>
    <section class="panel" style="margin-top:16px">
      <div class="panel-head"><h2>Install history</h2></div>
      <div id="update-runs">Loading…</div>
    </section>`;
  await reload();
  onCleanup(() => { if (pollId) { clearInterval(pollId); pollId = null; } });

  view.addEventListener("change", (e) => {
    const cb = e.target.closest("[data-upd-check]");
    if (!cb) return;
    if (cb.checked) selected.add(cb.dataset.updCheck); else selected.delete(cb.dataset.updCheck);
    paint();
  });
  view.addEventListener("click", async (e) => {
    const btn = e.target.closest("button");
    if (!btn) return;
    if (btn.matches("[data-upd-check]")) {
      setBusy(btn, true, "Checking…");
      try { await api("/os-updates/check", { method: "POST", body: {} }); toast("Update check finished."); await reload(); } catch (err) { toast(err.message, "error"); } finally { setBusy(btn, false); }
      return;
    }
    if (btn.matches("[data-upd-protected]")) { openProtectedModal(); return; }
    if (btn.matches("[data-upd-install]")) { await install([...selected]); return; }
    if (btn.matches("[data-upd-security]")) {
      const pkgs = (data.items || []).filter((u) => u.security && !u.held).map((u) => u.package);
      if (!pkgs.length) { toast("No security updates waiting.", "warn"); return; }
      await install(pkgs, { title: "Install security updates?" });
      return;
    }
    if (btn.matches("[data-upd-hold]")) {
      const pkg = btn.dataset.updHold;
      try {
        await api("/os-updates/hold", { method: "POST", body: { packages: [pkg], hold: btn.dataset.hold === "1" } });
        toast(btn.dataset.hold === "1" ? "Package held." : "Package released."); await reload();
      } catch (err) { toast(err.message, "error"); }
      return;
    }
    if (btn.matches("[data-upd-hold-selected]")) {
      if (!selected.size) { toast("Choose packages first.", "warn"); return; }
      try {
        await api("/os-updates/hold", { method: "POST", body: { packages: [...selected], hold: btn.dataset.updHoldSelected === "1" } });
        toast("Holds updated."); await reload();
      } catch (err) { toast(err.message, "error"); }
    }
  });
}
