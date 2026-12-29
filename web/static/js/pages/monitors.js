import { api, navigate } from "../runtime.js";
import {
  icon, esc, toast, openModal, confirmDialog, setBusy, showFormError, hideFormError,
  fmtDateTime, relTime,
} from "../ui.js";

let viewEl = null;
let monitors = [];
let incidents = [];

const IMPACT_LABEL = { degraded: "Degraded", partial_outage: "Partial outage", major_outage: "Major outage" };
const STATUS_LABEL = { investigating: "Investigating", identified: "Identified", monitoring: "Monitoring", resolved: "Resolved" };

function stateBadge(m) {
  const st = m.state || {};
  if (!st.checked_at) return `<span class="badge badge-gray">Not checked</span>`;
  if (st.ok) return `<span class="badge badge-green">Up</span>`;
  if ((st.consecutive_failures || 0) >= 2) return `<span class="badge badge-red">Down</span>`;
  return `<span class="badge badge-amber">Degraded</span>`;
}

function monitorRow(m) {
  const st = m.state || {};
  return `<tr>
    <td><div class="cell-text"><span class="cell-title">${esc(m.name)}</span><span class="cell-sub">${esc(m.kind.toUpperCase())} · every ${esc(String(m.interval_sec))}s${m.enabled ? "" : " · paused"}</span></div></td>
    <td><code class="mono" style="display:block;max-width:320px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap" title="${esc(m.target)}">${esc(m.target)}</code></td>
    <td>${stateBadge(m)}</td>
    <td><span class="mono">${st.latency_ms ? esc(String(st.latency_ms)) + " ms" : "—"}</span>${st.status_code ? `<span class="cell-sub">HTTP ${esc(String(st.status_code))}</span>` : ""}</td>
    <td><span class="muted nowrap" title="${esc(st.checked_at ? fmtDateTime(st.checked_at) : "")}">${st.checked_at ? esc(relTime(st.checked_at)) : "never"}</span></td>
    <td><div class="row-actions">
      <button type="button" class="btn btn-sm" data-mon-check="${m.id}" title="Check now">${icon("play")}Check</button>
      <button type="button" class="btn btn-sm btn-icon btn-ghost" data-mon-edit="${m.id}" title="Edit monitor">${icon("edit")}</button>
      <button type="button" class="btn btn-sm btn-icon btn-ghost" data-mon-delete="${m.id}" title="Delete monitor" style="color:var(--red)">${icon("trash")}</button>
    </div></td>
  </tr>`;
}

function monitorsHTML() {
  if (!monitors.length) {
    return `<div class="empty"><div class="empty-icon">${icon("activity")}</div><h3>No monitors yet</h3><p>Watch a website (HTTP) or a port (TCP) from outside and get told when it stops answering.</p><button type="button" class="btn btn-primary" data-mon-new>${icon("plus")}New monitor</button></div>`;
  }
  return `<div class="table-wrap"><table class="data">
    <thead><tr><th>Monitor</th><th>Target</th><th>Status</th><th>Latency</th><th>Checked</th><th class="right">Actions</th></tr></thead>
    <tbody>${monitors.map(monitorRow).join("")}</tbody></table></div>`;
}

function incidentsHTML() {
  if (!incidents.length) return `<div class="empty"><div class="empty-icon">${icon("alert")}</div><h3>No incidents</h3><p>Post an incident to tell visitors what is going on. It shows on your status pages.</p></div>`;
  const rows = incidents.map((in_) => {
    const cls = in_.status === "resolved" ? "badge-green" : in_.impact === "major_outage" ? "badge-red" : "badge-amber";
    return `<tr>
      <td><div class="cell-text"><span class="cell-title">${esc(in_.title)}</span><span class="cell-sub">${esc(fmtDateTime(in_.created_at))}</span></div></td>
      <td><span class="badge ${cls}">${esc(IMPACT_LABEL[in_.impact] || in_.impact)}</span></td>
      <td><span class="badge badge-gray">${esc(STATUS_LABEL[in_.status] || in_.status)}</span></td>
      <td><div class="row-actions">
        ${in_.status !== "resolved" ? `<button type="button" class="btn btn-sm" data-inc-update="${in_.id}">${icon("edit")}Update</button>` : ""}
        <button type="button" class="btn btn-sm btn-icon btn-ghost" data-inc-delete="${in_.id}" title="Delete incident" style="color:var(--red)">${icon("trash")}</button>
      </div></td>
    </tr>`;
  }).join("");
  return `<div class="table-wrap"><table class="data">
    <thead><tr><th>Incident</th><th>Impact</th><th>Status</th><th class="right">Actions</th></tr></thead>
    <tbody>${rows}</tbody></table></div>`;
}

