import { api } from "../runtime.js";
import { icon, esc, toast, openModal, confirmDialog, setBusy, showFormError, hideFormError, fmtDateTime } from "../ui.js";

let viewEl = null, data = null, zoneID = "", records = [], tls = { ssl_mode: "full", always_https: "on" };

function recordsHTML() {
  if (!records.length) return `<p class="form-note">No DNS records returned for this zone.</p>`;
  return `<div class="table-wrap" style="border:1px solid var(--line);border-radius:10px"><table class="data">
    <thead><tr><th>Type</th><th>Name</th><th>Content</th><th>TTL</th><th>Proxy</th><th class="right">Actions</th></tr></thead>
    <tbody>${records.map((r) => `<tr>
      <td><span class="badge badge-teal">${esc(r.type)}</span></td>
      <td><code class="mono">${esc(r.name)}</code></td>
      <td><code class="mono" style="display:block;max-width:300px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap" title="${esc(r.content)}">${esc(r.content)}</code></td>
      <td><span class="muted">${r.ttl === 1 ? "Auto" : esc(String(r.ttl))}</span></td>
      <td>${r.proxied ? `<span class="badge badge-amber">Proxied</span>` : `<span class="muted">DNS only</span>`}</td>
      <td><div class="row-actions"><button type="button" class="btn btn-sm btn-icon btn-ghost" data-cf-edit-record="${esc(r.id)}" title="Edit record" aria-label="Edit ${esc(r.name)}">${icon("edit")}</button><button type="button" class="btn btn-sm btn-icon btn-ghost" data-cf-del-record="${esc(r.id)}" title="Delete record" aria-label="Delete ${esc(r.name)}" style="color:var(--red)">${icon("trash")}</button></div></td>
    </tr>`).join("")}</tbody></table></div>`;
}

