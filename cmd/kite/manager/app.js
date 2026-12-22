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
  download:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 4v11M7.5 11 12 15.5 16.5 11"/><path d="M5 19.5h14"/></svg>',
  check: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12.5l4.5 4.5L19 7.5"/></svg>',
};

function pluginLook(id) {
  if (id === "mysql") return { cls: "mysql", icon: ICONS.db };
  if (id === "redis") return { cls: "redis", icon: ICONS.zap };
  if (id === "docker") return { cls: "docker", icon: ICONS.docker };
  return { cls: "puzzle", icon: ICONS.puzzle };
}

// iconHTML 渲染插件图标：有自定义图标用图片，否则按 id 给内置图标与配色。
function iconHTML(p, extraCls = "") {
  const look = pluginLook(p.id);
  const cls = `plug-icon ${look.cls}${extraCls ? " " + extraCls : ""}`;
  if (p.icon) return `<span class="${cls} has-img"><img src="${esc(p.icon)}" alt="" /></span>`;
  return `<span class="${cls}">${look.icon}</span>`;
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
let view = "market"; // market | detail
let detailId = null;
let searchQuery = "";

const SOURCE_LABEL = {
  bundled: "内置",
  market: "插件市场",
  upload: "本地上传",
  manual: "手动放置",
  rollback: "回滚恢复",
  dev: "本地开发",
};

// ---------- 版本比较（与后端 versionNewer 一致：a 比 b 新返回 true） ----------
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

// ---------- 侧栏：已安装插件列表 ----------
function visibleInstalled() {
  const q = searchQuery.trim().toLowerCase();
  if (!q) return installed;
  return installed.filter((p) =>
    [p.name, p.id, p.description].some((s) => String(s || "").toLowerCase().includes(q)),
  );
}

function renderInstalled() {
  $("#installedCount").textContent = `(${installed.length})`;
  const el = $("#installedList");
  const items = visibleInstalled();
  if (!installed.length) {
    el.innerHTML = `<div class="side-empty">还没有安装任何插件</div>`;
    return;
  }
  if (!items.length) {
    el.innerHTML = `<div class="side-empty">没有匹配「${esc(searchQuery.trim())}」的插件</div>`;
    return;
  }
  const marketMap = new Map(market.map((m) => [m.id, m]));
  el.innerHTML = items
    .map((p) => {
      const look = pluginLook(p.id);
      const off = !!p.disabled;
      const consent = p.consent || "approved";
      const m = marketMap.get(p.id);
      const hasUpd = !!m && newer(m.version, p.version) && !m.incompatible;
      let dot = "";
      if (hasUpd) dot = `<span class="dot upd" title="有更新"></span>`;
      else if (consent === "pending") dot = `<span class="dot warn" title="待授权"></span>`;
      else if (consent === "denied") dot = `<span class="dot err" title="已拒绝"></span>`;
      else if (off) dot = `<span class="dot off" title="已禁用"></span>`;
      const icon = p.icon
        ? `<span class="side-ic has-img"><img src="${esc(p.icon)}" alt="" /></span>`
        : `<span class="side-ic ${look.cls}">${look.icon}</span>`;
      return `<button type="button" class="side-item${view === "detail" && detailId === p.id ? " active" : ""}${off ? " is-off" : ""}" data-detail="${esc(p.id)}" title="${esc(p.description || p.name || p.id)}">
        ${icon}${dot}
        <span class="side-item-tx"><b>${esc(p.name || p.id)}</b><small>v${esc(p.version || "0.0.0")}</small></span>
      </button>`;
    })
    .join("");
}

// ---------- 市场：精选（两列卡片） ----------
function renderMarket() {
  const el = $("#marketList");
  const stat = $("#marketStat");
  if (!market.length) {
    stat.textContent = "";
    el.innerHTML = `<div class="empty-market span-2">
      <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="M4 8.5 12 4l8 4.5v7L12 20l-8-4.5z"/><path d="M4 8.5 12 13l8-4.5M12 13v7"/></svg>
      <b>市场里还没有插件</b>
      <span>在下方「市场设置」里填 registry 地址后点「换一批」，或从本地 zip 安装</span>
    </div>`;
    updateAllButton();
    return;
  }
  stat.textContent = `${market.length} 个插件`;
  const map = new Map(installed.map((p) => [p.id, p]));
  el.innerHTML = market
    .map((m) => {
      const cur = map.get(m.id);
      const hasUpdate = !!cur && newer(m.version, cur.version);
      const upToDate = !!cur && (sameVer(m.version, cur.version) || !hasUpdate);
      const incompatible = m.incompatible === true;
      const disabled = upToDate || incompatible;
      const look = pluginLook(m.id);
      const iconSrc = (cur && cur.icon) || "";
      const icon = iconSrc
        ? `<span class="plug-icon has-img ${look.cls}"><img src="${esc(iconSrc)}" alt="" /></span>`
        : `<span class="plug-icon ${look.cls}">${look.icon}</span>`;
      const actionTitle = incompatible
        ? `需要 Kite ≥ ${m.minAppVersion || ""}`
        : upToDate
          ? "已安装最新版本"
          : hasUpdate
            ? `更新到 v${m.version}`
            : `安装${m.name || m.id}`;
      const action = disabled
        ? `<button class="dl-btn done" type="button" disabled title="${esc(actionTitle)}">${ICONS.check}</button>`
        : `<button class="dl-btn${hasUpdate ? " upd" : ""}" type="button" data-install="${esc(m.id)}" title="${esc(actionTitle)}" aria-label="${esc(actionTitle)}">${ICONS.download}</button>`;
      return `<div class="mk-card${hasUpdate ? " has-update" : ""}">
        ${icon}
        <div class="mk-main">
          <div class="mk-title">
            <b>${esc(m.name || m.id)}</b>
            ${hasUpdate ? `<span class="tag upd">发现更新</span>` : ""}
            ${m.incompatible ? `<span class="tag warn">需 Kite ≥ ${esc(m.minAppVersion || "")}</span>` : ""}
          </div>
          <p class="mk-desc" title="${esc(m.description || "")}">${esc(m.description || "这个插件没有填写描述。")}</p>
          <div class="mk-meta">
            ${cur ? `<span>已安装 v${esc(cur.version || "0.0.0")}</span>` : `<span>v${esc(m.version || "")}</span>`}
            ${m.author ? `<span>by ${esc(m.author)}</span>` : ""}
          </div>
        </div>
        <div class="mk-side">${action}</div>
      </div>`;
    })
    .join("");
  updateAllButton();
}

// ---------- 必备插件（内置） ----------
const BUNDLED = [
  { id: "mysql", name: "MySQL", desc: "管理 MySQL 连接，浏览库表、执行 SQL，支持用自然语言生成 SQL。" },
  { id: "redis", name: "Redis", desc: "浏览与操作 Redis：SCAN、全类型详情、命令台与连接管理。" },
  { id: "docker", name: "Docker", desc: "通过 SSH / TCP 连接远程 Docker，管理容器、镜像、卷与网络。" },
  { id: "gitlab", name: "GitLab", desc: "OAuth 授权 GitLab，在启动器 > 命令或插件页搜索项目并在浏览器打开。" },
];

function renderBundle() {
  const el = $("#bundleList");
  el.innerHTML = BUNDLED.map((b) => {
    const cur = installed.find((x) => x.id === b.id);
    const m = market.find((x) => x.id === b.id);
    const look = pluginLook(b.id);
    const info = cur || {
      id: b.id,
      name: (m && m.name) || b.name,
      description: (m && m.description) || b.desc,
      icon: "",
      version: (m && m.version) || "",
    };
    const hasUpdate = !!cur && !!m && newer(m.version, cur.version) && !m.incompatible;
    const consent = cur ? cur.consent || "approved" : "approved";
    let action;
    if (!cur) {
      action = `<button class="btn small" type="button" data-restore-bundle="1">恢复安装</button>`;
    } else if (hasUpdate) {
      action = `<button class="btn small primary" type="button" data-install="${esc(b.id)}">更新到 v${esc(m.version)}</button>`;
    } else {
      const label = consent === "pending" ? "授权并打开" : consent === "denied" ? "重新授权" : "打开";
      action = `<button class="btn small primary" type="button" data-open="${esc(b.id)}" ${cur.disabled || cur.incompatible ? "disabled" : ""}>${label}</button>`;
    }
    return `<div class="mk-card">
      ${iconHTML(info)}
      <div class="mk-main">
        <div class="mk-title">
          <b>${esc(info.name || b.id)}</b>
          ${cur ? `<span class="ver">v${esc(cur.version || "")}</span>` : ""}
          ${cur && cur.disabled ? `<span class="tag off">已禁用</span>` : ""}
          ${cur && cur.dev ? `<span class="tag dev">本地开发</span>` : ""}
        </div>
        <p class="mk-desc">${esc(info.description || b.desc)}</p>
        <div class="mk-meta">
          <span>${cur ? "已安装" : "未安装"}</span>
          ${cur && cur.source ? `<span>来源 ${esc(SOURCE_LABEL[cur.source] || cur.source)}</span>` : ""}
        </div>
      </div>
      <div class="mk-side">${action}</div>
    </div>`;
  }).join("");
}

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

// ---------- 视图切换 ----------
function showMarket() {
  view = "market";
  detailId = null;
  $("#viewMarket").hidden = false;
  $("#viewDetail").hidden = true;
  renderInstalled();
}

function showDetail(id) {
  if (!installed.some((p) => p.id === id)) return;
  view = "detail";
  detailId = id;
  $("#viewMarket").hidden = true;
  $("#viewDetail").hidden = false;
  renderDetail();
  renderInstalled();
  $(".content").scrollTop = 0;
}

// ---------- 插件详情（管理操作都在这里） ----------
function renderDetail() {
  const box = $("#detailBody");
  const p = installed.find((x) => x.id === detailId);
  if (!p) {
    box.innerHTML = `<div class="empty-market"><b>插件已不存在</b><span>它可能已被卸载</span></div>`;
    return;
  }
  const off = !!p.disabled;
  const incompatible = !!p.incompatible;
  const consent = p.consent || "approved";
  const hasSettings = (p.settings || []).length > 0;
  const m = market.find((x) => x.id === p.id);
  const hasUpdate = !!m && newer(m.version, p.version) && !m.incompatible;
  const perms = (p.permissions || []).join(" · ") || "无";
  const sourceLabel = SOURCE_LABEL[p.source] || p.source || "";
  const devDir = devLinks[p.id] || p.devDir || "";
  const openLabel = incompatible
    ? "版本不兼容"
    : consent === "approved"
      ? "打开"
      : consent === "denied"
        ? "重新授权"
        : "授权并打开";

  box.innerHTML = `
  <section class="detail-card">
    <div class="detail-head">
      ${iconHTML(p, "big")}
      <div class="detail-id">
        <h1>${esc(p.name || p.id)} <span class="ver">v${esc(p.version || "0.0.0")}</span></h1>
        <div class="detail-tags">
          ${p.dev ? `<span class="tag dev">本地开发</span>` : ""}
          ${off ? `<span class="tag off">已禁用</span>` : ""}
          ${consent === "pending" ? `<span class="tag consent">待授权</span>` : ""}
          ${consent === "denied" ? `<span class="tag denied">已拒绝</span>` : ""}
          ${incompatible ? `<span class="tag warn">需 Kite ≥ ${esc(p.minAppVersion || "")}</span>` : ""}
          ${hasUpdate ? `<span class="tag upd">可更新到 v${esc(m.version)}</span>` : ""}
          ${sourceLabel ? `<span class="tag src">来源 ${esc(sourceLabel)}</span>` : ""}
          <span class="pid">${esc(p.id)}</span>
        </div>
      </div>
    </div>
    <p class="detail-desc">${esc(p.description || "这个插件没有填写描述。")}</p>
    <div class="detail-actions">
      <button class="btn primary" type="button" data-open="${esc(p.id)}" ${off || incompatible ? "disabled" : ""}>${openLabel}</button>
      ${hasUpdate ? `<button class="btn" type="button" data-install="${esc(p.id)}">更新到 v${esc(m.version)}</button>` : ""}
      ${hasSettings ? `<button class="btn" type="button" data-settings="${esc(p.id)}">设置</button>` : ""}
      ${p.homepage ? `<button class="btn ghost" type="button" data-homepage="${esc(p.homepage)}">主页</button>` : ""}
      <button class="btn" type="button" data-toggle="${esc(p.id)}" data-disabled="${off ? "1" : "0"}" ${incompatible ? "disabled" : ""}>${off ? "启用" : "禁用"}</button>
      ${p.canRollback ? `<button class="btn" type="button" data-rollback="${esc(p.id)}">回滚上一版本</button>` : ""}
      <button class="btn danger" type="button" data-uninstall="${esc(p.id)}">${p.dev ? "解除绑定" : "卸载"}</button>
    </div>
    <div class="detail-meta">
      <div><span>权限</span><b>${esc(perms)}</b></div>
      <div><span>命令</span><b>${(p.commands || []).length} 个</b></div>
      <div><span>设置项</span><b>${hasSettings ? `${(p.settings || []).length} 项` : "无"}</b></div>
      ${p.author ? `<div><span>作者</span><b>${esc(p.author)}</b></div>` : ""}
      ${p.dev && devDir ? `<div><span>开发目录</span><b class="mono" title="${esc(devDir)}">${esc(devDir)}</b></div>` : ""}
    </div>
  </section>

  <section class="section">
    <div class="section-head">
      <div class="sec-title"><h2>本地开发绑定</h2><span class="sub">指向本机源码目录（含 plugin.json），保存改动即热加载</span></div>
    </div>
    <div class="dev-bind-row">
      <input id="devDir" type="text" placeholder="例如 E:\\go_projects\\kite\\cmd\\kite\\plugins\\mysql" value="${esc(devDir)}" spellcheck="false" />
      ${p.dev ? `<button class="btn ghost" type="button" data-unlink="${esc(p.id)}">解除绑定</button>` : ""}
      <button class="btn" id="btnBindDev" type="button">${p.dev ? "更新绑定" : "绑定目录"}</button>
    </div>
  </section>`;
}

// ---------- 数据加载 ----------
async function loadInstalled() {
  try {
    const r = await api("/api/plugins");
    installed = r.plugins || [];
    const dir = r.dir || "";
    const el = $("#pluginsDir");
    el.textContent = dir;
    el.title = dir;
  } catch (e) {
    toast(e.message, true);
  }
  if (view === "detail" && !installed.some((p) => p.id === detailId)) showMarket();
  renderInstalled();
  renderBundle();
  renderMarket();
  if (view === "detail") renderDetail();
}

async function loadDevLinks() {
  try {
    const r = await api("/api/plugins/dev-links");
    devLinks = r.links || {};
  } catch {
    devLinks = {};
  }
  if (view === "detail") renderDetail();
}

async function refreshMarket() {
  if (!$("#marketUrl").value.trim()) {
    market = [];
    renderMarket();
    renderInstalled();
    renderBundle();
    return;
  }
  const el = $("#marketList");
  el.innerHTML = `<div class="empty-market span-2"><b>正在拉取市场…</b></div>`;
  try {
    const r = await api("/api/market/list");
    market = r.plugins || [];
  } catch (e) {
    market = [];
    el.innerHTML = `<div class="empty-market span-2"><b>无法加载市场</b><span>${esc(e.message)}</span></div>`;
    return;
  }
  renderMarket();
  renderInstalled();
  renderBundle();
  if (view === "detail") renderDetail();
}

// 安装 / 更新市场插件（opts.quiet 用于全部更新时不逐条 toast）
async function installMarketPlugin(id, opts = {}) {
  const m = market.find((x) => x.id === id);
  if (!m) return false;
  const btns = document.querySelectorAll(`[data-install="${CSS.escape(id)}"]`);
  btns.forEach((b) => (b.disabled = true));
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
      toast(`已安装 ${m.name || r.installed} v${r.version || ""}，首次打开需确认权限`);
    }
    return true;
  } catch (e) {
    toast(e.message, true);
    return false;
  } finally {
    btns.forEach((b) => (b.disabled = false));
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

async function doReload() {
  try {
    await api("/api/plugins/reload", {});
    await loadInstalled();
    toast("已重新扫描插件目录");
  } catch (e) {
    toast(e.message, true);
  }
}

async function doResetBundled() {
  if (!confirm("用出厂版本覆盖内置插件（MySQL / Redis / Docker）？同名目录会被覆盖，其他插件不受影响。")) return;
  try {
    await api("/api/plugins/reset-bundled", {});
    await loadInstalled();
    toast("已恢复出厂插件");
  } catch (e) {
    toast(e.message, true);
  }
}

// ---------- 侧栏交互 ----------
$("#searchInstalled").addEventListener("input", (e) => {
  searchQuery = e.target.value;
  renderInstalled();
});

$("#installedList").addEventListener("click", (e) => {
  const item = e.target.closest("[data-detail]");
  if (item) showDetail(item.dataset.detail);
});

$("#btnSideMenu").addEventListener("click", (e) => {
  e.stopPropagation();
  $("#sideMenu").hidden = !$("#sideMenu").hidden;
});

document.addEventListener("click", () => {
  if (!$("#sideMenu").hidden) $("#sideMenu").hidden = true;
});

$("#sideMenu").addEventListener("click", (e) => {
  e.stopPropagation();
  const btn = e.target.closest("[data-side]");
  if (!btn) return;
  $("#sideMenu").hidden = true;
  if (btn.dataset.side === "reload") doReload();
  else if (btn.dataset.side === "reset") doResetBundled();
  else if (btn.dataset.side === "upload") $("#fileInput").click();
});

$("#btnBackMarket").addEventListener("click", showMarket);

// ---------- 内容区里的所有操作（市场卡片 / 必备插件 / 详情 / 开发绑定） ----------
$(".content").addEventListener("click", async (e) => {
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
  const installBtn = e.target.closest("[data-install]");
  if (installBtn) {
    if (installBtn.disabled) return;
    const ok = await installMarketPlugin(installBtn.dataset.install, { quiet: false });
    if (ok) {
      await loadInstalled();
      if ($("#marketUrl").value.trim()) await refreshMarket();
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
    // design.md §2.6：卸载提供两档处置——默认保留数据；用户明确选择时同时清除插件私有数据。
    let removeData = false;
    if (!isDev) {
      removeData = confirm(
        `是否同时清除插件「${id}」的私有数据？\n\n确定：同时删除 plugin-data/${id}/（SQLite 数据、键值/文档、文件与缓存，不可恢复）\n取消：保留数据（默认）`,
      );
    }
    try {
      const r = await api("/api/plugins/uninstall", { id, removeData });
      toast(
        r.unlinked
          ? "已解除本地开发绑定 " + id
          : "已卸载 " + id + (r.dataRemoved ? "，已清除私有数据" : "，已保留私有数据"),
      );
      if (view === "detail" && detailId === id) showMarket();
      await loadInstalled();
      await loadDevLinks();
    } catch (err) {
      toast(err.message, true);
    }
    return;
  }
  const restoreBtn = e.target.closest("[data-restore-bundle]");
  if (restoreBtn) {
    await doResetBundled();
    return;
  }
  const unlinkBtn = e.target.closest("[data-unlink]");
  if (unlinkBtn) {
    const id = unlinkBtn.dataset.unlink;
    try {
      await api("/api/plugins/dev-links", { id, dir: "" });
      toast("已解除本地开发绑定 " + id);
      await loadDevLinks();
      await loadInstalled();
    } catch (err) {
      toast(err.message, true);
    }
    return;
  }
  if (e.target.closest("#btnBindDev")) {
    const id = detailId;
    const dir = $("#devDir").value.trim();
    if (!id) return;
    if (!dir) {
      toast("请填写本地源码目录", true);
      return;
    }
    const btn = $("#btnBindDev");
    btn.disabled = true;
    try {
      await api("/api/plugins/dev-links", { id, dir });
      toast(`已绑定 ${id} → ${dir}，保存修改即热加载`);
      await loadDevLinks();
      await loadInstalled();
    } catch (err) {
      toast(err.message, true);
    } finally {
      btn.disabled = false;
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

$("#btnMarketRefresh").addEventListener("click", refreshMarket);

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
  if (!$("#marketUrl").value.trim()) $("#marketConfig").open = true;
  await loadInstalled();
  await loadDevLinks();
  if ($("#marketUrl").value.trim()) refreshMarket();
}

init();