function paint() {
  const a = viewEl?.querySelector("#monitors-area");
  if (a) a.innerHTML = monitorsHTML();
  const b = viewEl?.querySelector("#incidents-area");
  if (b) b.innerHTML = incidentsHTML();
}

async function reload() {
  const [m, i] = await Promise.all([api("/monitors"), api("/incidents")]);
  monitors = m.items || [];
  incidents = i.items || [];
  paint();
}

function openMonitorModal(mon) {
  const editing = Boolean(mon);
  const m = mon || { name: "", kind: "http", target: "", interval_sec: 60, enabled: true };
  const body = `<form id="mon-form" novalidate>
    <div class="form-error" id="mon-error" role="alert"></div>
    <div class="form-grid">
      <div class="field"><label for="mon-name">Name</label><input class="input" id="mon-name" maxlength="80" value="${esc(m.name)}" placeholder="Shop homepage" autocomplete="off"></div>
      <div class="field"><label for="mon-kind">Type</label><select class="input" id="mon-kind">
        <option value="http" ${m.kind === "http" ? "selected" : ""}>HTTP — website or API</option>
        <option value="tcp" ${m.kind === "tcp" ? "selected" : ""}>TCP — port check</option>
      </select></div>
      <div class="field span-2"><label for="mon-target">Target</label><input class="input mono" id="mon-target" value="${esc(m.target)}" placeholder="https://example.com or db.example.com:5432" autocomplete="off" spellcheck="false"><div class="hint">HTTP: full URL (2xx/3xx counts as up). TCP: host:port.</div></div>
      <div class="field"><label for="mon-interval">Check every (seconds)</label><input class="input" id="mon-interval" type="number" min="30" max="3600" value="${esc(String(m.interval_sec || 60))}"></div>
      <div class="field"><label class="check" style="margin-top:22px"><input type="checkbox" id="mon-enabled" ${m.enabled ? "checked" : ""}><span>Enabled</span></label></div>
    </div>
  </form>`;
  const modal = openModal({
    title: editing ? "Edit monitor" : "New monitor",
    sub: "Checks run every 30 seconds or more often when due. Two failures in a row alert you.",
    size: "wide", body,
    footer: `<button type="button" class="btn" data-cancel>Cancel</button><button type="button" class="btn btn-primary" id="mon-save">${icon("save")}Save monitor</button>`,
  });
  const q = (s) => modal.bodyEl.querySelector(s);
  const err = q("#mon-error");
  modal.footerEl.querySelector("[data-cancel]").addEventListener("click", modal.close);
  setTimeout(() => q("#mon-name").focus(), 60);
  const save = modal.footerEl.querySelector("#mon-save");
  save.addEventListener("click", async () => {
    hideFormError(err);
    const payload = {
      name: q("#mon-name").value.trim(), kind: q("#mon-kind").value, target: q("#mon-target").value.trim(),
      interval_sec: Number(q("#mon-interval").value) || 60, enabled: q("#mon-enabled").checked,
    };
    if (!payload.name) { showFormError(err, "Enter a name for the monitor."); return; }
    if (!payload.target) { showFormError(err, "Enter the address to check."); return; }
    setBusy(save, true, "Saving…");
    try {
      if (editing) await api(`/monitors/${mon.id}`, { method: "PUT", body: payload });
      else await api("/monitors", { method: "POST", body: payload });
      modal.close();
      toast(editing ? "Monitor updated." : "Monitor created.");
      await reload();
    } catch (e) {
      setBusy(save, false);
      showFormError(err, e.message || "Could not save the monitor.");
    }
  });
}

