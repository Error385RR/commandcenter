"use strict";

const byId = id => document.getElementById(id);
let session = null;

async function request(path, options = {}) {
  const headers = new Headers(options.headers || {});
  if (options.body !== undefined) headers.set("Content-Type", "application/json");
  if (session && options.method && options.method !== "GET") headers.set("X-CSRF-Token", session.csrf_token);
  const response = await fetch(path, { ...options, headers, credentials: "same-origin" });
  if (response.status === 204) return null;
  const result = await response.json().catch(() => ({}));
  if (!response.ok) throw new Error(result.error || `Request failed (${response.status})`);
  return result;
}

function notify(text, isError = false) {
  const node = byId("notice");
  node.textContent = text || "";
  node.className = isError ? "error" : "";
}

function can(permission) {
  return session?.principal?.permissions?.includes(permission) || false;
}

function text(parent, tag, value, className) {
  const node = document.createElement(tag);
  node.textContent = value == null ? "" : String(value);
  if (className) node.className = className;
  parent.append(node);
  return node;
}

function button(parent, label, action, className = "secondary") {
  const node = text(parent, "button", label, className);
  node.type = "button";
  node.addEventListener("click", action);
  return node;
}

function commandId(command) { return command?.ID || command?.id || ""; }
function commandStatus(command) { return command?.Status || command?.status || "unknown"; }

async function refresh() {
  try {
    const devices = await request("/api/devices");
    renderDevices(devices || []);
    const history = await request("/api/history");
    renderHistory(history || []);
    if (can("enrollment.read")) renderPeers(await request("/api/peers"));
    if (can("principal.manage")) renderPrincipals(await request("/api/principals"));
  } catch (error) { notify(error.message, true); }
}

function renderDevices(devices) {
  const root = byId("devices");
  root.replaceChildren();
  if (!devices.length) text(root, "p", "No devices have connected.");
  for (const device of devices) {
    const card = document.createElement("article");
    card.className = "card";
    text(card, "h3", device.Name || device.name || device.ID || device.id);
    text(card, "p", `${device.ID || device.id} · ${device.OS || device.os || "unknown OS"}`);
    text(card, "p", `Status: ${device.Status || device.status || "unknown"}`);
    button(card, "Capabilities", () => showCapabilities(device.ID || device.id));
    if (can("device.revoke")) button(card, "Revoke", () => revokeDevice(device.ID || device.id), "danger");
    root.append(card);
  }
}

async function showCapabilities(id) {
  try {
    const values = await request(`/api/devices/${encodeURIComponent(id)}/capabilities`);
    const lines = (values || []).map(item => `${item.Name || item.name}: ${item.Granted ? "granted" : "not granted"}`).join("\n") || "No declared capabilities.";
    if (can("capability.grant")) {
      const name = prompt(`Capabilities for ${id}:\n${lines}\n\nEnter a capability name to toggle its grant:`);
      if (!name) return;
      const current = (values || []).find(item => (item.Name || item.name) === name);
      if (!current) { notify("That capability is not declared.", true); return; }
      const action = current.Granted ? "revoke" : "grant";
      if (!confirm(`${action} ${name} on ${id}?`)) return;
      await request(`/api/devices/${encodeURIComponent(id)}/capabilities/${encodeURIComponent(name)}/${action}`, { method: "POST", body: JSON.stringify({ confirmed: true }) });
      notify(`Capability ${action} completed.`);
      await refresh();
      return;
    }
    alert(lines);
  } catch (error) { notify(error.message, true); }
}

async function renderHistory(history) {
  const root = byId("history");
  root.replaceChildren();
  if (!history.length) { text(root, "p", "No commands yet."); return; }
  for (const command of history.slice(0, 20)) {
    const row = document.createElement("div");
    row.className = "row";
    const summary = `${command.ID || command.id} · ${command.TargetDevice || command.targetDevice || "device"} · ${command.Status || command.status}`;
    text(row, "span", summary);
    if (can("command.read")) button(row, "Inspect", () => inspectCommand(command.ID || command.id));
    if (can("command.cancel") && commandStatus(command) === "QUEUED") button(row, "Cancel", () => cancelCommand(command.ID || command.id), "danger");
    root.append(row);
  }
}

async function inspectCommand(id) {
  try {
    const result = await request(`/api/commands/${encodeURIComponent(id)}`);
    byId("command-result").textContent = JSON.stringify(result, null, 2);
  } catch (error) { notify(error.message, true); }
}

async function cancelCommand(id) {
  if (!confirm(`Cancel queued command ${id}?`)) return;
  try { await request(`/api/commands/${encodeURIComponent(id)}/cancel`, { method: "POST" }); notify("Command cancelled."); await refresh(); }
  catch (error) { notify(error.message, true); }
}

async function revokeDevice(id) {
  if (!confirm(`Revoke device ${id}? This removes its trust and all grants.`)) return;
  try { await request(`/api/peers/${encodeURIComponent(id)}/revoke`, { method: "POST", body: JSON.stringify({ confirmed: true }) }); notify("Device revoked."); await refresh(); }
  catch (error) { notify(error.message, true); }
}

function renderPeers(peers) {
  const root = byId("peers");
  root.replaceChildren();
  byId("security-panel").hidden = false;
  if (!peers?.length) { text(root, "p", "No enrolled or pending devices."); return; }
  for (const peer of peers) {
    const row = document.createElement("div"); row.className = "row";
    const id = peer.ID || peer.id; const state = peer.State || peer.state;
    text(row, "span", `${id} · ${state} · key ${peer.KeyFingerprint || peer.keyFingerprint || ""}`);
	if (state === "PENDING" && can("enrollment.approve")) {
	  button(row, "Approve", () => approvePeer(id, peer.KeyFingerprint || peer.keyFingerprint));
	  button(row, "Reject", () => rejectPeer(id), "danger");
	}
    if (state === "APPROVED" && can("device.revoke")) button(row, "Revoke", () => revokeDevice(id), "danger");
    root.append(row);
  }
}

