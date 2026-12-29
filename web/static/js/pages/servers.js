import { api } from "../runtime.js";
import { icon, esc, toast, openModal, confirmDialog, setBusy, showFormError, hideFormError, fmtDateTime } from "../ui.js";

let viewEl = null;
let data = null;

function metricsOf(s) {
  try { return JSON.parse(s.last_metrics || "{}"); } catch { return {}; }
}
function statusBadge(status) {
  if (status === "online") return `<span class="badge badge-green">Online</span>`;
  if (status === "degraded") return `<span class="badge badge-amber">Degraded</span>`;
  if (status === "offline") return `<span class="badge badge-red">Offline</span>`;
  return `<span class="badge badge-mono">Not checked</span>`;
}
function uptimeText(sec) {
  sec = Number(sec || 0);
  if (!sec) return "—";
  const d = Math.floor(sec / 86400), h = Math.floor((sec % 86400) / 3600), m = Math.floor((sec % 3600) / 60);
  return d > 0 ? `${d}d ${h}h` : h > 0 ? `${h}h ${m}m` : `${m}m`;
}
function localHTML() {
  const l = data?.local || {};
  return `<section class="panel">
    <div class="panel-head"><div class="panel-title-row"><div class="panel-title">This server</div><div class="panel-sub">${esc(l.hostname || "Local")}</div></div><span class="badge badge-green">LibreCP ${esc(l.version || "")}</span></div>
    <div class="panel-body"><div class="sec-kv-grid three">
      <div><span class="backup-sched-label">CPU</span><b>${Number(l.load1 || 0).toFixed(2)} load</b><span class="form-note">${esc(String(l.cpu_cores || ""))} vCPU</span></div>
      <div><span class="backup-sched-label">Memory</span><b>${Number(l.memory_percent || 0).toFixed(1)}%</b><span class="form-note">used</span></div>
      <div><span class="backup-sched-label">Disk</span><b>${Number(l.disk_percent || 0).toFixed(1)}%</b><span class="form-note">used</span></div>
    </div></div>
  </section>`;
}
function remoteHTML() {
  const items = data?.items || [];
  if (!items.length) return `<div class="panel"><div class="empty"><div class="empty-icon">${icon("server")}</div><h3>No remote servers yet</h3><p>Add another LibreCP instance using its URL and an API token created in Settings → API tokens. LibreCP will monitor its version, CPU, memory, disk and load over the REST API.</p><button type="button" class="btn btn-primary" data-rs-add>${icon("plus")}Add server</button></div></div>`;
  return `<div class="grid-2">${items.map((s) => {
    const mt = metricsOf(s);
    return `<section class="panel">
      <div class="panel-head"><div class="panel-title-row"><div class="panel-title">${esc(s.name)}</div><div class="panel-sub"><a class="text-link" href="${esc(s.url)}" target="_blank" rel="noopener noreferrer">${esc(s.url)}</a></div></div>${statusBadge(s.last_status)}</div>
      <div class="panel-body">
        <div class="sec-kv-grid three" style="margin-bottom:12px">
          <div><span class="backup-sched-label">Version</span><b>${esc(s.last_version || "—")}</b></div>
          <div><span class="backup-sched-label">CPU</span><b>${mt.cpu != null ? Number(mt.cpu).toFixed(1) + "%" : "—"}</b><span class="form-note">load ${mt.load1 != null ? Number(mt.load1).toFixed(2) : "—"}</span></div>
          <div><span class="backup-sched-label">Memory / disk</span><b>${mt.memory_percent != null ? Number(mt.memory_percent).toFixed(1) + "% / " + Number(mt.disk_percent || 0).toFixed(1) + "%" : "—"}</b></div>
        </div>
        <div class="row wrap" style="gap:6px;align-items:center">
          <span class="form-note">${s.has_token ? "API token saved" : "No API token (health only)"} · ${s.last_checked_at ? "checked " + esc(fmtDateTime(s.last_checked_at)) : "not checked"}${mt.uptime ? " · up " + esc(uptimeText(mt.uptime)) : ""}</span>
          <span class="spacer" style="flex:1"></span>
          <button type="button" class="btn btn-sm" data-rs-check="${s.id}">${icon("refresh")}Check now</button>
          <button type="button" class="btn btn-sm btn-icon btn-ghost" data-rs-edit="${s.id}" title="Edit server" aria-label="Edit ${esc(s.name)}">${icon("edit")}</button>
          <button type="button" class="btn btn-sm btn-icon btn-ghost" data-rs-delete="${s.id}" title="Remove server" aria-label="Remove ${esc(s.name)}" style="color:var(--red)">${icon("trash")}</button>
        </div>
        ${s.last_detail && s.last_status !== "online" ? `<p class="form-note" style="margin-top:8px">${esc(s.last_detail)}</p>` : ""}
      </div>
    </section>`;
  }).join("")}</div>`;
}

function paint() {
  if (!viewEl) return;
  viewEl.querySelector("#rs-local").innerHTML = localHTML();
  viewEl.querySelector("#rs-remote").innerHTML = remoteHTML();
}

