const TOKEN = new URLSearchParams(location.hash.slice(1) || location.search.slice(1)).get("token") || "";
const $ = (sel) => document.querySelector(sel);
const esc = (s) =>
  String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

const ICON_PROJECT =
  '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 7.5A2.5 2.5 0 0 1 6.5 5h3.2l1.7 2H17.5A2.5 2.5 0 0 1 20 9.5v7A2.5 2.5 0 0 1 17.5 19h-11A2.5 2.5 0 0 1 4 16.5z"/><path d="M8 12h8M8 15h5"/></svg>';

const state = {
  status: null,
  settings: {},
  projects: [],
  loading: false,
  authBusy: false,
  query: "",
  searched: false,
  error: "",
};

let toastTimer;
function toast(msg, kind) {
  const el = $("#toast");
  el.textContent = msg;
  el.className = "toast" + (kind ? " " + kind : "");
  el.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => (el.hidden = true), 3600);
}

async function api(path, opts = {}) {
  const headers = { "X-Kite-Token": TOKEN };
  const init = { method: opts.method || (opts.body !== undefined ? "POST" : "GET"), headers };
  if (opts.body !== undefined) {
    headers["Content-Type"] = "application/json";
    init.body = JSON.stringify(opts.body);
  }
  const res = await fetch(path, init);
  let data = null;
  try {
    data = await res.json();
  } catch {}
  if (!res.ok) {
    const err = new Error((data && data.error) || "请求失败：" + res.status);
    err.status = res.status;
    err.authRequired = (data && data.authRequired) || "";
    err.authExpired = !!(data && data.authExpired);
    throw err;
  }
  return data || {};
}

/* ---------- 授权状态 ---------- */

async function loadStatus() {
  try {
    state.status = await api("/api/auth/status?service=gitlab");
  } catch (e) {
    state.status = { authorized: false, expired: false, configured: false, baseUrl: "", error: e.message };
  }
  renderStatus();
  return state.status;
}

function renderStatus() {
  const st = state.status;
  const pill = $("#statusPill");
  const tag = $("#authTag");
  const btn = $("#btnAuth");
  const logout = $("#btnLogout");
  if (!st) {
    pill.textContent = "读取中…";
    pill.className = "status-pill";
    return;
  }
  if (st.error) {
    pill.textContent = "配置异常";
    pill.className = "status-pill err";
    tag.textContent = "不可用";
    tag.className = "tag err";
    $("#accountText").textContent = "—";
    $("#serverText").textContent = st.baseUrl || "—";
    $("#configText").textContent = "—";
    $("#authHint").textContent = st.error;
    btn.disabled = true;
    btn.textContent = "授权 GitLab";
    logout.hidden = true;
    return;
  }
  const authorized = !!st.authorized;
  const expired = !!st.expired;
  if (authorized && !expired) {
    pill.textContent = "已授权";
    pill.className = "status-pill ok";
    tag.textContent = "已授权";
    tag.className = "tag ok";
    btn.textContent = "重新授权";
    logout.hidden = false;
  } else if (authorized && expired) {
    pill.textContent = "授权已过期";
    pill.className = "status-pill warn";
    tag.textContent = "已过期";
    tag.className = "tag warn";
    btn.textContent = "重新授权";
    logout.hidden = false;
  } else {
    pill.textContent = "未授权";
    pill.className = "status-pill";
    tag.textContent = "未授权";
    tag.className = "tag";
    btn.textContent = "授权 GitLab";
    logout.hidden = true;
  }
  $("#accountText").textContent = st.account || "—";
  $("#serverText").textContent = st.baseUrl || "—";
  $("#configText").textContent = st.configured ? "已配置 Client ID" : "未配置";
  if (!st.configured) {
    $("#authHint").textContent = "尚未配置 OAuth 应用：在下方填写 Client ID 与 Client Secret（或用环境变量 KITE_GITLAB_CLIENT_ID / KITE_GITLAB_CLIENT_SECRET）。";
  } else if (expired) {
    $("#authHint").textContent = "授权已过期，点击「重新授权」在浏览器中重新登录 GitLab。";
  } else if (!authorized) {
    $("#authHint").textContent = "点击「授权 GitLab」打开系统浏览器完成 OAuth 授权，令牌只保存在宿主加密凭据中。";
  } else {
    $("#authHint").textContent = "已连接 GitLab。令牌由宿主保存，插件页面无法读取原始令牌。";
  }
  if (state.authBusy) {
    btn.disabled = true;
    btn.textContent = "等待浏览器授权…";
    logout.disabled = true;
  } else {
    btn.disabled = !st.configured;
    logout.disabled = false;
  }
}

