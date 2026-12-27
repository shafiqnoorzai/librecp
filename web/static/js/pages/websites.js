import { api } from "../runtime.js";
import {
  icon, esc, toast, openModal, confirmDialog, setBusy, showFormError, hideFormError, bindCopyButtons, fmtBytes, fmtDateTime,
} from "../ui.js";

let pageData = null;
let viewEl = null;
let healthBySite = new Map();
let filter = "all";
let search = "";
let openedNew = false;

const TYPE_META = {
  static: { label: "Static", cls: "badge-teal", icon: "file" },
  php: { label: "PHP", cls: "badge-violet", icon: "code" },
  proxy: { label: "Reverse proxy", cls: "badge-blue", icon: "link" },
};

function tlsBadge(mode) {
  switch (mode) {
    case "auto": return `<span class="badge badge-teal">${icon("lock")}Auto HTTPS</span>`;
    case "internal": return `<span class="badge badge-blue">${icon("lock")}Internal TLS</span>`;
    case "custom": return `<span class="badge badge-violet">${icon("lock")}Custom cert</span>`;
    default: return `<span class="badge">HTTP only</span>`;
  }
}

function typeBadge(type) {
  const m = TYPE_META[type] || TYPE_META.static;
  return `<span class="badge ${m.cls}">${esc(m.label)}</span>`;
}

function statsHTML(items) {
  const active = items.filter((s) => s.status === "active").length;
  const tls = items.filter((s) => s.tls_mode && s.tls_mode !== "off").length;
  const caddyOk = pageData.caddy_available;
  return `<div class="count-item"><div class="count-icon teal">${icon("globe")}</div><div><div class="count-val">${active}<small> / ${items.length}</small></div><div class="count-label">Active websites</div></div></div>
    <div class="count-item"><div class="count-icon blue">${icon("lock")}</div><div><div class="count-val">${tls}</div><div class="count-label">Sites with TLS enabled</div></div></div>
    <div class="count-item"><div class="count-icon ${caddyOk ? "amber" : "coral"}">${icon("shield")}</div><div><div class="count-val" style="font-size:17px;line-height:1.35">${caddyOk ? "Caddy ready" : "Caddy missing"}</div><div class="count-label">${caddyOk ? "Configs are validated before reload" : "Install Caddy to serve sites"}</div></div></div>`;
}

function filteredItems() {
  const items = pageData?.items || [];
  const q = search.trim().toLowerCase();
  return items.filter((s) => {
    if (filter !== "all" && s.type !== filter) return false;
    if (!q) return true;
    return [s.name, s.domain, s.aliases, s.root_path, s.upstream].some((v) => String(v || "").toLowerCase().includes(q));
  });
}

function rowHTML(s) {
  const meta = TYPE_META[s.type] || TYPE_META.static;
  const aliases = String(s.aliases || "").split(",").map((x) => x.trim()).filter(Boolean);
  const target = s.type === "proxy" ? s.upstream : s.root_path;
  return `<tr>
    <td><div class="cell-main"><span class="tile tile-${esc(s.type)}">${icon(meta.icon)}</span><div class="cell-text"><span class="cell-title">${esc(s.name || s.domain)}</span><a class="cell-sub text-link" href="${s.tls_mode === "off" ? "http" : "https"}://${esc(s.domain)}" target="_blank" rel="noopener noreferrer">${esc(s.domain)} ${icon("arrowUpRight")}</a></div></div></td>
    <td>${typeBadge(s.type)}${aliases.length ? `<div class="cell-sub" title="${esc(aliases.join(", "))}">+${aliases.length} alias${aliases.length === 1 ? "" : "es"}</div>` : ""}</td>
    <td><span class="mono muted" title="${esc(target)}">${esc(target || "—")}</span></td>
    <td>${tlsBadge(s.tls_mode)}</td>
    <td>${healthCellHTML(s)}</td>
    <td><button type="button" class="status-toggle ${s.status === "active" ? "" : "off"}" data-toggle-site="${s.id}" title="${s.status === "active" ? "Click to disable" : "Click to enable"}"><span class="status-dot"></span>${s.status === "active" ? "Active" : "Disabled"}</button></td>
    <td><div class="row-actions">
      ${s.type !== "proxy" ? `<a class="btn btn-sm btn-icon btn-ghost" href="#/files?root=site-${s.id}" title="Browse site files" aria-label="Browse files for ${esc(s.domain)}">${icon("folder")}</a><button type="button" class="btn btn-sm btn-icon btn-ghost" data-git-site="${s.id}" title="Git deploy" aria-label="Git deploy for ${esc(s.domain)}">${icon("terminal")}</button>` : ""}
      ${s.type === "php" ? `<button type="button" class="btn btn-sm btn-icon btn-ghost" data-php-site="${s.id}" title="PHP settings (.user.ini)" aria-label="PHP settings for ${esc(s.domain)}">${icon("sliders")}</button>` : ""}
      <button type="button" class="btn btn-sm btn-icon btn-ghost" data-edge-site="${s.id}" title="Edge settings (redirects, headers, caching)" aria-label="Edge settings for ${esc(s.domain)}">${icon("shield")}</button>
      <button type="button" class="btn btn-sm btn-icon btn-ghost" data-dns-site="${s.id}" title="DNS check" aria-label="DNS check for ${esc(s.domain)}">${icon("search")}</button>
      <button type="button" class="btn btn-sm btn-icon btn-ghost" data-config-site="${s.id}" title="View Caddy config" aria-label="View Caddy config for ${esc(s.domain)}">${icon("code")}</button>
      <button type="button" class="btn btn-sm btn-icon btn-ghost" data-edit-site="${s.id}" title="Edit website" aria-label="Edit ${esc(s.domain)}">${icon("edit")}</button>
      <button type="button" class="btn btn-sm btn-icon btn-ghost" data-delete-site="${s.id}" title="Delete website" aria-label="Delete ${esc(s.domain)}" style="color:var(--red)">${icon("trash")}</button>
    </div></td>
  </tr>`;
}

