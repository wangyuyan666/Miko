const $ = (sel) => document.querySelector(sel);
const $$ = (sel) => document.querySelectorAll(sel);

const state = {
  status: null,
  activeProfile: "",
  profiles: [],
  backups: [],
  rules: [],
  ruleNotes: {},
  policies: ["DIRECT", "REJECT", "SELECT"],
};

async function api(path, options = {}) {
  const res = await fetch(path, {
    headers: { "Content-Type": "application/json", ...(options.headers || {}) },
    ...options,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error(data.error || `HTTP ${res.status}`);
  }
  return data;
}

function toast(msg, kind = "ok") {
  const el = document.createElement("div");
  el.className = `toast ${kind}`;
  el.textContent = msg;
  $("#toast-container").appendChild(el);
  setTimeout(() => el.remove(), 4200);
}

function notifyApplyResult(res, prefix = "Applied") {
  if (!res) return;
  if (res.reload_warning) {
    toast(`${prefix} ${res.profile_name} (reload warning: ${res.reload_warning})`, "warn");
  } else if (res.reloaded) {
    toast(`${prefix} ${res.profile_name} & hot-reloaded Mihomo`, "ok");
  } else {
    toast(`${prefix} ${res.profile_name}`, "ok");
  }
}

function formatBytes(n) {
  if (!n) return "0 B";
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / (1024 * 1024)).toFixed(2)} MB`;
}

function formatTime(iso) {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString();
}

function escapeHtml(str = "") {
  return str.replace(/[&<>"']/g, (c) => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
  }[c]));
}

async function refreshAll() {
  await Promise.all([loadStatus(), loadProfiles(), loadBackups(), loadOverride(), loadToggles(), loadRules()]);
}

async function loadStatus() {
  try {
    const st = await api("/api/status");
    state.status = st;
    const badge = $("#mihomo-badge");
    if (st.mihomo_online) {
      badge.className = "badge badge-ok";
      badge.textContent = `Mihomo ${st.mihomo_version || "online"}`;
    } else {
      badge.className = "badge badge-err";
      badge.textContent = "Mihomo offline";
    }
    if (st.miko_version) {
      $("#miko-version").textContent = st.miko_version;
    }
    $("#active-badge").textContent = `Profile: ${st.active_profile || "none"}`;
    $("#target-path-hint").textContent = `Target: ${st.target_config}`;
    $("#data-dir-hint").textContent = `Data Dir: ${st.data_dir}`;
    $("#webui-link").href = st.webui_url || "#";
    populateSettingsForm(st.settings);
  } catch (err) {
    toast(`Status error: ${err.message}`, "err");
  }
}

async function loadProfiles() {
  try {
    const data = await api("/api/profiles");
    state.activeProfile = data.active_profile || "";
    state.profiles = data.profiles || [];
    renderProfiles();
  } catch (err) {
    toast(`Load profiles failed: ${err.message}`, "err");
  }
}

function renderProfiles() {
  const container = $("#profile-list");
  if (!state.profiles.length) {
    container.innerHTML = `<div class="empty-state">No profiles yet. Click <strong>+ Add Profile</strong> to add a remote URL or local YAML config.</div>`;
    return;
  }
  container.innerHTML = state.profiles.map((p) => {
    const isActive = p.name === state.activeProfile;
    const typeBadge = p.type === "remote" ? "badge-info" : "badge-muted";
    const intervalText = p.auto_update_hours > 0 ? `Auto: ${p.auto_update_hours}h` : "";
    return `
      <div class="card ${isActive ? "active-card" : ""}">
        <div class="card-top">
          <span class="card-title">${escapeHtml(p.name)}</span>
          <div class="row-gap">
            <span class="badge ${typeBadge}">${escapeHtml(p.type)}</span>
            ${isActive ? `<span class="badge badge-ok">active</span>` : ""}
          </div>
        </div>
        <div class="card-source">${escapeHtml(p.source || "(inline YAML)")}</div>
        <div class="card-meta">
          <span>${formatBytes(p.size)}</span>
          <span>Updated: ${formatTime(p.updated_at)}</span>
          ${intervalText ? `<span>${intervalText}</span>` : ""}
        </div>
        ${p.last_error ? `<div class="card-error">Last error: ${escapeHtml(p.last_error)}</div>` : ""}
        <div class="card-actions">
          <button class="btn btn-sm ${isActive ? "btn-ghost" : "btn-primary"}" data-action="use" data-name="${escapeHtml(p.name)}">${isActive ? "Re-Apply" : "Use"}</button>
          ${p.source ? `<button class="btn btn-sm btn-ghost" data-action="update" data-name="${escapeHtml(p.name)}">Update</button>` : ""}
          <button class="btn btn-sm btn-ghost" data-action="update-subscriptions" data-name="${escapeHtml(p.name)}"${isActive ? "" : ' disabled title="Activate this profile to update its subscriptions"'}>Refresh Nodes</button>
          <button class="btn btn-sm btn-ghost" data-action="edit" data-name="${escapeHtml(p.name)}">Edit / Replace</button>
          <button class="btn btn-sm btn-danger" data-action="delete" data-name="${escapeHtml(p.name)}">Delete</button>
        </div>
      </div>
    `;
  }).join("");
}

async function loadBackups() {
  try {
    const data = await api("/api/backups");
    state.backups = data.backups || [];
    renderBackups();
  } catch (err) {
    toast(`Load backups failed: ${err.message}`, "err");
  }
}

function renderBackups() {
  const wrap = $("#backup-list");
  if (!state.backups.length) {
    wrap.innerHTML = `<div class="empty-state" style="border:none;">No backups created yet.</div>`;
    return;
  }
  wrap.innerHTML = `
    <table>
      <thead><tr><th>ID</th><th>Profile</th><th>Size</th><th>Created</th><th>Actions</th></tr></thead>
      <tbody>
        ${state.backups.map((b) => `
          <tr>
            <td><code>${escapeHtml(b.id)}</code></td>
            <td>${escapeHtml(b.profile_name)}</td>
            <td>${formatBytes(b.size)}</td>
            <td>${formatTime(b.created_at)}</td>
            <td>
              <div class="row-gap">
                <button class="btn btn-sm btn-ghost" data-backup-action="preview" data-id="${escapeHtml(b.id)}">Preview</button>
                <button class="btn btn-sm btn-primary" data-backup-action="rollback" data-id="${escapeHtml(b.id)}">Rollback</button>
                <button class="btn btn-sm btn-danger" data-backup-action="delete" data-id="${escapeHtml(b.id)}">Delete</button>
              </div>
            </td>
          </tr>
        `).join("")}
      </tbody>
    </table>
  `;
}

async function loadOverride() {
  try {
    const data = await api("/api/override");
    $("#override-editor").value = data.content || "";
  } catch (err) {
    toast(`Load override failed: ${err.message}`, "err");
  }
}

async function loadToggles() {
  try {
    const t = await api("/api/toggles");
    $("#toggle-tun").checked = Boolean(t.tun_enabled);
    $("#toggle-tun-stack").value = t.tun_stack || "mips";
    $("#toggle-tailscale").checked = Boolean(t.tailscale_bypass);
    $("#toggle-lan").checked = Boolean(t.allow_lan);
    $("#toggle-ipv6").checked = Boolean(t.ipv6);
    $("#toggle-mode").value = t.mode || "rule";
    $("#toggle-port").value = t.mixed_port || 7890;

    const sp = t.system_proxy || {};
    const spInput = $("#toggle-sysproxy");
    spInput.disabled = !sp.supported;
    spInput.checked = Boolean(sp.enabled);
    $("#sysproxy-meta").textContent = sp.supported ? "" : "(macOS / Windows only)";
  } catch (err) {
    toast(`Load toggles failed: ${err.message}`, "err");
  }
}

async function loadRules() {
  try {
    const data = await api("/api/rules");
    state.rules = data.rules || [];
    state.ruleNotes = data.notes || {};
    state.policies = data.policies || ["DIRECT", "REJECT", "SELECT"];
    renderRulePolicies();
    renderRules();
    updateLogicPreview();
  } catch (err) {
    toast(`Load rules failed: ${err.message}`, "err");
  }
}

function renderRulePolicies() {
  const sel = $("#rule-policy");
  const prev = sel.value;
  sel.innerHTML = state.policies.map((p) => `<option value="${escapeHtml(p)}">${escapeHtml(p)}</option>`).join("");
  if (prev && state.policies.includes(prev)) {
    sel.value = prev;
  }
}

function extractRulePolicy(rule) {
  const parts = rule.split(",").map((s) => s.trim());
  if (parts.length < 3) return "—";
  const last = parts[parts.length - 1];
  if (last === "no-resolve" && parts.length >= 4) {
    return parts[parts.length - 2];
  }
  return last;
}

function renderRules() {
  const wrap = $("#rules-list");
  if (!state.rules.length) {
    wrap.innerHTML = `<div class="empty-state" style="border:none;">No local rules yet. Add a machine-specific rule above — it will be prepended on top of your profile rules automatically.</div>`;
    return;
  }
  wrap.innerHTML = `
    <table>
      <thead><tr><th style="width:155px;">Type</th><th>Rule</th><th style="width:130px;">Policy</th><th style="width:90px;">Action</th></tr></thead>
      <tbody>
        ${state.rules.map((r) => {
          const rType = (r.split(",")[0] || "RAW").trim();
          const policy = extractRulePolicy(r);
          const note = state.ruleNotes[r] || "";
          const policyBadge = policy === "DIRECT" ? "badge-ok" : (policy === "REJECT" ? "badge-err" : "badge-info");
          return `
            <tr>
              <td><span class="badge badge-muted">${escapeHtml(rType)}</span></td>
              <td>
                <div class="rule-code">${escapeHtml(r)}</div>
                ${note ? `<div class="rule-note"># ${escapeHtml(note)}</div>` : ""}
              </td>
              <td><span class="badge ${policyBadge}">${escapeHtml(policy)}</span></td>
              <td><button class="btn btn-sm btn-danger" data-rule-delete="${escapeHtml(r)}">Delete</button></td>
            </tr>
          `;
        }).join("")}
      </tbody>
    </table>
  `;
}

async function patchToggle(patch, label) {
  try {
    const res = await api("/api/toggles", { method: "PUT", body: JSON.stringify(patch) });
    if (res.applied) {
      notifyApplyResult(res.applied, label);
    } else {
      toast(`${label} updated`);
    }
    await Promise.all([loadToggles(), loadOverride(), loadStatus(), loadRules()]);
  } catch (err) {
    toast(`${label} failed: ${err.message}`, "err");
    loadToggles();
  }
}

function populateSettingsForm(cfg) {
  if (!cfg) return;
  const form = $("#settings-form");
  for (const [k, v] of Object.entries(cfg)) {
    const input = form.elements.namedItem(k);
    if (!input) continue;
    if (input.type === "checkbox") {
      input.checked = Boolean(v);
    } else {
      input.value = v ?? "";
    }
  }
}

function openModal(id) { $(`#${id}`).classList.remove("hidden"); }
function closeModal(id) { $(`#${id}`).classList.add("hidden"); }

// Tab switching
$$(".tab").forEach((btn) => {
  btn.addEventListener("click", () => {
    $$(".tab").forEach((t) => t.classList.remove("active"));
    $$(".panel").forEach((p) => p.classList.remove("active"));
    btn.classList.add("active");
    $(`#tab-${btn.dataset.tab}`).classList.add("active");
  });
});

// Close modals
$$("[data-close]").forEach((btn) => {
  btn.addEventListener("click", () => closeModal(btn.dataset.close));
});

// Top bar actions
$("#btn-reload").addEventListener("click", async () => {
  try {
    await api("/api/reload", { method: "POST" });
    toast("Mihomo hot-reloaded");
    loadStatus();
  } catch (err) {
    toast(`Reload failed: ${err.message}`, "err");
  }
});

$("#btn-update-all").addEventListener("click", async () => {
  try {
    const data = await api("/api/profiles/update-all", { method: "POST" });
    const results = data.results || [];
    if (!results.length) {
      toast("No remote profiles to update", "warn");
      return;
    }
    const failed = results.filter((r) => r.error);
    if (failed.length) {
      toast(`Updated ${results.length - failed.length}/${results.length}; ${failed.length} failed`, "warn");
    } else {
      toast(`Updated ${results.length} remote profile(s)`);
    }
    refreshAll();
  } catch (err) {
    toast(`Update all failed: ${err.message}`, "err");
  }
});

// Add profile modal
$("#btn-add-profile").addEventListener("click", () => {
  $("#form-add").reset();
  syncAddTypeUI();
  openModal("modal-add");
});

// View active running config.yaml
$("#btn-view-active-config").addEventListener("click", async () => {
  try {
    const data = await api("/api/active-config");
    $("#preview-title").textContent = `Running Config: ${data.path}`;
    $("#preview-content").value = data.content || "";
    openModal("modal-preview");
  } catch (err) {
    toast(`Load running config failed: ${err.message}`, "err");
  }
});

$("#btn-copy-preview").addEventListener("click", async () => {
  try {
    await navigator.clipboard.writeText($("#preview-content").value);
    toast("Copied to clipboard");
  } catch (err) {
    toast(`Copy failed: ${err.message}`, "err");
  }
});

function syncAddTypeUI() {
  const isRemote = $("#add-type").value === "remote";
  $("#add-remote-opts").classList.toggle("hidden", !isRemote);
  $("#add-content-wrap").classList.toggle("hidden", isRemote);
}
$("#add-type").addEventListener("change", syncAddTypeUI);

$("#form-add").addEventListener("submit", async (e) => {
  e.preventDefault();
  const fd = new FormData(e.target);
  const payload = {
    name: fd.get("name").trim(),
    type: fd.get("type"),
    source: fd.get("source").trim(),
    content: fd.get("content") || "",
    proxy_mode: fd.get("proxy_mode"),
    user_agent: fd.get("user_agent").trim(),
    auto_update_hours: Number(fd.get("auto_update_hours") || 0),
    activate: fd.get("activate") === "on",
  };
  try {
    const res = await api("/api/profiles", { method: "POST", body: JSON.stringify(payload) });
    closeModal("modal-add");
    if (res.applied) {
      notifyApplyResult(res.applied, "Added & applied");
    } else {
      toast(`Added profile ${payload.name}`);
    }
    refreshAll();
  } catch (err) {
    toast(`Add failed: ${err.message}`, "err");
  }
});

// Profile card actions
$("#profile-list").addEventListener("click", async (e) => {
  const btn = e.target.closest("button[data-action]");
  if (!btn) return;
  const { action, name } = btn.dataset;
  btn.disabled = true;
  try {
    if (action === "use") {
      const res = await api(`/api/profiles/${encodeURIComponent(name)}/use`, { method: "POST" });
      notifyApplyResult(res, "Activated");
      refreshAll();
    } else if (action === "update") {
      const res = await api(`/api/profiles/${encodeURIComponent(name)}/update`, { method: "POST" });
      if (res.applied) {
        notifyApplyResult(res.applied, res.changed ? "Updated & applied" : "Re-applied");
      } else {
        toast(`Profile ${name} ${res.changed ? "updated" : "already up to date"}`);
      }
      refreshAll();
    } else if (action === "update-subscriptions") {
      const res = await api(`/api/profiles/${encodeURIComponent(name)}/subscriptions/update`, { method: "POST" });
      const updated = `Updated ${res.updated} subscription(s)`;
      if (res.failed?.length) {
        toast(`${updated}. Failed: ${res.failed.join(", ")}`, res.updated ? "warn" : "err");
      } else if (res.updated) {
        toast(updated);
      } else {
        toast("No HTTP subscriptions to update", "warn");
      }
    } else if (action === "edit") {
      const data = await api(`/api/profiles/${encodeURIComponent(name)}`);
      const form = $("#form-edit");
      $("#edit-modal-title").textContent = `Edit / Replace: ${name}`;
      form.elements.namedItem("name").value = data.profile.name;
      form.elements.namedItem("type").value = data.profile.type;
      form.elements.namedItem("proxy_mode").value = data.profile.proxy_mode || "auto";
      form.elements.namedItem("source").value = data.profile.source || "";
      form.elements.namedItem("auto_update_hours").value = data.profile.auto_update_hours || 0;
      form.elements.namedItem("user_agent").value = data.profile.user_agent || "";
      form.elements.namedItem("content").value = data.content || "";
      openModal("modal-edit");
    } else if (action === "delete") {
      if (!confirm(`Delete profile "${name}"?`)) return;
      const force = name === state.activeProfile ? "?force=true" : "";
      await api(`/api/profiles/${encodeURIComponent(name)}${force}`, { method: "DELETE" });
      toast(`Deleted profile ${name}`);
      refreshAll();
    }
  } catch (err) {
    const label = action === "update-subscriptions" ? "Update subscriptions" : action;
    toast(`${label} failed: ${err.message}`, "err");
  } finally {
    btn.disabled = false;
  }
});

// Edit / Replace profile submit (save YAML content)
$("#form-edit").addEventListener("submit", async (e) => {
  e.preventDefault();
  const fd = new FormData(e.target);
  const name = fd.get("name");
  const payload = {
    type: fd.get("type"),
    source: fd.get("source").trim(),
    proxy_mode: fd.get("proxy_mode"),
    user_agent: fd.get("user_agent").trim(),
    auto_update_hours: Number(fd.get("auto_update_hours") || 0),
    content: fd.get("content"),
  };
  try {
    const res = await api(`/api/profiles/${encodeURIComponent(name)}`, {
      method: "PUT",
      body: JSON.stringify(payload),
    });
    closeModal("modal-edit");
    if (res.applied) {
      notifyApplyResult(res.applied, "Replaced & applied");
    } else {
      toast(`Saved profile ${name}`);
    }
    refreshAll();
  } catch (err) {
    toast(`Save failed: ${err.message}`, "err");
  }
});

// Replace from Source URL / Local file path
$("#btn-replace-from-source").addEventListener("click", async () => {
  const form = $("#form-edit");
  const name = form.elements.namedItem("name").value;
  const source = form.elements.namedItem("source").value.trim();
  if (!source) {
    toast("Please enter a Source URL or local file path", "warn");
    return;
  }
  const payload = {
    type: form.elements.namedItem("type").value,
    source,
    proxy_mode: form.elements.namedItem("proxy_mode").value,
    user_agent: form.elements.namedItem("user_agent").value.trim(),
    auto_update_hours: Number(form.elements.namedItem("auto_update_hours").value || 0),
  };
  try {
    const res = await api(`/api/profiles/${encodeURIComponent(name)}`, {
      method: "PUT",
      body: JSON.stringify(payload),
    });
    closeModal("modal-edit");
    if (res.applied) {
      notifyApplyResult(res.applied, "Replaced from source & applied");
    } else {
      toast(`Replaced ${name} from source`);
    }
    refreshAll();
  } catch (err) {
    toast(`Replace from source failed: ${err.message}`, "err");
  }
});

// Override actions
async function saveOverride(apply) {
  try {
    const res = await api("/api/override", {
      method: "PUT",
      body: JSON.stringify({ content: $("#override-editor").value, apply }),
    });
    if (res.applied) {
      notifyApplyResult(res.applied, "Saved override & applied");
    } else {
      toast("Saved override.yaml");
    }
    refreshAll();
  } catch (err) {
    toast(`Save override failed: ${err.message}`, "err");
  }
}
$("#btn-save-override").addEventListener("click", () => saveOverride(false));
$("#btn-save-apply-override").addEventListener("click", () => saveOverride(true));

// Local Rules handlers
const rulePlaceholders = {
  "DOMAIN-SUFFIX": "example.com",
  "DOMAIN": "sub.example.com",
  "DOMAIN-KEYWORD": "openai",
  "IP-CIDR": "192.168.1.0/24",
  "IP-CIDR6": "fd7a:115c:a1e0::/48",
  "PROCESS-NAME": "curl",
  "DST-PORT": "41641",
  "NETWORK": "UDP",
  "RULE-SET": "Google",
  "RAW": "AND,((NETWORK,UDP),(DST-PORT,443)),REJECT",
};

const subConditionTypes = [
  "NETWORK",
  "DST-PORT",
  "DOMAIN-SUFFIX",
  "DOMAIN",
  "DOMAIN-KEYWORD",
  "PROCESS-NAME",
  "IP-CIDR",
  "IP-CIDR6",
  "RULE-SET",
];

function isLogicType(t) {
  return t === "AND" || t === "OR" || t === "NOT";
}

function addLogicConditionRow(defaultType = "NETWORK", defaultVal = "") {
  const row = document.createElement("div");
  row.className = "logic-cond-row";
  row.innerHTML = `
    <select class="cond-type">
      ${subConditionTypes.map((t) => `<option value="${t}" ${t === defaultType ? "selected" : ""}>${t}</option>`).join("")}
    </select>
    <input class="cond-value" type="text" placeholder="${rulePlaceholders[defaultType] || "value"}" value="${escapeHtml(defaultVal)}" />
    <button type="button" class="btn-icon cond-remove" title="Remove">✕</button>
  `;
  const sel = row.querySelector(".cond-type");
  const inp = row.querySelector(".cond-value");
  sel.addEventListener("change", () => {
    inp.placeholder = rulePlaceholders[sel.value] || "value";
    updateLogicPreview();
  });
  inp.addEventListener("input", updateLogicPreview);
  row.querySelector(".cond-remove").addEventListener("click", () => {
    row.remove();
    updateLogicPreview();
  });
  $("#logic-conditions").appendChild(row);
  updateLogicPreview();
}

function collectLogicConditions() {
  return Array.from($$("#logic-conditions .logic-cond-row")).map((row) => ({
    type: row.querySelector(".cond-type").value,
    value: row.querySelector(".cond-value").value.trim(),
  }));
}

function updateLogicPreview() {
  const t = $("#rule-type").value;
  if (!isLogicType(t)) return;
  const policy = $("#rule-policy").value || "DIRECT";
  const conds = collectLogicConditions()
    .map((c) => `(${c.type},${c.value || "..."})`)
    .join(",");
  $("#logic-preview").textContent = `${t},(${conds}),${policy}`;
}

function syncRuleBuilderUI() {
  const t = $("#rule-type").value;
  const logic = isLogicType(t);
  $("#rule-value").placeholder = rulePlaceholders[t] || "value";
  $("#rule-value").classList.toggle("hidden", logic);
  $("#rule-policy").classList.toggle("hidden", t === "RAW");
  $("#rule-noresolve-wrap").classList.toggle("hidden", t !== "IP-CIDR" && t !== "IP-CIDR6");
  $("#logic-builder").classList.toggle("hidden", !logic);
  $("#btn-add-condition").classList.toggle("hidden", t === "NOT");

  if (logic) {
    const existing = $$("#logic-conditions .logic-cond-row");
    if (t === "NOT") {
      while ($("#logic-conditions").children.length > 1) {
        $("#logic-conditions").lastElementChild.remove();
      }
      if ($("#logic-conditions").children.length === 0) {
        addLogicConditionRow("DST-PORT", "22");
      }
    } else if (existing.length < 2) {
      if (existing.length === 0) {
        addLogicConditionRow("NETWORK", "UDP");
        addLogicConditionRow("DST-PORT", "443");
      } else {
        addLogicConditionRow("DST-PORT", "");
      }
    }
    updateLogicPreview();
  }
}
$("#rule-type").addEventListener("change", syncRuleBuilderUI);
$("#rule-policy").addEventListener("change", updateLogicPreview);
$("#btn-add-condition").addEventListener("click", () => addLogicConditionRow("DOMAIN-SUFFIX", ""));
syncRuleBuilderUI();

$("#form-add-rule").addEventListener("submit", async (e) => {
  e.preventDefault();
  const rType = $("#rule-type").value;
  const payload = {
    type: rType,
    value: $("#rule-value").value.trim(),
    policy: $("#rule-policy").value,
    no_resolve: $("#rule-noresolve").checked,
    note: $("#rule-note").value.trim(),
  };
  if (isLogicType(rType)) {
    payload.conditions = collectLogicConditions();
  }
  try {
    const res = await api("/api/rules", { method: "POST", body: JSON.stringify(payload) });
    $("#rule-value").value = "";
    $("#rule-note").value = "";
    if (res.applied) {
      notifyApplyResult(res.applied, "Added rule");
    } else {
      toast(`Added rule: ${res.rule}`);
    }
    refreshAll();
  } catch (err) {
    toast(`Add rule failed: ${err.message}`, "err");
  }
});

$("#rules-list").addEventListener("click", async (e) => {
  const btn = e.target.closest("button[data-rule-delete]");
  if (!btn) return;
  const rule = btn.dataset.ruleDelete;
  btn.disabled = true;
  try {
    const res = await api("/api/rules", { method: "DELETE", body: JSON.stringify({ rule }) });
    if (res.applied) {
      notifyApplyResult(res.applied, "Removed rule");
    } else {
      toast(`Removed rule`);
    }
    refreshAll();
  } catch (err) {
    toast(`Delete rule failed: ${err.message}`, "err");
  } finally {
    btn.disabled = false;
  }
});

// Quick toggles handlers
$("#toggle-tun").addEventListener("change", (e) => patchToggle({ tun_enabled: e.target.checked }, "TUN mode"));
$("#toggle-tun-stack").addEventListener("change", (e) => patchToggle({ tun_stack: e.target.value }, "TUN stack"));
$("#toggle-tailscale").addEventListener("change", (e) => patchToggle({ tailscale_bypass: e.target.checked }, "Tailscale bypass"));
$("#toggle-sysproxy").addEventListener("change", (e) => patchToggle({ system_proxy: e.target.checked }, "System proxy"));
$("#toggle-lan").addEventListener("change", (e) => patchToggle({ allow_lan: e.target.checked }, "Allow LAN"));
$("#toggle-ipv6").addEventListener("change", (e) => patchToggle({ ipv6: e.target.checked }, "IPv6"));
$("#toggle-mode").addEventListener("change", (e) => patchToggle({ mode: e.target.value }, "Proxy mode"));
$("#btn-apply-port").addEventListener("click", () => {
  const port = Number($("#toggle-port").value);
  if (!port || port < 1 || port > 65535) {
    toast("Port must be between 1 and 65535", "warn");
    return;
  }
  patchToggle({ mixed_port: port }, "Mixed port");
});

// Backup actions
$("#btn-rollback-latest").addEventListener("click", async () => {
  if (!confirm("Rollback to the latest backup?")) return;
  try {
    const res = await api("/api/backups/latest/rollback", { method: "POST" });
    notifyApplyResult(res, "Rolled back");
    refreshAll();
  } catch (err) {
    toast(`Rollback failed: ${err.message}`, "err");
  }
});

$("#backup-list").addEventListener("click", async (e) => {
  const btn = e.target.closest("button[data-backup-action]");
  if (!btn) return;
  const { backupAction, id } = btn.dataset;
  try {
    if (backupAction === "preview") {
      const data = await api(`/api/backups/${encodeURIComponent(id)}`);
      $("#preview-title").textContent = `Backup: ${id}`;
      $("#preview-content").value = data.content || "";
      openModal("modal-preview");
    } else if (backupAction === "rollback") {
      if (!confirm(`Restore backup "${id}"?`)) return;
      const res = await api(`/api/backups/${encodeURIComponent(id)}/rollback`, { method: "POST" });
      notifyApplyResult(res, "Rolled back");
      refreshAll();
    } else if (backupAction === "delete") {
      if (!confirm(`Delete backup "${id}"?`)) return;
      await api(`/api/backups/${encodeURIComponent(id)}`, { method: "DELETE" });
      toast(`Deleted backup ${id}`);
      refreshAll();
    }
  } catch (err) {
    toast(`${backupAction} failed: ${err.message}`, "err");
  }
});

// Settings save
$("#btn-save-settings").addEventListener("click", async () => {
  const form = $("#settings-form");
  const payload = {
    mihomo_binary: form.elements.namedItem("mihomo_binary").value.trim(),
    work_dir: form.elements.namedItem("work_dir").value.trim(),
    target_config: form.elements.namedItem("target_config").value.trim(),
    api_url: form.elements.namedItem("api_url").value.trim(),
    secret: form.elements.namedItem("secret").value,
    webui_url: form.elements.namedItem("webui_url").value.trim(),
    listen_addr: form.elements.namedItem("listen_addr").value.trim(),
    proxy_url: form.elements.namedItem("proxy_url").value.trim(),
    user_agent: form.elements.namedItem("user_agent").value.trim(),
    max_backups: Number(form.elements.namedItem("max_backups").value || 10),
    validate_on_apply: form.elements.namedItem("validate_on_apply").checked,
    reload_on_apply: form.elements.namedItem("reload_on_apply").checked,
  };
  try {
    await api("/api/settings", { method: "PUT", body: JSON.stringify(payload) });
    toast("Settings saved");
    loadStatus();
  } catch (err) {
    toast(`Save settings failed: ${err.message}`, "err");
  }
});

refreshAll();