function openServerModal(server) {
  const editing = Boolean(server);
  const s = server || { name: "", url: "", has_token: false };
  const body = `<form id="rs-form" novalidate>
    <div class="form-error" id="rs-error" role="alert"></div>
    <div class="field"><label for="rs-name">Name</label><input class="input" id="rs-name" maxlength="80" value="${esc(s.name)}" placeholder="Backup VPS · Helsinki" autocomplete="off"></div>
    <div class="field"><label for="rs-url">Panel URL</label><input class="input mono" id="rs-url" value="${esc(s.url)}" placeholder="https://panel.example.com" autocomplete="off" spellcheck="false"><div class="hint">Base URL of the remote LibreCP panel.</div></div>
    <div class="field"><label for="rs-token">API token <span class="muted">(optional)</span></label><input class="input mono" id="rs-token" type="password" placeholder="${s.has_token ? "Saved — leave blank to keep" : "Paste a token from the remote panel (Settings → API tokens)"}" autocomplete="new-password" spellcheck="false"><div class="hint">A viewer/operator/admin token enables metrics via /api/dashboard.</div>${s.has_token ? `<label class="check" style="margin-top:6px"><input type="checkbox" id="rs-clear-token"><span>Clear saved token (health checks only)</span></label>` : ""}</div>
  </form>`;
  const m = openModal({ title: editing ? "Edit remote server" : "Add remote server", sub: "Monitored through the remote LibreCP REST API", body, footer: `<button type="button" class="btn" data-cancel>Cancel</button><button type="button" class="btn btn-primary" id="rs-save">${icon("save")}Save server</button>` });
  const q = (sel) => m.bodyEl.querySelector(sel);
  const err = q("#rs-error");
  const save = m.footerEl.querySelector("#rs-save");
  m.footerEl.querySelector("[data-cancel]").addEventListener("click", m.close);
  setTimeout(() => q("#rs-name").focus(), 60);
  save.addEventListener("click", async () => {
    hideFormError(err);
    const payload = { name: q("#rs-name").value.trim(), url: q("#rs-url").value.trim(), token: q("#rs-token").value.trim(), clear_token: Boolean(q("#rs-clear-token")?.checked) };
    if (!payload.name || !payload.url) { showFormError(err, "Enter a name and panel URL."); return; }
    setBusy(save, true, "Saving & checking…");
    try {
      if (editing) await api(`/remote-servers/${server.id}`, { method: "PUT", body: payload });
      else await api("/remote-servers", { method: "POST", body: payload });
      m.close();
      toast(editing ? "Server updated." : "Server added.");
      await reload();
    } catch (e) { setBusy(save, false); showFormError(err, e.message || "Could not save the server."); }
  });
}

async function reload() {
  data = await api("/remote-servers");
  paint();
}

export async function render(view) {
  viewEl = view;
  data = await api("/remote-servers");
  view.innerHTML = `<div class="page-head"><div><h1>Servers</h1><p class="page-sub">Monitor this server and other LibreCP instances over the automation API.</p></div><div class="page-actions"><button type="button" class="btn" data-rs-check-all>${icon("refresh")}Check all</button><button type="button" class="btn btn-primary" data-rs-add>${icon("plus")}Add server</button></div></div><div class="stack"><div id="rs-local">${localHTML()}</div><div id="rs-remote">${remoteHTML()}</div></div>`;
  view.addEventListener("click", async (e) => {
    const btn = e.target.closest("button");
    if (!btn) return;
    if (btn.matches("[data-rs-add]")) { openServerModal(null); return; }
    if (btn.matches("[data-rs-check-all]")) {
      setBusy(btn, true, "Checking…");
      try { const res = await api("/remote-servers/check-all", { method: "POST", body: {} }); data = { ...data, items: res.items || [] }; paint(); toast("Servers checked."); } catch (err) { toast(err.message, "error"); } finally { setBusy(btn, false); }
      return;
    }
    const find = (id) => (data.items || []).find((x) => String(x.id) === String(id));
    if (btn.matches("[data-rs-check]")) {
      setBusy(btn, true, "Checking…");
      try { const res = await api(`/remote-servers/${btn.dataset.rsCheck}/check`, { method: "POST", body: {} }); await reload(); toast(`${res.name}: ${res.last_status}${res.last_version ? " · v" + res.last_version : ""}`); } catch (err) { toast(err.message, "error"); } finally { setBusy(btn, false); }
      return;
    }
    if (btn.matches("[data-rs-edit]")) { const s = find(btn.dataset.rsEdit); if (s) openServerModal(s); return; }
    if (btn.matches("[data-rs-delete]")) {
      const s = find(btn.dataset.rsDelete); if (!s) return;
      const ok = await confirmDialog({ title: "Remove remote server?", message: `Remove <strong>${esc(s.name)}</strong> (${esc(s.url)}) from this panel? The remote server itself is not changed.`, confirmText: "Remove server", danger: true });
      if (!ok) return;
      try { const res = await api(`/remote-servers/${s.id}`, { method: "DELETE" }); toast(res.message || "Server removed."); await reload(); } catch (err) { toast(err.message, "error"); }
    }
  });
}