function workspaceHTML() {
  const zone = (data.zones || []).find((z) => z.id === zoneID);
  return `<div class="page-head" style="margin-top:2px">
      <div><h2 style="margin:0">${esc(zone?.name || "Zone")}</h2><p class="page-sub">DNS records and TLS settings served by Cloudflare</p></div>
      <div class="page-actions"><select class="input" id="cf-zone" style="min-width:220px">${(data.zones || []).map((z) => `<option value="${esc(z.id)}" ${z.id === zoneID ? "selected" : ""}>${esc(z.name)} — ${esc(z.status || "active")}</option>`).join("")}</select></div>
    </div>
    <div class="grid-2">
      <div class="stack">
        <section class="panel">
          <div class="panel-head"><div class="panel-title-row"><div class="panel-title">DNS records</div><div class="panel-sub">A, AAAA, CNAME, TXT and MX records in this zone</div></div><span class="badge badge-mono">${records.length} records</span></div>
          <div class="panel-body">
            <div id="cf-records">${recordsHTML()}</div>
            <div class="form-error" id="cf-rec-error" role="alert" style="margin-top:12px"></div>
            <div class="row wrap" style="align-items:flex-end;gap:8px;margin-top:14px">
              <div class="field" style="margin:0;flex:0 0 96px"><label for="cf-type">Type</label><select class="input" id="cf-type"><option>A</option><option>AAAA</option><option>CNAME</option><option>TXT</option><option>MX</option></select></div>
              <div class="field" style="margin:0;flex:1 1 170px"><label for="cf-name">Name</label><input class="input mono" id="cf-name" placeholder="www.example.com" autocomplete="off" spellcheck="false"></div>
              <div class="field" style="margin:0;flex:1 1 190px"><label for="cf-content">Content</label><input class="input mono" id="cf-content" placeholder="192.0.2.10" autocomplete="off" spellcheck="false"></div>
              <label class="check" style="margin-bottom:8px"><input type="checkbox" id="cf-proxied"><span>Proxy</span></label>
              <button type="button" class="btn btn-sm btn-primary" data-cf-add-record>${icon("plus")}Add record</button>
            </div>
            <p class="form-note" style="margin-top:8px">TTL is set to Auto for new records. Proxying applies to A, AAAA and CNAME only.</p>
          </div>
        </section>
      </div>
      <div class="stack">
        <section class="panel">
          <div class="panel-head"><div class="panel-title-row"><div class="panel-title">TLS / HTTPS</div><div class="panel-sub">Cloudflare edge SSL mode and Always Use HTTPS</div></div><span class="badge badge-green">${esc(tls.ssl_mode || "full")}</span></div>
          <div class="panel-body">
            <div class="form-error" id="cf-tls-error" role="alert"></div>
            <div class="form-grid">
              <div class="field"><label for="cf-ssl">SSL/TLS encryption mode</label><select class="input" id="cf-ssl">
                ${["off", "flexible", "full", "strict"].map((m) => `<option value="${m}" ${tls.ssl_mode === m ? "selected" : ""}>${m === "strict" ? "Full (strict)" : m === "full" ? "Full" : m === "flexible" ? "Flexible" : "Off"}</option>`).join("")}
              </select><div class="hint">Use <strong>Full (strict)</strong> when origin has a valid certificate (Caddy automatic HTTPS).</div></div>
              <div class="field"><label class="check" style="margin-top:22px"><input type="checkbox" id="cf-https" ${tls.always_https === "on" ? "checked" : ""}><span>Always Use HTTPS (redirect HTTP → HTTPS)</span></label></div>
            </div>
            <div class="row wrap" style="margin-top:14px"><button type="button" class="btn btn-sm btn-primary" data-cf-save-tls>${icon("save")}Save TLS settings</button></div>
          </div>
        </section>
        <section class="panel">
          <div class="panel-head"><div class="panel-title-row"><div class="panel-title">Connection &amp; DNS automation</div><div class="panel-sub">Cloudflare API token and automatic records for new websites</div></div><span class="badge badge-green">Connected</span></div>
          <div class="panel-body">
            <p class="form-note">The API token is stored encrypted server-side and never shown again. Required permissions: Zone:Read, DNS:Edit, Zone Settings:Edit.</p>
            <div class="stack" style="gap:9px;margin-top:12px">
              <label class="check"><input type="checkbox" id="cf-auto-dns" ${data.auto_dns !== false ? "checked" : ""}><span>Automatically create/update <strong>A, AAAA and www CNAME</strong> records when a website is created or its domain changes, and delete them when the website is deleted</span></label>
              <label class="check"><input type="checkbox" id="cf-auto-proxied" ${data.auto_dns_proxied ? "checked" : ""}><span>Proxy automatically created records through Cloudflare (orange cloud)</span></label>
            </div>
            <div class="row wrap" style="margin-top:12px;gap:8px">
              <button type="button" class="btn btn-sm btn-primary" data-cf-save-auto>${icon("save")}Save DNS automation</button>
              <button type="button" class="btn btn-sm" data-cf-disconnect>Disconnect Cloudflare</button>
            </div>
            <p class="form-note" style="margin-top:10px">Automation only applies to domains inside a zone visible to this token. Records are matched by name/type and updated in place; previously managed records are removed when the domain changes.</p>
          </div>
        </section>
      </div>
    </div>`;
}

function notConnectedHTML() {
  return `<section class="panel"><div class="panel-body" style="max-width:620px">
    <p class="form-note" style="line-height:1.55">Connect a Cloudflare API token to manage DNS records and TLS settings for your zones directly from VPSDeck. Create a token in Cloudflare → My Profile → API Tokens with <strong>Zone:Read</strong>, <strong>DNS:Edit</strong> and <strong>Zone Settings:Edit</strong> permissions.</p>
    <div class="form-error" id="cf-token-error" role="alert" style="margin-top:12px"></div>
    <div class="field" style="margin-top:10px"><label for="cf-token">Cloudflare API token</label><input class="input mono" id="cf-token" type="password" placeholder="Paste API token" autocomplete="new-password" spellcheck="false"></div>
    <button type="button" class="btn btn-primary" data-cf-connect>${icon("shield")}Connect Cloudflare</button>
  </div></section>`;
}