async function authorize() {
  if (state.authBusy) return;
  state.authBusy = true;
  renderStatus();
  try {
    await api("/api/auth/oauth/start", { method: "POST", body: { service: "gitlab" } });
    state.authBusy = false;
    toast("GitLab 授权成功", "ok");
    const st = await loadStatus();
    if (st.authorized && !st.expired) await loadMyProjects();
    else renderProjects();
  } catch (e) {
    state.authBusy = false;
    toast("授权失败：" + (e.message || e), "error");
    await loadStatus();
    renderProjects();
  } finally {
    renderStatus();
  }
}

async function logout() {
  try {
    await api("/api/auth/logout", { method: "POST", body: { service: "gitlab" } });
    state.projects = [];
    state.searched = false;
    state.error = "";
    toast("已退出 GitLab 授权", "ok");
    await loadStatus();
    renderProjects();
  } catch (e) {
    toast("退出失败：" + (e.message || e), "error");
  }
}

/* ---------- 配置（插件设置） ---------- */

async function loadConfig() {
  const r = await api("/api/plugin/settings");
  state.settings = r.settings || {};
  const s = state.settings;
  $("#cfgBaseUrl").value = s.baseUrl || "";
  $("#cfgClientId").value = s.clientId || "";
  $("#cfgScopes").value = s.scopes || "api read_user";
  const sec = $("#cfgClientSecret");
  sec.value = "";
  sec.placeholder = s.clientSecret ? "已保存（留空表示不修改）" : "OAuth 应用 Client Secret";
}

async function saveConfig(e) {
  e.preventDefault();
  const btn = $("#btnSaveConfig");
  btn.disabled = true;
  try {
    await api("/api/plugin/settings", {
      method: "POST",
      body: {
        values: {
          baseUrl: $("#cfgBaseUrl").value.trim(),
          clientId: $("#cfgClientId").value.trim(),
          clientSecret: $("#cfgClientSecret").value,
          scopes: $("#cfgScopes").value.trim(),
        },
      },
    });
    toast("设置已保存", "ok");
    await Promise.all([loadConfig(), loadStatus()]);
    if (state.status && state.status.authorized && !state.status.expired && state.searched) {
      await runSearch(state.query, { silent: true });
    } else {
      renderProjects();
    }
  } catch (err) {
    toast("保存失败：" + (err.message || err), "error");
  } finally {
    btn.disabled = false;
  }
}

/* ---------- 项目搜索 ---------- */

function fmtDate(s) {
  if (!s) return "";
  const d = new Date(s);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleDateString("zh-CN", { year: "numeric", month: "2-digit", day: "2-digit" });
}

function projectHTML(p) {
  const path = p.pathWithNamespace || "";
  const star = p.starCount > 0 ? `<span class="star" title="Star 数">★ ${p.starCount}</span>` : "";
  const desc = p.description ? esc(p.description) : '<span class="faint">暂无描述</span>';
  const meta = [];
  if (p.defaultBranch) meta.push(`<span class="mono">${esc(p.defaultBranch)}</span>`);
  if (p.lastActivityAt) meta.push(`<span>最近活动 ${esc(fmtDate(p.lastActivityAt))}</span>`);
  return `<article class="project-card">
    <div class="p-icon">${ICON_PROJECT}</div>
    <div class="p-main">
      <div class="p-title"><b title="${esc(path)}">${esc(path)}</b>${star}</div>
      <p class="p-desc">${desc}</p>
      <div class="p-meta">${meta.join("")}</div>
    </div>
    <div class="p-side">
      <button class="btn small" type="button" data-open-url="${esc(p.webUrl || "")}" ${p.webUrl ? "" : "disabled"}>在浏览器打开</button>
    </div>
  </article>`;
}

