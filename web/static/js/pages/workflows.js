import { api } from "../runtime.js";
import {
  icon, esc, toast, openModal, confirmDialog, setBusy, showFormError, hideFormError, copyText, fmtDateTime, relTime,
} from "../ui.js";

let viewEl = null;
let workflows = [];

const TRIGGER_LABEL = {
  manual: "Run by hand",
  schedule: "On a schedule",
  webhook: "Webhook",
  monitor_down: "A monitor goes down",
  monitor_up: "A monitor is back up",
  site_down: "A website goes down",
  site_up: "A website is back up",
  backup_failed: "A backup fails",
};

const STEP_TEMPLATE = JSON.stringify([
  { type: "http_request", url: "https://example.com/webhook", method: "POST", body: "{\"text\":\"{{workflow}} ran\"}" },
  { type: "send_alert", subject: "Workflow: {{workflow}}", message: "Triggered by {{trigger}}." },
], null, 2);

function triggerText(w) {
  if (w.trigger_type !== "schedule") return TRIGGER_LABEL[w.trigger_type] || w.trigger_type;
  let cfg = {};
  try { cfg = JSON.parse(w.trigger_config || "{}"); } catch (err) { /* ignore */ }
  const hm = `${String(cfg.hour || 0).padStart(2, "0")}:${String(cfg.minute || 0).padStart(2, "0")} UTC`;
  if (cfg.interval === "hourly") return `Every hour at :${String(cfg.minute || 0).padStart(2, "0")}`;
  if (cfg.interval === "weekly") return `Weekly on ${["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"][cfg.weekday || 0] || "Sun"} at ${hm}`;
  return `Daily at ${hm}`;
}

function rowHTML(w) {
  return `<tr>
    <td><div class="cell-text"><span class="cell-title">${esc(w.name)}</span><span class="cell-sub">${esc(triggerText(w))}${w.last_run_at ? " · last run " + esc(relTime(w.last_run_at)) : ""}</span></div></td>
    <td><button type="button" class="status-toggle ${w.enabled ? "" : "off"}" data-wf-toggle="${w.id}" title="${w.enabled ? "Click to disable" : "Click to enable"}"><span class="status-dot"></span>${w.enabled ? "Enabled" : "Disabled"}</button></td>
    <td><div class="row-actions">
      <button type="button" class="btn btn-sm" data-wf-run="${w.id}">${icon("play")}Run now</button>
      <button type="button" class="btn btn-sm" data-wf-runs="${w.id}">${icon("clock")}Runs</button>
      <button type="button" class="btn btn-sm btn-icon btn-ghost" data-wf-edit="${w.id}" title="Edit workflow">${icon("edit")}</button>
      <button type="button" class="btn btn-sm btn-icon btn-ghost" data-wf-delete="${w.id}" title="Delete workflow" style="color:var(--red)">${icon("trash")}</button>
    </div></td>
  </tr>`;
}

function listHTML() {
  if (!workflows.length) {
    return `<div class="empty"><div class="empty-icon">${icon("layers")}</div><h3>No workflows yet</h3><p>A workflow runs steps by itself: when a monitor goes down, on a schedule, on a webhook, when a backup fails — or when you press Run now.</p><button type="button" class="btn btn-primary" data-wf-new>${icon("plus")}New workflow</button></div>`;
  }
  return `<div class="table-wrap"><table class="data">
    <thead><tr><th>Workflow</th><th>Enabled</th><th class="right">Actions</th></tr></thead>
    <tbody>${workflows.map(rowHTML).join("")}</tbody></table></div>`;
}

function paint() {
  const area = viewEl?.querySelector("#workflows-area");
  if (area) area.innerHTML = listHTML();
}

async function reload() {
  const d = await api("/workflows");
  workflows = d.items || [];
  paint();
}