function paint() {
  if (!viewEl) return;
  const root = viewEl.querySelector("#cf-root");
  if (!data.configured) { root.innerHTML = notConnectedHTML(); return; }
  if (data.error) {
    root.innerHTML = `<div class="notice" style="margin-bottom:14px">${icon("info")}<div><strong>Cloudflare token error:</strong> ${esc(data.error)}</div></div><section class="panel"><div class="panel-body"><button type="button" class="btn btn-sm" data-cf-disconnect>Disconnect Cloudflare</button></div></section>`;
    return;
  }
  if (!(data.zones || []).length) { root.innerHTML = `<div class="panel"><div class="empty"><h3>No Cloudflare zones</h3><p>This token has no accessible zones.</p></div></div>`; return; }
  if (!zoneID || !data.zones.some((z) => z.id === zoneID)) zoneID = data.zones[0].id;
  root.innerHTML = workspaceHTML();
}

function openEditRecord(rec) {
  const types = ["A", "AAAA", "CNAME", "TXT", "MX"];
  const ttlOpts = [[1, "Auto"], [120, "2 minutes"], [300, "5 minutes"], [600, "10 minutes"], [3600, "1 hour"], [86400, "1 day"]];
  const body = `<form id="cf-edit-form" novalidate>
    <div class="form-error" id="cf-edit-error" role="alert"></div>
    <div class="form-grid">
      <div class="field"><label for="cfe-type">Type</label><select class="input" id="cfe-type">${types.map((t) => `<option value="${t}" ${rec.type === t ? "selected" : ""}>${t}</option>`).join("")}</select></div>
      <div class="field"><label for="cfe-name">Name</label><input class="input mono" id="cfe-name" value="${esc(rec.name)}" autocomplete="off" spellcheck="false"></div>
      <div class="field span-2"><label for="cfe-content">Content</label><textarea class="input mono" id="cfe-content" rows="3" spellcheck="false">${esc(rec.content)}</textarea><div class="hint">TXT values can be long; no surrounding quotes needed.</div></div>
      <div class="field"><label for="cfe-ttl">TTL</label><select class="input" id="cfe-ttl">${ttlOpts.map(([v, l]) => `<option value="${v}" ${Number(rec.ttl || 1) === v ? "selected" : ""}>${l}</option>`).join("")}</select></div>
      <div class="field"><label class="check" style="margin-top:22px"><input type="checkbox" id="cfe-proxied" ${rec.proxied ? "checked" : ""}><span>Proxy through Cloudflare (A/AAAA/CNAME only)</span></label></div>
    </div>
  </form>`;
  const m = openModal({
    title: `Edit ${rec.type} record`,
    sub: rec.name,
    size: "wide",
    body,
    footer: `<button type="button" class="btn" data-cancel>Cancel</button><button type="button" class="btn btn-primary" id="cfe-save">${icon("save")}Save record</button>`,
  });
  const q = (sel) => m.bodyEl.querySelector(sel);
  const err = q("#cf-edit-error");
  const save = m.footerEl.querySelector("#cfe-save");
  m.footerEl.querySelector("[data-cancel]").addEventListener("click", m.close);
  save.addEventListener("click", async () => {
    hideFormError(err);
    const payload = {
      type: q("#cfe-type").value,
      name: q("#cfe-name").value.trim(),
      content: q("#cfe-content").value.trim(),
      ttl: Number(q("#cfe-ttl").value) || 1,
      proxied: q("#cfe-proxied").checked,
    };
    if (!payload.name || !payload.content) { showFormError(err, "Record name and content are required."); return; }
    setBusy(save, true, "Saving…");
    try {
      await api(`/cloudflare/zones/${zoneID}/records/${rec.id}`, { method: "PUT", body: payload });
      m.close();
      toast("DNS record updated.");
      await loadZone();
    } catch (ex) {
      setBusy(save, false);
      showFormError(err, ex.message || "Could not update the record.");
    }
  });
  setTimeout(() => q("#cfe-name").focus(), 60);
}


