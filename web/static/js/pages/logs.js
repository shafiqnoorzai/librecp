import { api, addTimer } from "../runtime.js";
import { icon, esc, toast, setBusy } from "../ui.js";

let viewEl = null;
let sources = [];
let source = "vpsdeck";
let linesCount = 200;
let rawText = "";
let timerId = null;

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

export async function render(view) {
  viewEl = view;
  rawText = "";
  timerId = null;
  view.innerHTML = `
    <div class="page-head">
      <div><h1>Logs</h1><p class="page-sub">Live log viewer for the panel, Caddy, PHP-FPM, SSH/fail2ban, mail and Docker containers.</p></div>
      <div class="page-actions"><button type="button" class="btn" data-logs-refresh>${icon("refresh")}Refresh</button><button type="button" class="btn" data-logs-download>${icon("download")}Download</button></div>
    </div>
    <section class="panel">
      <div class="logs-toolbar">
        <div class="field" style="margin:0;flex:1 1 230px"><label for="log-source">Source</label><select class="input" id="log-source"><option value="vpsdeck">Loading sources…</option></select></div>
        <div class="field" style="margin:0;flex:0 0 110px"><label for="log-lines">Lines</label><select class="input" id="log-lines"><option value="100">100</option><option value="200" selected>200</option><option value="500">500</option><option value="1000">1000</option></select></div>
        <div class="field" style="margin:0;flex:1 1 190px"><label for="log-search">Filter</label><input class="input mono" id="log-search" placeholder="Search text…" autocomplete="off" spellcheck="false"></div>
        <label class="check" style="margin-top:20px"><input type="checkbox" id="log-auto"><span>Auto-refresh (5s)</span></label>
      </div>
      <div class="logs-meta-row"><span class="form-note" id="log-meta">Loading…</span></div>
      <pre class="logs-pre logs-page-pre" id="log-output">Loading logs…</pre>
    </section>`;

  await fetchLogs();

  view.addEventListener("change", (e) => {
    const t = e.target;
    if (!t) return;
    if (t.id === "log-source") { source = t.value; fetchLogs(); return; }
    if (t.id === "log-lines") { linesCount = Number(t.value) || 200; fetchLogs(); return; }
    if (t.id === "log-auto") { setAutoRefresh(t.checked); if (t.checked) fetchLogs(false); return; }
  });
  view.addEventListener("input", (e) => {
    if (e.target?.id === "log-search") paintLines();
  });
  view.addEventListener("click", async (e) => {
    const btn = e.target.closest("button");
    if (!btn) return;
    if (btn.matches("[data-logs-refresh]")) {
      setBusy(btn, true, "Refreshing…");
      try { await fetchLogs(); toast("Logs refreshed."); } finally { setBusy(btn, false); }
      return;
    }
    if (btn.matches("[data-logs-download]")) {
      if (!rawText) return toast("No log content to download.", "warn");
      const blob = new Blob([rawText], { type: "text/plain" });
      const a = document.createElement("a");
      a.href = URL.createObjectURL(blob);
      a.download = `vpsdeck-${source.replace(/[^a-z0-9_.-]/gi, "_")}-${new Date().toISOString().slice(0, 19).replace(/[:T]/g, "-")}.log`;
      document.body.appendChild(a); a.click(); a.remove();
      setTimeout(() => URL.revokeObjectURL(a.href), 5000);
    }
  });
}
