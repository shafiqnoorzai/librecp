import { api } from "../runtime.js";
import { icon, esc, toast, confirmDialog, setBusy, fmtDateTime } from "../ui.js";

let viewEl = null;
let data = null;
let hideUnused = false;

const SOURCE_META = {
  caddy: { label: "Caddy", cls: "badge-teal" },
  certbot: { label: "Certbot", cls: "badge-blue" },
  custom: { label: "Custom", cls: "badge-violet" },
};

function statusBadge(c) {
  if (c.status === "expired") return `<span class="badge badge-red">Expired</span>`;
  if (c.status === "expiring") return `<span class="badge badge-amber">Expiring soon</span>`;
  return `<span class="badge badge-green">Valid</span>`;
}

function daysText(days) {
  if (days < 0) return `expired ${Math.abs(days)} day${Math.abs(days) === 1 ? "" : "s"} ago`;
  if (days === 0) return "expires today";
  return `${days} day${days === 1 ? "" : "s"} left`;
}

function isUnused(c) {
  return c.unused !== undefined ? !!c.unused : !(c.site_ids || []).length;
}

function filteredItems() {
  const items = data.items || [];
  return hideUnused ? items.filter((c) => !isUnused(c)) : items;
}

function statsHTML() {
  const s = data.summary || {};
  return `<div class="count-item"><div class="count-icon teal">${icon("lock")}</div><div><div class="count-val">${esc(String(s.total || 0))}</div><div class="count-label">Certificates found</div></div></div>
    <div class="count-item"><div class="count-icon amber">${icon("clock")}</div><div><div class="count-val">${esc(String(s.expiring || 0))}</div><div class="count-label">Expiring within 30 days</div></div></div>
    <div class="count-item"><div class="count-icon coral">${icon("alert")}</div><div><div class="count-val">${esc(String(s.expired || 0))}</div><div class="count-label">Expired</div></div></div>`;
}

function tableHTML() {
  const all = data.items || [];
  const items = filteredItems();
  if (!all.length) {
    return `<div class="panel"><div class="empty">
      <div class="empty-icon">${icon("lock")}</div>
      <h3>No certificates found</h3>
      <p>LibreCP looks for Caddy-managed certificates, Certbot certificates and custom certificate files configured on websites.</p>
    </div></div>`;
  }
  if (!items.length) {
    return `<div class="panel"><div class="empty">
      <div class="empty-icon">${icon("lock")}</div>
      <h3>No unused certificates</h3>
      <p>Every certificate on this server matches a website. Uncheck “Hide unused” to see all certificates.</p>
    </div></div>`;
  }
  return `<div class="panel"><div class="table-wrap"><table class="data">
    <thead><tr><th>Certificate</th><th>Website</th><th>Source</th><th>Issuer</th><th>Expires</th><th>Status</th><th class="right">Action</th></tr></thead>
    <tbody>${items.map((c) => {
      const meta = SOURCE_META[c.source] || { label: c.source, cls: "" };
      const domains = c.domains || [];
      const sites = c.sites || [];
      const siteHTML = sites.length
        ? sites.map((s) => `<span class="badge badge-mono">${esc(s)}</span>`).join(" ")
        : `<span class="badge badge-amber" title="Not matched to any website">Unused</span>${c.in_caddy_config ? ` <span class="badge badge-mono" title="Domain is still referenced by a Caddy config file (panel, mail hostnames, …)">Caddy config</span>` : ""}`;
      return `<tr>
        <td><div class="cell-main"><span class="tile tile-site">${icon("lock")}</span><div class="cell-text"><span class="cell-title mono">${esc(c.common_name || domains[0] || "—")}</span><span class="cell-sub" title="${esc(domains.join(", "))}">${esc(domains.join(", "))}</span></div></div></td>
        <td>${siteHTML}</td>
        <td><span class="badge ${meta.cls}">${esc(meta.label)}</span></td>
        <td><span class="muted">${esc(c.issuer || "—")}</span></td>
        <td><span class="nowrap">${esc(fmtDateTime(c.not_after))}</span><div class="cell-sub">${esc(daysText(c.days_left))}</div></td>
        <td>${statusBadge(c)}</td>
        <td><div class="row-actions">${c.renewable && c.renew_name ? `<button type="button" class="btn btn-sm" data-cert-renew data-source="${esc(c.source)}" data-name="${esc(c.renew_name)}">${icon("refresh")}Renew</button>` : `<span class="form-note">${c.source === "custom" ? "Manual file" : "Not renewable here"}</span>`}</div></td>
      </tr>`;
    }).join("")}</tbody></table></div></div>`;
}

