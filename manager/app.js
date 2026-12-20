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
      const consent = p.consent || "approved";
      const consentTag =
        consent === "pending"
          ? `<span class="tag consent">待授权</span>`
          : consent === "denied"
            ? `<span class="tag denied">已拒绝</span>`
            : "";
      const openLabel = consent === "approved" ? "打开" : consent === "denied" ? "重新授权" : "授权并打开";
      return `
    <div class="plugin-card${off ? " is-off" : ""}">
      <span class="plug-icon ${look.cls}${off ? " off" : ""}">${look.icon}</span>
      <div class="plug-main">
        <div class="plug-title">
          <b>${esc(p.name || p.id)}</b>
          <span class="ver">v${esc(p.version || "0.0.0")}</span>
          <span class="pid">${esc(p.id)}</span>
          ${off ? `<span class="tag off">已禁用</span>` : consentTag}
        </div>
        <div class="plug-desc">${esc(p.description || "")}</div>
        <div class="plug-meta">
          <span class="tag perm">权限 ${esc(perms)}</span>
          <span class="tag">${(p.commands || []).length} 个命令</span>
          ${p.author ? `<span class="tag author">by ${esc(p.author)}</span>` : ""}
        </div>
      </div>
      <div class="plug-actions">
        <button class="btn small" data-open="${esc(p.id)}" ${off ? "disabled" : ""}>${openLabel}</button>
        <button class="btn small" data-toggle="${esc(p.id)}" data-disabled="${off ? "1" : "0"}">${off ? "启用" : "禁用"}</button>
        <button class="btn small danger" data-uninstall="${esc(p.id)}">卸载</button>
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
      const hasUpdate = cur && cur.version !== m.version;
      const label = !cur ? "安装" : hasUpdate ? `更新到 v${esc(m.version)}` : "已安装";
      const disabled = cur && !hasUpdate ? "disabled" : "";
      const look = pluginLook(m.id);
      return `
      <div class="plugin-card">
        <span class="plug-icon ${look.cls}">${look.icon}</span>
        <div class="plug-main">
          <div class="plug-title">
            <b>${esc(m.name || m.id)}</b>
            <span class="ver">v${esc(m.version || "")}</span>
            <span class="pid">${esc(m.id)}</span>
          </div>
          <div class="plug-desc">${esc(m.description || "")}</div>
          <div class="plug-meta">
            <span class="tag perm">权限 ${esc((m.permissions || []).join(" · ") || "未声明")}</span>
            ${m.author ? `<span class="tag author">by ${esc(m.author)}</span>` : ""}
          </div>
        </div>
        <div class="plug-actions">
          <button class="btn small ${hasUpdate || !cur ? "primary" : ""}" data-install="${esc(m.id)}" ${disabled}>${label}</button>
        </div>
      </div>`;
    })
    .join("");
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

async function installMarketPlugin(id) {
  const m = market.find((x) => x.id === id);
  if (!m) return;
  const btn = document.querySelector(`[data-install="${id}"]`);
  if (btn) btn.disabled = true;
  try {
    const r = await api("/api/market/install", { id: m.id, downloadUrl: m.downloadUrl, sha256: m.sha256 || "" });
    toast(`已安装 ${m.name || r.installed} v${r.version || ""}，首次打开需确认权限`);
    await loadInstalled();
  } catch (e) {
    toast(e.message, true);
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
  } catch (err) {
    toast(err.message, true);
  }
}

$("#installedList").addEventListener("click", async (e) => {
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
  const delBtn = e.target.closest("[data-uninstall]");
  if (delBtn) {
    const id = delBtn.dataset.uninstall;
    if (!confirm(`卸载插件「${id}」？会删除插件目录 ${id}/`)) return;
    try {
      await api("/api/plugins/uninstall", { id });
      toast("已卸载 " + id);
      await loadInstalled();
    } catch (err) {
      toast(err.message, true);
    }
  }
});

$("#marketList").addEventListener("click", (e) => {
  const btn = e.target.closest("[data-install]");
  if (btn && !btn.disabled) installMarketPlugin(btn.dataset.install);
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

async function init() {
  try {
    const cfg = await api("/api/market/config");
    $("#marketUrl").value = cfg.marketUrl || "";
    $("#marketKeys").value = (cfg.trustedKeys || []).join(", ");
  } catch {}
  await loadInstalled();
  if ($("#marketUrl").value.trim()) refreshMarket();
}

init();