function tableAreaHTML() {
  const items = pageData?.items || [];
  if (items.length === 0) {
    return `<div class="panel"><div class="empty">
      <div class="empty-icon">${icon("globe")}</div>
      <h3>Bring your first website online</h3>
      <p>Serve a static folder, a PHP application or a reverse proxy through Caddy. VPSDeck writes the config, checks it, and reloads Caddy for you.</p>
      <button type="button" class="btn btn-primary" data-new-site>${icon("plus")}New website</button>
    </div></div>`;
  }
  const list = filteredItems();
  if (list.length === 0) {
    return `<div class="panel"><div class="empty compact"><div class="empty-icon">${icon("search")}</div><h3>No websites match</h3><p>Try a different search or type filter.</p></div></div>`;
  }
  return `<div class="panel"><div class="table-wrap"><table class="data">
    <thead><tr><th>Website</th><th>Type</th><th>Document root or upstream</th><th>TLS</th><th>Health</th><th>Status</th><th class="right">Actions</th></tr></thead>
    <tbody>${list.map(rowHTML).join("")}</tbody>
  </table></div></div>`;
}

function renderAll() {
  if (!viewEl) return;
  const items = pageData?.items || [];
  const stats = viewEl.querySelector("#site-stats");
  const tabs = viewEl.querySelector("#site-tabs");
  const area = viewEl.querySelector("#sites-area");
  if (stats) stats.innerHTML = statsHTML(items);
  if (tabs) {
    const counts = { all: items.length, static: 0, php: 0, proxy: 0 };
    items.forEach((s) => { if (counts[s.type] !== undefined) counts[s.type]++; });
    tabs.innerHTML = [["all", "All"], ["static", "Static"], ["php", "PHP"], ["proxy", "Reverse proxy"]].map(([k, label]) => `<button type="button" class="chip-tab ${filter === k ? "active" : ""}" data-filter="${k}">${label}<em>${counts[k]}</em></button>`).join("");
  }
  if (area) area.innerHTML = tableAreaHTML();
}

function setHealth(list) {
  healthBySite = new Map((list || []).map((h) => [h.site_id, h]));
}

function healthCellHTML(s) {
  const h = healthBySite.get(s.id);
  if (!h || !h.checked_at) return `<span class="muted">—</span>`;
  if (h.ok) return `<span class="badge badge-green" title="HTTP ${esc(String(h.status_code))} in ${esc(String(h.latency_ms))} ms · checked ${esc(fmtDateTime(h.checked_at))}">Up · ${esc(String(h.latency_ms))} ms</span>`;
  return `<span class="badge badge-red" title="${esc(h.error || "Health check failed")} · checked ${esc(fmtDateTime(h.checked_at))}">Down</span>`;
}

async function reload() {
  pageData = await api("/sites");
  setHealth(pageData.health);
  renderAll();
}

async function checkHealth(btn) {
  setBusy(btn, true, "Checking…");
  try {
    await api("/sites/health/check", { method: "POST", body: {} });
    pageData = await api("/sites");
    setHealth(pageData.health);
    renderAll();
    toast("Website health checks updated.");
  } catch (err) {
    toast(err.message || "Could not run website health checks.", "error");
  } finally {
    setBusy(btn, false);
  }
}