function openIncidentModal(incident) {
  const body = `<form id="inc-form" novalidate>
    <div class="form-error" id="inc-error" role="alert"></div>
    <div class="form-grid">
      <div class="field span-2"><label for="inc-title">Title</label><input class="input" id="inc-title" maxlength="120" value="${esc(incident?.title || "")}" placeholder="Checkout is failing" autocomplete="off"></div>
      <div class="field"><label for="inc-impact">Impact</label><select class="input" id="inc-impact">
        <option value="degraded">Degraded</option><option value="partial_outage">Partial outage</option><option value="major_outage">Major outage</option>
      </select></div>
      <div class="field"><label for="inc-status">Status</label><select class="input" id="inc-status">
        <option value="investigating">Investigating</option><option value="identified">Identified</option><option value="monitoring">Monitoring</option><option value="resolved">Resolved</option>
      </select></div>
      <div class="field span-2"><label for="inc-message">Message</label><textarea class="input" id="inc-message" rows="3" maxlength="2000" placeholder="What visitors should know">${esc(incident?.message || "")}</textarea></div>
    </div>
  </form>`;
  const modal = openModal({
    title: "Post incident", sub: "Shown on your public status pages.", size: "wide", body,
    footer: `<button type="button" class="btn" data-cancel>Cancel</button><button type="button" class="btn btn-primary" id="inc-save">${icon("send")}Post incident</button>`,
  });
  const q = (s) => modal.bodyEl.querySelector(s);
  const err = q("#inc-error");
  modal.footerEl.querySelector("[data-cancel]").addEventListener("click", modal.close);
  const save = modal.footerEl.querySelector("#inc-save");
  save.addEventListener("click", async () => {
    hideFormError(err);
    const payload = { title: q("#inc-title").value.trim(), impact: q("#inc-impact").value, status: q("#inc-status").value, message: q("#inc-message").value.trim() };
    if (!payload.title) { showFormError(err, "Enter a title."); return; }
    if (!payload.message) { showFormError(err, "Write a short message."); return; }
    setBusy(save, true, "Posting…");
    try {
      await api("/incidents", { method: "POST", body: payload });
      modal.close(); toast("Incident posted."); await reload();
    } catch (e) { setBusy(save, false); showFormError(err, e.message || "Could not post the incident."); }
  });
}

function openIncidentUpdateModal(incident) {
  const body = `<form id="incu-form" novalidate>
    <div class="form-error" id="incu-error" role="alert"></div>
    <div class="form-grid">
      <div class="field"><label for="incu-status">Status now</label><select class="input" id="incu-status">
        ${Object.entries(STATUS_LABEL).map(([v, l]) => `<option value="${v}" ${incident.status === v ? "selected" : ""}>${esc(l)}</option>`).join("")}
      </select></div>
      <div class="field span-2"><label for="incu-message">Update</label><textarea class="input" id="incu-message" rows="3" maxlength="2000" placeholder="What changed?"></textarea></div>
    </div>
  </form>`;
  const modal = openModal({
    title: "Update incident", sub: incident.title, size: "wide", body,
    footer: `<button type="button" class="btn" data-cancel>Cancel</button><button type="button" class="btn btn-primary" id="incu-save">${icon("save")}Post update</button>`,
  });
  const q = (s) => modal.bodyEl.querySelector(s);
  const err = q("#incu-error");
  modal.footerEl.querySelector("[data-cancel]").addEventListener("click", modal.close);
  const save = modal.footerEl.querySelector("#incu-save");
  save.addEventListener("click", async () => {
    hideFormError(err);
    const payload = { status: q("#incu-status").value, message: q("#incu-message").value.trim() };
    if (!payload.message) { showFormError(err, "Write an update message."); return; }
    setBusy(save, true, "Saving…");
    try {
      await api(`/incidents/${incident.id}`, { method: "PUT", body: payload });
      modal.close(); toast("Incident updated."); await reload();
    } catch (e) { setBusy(save, false); showFormError(err, e.message || "Could not update the incident."); }
  });
}

async function openMonitorDetail(mon) {
  const d = await api(`/monitors/${mon.id}`);
  const daily = d.daily || [];
  const bars = daily.slice(-90).map((day) => {
    const up = day.checks ? (day.ok * 100) / day.checks : -1;
    const color = up < 0 ? "var(--border)" : up >= 99.5 ? "var(--green, #16a34a)" : up >= 90 ? "#d97706" : "#dc2626";
    return `<span title="${esc(day.day)} — ${up < 0 ? "no data" : up.toFixed(1) + "% uptime"}" style="flex:1;height:26px;background:${color};border-radius:2px"></span>`;
  }).join("");
  const checks = (d.checks || []).slice(0, 20).map((c) => `<tr><td class="nowrap muted">${esc(fmtDateTime(c.checked_at))}</td><td>${c.ok ? `<span class="badge badge-green">Up</span>` : `<span class="badge badge-red">Down</span>`}</td><td class="mono">${esc(String(c.latency_ms))} ms</td><td class="mono">${esc(String(c.status_code || ""))}</td><td class="muted">${esc(c.error || "")}</td></tr>`).join("");
  const body = `<div style="margin-bottom:12px"><div class="row" style="justify-content:space-between"><strong>${esc(mon.name)}</strong><code class="mono">${esc(mon.target)}</code></div></div>
    <div style="display:flex;gap:2px;align-items:flex-end;margin-bottom:10px">${bars || `<span class="muted">No daily history yet.</span>`}</div>
    ${checks ? `<div class="table-wrap"><table class="data"><thead><tr><th>Checked</th><th>Result</th><th>Latency</th><th>Code</th><th>Error</th></tr></thead><tbody>${checks}</tbody></table></div>` : `<p class="muted">No checks recorded yet.</p>`}`;
  openModal({ title: "Monitor detail", sub: mon.name, size: "wide", body, footer: `<button type="button" class="btn" data-close>Close</button>` });
}

