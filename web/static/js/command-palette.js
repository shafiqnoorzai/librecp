// Global command palette (Ctrl+K / Cmd+K): jump to pages, websites, databases
// and containers from one search box.
import { state, api, navigate } from "./runtime.js";
import { icon, esc, fmtBytes } from "./ui.js";

const KIND_LABEL = { page: "Page", website: "Website", database: "Database", container: "Container" };
const KIND_ICON = { page: "chevronRight", website: "globe", database: "database", container: "box" };
const GROUP_ORDER = ["page", "website", "database", "container"];
const GROUP_LABEL = { page: "Pages", website: "Websites", database: "Databases", container: "Containers" };
const CACHE_MS = 20000;

let pageItems = [];
let overlay = null;
let inputEl = null;
let listEl = null;
let visible = [];
let activeIdx = 0;
let cache = { at: 0, items: null };
let loading = false;
let loadToken = 0;
let lastFocus = null;
let bound = false;

function isOpen() {
  return Boolean(overlay && overlay.classList.contains("open"));
}

function allItems() {
  return pageItems.concat(cache.items || []);
}

function itemHTML(it, idx) {
  const ic = it.icon || KIND_ICON[it.kind] || "arrowRight";
  return `<div class="cmdk-item" role="option" id="cmdk-opt-${idx}" data-idx="${idx}" aria-selected="false">
    ${icon(ic)}
    <span class="cmdk-item-text"><span class="cmdk-item-title">${esc(it.title)}</span>${it.sub ? `<span class="cmdk-item-sub">${esc(it.sub)}</span>` : ""}</span>
    <span class="cmdk-item-kind">${esc(KIND_LABEL[it.kind] || it.kind)}</span>
  </div>`;
}

function filterItems(q) {
  const query = q.trim().toLowerCase();
  if (!query) return null;
  const tokens = query.split(/\s+/).filter(Boolean);
  const out = [];
  for (const it of allItems()) {
    const hay = `${it.title} ${it.sub || ""} ${KIND_LABEL[it.kind] || it.kind} ${it.keywords || ""}`.toLowerCase();
    if (!tokens.every((t) => hay.includes(t))) continue;
    const title = it.title.toLowerCase();
    let score = 3;
    if (title === query) score = 0;
    else if (title.startsWith(query)) score = 1;
    else if (title.includes(query)) score = 2;
    out.push({ it, score });
  }
  out.sort((a, b) => a.score - b.score || GROUP_ORDER.indexOf(a.it.kind) - GROUP_ORDER.indexOf(b.it.kind) || a.it.title.localeCompare(b.it.title));
  return out.slice(0, 60).map((x) => x.it);
}

function setActive(idx, scroll) {
  if (!visible.length) {
    activeIdx = 0;
    return;
  }
  activeIdx = ((idx % visible.length) + visible.length) % visible.length;
  const nodes = listEl.querySelectorAll(".cmdk-item");
  nodes.forEach((el) => {
    const on = Number(el.dataset.idx) === activeIdx;
    el.classList.toggle("active", on);
    el.setAttribute("aria-selected", on ? "true" : "false");
    if (on) {
      inputEl.setAttribute("aria-activedescendant", el.id);
      if (scroll) el.scrollIntoView({ block: "nearest" });
    }
  });
}

function renderList() {
  if (!inputEl || !listEl) return;
  const q = inputEl.value.trim();
  const matched = filterItems(q);
  let html = "";
  visible = [];
  if (matched) {
    visible = matched;
    html = visible.length
      ? visible.map((it, i) => itemHTML(it, i)).join("")
      : `<div class="cmdk-empty">No matches for “${esc(q)}”.</div>`;
  } else {
    const blocks = [];
    for (const kind of GROUP_ORDER) {
      const list = allItems().filter((it) => it.kind === kind);
      if (!list.length) continue;
      const shown = kind === "page" ? list : list.slice(0, 8);
      const start = visible.length;
      visible.push(...shown);
      const note = kind !== "page" && list.length > shown.length ? ` <span class="cmdk-group-note">showing ${shown.length} of ${list.length} — type to search</span>` : "";
      blocks.push(`<div class="cmdk-group">${esc(GROUP_LABEL[kind])}${note}</div>` + shown.map((it, j) => itemHTML(it, start + j)).join(""));
    }
    html = blocks.join("") || `<div class="cmdk-empty">Nothing to search yet.</div>`;
  }
  if (loading) html += `<div class="cmdk-loading">Loading websites, databases and containers…</div>`;
  listEl.innerHTML = html;
  if (visible.length) setActive(0, false);
}

