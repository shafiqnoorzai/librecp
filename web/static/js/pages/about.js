import { state } from "../runtime.js";
import { icon, esc, brandMark } from "../ui.js";

const REPO_URL = "https://github.com/shafiqnoorzai/vpsdeck";

export async function render(view) {
  const version = state.version || "";
  view.innerHTML = `
    <div class="page-head">
      <div><h1>About</h1><p class="page-sub">VPSDeck — a modern server control panel for Debian and Ubuntu.</p></div>
    </div>
    <div class="grid-2">
      <div class="stack">
        <section class="panel">
          <div class="panel-body">
            <div class="row wrap" style="gap:14px;align-items:center">
              ${brandMark(46)}
              <div>
                <div style="font-size:19px;font-weight:700;display:flex;align-items:center;gap:8px">VPSDeck ${version ? `<span class="badge badge-mono" title="Installed version">v${esc(version)}</span>` : ""}</div>
                <div class="form-note" style="margin-top:2px">Everything on your server, on one deck — websites, DNS, mail, databases, Docker and more.</div>
              </div>
            </div>
            <p class="form-note" style="margin-top:14px;line-height:1.55">VPSDeck is open source software released under the <a class="text-link" href="${REPO_URL}/blob/main/LICENSE" target="_blank" rel="noopener noreferrer">MIT License</a>. Contributions, bug reports and feature ideas are welcome on GitHub.</p>
          </div>
        </section>
        <section class="panel">
          <div class="panel-head"><div class="panel-title-row"><div class="panel-title">Project &amp; links</div><div class="panel-sub">Source code, releases and the issue tracker</div></div></div>
          <div class="panel-body">
            <div class="kv-list">
              <div class="kv-row"><span class="kv-key">GitHub repository</span><span class="kv-val"><a class="text-link mono" href="${REPO_URL}" target="_blank" rel="noopener noreferrer">${esc(REPO_URL.replace("https://", ""))} ${icon("arrowUpRight")}</a></span></div>
              <div class="kv-row"><span class="kv-key">Releases</span><span class="kv-val"><a class="text-link mono" href="${REPO_URL}/releases" target="_blank" rel="noopener noreferrer">github.com/shafiqnoorzai/vpsdeck/releases ${icon("arrowUpRight")}</a></span></div>
              <div class="kv-row"><span class="kv-key">Issues</span><span class="kv-val"><a class="text-link mono" href="${REPO_URL}/issues" target="_blank" rel="noopener noreferrer">github.com/shafiqnoorzai/vpsdeck/issues ${icon("arrowUpRight")}</a></span></div>
              <div class="kv-row"><span class="kv-key">Documentation</span><span class="kv-val"><a class="text-link mono" href="${REPO_URL}#readme" target="_blank" rel="noopener noreferrer">README ${icon("arrowUpRight")}</a></span></div>
            </div>
          </div>
          <div class="panel-foot">${icon("info")}<span>Use <strong>GitHub repository</strong> to clone, star or contribute: <a class="text-link mono" href="${REPO_URL}" target="_blank" rel="noopener noreferrer">${esc(REPO_URL)}</a></span></div>
        </section>
      </div>
      <div class="stack">
        <section class="panel">
          <div class="panel-head"><div class="panel-title-row"><div class="panel-title">Build</div><div class="panel-sub">Values reported by the running panel</div></div></div>
          <div class="panel-body">
            <div class="kv-list">
              <div class="kv-row"><span class="kv-key">Panel version</span><span class="kv-val">${version ? esc(version) : "—"}</span></div>
              <div class="kv-row"><span class="kv-key">License</span><span class="kv-val">MIT</span></div>
              <div class="kv-row"><span class="kv-key">Repository</span><span class="kv-val"><a class="text-link mono" href="${REPO_URL}" target="_blank" rel="noopener noreferrer">shafiqnoorzai/vpsdeck ${icon("arrowUpRight")}</a></span></div>
            </div>
          </div>
          <div class="panel-foot">${icon("refresh")}<span>Updates are checked against GitHub releases from the dashboard.</span></div>
        </section>
      </div>
    </div>`;
}
