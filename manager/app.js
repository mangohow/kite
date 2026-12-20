const TOKEN = new URLSearchParams(location.hash.slice(1) || location.search.slice(1)).get("token") || "";
const $ = (sel) => document.querySelector(sel);
const esc = (s) =>
  String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

const ICONS = {
  db: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><ellipse cx="12" cy="5.5" rx="7.5" ry="3"/><path d="M4.5 5.5v6c0 1.7 3.4 3 7.5 3s7.5-1.3 7.5-3v-6"/><path d="M4.5 11.5v6c0 1.7 3.4 3 7.5 3s7.5-1.3 7.5-3v-6"/></svg>',
  zap: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M13 3 5 13.5h5L10 21l8-10.5h-5z"/></svg>',
  puzzle:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M10 4a2 2 0 1 1 4 0v1h3a1 1 0 0 1 1 1v3h1a2 2 0 1 1 0 4h-1v3a1 1 0 0 1-1 1h-3v-1a2 2 0 1 0-4 0v1H7a1 1 0 0 1-1-1v-3H5a2 2 0 1 1 0-4h1V6a1 1 0 0 1 1-1h3z"/></svg>',
  docker:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="10.5" width="4" height="4" rx="0.6"/><rect x="8" y="10.5" width="4" height="4" rx="0.6"/><rect x="13" y="10.5" width="4" height="4" rx="0.6"/><rect x="8" y="5.8" width="4" height="4" rx="0.6"/><path d="M2 15.5c2.2 2.6 6 3.6 10.2 3.3 4.3-.3 7-2.2 8.8-5.2-1.3-.7-2.7-.7-3.8-.3-.3-1.4-1.1-2.4-2.1-3.1"/></svg>',
};

function pluginLook(id) {
  if (id === "mysql") return { cls: "mysql", icon: ICONS.db };
  if (id === "redis") return { cls: "redis", icon: ICONS.zap };
  if (id === "docker") return { cls: "docker", icon: ICONS.docker };
  return { cls: "puzzle", icon: ICONS.puzzle };
}

async function api(path, body, method) {
  const opts = { method: method || (body !== undefined ? "POST" : "GET"), headers: { "X-Kite-Token": TOKEN } };
  if (body !== undefined) {
    opts.headers["Content-Type"] = "application/json";
    opts.body = JSON.stringify(body);
  }
  const res = await fetch(path, opts);
  let data = null;
  try {
    data = await res.json();
  } catch {}
  if (!res.ok) throw new Error((data && data.error) || "请求失败：" + res.status);
  return data;
}

let toastTimer;
function toast(msg, isError) {
  const el = $("#toast");
  el.textContent = msg;
  el.className = "toast" + (isError ? " error" : "");
  el.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => (el.hidden = true), 3200);
}

let installed = [];
let market = [];
let devLinks = {};

const SOURCE_LABEL = {
  bundled: "内置",
  market: "插件市场",
  upload: "本地上传",
  manual: "手动放置",
  rollback: "回滚恢复",
  dev: "本地开发",
};

// 与后端 versionNewer 一致：比较 x.y.z，a 比 b 新返回 true
function parseVer(v) {
  return String(v || "")
    .replace(/^v/i, "")
    .split(/[-+]/)[0]
    .split(".")
    .map((n) => parseInt(n, 10) || 0)
    .slice(0, 3);
}
function newer(a, b) {
  const pa = parseVer(a);
  const pb = parseVer(b);
  for (let i = 0; i < 3; i++) {
    if ((pa[i] || 0) !== (pb[i] || 0)) return (pa[i] || 0) > (pb[i] || 0);
  }
  return false;
}
function sameVer(a, b) {
  const pa = parseVer(a);
  const pb = parseVer(b);
  return pa[0] === pb[0] && pa[1] === pb[1] && pa[2] === pb[2];
}

