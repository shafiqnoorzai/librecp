import { api, addTimer } from "../runtime.js";
import { icon, esc, toast, setBusy, confirmDialog, fmtDateTime } from "../ui.js";

let viewEl = null;
let sources = [];
let source = "librecp";
let linesCount = 200;
let rawText = "";
let timerId = null;

let arch = { q: "", level: "all", source: "all", range: "24h", items: [], total: 0, sources: [], settings: { enabled: true, mask_ip: "off" }, stats: {} };

function sourceOptionsHTML() {
  const groups = new Map();
  for (const s of sources) {
    if (!groups.has(s.group)) groups.set(s.group, []);
    groups.get(s.group).push(s);
  }
  return [...groups.entries()].map(([group, items]) => `<optgroup label="${esc(group)}">${items.map((s) => `<option value="${esc(s.id)}" ${s.id === source ? "selected" : ""}>${esc(s.label)}</option>`).join("")}</optgroup>`).join("");
}

function paintLines() {
  const pre = viewEl?.querySelector("#log-output");
  if (!pre) return;
  const q = (viewEl.querySelector("#log-search")?.value || "").trim().toLowerCase();
  const all = rawText ? rawText.split("\n") : [];
  const shown = q ? all.filter((l) => l.toLowerCase().includes(q)) : all;
  pre.textContent = shown.length ? shown.join("\n") : (q ? "(no lines match your filter)" : "(no log output)");
  const meta = viewEl.querySelector("#log-meta");
  if (meta) meta.textContent = `${shown.length}${q ? " of " + all.length : ""} line${shown.length === 1 ? "" : "s"} · ${source}${q ? " · filtered" : ""}`;
  if (viewEl.querySelector("#log-auto")?.checked) pre.scrollTop = pre.scrollHeight;
}

async function fetchLogs(showError = true) {
  const pre = viewEl?.querySelector("#log-output");
  if (!pre) return;
  try {
    const data = await api(`/logs?source=${encodeURIComponent(source)}&lines=${linesCount}`);
    sources = data.sources || [];
    rawText = data.lines || "";
    const sel = viewEl.querySelector("#log-source");
    if (sel && sel.options.length === 0) sel.innerHTML = sourceOptionsHTML();
    if (viewEl.isConnected) paintLines();
  } catch (err) {
    if (showError) toast(err.message || "Could not load logs.", "error");
    pre.textContent = "Could not load logs: " + (err.message || "unknown error");
  }
}

function setAutoRefresh(on) {
  if (timerId) { clearInterval(timerId); timerId = null; }
  if (on) timerId = addTimer(setInterval(() => { fetchLogs(false); }, 5000));
}

// ---------- Archive (searchable history) ----------

function archiveQuery() {
  const p = new URLSearchParams();
  if (arch.q) p.set("q", arch.q);
  if (arch.level !== "all") p.set("level", arch.level);
  if (arch.source !== "all") p.set("source", arch.source);
  if (arch.range !== "all") p.set("range", arch.range);
  p.set("limit", "200");
  return p.toString();
}

function archiveRowsHTML() {
  const items = arch.items || [];
  if (!items.length) return `<div class="empty"><div class="empty-icon">${icon("search")}</div><h3>No archived lines match</h3><p>Adjust the filters, press <strong>Collect now</strong>, or check that log collection is enabled below.</p></div>`;
  const lvl = (l) => l === "error" ? "badge-red" : l === "warn" ? "badge-amber" : "badge-gray";
  return `<div class="table-wrap"><table class="data">
    <thead><tr><th>Time</th><th>Level</th><th>Source</th><th>Line</th></tr></thead>
    <tbody>${items.map((e) => `<tr>
      <td class="nowrap muted">${esc(fmtDateTime(e.ts))}</td>
      <td><span class="badge ${lvl(e.level)}">${esc(e.level)}</span></td>
      <td><code class="mono">${esc(e.source)}</code></td>
      <td><code class="mono" style="white-space:pre-wrap;word-break:break-word">${esc(e.message)}</code></td>
    </tr>`).join("")}</tbody></table></div>`;
}