async function openSiteModal(site) {
  const editing = Boolean(site);
  let phpInfo = { supported: ["8.1", "8.2", "8.3", "8.4"], installed: [], socket_dir: "/run/php", default: "8.4" };
  try { phpInfo = await api("/php"); } catch (_) { /* fall back to defaults; the API also validates */ }
  const installed = Array.isArray(phpInfo.installed) ? phpInfo.installed : [];
  const supported = Array.isArray(phpInfo.supported) && phpInfo.supported.length ? phpInfo.supported : ["8.1", "8.2", "8.3", "8.4"];
  const fallback = phpInfo.default || installed[installed.length - 1] || "8.4";
  const s = site || { name: "", domain: "", aliases: "", type: "static", root_path: "", upstream: "", php_version: fallback, tls_mode: "auto", cert_file: "", key_file: "", status: "active" };
  let siteType = s.type || "static";
  const currentPHP = s.php_version || fallback;
  const phpOpts = supported.map((v) => `<option value="${v}" ${currentPHP === v ? "selected" : ""}>PHP ${v}${installed.includes(v) ? "" : " — not installed"}</option>`).join("");
  const socketDir = phpInfo.socket_dir || "/run/php";
  const phpHint = installed.length
    ? `Connects to <code>unix/${esc(socketDir)}/php&lt;version&gt;-fpm.sock</code>. Running PHP-FPM sockets: <strong>${esc(installed.join(", "))}</strong>.`
    : `No PHP-FPM socket found in <code>${esc(socketDir)}</code>. Install it first: <code>apt install php-fpm php-cli php-mysql php-curl php-mbstring php-xml php-zip</code>, then reopen this dialog.`;
  const body = `<form id="site-form" novalidate>
    <div class="form-error" id="site-error" role="alert"></div>
    <div class="field"><span class="field-label">What kind of site is this?</span>
      <div class="segmented" id="site-type">
        <button type="button" data-stype="static" class="${siteType === "static" ? "active" : ""}">${icon("file")}Static files</button>
        <button type="button" data-stype="php" class="${siteType === "php" ? "active" : ""}">${icon("code")}PHP app</button>
        <button type="button" data-stype="proxy" class="${siteType === "proxy" ? "active" : ""}">${icon("link")}Reverse proxy</button>
      </div>
    </div>
    <div class="form-grid" style="margin-top:14px">
      <div class="field"><label for="sf-name">Display name</label><input class="input" id="sf-name" value="${esc(s.name)}" placeholder="My website" maxlength="80"></div>
      <div class="field"><label for="sf-domain">Primary domain <span class="req">*</span></label><input class="input mono" id="sf-domain" value="${esc(s.domain)}" placeholder="example.com" required spellcheck="false" autocapitalize="off"></div>
      <div class="field span-2"><label for="sf-aliases">Domain aliases</label><input class="input mono" id="sf-aliases" value="${esc(s.aliases)}" placeholder="www.example.com, example.org" spellcheck="false" autocapitalize="off"><div class="hint">Optional, comma separated. Each alias gets its own HTTPS certificate and serves the same site.</div></div>
      <div class="field span-2" id="field-root"><label for="sf-root">Document root</label><input class="input mono" id="sf-root" value="${esc(s.root_path)}" placeholder="${esc((pageData.web_root || "/var/www/vpsdeck") + "/example.com")}" spellcheck="false"><div class="hint">Folder served by Caddy. Leave empty to use <code>${esc(pageData.web_root || "/var/www/vpsdeck")}/&lt;domain&gt;</code>. It is created with a starter page when new.</div></div>
      <div class="field span-2 hidden" id="field-php"><label for="sf-php">PHP-FPM version</label><select class="input" id="sf-php">${phpOpts}</select><div class="hint" id="sf-php-hint">${phpHint}</div></div>
      <div class="field span-2 hidden" id="field-upstream"><label for="sf-upstream">Upstream address <span class="req">*</span></label><input class="input mono" id="sf-upstream" value="${esc(s.upstream)}" placeholder="127.0.0.1:3000" spellcheck="false"><div class="hint">Caddy proxies requests to this host and port. Websocket upgrades are handled automatically.</div></div>
      <div class="field"><label for="sf-tls">TLS / HTTPS</label><select class="input" id="sf-tls">
        <option value="auto" ${s.tls_mode === "auto" ? "selected" : ""}>Automatic HTTPS (Let's Encrypt)</option>
        <option value="internal" ${s.tls_mode === "internal" ? "selected" : ""}>Internal self-signed certificate</option>
        <option value="custom" ${s.tls_mode === "custom" ? "selected" : ""}>Custom certificate files</option>
        <option value="off" ${s.tls_mode === "off" ? "selected" : ""}>Off (HTTP only)</option>
      </select></div>
      <div class="field"><label for="sf-status">Site status</label><select class="input" id="sf-status"><option value="active" ${s.status === "active" ? "selected" : ""}>Active — publish config</option><option value="disabled" ${s.status === "disabled" ? "selected" : ""}>Disabled — keep settings only</option></select></div>
      <div class="field hidden" id="field-cert"><label for="sf-cert">Certificate file</label><input class="input mono" id="sf-cert" value="${esc(s.cert_file)}" placeholder="/etc/ssl/certs/example.com.pem" spellcheck="false"></div>
      <div class="field hidden" id="field-key"><label for="sf-key">Private key file</label><input class="input mono" id="sf-key" value="${esc(s.key_file)}" placeholder="/etc/ssl/private/example.com.key" spellcheck="false"></div>
    </div>
  </form>`;
  const m = openModal({
    title: editing ? "Edit website" : "New website",
    sub: editing ? `Changes to <code>${esc(s.domain)}</code> go live after Caddy accepts the config.` : "Caddy validates the new config before reloading, so a mistake won't take other sites offline.",
    size: "wide",
    body,
    footer: `<button type="button" class="btn" data-cancel>Cancel</button><button type="button" class="btn btn-primary" id="site-save">${editing ? "Save changes" : "Create website"}</button>`,
  });
  const q = (id) => m.bodyEl.querySelector(id);
  const err = q("#site-error");
  const sync = () => {
    q("#field-root").classList.toggle("hidden", siteType === "proxy");
    q("#field-php").classList.toggle("hidden", siteType !== "php");
    q("#field-upstream").classList.toggle("hidden", siteType !== "proxy");
  };
  const syncTLS = () => {
    const custom = q("#sf-tls").value === "custom";
    q("#field-cert").classList.toggle("hidden", !custom);
    q("#field-key").classList.toggle("hidden", !custom);
  };
  sync();
  syncTLS();
  m.bodyEl.querySelectorAll("[data-stype]").forEach((btn) => btn.addEventListener("click", () => {
    siteType = btn.dataset.stype;
    m.bodyEl.querySelectorAll("[data-stype]").forEach((b) => b.classList.toggle("active", b === btn));
    sync();
  }));
  q("#sf-tls").addEventListener("change", syncTLS);
  m.footerEl.querySelector("[data-cancel]").addEventListener("click", m.close);
  const save = m.footerEl.querySelector("#site-save");
  save.addEventListener("click", async () => {
    hideFormError(err);
    const payload = {
      name: q("#sf-name").value.trim(),
      domain: q("#sf-domain").value.trim().toLowerCase(),
      aliases: q("#sf-aliases").value.trim(),
      type: siteType,
      root_path: q("#sf-root").value.trim(),
      upstream: q("#sf-upstream").value.trim(),
      php_version: q("#sf-php").value,
      tls_mode: q("#sf-tls").value,
      cert_file: q("#sf-cert").value.trim(),
      key_file: q("#sf-key").value.trim(),
      status: q("#sf-status").value,
    };
    if (!payload.domain) return showFormError(err, "Enter the primary domain for this site.");
    if (siteType === "proxy" && !payload.upstream) return showFormError(err, "Enter the upstream address, for example 127.0.0.1:3000.");
    if (siteType === "php") {
      if (installed.length === 0) return showFormError(err, `PHP-FPM is not installed on this server (no socket in ${socketDir}). Install it first: apt install php-fpm php-cli php-mysql php-curl php-mbstring php-xml php-zip`);
      if (!installed.includes(payload.php_version)) return showFormError(err, `PHP ${payload.php_version}-FPM is not running. Installed versions: ${installed.join(", ")}.`);
    }
    setBusy(save, true, editing ? "Saving and reloading…" : "Creating and reloading…");
    try {
      const res = await api(editing ? `/sites/${s.id}` : "/sites", { method: editing ? "PUT" : "POST", body: payload });
      m.close();
      toast(res.message || "Website saved.", res.apply && res.apply.applied ? "success" : "warn");
      await reload();
    } catch (e) {
      setBusy(save, false);
      showFormError(err, e.message);
    }
  });
}