async function refreshDynamic() {
  if (cache.items && Date.now() - cache.at < CACHE_MS) return;
  const token = ++loadToken;
  loading = true;
  if (isOpen()) renderList();
  const [sites, dbs, docker] = await Promise.all([
    api("/sites").catch(() => null),
    api("/databases").catch(() => null),
    api("/docker").catch(() => null),
  ]);
  if (token !== loadToken) return;
  const items = [];
  for (const s of sites?.items || []) {
    const sub = [s.name && s.name !== s.domain ? s.name : "", s.type || ""].filter(Boolean).join(" · ");
    items.push({
      kind: "website", title: s.domain, sub, path: "websites?q=" + encodeURIComponent(s.domain),
      keywords: [s.name, s.aliases, s.root_path, s.upstream].filter(Boolean).join(" "),
    });
  }
  for (const e of dbs?.engines || []) {
    for (const d of e.databases || []) {
      items.push({
        kind: "database", title: d.name,
        sub: [e.label, d.size_bytes ? fmtBytes(d.size_bytes) : ""].filter(Boolean).join(" · "),
        path: `databases?engine=${encodeURIComponent(e.engine)}&db=${encodeURIComponent(d.name)}`,
        keywords: [e.engine, e.label].filter(Boolean).join(" "),
      });
    }
  }
  for (const c of docker?.containers || []) {
    const name = c.name || String(c.id || "").slice(0, 12);
    items.push({
      kind: "container", title: name,
      sub: [c.image, c.state].filter(Boolean).join(" · "),
      path: "docker?inspect=" + encodeURIComponent(c.name || c.id || ""),
      keywords: [c.id, c.state, c.status, c.ports].filter(Boolean).join(" "),
    });
  }
  cache = { at: Date.now(), items };
  loading = false;
  if (isOpen()) renderList();
}

function choose(idx) {
  const it = visible[idx];
  if (!it) return;
  closePalette();
  navigate(it.path);
}

function onInputKey(e) {
  if (e.key === "ArrowDown") { e.preventDefault(); setActive(activeIdx + 1, true); }
  else if (e.key === "ArrowUp") { e.preventDefault(); setActive(activeIdx - 1, true); }
  else if (e.key === "Enter") { e.preventDefault(); choose(activeIdx); }
}

function onGlobalKey(e) {
  if ((e.ctrlKey || e.metaKey) && !e.altKey && (e.key === "k" || e.key === "K")) {
    if (!state.auth) return;
    e.preventDefault();
    if (isOpen()) closePalette(); else openPalette();
    return;
  }
  if (e.key === "Escape" && isOpen()) {
    e.preventDefault();
    e.stopImmediatePropagation();
    closePalette();
  }
}

function build() {
  overlay = document.createElement("div");
  overlay.className = "cmdk-backdrop";
  overlay.innerHTML = `<div class="cmdk" role="dialog" aria-modal="true" aria-label="Command palette">
    <div class="cmdk-input-row">
      ${icon("search")}
      <input class="cmdk-input" id="cmdk-input" type="text" placeholder="Jump to a page, website, database or container…" autocomplete="off" spellcheck="false" role="combobox" aria-expanded="true" aria-controls="cmdk-results" aria-autocomplete="list">
      <span class="cmdk-kbd">esc</span>
    </div>
    <div class="cmdk-results" id="cmdk-results" role="listbox" aria-label="Results"></div>
    <div class="cmdk-foot"><span>↑↓ navigate</span><span>↵ open</span><span>Ctrl K toggle</span></div>
  </div>`;
  document.body.appendChild(overlay);
  inputEl = overlay.querySelector("#cmdk-input");
  listEl = overlay.querySelector("#cmdk-results");
  overlay.addEventListener("mousedown", (e) => { if (e.target === overlay) closePalette(); });
  inputEl.addEventListener("input", renderList);
  inputEl.addEventListener("keydown", onInputKey);
  listEl.addEventListener("mousemove", (e) => {
    const row = e.target.closest ? e.target.closest(".cmdk-item") : null;
    if (row && Number(row.dataset.idx) !== activeIdx) setActive(Number(row.dataset.idx), false);
  });
  listEl.addEventListener("click", (e) => {
    const row = e.target.closest ? e.target.closest(".cmdk-item") : null;
    if (row) choose(Number(row.dataset.idx));
  });
}

export function openPalette() {
  if (!overlay) build();
  if (isOpen()) return;
  lastFocus = document.activeElement;
  overlay.classList.add("open");
  document.documentElement.classList.add("cmdk-open");
  inputEl.value = "";
  activeIdx = 0;
  renderList();
  refreshDynamic();
  setTimeout(() => { if (isOpen()) inputEl.focus(); }, 20);
}

export function closePalette() {
  if (!overlay) return;
  overlay.classList.remove("open");
  document.documentElement.classList.remove("cmdk-open");
  if (lastFocus && lastFocus.isConnected) {
    try { lastFocus.focus(); } catch (err) { /* ignore */ }
  }
  lastFocus = null;
}

export function initCommandPalette(pages) {
  pageItems = (pages || []).map((p) => ({ kind: "page", title: p.label, sub: p.sub || "", icon: p.icon, path: p.id, keywords: [p.id, p.label, p.sub || ""].join(" ") }));
  if (bound) return;
  bound = true;
  document.addEventListener("keydown", onGlobalKey, true);
  document.addEventListener("click", (e) => {
    const trigger = e.target.closest ? e.target.closest("[data-cmdk-open]") : null;
    if (trigger) {
      e.preventDefault();
      openPalette();
    }
  });
}