function renderInstalled() {
  $("#installedCount").textContent = installed.length ? `${installed.length} 个` : "";
  const el = $("#installedList");
  if (!installed.length) {
    el.innerHTML = `<div class="empty-market" style="border-style:dashed">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M10 4a2 2 0 1 1 4 0v1h3a1 1 0 0 1 1 1v3h1a2 2 0 1 1 0 4h-1v3a1 1 0 0 1-1 1h-3v-1a2 2 0 1 0-4 0v1H7a1 1 0 0 1-1-1v-3H5a2 2 0 1 1 0-4h1V6a1 1 0 0 1 1-1h3z"/></svg>
      <b>没有安装插件</b><span>点「恢复出厂插件」，或从市场 / 本地 zip 安装</span>
    </div>`;
    return;
  }
  el.innerHTML = installed
    .map((p) => {
      const look = pluginLook(p.id);
      const perms = (p.permissions || []).join(" · ") || "无";
      const off = !!p.disabled;
      const incompatible = !!p.incompatible;
      const hasSettings = (p.settings || []).length > 0;
      const consent = p.consent || "approved";
      const consentTag =
        consent === "pending"
          ? `<span class="tag consent">待授权</span>`
          : consent === "denied"
            ? `<span class="tag denied">已拒绝</span>`
            : "";
      const incompatibleTag = incompatible
        ? `<span class="tag warn">需 Kite ≥ ${esc(p.minAppVersion || "")}</span>`
        : "";
      const openLabel = incompatible ? "版本不兼容" : consent === "approved" ? "打开" : consent === "denied" ? "重新授权" : "授权并打开";
      const sourceLabel = SOURCE_LABEL[p.source] || p.source || "";
      const sourceTag = sourceLabel ? `<span class="tag src">来源 ${esc(sourceLabel)}</span>` : "";
      const devTag = p.dev ? `<span class="tag dev">本地开发</span>` : "";
      const rollbackBtn = p.canRollback ? `<button class="btn small" data-rollback="${esc(p.id)}" title="切换到上一历史版本（当前版本会先备份）">回滚</button>` : "";
      const removeLabel = p.dev ? "解除绑定" : "卸载";
      const iconHTML = p.icon
        ? `<span class="plug-icon has-img ${look.cls}${off ? " off" : ""}"><img src="${esc(p.icon)}" alt="" /></span>`
        : `<span class="plug-icon ${look.cls}${off ? " off" : ""}">${look.icon}</span>`;
      return `
    <div class="plugin-card${off || incompatible ? " is-off" : ""}">
      ${iconHTML}
      <div class="plug-main">
        <div class="plug-title">
          <b>${esc(p.name || p.id)}</b>
          <span class="ver">v${esc(p.version || "0.0.0")}</span>
          <span class="pid">${esc(p.id)}</span>
          ${off ? `<span class="tag off">已禁用</span>` : consentTag}${incompatibleTag}${devTag}
        </div>
        <div class="plug-desc">${esc(p.description || "")}</div>
        <div class="plug-meta">
          <span class="tag perm">权限 ${esc(perms)}</span>
          <span class="tag">${(p.commands || []).length} 个命令</span>
          ${hasSettings ? `<span class="tag">${(p.settings || []).length} 项设置</span>` : ""}
          ${p.author ? `<span class="tag author">by ${esc(p.author)}</span>` : ""}
          ${sourceTag}
        </div>
        ${p.dev && p.devDir ? `<div class="dev-path" title="${esc(p.devDir)}">${esc(p.devDir)}</div>` : ""}
      </div>
      <div class="plug-actions">
        ${p.homepage ? `<button class="btn small ghost" data-homepage="${esc(p.homepage)}" title="${esc(p.homepage)}">主页</button>` : ""}
        ${hasSettings ? `<button class="btn small" data-settings="${esc(p.id)}">设置</button>` : ""}
        <button class="btn small" data-open="${esc(p.id)}" ${off || incompatible ? "disabled" : ""}>${openLabel}</button>
        <button class="btn small" data-toggle="${esc(p.id)}" data-disabled="${off ? "1" : "0"}" ${incompatible ? "disabled" : ""}>${off ? "启用" : "禁用"}</button>
        ${rollbackBtn}
        <button class="btn small danger" data-uninstall="${esc(p.id)}">${removeLabel}</button>
      </div>
    </div>`;
    })
    .join("");
}

