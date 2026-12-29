import { api } from "../runtime.js";
import { icon, esc, toast, openModal, confirmDialog, setBusy, showFormError, hideFormError } from "../ui.js";

let viewEl = null;
let providers = [];

function statusBadge(status) {
  const s = String(status || "").toLowerCase();
  if (["running", "active"].includes(s)) return `<span class="badge badge-green">${esc(status)}</span>`;
  if (["off", "stopped", "offline"].includes(s)) return `<span class="badge badge-amber">${esc(status)}</span>`;
  return `<span class="badge badge-blue">${esc(status || "unknown")}</span>`;
}

function providerCardsHTML() {
  return `<div class="grid-2">${providers.map((p) => `<section class="panel">
    <div class="panel-head"><div class="panel-title-row"><div class="panel-title">${esc(p.name)}</div><div class="panel-sub">${p.configured ? esc(String((p.servers || []).length)) + " server(s) visible" : "Manage servers with an API token"}</div></div><span class="badge ${p.configured ? "badge-green" : "badge-amber"}">${p.configured ? "Connected" : "Not connected"}</span></div>
    <div class="panel-body">
      <p class="form-note" style="line-height:1.5">${esc(p.token_hint || "")}</p>
      <div class="row wrap" style="margin-top:10px;gap:8px">
        ${p.configured ? `<button type="button" class="btn btn-sm" data-cp-disconnect="${esc(p.id)}">Disconnect</button>` : `<button type="button" class="btn btn-sm btn-primary" data-cp-connect="${esc(p.id)}">${icon("lock")}Connect API token</button>`}
        <a class="btn btn-sm" href="${esc(p.token_url || "#")}" target="_blank" rel="noopener noreferrer">${icon("arrowUpRight")}Get token</a>
      </div>
    </div>
  </section>`).join("")}</div>`;
}

function serversHTML() {
  const configured = providers.filter((p) => p.configured);
  if (!configured.length) return `<div class="panel"><div class="empty"><div class="empty-icon">${icon("server")}</div><h3>No cloud providers connected</h3><p>Connect a Hetzner, DigitalOcean, Vultr or Linode API token above to list your servers here and start, stop or reboot them.</p></div></div>`;
  return configured.map((p) => {
    const servers = p.servers || [];
    let inner = "";
    if (p.error) inner = `<p class="form-note">Could not list servers: ${esc(p.error)}</p>`;
    else if (!servers.length) inner = `<p class="form-note">No servers found in this account.</p>`;
    else inner = `<div class="table-wrap"><table class="data">
      <thead><tr><th>Server</th><th>Status</th><th>Region / type</th><th>IP addresses</th><th class="right">Actions</th></tr></thead>
      <tbody>${servers.map((s) => {
        const st = String(s.status || "").toLowerCase();
        const running = st === "running" || st === "active";
        const btn = (action, label, ic, cls = "") => `<button type="button" class="btn btn-sm ${cls}" data-cp-action="${action}" data-provider="${esc(p.id)}" data-id="${esc(s.id)}" data-name="${esc(s.name || s.id)}">${icon(ic)}${label}</button>`;
        return `<tr>
          <td><div class="cell-text"><span class="cell-title">${esc(s.name || s.id)}</span><span class="cell-sub mono">${esc(p.name)} · ${esc(s.id)}</span></div></td>
          <td>${statusBadge(s.status)}</td>
          <td><span class="mono muted">${esc(s.region || "—")}</span>${s.type ? `<div class="cell-sub">${esc(s.type)}${s.monthly_cost ? " · $" + Number(s.monthly_cost).toFixed(2) + "/mo" : ""}</div>` : ""}</td>
          <td><div class="cell-text"><span class="mono" style="font-size:11.5px">${esc(s.public_ipv4 || "—")}</span>${s.public_ipv6 ? `<span class="cell-sub mono">${esc(s.public_ipv6)}</span>` : ""}${s.private_ip ? `<span class="cell-sub mono">private ${esc(s.private_ip)}</span>` : ""}</div></td>
          <td><div class="row-actions">
            ${running ? btn("stop", "Stop", "stop", "") + btn("reboot", "Reboot", "refresh", "") : btn("start", "Start", "play", "btn-primary")}
            <button type="button" class="btn btn-sm btn-icon btn-ghost" data-cp-delete data-provider="${esc(p.id)}" data-id="${esc(s.id)}" data-name="${esc(s.name || s.id)}" title="Delete server" aria-label="Delete ${esc(s.name || s.id)}" style="color:var(--red)">${icon("trash")}</button>
          </div></td>
        </tr>`;
      }).join("")}</tbody></table></div>`;
    return `<section class="panel" style="margin-top:16px">
      <div class="panel-head"><div class="panel-title-row"><div class="panel-title">${esc(p.name)} servers</div><div class="panel-sub">${p.error ? "API error" : esc(String(servers.length)) + " server(s)"}</div></div><div class="row-actions"><button type="button" class="btn btn-sm btn-primary" data-cp-create="${esc(p.id)}">${icon("plus")}Create server</button><a class="btn btn-sm" href="${esc(p.console_url || "#")}" target="_blank" rel="noopener noreferrer">${icon("arrowUpRight")}Open console</a></div></div>
      <div class="panel-body">${inner}</div>
    </section>`;
  }).join("");
}