function paintArchive() {
  const area = viewEl?.querySelector("#log-arch-area");
  if (area) area.innerHTML = archiveRowsHTML();
  const meta = viewEl?.querySelector("#log-arch-meta");
  if (meta) meta.textContent = `${arch.total} matching line${arch.total === 1 ? "" : "s"} · showing up to 200 · last 24h: ${arch.stats.info || 0} info, ${arch.stats.warn || 0} warn, ${arch.stats.error || 0} error`;
  const srcSel = viewEl?.querySelector("#log-arch-source");
  if (srcSel && srcSel.options.length <= 1) {
    srcSel.innerHTML = `<option value="all">All sources</option>` + (arch.sources || []).map((s) => `<option value="${esc(s)}">${esc(s)}</option>`).join("");
  }
  const en = viewEl?.querySelector("#log-arch-enabled");
  if (en) en.checked = Boolean(arch.settings?.enabled);
  const mask = viewEl?.querySelector("#log-arch-mask");
  if (mask) mask.value = arch.settings?.mask_ip || "off";
}

async function loadArchive() {
  const d = await api(`/log-archive?${archiveQuery()}`);
  arch.items = d.items || [];
  arch.total = d.total || 0;
  arch.sources = d.sources || [];
  arch.settings = d.settings || arch.settings;
  arch.stats = d.stats || {};
  paintArchive();
}

