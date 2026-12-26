import { api } from "../runtime.js";
import {
  icon, esc, toast, openModal, confirmDialog, setBusy, showFormError, hideFormError, fmtDateTime,
} from "../ui.js";

let viewEl = null;
let jobs = [];
let cronFile = "";
let dryRun = false;

function tableHTML() {
  if (!jobs.length) {
    return `<div class="empty"><div class="empty-icon">${icon("clock")}</div><h3>No scheduled cron jobs yet</h3><p>Add a command to run on a cron schedule. Jobs are written to <code>${esc(cronFile)}</code> and run as root.</p><button type="button" class="btn btn-primary" data-cron-new>${icon("plus")}New cron job</button></div>`;
  }
  const rows = jobs.map((j) => `<tr>
    <td><div class="cell-text"><span class="cell-title">${esc(j.name)}</span><span class="cell-sub">Created ${esc(fmtDateTime(j.created_at))}</span></div></td>
    <td><code class="mono nowrap">${esc(j.schedule)}</code></td>
    <td><code class="mono" style="display:block;max-width:430px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap" title="${esc(j.command)}">${esc(j.command)}</code></td>
    <td><button type="button" class="status-toggle ${j.enabled ? "" : "off"}" data-cron-toggle="${j.id}" title="${j.enabled ? "Click to disable" : "Click to enable"}"><span class="status-dot"></span>${j.enabled ? "Enabled" : "Disabled"}</button></td>
    <td><div class="row-actions">
      <button type="button" class="btn btn-sm btn-icon btn-ghost" data-cron-edit="${j.id}" title="Edit job" aria-label="Edit ${esc(j.name)}">${icon("edit")}</button>
      <button type="button" class="btn btn-sm btn-icon btn-ghost" data-cron-delete="${j.id}" title="Delete job" aria-label="Delete ${esc(j.name)}" style="color:var(--red)">${icon("trash")}</button>
    </div></td>
  </tr>`).join("");
  return `<div class="table-wrap"><table class="data">
    <thead><tr><th>Job</th><th>Schedule</th><th>Command</th><th>Status</th><th class="right">Actions</th></tr></thead>
    <tbody>${rows}</tbody></table></div>`;
}

function paint() {
  const area = viewEl?.querySelector("#cron-area");
  if (area) area.innerHTML = tableHTML();
  const note = viewEl?.querySelector("#cron-dryrun");
  if (note) note.classList.toggle("hidden", !dryRun);
}

async function reload() {
  const d = await api("/cron");
  jobs = d.items || [];
  cronFile = d.file || "";
  dryRun = Boolean(d.dry_run);
  paint();
}

const PRESETS = [
  ["Every 15 minutes", "*/15 * * * *"],
  ["Hourly", "0 * * * *"],
  ["Daily 03:00", "0 3 * * *"],
  ["Weekly Sun 04:00", "0 4 * * 0"],
  ["Monthly 1st 05:00", "0 5 1 * *"],
];