function paint() {
  if (!viewEl) return;
  const root = viewEl.querySelector("#cp-root");
  if (root) root.innerHTML = `<div class="stack">${providerCardsHTML()}${serversHTML()}</div>`;
}

async function reload() {
  const d = await api("/cloud-providers");
  providers = d.providers || [];
  paint();
}

function openCreateModal(p, opts) {
  const opt = (items, withPrice) => (items || []).map((x) => `<option value="${esc(x.id)}">${esc(x.label)}${withPrice && x.price ? ` — $${Number(x.price).toFixed(2)}/mo` : ""}</option>`).join("");
  const noKey = !(opts.ssh_keys || []).length;
  const body = `<form id="cp-create-form" novalidate>
    <div class="form-error" id="cp-create-error" role="alert"></div>
    ${noKey ? `<div class="notice" style="margin-bottom:12px">${icon("info")}<div><strong>No SSH keys found</strong> in your ${esc(p.name)} account. Add one below (or in the provider console) — LibreCP requires an SSH key so you can log in securely.</div></div>` : ""}
    <div class="form-grid">
      <div class="field span-2"><label for="cpc-name">Server name</label><input class="input mono" id="cpc-name" maxlength="63" placeholder="web-2" autocomplete="off" spellcheck="false"><div class="hint">Letters, digits, dots, underscores and dashes (1–63 chars).</div></div>
      <div class="field"><label for="cpc-region">Region</label><select class="input" id="cpc-region">${opt(opts.regions)}</select></div>
      <div class="field"><label for="cpc-size">Size / plan</label><select class="input" id="cpc-size">${opt(opts.sizes, true)}</select></div>
      <div class="field"><label for="cpc-image">OS image</label><select class="input" id="cpc-image">${opt(opts.images)}</select></div>
      <div class="field"><label for="cpc-key">SSH key</label><div class="row" style="gap:6px"><select class="input" id="cpc-key" style="flex:1;min-width:0">${opt(opts.ssh_keys)}</select><button type="button" class="btn btn-sm" id="cpc-add-key" title="Upload a new SSH key to ${esc(p.name)}">${icon("plus")}Add key</button></div></div>
    </div>
    <div id="cpc-newkey" style="display:none;margin-top:12px;padding:12px;border:1px solid var(--line);border-radius:10px">
      <div class="form-grid">
        <div class="field"><label for="cpc-keyname">Key name</label><input class="input" id="cpc-keyname" maxlength="63" placeholder="laptop-2026" autocomplete="off" spellcheck="false"></div>
        <div class="field span-2"><label for="cpc-keypub">Public key</label><textarea class="input mono" id="cpc-keypub" rows="2" placeholder="ssh-ed25519 AAAA… you@laptop" autocomplete="off" spellcheck="false" style="resize:vertical"></textarea><div class="hint">Paste the contents of your <code>~/.ssh/id_ed25519.pub</code>. The key is uploaded to your ${esc(p.name)} account.</div></div>
      </div>
      <div class="row" style="gap:8px;margin-top:8px"><button type="button" class="btn btn-sm btn-primary" id="cpc-key-save">${icon("upload")}Upload key</button><button type="button" class="btn btn-sm" id="cpc-key-cancel">Cancel</button></div>
    </div>
    <label class="check" style="margin-top:14px"><input type="checkbox" id="cpc-bootstrap"><span class="check-text"><span>Install LibreCP automatically (cloud-init)</span><span class="check-sub">Runs the official installer on first boot via cloud-init user-data.</span></span></label>
    <div class="field" id="cpc-paneldomain-field" style="display:none;margin-top:8px;max-width:420px"><label for="cpc-paneldomain">Panel domain (optional)</label><input class="input mono" id="cpc-paneldomain" placeholder="panel.example.com" autocomplete="off" spellcheck="false"><div class="hint">Passed as <code>LIBRECP_DOMAIN</code> so Caddy serves the panel with HTTPS.</div></div>
    <p class="form-note" style="margin-top:10px">The server is created at ${esc(p.name)} with the selected SSH key. Provider billing starts immediately. Creation can take a moment; refresh the list afterwards.</p>
  </form>`;
  const m = openModal({
    title: `Create server · ${p.name}`,
    sub: "Choose region, size, OS image and SSH key",
    size: "wide",
    body,
    footer: `<button type="button" class="btn" data-cancel>Cancel</button><button type="button" class="btn btn-primary" id="cpc-save">${icon("plus")}Create server</button>`,
  });
  const q = (sel) => m.bodyEl.querySelector(sel);
  const err = q("#cp-create-error");
  const save = m.footerEl.querySelector("#cpc-save");
  const updateSave = () => {
    save.disabled = !(q("#cpc-name").value.trim() && q("#cpc-region").value && q("#cpc-size").value && q("#cpc-image").value && q("#cpc-key").value);
  };
  ["#cpc-name", "#cpc-region", "#cpc-size", "#cpc-image", "#cpc-key"].forEach((sel) => {
    const el = q(sel);
    el.addEventListener("input", updateSave);
    el.addEventListener("change", updateSave);
  });
  updateSave();
  m.footerEl.querySelector("[data-cancel]").addEventListener("click", m.close);
  setTimeout(() => q("#cpc-name").focus(), 60);

  const addKeyBlock = q("#cpc-newkey");
  q("#cpc-add-key").addEventListener("click", () => {
    addKeyBlock.style.display = "";
    hideFormError(err);
    q("#cpc-keyname").focus();
  });
  q("#cpc-key-cancel").addEventListener("click", () => { addKeyBlock.style.display = "none"; });
  q("#cpc-key-save").addEventListener("click", async () => {
    hideFormError(err);
    const name = q("#cpc-keyname").value.trim();
    const pub = q("#cpc-keypub").value.trim();
    if (!name) { showFormError(err, "Enter a name for the key."); return; }
    if (!pub) { showFormError(err, "Paste the public key."); return; }
    const btn = q("#cpc-key-save");
    setBusy(btn, true, "Uploading…");
    try {
      const res = await api(`/cloud-providers/${p.id}/ssh-keys`, { method: "POST", body: { name, public_key: pub } });
      const k = res.key || {};
      const sel = q("#cpc-key");
      const o = document.createElement("option");
      o.value = k.id || ""; o.textContent = k.label || name;
      sel.appendChild(o);
      sel.value = o.value;
      addKeyBlock.style.display = "none";
      q("#cpc-keyname").value = "";
      q("#cpc-keypub").value = "";
      setBusy(btn, false);
      toast(res.message || "SSH key added.");
      updateSave();
    } catch (e) {
      setBusy(btn, false);
      showFormError(err, e.message || "Could not add the SSH key.");
    }
  });

  const bootBox = q("#cpc-bootstrap");
  const domainField = q("#cpc-paneldomain-field");
  bootBox.addEventListener("change", () => { domainField.style.display = bootBox.checked ? "" : "none"; });

  save.addEventListener("click", async () => {
    hideFormError(err);
    const payload = {
      name: q("#cpc-name").value.trim(), region: q("#cpc-region").value, size: q("#cpc-size").value,
      image: q("#cpc-image").value, ssh_key: q("#cpc-key").value,
      bootstrap: bootBox.checked, panel_domain: bootBox.checked ? q("#cpc-paneldomain").value.trim() : "",
    };
    if (!payload.name) { showFormError(err, "Enter a server name."); return; }
    if (!payload.region || !payload.size || !payload.image || !payload.ssh_key) { showFormError(err, "Select a region, size, OS image and SSH key."); return; }
    setBusy(save, true, "Creating server…");
    try {
      const res = await api(`/cloud-providers/${p.id}/servers`, { method: "POST", body: payload });
      m.close();
      toast(res.message || `Server ${payload.name} is being created.`);
      await reload();
    } catch (e) {
      setBusy(save, false);
      showFormError(err, e.message || "Could not create server.");
    }
  });
}