export async function render(view) {
  viewEl = view;
  rawText = "";
  timerId = null;
  view.innerHTML = `
    <div class="page-head">
      <div><h1>Logs</h1><p class="page-sub">Live log viewer plus a searchable 30-day archive of service and container logs.</p></div>
      <div class="page-actions"><button type="button" class="btn" data-logs-refresh>${icon("refresh")}Refresh</button><button type="button" class="btn" data-logs-download>${icon("download")}Download</button></div>
    </div>
    <section class="panel">
      <div class="panel-head"><h2>Live sources</h2></div>
      <div class="logs-toolbar">
        <div class="field" style="margin:0;flex:1 1 230px"><label for="log-source">Source</label><select class="input" id="log-source"><option value="librecp">Loading sources…</option></select></div>
        <div class="field" style="margin:0;flex:0 0 110px"><label for="log-lines">Lines</label><select class="input" id="log-lines"><option value="100">100</option><option value="200" selected>200</option><option value="500">500</option><option value="1000">1000</option></select></div>
        <div class="field" style="margin:0;flex:1 1 190px"><label for="log-search">Filter</label><input class="input mono" id="log-search" placeholder="Search text…" autocomplete="off" spellcheck="false"></div>
        <label class="check" style="margin-top:20px"><input type="checkbox" id="log-auto"><span>Auto-refresh (5s)</span></label>
      </div>
      <div class="logs-meta-row"><span class="form-note" id="log-meta">Loading…</span></div>
      <pre class="logs-pre logs-page-pre" id="log-output">Loading logs…</pre>
    </section>
    <section class="panel" style="margin-top:16px">
      <div class="panel-head"><h2>Search the archive</h2><span class="muted">Service logs collected every 30 seconds, kept for 30 days. Secrets are redacted before storing.</span></div>
      <div class="logs-toolbar">
        <div class="field" style="margin:0;flex:1 1 220px"><label for="log-arch-q">Search</label><input class="input mono" id="log-arch-q" placeholder="error message, email address…" autocomplete="off" spellcheck="false"></div>
        <div class="field" style="margin:0;flex:0 0 120px"><label for="log-arch-level">Level</label><select class="input" id="log-arch-level"><option value="all">All</option><option value="info">Info</option><option value="warn">Warnings</option><option value="error">Errors</option></select></div>
        <div class="field" style="margin:0;flex:0 0 200px"><label for="log-arch-source">Source</label><select class="input" id="log-arch-source"><option value="all">All sources</option></select></div>
        <div class="field" style="margin:0;flex:0 0 120px"><label for="log-arch-range">Time</label><select class="input" id="log-arch-range"><option value="1h">Last hour</option><option value="6h">Last 6 hours</option><option value="24h" selected>Last 24 hours</option><option value="7d">Last 7 days</option><option value="30d">Last 30 days</option><option value="all">Any time</option></select></div>
        <button type="button" class="btn btn-primary" data-arch-search style="margin-top:20px">${icon("search")}Search</button>
      </div>
      <div class="logs-meta-row"><span class="form-note" id="log-arch-meta">Loading…</span></div>
      <div id="log-arch-area">Loading…</div>
      <div class="row wrap" style="gap:10px;margin-top:14px;align-items:flex-end">
        <label class="check"><input type="checkbox" id="log-arch-enabled"><span>Collect logs into the archive</span></label>
        <div class="field" style="margin:0"><label for="log-arch-mask">IP addresses</label><select class="input" id="log-arch-mask"><option value="off">As they are</option><option value="partial">Partly hidden (203.0.113.x)</option><option value="hash">Coded (ip-3f9a1c2e)</option></select></div>
        <button type="button" class="btn" data-arch-settings>${icon("save")}Save settings</button>
        <button type="button" class="btn" data-arch-collect>${icon("download")}Collect now</button>
        <button type="button" class="btn" data-arch-delete style="color:var(--red)">${icon("trash")}Delete matching</button>
      </div>
    </section>`;

  await fetchLogs();
  await loadArchive();

  view.addEventListener("change", async (e) => {
    const t = e.target;
    if (!t) return;
    if (t.id === "log-source") { source = t.value; fetchLogs(); return; }
    if (t.id === "log-lines") { linesCount = Number(t.value) || 200; fetchLogs(); return; }
    if (t.id === "log-auto") { setAutoRefresh(t.checked); if (t.checked) fetchLogs(false); return; }
  });
  view.addEventListener("input", (e) => {
    if (e.target?.id === "log-search") paintLines();
  });
  view.addEventListener("keydown", (e) => {
    if (e.key === "Enter" && e.target?.id === "log-arch-q") { e.preventDefault(); view.querySelector("[data-arch-search]")?.click(); }
  });
  view.addEventListener("click", async (e) => {
    const btn = e.target.closest("button");
    if (!btn) return;
    if (btn.matches("[data-logs-refresh]")) {
      setBusy(btn, true, "Refreshing…");
      try { await fetchLogs(); await loadArchive(); toast("Logs refreshed."); } finally { setBusy(btn, false); }
      return;
    }
    if (btn.matches("[data-logs-download]")) {
      if (!rawText) return toast("No log content to download.", "warn");
      const blob = new Blob([rawText], { type: "text/plain" });
      const a = document.createElement("a");
      a.href = URL.createObjectURL(blob);
      a.download = `librecp-${source.replace(/[^a-z0-9_.-]/gi, "_")}-${new Date().toISOString().slice(0, 19).replace(/[:T]/g, "-")}.log`;
      document.body.appendChild(a); a.click(); a.remove();
      setTimeout(() => URL.revokeObjectURL(a.href), 5000);
      return;
    }
    if (btn.matches("[data-arch-search]")) {
      arch.q = (view.querySelector("#log-arch-q")?.value || "").trim();
      arch.level = view.querySelector("#log-arch-level")?.value || "all";
      arch.source = view.querySelector("#log-arch-source")?.value || "all";
      arch.range = view.querySelector("#log-arch-range")?.value || "24h";
      setBusy(btn, true, "Searching…");
      try { await loadArchive(); } catch (err) { toast(err.message, "error"); } finally { setBusy(btn, false); }
      return;
    }
    if (btn.matches("[data-arch-settings]")) {
      try {
        await api("/log-archive/settings", { method: "PUT", body: { enabled: view.querySelector("#log-arch-enabled").checked, mask_ip: view.querySelector("#log-arch-mask").value } });
        toast("Log archive settings saved."); await loadArchive();
      } catch (err) { toast(err.message, "error"); }
      return;
    }
    if (btn.matches("[data-arch-collect]")) {
      setBusy(btn, true, "Collecting…");
      try { const r = await api("/log-archive/collect", { method: "POST", body: {} }); toast(`Collected ${r.collected || 0} new line(s).`); await loadArchive(); } catch (err) { toast(err.message, "error"); } finally { setBusy(btn, false); }
      return;
    }
    if (btn.matches("[data-arch-delete]")) {
      const p = new URLSearchParams();
      if (arch.q) p.set("q", arch.q);
      if (arch.level !== "all") p.set("level", arch.level);
      if (arch.source !== "all") p.set("source", arch.source);
      if (arch.range !== "all") p.set("range", arch.range);
      if (![...p.keys()].some((k) => k === "q" || k === "level" || k === "source" || k === "range")) { toast("Narrow the search with a time range, level, source or search text first.", "warn"); return; }
      if (!(await confirmDialog({ title: "Delete matching lines?", message: "Every archived line matching the current search and filters is deleted. This cannot be undone.", confirmText: "Delete lines", danger: true }))) return;
      try { const r = await api(`/log-archive/delete?${p.toString()}`, { method: "POST", body: {} }); toast(`Deleted ${r.deleted || 0} line(s).`); await loadArchive(); } catch (err) { toast(err.message, "error"); }
    }
  });
}