function renderMarket() {
  const el = $("#marketList");
  if (!market.length) {
    el.innerHTML = `<div class="empty-market">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M4 8.5 12 4l8 4.5v7L12 20l-8-4.5z"/><path d="M4 8.5 12 13l8-4.5M12 13v7"/></svg>
      <b>市场里还没有插件</b><span>检查 registry 地址，或从本地 zip 安装</span>
    </div>`;
    return;
  }
  const map = new Map(installed.map((p) => [p.id, p]));
  el.innerHTML = market
    .map((m) => {
      const cur = map.get(m.id);
      const hasUpdate = !!cur && newer(m.version, cur.version);
      const upToDate = !!cur && (sameVer(m.version, cur.version) || !hasUpdate);
      const incompatible = m.incompatible === true;
      const label = !cur ? "安装" : hasUpdate ? `更新到 v${esc(m.version)}` : "已安装";
      const disabled = upToDate || incompatible ? "disabled" : "";
      const look = pluginLook(m.id);
      const installIcon = windowInstalledIcon(m.id);
      const iconHTML = installIcon
        ? `<span class="plug-icon has-img ${look.cls}"><img src="${esc(installIcon)}" alt="" /></span>`
        : `<span class="plug-icon ${look.cls}">${look.icon}</span>`;
      return `
      <div class="plugin-card${hasUpdate ? " has-update" : ""}">
        ${iconHTML}
        <div class="plug-main">
          <div class="plug-title">
            <b>${esc(m.name || m.id)}</b>
            <span class="ver">v${esc(m.version || "")}</span>
            <span class="pid">${esc(m.id)}</span>
            ${hasUpdate ? `<span class="tag upd">发现更新</span>` : ""}
            ${m.incompatible ? `<span class="tag warn">需 Kite ≥ ${esc(m.minAppVersion || "")}</span>` : ""}
          </div>
          <div class="plug-desc">${esc(m.description || "")}</div>
          <div class="plug-meta">
            <span class="tag perm">权限 ${esc((m.permissions || []).join(" · ") || "未声明")}</span>
            ${cur ? `<span class="tag">已安装 v${esc(cur.version || "0.0.0")}</span>` : ""}
            ${m.author ? `<span class="tag author">by ${esc(m.author)}</span>` : ""}
            ${cur && cur.source ? `<span class="tag src">来源 ${esc(SOURCE_LABEL[cur.source] || cur.source)}</span>` : ""}
          </div>
        </div>
        <div class="plug-actions">
          <button class="btn small ${hasUpdate || !cur ? "primary" : ""}" data-install="${esc(m.id)}" ${disabled}>${label}</button>
        </div>
      </div>`;
    })
    .join("");
  updateAllButton();
}

// windowInstalledIcon 返回已安装插件快照里的自定义图标 data URL（市场条目本身不带图标数据）。
function windowInstalledIcon(id) {
  const p = installed.find((x) => x.id === id);
  return (p && p.icon) || "";
}

function updatableMarketIds() {
  const map = new Map(installed.map((p) => [p.id, p]));
  return market
    .filter((m) => {
      const cur = map.get(m.id);
      return cur && newer(m.version, cur.version) && !m.incompatible;
    })
    .map((m) => m.id);
}

function updateAllButton() {
  const btn = $("#btnMarketUpdateAll");
  const ids = updatableMarketIds();
  btn.hidden = ids.length === 0;
  btn.textContent = ids.length > 1 ? `全部更新（${ids.length}）` : "更新";
}

async function loadInstalled() {
  try {
    const r = await api("/api/plugins");
    installed = r.plugins || [];
    $("#pluginsDir").textContent = r.dir ? r.dir : "";
  } catch (e) {
    toast(e.message, true);
  }
  renderInstalled();
  renderMarket();
}

async function refreshMarket() {
  const el = $("#marketList");
  el.innerHTML = `<div class="empty-market"><b>正在拉取市场…</b></div>`;
  try {
    const r = await api("/api/market/list");
    market = r.plugins || [];
  } catch (e) {
    market = [];
    el.innerHTML = `<div class="empty-market"><b>无法加载市场</b><span>${esc(e.message)}</span></div>`;
    return;
  }
  renderMarket();
}

async function installMarketPlugin(id, opts = {}) {
  const m = market.find((x) => x.id === id);
  if (!m) return false;
  const btn = document.querySelector(`[data-install="${id}"]`);
  if (btn) btn.disabled = true;
  try {
    const r = await api("/api/market/install", {
      id: m.id,
      name: m.name || "",
      version: m.version || "",
      description: m.description || "",
      author: m.author || "",
      permissions: m.permissions || [],
      minAppVersion: m.minAppVersion || "",
      downloadUrl: m.downloadUrl,
      sha256: m.sha256 || "",
      signature: m.signature || "",
    });
    if (!opts.quiet) {
      toast(`已更新 ${m.name || r.installed} 到 v${r.version || ""}，首次打开需确认权限`);
    }
    return true;
  } catch (e) {
    toast(e.message, true);
    return false;
  } finally {
    if (btn) btn.disabled = false;
  }
}