function openConnectModal(providerId) {
  const p = providers.find((x) => x.id === providerId);
  if (!p) return;
  const body = `<form id="cp-form" novalidate>
    <div class="form-error" id="cp-error" role="alert"></div>
    <p class="form-note" style="line-height:1.55;margin-bottom:10px">${esc(p.token_hint || "")}. The token is stored server-side, never returned by the API, and used only for listing servers and start/stop/reboot actions.</p>
    <div class="field"><label for="cp-token">${esc(p.name)} API token</label><input class="input mono" id="cp-token" type="password" placeholder="Paste API token" autocomplete="new-password" spellcheck="false"></div>
  </form>`;
  const m = openModal({
    title: `Connect ${p.name}`,
    sub: "The token is verified against the provider API before saving",
    body,
    footer: `<button type="button" class="btn" data-cancel>Cancel</button><button type="button" class="btn btn-primary" id="cp-save">${icon("lock")}Connect</button>`,
  });
  const err = m.bodyEl.querySelector("#cp-error");
  const input = m.bodyEl.querySelector("#cp-token");
  const save = m.footerEl.querySelector("#cp-save");
  m.footerEl.querySelector("[data-cancel]").addEventListener("click", m.close);
  setTimeout(() => input.focus(), 60);
  save.addEventListener("click", async () => {
    hideFormError(err);
    const token = input.value.trim();
    if (!token) { showFormError(err, "Paste the API token."); return; }
    setBusy(save, true, "Checking token…");
    try {
      await api(`/cloud-providers/${providerId}`, { method: "PUT", body: { token } });
      m.close();
      toast(`${p.name} connected.`);
      await reload();
    } catch (e) {
      setBusy(save, false);
      showFormError(err, e.message || "Could not connect provider.");
    }
  });
}