function openWorkflowModal(wf) {
  const editing = Boolean(wf);
  const w = wf || { name: "", enabled: false, trigger_type: "manual", trigger_config: "{}", steps: "[]", webhook_token: "" };
  let tcfg = {};
  try { tcfg = JSON.parse(w.trigger_config || "{}"); } catch (err) { /* ignore */ }
  const body = `<form id="wf-form" novalidate>
    <div class="form-error" id="wf-error" role="alert"></div>
    <div class="form-grid">
      <div class="field"><label for="wf-name">Name</label><input class="input" id="wf-name" maxlength="80" value="${esc(w.name)}" placeholder="Restart the shop when it goes down" autocomplete="off"></div>
      <div class="field"><label for="wf-trigger">Trigger</label><select class="input" id="wf-trigger">
        ${Object.entries(TRIGGER_LABEL).map(([v, l]) => `<option value="${v}" ${w.trigger_type === v ? "selected" : ""}>${esc(l)}</option>`).join("")}
      </select></div>
      <div class="field" id="wf-sched-interval" style="display:none"><label for="wf-interval">Schedule</label><select class="input" id="wf-interval">
        <option value="hourly" ${tcfg.interval === "hourly" ? "selected" : ""}>Every hour</option>
        <option value="daily" ${tcfg.interval === "daily" ? "selected" : ""}>Every day</option>
        <option value="weekly" ${tcfg.interval === "weekly" ? "selected" : ""}>Every week</option>
      </select></div>
      <div class="field" id="wf-sched-time" style="display:none"><label for="wf-hour">Time (UTC)</label>
        <div class="row" style="gap:6px"><input class="input" id="wf-hour" type="number" min="0" max="23" value="${esc(String(tcfg.hour ?? 3))}" style="width:80px"><input class="input" id="wf-minute" type="number" min="0" max="59" value="${esc(String(tcfg.minute ?? 0))}" style="width:80px"></div></div>
      <div class="field" id="wf-sched-weekday" style="display:none"><label for="wf-weekday">Weekday</label><select class="input" id="wf-weekday">
        ${["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"].map((d, i) => `<option value="${i}" ${Number(tcfg.weekday || 0) === i ? "selected" : ""}>${d}</option>`).join("")}
      </select></div>
      <div class="field"><label class="check" style="margin-top:22px"><input type="checkbox" id="wf-enabled" ${w.enabled ? "checked" : ""}><span>Enabled</span></label></div>
      <div class="field span-2"><label for="wf-steps">Steps (JSON array)</label>
        <textarea class="input mono" id="wf-steps" rows="10" spellcheck="false">${esc(w.steps && w.steps !== "[]" ? w.steps : STEP_TEMPLATE)}</textarea>
        <div class="hint">Step types: <code>http_request</code> {url, method, body}, <code>send_alert</code> {subject, message}, <code>service_action</code> {action: start|stop|restart, kind: systemd|docker, name}, <code>run_backup</code> {what: schedule|panel}, <code>wait</code> {seconds}, <code>if</code> {key, equals, steps, else}. Placeholders: {{trigger}}, {{workflow}}, {{monitor}}, {{site}}, {{error}} and webhook JSON fields.</div></div>
    </div>
    ${w.webhook_token ? `<div class="field"><label>Webhook URL</label><div class="row" style="gap:6px"><input class="input mono" id="wf-hook" readonly value="${esc(`${location.origin}/api/workflow-hooks/${w.webhook_token}`)}"><button type="button" class="btn btn-sm" data-wf-copy>${icon("copy")}Copy</button></div></div>` : ""}
  </form>`;
  const modal = openModal({
    title: editing ? "Edit workflow" : "New workflow",
    sub: "Workflows run as the panel on this server.", size: "wide", body,
    footer: `<button type="button" class="btn" data-cancel>Cancel</button><button type="button" class="btn btn-primary" id="wf-save">${icon("save")}Save workflow</button>`,
  });
  const q = (s) => modal.bodyEl.querySelector(s);
  const err = q("#wf-error");
  const syncTrigger = () => {
    const isSched = q("#wf-trigger").value === "schedule";
    q("#wf-sched-interval").style.display = isSched ? "" : "none";
    q("#wf-sched-time").style.display = isSched ? "" : "none";
    q("#wf-sched-weekday").style.display = isSched && q("#wf-interval").value === "weekly" ? "" : "none";
  };
  q("#wf-trigger").addEventListener("change", syncTrigger);
  q("#wf-interval").addEventListener("change", syncTrigger);
  syncTrigger();
  modal.footerEl.querySelector("[data-cancel]").addEventListener("click", modal.close);
  modal.bodyEl.addEventListener("click", async (e) => {
    if (e.target.closest("[data-wf-copy]")) { const inp = q("#wf-hook"); if (inp) await copyText(inp.value, e.target.closest("[data-wf-copy]")); }
  });
  const save = modal.footerEl.querySelector("#wf-save");
  save.addEventListener("click", async () => {
    hideFormError(err);
    let steps;
    try { steps = JSON.parse(q("#wf-steps").value || "[]"); } catch (e) { showFormError(err, "Steps must be valid JSON."); return; }
    const trigger = q("#wf-trigger").value;
    const payload = {
      name: q("#wf-name").value.trim(), trigger_type: trigger, enabled: q("#wf-enabled").checked, steps,
      trigger_config: trigger === "schedule"
        ? { interval: q("#wf-interval").value, hour: Number(q("#wf-hour").value) || 0, minute: Number(q("#wf-minute").value) || 0, weekday: Number(q("#wf-weekday").value) || 0 }
        : {},
    };
    if (!payload.name) { showFormError(err, "Enter a name for the workflow."); return; }
    setBusy(save, true, "Saving…");
    try {
      if (editing) await api(`/workflows/${wf.id}`, { method: "PUT", body: payload });
      else await api("/workflows", { method: "POST", body: payload });
      modal.close(); toast(editing ? "Workflow saved." : "Workflow created."); await reload();
    } catch (e) { setBusy(save, false); showFormError(err, e.message || "Could not save the workflow."); }
  });
}