function renderProjects() {
  const area = $("#resultArea");
  const count = $("#searchCount");
  count.textContent = state.projects.length ? `${state.projects.length} 个项目` : "";
  if (state.loading) {
    area.innerHTML = `<div class="state"><span class="spinner"></span><b>正在搜索项目…</b><span>通过 GitLab API 查询你有权限访问的项目</span></div>`;
    return;
  }
  if (!state.status || !state.status.authorized) {
    area.innerHTML = `<div class="state auth-state">
      <span class="big-icon">${ICON_PROJECT}</span>
      <b>授权后搜索 GitLab 项目</b>
      <span>使用 OAuth 连接你的 GitLab 账号；授权后可直接在启动器输入 <code>&gt;glb:关键词</code> 查找项目。</span>
      <button class="btn primary" type="button" data-action="auth">${state.status && state.status.expired ? "重新授权 GitLab" : "授权 GitLab"}</button>
    </div>`;
    return;
  }
  if (state.error) {
    area.innerHTML = `<div class="state"><b>搜索失败</b><span>${esc(state.error)}</span></div>`;
    return;
  }
  if (!state.projects.length) {
    if (state.searched) {
      area.innerHTML = `<div class="state"><b>没有找到匹配项目</b><span>换个关键词试试，或确认当前账号有权访问该项目（仅搜索当前账号可见的项目）</span></div>`;
    } else {
      area.innerHTML = `<div class="state">
        <span class="big-icon">${ICON_PROJECT}</span>
        <b>搜索 GitLab 项目</b>
        <span>在上方输入项目名称或路径关键词；也可以直接在启动器输入 <code>&gt;glb:关键词</code> 或 <code>glb 关键词</code>。</span>
      </div>`;
    }
    return;
  }
  const caption = state.query
    ? `<div class="list-caption">搜索 “${esc(state.query)}” 的结果 <span>· 按最近活动排序</span></div>`
    : `<div class="list-caption">我的最近项目 <span>· 按最近活动排序 · 仅显示有权限访问的项目</span></div>`;
  area.innerHTML = caption + `<div class="project-list">${state.projects.map(projectHTML).join("")}</div>`;
}

async function runSearch(q, { silent } = {}) {
  const query = String(q || "").trim();
  state.query = query;
  state.searched = true;
  state.error = "";
  state.loading = true;
  renderProjects();
  try {
    const r = await api("/api/gitlab/projects?q=" + encodeURIComponent(query));
    state.projects = r.projects || [];
    state.loading = false;
    renderProjects();
  } catch (e) {
    state.loading = false;
    state.projects = [];
    if (e.authRequired) {
      state.searched = false;
      await loadStatus();
      renderProjects();
      if (!silent) toast(e.message || "请先授权 GitLab", "error");
      return;
    }
    state.error = e.message || String(e);
    renderProjects();
    if (!silent) toast("搜索失败：" + state.error, "error");
  }
}

async function loadMyProjects() {
  $("#projectQuery").value = "";
  await runSearch("", { silent: true });
}

async function openUrl(url) {
  if (!url) return;
  try {
    await api("/api/shell/open-external", { method: "POST", body: { url } });
  } catch (e) {
    toast("打开链接失败：" + (e.message || e), "error");
  }
}

/* ---------- 启动器 > 命令（活跃页 / 隐藏页投递；0.2.0 起返回结果列表 + 动作回调） ---------- */

let cmdProjects = new Map();

function glbProjectID(p) {
  return String(p.id != null ? p.id : p.webUrl || p.pathWithNamespace || "");
}