const CF_SITE_STATUS = {
  ok: ["OK", "badge-green"],
  wrong: ["Wrong", "badge-red"],
  missing: ["Missing", "badge-amber"],
  no_zone: ["No Cloudflare zone", "badge-mono"],
  error: ["Error", "badge-red"],
};
const CF_RECORD_STATUS = {
  ok: ["OK", "badge-green"],
  wrong: ["Wrong", "badge-red"],
  missing: ["Missing", "badge-amber"],
};

function cfCheckLineHTML(c) {
  const [label, cls] = CF_RECORD_STATUS[c.status] || [c.status || "?", "badge-mono"];
  let detail;
  if (c.status === "ok") detail = `<span class="muted mono" style="font-size:11.5px">${esc(c.found || c.expected || "")}</span>`;
  else if (c.status === "missing") detail = `<span class="muted">expected <code class="mono">${esc(c.expected || "")}</code></span>`;
  else detail = `<span class="muted">found <code class="mono">${esc(c.found || "—")}</code> · expected <code class="mono">${esc(c.expected || "")}</code></span>`;
  return `<div class="row wrap" style="gap:6px;align-items:center;padding:2px 0;font-size:12.5px">
    <span class="badge ${cls}">${esc(label)}</span>
    <span class="badge badge-teal">${esc(c.type || "")}</span>
    <code class="mono">${esc(c.name || "")}</code>
    ${detail}
  </div>${c.detail ? `<div class="form-note" style="margin:0 0 4px 2px">${esc(c.detail)}</div>` : ""}`;
}

function cfCheckTableHTML(res, onlyProblems) {
  const sites = res.sites || [];
  const rows = [];
  for (const s of sites) {
    if (onlyProblems && (s.status === "ok" || s.status === "no_zone")) continue;
    const [label, cls] = CF_SITE_STATUS[s.status] || [s.status, "badge-mono"];
    let checksHTML;
    if (s.status === "no_zone") checksHTML = `<span class="form-note">Domain is not inside any Cloudflare zone visible to this token.</span>`;
    else if (s.status === "error") checksHTML = `<span class="form-note">${esc(s.error || "Could not list records.")}</span>`;
    else checksHTML = (s.checks || []).map(cfCheckLineHTML).join("");
    rows.push(`<tr>
      <td><span class="cell-title">${esc(s.domain || "")}</span><div class="cell-sub mono">${esc(s.zone || "—")}</div></td>
      <td><span class="badge ${cls}">${esc(label)}</span></td>
      <td>${checksHTML}</td>
    </tr>`);
  }
  if (!rows.length) return `<div class="empty" style="padding:28px 16px"><div class="empty-icon">${icon("check")}</div><h3>No problems found</h3><p>Every website matches its Cloudflare DNS records.</p></div>`;
  return `<div class="table-wrap" style="border:1px solid var(--line);border-radius:10px"><table class="data">
    <thead><tr><th>Website</th><th>Status</th><th>Cloudflare records vs expected</th></tr></thead>
    <tbody>${rows.join("")}</tbody></table></div>`;
}