async function showConfig(site) {
  let res;
  try {
    res = await api(`/sites/${site.id}/config`);
  } catch (err) {
    toast(err.message, "error");
    return;
  }
  const m = openModal({
    title: "Caddy config",
    sub: `Generated for <code>${esc(site.domain)}</code>. VPSDeck rewrites this file on every change.`,
    size: "wide",
    body: `<div class="code-head"><code>${esc(res.file)}</code><button type="button" class="btn btn-sm" data-copy="${esc(res.config)}">${icon("copy")}Copy</button></div><pre class="code-block">${esc(res.config)}</pre>`,
    footer: `<button type="button" class="btn btn-primary" data-done>Close</button>`,
  });
  bindCopyButtons(m.bodyEl);
  m.footerEl.querySelector("[data-done]").addEventListener("click", m.close);
}

async function deleteSite(site) {
  const ok = await confirmDialog({
    title: "Delete website?",
    message: `Remove the website <strong>${esc(site.domain)}</strong> from Caddy? Its files in <code class="mono">${esc(site.root_path || "the server")}</code> will <strong>remain on disk</strong>, so you can re-add the site or back the files up later.`,
    confirmText: "Delete website",
    danger: true,
    typed: site.domain,
  });
  if (!ok) return;
  try {
    const res = await api(`/sites/${site.id}`, { method: "DELETE" });
    toast(res.message || "Website deleted.");
    await reload();
  } catch (err) {
    toast(err.message, "error");
  }
}

async function applySites(btn) {
  setBusy(btn, true, "Validating and reloading…");
  try {
    const res = await api("/sites/apply", { method: "POST" });
    toast(res.message, res.apply && res.apply.applied ? "success" : "warn");
    await reload();
  } catch (err) {
    toast(err.message, "error");
  } finally {
    setBusy(btn, false);
  }
}

async function toggleSite(site) {
  const next = site.status === "active" ? "disabled" : "active";
  try {
    const res = await api(`/sites/${site.id}`, { method: "PUT", body: { ...site, status: next } });
    const prefix = next === "disabled" ? "Website disabled." : "Website enabled.";
    toast(`${prefix} ${res.apply?.message || ""}`.trim(), res.apply && res.apply.applied ? "success" : "warn");
    await reload();
  } catch (err) {
    toast(err.message, "error");
  }
}

export async function render(view, query) {
  viewEl = view;
  filter = "all";
  search = typeof query.q === "string" ? query.q : "";
  openedNew = false;
  pageData = await api("/sites");
  setHealth(pageData.health);
  view.innerHTML = `
    <div class="page-head">
      <div><h1>Websites</h1><p class="page-sub">Serve static sites, PHP apps and reverse proxies through Caddy. Saved changes are validated and reloaded automatically.</p></div>
      <div class="page-actions">
        <button type="button" class="btn" data-check-health>${icon("activity")}Check health</button>
        <button type="button" class="btn" data-apply-sites>${icon("refresh")}Apply all configs</button>
        <button type="button" class="btn btn-primary" data-new-site>${icon("plus")}New website</button>
      </div>
    </div>
    ${pageData.dry_run ? `<div class="notice" style="margin-bottom:14px">${icon("info")}<div><strong>Dry-run mode.</strong> Site configs are generated in the data directory and validated locally, but Caddy is not reloaded.</div></div>` : ""}
    <div class="count-strip three" id="site-stats">${statsHTML(pageData.items)}</div>
    <div class="section">
      <div class="toolbar">
        <div class="chip-tabs" id="site-tabs"></div>
        <div class="spacer"></div>
        <div class="search-box">${icon("search")}<input class="input" id="site-search" value="${esc(search)}" placeholder="Search websites, domains or paths…" aria-label="Search websites" autocomplete="off"></div>
      </div>
      <div id="sites-area"></div>
    </div>`;
  renderAll();

  const searchInput = view.querySelector("#site-search");
  searchInput.addEventListener("input", () => {
    search = searchInput.value;
    renderAll();
    const again = view.querySelector("#site-search");
    again.focus();
    again.setSelectionRange(again.value.length, again.value.length);
  });

  view.addEventListener("click", (e) => {
    const t = e.target.closest("button, a");
    if (!t) return;
    if (t.matches("[data-new-site]")) { openSiteModal(null); return; }
    if (t.matches("[data-check-health]")) { checkHealth(t); return; }
    if (t.matches("[data-apply-sites]")) { applySites(t); return; }
    if (t.matches("[data-filter]")) { filter = t.dataset.filter; renderAll(); return; }
    const item = (id) => (pageData.items || []).find((s) => String(s.id) === String(id));
    if (t.matches("[data-edit-site]")) { const s = item(t.dataset.editSite); if (s) openSiteModal(s); return; }
    if (t.matches("[data-delete-site]")) { const s = item(t.dataset.deleteSite); if (s) deleteSite(s); return; }
    if (t.matches("[data-config-site]")) { const s = item(t.dataset.configSite); if (s) showConfig(s); return; }
    if (t.matches("[data-php-site]")) { const s = item(t.dataset.phpSite); if (s) openPHPSettings(s); return; }
    if (t.matches("[data-git-site]")) { const s = item(t.dataset.gitSite); if (s) openGitDeploy(s); return; }
    if (t.matches("[data-edge-site]")) { const s = item(t.dataset.edgeSite); if (s) openEdgeSettings(s); return; }
    if (t.matches("[data-dns-site]")) { const s = item(t.dataset.dnsSite); if (s) openDNSCheck(s); return; }
    if (t.matches("[data-toggle-site]")) { const s = item(t.dataset.toggleSite); if (s) toggleSite(s); return; }
  });

  if (query.new && !openedNew) {
    openedNew = true;
    history.replaceState(null, "", "#/websites");
    openSiteModal(null);
  }
}