function glbProjectItem(p) {
  const id = glbProjectID(p);
  cmdProjects.set(id, p);
  const parts = [];
  if (p.description) parts.push(String(p.description).replace(/\s+/g, " ").trim().slice(0, 80));
  if (p.starCount > 0) parts.push(`★ ${p.starCount}`);
  if (p.webUrl) parts.push(String(p.webUrl).replace(/^https?:\/\//, ""));
  return {
    id,
    icon: "gitlab",
    title: p.pathWithNamespace || p.name || id,
    subtitle: parts.join(" · "),
    defaultAction: "open",
    buttons: [
      { id: "open", label: "打开", icon: "external", primary: true },
      { id: "copy", label: "复制地址", icon: "copy" },
    ],
  };
}

async function glbCommand(query) {
  const q = String(query == null ? "" : query).trim();
  cmdProjects = new Map();
  if (!q) return { items: [], message: "输入要搜索的 GitLab 项目关键词（例如 >glb:项目）" };
  let data;
  try {
    data = await api("/api/gitlab/projects?q=" + encodeURIComponent(q));
  } catch (e) {
    if (e.authRequired) {
      return {
        authRequired: e.authRequired,
        authExpired: !!e.authExpired,
        text: e.message || "尚未授权 GitLab，请先授权后再搜索",
      };
    }
    throw e;
  }
  const projects = data.projects || [];
  if (!projects.length) return { items: [], message: `没有找到与 "${q}" 匹配的项目` };
  const items = projects.map(glbProjectItem);
  return { items, message: `共 ${items.length} 个项目` };
}

// 隐藏页每次调用都是新页面：找不到缓存项目时按 query 重新搜索并匹配 itemId。
async function glbCommandAction({ query, itemId, action }) {
  const id = String(itemId == null ? "" : itemId);
  const act = String(action || "open");
  let p = cmdProjects.get(id);
  if (!p && query) {
    try {
      const data = await api("/api/gitlab/projects?q=" + encodeURIComponent(String(query).trim()));
      for (const it of data.projects || []) {
        if (glbProjectID(it) === id) {
          p = it;
          break;
        }
      }
    } catch (e) {
      if (e.authRequired) return { ok: false, error: e.message || "授权已过期，请重新授权 GitLab" };
      return { ok: false, error: "重新获取项目失败：" + (e.message || e) };
    }
  }
  if (!p) return { ok: false, error: "项目结果已过期，请重新输入关键词搜索" };
  if (act === "copy") {
    const url = p.webUrl || "";
    if (!url) return { ok: false, error: "该项目没有可复制的地址" };
    return { ok: true, copy: url, keepOpen: true, text: "已复制项目地址：" + url };
  }
  if (act === "open" || act === "default") {
    if (!p.webUrl) return { ok: false, error: "该项目缺少 Web 地址" };
    try {
      await api("/api/shell/open-external", { method: "POST", body: { url: p.webUrl } });
    } catch (e) {
      return { ok: false, error: "打开项目失败：" + (e.message || e) };
    }
    return { ok: true };
  }
  return { ok: false, error: "不支持的操作：" + act };
}

/* ---------- 初始化 ---------- */

async function refreshAll() {
  const st = await loadStatus();
  await loadConfig().catch(() => {});
  if (st && st.authorized && !st.expired) await runSearch(state.query, { silent: true });
  else renderProjects();
}

function bindEvents() {
  $("#searchForm").addEventListener("submit", (e) => {
    e.preventDefault();
    void runSearch($("#projectQuery").value);
  });
  $("#btnMyProjects").addEventListener("click", () => void loadMyProjects());
  $("#btnAuth").addEventListener("click", () => void authorize());
  $("#btnLogout").addEventListener("click", () => void logout());
  $("#btnRefresh").addEventListener("click", () => void refreshAll());
  $("#configForm").addEventListener("submit", (e) => void saveConfig(e));
  $("#resultArea").addEventListener("click", (e) => {
    const authBtn = e.target.closest("[data-action='auth']");
    if (authBtn) {
      void authorize();
      return;
    }
    const openBtn = e.target.closest("[data-open-url]");
    if (openBtn) {
      const url = openBtn.getAttribute("data-open-url");
      if (url) void openUrl(url);
    }
  });
  window.addEventListener("focus", () => {
    if (!state.authBusy) void loadStatus();
  });
}

async function init() {
  bindEvents();
  renderStatus();
  renderProjects();
  const st = await loadStatus();
  await loadConfig().catch((e) => {
    $("#configHint").textContent = "读取设置失败：" + (e.message || e);
  });
  if (st && st.authorized && !st.expired) await loadMyProjects();
  else renderProjects();
}

if (window.utools && typeof window.utools.onCommand === "function") {
  window.utools.onCommand("glb", glbCommand);
}
if (window.utools && typeof window.utools.onCommandAction === "function") {
  window.utools.onCommandAction("glb", glbCommandAction);
}
void init();