function cfCheckBodyHTML(res) {
  const sum = res.summary || {};
  const rsum = res.record_summary || {};
  return `<div class="form-error" id="cf-check-error" role="alert"></div>
    <div class="row wrap" style="gap:8px;align-items:center;margin-bottom:12px">
      <span class="badge badge-green">OK ${esc(String(sum.ok || 0))}</span>
      <span class="badge badge-amber">Missing ${esc(String(sum.missing || 0))}</span>
      <span class="badge badge-red">Wrong ${esc(String(sum.wrong || 0))}</span>
      ${sum.error ? `<span class="badge badge-red">Error ${esc(String(sum.error))}</span>` : ""}
      ${sum.no_zone ? `<span class="badge badge-mono">Not in Cloudflare ${esc(String(sum.no_zone))}</span>` : ""}
      <span class="form-note">Checked ${esc(String(res.checked || 0))} website(s) · ${esc(String(rsum.ok || 0))} records OK, ${esc(String(rsum.missing || 0))} missing, ${esc(String(rsum.wrong || 0))} wrong.</span>
    </div>
    <div class="toolbar" style="margin-bottom:10px">
      <label class="check"><input type="checkbox" id="cf-check-only-problems"><span>Only show problems</span></label>
      <div class="spacer"></div>
      <span class="form-note">Expected: A → ${esc(res.ipv4 || "—")} · AAAA → ${esc(res.ipv6 || "—")} · www CNAME → website domain · ${res.proxied ? "proxied" : "DNS only"}.</span>
    </div>
    <div id="cf-check-table">${cfCheckTableHTML(res, false)}</div>`;
}

function cfCheckProblems(res) {
  const sum = res.summary || {};
  return (sum.missing || 0) + (sum.wrong || 0) + (sum.error || 0);
}

function paintCheckModal(m, res) {
  m.bodyEl.innerHTML = cfCheckBodyHTML(res);
  const box = m.bodyEl.querySelector("#cf-check-only-problems");
  box.addEventListener("change", () => { m.bodyEl.querySelector("#cf-check-table").innerHTML = cfCheckTableHTML(res, box.checked); });
  const fixBtn = m.footerEl.querySelector("#cf-check-fix");
  if (fixBtn) fixBtn.classList.toggle("hidden", cfCheckProblems(res) === 0);
}

function openSiteCheckModal(res) {
  const m = openModal({
    title: "Cloudflare DNS check — websites",
    sub: "Compare each website's expected records with what is in Cloudflare right now",
    size: "wide",
    body: cfCheckBodyHTML(res),
    footer: `<button type="button" class="btn" data-cancel>Close</button><button type="button" class="btn btn-primary" id="cf-check-fix">${icon("refresh")}Fix with sync</button>`,
  });
  paintCheckModal(m, res);
  m.footerEl.querySelector("[data-cancel]").addEventListener("click", m.close);
  const fixBtn = m.footerEl.querySelector("#cf-check-fix");
  fixBtn.addEventListener("click", async () => {
    const ok = await confirmDialog({
      title: "Fix with sync?",
      message: `VPSDeck will run the Cloudflare DNS sync now: create or update the missing/wrong records shown here and remove stale records it created.<br><span class="muted">Pre-existing records not created by VPSDeck are never deleted.</span>`,
      confirmText: "Run sync now",
    });
    if (!ok) return;
    setBusy(fixBtn, true, "Applying sync…");
    try {
      const out = await api("/cloudflare/sync-sites", { method: "POST", body: { confirm: true } });
      toast(out.message || "Cloudflare DNS sync applied.", out.failed ? "warn" : "success");
      if (out.errors && out.errors.length) toast("DNS sync errors: " + out.errors.slice(0, 3).join("; "), "error", 9000);
      const next = await api("/cloudflare/site-check");
      setBusy(fixBtn, false);
      paintCheckModal(m, next);
      data = await api("/cloudflare");
      if (data.configured && !data.error && data.zones?.length) await loadZone(); else paint();
    } catch (ex) {
      setBusy(fixBtn, false);
      const err = m.bodyEl.querySelector("#cf-check-error");
      if (err) showFormError(err, ex.message || "Could not apply Cloudflare DNS sync.");
      else toast(ex.message || "Could not apply Cloudflare DNS sync.", "error");
    }
  });
}