function dnsStatusBadge(c) {
  if (c.status === "ok") return `<span class="badge badge-green">OK</span>`;
  if (c.status === "warn") return `<span class="badge badge-amber">Warning</span>`;
  const missing = /^No |^Only /.test(c.found || "");
  return `<span class="badge badge-red">${missing ? "Missing" : "Wrong"}</span>`;
}

function dnsCheckHTML(res) {
  const summary = res.failed > 0
    ? `<span class="badge badge-red">${res.failed} failed</span>`
    : (res.warnings > 0 ? `<span class="badge badge-amber">${res.warnings} warning${res.warnings === 1 ? "" : "s"}</span>` : `<span class="badge badge-green">All checks passed</span>`);
  return `<div class="row wrap" style="gap:8px;align-items:center;margin-bottom:12px">
      ${summary}<span class="form-note">${res.passed} passed · ${res.warnings} warnings · ${res.failed} failed</span>
      <span class="form-note" style="margin-left:auto">This server: <code class="mono">${esc((res.server_ips || []).join(", ") || "no public IP detected")}</code></span>
    </div>
    <div class="table-wrap" style="border:1px solid var(--line);border-radius:10px"><table class="data">
      <thead><tr><th>Record</th><th>Status</th><th>Expected</th><th>Found</th></tr></thead>
      <tbody>${(res.checks || []).map((c) => `<tr>
        <td><span class="badge badge-teal">${esc(c.record)}</span></td>
        <td>${dnsStatusBadge(c)}</td>
        <td><code class="mono" style="white-space:normal;word-break:break-word;font-size:11.5px">${esc(c.expected || "—")}</code></td>
        <td><code class="mono" style="white-space:normal;word-break:break-word;font-size:11.5px">${esc(c.found || "—")}</code>${c.hint ? `<div class="form-note" style="margin-top:4px;white-space:normal">${esc(c.hint)}</div>` : ""}</td>
      </tr>`).join("")}</tbody>
    </table></div>
    <p class="form-note" style="margin-top:10px">Checked live public DNS${res.mail_domain ? " · this domain is hosted for email here, so MX/SPF are required" : ""}. DNS changes can take a few minutes to propagate.</p>`;
}

async function openDNSCheck(site) {
  let last = null;
  const m = openModal({
    title: `DNS check · ${site.domain}`,
    sub: "Live public DNS compared with this server",
    size: "wide",
    body: `<div id="dns-check-body"><p class="form-note">Checking DNS records for ${esc(site.domain)}…</p></div>`,
    footer: `<button type="button" class="btn" data-cancel>Close</button><button type="button" class="btn btn-primary" id="dns-check-again">${icon("refresh")}Check again</button>`,
  });
  const bodyEl = m.bodyEl.querySelector("#dns-check-body");
  const again = m.footerEl.querySelector("#dns-check-again");
  m.footerEl.querySelector("[data-cancel]").addEventListener("click", m.close);
  const load = async () => {
    setBusy(again, true, "Checking…");
    try {
      last = await api(`/sites/${site.id}/dns-check`);
      bodyEl.innerHTML = dnsCheckHTML(last);
    } catch (err) {
      bodyEl.innerHTML = `<div class="form-error">${esc(err.message || "DNS check failed.")}</div>`;
    } finally {
      setBusy(again, false);
    }
  };
  again.addEventListener("click", load);
  load();
}

function gitReleaseKind(kind) {
  switch (kind) {
    case "deploy": return `<span class="badge badge-teal">Deploy</span>`;
    case "before_deploy": return `<span class="badge badge-amber">Before deploy</span>`;
    case "before_rollback": return `<span class="badge badge-blue">Before rollback</span>`;
    default: return `<span class="badge">${esc(kind || "release")}</span>`;
  }
}

function gitReleasesHTML(items) {
  if (!items.length) {
    return `<p class="form-note">No releases saved yet. Every deploy saves a snapshot here; roll back to any snapshot if a deploy goes wrong.</p>`;
  }
  return `<div class="table-wrap" style="border:1px solid var(--line);border-radius:10px"><table class="data">
    <thead><tr><th>Release</th><th>Commit</th><th>Kind</th><th>Saved</th><th>Size</th><th class="right">Action</th></tr></thead>
    <tbody>${items.map((r) => `<tr>
      <td><b>#${esc(String(r.id))}</b></td>
      <td><code class="mono" title="${esc(r.commit || "")}">${esc((r.commit || "—").slice(0, 12))}</code><div class="cell-sub">${esc(r.branch || "")}</div></td>
      <td>${gitReleaseKind(r.kind)}</td>
      <td>${esc(fmtDateTime(r.created_at))}</td>
      <td>${esc(fmtBytes(r.size_bytes || 0))}</td>
      <td><div class="row-actions"><button type="button" class="btn btn-sm" data-git-rollback="${esc(String(r.id))}" title="Roll back to this release">${icon("restart")}Roll back</button></div></td>
    </tr>`).join("")}</tbody></table></div>`;
}

