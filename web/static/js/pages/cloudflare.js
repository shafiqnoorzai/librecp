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
  view.innerHTML = `<div class="page-head"><div><h1>Cloudflare</h1><p class="page-sub">Manage Cloudflare DNS records and edge TLS/HTTPS settings without leaving the panel.</p></div><div class="page-actions"><button type="button" class="btn btn-primary" data-cf-sync-sites ${data.configured ? "" : "disabled"}>${icon("refresh")}Sync existing sites</button><button type="button" class="btn" data-cf-refresh>${icon("refresh")}Refresh</button></div></div><div id="cf-root"></div>`;
  paint();
  if (data.configured && !data.error && data.zones?.length) await loadZone();

  view.addEventListener("click", async (e) => {
    const btn = e.target.closest("button");
    if (!btn) return;
    if (btn.matches("[data-cf-sync-sites]")) {
      if (!data.configured) { toast("Connect Cloudflare first.", "warn"); return; }
      const ok = await confirmDialog({
        title: "Sync existing websites to Cloudflare DNS?",
        message: "VPSDeck will check every existing website and create/update its <strong>A, AAAA and www CNAME</strong> records in the matching Cloudflare zone. Existing matching records are updated in place; previously managed records for changed domains are cleaned up. Runs even if automatic DNS is toggled off.",
        confirmText: "Sync existing sites",
      });
      if (!ok) return;
      setBusy(btn, true, "Syncing…");
      try {
        const res = await api("/cloudflare/sync-sites", { method: "POST", body: {} });
        toast(res.message || "Existing sites synced.", res.failed ? "warn" : "success");
        if (res.errors && res.errors.length) toast("DNS sync errors: " + res.errors.slice(0, 3).join("; "), "error");
        data = await api("/cloudflare");
        if (data.configured && !data.error && data.zones?.length) await loadZone(); else paint();
      } catch (ex) {
        setBusy(btn, false);
        toast(ex.message || "Could not sync existing sites.", "error");
      }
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
