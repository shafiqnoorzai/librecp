import { api } from "../runtime.js";
import {
  icon, esc, toast, openModal, confirmDialog, setBusy, showFormError, hideFormError, copyText, fmtDateTime,
} from "../ui.js";

let viewEl = null;
let pages = [];
let monitors = [];
let sites = [];

function publicURL(slug, suffix = "") {
  return `${location.origin}/status/${slug}${suffix}`;
}

function pageRow(p) {
  return `<tr>
    <td><div class="cell-text"><span class="cell-title">${esc(p.title)}</span><span class="cell-sub mono">/status/${esc(p.slug)}</span></div></td>
    <td><span class="badge ${p.visibility === "public" ? "badge-green" : "badge-gray"}">${esc(p.visibility)}</span></td>
    <td><span class="badge ${p.enabled ? "badge-teal" : "badge-gray"}">${p.enabled ? "On" : "Off"}</span></td>
    <td><span class="mono">${esc(String((p.items || []).length))}</span></td>
    <td><div class="row-actions">
      <button type="button" class="btn btn-sm" data-sp-edit="${p.id}">${icon("edit")}Edit</button>
      <button type="button" class="btn btn-sm" data-sp-open="${esc(p.slug)}" ${p.enabled ? "" : "disabled"}>${icon("external")}Open</button>
      <button type="button" class="btn btn-sm btn-icon btn-ghost" data-sp-delete="${p.id}" title="Delete status page" style="color:var(--red)">${icon("trash")}</button>
    </div></td>
  </tr>`;
}

function listHTML() {
  if (!pages.length) {
    return `<div class="empty"><div class="empty-icon">${icon("globe")}</div><h3>No status pages yet</h3><p>Publish a page that shows your monitors and websites as up or down, with 90-day uptime bars and your incidents.</p><button type="button" class="btn btn-primary" data-sp-new>${icon("plus")}New status page</button></div>`;
  }
  return `<div class="table-wrap"><table class="data">
    <thead><tr><th>Page</th><th>Visibility</th><th>Status</th><th>Items</th><th class="right">Actions</th></tr></thead>
    <tbody>${pages.map(pageRow).join("")}</tbody></table></div>`;
}

function paint() {
  const area = viewEl?.querySelector("#status-pages-area");
  if (area) area.innerHTML = listHTML();
}

async function reload() {
  const [sp, mon, st] = await Promise.all([api("/status-pages"), api("/monitors"), api("/sites")]);
  pages = sp.items || [];
  monitors = mon.items || [];
  sites = st.items || [];
  paint();
}

function itemRowHTML(kind, id, label, item) {
  const checked = item ? "checked" : "";
  const mode = item?.mode || "on";
  return `<div class="status-item-row" data-item-kind="${esc(kind)}" data-item-id="${esc(String(id))}" style="display:flex;gap:10px;align-items:center;padding:6px 0;border-bottom:1px solid var(--border)">
    <label class="check" style="flex:1"><input type="checkbox" data-item-check ${checked}><span>${esc(label)}</span></label>
    <select class="input" data-item-mode style="max-width:140px" ${item ? "" : "disabled"}>
      <option value="on" ${mode === "on" ? "selected" : ""}>Always on</option>
      <option value="problems" ${mode === "problems" ? "selected" : ""}>Only when problems</option>
    </select>
    <input class="input" data-item-name placeholder="Name on page (optional)" value="${esc(item?.name || "")}" style="max-width:220px">
  </div>`;
}