async function openGitDeploy(site) {
  let info;
  try {
    info = await api(`/sites/${site.id}/git`);
  } catch (err) {
    toast(err.message || "Could not load Git settings.", "error");
    return;
  }
  let releases = [];
  let releaseKeep = 10;
  try {
    const rl = await api(`/sites/${site.id}/git/releases`);
    releases = rl.items || [];
    releaseKeep = rl.keep || 10;
  } catch (err) { /* releases are optional for the deploy form */ }
  const d = info.deploy || {};
  const body = `<form id="git-form" novalidate>
    <div class="form-error" id="git-error" role="alert"></div>
    <div class="notice" style="margin-bottom:12px">${icon("info")}<div>First deploy requires an <strong>empty document root</strong>. Subsequent deploys save a snapshot of the current files, fetch the branch and reset the working tree to it (<code>git fetch</code> + <code>git reset --hard</code>).</div></div>
    <div class="form-grid">
      <div class="field span-2"><label for="git-repo">Repository URL</label><input class="input mono" id="git-repo" value="${esc(d.repo_url || "")}" placeholder="https://github.com/you/site.git" autocomplete="off" spellcheck="false"><div class="hint">https://, ssh:// or git@host:path. For private repos, use a deploy token URL or SSH key on the server (non-interactive prompts are disabled).</div></div>
      <div class="field"><label for="git-branch">Branch</label><input class="input mono" id="git-branch" value="${esc(d.branch || "main")}" placeholder="main" autocomplete="off" spellcheck="false"></div>
      <div class="field"><label>Last deploy</label><div class="form-note" style="margin-top:8px">${d.last_deployed_at ? `${esc(d.last_status || "")} ${d.last_commit ? "· " + esc(d.last_commit) : ""} · ${esc(new Date(d.last_deployed_at * 1000).toLocaleString())}` : "Never deployed"}${info.has_git ? " · .git present" : " · no .git yet"}</div></div>
    </div>
    ${d.last_detail ? `<p class="form-note" style="margin-top:8px">${esc(d.last_detail)}</p>` : ""}
  </form>
  <div style="margin-top:18px">
    <div class="row" style="justify-content:space-between;align-items:center;margin-bottom:8px">
      <div><b>Releases</b> <span class="form-note">· roll back to a previous snapshot</span></div>
      <span class="form-note">Keeping the newest ${esc(String(releaseKeep))}</span>
    </div>
    <div class="form-error" id="git-release-error" role="alert"></div>
    ${gitReleasesHTML(releases)}
  </div>`;
  const m = openModal({
    title: `Git deployment · ${site.name || site.domain}`,
    sub: site.domain,
    size: "wide",
    body,
    footer: `<button type="button" class="btn" data-cancel>Close</button><button type="button" class="btn" id="git-save">${icon("save")}Save config</button><button type="button" class="btn btn-primary" id="git-deploy">${icon("download")}Deploy now</button>`,
  });
  const q = (sel) => m.bodyEl.querySelector(sel);
  const err = q("#git-error");
  const relErr = q("#git-release-error");
  const saveCfg = async () => {
    const payload = { repo_url: q("#git-repo").value.trim(), branch: q("#git-branch").value.trim() };
    if (!payload.repo_url) { showFormError(err, "Enter the repository URL."); return null; }
    await api(`/sites/${site.id}/git`, { method: "PUT", body: payload });
    return payload;
  };
  m.footerEl.querySelector("[data-cancel]").addEventListener("click", m.close);
  m.footerEl.querySelector("#git-save").addEventListener("click", async (e) => {
    hideFormError(err);
    const b = e.currentTarget;
    setBusy(b, true, "Saving…");
    try { await saveCfg(); toast("Git deployment settings saved."); } catch (ex) { setBusy(b, false); showFormError(err, ex.message); }
  });
  m.footerEl.querySelector("#git-deploy").addEventListener("click", async (e) => {
    hideFormError(err);
    const b = e.currentTarget;
    setBusy(b, true, "Deploying…");
    try {
      await saveCfg();
      const res = await api(`/sites/${site.id}/git/deploy`, { method: "POST", body: {} });
      toast(res.message || "Deployed from Git.");
      m.close();
    } catch (ex) { setBusy(b, false); showFormError(err, ex.message || "Deploy failed."); }
  });
  m.bodyEl.addEventListener("click", async (ev) => {
    const btn = ev.target.closest ? ev.target.closest("[data-git-rollback]") : null;
    if (!btn) return;
    const rel = releases.find((x) => String(x.id) === btn.dataset.gitRollback);
    if (!rel) return;
    hideFormError(relErr);
    const ok = await confirmDialog({
      title: "Roll back to this release?",
      message: `Restore the files from release <b>#${esc(String(rel.id))}</b> (${esc(rel.commit || "no commit")}, ${esc(fmtDateTime(rel.created_at))}).<br><span class="muted">The current files are saved as a safety snapshot first.</span>`,
      confirmText: "Roll back",
      danger: true,
    });
    if (!ok) return;
    setBusy(btn, true, "Rolling back…");
    try {
      const res = await api(`/sites/${site.id}/git/rollback`, { method: "POST", body: { release_id: rel.id, confirm: true } });
      toast(res.message || "Rolled back to the release.");
      m.close();
      openGitDeploy(site);
    } catch (ex) { setBusy(btn, false); showFormError(relErr, ex.message || "Rollback failed."); }
  });
}

const EDGE_CACHE_OPTIONS = [[0, "Off — no Cache-Control header added"], [3600, "1 hour"], [86400, "1 day"], [604800, "7 days"], [2592000, "30 days"], [31536000, "1 year"]];

function edgeHeaderRowHTML(h, i) {
  return `<div class="row wrap" data-hi="${i}" style="gap:8px;margin-bottom:8px;align-items:flex-end">
    <div class="field" style="flex:1 1 200px;margin:0"><label>Header name</label><input class="input mono" data-hfield="name" value="${esc(h.name || "")}" placeholder="X-Robots-Tag" autocomplete="off" spellcheck="false"></div>
    <div class="field" style="flex:2 1 260px;margin:0"><label>Value</label><input class="input mono" data-hfield="value" value="${esc(h.value || "")}" placeholder="noindex" autocomplete="off" spellcheck="false"></div>
    <button type="button" class="btn btn-sm btn-icon btn-ghost" data-hremove="${i}" title="Remove header" aria-label="Remove header" style="color:var(--red)">${icon("trash")}</button>
  </div>`;
}