function pageHTML() {
  const s = data.summary || {};
  const all = data.items || [];
  const items = filteredItems();
  const renewable = all.some((c) => c.renewable && c.renew_name);
  const removable = s.removable || 0;
  const alarm = (s.expired || 0) > 0 || (s.expiring || 0) > 0;
  return `<div class="page-head">
      <div><h1>Certificates</h1><p class="page-sub">TLS certificates on this server — expiry dates and one-click renewal for Caddy and Certbot.</p></div>
      <div class="page-actions">
        <button type="button" class="btn" data-cert-refresh>${icon("refresh")}Refresh</button>
        ${removable > 0 ? `<button type="button" class="btn" data-cert-cleanup>${icon("trash")}Clean up unused (${esc(String(removable))})</button>` : ""}
        ${renewable ? `<button type="button" class="btn btn-primary" data-cert-renew-all>${icon("refresh")}Renew all</button>` : ""}
      </div>
    </div>
    ${alarm ? `<div class="notice" style="margin-bottom:14px">${icon("alert")}<div><strong>${esc(String(s.expired || 0))} expired and ${esc(String(s.expiring || 0))} expiring within 30 days.</strong> Renew the affected certificates from the table below.</div></div>` : ""}
    <div class="count-strip three">${statsHTML()}</div>
    <div class="section">
      ${all.length ? `<div class="toolbar" style="margin-bottom:10px">
        <label class="check"><input type="checkbox" id="cert-hide-unused" ${hideUnused ? "checked" : ""}><span>Hide unused <span class="muted">(not matched to any website)</span></span></label>
        <div class="spacer"></div>
        <span class="form-note">Showing ${esc(String(items.length))} of ${esc(String(all.length))} · ${esc(String(s.unused || 0))} unused</span>
      </div>` : ""}
      ${tableHTML()}
    </div>
    <p class="form-note" style="margin-top:10px">Caddy certificates: <code class="mono">${esc(data.caddy_data_dir || "")}</code> · Certbot: <code class="mono">${esc(data.letsencrypt_dir || "")}</code></p>`;
}

async function reload() {
  data = await api("/certificates");
  viewEl.innerHTML = pageHTML();
}

export async function render(view) {
  viewEl = view;
  data = await api("/certificates");
  view.innerHTML = pageHTML();
  view.addEventListener("change", (e) => {
    if (e.target && e.target.id === "cert-hide-unused") {
      hideUnused = e.target.checked;
      viewEl.innerHTML = pageHTML();
    }
  });
  view.addEventListener("click", async (e) => {
    const btn = e.target.closest("button");
    if (!btn) return;
    if (btn.matches("[data-cert-refresh]")) {
      setBusy(btn, true, "Refreshing…");
      try { await reload(); toast("Certificates refreshed."); }
      catch (err) { toast(err.message, "error"); setBusy(btn, false); }
      return;
    }
    if (btn.matches("[data-cert-cleanup]")) {
      const targets = (data.items || []).filter((c) => c.removable);
      const names = targets.map((c) => c.common_name || (c.domains || [])[0] || "").filter(Boolean);
      const list = names.slice(0, 6).map((n) => `<code class="mono">${esc(n)}</code>`).join(", ") + (names.length > 6 ? ` and ${names.length - 6} more` : "");
      const ok = await confirmDialog({
        title: "Remove unused certificates?",
        message: `Delete ${esc(String(targets.length))} Caddy-managed certificate(s) that no website matches and no Caddy config references${list ? `: ${list}` : ""}.<br><span class="muted">Caddy will request a fresh certificate if the domain is configured again later. Certbot and custom certificates are never touched.</span>`,
        confirmText: "Remove unused", danger: true,
      });
      if (!ok) return;
      setBusy(btn, true, "Cleaning up…");
      try {
        const res = await api("/certificates/cleanup", { method: "POST", body: { confirm: true } });
        if (res.failures && res.failures.length) toast(`${res.message || ""} ${res.failures.join("; ")}`, "error", 9000);
        else toast(res.message || "Unused certificates removed.");
        await reload();
      } catch (err) { toast(err.message, "error", 9000); setBusy(btn, false); }
      return;
    }
    if (btn.matches("[data-cert-renew-all]")) {
      const ok = await confirmDialog({
        title: "Renew all certificates?",
        message: "Force a new certificate for every renewable Caddy and Certbot certificate on this server.<br><span class=\"muted\">This requests fresh certificates from the certificate authority. Rate limits apply if repeated.</span>",
        confirmText: "Renew all", danger: true,
      });
      if (!ok) return;
      setBusy(btn, true, "Renewing…");
      try {
        const res = await api("/certificates/renew", { method: "POST", body: { all: true, confirm: true } });
        const failed = (res.results || []).filter((r) => !r.ok);
        if (failed.length) {
          toast(`${res.message || ""} ${failed.map((f) => `${f.name}: ${f.error}`).join("; ")}`, "error", 9000);
        } else {
          toast(res.message || "Certificates renewed.");
        }
        await reload();
      } catch (err) { toast(err.message, "error", 9000); setBusy(btn, false); }
      return;
    }
    if (btn.matches("[data-cert-renew]")) {
      const source = btn.dataset.source || "";
      const name = btn.dataset.name || "";
      const cert = (data.items || []).find((c) => c.source === source && c.renew_name === name) || {};
      const ok = await confirmDialog({
        title: "Renew this certificate?",
        message: `Force a new certificate for <b>${esc((cert.domains || [name]).join(", "))}</b> (${esc(source === "caddy" ? "Caddy" : "Certbot")}).<br><span class="muted">This requests a fresh certificate from the certificate authority. Rate limits apply if repeated.</span>`,
        confirmText: "Renew now", danger: true,
      });
      if (!ok) return;
      setBusy(btn, true, "Renewing…");
      try {
        const res = await api("/certificates/renew", { method: "POST", body: { source, name, confirm: true } });
        toast(res.message || "Certificate renewed.");
        await reload();
      } catch (err) { toast(err.message, "error", 9000); setBusy(btn, false); }
    }
  });
}