export async function render(view) {
  viewEl = view;
  view.innerHTML = `
    <div class="page-head">
      <div><h1>Monitors</h1><p class="page-sub">External HTTP and TCP checks with uptime history and down/recovery alerts.</p></div>
      <div class="page-actions">
        <button type="button" class="btn" data-mon-refresh>${icon("refresh")}Refresh</button>
        <button type="button" class="btn" data-inc-new>${icon("alert")}Post incident</button>
        <button type="button" class="btn btn-primary" data-mon-new>${icon("plus")}New monitor</button>
      </div>
    </div>
    <section class="panel">
      <div class="panel-head"><h2>Uptime monitors</h2><span class="muted">Two failed checks in a row alert through Notifications and start matching workflows.</span></div>
      <div id="monitors-area">Loading…</div>
    </section>
    <section class="panel" style="margin-top:16px">
      <div class="panel-head"><h2>Incidents</h2><span class="muted">Posted incidents appear on your status pages.</span></div>
      <div id="incidents-area">Loading…</div>
    </section>`;
  await reload();

  view.addEventListener("click", async (e) => {
    const btn = e.target.closest("button");
    if (!btn) return;
    const findMon = (id) => monitors.find((x) => String(x.id) === String(id));
    if (btn.matches("[data-mon-refresh]")) { setBusy(btn, true, "Refreshing…"); try { await reload(); toast("Monitors refreshed."); } catch (err) { toast(err.message, "error"); } finally { setBusy(btn, false); } return; }
    if (btn.matches("[data-mon-new]")) { openMonitorModal(null); return; }
    if (btn.matches("[data-inc-new]")) { openIncidentModal(null); return; }
    if (btn.matches("[data-mon-edit]")) { const m = findMon(btn.dataset.monEdit); if (m) openMonitorModal(m); return; }
    if (btn.matches("[data-mon-delete]")) {
      const m = findMon(btn.dataset.monDelete); if (!m) return;
      if (!(await confirmDialog({ title: "Delete monitor?", message: `"${m.name}" and its uptime history will be removed.`, confirmText: "Delete", danger: true }))) return;
      try { await api(`/monitors/${m.id}`, { method: "DELETE" }); toast("Monitor deleted."); await reload(); } catch (err) { toast(err.message, "error"); }
      return;
    }
    if (btn.matches("[data-mon-check]")) {
      setBusy(btn, true, "Checking…");
      try { await api(`/monitors/${btn.dataset.monCheck}/check`, { method: "POST", body: {} }); await reload(); toast("Check finished."); } catch (err) { toast(err.message, "error"); } finally { setBusy(btn, false); }
      return;
    }
    if (btn.matches("[data-inc-update]")) { const inc = incidents.find((x) => String(x.id) === String(btn.dataset.incUpdate)); if (inc) openIncidentUpdateModal(inc); return; }
    if (btn.matches("[data-inc-delete]")) {
      if (!(await confirmDialog({ title: "Delete incident?", message: "It will be removed from your status pages.", confirmText: "Delete", danger: true }))) return;
      try { await api(`/incidents/${btn.dataset.incDelete}`, { method: "DELETE" }); toast("Incident deleted."); await reload(); } catch (err) { toast(err.message, "error"); }
      return;
    }
  });
  view.addEventListener("dblclick", (e) => {
    const row = e.target.closest("tr");
    if (!row) return;
    const id = row.querySelector("[data-mon-check]")?.dataset.monCheck;
    const m = monitors.find((x) => String(x.id) === String(id));
    if (m) openMonitorDetail(m).catch((err) => toast(err.message, "error"));
  });
  void navigate;
}