async function uploadZip(file) {
  if (!file) return;
  const fd = new FormData();
  fd.append("file", file);
  try {
    const res = await fetch("/api/market/install-upload", {
      method: "POST",
      headers: { "X-Kite-Token": TOKEN },
      body: fd,
    });
    const data = await res.json();
    if (!res.ok) throw new Error(data.error || "安装失败");
    toast(`已安装 ${data.installed} v${data.version || ""}，首次打开需确认权限`);
    await loadInstalled();
    if ($("#marketUrl").value.trim()) await refreshMarket();
  } catch (err) {
    toast(err.message, true);
  }
}

$("#installedList").addEventListener("click", async (e) => {
  const setBtn = e.target.closest("[data-settings]");
  if (setBtn) {
    await openSettings(setBtn.dataset.settings);
    return;
  }
  const homeBtn = e.target.closest("[data-homepage]");
  if (homeBtn) {
    try {
      await api("/api/shell/open-external", { url: homeBtn.dataset.homepage });
    } catch (err) {
      toast(err.message, true);
    }
    return;
  }
  const openBtn = e.target.closest("[data-open]");
  if (openBtn) {
    try {
      const r = await api("/api/plugins/open", { id: openBtn.dataset.open });
      if (r && r.consentRequired) toast("请在弹出的窗口中确认插件权限");
    } catch (err) {
      toast(err.message, true);
    }
    return;
  }
  const toggleBtn = e.target.closest("[data-toggle]");
  if (toggleBtn) {
    const id = toggleBtn.dataset.toggle;
    const next = toggleBtn.dataset.disabled !== "1";
    try {
      await api("/api/plugins/disable", { id, disabled: next });
      toast((next ? "已禁用 " : "已启用 ") + id);
      await loadInstalled();
    } catch (err) {
      toast(err.message, true);
    }
    return;
  }
  const rollBtn = e.target.closest("[data-rollback]");
  if (rollBtn) {
    const id = rollBtn.dataset.rollback;
    if (!confirm(`把插件「${id}」回滚到上一历史版本？\n当前版本会先备份，再次回滚可切回来。`)) return;
    try {
      const r = await api("/api/plugins/rollback", { id });
      toast(`已回滚 ${id} 到 v${r.version}`);
      await loadInstalled();
      if ($("#marketUrl").value.trim()) await refreshMarket();
    } catch (err) {
      toast(err.message, true);
    }
    return;
  }
  const delBtn = e.target.closest("[data-uninstall]");
  if (delBtn) {
    const id = delBtn.dataset.uninstall;
    const p = installed.find((x) => x.id === id);
    const isDev = p && p.dev;
    if (!confirm(isDev ? `解除插件「${id}」的本地开发绑定？不会删除源码目录。` : `卸载插件「${id}」？会删除插件目录 ${id}/`)) return;
    try {
      const r = await api("/api/plugins/uninstall", { id });
      toast(r.unlinked ? "已解除本地开发绑定 " + id : "已卸载 " + id);
      await loadInstalled();
      await loadDevLinks();
    } catch (err) {
      toast(err.message, true);
    }
  }
});

// 全部更新：依次安装所有有新版本的市场插件
$("#btnMarketUpdateAll").addEventListener("click", async () => {
  const ids = updatableMarketIds();
  if (!ids.length) return;
  const btn = $("#btnMarketUpdateAll");
  btn.disabled = true;
  let ok = 0;
  for (const id of ids) {
    const m = market.find((x) => x.id === id);
    btn.textContent = `正在更新 ${m ? m.name || id : id}…`;
    if (await installMarketPlugin(id, { quiet: true })) ok++;
    await loadInstalled();
  }
  btn.disabled = false;
  await refreshMarket();
  toast(ok === ids.length ? `已更新 ${ok} 个插件` : `更新完成 ${ok}/${ids.length}，失败的插件已保留原版本`);
});