function openPageModal(page) {
  const editing = Boolean(page);
  const p = page || { slug: "", title: "", description: "", visibility: "public", enabled: true, notice: "", notice_type: "notice", show_uptime: true, items: [] };
  const itemMap = new Map((p.items || []).map((it) => [`${it.kind}:${it.ref_id}`, it]));
  const monRows = monitors.map((m) => itemRowHTML("monitor", m.id, `Monitor · ${m.name}`, itemMap.get(`monitor:${m.id}`))).join("");
  const siteRows = sites.map((s) => itemRowHTML("site", s.id, `Website · ${s.domain}`, itemMap.get(`site:${s.id}`))).join("");
  const body = `<form id="sp-form" novalidate>
    <div class="form-error" id="sp-error" role="alert"></div>
    <div class="form-grid">
      <div class="field"><label for="sp-title">Title</label><input class="input" id="sp-title" maxlength="80" value="${esc(p.title)}" placeholder="Acme Status" autocomplete="off"></div>
      <div class="field"><label for="sp-slug">Address slug</label><input class="input mono" id="sp-slug" maxlength="48" value="${esc(p.slug)}" placeholder="status" autocomplete="off" spellcheck="false"><div class="hint">The page lives at /status/&lt;slug&gt;.</div></div>
      <div class="field span-2"><label for="sp-desc">Description</label><input class="input" id="sp-desc" maxlength="200" value="${esc(p.description)}" placeholder="Live status of our services" autocomplete="off"></div>
      <div class="field"><label for="sp-visibility">Visibility</label><select class="input" id="sp-visibility">
        <option value="public" ${p.visibility === "public" ? "selected" : ""}>Public — anyone with the link</option>
        <option value="private" ${p.visibility === "private" ? "selected" : ""}>Workspace only — signed-in users</option>
      </select></div>
      <div class="field"><label class="check" style="margin-top:22px"><input type="checkbox" id="sp-enabled" ${p.enabled ? "checked" : ""}><span>Status page is live</span></label></div>
      <div class="field"><label for="sp-notice-type">Notice type</label><select class="input" id="sp-notice-type">
        <option value="notice" ${p.notice_type === "notice" ? "selected" : ""}>Notice</option>
        <option value="maintenance" ${p.notice_type === "maintenance" ? "selected" : ""}>Maintenance</option>
        <option value="incident" ${p.notice_type === "incident" ? "selected" : ""}>Incident</option>
      </select></div>
      <div class="field"><label for="sp-notice">Notice message (optional)</label><input class="input" id="sp-notice" maxlength="300" value="${esc(p.notice)}" placeholder="Planned maintenance Sunday 02:00 UTC" autocomplete="off"></div>
      <div class="field span-2"><label class="check"><input type="checkbox" id="sp-uptime" ${p.show_uptime ? "checked" : ""}><span>Show 90-day uptime bars</span></label></div>
    </div>
    <div style="margin-top:14px"><strong>Monitors on the page</strong>${monRows || `<p class="muted">No monitors yet — create one on the Monitors page.</p>`}</div>
    <div style="margin-top:14px"><strong>Websites on the page</strong>${siteRows || `<p class="muted">No websites yet.</p>`}</div>
  </form>`;
  const modal = openModal({
    title: editing ? "Edit status page" : "New status page",
    sub: "Pick what shows and where visitors see it.", size: "wide", body,
    footer: `<button type="button" class="btn" data-cancel>Cancel</button><button type="button" class="btn btn-primary" id="sp-save">${icon("save")}Save status page</button>`,
  });
  const q = (s) => modal.bodyEl.querySelector(s);
  const err = q("#sp-error");
  modal.footerEl.querySelector("[data-cancel]").addEventListener("click", modal.close);
  modal.bodyEl.addEventListener("change", (e) => {
    const t = e.target;
    if (t.matches("[data-item-check]")) {
      const row = t.closest("[data-item-kind]");
      const modeSel = row.querySelector("[data-item-mode]");
      if (modeSel) modeSel.disabled = !t.checked;
    }
  });
  const save = modal.footerEl.querySelector("#sp-save");
  save.addEventListener("click", async () => {
    hideFormError(err);
    const payload = {
      slug: q("#sp-slug").value.trim().toLowerCase(), title: q("#sp-title").value.trim(),
      description: q("#sp-desc").value.trim(), visibility: q("#sp-visibility").value,
      enabled: q("#sp-enabled").checked, notice: q("#sp-notice").value.trim(),
      notice_type: q("#sp-notice-type").value, show_uptime: q("#sp-uptime").checked,
    };
    if (!payload.slug || !payload.title) { showFormError(err, "Enter a title and a slug."); return; }
    const items = [];
    modal.bodyEl.querySelectorAll("[data-item-kind]").forEach((row) => {
      if (!row.querySelector("[data-item-check]").checked) return;
      items.push({
        kind: row.dataset.itemKind, ref_id: Number(row.dataset.itemId),
        mode: row.querySelector("[data-item-mode]").value,
        name: row.querySelector("[data-item-name]").value.trim(),
      });
    });
    setBusy(save, true, "Saving…");
    try {
      let pageId = page?.id;
      if (editing) await api(`/status-pages/${page.id}`, { method: "PUT", body: payload });
      else pageId = (await api("/status-pages", { method: "POST", body: payload })).page.id;
      await api(`/status-pages/${pageId}/items`, { method: "PUT", body: { items } });
      modal.close(); toast(editing ? "Status page saved." : "Status page created."); await reload();
    } catch (e) { setBusy(save, false); showFormError(err, e.message || "Could not save the status page."); }
  });
}

export async function render(view) {
  viewEl = view;
  view.innerHTML = `
    <div class="page-head">
      <div><h1>Status pages</h1><p class="page-sub">Public uptime pages built from your monitors and websites, with 90-day bars and incidents.</p></div>
      <div class="page-actions"><button type="button" class="btn" data-sp-refresh>${icon("refresh")}Refresh</button><button type="button" class="btn btn-primary" data-sp-new>${icon("plus")}New status page</button></div>
    </div>
    <section class="panel"><div id="status-pages-area">Loading…</div></section>
    <section class="panel" style="margin-top:16px">
      <div class="panel-head"><h2>How it works</h2></div>
      <p class="muted" style="margin:0">Each page answers at <code>/status/&lt;slug&gt;</code> (HTML), <code>/status/&lt;slug&gt;.json</code> (JSON) and <code>/status/&lt;slug&gt;/badge.svg</code> (badge). Post incidents from the Monitors page — they appear here while open and for 14 days after resolving. A monitor that fails twice shows as down.</p>
    </section>`;
  await reload();

  view.addEventListener("click", async (e) => {
    const btn = e.target.closest("button");
    if (!btn) return;
    if (btn.matches("[data-sp-refresh]")) { setBusy(btn, true, "Refreshing…"); try { await reload(); toast("Status pages refreshed."); } catch (err) { toast(err.message, "error"); } finally { setBusy(btn, false); } return; }
    if (btn.matches("[data-sp-new]")) { openPageModal(null); return; }
    const page = pages.find((x) => String(x.id) === String(btn.dataset.spEdit));
    if (btn.matches("[data-sp-edit]")) { if (page) openPageModal(page); return; }
    if (btn.matches("[data-sp-delete]")) {
      if (!(await confirmDialog({ title: "Delete status page?", message: "Visitors will no longer see this page.", confirmText: "Delete", danger: true }))) return;
      try { await api(`/status-pages/${btn.dataset.spDelete}`, { method: "DELETE" }); toast("Status page deleted."); await reload(); } catch (err) { toast(err.message, "error"); }
      return;
    }
    if (btn.matches("[data-sp-open]")) { window.open(publicURL(btn.dataset.spOpen), "_blank", "noopener"); return; }
  });
  void copyText; void fmtDateTime; void sites;
}