async function approvePeer(id, fingerprint) {
  const keyPrefix = prompt(`Compare this with the fingerprint shown on the agent. Enter its first 12 matching characters for ${id}:\n${fingerprint}`);
  if (!keyPrefix) return;
  if (keyPrefix.length < 12 || !fingerprint.toLowerCase().startsWith(keyPrefix.toLowerCase())) { notify("Fingerprint does not match the displayed request.", true); return; }
  if (!confirm(`Approve ${id} with key prefix ${keyPrefix}?`)) return;
  try { await request(`/api/peers/${encodeURIComponent(id)}/approve`, { method: "POST", body: JSON.stringify({ key_prefix: keyPrefix, confirmed: true }) }); notify("Enrollment approved."); await refresh(); }
  catch (error) { notify(error.message, true); }
}

async function rejectPeer(id) {
  if (!confirm(`Reject the pending enrollment for ${id}? This ID will require a new pairing token to request again.`)) return;
  try { await request(`/api/peers/${encodeURIComponent(id)}/reject`, { method: "POST", body: JSON.stringify({ confirmed: true }) }); notify("Enrollment rejected."); await refresh(); }
  catch (error) { notify(error.message, true); }
}

function renderPrincipals(principals) {
  const root = byId("principals"); root.replaceChildren(); byId("accounts-panel").hidden = false;
  for (const principal of principals || []) {
    const row = document.createElement("div"); row.className = "row";
    text(row, "span", `${principal.id} · ${(principal.permissions || []).join(", ")}`);
    if (principal.id !== session.principal.id) button(row, "Revoke", () => revokePrincipal(principal.id), "danger");
    root.append(row);
  }
}

async function revokePrincipal(id) {
  if (!confirm(`Revoke gateway account ${id}? Its active sessions will end.`)) return;
  try { await request(`/api/principals/${encodeURIComponent(id)}`, { method: "DELETE", body: JSON.stringify({ confirmed: true }) }); notify("Account revoked."); await refresh(); }
  catch (error) { notify(error.message, true); }
}

async function enter(sessionData) {
  session = sessionData;
  byId("login-panel").hidden = true; byId("workspace").hidden = false; byId("account").hidden = false;
  byId("identity").textContent = `${session.principal.id} · ${session.principal.permissions.join(", ")}`;
  byId("security-panel").hidden = !can("enrollment.read");
  byId("accounts-panel").hidden = !can("principal.manage");
  byId("admin-tools").hidden = !can("pairing.create") && !can("backup.create");
  byId("new-pairing").hidden = !can("pairing.create"); byId("backup").hidden = !can("backup.create");
  await refresh();
}

byId("login-form").addEventListener("submit", async event => {
  event.preventDefault(); byId("login-error").textContent = "";
  const credential = byId("credential").value;
  try { const result = await request("/api/login", { method: "POST", body: JSON.stringify({ credential }) }); byId("credential").value = ""; await enter(result); }
  catch (error) { byId("login-error").textContent = error.message; }
});

byId("logout").addEventListener("click", async () => {
  try { await request("/api/logout", { method: "POST" }); }
  finally { location.reload(); }
});
byId("refresh").addEventListener("click", refresh);
byId("command-form").addEventListener("submit", async event => {
  event.preventDefault();
  try {
    const result = await request("/api/commands", { method: "POST", body: JSON.stringify({ text: byId("command-text").value }) });
    byId("command-result").textContent = JSON.stringify(result, null, 2);
    if (result.command?.ID || result.Command?.ID) {
      const id = result.command?.ID || result.Command.ID;
      for (let attempt = 0; attempt < 12; attempt++) {
        await new Promise(resolve => setTimeout(resolve, 800));
        const current = await request(`/api/commands/${encodeURIComponent(id)}`);
        byId("command-result").textContent = JSON.stringify(current, null, 2);
        const status = current.command?.Status || current.Command?.Status;
        if (["SUCCEEDED", "FAILED", "REJECTED", "CANCELLED", "EXPIRED", "UNKNOWN"].includes(status)) break;
      }
    }
    await refresh();
  } catch (error) { notify(error.message, true); }
});

byId("principal-form").addEventListener("submit", async event => {
  event.preventDefault();
  try {
    const result = await request("/api/principals", { method: "POST", body: JSON.stringify({ id: byId("principal-id").value, role: byId("principal-role").value }) });
    byId("admin-result").textContent = `Copy this credential now; it is shown once:\n${result.credential}`;
    await refresh();
  } catch (error) { notify(error.message, true); }
});

byId("new-pairing").addEventListener("click", async () => {
  if (!confirm("Create a one-time device pairing token?")) return;
  try { const result = await request("/api/pairing", { method: "POST", body: JSON.stringify({ confirmed: true }) }); byId("admin-result").textContent = JSON.stringify(result, null, 2); }
  catch (error) { notify(error.message, true); }
});
byId("backup").addEventListener("click", async () => {
  if (!confirm("Create a backup containing the coordinator CA private key?")) return;
  try { const result = await request("/api/backup", { method: "POST", body: JSON.stringify({ confirmed: true }) }); byId("admin-result").textContent = JSON.stringify(result, null, 2); }
  catch (error) { notify(error.message, true); }
});

request("/api/session").then(enter).catch(() => { byId("login-panel").hidden = false; });