// ---------- 本地开发目录绑定 ----------
async function loadDevLinks() {
  try {
    const r = await api("/api/plugins/dev-links");
    devLinks = r.links || {};
  } catch {
    devLinks = {};
  }
  const el = $("#devList");
  const ids = Object.keys(devLinks);
  el.hidden = ids.length === 0;
  el.innerHTML = ids
    .map(
      (id) => `
    <div class="dev-row">
      <code>${esc(id)}</code>
      <span title="${esc(devLinks[id])}">${esc(devLinks[id])}</span>
      <button class="btn small ghost" data-unlink="${esc(id)}">解除</button>
    </div>`,
    )
    .join("");
}

$("#btnBindDev").addEventListener("click", async () => {
  const id = $("#devId").value.trim();
  const dir = $("#devDir").value.trim();
  if (!id || !dir) {
    toast("请填写插件 id 与本地源码目录", true);
    return;
  }
  const btn = $("#btnBindDev");
  btn.disabled = true;
  try {
    await api("/api/plugins/dev-links", { id, dir });
    toast(`已绑定 ${id} → ${dir}，保存修改即热加载`);
    await loadDevLinks();
    await loadInstalled();
  } catch (e) {
    toast(e.message, true);
  } finally {
    btn.disabled = false;
  }
});

$("#devList").addEventListener("click", async (e) => {
  const btn = e.target.closest("[data-unlink]");
  if (!btn) return;
  try {
    await api("/api/plugins/dev-links", { id: btn.dataset.unlink, dir: "" });
    toast("已解除本地开发绑定 " + btn.dataset.unlink);
    await loadDevLinks();
    await loadInstalled();
  } catch (err) {
    toast(err.message, true);
  }
});

$("#marketList").addEventListener("click", async (e) => {
  const btn = e.target.closest("[data-install]");
  if (!btn || btn.disabled) return;
  const ok = await installMarketPlugin(btn.dataset.install, { quiet: false });
  if (ok) {
    await loadInstalled();
    if ($("#marketUrl").value.trim()) await refreshMarket();
  }
});

$("#btnReload").addEventListener("click", async () => {
  try {
    await api("/api/plugins/reload", {});
    await loadInstalled();
    toast("已重新扫描插件目录");
  } catch (e) {
    toast(e.message, true);
  }
});

$("#btnReset").addEventListener("click", async () => {
  if (!confirm("用出厂版本覆盖内置插件（MySQL / Redis）？同名目录会被覆盖，已安装的其他插件不受影响。")) return;
  try {
    await api("/api/plugins/reset-bundled", {});
    await loadInstalled();
    toast("已恢复出厂插件");
  } catch (e) {
    toast(e.message, true);
  }
});

$("#btnSaveMarket").addEventListener("click", async () => {
  try {
    const keys = $("#marketKeys").value
      .split(/[\s,，]+/)
      .map((s) => s.trim())
      .filter(Boolean);
    const r = await api("/api/market/config", { marketUrl: $("#marketUrl").value.trim(), trustedKeys: keys });
    $("#marketKeys").value = (r.trustedKeys || []).join(", ");
    toast("已保存市场设置");
    if ($("#marketUrl").value.trim()) refreshMarket();
  } catch (e) {
    toast(e.message, true);
  }
});

$("#btnMarketRefresh").addEventListener("click", refreshMarket);

$("#fileInput").addEventListener("change", async (e) => {
  const file = e.target.files && e.target.files[0];
  await uploadZip(file);
  e.target.value = "";
});

const dz = $("#dropzone");
["dragenter", "dragover"].forEach((ev) =>
  dz.addEventListener(ev, (e) => {
    e.preventDefault();
    dz.classList.add("over");
  }),
);
["dragleave", "drop"].forEach((ev) =>
  dz.addEventListener(ev, (e) => {
    e.preventDefault();
    dz.classList.remove("over");
  }),
);
dz.addEventListener("drop", (e) => {
  const file = e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files[0];
  if (file) uploadZip(file);
});

// ---------- 插件设置（由 plugin.json 的 settings schema 渲染） ----------
let settingsPluginId = null;