function edgeRedirectRowHTML(r, i) {
  const opts = [[301, "301 Permanent"], [302, "302 Found"], [307, "307 Temporary"], [308, "308 Permanent"]];
  const current = Number(r.status || 301);
  return `<div class="row wrap" data-ri="${i}" style="gap:8px;margin-bottom:8px;align-items:flex-end">
    <div class="field" style="flex:1 1 170px;margin:0"><label>From path</label><input class="input mono" data-rfield="from" value="${esc(r.from || "")}" placeholder="/old or /old/*" autocomplete="off" spellcheck="false"></div>
    <div class="field" style="flex:1.5 1 230px;margin:0"><label>To (path or URL)</label><input class="input mono" data-rfield="to" value="${esc(r.to || "")}" placeholder="/new or https://example.com/new" autocomplete="off" spellcheck="false"></div>
    <div class="field" style="flex:0 0 150px;margin:0"><label>Type</label><select class="input" data-rfield="status">${opts.map(([v, l]) => `<option value="${v}" ${current === v ? "selected" : ""}>${l}</option>`).join("")}</select></div>
    <button type="button" class="btn btn-sm btn-icon btn-ghost" data-rremove="${i}" title="Remove redirect" aria-label="Remove redirect" style="color:var(--red)">${icon("trash")}</button>
  </div>`;
}

