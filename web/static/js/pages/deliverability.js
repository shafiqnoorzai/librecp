import { api } from "../runtime.js";
import { icon, esc, toast, setBusy, fmtDateTime } from "../ui.js";

let viewEl = null;
let data = null;

function checkBadge(status) {
  const cls = status === "ok" ? "badge-green" : status === "warn" ? "badge-amber" : "badge-red";
  return `<span class="badge ${cls}">${esc(status === "ok" ? "Pass" : status === "warn" ? "Warning" : "Missing")}</span>`;
}

function bodyHTML() {
  if (!data) return "";
  const domains = data.domains || [];
  const q = data.queue || {};
  const queueHTML = `<section class="panel">
    <div class="panel-head"><div class="panel-title-row"><div class="panel-title">Mail queue</div><div class="panel-sub">Postfix queue inside the mail container</div></div><span class="badge ${q.error ? "badge-amber" : q.count ? "badge-amber" : "badge-green"}">${q.error ? "Unavailable" : esc(String(q.count || 0)) + " queued"}</span></div>
    <div class="panel-body">${q.error ? `<p class="form-note">Could not read the mail queue: ${esc(q.error)}</p>` : q.count ? `<pre class="logs-pre" style="border-radius:10px;border:1px solid var(--line);max-height:220px">${esc(q.detail || "")}</pre>` : `<p class="form-note">Queue is empty — all messages have been delivered or bounced.</p>`}</div>
  </section>`;
  const domainHTML = domains.length ? domains.map((d) => `<section class="panel">
      <div class="panel-head"><div class="panel-title-row"><div class="panel-title">${esc(d.domain)}</div><div class="panel-sub">Mail host ${esc(d.mail_host || "—")} · DKIM selector ${esc(d.dkim_selector || "mail")}</div></div><span class="badge ${d.passed === d.total ? "badge-green" : d.passed >= d.total - 1 ? "badge-amber" : "badge-red"}">${esc(String(d.passed))} / ${esc(String(d.total))} checks passing</span></div>
      <div class="panel-body"><div class="sec-kv-grid" style="gap:10px 14px">${(d.checks || []).map((c) => `<div class="sec-rule" style="align-items:flex-start;flex-direction:column;gap:4px"><div class="row wrap" style="gap:6px;align-items:center"><b style="font-size:12.5px">${esc(c.label)}</b>${checkBadge(c.status)}</div><code class="mono" style="font-size:11px;white-space:normal;word-break:break-word;overflow:visible">${esc(c.detail)}</code></div>`).join("")}</div></div>
    </section>`).join("") : `<div class="panel"><div class="empty"><div class="empty-icon">${icon("mail")}</div><h3>No mail domains yet</h3><p>Add a mail domain on the Email page to run SPF, DKIM, DMARC, MX, A/AAAA and PTR deliverability checks here.</p><a class="btn btn-primary" href="#/email">${icon("mail")}Go to Email</a></div></div>`;
  return `<div class="notice dns-info" style="margin-bottom:14px">${icon("info")}<div>Checks run live against public DNS (SPF, DKIM selector TXT, DMARC policy, MX, host A/AAAA, PTR). Last checked ${esc(fmtDateTime(data.checked_at || 0))}.</div></div>${domains.length ? `<div class="stack" style="margin-bottom:16px">${queueHTML}</div>` : ""}<div class="stack">${domainHTML}</div>`;
}

export async function render(view) {
  viewEl = view;
  data = await api("/mail/deliverability");
  view.innerHTML = `<div class="page-head"><div><h1>Deliverability</h1><p class="page-sub">Check SPF, DKIM, DMARC, MX, reverse DNS and the mail queue for every mail domain.</p></div><div class="page-actions"><button type="button" class="btn" data-deliv-refresh>${icon("refresh")}Check now</button></div></div><div id="deliv-root">${bodyHTML()}</div>`;
  view.addEventListener("click", async (e) => {
    const btn = e.target.closest("button");
    if (!btn || !btn.matches("[data-deliv-refresh]")) return;
    setBusy(btn, true, "Checking DNS…");
    try {
      data = await api("/mail/deliverability");
      viewEl.querySelector("#deliv-root").innerHTML = bodyHTML();
      toast("Deliverability checks refreshed.");
    } catch (err) { toast(err.message, "error"); } finally { setBusy(btn, false); }
  });
}