async function loadZone() {
  if (!zoneID) return;
  try {
    const [r, t] = await Promise.all([api(`/cloudflare/zones/${zoneID}/records`), api(`/cloudflare/zones/${zoneID}/tls`)]);
    records = r.records || [];
    tls = t || tls;
    paint();
  } catch (err) {
    toast(err.message || "Could not load Cloudflare zone.", "error");
  }
}

export async function render(view) {
  viewEl = view;
  data = await api("/cloudflare");
  view.innerHTML = `<div class="page-head"><div><h1>Cloudflare</h1><p class="page-sub">Manage Cloudflare DNS records and edge TLS/HTTPS settings without leaving the panel.</p></div><div class="page-actions"><button type="button" class="btn" data-cf-check-sites ${data.configured ? "" : "disabled"}>${icon("search")}Check websites</button><button type="button" class="btn btn-primary" data-cf-sync-sites ${data.configured ? "" : "disabled"}>${icon("refresh")}Sync existing sites</button><button type="button" class="btn" data-cf-refresh>${icon("refresh")}Refresh</button></div></div><div id="cf-root"></div>`;
  paint();
  if (data.configured && !data.error && data.zones?.length) await loadZone();

  view.addEventListener("click", async (e) => {
    const btn = e.target.closest("button");
    if (!btn) return;
    if (btn.matches("[data-cf-check-sites]")) {
      if (!data.configured) { toast("Connect Cloudflare first.", "warn"); return; }
      setBusy(btn, true, "Checking…");
      try {
        const res = await api("/cloudflare/site-check");
        setBusy(btn, false);
        openSiteCheckModal(res);
      } catch (ex) { setBusy(btn, false); toast(ex.message || "Could not check Cloudflare DNS.", "error"); }
      return;
    }
    if (btn.matches("[data-cf-sync-sites]")) {
      if (!data.configured) { toast("Connect Cloudflare first.", "warn"); return; }
      setBusy(btn, true, "Building diff…");
      let plan;
      try {
        plan = await api("/cloudflare/sync-sites", { method: "POST", body: { preview: true } });
        setBusy(btn, false);
      } catch (ex) { setBusy(btn, false); toast(ex.message || "Could not preview Cloudflare DNS changes.", "error"); return; }
      const changes = plan.changes || [];
      if (!changes.length) {
        toast(`Everything is in sync — no Cloudflare changes needed.${plan.kept_unmanaged ? ` Kept ${plan.kept_unmanaged} pre-existing record(s) not created by VPSDeck.` : ""}`);
        return;
      }
      const sum = plan.summary || {};
      const opLabel = { create: ["Create", "badge-green"], update: ["Update", "badge-amber"], delete: ["Delete", "badge-red"] };
      const table = `<div class="table-wrap" style="border:1px solid var(--line);border-radius:10px"><table class="data">
        <thead><tr><th>Website</th><th>Action</th><th>Record</th><th>Name</th><th>Change</th></tr></thead>
        <tbody>${changes.map((c) => {
          const [label, cls] = opLabel[c.action] || [c.action, "badge-mono"];
          let change;
          if (c.action === "create") change = `<code class="mono">${esc(c.content || "")}</code>${c.proxied ? ` <span class="badge badge-amber">Proxied</span>` : ` <span class="badge badge-mono">DNS only</span>`}`;
          else if (c.action === "update") {
            const parts = [];
            if ((c.old_content || "") !== (c.content || "")) parts.push(`<code class="mono">${esc(c.old_content || "—")}</code> → <code class="mono">${esc(c.content || "")}</code>`);
            if (Boolean(c.old_proxied) !== Boolean(c.proxied)) parts.push(`proxy ${c.old_proxied ? "on" : "off"} → ${c.proxied ? "on" : "off"}`);
            change = parts.length ? parts.join(" · ") : `<code class="mono">${esc(c.content || "")}</code>`;
          } else {
            change = `<span class="muted">Delete VPSDeck-created record ${esc(c.record_id || "")}</span>`;
          }
          return `<tr>
            <td><span class="cell-title">${esc(c.domain || "")}</span><div class="cell-sub mono">${esc(c.zone_name || c.zone_id || "")}</div></td>
            <td><span class="badge ${cls}">${label}</span></td>
            <td><span class="badge badge-teal">${esc(c.type || "")}</span></td>
            <td><code class="mono" style="font-size:11.5px;white-space:normal;word-break:break-word">${esc(c.name || "")}</code></td>
            <td><div style="font-size:12px;white-space:normal;word-break:break-word">${change}</div></td>
          </tr>`;
        }).join("")}</tbody></table></div>`;
      const modalBody = `<div class="form-error" id="cf-sync-error" role="alert"></div>
        <div class="row wrap" style="gap:8px;align-items:center;margin-bottom:12px">
          <span class="badge badge-green">Create ${esc(String(sum.create || 0))}</span>
          <span class="badge badge-amber">Update ${esc(String(sum.update || 0))}</span>
          <span class="badge badge-red">Delete ${esc(String(sum.delete || 0))}</span>
          ${plan.kept_unmanaged ? `<span class="badge badge-mono">Kept ${esc(String(plan.kept_unmanaged))} unmanaged</span>` : ""}
          <span class="form-note">Checked ${esc(String(plan.checked || 0))} website(s).</span>
        </div>
        <div class="notice" style="margin-bottom:12px">${icon("info")}<div>Pre-existing A/AAAA/www records that were <strong>not created by VPSDeck</strong> are never deleted — they may be updated in place but are left untouched on cleanup. Only records VPSDeck created are deleted.</div></div>
        ${table}
        ${(plan.errors && plan.errors.length) ? `<div class="form-error" style="margin-top:10px">Preview warnings: ${esc(plan.errors.slice(0, 3).join("; "))}</div>` : ""}
        <p class="form-note" style="margin-top:10px">Nothing has been changed yet. Review the diff, then apply.</p>`;
      const m = openModal({
        title: "Cloudflare DNS sync — confirmation",
        sub: `Review ${changes.length} planned change(s) before applying to Cloudflare`,
        size: "wide",
        body: modalBody,
        footer: `<button type="button" class="btn" data-cancel>Cancel</button><button type="button" class="btn btn-primary" id="cf-apply-sync">${icon("save")}Apply ${changes.length} change${changes.length === 1 ? "" : "s"}</button>`,
      });
      const errBox = m.bodyEl.querySelector("#cf-sync-error");
      const applyBtn = m.footerEl.querySelector("#cf-apply-sync");
      m.footerEl.querySelector("[data-cancel]").addEventListener("click", m.close);
      applyBtn.addEventListener("click", async () => {
        hideFormError(errBox);
        setBusy(applyBtn, true, "Applying…");
        try {
          const res = await api("/cloudflare/sync-sites", { method: "POST", body: { confirm: true } });
          m.close();
          toast(res.message || "Cloudflare DNS sync applied.", res.failed ? "warn" : "success");
          if (res.errors && res.errors.length) toast("DNS sync errors: " + res.errors.slice(0, 3).join("; "), "error");
          data = await api("/cloudflare");
          if (data.configured && !data.error && data.zones?.length) await loadZone(); else paint();
        } catch (ex) {
          setBusy(applyBtn, false);
          showFormError(errBox, ex.message || "Could not apply Cloudflare DNS sync.");
        }
      });
      return;
    }
    if (btn.matches("[data-cf-refresh]")) {
      setBusy(btn, true, "Refreshing…");
      try { data = await api("/cloudflare"); if (data.configured && !data.error && data.zones?.length) await loadZone(); else paint(); toast("Cloudflare refreshed."); } catch (err) { toast(err.message, "error"); } finally { setBusy(btn, false); }
      return;
    }
    if (btn.matches("[data-cf-connect]")) {
      const err = view.querySelector("#cf-token-error");
      hideFormError(err);
      const token = view.querySelector("#cf-token").value.trim();
      if (!token) { showFormError(err, "Paste a Cloudflare API token."); return; }
      setBusy(btn, true, "Checking token…");
      try {
        data = await api("/cloudflare", { method: "PUT", body: { token } });
        toast("Cloudflare connected.");
        paint();
        if (data.zones?.length) await loadZone();
      } catch (ex) { setBusy(btn, false); showFormError(err, ex.message); }
      return;
    }
    if (btn.matches("[data-cf-disconnect]")) {
      const ok = await confirmDialog({ title: "Disconnect Cloudflare?", message: "VPSDeck will forget the stored Cloudflare API token. DNS changes must then be made in the Cloudflare dashboard.", confirmText: "Disconnect", danger: true });
      if (!ok) return;
      try { data = await api("/cloudflare", { method: "PUT", body: { clear_token: true } }); toast("Cloudflare disconnected."); paint(); } catch (ex) { toast(ex.message, "error"); }
      return;
    }
    if (btn.matches("[data-cf-save-auto]")) {
      setBusy(btn, true, "Saving…");
      try {
        data = await api("/cloudflare", { method: "PUT", body: { auto_dns: view.querySelector("#cf-auto-dns").checked, auto_dns_proxied: view.querySelector("#cf-auto-proxied").checked } });
        toast(data.auto_dns ? "Automatic Cloudflare DNS enabled." : "Automatic Cloudflare DNS disabled.");
        if (data.configured && data.zones?.length) await loadZone(); else paint();
      } catch (ex) { setBusy(btn, false); toast(ex.message || "Could not save DNS automation.", "error"); }
      return;
    }
    if (btn.matches("[data-cf-add-record]")) {
      const err = view.querySelector("#cf-rec-error");
      hideFormError(err);
      const payload = { type: view.querySelector("#cf-type").value, name: view.querySelector("#cf-name").value.trim(), content: view.querySelector("#cf-content").value.trim(), proxied: view.querySelector("#cf-proxied").checked, ttl: 1 };
      if (!payload.name || !payload.content) { showFormError(err, "Enter the record name and content."); return; }
      setBusy(btn, true, "Adding…");
      try {
        await api(`/cloudflare/zones/${zoneID}/records`, { method: "POST", body: payload });
        toast("DNS record created.");
        await loadZone();
      } catch (ex) { setBusy(btn, false); showFormError(err, ex.message); }
      return;
    }
    if (btn.matches("[data-cf-edit-record]")) {
      const rec = records.find((r) => String(r.id) === String(btn.dataset.cfEditRecord));
      if (rec) openEditRecord(rec);
      return;
    }
    if (btn.matches("[data-cf-del-record]")) {
      const ok = await confirmDialog({ title: "Delete DNS record?", message: "This removes the record from Cloudflare immediately. Sites or mail using it will stop resolving.", confirmText: "Delete record", danger: true });
      if (!ok) return;
      try {
        await api(`/cloudflare/zones/${zoneID}/records/${btn.dataset.cfDelRecord}`, { method: "DELETE" });
        toast("DNS record deleted.");
        await loadZone();
      } catch (ex) { toast(ex.message, "error"); }
      return;
    }
    if (btn.matches("[data-cf-save-tls]")) {
      const err = view.querySelector("#cf-tls-error");
      hideFormError(err);
      const payload = { ssl_mode: view.querySelector("#cf-ssl").value, always_https: view.querySelector("#cf-https").checked ? "on" : "off" };
      setBusy(btn, true, "Saving…");
      try {
        const res = await api(`/cloudflare/zones/${zoneID}/tls`, { method: "PUT", body: payload });
        toast(res.message || "TLS settings updated.");
        await loadZone();
      } catch (ex) { setBusy(btn, false); showFormError(err, ex.message); }
    }
  });
  view.addEventListener("change", async (e) => {
    if (e.target?.id === "cf-zone") { zoneID = e.target.value; await loadZone(); }
  });
}