function settingFieldHTML(s, value, secretsSet) {
  const key = esc(s.key);
  const id = "set-" + key;
  const label = esc(s.label || s.key);
  const type = String(s.type || "string").toLowerCase();
  const desc = s.description ? `<div class="field-hint">${esc(s.description)}</div>` : "";
  const ph = s.placeholder || "";
  if (type === "boolean") {
    return `<label class="field-check">
      <input type="checkbox" id="${id}" data-key="${key}" data-type="boolean" ${value ? "checked" : ""} />
      <span><b>${label}</b>${s.description ? `<em>${esc(s.description)}</em>` : ""}</span>
    </label>`;
  }
  if (type === "select") {
    const opts = (s.options || [])
      .map((o) => {
        const v = typeof o.value === "string" ? o.value : String(o.value);
        const sel = String(value ?? "") === v ? " selected" : "";
        return `<option value="${esc(v)}"${sel}>${esc(o.label ?? v)}</option>`;
      })
      .join("");
    return `<div class="field"><label for="${id}">${label}</label><select id="${id}" data-key="${key}" data-type="select">${opts}</select>${desc}</div>`;
  }
  if (type === "text") {
    return `<div class="field"><label for="${id}">${label}</label><textarea id="${id}" data-key="${key}" data-type="text" rows="3" placeholder="${esc(ph)}">${esc(value ?? "")}</textarea>${desc}</div>`;
  }
  const isPw = type === "password";
  const saved = isPw && (secretsSet || []).includes(s.key);
  const placeholder = isPw && saved ? "已保存（留空表示不修改）" : ph || (isPw ? "敏感信息会加密保存" : "");
  const inputType = isPw ? "password" : type === "number" ? "number" : "text";
  return `<div class="field"><label for="${id}">${label}</label><input id="${id}" type="${inputType}" data-key="${key}" data-type="${esc(type)}" value="${esc(value ?? "")}" placeholder="${esc(placeholder)}" spellcheck="false" autocomplete="off" />${desc}</div>`;
}

async function openSettings(id) {
  try {
    const r = await api("/api/plugins/settings?id=" + encodeURIComponent(id));
    settingsPluginId = id;
    $("#settingsTitle").textContent = "设置 · " + (r.name || id);
    $("#settingsSub").textContent = "由 plugin.json 的 settings 声明 · 保存在本机插件数据目录";
    const schema = r.schema || [];
    const values = r.values || {};
    $("#settingsForm").innerHTML = schema.length
      ? schema.map((s) => settingFieldHTML(s, values[s.key], r.secretsSet || [])).join("")
      : `<div class="empty-market"><b>该插件没有可配置项</b></div>`;
    $("#settingsModal").hidden = false;
  } catch (e) {
    toast(e.message, true);
  }
}

function collectSettings() {
  const values = {};
  for (const el of document.querySelectorAll("#settingsForm [data-key]")) {
    const key = el.dataset.key;
    const type = el.dataset.type || "string";
    if (type === "boolean") {
      values[key] = !!el.checked;
    } else if (type === "number") {
      if (el.value.trim() === "") continue;
      const n = Number(el.value);
      if (!Number.isFinite(n)) throw new Error(`设置项 ${key} 需要数字`);
      values[key] = n;
    } else if (type === "password") {
      if (el.value === "") continue; // 留空 = 保持已保存的密码不变
      values[key] = el.value;
    } else {
      values[key] = el.value;
    }
  }
  return values;
}

function closeSettings() {
  $("#settingsModal").hidden = true;
  settingsPluginId = null;
}

$("#btnCloseSettings").addEventListener("click", closeSettings);
$("#btnCancelSettings").addEventListener("click", closeSettings);
$("#settingsModal").addEventListener("click", (e) => {
  if (e.target === $("#settingsModal")) closeSettings();
});
document.addEventListener("keydown", (e) => {
  if (e.key === "Escape" && !$("#settingsModal").hidden) closeSettings();
});
$("#btnSaveSettings").addEventListener("click", async () => {
  if (!settingsPluginId) return;
  let values;
  try {
    values = collectSettings();
  } catch (e) {
    toast(e.message, true);
    return;
  }
  const btn = $("#btnSaveSettings");
  btn.disabled = true;
  try {
    await api("/api/plugins/settings", { id: settingsPluginId, values });
    toast("已保存 " + settingsPluginId + " 的设置");
    closeSettings();
  } catch (e) {
    toast(e.message, true);
  } finally {
    btn.disabled = false;
  }
});

async function init() {
  try {
    const cfg = await api("/api/market/config");
    $("#marketUrl").value = cfg.marketUrl || "";
    $("#marketKeys").value = (cfg.trustedKeys || []).join(", ");
  } catch {}
  await loadInstalled();
  await loadDevLinks();
  if ($("#marketUrl").value.trim()) refreshMarket();
}

init();