function openCronModal(job) {
  const editing = Boolean(job);
  const j = job || { name: "", schedule: "0 3 * * *", command: "", enabled: true };
  const body = `<form id="cron-form" novalidate>
    <div class="form-error" id="cron-error" role="alert"></div>
    <div class="notice" style="margin-bottom:12px">${icon("info")}<div>Commands run <strong>as root</strong> through the system cron daemon. Keep commands to a single line and double-check them before saving.</div></div>
    <div class="form-grid">
      <div class="field"><label for="cron-name">Name</label><input class="input" id="cron-name" maxlength="80" value="${esc(j.name)}" placeholder="Nightly cache cleanup" autocomplete="off"></div>
      <div class="field"><label class="check" style="margin-top:22px"><input type="checkbox" id="cron-enabled" ${j.enabled ? "checked" : ""}><span>Enabled</span></label></div>
      <div class="field span-2"><label for="cron-schedule">Schedule (5 fields: minute hour day month weekday)</label>
        <input class="input mono" id="cron-schedule" value="${esc(j.schedule)}" placeholder="0 3 * * *" autocomplete="off" spellcheck="false">
        <div class="row wrap" style="gap:5px;margin-top:7px">${PRESETS.map(([label, expr]) => `<button type="button" class="btn btn-sm" data-cron-preset="${esc(expr)}">${esc(label)}</button>`).join("")}</div>
      </div>
      <div class="field span-2"><label for="cron-command">Command</label><input class="input mono" id="cron-command" maxlength="500" value="${esc(j.command)}" placeholder="/usr/bin/php /var/www/example.com/cron.php >/dev/null 2>&1" autocomplete="off" spellcheck="false"><div class="hint">Single line, up to 500 characters. Redirect output if you don't want cron emails.</div></div>
    </div>
  </form>`;
  const m = openModal({
    title: editing ? "Edit cron job" : "New cron job",
    sub: "Runs as root via " + cronFile,
    size: "wide",
    body,
    footer: `<button type="button" class="btn" data-cancel>Cancel</button><button type="button" class="btn btn-primary" id="cron-save">${icon("save")}Save job</button>`,
  });
  const q = (sel) => m.bodyEl.querySelector(sel);
  const err = q("#cron-error");
  m.bodyEl.addEventListener("click", (e) => {
    const b = e.target.closest("[data-cron-preset]");
    if (b) q("#cron-schedule").value = b.dataset.cronPreset;
  });
  const save = m.footerEl.querySelector("#cron-save");
  m.footerEl.querySelector("[data-cancel]").addEventListener("click", m.close);
  setTimeout(() => q("#cron-name").focus(), 60);
  save.addEventListener("click", async () => {
    hideFormError(err);
    const payload = {
      name: q("#cron-name").value.trim(),
      schedule: q("#cron-schedule").value.trim(),
      command: q("#cron-command").value.trim(),
      enabled: q("#cron-enabled").checked,
    };
    if (!payload.name) { showFormError(err, "Enter a name for this job."); return; }
    if (!payload.schedule) { showFormError(err, "Enter a cron schedule."); return; }
    if (!payload.command) { showFormError(err, "Enter a command to run."); return; }
    setBusy(save, true, "Saving…");
    try {
      if (editing) await api(`/cron/${job.id}`, { method: "PUT", body: payload });
      else await api("/cron", { method: "POST", body: payload });
      m.close();
      toast(editing ? "Cron job updated." : "Cron job created.");
      await reload();
    } catch (e) {
      setBusy(save, false);
      showFormError(err, e.message || "Could not save the cron job.");
    }
  });
}

export async function render(view) {
  viewEl = view;
  const d = await api("/cron");
  jobs = d.items || [];
  cronFile = d.file || "";
  dryRun = Boolean(d.dry_run);
  view.innerHTML = `
    <div class="page-head">
      <div><h1>Cron</h1><p class="page-sub">Scheduled commands written to a managed <code>/etc/cron.d</code> file.</p></div>
      <div class="page-actions"><button type="button" class="btn" data-cron-refresh>${icon("refresh")}Refresh</button><button type="button" class="btn btn-primary" data-cron-new>${icon("plus")}New cron job</button></div>
    </div>
    <div class="notice" id="cron-dryrun" style="margin-bottom:14px">${icon("info")}<div><strong>Dry-run mode:</strong> cron jobs are listed, but changes are disabled.</div></div>
    <div class="notice dns-info" style="margin-bottom:14px">${icon("info")}<div>Managed file: <code>${esc(cronFile)}</code>. Jobs run as <strong>root</strong>; keep the server timezone in mind (currently UTC on most servers).</div></div>
    <section class="panel"><div id="cron-area">${tableHTML()}</div></section>`;
  paint();

  view.addEventListener("click", async (e) => {
    const btn = e.target.closest("button");
    if (!btn) return;
    if (btn.matches("[data-cron-refresh]")) { setBusy(btn, true, "Refreshing…"); try { await reload(); toast("Cron jobs refreshed."); } catch (err) { toast(err.message, "error"); } finally { setBusy(btn, false); } return; }
    if (btn.matches("[data-cron-new]")) { openCronModal(null); return; }
    const find = (id) => jobs.find((x) => String(x.id) === String(id));
    if (btn.matches("[data-cron-edit]")) { const j = find(btn.dataset.cronEdit); if (j) openCronModal(j); return; }
    if (btn.matches("[data-cron-toggle]")) {
      const j = find(btn.dataset.cronToggle);
      if (!j) return;
      try {
        await api(`/cron/${j.id}`, { method: "PUT", body: { name: j.name, schedule: j.schedule, command: j.command, enabled: !j.enabled } });
        toast(!j.enabled ? "Cron job enabled." : "Cron job disabled.");
        await reload();
      } catch (err) { toast(err.message, "error"); }
      return;
    }
    if (btn.matches("[data-cron-delete]")) {
      const j = find(btn.dataset.cronDelete);
      if (!j) return;
      const ok = await confirmDialog({ title: "Delete cron job?", message: `Delete <strong>${esc(j.name)}</strong> (<code>${esc(j.schedule)}</code>)? It will be removed from the cron file immediately.`, confirmText: "Delete job", danger: true });
      if (!ok) return;
      try { const res = await api(`/cron/${j.id}`, { method: "DELETE" }); toast(res.message || "Cron job deleted."); await reload(); } catch (err) { toast(err.message, "error"); }
    }
  });
}