export async function render(view) {
  viewEl = view;
  const d = await api("/cloud-providers");
  providers = d.providers || [];
  view.innerHTML = `<div class="page-head"><div><h1>Cloud providers</h1><p class="page-sub">Connect Hetzner, DigitalOcean, Vultr or Linode API tokens to list and control your servers.</p></div><div class="page-actions"><button type="button" class="btn" data-cp-refresh>${icon("refresh")}Refresh</button></div></div><div id="cp-root"></div>`;
  paint();

  view.addEventListener("click", async (e) => {
    const btn = e.target.closest("button");
    if (!btn) return;
    if (btn.matches("[data-cp-refresh]")) {
      setBusy(btn, true, "Refreshing…");
      try { await reload(); toast("Cloud servers refreshed."); } catch (err) { toast(err.message, "error"); } finally { setBusy(btn, false); }
      return;
    }
    if (btn.matches("[data-cp-connect]")) { openConnectModal(btn.dataset.cpConnect); return; }
    if (btn.matches("[data-cp-create]")) {
      const p = providers.find((x) => x.id === btn.dataset.cpCreate);
      if (!p) return;
      setBusy(btn, true, "Loading options…");
      try {
        const opts = await api(`/cloud-providers/${p.id}/options`);
        setBusy(btn, false);
        openCreateModal(p, opts);
      } catch (err) {
        setBusy(btn, false);
        toast(err.message || "Could not load provider options.", "error");
      }
      return;
    }
    if (btn.matches("[data-cp-delete]")) {
      const provider = btn.dataset.provider, id = btn.dataset.id, name = btn.dataset.name || id;
      const p = providers.find((x) => x.id === provider);
      const ok = await confirmDialog({
        title: `Delete ${name}?`,
        message: `This <strong>permanently destroys</strong> server <code>${esc(name)}</code> at <strong>${esc(p?.name || provider)}</strong>, including its disks. This cannot be undone. Type the server name to confirm.`,
        confirmText: "Delete server",
        danger: true,
        typed: name,
      });
      if (!ok) return;
      setBusy(btn, true, "Deleting…");
      try {
        const res = await api(`/cloud-providers/${provider}/servers/${encodeURIComponent(id)}`, { method: "DELETE" });
        toast(res.message || "Server deleted.");
        await reload();
      } catch (err) { setBusy(btn, false); toast(err.message || "Delete failed.", "error"); }
      return;
    }
    if (btn.matches("[data-cp-disconnect]")) {
      const p = providers.find((x) => x.id === btn.dataset.cpDisconnect);
      if (!p) return;
      const ok = await confirmDialog({ title: `Disconnect ${p.name}?`, message: "LibreCP will forget the stored API token and stop listing this provider's servers.", confirmText: "Disconnect", danger: true });
      if (!ok) return;
      try { await api(`/cloud-providers/${p.id}`, { method: "PUT", body: { clear_token: true } }); toast(`${p.name} disconnected.`); await reload(); } catch (err) { toast(err.message, "error"); }
      return;
    }
    if (btn.matches("[data-cp-action]")) {
      const provider = btn.dataset.provider, id = btn.dataset.id, action = btn.dataset.cpAction, name = btn.dataset.name || id;
      if (action === "stop" || action === "reboot") {
        const ok = await confirmDialog({
          title: action === "stop" ? `Stop ${name}?` : `Reboot ${name}?`,
          message: action === "stop" ? "The server will be powered off. Websites and services on it will go offline until you start it again." : "The server will reboot. Services on it will be briefly unavailable.",
          confirmText: action === "stop" ? "Stop server" : "Reboot server", danger: true,
        });
        if (!ok) return;
      }
      setBusy(btn, true, action === "stop" ? "Stopping…" : action === "start" ? "Starting…" : "Rebooting…");
      try {
        const res = await api(`/cloud-providers/${provider}/servers/${encodeURIComponent(id)}/action`, { method: "POST", body: { action } });
        toast(res.message || `Server ${action} requested.`);
        await reload();
      } catch (err) { setBusy(btn, false); toast(err.message || "Action failed.", "error"); }
    }
  });
}