async function openEdgeSettings(site) {
  let res;
  try {
    res = await api(`/sites/${site.id}/edge`);
  } catch (err) {
    toast(err.message || "Could not load edge settings.", "error");
    return;
  }
  const e = res.edge || {};
  const redirects = (e.redirects || []).map((r) => ({ from: r.from || "", to: r.to || "", status: Number(r.status) || 301 }));
  const headers = (e.custom_headers || []).map((h) => ({ name: h.name || "", value: h.value || "" }));
  const tlsOff = (site.tls_mode || "auto") === "off";
  const ttl = Number(e.static_cache_ttl || 0);
  const cacheOpts = EDGE_CACHE_OPTIONS.slice();
  if (ttl > 0 && !cacheOpts.some(([v]) => v === ttl)) cacheOpts.push([ttl, `${ttl} seconds`]);
  const body = `<form id="edge-form" novalidate>
    <div class="form-error" id="edge-error" role="alert"></div>
    <div class="panel-title" style="font-size:14px;margin-bottom:6px">Security headers</div>
    <div class="stack" style="gap:8px;margin-bottom:16px">
      <label class="check"><input type="checkbox" id="eg-hsts" ${e.hsts ? "checked" : ""} ${tlsOff ? "disabled" : ""}><span class="check-text"><span>HTTP Strict Transport Security (HSTS)</span><span class="check-sub">Sends <code>Strict-Transport-Security: max-age=31536000</code> — tells browsers to always use HTTPS for ${esc(site.domain)}.</span></span></label>
      <label class="check" id="eg-hsts-sub-row"><input type="checkbox" id="eg-hsts-sub" ${e.hsts_subdomains ? "checked" : ""} ${tlsOff || !e.hsts ? "disabled" : ""}><span class="check-text"><span>includeSubDomains</span><span class="check-sub">Also applies to every subdomain of ${esc(site.domain)}.</span></span></label>
      ${tlsOff ? `<p class="form-note">HSTS needs HTTPS — this website's TLS mode is Off. Turn TLS on first.</p>` : ""}
    </div>
    <div class="row" style="justify-content:space-between;align-items:center;margin-bottom:8px">
      <div class="panel-title" style="font-size:14px">Custom response headers</div>
      <button type="button" class="btn btn-sm" id="eg-add-header">${icon("plus")}Add header</button>
    </div>
    <div id="eg-headers" style="margin-bottom:16px"></div>
    <div class="row" style="justify-content:space-between;align-items:center;margin-bottom:8px">
      <div class="panel-title" style="font-size:14px">Redirects</div>
      <button type="button" class="btn btn-sm" id="eg-add-redirect">${icon("plus")}Add redirect</button>
    </div>
    <div id="eg-redirects" style="margin-bottom:16px"></div>
    <div class="field" style="max-width:340px">
      <label for="eg-cache">Static asset caching</label>
      <select class="input" id="eg-cache">${cacheOpts.map(([v, l]) => `<option value="${v}" ${ttl === v ? "selected" : ""}>${esc(l)}</option>`).join("")}</select>
      <div class="hint">Adds <code>Cache-Control: public, max-age=…</code> to CSS, JS, images, fonts, media and PDF files. Pages and API responses are not cached.</div>
    </div>
  </form>`;
  const m = openModal({
    title: `Edge settings · ${site.name || site.domain}`,
    sub: `${site.domain} · redirects, security headers and static caching`,
    size: "wide",
    body,
    footer: `<button type="button" class="btn" data-cancel>Cancel</button><button type="button" class="btn btn-primary" id="edge-save">${icon("save")}Save edge settings</button>`,
  });
  const q = (sel) => m.bodyEl.querySelector(sel);
  const err = q("#edge-error");
  const renderHeaders = () => {
    q("#eg-headers").innerHTML = headers.length ? headers.map(edgeHeaderRowHTML).join("") : `<p class="form-note">No custom headers. Defaults already send X-Content-Type-Options, X-Frame-Options and Referrer-Policy and hide the Server header.</p>`;
  };
  const renderRedirects = () => {
    q("#eg-redirects").innerHTML = redirects.length ? redirects.map(edgeRedirectRowHTML).join("") : `<p class="form-note">No redirects. <code>/old</code> matches that path exactly; <code>/old/*</code> matches everything under it.</p>`;
  };
  renderHeaders();
  renderRedirects();
  const onHeaderField = (ev) => {
    const row = ev.target.closest("[data-hi]");
    if (!row || !ev.target.dataset.hfield) return;
    headers[Number(row.dataset.hi)][ev.target.dataset.hfield] = ev.target.value;
  };
  q("#eg-headers").addEventListener("input", onHeaderField);
  q("#eg-headers").addEventListener("click", (ev) => {
    const btn = ev.target.closest("[data-hremove]");
    if (!btn) return;
    headers.splice(Number(btn.dataset.hremove), 1);
    renderHeaders();
  });
  const onRedirectField = (ev) => {
    const row = ev.target.closest("[data-ri]");
    if (!row || !ev.target.dataset.rfield) return;
    const field = ev.target.dataset.rfield;
    const i = Number(row.dataset.ri);
    redirects[i][field] = field === "status" ? Number(ev.target.value) : ev.target.value;
  };
  q("#eg-redirects").addEventListener("input", onRedirectField);
  q("#eg-redirects").addEventListener("change", onRedirectField);
  q("#eg-redirects").addEventListener("click", (ev) => {
    const btn = ev.target.closest("[data-rremove]");
    if (!btn) return;
    redirects.splice(Number(btn.dataset.rremove), 1);
    renderRedirects();
  });
  q("#eg-add-header").addEventListener("click", () => { headers.push({ name: "", value: "" }); renderHeaders(); const rows = m.bodyEl.querySelectorAll("#eg-headers [data-hi]"); const last = rows[rows.length - 1]; if (last) last.querySelector("input").focus(); });
  q("#eg-add-redirect").addEventListener("click", () => { redirects.push({ from: "", to: "", status: 301 }); renderRedirects(); const rows = m.bodyEl.querySelectorAll("#eg-redirects [data-ri]"); const last = rows[rows.length - 1]; if (last) last.querySelector("input").focus(); });
  q("#eg-hsts").addEventListener("change", () => { q("#eg-hsts-sub").disabled = tlsOff || !q("#eg-hsts").checked; });
  m.footerEl.querySelector("[data-cancel]").addEventListener("click", m.close);
  const save = m.footerEl.querySelector("#edge-save");
  save.addEventListener("click", async () => {
    hideFormError(err);
    const payload = {
      hsts: q("#eg-hsts").checked,
      hsts_subdomains: q("#eg-hsts-sub").checked,
      redirects: redirects.filter((r) => r.from.trim() || r.to.trim()),
      custom_headers: headers.filter((h) => h.name.trim() || h.value.trim()),
      static_cache_ttl: Number(q("#eg-cache").value) || 0,
    };
    setBusy(save, true, "Saving and reloading…");
    try {
      const out = await api(`/sites/${site.id}/edge`, { method: "PUT", body: payload });
      m.close();
      toast(out.message || "Edge settings saved.", out.apply && out.apply.applied ? "success" : "warn");
      await reload();
    } catch (ex) {
      setBusy(save, false);
      showFormError(err, ex.message);
    }
  });
}

async function openPHPSettings(site) {
  let settings;
  try {
    settings = await api(`/sites/${site.id}/php-settings`);
  } catch (err) {
    toast(err.message || "Could not load PHP settings.", "error");
    return;
  }
  const body = `<form id="php-settings-form" novalidate>
    <div class="form-error" id="php-settings-error" role="alert"></div>
    <div class="notice" style="margin-bottom:12px">${icon("info")}<div>Saved to a managed block in <code>${esc(site.root_path)}/.user.ini</code>. PHP-FPM picks up <code>.user.ini</code> changes within about 5 minutes. Existing non-managed lines in <code>.user.ini</code> are preserved.</div></div>
    <div class="form-grid">
      <div class="field"><label for="php-memory">memory_limit</label><input class="input mono" id="php-memory" value="${esc(settings.memory_limit)}" placeholder="256M" autocomplete="off" spellcheck="false"><div class="hint">e.g. 128M, 256M, 512M, 1G</div></div>
      <div class="field"><label for="php-maxexec">max_execution_time (seconds)</label><input class="input mono" id="php-maxexec" type="number" min="1" max="3600" value="${esc(String(settings.max_execution_time))}"></div>
      <div class="field"><label for="php-upload">upload_max_filesize</label><input class="input mono" id="php-upload" value="${esc(settings.upload_max_filesize)}" placeholder="64M" autocomplete="off" spellcheck="false"></div>
      <div class="field"><label for="php-post">post_max_size</label><input class="input mono" id="php-post" value="${esc(settings.post_max_size)}" placeholder="64M" autocomplete="off" spellcheck="false"><div class="hint">Should be at least as large as upload_max_filesize.</div></div>
      <div class="field"><label for="php-display">display_errors</label><select class="input" id="php-display"><option value="Off" ${settings.display_errors !== "On" ? "selected" : ""}>Off (recommended)</option><option value="On" ${settings.display_errors === "On" ? "selected" : ""}>On (debugging only)</option></select></div>
    </div>
  </form>`;
  const m = openModal({
    title: `PHP settings · ${site.name || site.domain}`,
    sub: `${site.domain} · ${site.php_version ? "PHP " + site.php_version : "PHP"}`,
    size: "wide",
    body,
    footer: `<button type="button" class="btn" data-cancel>Cancel</button><button type="button" class="btn btn-primary" id="php-settings-save">${icon("save")}Save PHP settings</button>`,
  });
  const q = (sel) => m.bodyEl.querySelector(sel);
  const err = q("#php-settings-error");
  const save = m.footerEl.querySelector("#php-settings-save");
  m.footerEl.querySelector("[data-cancel]").addEventListener("click", m.close);
  save.addEventListener("click", async () => {
    hideFormError(err);
    const payload = {
      memory_limit: q("#php-memory").value.trim(),
      upload_max_filesize: q("#php-upload").value.trim(),
      post_max_size: q("#php-post").value.trim(),
      max_execution_time: Number(q("#php-maxexec").value),
      display_errors: q("#php-display").value,
    };
    if (!payload.memory_limit || !payload.upload_max_filesize || !payload.post_max_size) { showFormError(err, "Fill in all size limits."); return; }
    if (!Number.isInteger(payload.max_execution_time) || payload.max_execution_time < 1) { showFormError(err, "max_execution_time must be a positive whole number."); return; }
    setBusy(save, true, "Saving…");
    try {
      const res = await api(`/sites/${site.id}/php-settings`, { method: "PUT", body: payload });
      m.close();
      toast(res.message || "PHP settings saved.");
    } catch (e) {
      setBusy(save, false);
      showFormError(err, e.message || "Could not save PHP settings.");
    }
  });
}