async function openRunsModal(wf) {
  const d = await api(`/workflows/${wf.id}/runs`);
  const runs = d.items || [];
  const rows = runs.length ? runs.map((r) => `<tr>
    <td class="nowrap muted">${esc(fmtDateTime(r.started_at))}</td>
    <td><span class="badge badge-gray">${esc(r.trigger)}</span></td>
    <td><span class="badge ${r.status === "success" ? "badge-green" : r.status === "running" ? "badge-blue" : "badge-red"}">${esc(r.status)}</span></td>
    <td class="muted" style="max-width:220px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap" title="${esc(r.detail)}">${esc(r.detail)}</td>
    <td><button type="button" class="btn btn-sm" data-run-view="${r.id}">Log</button></td>
  </tr>`).join("") : `<tr><td colspan="5" class="muted">No runs yet.</td></tr>`;
  const body = `<div class="table-wrap"><table class="data"><thead><tr><th>Started</th><th>Trigger</th><th>Status</th><th>Detail</th><th></th></tr></thead><tbody>${rows}</tbody></table></div>
    <pre class="logs-pre" id="wf-run-log" style="display:none;margin-top:12px;max-height:320px"></pre>`;
  const modal = openModal({ title: "Runs", sub: wf.name, size: "wide", body, footer: `<button type="button" class="btn" data-close>Close</button>` });
  modal.bodyEl.addEventListener("click", async (e) => {
    const btn = e.target.closest("[data-run-view]");
    if (!btn) return;
    try {
      const r = await api(`/workflow-runs/${btn.dataset.runView}`);
      const pre = modal.bodyEl.querySelector("#wf-run-log");
      pre.style.display = "block";
      pre.textContent = (r.run.log || "") || "(no log output)";
    } catch (err) { toast(err.message, "error"); }
  });
}

export async function render(view) {
  viewEl = view;
  view.innerHTML = `
    <div class="page-head">
      <div><h1>Workflows</h1><p class="page-sub">Automate restarts, alerts, backups and HTTP calls from triggers like monitors, schedules, webhooks and backup failures.</p></div>
      <div class="page-actions"><button type="button" class="btn" data-wf-refresh>${icon("refresh")}Refresh</button><button type="button" class="btn btn-primary" data-wf-new>${icon("plus")}New workflow</button></div>
    </div>
    <section class="panel"><div id="workflows-area">Loading…</div></section>`;
  await reload();

  view.addEventListener("click", async (e) => {
    const btn = e.target.closest("button");
    if (!btn) return;
    const find = (id) => workflows.find((x) => String(x.id) === String(id));
    if (btn.matches("[data-wf-refresh]")) { setBusy(btn, true, "Refreshing…"); try { await reload(); toast("Workflows refreshed."); } catch (err) { toast(err.message, "error"); } finally { setBusy(btn, false); } return; }
    if (btn.matches("[data-wf-new]")) { openWorkflowModal(null); return; }
    if (btn.matches("[data-wf-edit]")) { const w = find(btn.dataset.wfEdit); if (w) openWorkflowModal(w); return; }
    if (btn.matches("[data-wf-runs]")) { const w = find(btn.dataset.wfRuns); if (w) openRunsModal(w); return; }
    if (btn.matches("[data-wf-toggle]")) {
      const w = find(btn.dataset.wfToggle); if (!w) return;
      try {
        await api(`/workflows/${w.id}`, { method: "PUT", body: { name: w.name, trigger_type: w.trigger_type, trigger_config: JSON.parse(w.trigger_config || "{}"), steps: JSON.parse(w.steps || "[]"), enabled: !w.enabled } });
        toast(!w.enabled ? "Workflow enabled." : "Workflow disabled."); await reload();
      } catch (err) { toast(err.message, "error"); }
      return;
    }
    if (btn.matches("[data-wf-run]")) {
      setBusy(btn, true, "Running…");
      try {
        const res = await api(`/workflows/${btn.dataset.wfRun}/run`, { method: "POST", body: {} });
        const status = res.run?.status;
        toast(status === "success" ? "Workflow finished successfully." : `Workflow ${status}: ${res.run?.detail || ""}`, status === "success" ? "success" : "error");
        await reload();
      } catch (err) { toast(err.message, "error"); } finally { setBusy(btn, false); }
      return;
    }
    if (btn.matches("[data-wf-delete]")) {
      const w = find(btn.dataset.wfDelete); if (!w) return;
      if (!(await confirmDialog({ title: "Delete workflow?", message: `"${w.name}" and its run history will be removed.`, confirmText: "Delete", danger: true }))) return;
      try { await api(`/workflows/${w.id}`, { method: "DELETE" }); toast("Workflow deleted."); await reload(); } catch (err) { toast(err.message, "error"); }
    }
  });
}
