const TOKEN = new URLSearchParams(location.hash.slice(1) || location.search.slice(1)).get("token") || "";
const $ = (sel) => document.querySelector(sel);
const esc = (s) =>
  String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

const ICON = {
  play: '<svg viewBox="0 0 24 24" fill="currentColor"><path d="M8 5.5v13a1 1 0 0 0 1.5.86l11-6.5a1 1 0 0 0 0-1.72l-11-6.5A1 1 0 0 0 8 5.5z"/></svg>',
  stop: '<svg viewBox="0 0 24 24" fill="currentColor"><rect x="6.5" y="6.5" width="11" height="11" rx="1.6"/></svg>',
  restart:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M20 11a8 8 0 0 0-14.9-3M4 4v4h4M4 13a8 8 0 0 0 14.9 3M20 20v-4h-4"/></svg>',
  resume: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M8 5v14l11-7z"/></svg>',
  logs:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M6 4h9l4 4v12H6z"/><path d="M15 4v4h4M9 12h7M9 16h5"/></svg>',
  trash:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 7h16M9 7V4.5h6V7M6.5 7l.8 12.5h9.4L17.5 7M10 11v5M14 11v5"/></svg>',
  edit: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 20h4l10.5-10.5a2.1 2.1 0 0 0-3-3L5 17z"/><path d="M13.5 6.5l3 3"/></svg>',
  copy:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15V6a2 2 0 0 1 2-2h9"/></svg>',
};

const state = {
  conns: [],
  current: null,
  tab: "containers",
  overview: null,
  containers: [],
  counts: { total: 0, running: 0, stopped: 0, paused: 0 },
  images: [],
  volumes: [],
  networks: [],
  errors: {},
  containerSearch: "",
  containerFilter: "all",
  imageSearch: "",
  volumeSearch: "",
  networkSearch: "",
  detail: null,
  detailTab: "overview",
  detailInspect: null,
  statsTimer: null,
  logsText: "",
  editingId: null,
  resourceKind: null,
  pulling: false,
  overviewToken: 0,
};

/* ---------- 基础工具 ---------- */

let toastTimer;
function toast(msg, kind) {
  const el = $("#toast");
  el.textContent = msg;
  el.className = "toast" + (kind === "error" ? " error" : kind === "ok" ? " ok" : "");
  el.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => (el.hidden = true), kind === "error" ? 4600 : 3000);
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

async function copyText(text, okMsg) {
  try {
    await navigator.clipboard.writeText(text);
    toast(okMsg || "已复制", "ok");
  } catch {
    toast("复制失败，请手动选择复制", "error");
  }
}

function fmtBytes(n) {
  if (n === null || n === undefined || n === "" || isNaN(Number(n))) return "—";
  n = Number(n);
  if (n <= 0) return "0 B";
  const u = ["B", "KB", "MB", "GB", "TB", "PB"];
  let i = 0;
  let v = n;
  while (v >= 1024 && i < u.length - 1) {
    v /= 1024;
    i++;
  }
  const digits = i === 0 ? 0 : v >= 100 ? 0 : v >= 10 ? 1 : 2;
  return `${v.toFixed(digits)} ${u[i]}`;
}

function parseDockerTime(input) {
  if (!input) return null;
  if (typeof input === "number") return new Date(input * 1000);
  const s = String(input).trim();
  if (!s || s.startsWith("0001-01-01")) return null;
  if (/^\d+$/.test(s)) return new Date(Number(s) * 1000);
  const d = new Date(s.replace(/(\.\d{3})\d+/, "$1"));
  return isNaN(d.getTime()) ? null : d;
}

function fmtTime(input) {
  const d = parseDockerTime(input);
  if (!d) return "—";
  const diff = (Date.now() - d.getTime()) / 1000;
  if (diff >= 0 && diff < 60) return "刚刚";
  if (diff >= 60 && diff < 3600) return `${Math.floor(diff / 60)} 分钟前`;
  if (diff >= 3600 && diff < 86400) return `${Math.floor(diff / 3600)} 小时前`;
  if (diff >= 86400 && diff < 86400 * 30) return `${Math.floor(diff / 86400)} 天前`;
  return fmtAbsTime(d);
}

function fmtAbsTime(input) {
  const d = parseDockerTime(input);
  if (!d) return "—";
  const p = (n) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
}

function splitLines(s) {
  return String(s || "")
    .split(/\r?\n/)
    .map((x) => x.trim())
    .filter(Boolean);
}

function stateLabel(s) {
  return { running: "运行中", exited: "已停止", created: "已创建", paused: "已暂停", restarting: "重启中", removing: "删除中", dead: "已终止" }[s] || s || "未知";
}

function setConnState(text, cls) {
  const el = $("#connState");
  el.textContent = text;
  el.className = "conn-state" + (cls ? " " + cls : "");
}

/* ---------- 连接列表 ---------- */

function renderConns() {
  const ul = $("#connList");
  ul.innerHTML =
    state.conns
      .map(
        (c) => `
    <li class="conn-item${state.current && state.current.id === c.id ? " active" : ""}" data-id="${esc(c.id)}"
        title="${esc(c.name + " · " + (c.mode === "tcp" ? (c.tls ? "HTTPS " : "HTTP ") + c.host + ":" + c.port : "SSH " + (c.user || "root") + "@" + c.host + ":" + c.port))}">
      <span class="dot"></span>
      <span class="name">${esc(c.name)}</span>
      <span class="conn-tools">
        <button class="icon-btn" data-edit="${esc(c.id)}" title="编辑">${ICON.edit}</button>
        <button class="icon-btn danger" data-del="${esc(c.id)}" title="删除">${ICON.trash}</button>
      </span>
    </li>`,
      )
      .join("") || `<li class="side-empty">还没有连接<br />点击右上角 ＋ 新建连接</li>`;
}

function updateWelcome() {
  const none = state.conns.length === 0;
  const active = !!state.current;
  $("#welcome").hidden = !none;
  $("#pick").hidden = !( !none && !active );
  $("#workspace").hidden = !active;
}

async function loadConns() {
  try {
    const r = await api("/api/docker/conns");
    state.conns = r.conns || [];
  } catch (e) {
    toast(e.message, "error");
  }
  renderConns();
  updateWelcome();
}

function resetWorkspace() {
  closeDetail();
  state.current = null;
  state.overview = null;
  state.containers = [];
  state.images = [];
  state.volumes = [];
  state.networks = [];
  state.counts = { total: 0, running: 0, stopped: 0, paused: 0 };
  state.errors = {};
  setConnState("未连接", "");
  $("#daemonDot").className = "dot";
  $("#daemonInfo").textContent = "选择连接以查看 Docker 信息";
  renderConns();
  updateWelcome();
}

async function selectConn(c) {
  if (!c) return;
  state.current = c;
  state.overview = null;
  state.overviewToken++;
  state.containers = [];
  state.images = [];
  state.volumes = [];
  state.networks = [];
  state.counts = { total: 0, running: 0, stopped: 0, paused: 0 };
  state.errors = {};
  state.containerSearch = "";
  state.containerFilter = "all";
  state.imageSearch = "";
  state.volumeSearch = "";
  state.networkSearch = "";
  $("#containerSearch").value = "";
  $("#imageSearch").value = "";
  $("#volumeSearch").value = "";
  $("#networkSearch").value = "";
  document.querySelectorAll("#containerFilter button").forEach((b) => b.classList.toggle("active", b.dataset.filter === "all"));
  renderConns();
  updateWelcome();
  switchTab("containers");
  $("#connTitle").textContent = c.name;
  $("#connEndpoint").textContent =
    c.mode === "tcp" ? `${c.tls ? "https" : "http"}://${c.host}:${c.port}` : `ssh://${c.user || "root"}@${c.host}:${c.port} → ${c.socket || "/var/run/docker.sock"}`;
  setConnState("连接中…", "");
  $("#daemonDot").className = "dot";
  $("#daemonInfo").textContent = "正在读取 Docker 信息…";
  // 清空旧数据渲染
  renderOverview();
  renderContainers();
  renderImages();
  renderVolumes();
  renderNetworks();
  renderInfo();
  try {
    await loadOverview();
    await Promise.all([loadContainers(true), loadImages(true), loadVolumes(true), loadNetworks(true)]);
    if (state.current && state.current.id === c.id) {
      try {
        await api("/api/kv/docker.lastConn", { value: c.id });
      } catch {}
    }
  } catch (e) {
    setConnState("连接失败", "err");
    $("#daemonDot").className = "dot err";
    $("#daemonInfo").textContent = e.message;
    toast(e.message, "error");
  }
}

/* ---------- 连接弹窗 ---------- */

function defaultPortFor(mode, tls) {
  return mode === "ssh" ? 22 : tls ? 2376 : 2375;
}

function syncConnMode(force) {
  const mode = $("#fMode").value;
  $("#sshFields").hidden = mode !== "ssh";
  $("#tcpFields").hidden = mode !== "tcp";
  $("#connHint").textContent =
    mode === "ssh"
      ? "通过 SSH 登录服务器后访问远端 Docker Socket（默认 /var/run/docker.sock），无需在服务器上开放 2375 端口。主机密钥不做校验，仅用于便捷运维。"
      : "直连远程 Docker Engine API：默认 2375（HTTP）或 2376（HTTPS/TLS，自签证书跳过校验）。请仅在可信网络中使用明文 HTTP。";
  const portEl = $("#fPort");
  const known = ["22", "2375", "2376"];
  if (force || portEl.value === "" || known.includes(portEl.value)) {
    portEl.value = defaultPortFor(mode, $("#fTls").checked);
  }
}

function openConnModal(c) {
  state.editingId = c ? c.id : null;
  $("#connModalTitle").textContent = c ? "编辑连接" : "新建连接";
  $("#fName").value = c ? c.name : "";
  $("#fMode").value = c ? c.mode || "ssh" : "ssh";
  $("#fHost").value = c ? c.host : "";
  $("#fPort").value = c ? c.port : "";
  $("#fUser").value = c ? c.user || "root" : "root";
  const pass = $("#fPass");
  pass.value = "";
  pass.placeholder = c && c.hasPassword ? "已保存（留空表示不修改）" : "SSH 密码（留空表示无密码）";
  $("#fKey").value = c ? c.keyPath || "" : "";
  $("#fSocket").value = c ? c.socket || "/var/run/docker.sock" : "/var/run/docker.sock";
  $("#fTls").checked = c ? !!c.tls : false;
  syncConnMode(!c);
  $("#connModal").hidden = false;
  setTimeout(() => $("#fName").focus(), 30);
}

function closeConnModal() {
  $("#connModal").hidden = true;
}

function connPayload() {
  return {
    id: state.editingId || "",
    name: $("#fName").value.trim(),
    mode: $("#fMode").value,
    host: $("#fHost").value.trim(),
    port: Number($("#fPort").value) || 0,
    tls: $("#fTls").checked,
    user: $("#fUser").value.trim(),
    password: $("#fPass").value,
    keyPath: $("#fKey").value.trim(),
    socket: $("#fSocket").value.trim(),
  };
}

async function testConn() {
  const payload = connPayload();
  if (!payload.host) {
    toast("请填写服务器地址", "error");
    return;
  }
  payload.connId = payload.id;
  const btn = $("#btnTestConn");
  const oldText = btn.textContent;
  btn.disabled = true;
  btn.textContent = "测试中…";
  try {
    const r = await api("/api/docker/test", payload);
    toast(`连接成功 · Docker ${r.version}（API ${r.apiVersion}）`, "ok");
  } catch (e) {
    toast(e.message, "error");
  } finally {
    btn.disabled = false;
    btn.textContent = oldText;
  }
}

async function saveConn() {
  const payload = connPayload();
  if (!payload.name) {
    toast("请填写连接名称", "error");
    return;
  }
  if (!payload.host) {
    toast("请填写服务器地址", "error");
    return;
  }
  const wasEditing = !!state.editingId;
  try {
    const r = await api("/api/docker/conns", payload);
    closeConnModal();
    await loadConns();
    if (!wasEditing || (state.current && state.current.id === r.conn.id)) {
      await selectConn(r.conn);
    }
    toast("已保存连接", "ok");
  } catch (e) {
    toast(e.message, "error");
  }
}

async function removeConn(id) {
  const c = state.conns.find((x) => x.id === id);
  if (!confirm(`删除连接「${c ? c.name : id}」？`)) return;
  try {
    await api("/api/docker/conns?id=" + encodeURIComponent(id), undefined, "DELETE");
    if (state.current && state.current.id === id) resetWorkspace();
    await loadConns();
    toast("已删除连接", "ok");
  } catch (e) {
    toast(e.message, "error");
  }
}

/* ---------- 概览 / 主机信息 ---------- */

async function loadOverview() {
  const c = state.current;
  if (!c) return;
  const token = ++state.overviewToken;
  const r = await api("/api/docker/overview", { connId: c.id });
  if (!state.current || state.current.id !== c.id || token !== state.overviewToken) return;
  state.overview = r;
  renderOverview();
  setConnState("已连接", "on");
  $("#daemonDot").className = "dot on";
  $("#daemonInfo").textContent = `Docker ${r.version.Version} · ${r.info.OperatingSystem || r.version.Os} · ${r.info.NCPU} 核 / ${fmtBytes(r.info.MemTotal)}`;
}

function renderOverview() {
  const ov = state.overview;
  if (!ov) {
    $("#statRunning").textContent = "—";
    $("#statStopped").textContent = "";
    $("#statImages").textContent = "—";
    $("#statImagesSub").textContent = "";
    $("#statVolumes").textContent = "—";
    $("#statVolumesSub").textContent = "";
    $("#statDisk").textContent = "—";
    $("#statDiskSub").textContent = "";
    $("#statVersion").textContent = "—";
    $("#statOs").textContent = "";
    renderInfo();
    return;
  }
  const { version: ver, info, df } = ov;
  $("#statRunning").textContent = info.ContainersRunning ?? 0;
  const paused = info.ContainersPaused ? ` · ${info.ContainersPaused} 已暂停` : "";
  $("#statStopped").textContent = `${info.ContainersStopped ?? 0} 已停止${paused}`;
  $("#statImages").textContent = info.Images ?? 0;
  $("#statImagesSub").textContent = df && df.available ? `占用 ${fmtBytes(df.imagesSize)}` : "";
  $("#statVolumes").textContent = df && df.available ? df.volumesCount : "—";
  $("#statVolumesSub").textContent = df && df.available ? `占用 ${fmtBytes(df.volumesSize)}` : "";
  $("#statDisk").textContent = df && df.available ? fmtBytes(df.totalSize) : "—";
  $("#statDiskSub").textContent = df && df.available ? `镜像 ${fmtBytes(df.imagesSize)} · 容器 ${fmtBytes(df.containersSize)}` : "无法读取磁盘统计";
  $("#statVersion").textContent = ver.Version || "—";
  $("#statOs").textContent = `${ver.Os || info.OSType || ""}/${ver.Arch || info.Architecture || ""} · API ${ver.ApiVersion || "?"}`;
  renderInfo();
}

function kvRows(rows) {
  return `<dl class="kv">${rows
    .map(([k, v, mono]) => `<dt>${esc(k)}</dt><dd${mono ? ' class="mono"' : ""}>${v === "" || v === null || v === undefined ? "—" : esc(v)}</dd>`)
    .join("")}</dl>`;
}

function renderInfo() {
  const el = $("#infoBody");
  const ov = state.overview;
  if (!ov) {
    el.innerHTML = `<div class="empty" style="grid-column:1/-1"><b>暂无信息</b><span>连接 Docker 后显示守护进程与主机信息</span></div>`;
    return;
  }
  const v = ov.version || {};
  const i = ov.info || {};
  const df = ov.df || {};
  el.innerHTML = `
    <div class="info-card">
      <h4>Docker 引擎</h4>
      ${kvRows([
        ["版本", v.Version],
        ["API 版本", v.ApiVersion ? `v${v.ApiVersion}（最低 v${v.MinAPIVersion || v.MinApiVersion || "?"}）` : "—"],
        ["存储驱动", i.Driver],
        ["日志驱动", i.LoggingDriver],
        ["Cgroup", [i.CgroupDriver, i.CgroupVersion ? "v" + i.CgroupVersion : ""].filter(Boolean).join(" ")],
        ["默认运行时", i.DefaultRuntime],
        ["Go 版本", v.GoVersion, true],
        ["Git 提交", (v.GitCommit || "").slice(0, 12), true],
        ["节点名称", i.Name],
        ["根目录", i.DockerRootDir, true],
      ])}
    </div>
    <div class="info-card">
      <h4>主机</h4>
      ${kvRows([
        ["操作系统", [i.OperatingSystem, i.OSVersion].filter(Boolean).join(" · ")],
        ["类型 / 架构", [i.OSType || v.Os, i.Architecture || v.Arch].filter(Boolean).join(" / ")],
        ["内核版本", i.KernelVersion || v.KernelVersion, true],
        ["CPU", i.NCPU ? `${i.NCPU} 核` : "—"],
        ["内存", i.MemTotal ? fmtBytes(i.MemTotal) : "—"],
        ["连接端点", ov.endpoint, true],
        ["事件监听", i.NEventsListener !== undefined ? String(i.NEventsListener) : "—"],
        ["Live Restore", i.LiveRestoreEnabled ? "已开启" : "关闭"],
      ])}
    </div>
    <div class="info-card">
      <h4>资源统计</h4>
      ${kvRows([
        ["容器总数", String(i.Containers ?? 0)],
        ["运行 / 暂停 / 停止", `${i.ContainersRunning ?? 0} / ${i.ContainersPaused ?? 0} / ${i.ContainersStopped ?? 0}`],
        ["镜像数量", String(i.Images ?? 0)],
        ["数据卷", df.available ? String(df.volumesCount ?? 0) : "—"],
        ["镜像层占用", df.available ? fmtBytes(df.imagesSize) : "—"],
        ["容器可写层", df.available ? fmtBytes(df.containersSize) : "—"],
        ["卷占用", df.available ? fmtBytes(df.volumesSize) : "—"],
        ["构建缓存", df.available ? fmtBytes(df.buildCacheSize) : "—"],
      ])}
    </div>
    <div class="info-card">
      <h4>磁盘占用（docker system df）</h4>
      ${
        df.available
          ? kvRows([
              ["总计", fmtBytes(df.totalSize)],
              ["镜像", `${fmtBytes(df.imagesSize)}`],
              ["容器", fmtBytes(df.containersSize)],
              ["数据卷", fmtBytes(df.volumesSize)],
              ["构建缓存", fmtBytes(df.buildCacheSize)],
              ["说明", "数据来自远端守护进程的实时统计，刷新可更新"],
            ])
          : `<div class="empty"><b>暂无统计</b><span>该连接无法读取 /system/df</span></div>`
      }
    </div>`;
}

async function refreshAll(silent) {
  if (!state.current) return;
  try {
    await loadOverview();
  } catch (e) {
    if (!silent) toast(e.message, "error");
  }
  await Promise.all([loadContainers(true), loadImages(true), loadVolumes(true), loadNetworks(true)]);
  if (!silent) toast("已刷新", "ok");
}

/* ---------- 容器列表 ---------- */

async function loadContainers(quiet) {
  const c = state.current;
  if (!c) return;
  try {
    const r = await api("/api/docker/containers", { connId: c.id });
    if (!state.current || state.current.id !== c.id) return;
    state.containers = r.containers || [];
    state.counts = r.counts || { total: state.containers.length, running: 0, stopped: 0, paused: 0 };
    state.errors.containers = "";
  } catch (e) {
    if (!state.current || state.current.id !== c.id) return;
    state.errors.containers = e.message;
    if (!quiet) toast(e.message, "error");
  }
  renderContainers();
  updateTabCounts();
}

function filteredContainers() {
  const q = state.containerSearch.trim().toLowerCase();
  return state.containers.filter((c) => {
    const running = c.state === "running" || c.state === "paused";
    if (state.containerFilter === "running" && !running) return false;
    if (state.containerFilter === "stopped" && running) return false;
    if (!q) return true;
    return `${c.name} ${c.image} ${c.id} ${c.status} ${c.command}`.toLowerCase().includes(q);
  });
}

function portLabel(p) {
  return p.PublicPort
    ? `${p.IP && p.IP !== "0.0.0.0" && p.IP !== "::" ? p.IP + ":" : ""}${p.PublicPort}→${p.PrivatePort}/${p.Type}`
    : `${p.PrivatePort}/${p.Type}`;
}

function portsHTML(ports) {
  if (!ports || !ports.length) return `<span class="chip muted">—</span>`;
  const shown = ports.slice(0, 2);
  const rest = ports.length - shown.length;
  const all = ports.map(portLabel).join("\n");
  return (
    shown
      .map((p) => {
        const label = portLabel(p);
        return `<span class="${p.PublicPort ? "chip out" : "chip"}" title="${esc(label)}">${esc(label)}</span>`;
      })
      .join("") + (rest > 0 ? `<span class="chip muted" title="${esc(all)}">+${rest}</span>` : "")
  );
}

function containerActionsHTML(c) {
  const id = esc(c.id);
  let main = "";
  if (c.state === "running") {
    main =
      `<button class="act-btn primary" data-cact="stop" title="停止容器">${ICON.stop}停止</button>` +
      `<button class="act-btn act-icon" data-cact="restart" title="重启容器">${ICON.restart}</button>`;
  } else if (c.state === "paused") {
    main =
      `<button class="act-btn primary" data-cact="unpause" title="继续容器">${ICON.resume}继续</button>` +
      `<button class="act-btn act-icon" data-cact="stop" title="停止容器">${ICON.stop}</button>`;
  } else {
    main = `<button class="act-btn primary" data-cact="start" title="启动容器">${ICON.play}启动</button>`;
  }
  return (
    main +
    `<button class="act-btn act-icon" data-clogs title="查看日志与详情">${ICON.logs}</button>` +
    `<button class="act-btn danger act-icon" data-cdel title="删除容器">${ICON.trash}</button>`
  );
}

function renderContainers() {
  const body = $("#containersBody");
  const list = filteredContainers();
  if (!state.current) {
    body.innerHTML = "";
    return;
  }
  if (state.errors.containers && !state.containers.length) {
    body.innerHTML = `<tr><td colspan="6" class="empty-cell"><b>加载容器失败</b><span>${esc(state.errors.containers)}</span></td></tr>`;
    return;
  }
  if (!state.containers.length) {
    body.innerHTML = `<tr><td colspan="6" class="empty-cell"><b>还没有容器</b><span>点击右上角「运行容器」，或从镜像页启动一个</span></td></tr>`;
    return;
  }
  if (!list.length) {
    body.innerHTML = `<tr><td colspan="6" class="empty-cell"><b>没有匹配的容器</b><span>调整搜索词或筛选条件</span></td></tr>`;
    return;
  }
  body.innerHTML = list
    .map((c) => {
      const sid = c.id.slice(0, 12);
      return `
      <tr class="clickable" data-cid="${esc(c.id)}" data-cname="${esc(c.name)}">
        <td><span class="state-pill ${esc(c.state)}"><span class="status-dot ${esc(c.state)}"></span>${esc(stateLabel(c.state))}</span></td>
        <td>
          <div class="cell-name">
            <span class="nm" title="${esc(c.name)}">${esc(c.name)}</span>
            <span class="id-tag" data-copy="${esc(sid)}" title="点击复制短 ID">${esc(sid)}</span>
          </div>
        </td>
        <td><div class="cell-image" title="${esc(c.image)}">${esc(c.image)}</div></td>
        <td><div class="port-chips">${portsHTML(c.ports)}</div></td>
        <td><span class="status-text" title="${esc(c.status)}">${esc(c.status)}</span></td>
        <td class="right"><div class="row-actions">${containerActionsHTML(c)}</div></td>
      </tr>`;
    })
    .join("");
}

async function handleContainerAction(id, name, action, btn) {
  const labels = { start: "启动", stop: "停止", restart: "重启", unpause: "继续", pause: "暂停", kill: "终止" };
  if (btn) btn.disabled = true;
  try {
    await api("/api/docker/container/action", { connId: state.current.id, id, action });
    toast(`已${labels[action] || action}容器 ${name}`, "ok");
    await loadContainers(true);
    loadOverview().catch(() => {});
    if (state.detail && state.detail.id === id) refreshDetail();
  } catch (e) {
    toast(e.message, "error");
    if (btn) btn.disabled = false;
  }
}

async function removeContainer(id, name) {
  if (!confirm(`删除容器「${name}」？\n运行中的容器会被强制停止；未持久化到数据卷的数据将丢失，操作不可恢复。`)) return;
  try {
    await api("/api/docker/container/remove", { connId: state.current.id, id, force: true });
    toast(`已删除容器 ${name}`, "ok");
    if (state.detail && state.detail.id === id) closeDetail();
    await loadContainers(true);
    loadOverview().catch(() => {});
  } catch (e) {
    toast(e.message, "error");
  }
}

/* ---------- 镜像 ---------- */

async function loadImages(quiet) {
  const c = state.current;
  if (!c) return;
  try {
    const r = await api("/api/docker/images", { connId: c.id });
    if (!state.current || state.current.id !== c.id) return;
    state.images = r.images || [];
    state.errors.images = "";
  } catch (e) {
    if (!state.current || state.current.id !== c.id) return;
    state.errors.images = e.message;
    if (!quiet) toast(e.message, "error");
  }
  renderImages();
  updateTabCounts();
}

function filteredImages() {
  const q = state.imageSearch.trim().toLowerCase();
  if (!q) return state.images;
  return state.images.filter((im) => `${(im.tags || []).join(" ")} ${im.id} ${im.shortId}`.toLowerCase().includes(q));
}

function renderImages() {
  const body = $("#imagesBody");
  if (!state.current) {
    body.innerHTML = "";
    return;
  }
  if (state.errors.images && !state.images.length) {
    body.innerHTML = `<tr><td colspan="6" class="empty-cell"><b>加载镜像失败</b><span>${esc(state.errors.images)}</span></td></tr>`;
    return;
  }
  const list = filteredImages();
  if (!state.images.length) {
    body.innerHTML = `<tr><td colspan="6" class="empty-cell"><b>还没有镜像</b><span>点击「拉取镜像」从镜像仓库获取，例如 nginx:latest</span></td></tr>`;
    return;
  }
  if (!list.length) {
    body.innerHTML = `<tr><td colspan="6" class="empty-cell"><b>没有匹配的镜像</b><span>换个关键词试试</span></td></tr>`;
    return;
  }
  body.innerHTML = list
    .map((im) => {
      const tags = im.tags || [];
      const runRef = tags[0] || im.id;
      const tagsHTML = tags.length
        ? tags.map((t, i) => `<span class="repo-tag${i === 0 ? " primary" : ""}" title="${esc(t)}">${esc(t)}</span>`).join("")
        : `<span class="untagged">悬空镜像（无标签）</span>`;
      return `
      <tr data-iid="${esc(im.id)}">
        <td><div class="tag-list">${tagsHTML}</div></td>
        <td><span class="image-id" data-copy="${esc(im.id)}" title="点击复制完整镜像 ID">${esc(im.shortId)}</span></td>
        <td class="size-cell">${fmtBytes(im.size)}</td>
        <td class="time-cell" title="${esc(fmtAbsTime(im.created))}">${esc(fmtTime(im.created))}</td>
        <td class="size-cell">${im.containers >= 0 ? im.containers : "—"}</td>
        <td class="right">
          <div class="row-actions">
            <button class="act-btn primary" data-runimg="${esc(runRef)}" title="用此镜像运行容器">${ICON.play}运行</button>
            <button class="act-btn danger act-icon" data-delimg="${esc(im.id)}" title="删除镜像">${ICON.trash}</button>
          </div>
        </td>
      </tr>`;
    })
    .join("");
}

async function removeImage(id) {
  const im = state.images.find((x) => x.id === id);
  const label = im && im.tags && im.tags.length ? im.tags[0] : id.slice(7, 19);
  if (!confirm(`删除镜像「${label}」？\n若仍有容器使用该镜像会删除失败，需要先删除相关容器。`)) return;
  try {
    await api("/api/docker/image/remove", { connId: state.current.id, id, force: false });
    toast(`已删除镜像 ${label}`, "ok");
    await loadImages(true);
    loadOverview().catch(() => {});
  } catch (e) {
    toast(e.message, "error");
  }
}

async function pruneImages() {
  if (!confirm("清理所有悬空（无标签且未被使用）的镜像？")) return;
  const btn = $("#btnPrune");
  btn.disabled = true;
  try {
    const r = await api("/api/docker/image/prune", { connId: state.current.id });
    toast(`已清理 ${r.deleted} 个悬空镜像，释放 ${fmtBytes(r.spaceReclaimed)}`, "ok");
    await loadImages(true);
    loadOverview().catch(() => {});
  } catch (e) {
    toast(e.message, "error");
  } finally {
    btn.disabled = false;
  }
}

function openPullModal() {
  $("#pullImage").value = "";
  $("#pullStatus").hidden = true;
  $("#btnPullSubmit").disabled = false;
  $("#btnCancelPull").disabled = false;
  $("#pullModal").hidden = false;
  setTimeout(() => $("#pullImage").focus(), 30);
}

function closePullModal() {
  if (state.pulling) return;
  $("#pullModal").hidden = true;
}

async function submitPull() {
  const image = $("#pullImage").value.trim();
  if (!image) {
    toast("请填写要拉取的镜像，例如 nginx:latest", "error");
    return;
  }
  if (!state.current) return;
  const btn = $("#btnPullSubmit");
  const cancel = $("#btnCancelPull");
  state.pulling = true;
  btn.disabled = true;
  cancel.disabled = true;
  $("#pullStatus").hidden = false;
  $("#pullStatusText").textContent = `正在拉取 ${image}…（大镜像可能需要几分钟）`;
  try {
    await api("/api/docker/image/pull", { connId: state.current.id, image });
    toast(`已拉取镜像 ${image}`, "ok");
    state.pulling = false;
    $("#pullModal").hidden = true;
    await loadImages(true);
    loadOverview().catch(() => {});
  } catch (e) {
    $("#pullStatusText").textContent = "拉取失败：" + e.message;
    toast(e.message, "error");
  } finally {
    state.pulling = false;
    btn.disabled = false;
    cancel.disabled = false;
  }
}

/* ---------- 数据卷 ---------- */

async function loadVolumes(quiet) {
  const c = state.current;
  if (!c) return;
  try {
    const r = await api("/api/docker/volumes", { connId: c.id });
    if (!state.current || state.current.id !== c.id) return;
    state.volumes = r.volumes || [];
    state.errors.volumes = "";
  } catch (e) {
    if (!state.current || state.current.id !== c.id) return;
    state.errors.volumes = e.message;
    if (!quiet) toast(e.message, "error");
  }
  renderVolumes();
  updateTabCounts();
}

function renderVolumes() {
  const body = $("#volumesBody");
  if (!state.current) {
    body.innerHTML = "";
    return;
  }
  if (state.errors.volumes && !state.volumes.length) {
    body.innerHTML = `<tr><td colspan="6" class="empty-cell"><b>加载数据卷失败</b><span>${esc(state.errors.volumes)}</span></td></tr>`;
    return;
  }
  const q = state.volumeSearch.trim().toLowerCase();
  const list = q ? state.volumes.filter((v) => `${v.name} ${v.driver}`.toLowerCase().includes(q)) : state.volumes;
  if (!state.volumes.length) {
    body.innerHTML = `<tr><td colspan="6" class="empty-cell"><b>还没有数据卷</b><span>点击「新建数据卷」创建一个用于持久化数据</span></td></tr>`;
    return;
  }
  if (!list.length) {
    body.innerHTML = `<tr><td colspan="6" class="empty-cell"><b>没有匹配的数据卷</b></td></tr>`;
    return;
  }
  body.innerHTML = list
    .map(
      (v) => `
    <tr>
      <td><div class="cell-name"><span class="nm" title="${esc(v.name)}">${esc(v.name)}</span></div></td>
      <td><span class="tag-soft">${esc(v.driver || "local")}</span></td>
      <td class="size-cell">${v.size ? fmtBytes(v.size) : "—"}</td>
      <td>${v.inUse > 0 ? `<span class="tag-soft warn">被 ${v.inUse} 个容器引用</span>` : `<span class="muted" style="color:var(--faint)">—</span>`}</td>
      <td><div class="cell-image" title="${esc(v.mountpoint || "")}">${esc(v.mountpoint || "—")}</div></td>
      <td class="right">
        <button class="act-btn danger" data-delvol="${esc(v.name)}" ${v.inUse > 0 ? 'disabled title="仍被容器引用，无法删除"' : ""}>${ICON.trash}删除</button>
      </td>
    </tr>`,
    )
    .join("");
}

async function removeVolume(name) {
  if (!confirm(`删除数据卷「${name}」？\n卷中的所有数据都会被永久删除，无法恢复。`)) return;
  try {
    await api("/api/docker/volume/remove", { connId: state.current.id, name, force: false });
    toast(`已删除数据卷 ${name}`, "ok");
    await loadVolumes(true);
    loadOverview().catch(() => {});
  } catch (e) {
    toast(e.message, "error");
  }
}

/* ---------- 网络 ---------- */

async function loadNetworks(quiet) {
  const c = state.current;
  if (!c) return;
  try {
    const r = await api("/api/docker/networks", { connId: c.id });
    if (!state.current || state.current.id !== c.id) return;
    state.networks = r.networks || [];
    state.errors.networks = "";
  } catch (e) {
    if (!state.current || state.current.id !== c.id) return;
    state.errors.networks = e.message;
    if (!quiet) toast(e.message, "error");
  }
  renderNetworks();
  updateTabCounts();
}

function renderNetworks() {
  const body = $("#networksBody");
  if (!state.current) {
    body.innerHTML = "";
    return;
  }
  if (state.errors.networks && !state.networks.length) {
    body.innerHTML = `<tr><td colspan="5" class="empty-cell"><b>加载网络失败</b><span>${esc(state.errors.networks)}</span></td></tr>`;
    return;
  }
  const q = state.networkSearch.trim().toLowerCase();
  const list = q ? state.networks.filter((n) => `${n.name} ${n.driver} ${n.scope}`.toLowerCase().includes(q)) : state.networks;
  if (!state.networks.length) {
    body.innerHTML = `<tr><td colspan="5" class="empty-cell"><b>还没有网络</b><span>点击「新建网络」创建自定义桥接网络</span></td></tr>`;
    return;
  }
  if (!list.length) {
    body.innerHTML = `<tr><td colspan="5" class="empty-cell"><b>没有匹配的网络</b></td></tr>`;
    return;
  }
  body.innerHTML = list
    .map((n) => {
      const attached = (n.containers || []).map((c) => `<span class="chip">${esc(c)}</span>`).join(" ");
      const canDelete = !n.builtin && (n.containers || []).length === 0;
      const tip = n.builtin ? "内置网络不可删除" : (n.containers || []).length ? "仍有容器连接，先断开后再删除" : "删除网络";
      return `
      <tr>
        <td>
          <div class="cell-name">
            <span class="nm" title="${esc(n.name)}">${esc(n.name)}</span>
            ${n.builtin ? `<span class="tag-soft">内置</span>` : ""}
            ${n.internal ? `<span class="tag-soft warn">internal</span>` : ""}
            <span class="id-tag" data-copy="${esc(n.id.slice(0, 12))}" title="点击复制网络 ID">${esc(n.id.slice(0, 12))}</span>
          </div>
        </td>
        <td><span class="tag-soft">${esc(n.driver || "—")}</span></td>
        <td class="time-cell">${esc(n.scope || "—")}</td>
        <td><div class="port-chips" style="max-width:260px">${attached || `<span style="color:var(--faint)">—</span>`}</div></td>
        <td class="right">
          <button class="act-btn danger" data-delnet="${esc(n.id)}" ${canDelete ? "" : `disabled title="${esc(tip)}"`}>${ICON.trash}删除</button>
        </td>
      </tr>`;
    })
    .join("");
}

async function removeNetwork(id) {
  const n = state.networks.find((x) => x.id === id);
  if (!confirm(`删除网络「${n ? n.name : id}」？`)) return;
  try {
    await api("/api/docker/network/remove", { connId: state.current.id, id });
    toast(`已删除网络 ${n ? n.name : id}`, "ok");
    await loadNetworks(true);
    loadOverview().catch(() => {});
  } catch (e) {
    toast(e.message, "error");
  }
}

/* ---------- 运行容器 ---------- */

function openRunModal(image) {
  $("#rImage").value = image || "";
  $("#rName").value = "";
  $("#rCmd").value = "";
  $("#rPorts").value = "";
  $("#rEnv").value = "";
  $("#rAutoStart").checked = true;
  $("#runModal").hidden = false;
  setTimeout(() => (image ? $("#rName") : $("#rImage")).focus(), 30);
}

function closeRunModal() {
  $("#runModal").hidden = true;
}

async function submitRun() {
  const image = $("#rImage").value.trim();
  if (!image) {
    toast("请填写镜像，例如 nginx:latest", "error");
    return;
  }
  const btn = $("#btnRunSubmit");
  btn.disabled = true;
  btn.textContent = "创建中…";
  try {
    const r = await api("/api/docker/container/run", {
      connId: state.current.id,
      image,
      name: $("#rName").value.trim(),
      command: $("#rCmd").value.trim(),
      env: splitLines($("#rEnv").value),
      ports: splitLines($("#rPorts").value),
      autoStart: $("#rAutoStart").checked,
    });
    if (r.ok === false) {
      toast(r.error || "容器已创建但启动失败", "error");
    } else {
      toast(r.started ? `已创建并启动容器 ${r.name || r.id.slice(0, 12)}` : `已创建容器 ${r.name || r.id.slice(0, 12)}`, "ok");
    }
    closeRunModal();
    switchTab("containers");
    await loadContainers(true);
    loadOverview().catch(() => {});
  } catch (e) {
    toast(e.message, "error");
  } finally {
    btn.disabled = false;
    btn.textContent = "创建并运行";
  }
}

/* ---------- 数据卷 / 网络 新建弹窗 ---------- */

function openResourceModal(kind) {
  state.resourceKind = kind;
  const isVol = kind === "volume";
  $("#resourceTitle").textContent = isVol ? "新建数据卷" : "新建网络";
  $("#resourceNameLabel").textContent = isVol ? "卷名" : "网络名称";
  $("#resourceName").value = "";
  $("#resourceName").placeholder = isVol ? "例如：mysql-data" : "例如：app-net";
  $("#resourceDriverField").hidden = isVol;
  $("#resourceDriver").value = "bridge";
  $("#resourceHint").textContent = isVol
    ? "数据卷用于持久化容器数据（如数据库文件），删除后其中的数据不可恢复。"
    : "创建自定义网络后，连接到同一网络的容器可通过容器名互相解析；默认使用 bridge 驱动。";
  $("#resourceModal").hidden = false;
  setTimeout(() => $("#resourceName").focus(), 30);
}

function closeResourceModal() {
  $("#resourceModal").hidden = true;
}

async function saveResource() {
  const name = $("#resourceName").value.trim();
  if (!name) {
    toast(state.resourceKind === "volume" ? "请填写卷名" : "请填写网络名称", "error");
    return;
  }
  const btn = $("#btnSaveResource");
  btn.disabled = true;
  try {
    if (state.resourceKind === "volume") {
      await api("/api/docker/volume/create", { connId: state.current.id, name });
      toast(`已创建数据卷 ${name}`, "ok");
    } else {
      await api("/api/docker/network/create", { connId: state.current.id, name, driver: $("#resourceDriver").value });
      toast(`已创建网络 ${name}`, "ok");
    }
    closeResourceModal();
    if (state.resourceKind === "volume") await loadVolumes(true);
    else await loadNetworks(true);
    loadOverview().catch(() => {});
  } catch (e) {
    toast(e.message, "error");
  } finally {
    btn.disabled = false;
  }
}

/* ---------- 容器详情 ---------- */

async function openDetail(id, name, tab) {
  state.detail = { id, name: name || id.slice(0, 12) };
  state.detailInspect = null;
  state.logsText = "";
  $("#detailTitle").textContent = state.detail.name;
  $("#detailSub").textContent = id;
  $("#detailOverview").innerHTML = `<div class="empty"><span class="spinner"></span><b>正在读取容器信息…</b></div>`;
  $("#logBox").textContent = "选择「日志」后自动加载…";
  $("#execOut").textContent = "尚未执行命令";
  $("#execInput").value = "";
  $("#statsUpdated").textContent = "";
  ["mCpu", "mMem"].forEach((k) => ($("#" + k).textContent = "—"));
  $("#mCpuBar").style.width = "0%";
  $("#mMemBar").style.width = "0%";
  $("#detailModal").hidden = false;
  switchDetailTab(tab || "overview");
  await loadDetailOverview();
}

function closeDetail() {
  stopStats();
  $("#detailModal").hidden = true;
  state.detail = null;
  state.detailInspect = null;
}

function refreshDetail() {
  if (!state.detail) return;
  loadDetailOverview();
  if (state.detailTab === "logs") loadLogs();
  if (state.detailTab === "stats") pollStats();
}

function switchDetailTab(tab) {
  state.detailTab = tab;
  document.querySelectorAll("#detailTabs .dt").forEach((b) => b.classList.toggle("active", b.dataset.dtab === tab));
  ["overview", "logs", "stats", "exec"].forEach((t) => {
    $("#dtab-" + t).hidden = t !== tab;
  });
  if (tab === "logs") loadLogs();
  else if (tab === "stats") startStats();
  else stopStats();
  if (tab === "exec") setTimeout(() => $("#execInput").focus(), 30);
}

async function loadDetailOverview() {
  if (!state.detail) return;
  const id = state.detail.id;
  try {
    const d = await api("/api/docker/container", { connId: state.current.id, id });
    if (!state.detail || state.detail.id !== id) return;
    state.detailInspect = d;
    state.detail.name = d.name || state.detail.name;
    $("#detailTitle").textContent = state.detail.name;
    renderDetailOverview(d);
  } catch (e) {
    if (!state.detail || state.detail.id !== id) return;
    $("#detailOverview").innerHTML = `<div class="empty"><b>读取容器信息失败</b><span>${esc(e.message)}</span></div>`;
    if (state.detailTab === "overview") toast(e.message, "error");
  }
}

function miniTable(headers, rows) {
  if (!rows.length) return `<div style="font-size:12px;color:var(--faint)">—</div>`;
  return `<table class="mini-table"><thead><tr>${headers.map((h) => `<th>${esc(h)}</th>`).join("")}</tr></thead><tbody>${rows
    .map((r) => `<tr>${r.map((c) => `<td>${c}</td>`).join("")}</tr>`)
    .join("")}</tbody></table>`;
}

function renderDetailOverview(d) {
  const st = d.state || {};
  const cfg = d.config || {};
  const hc = d.hostConfig || {};
  const running = !!st.running;
  const paused = !!st.paused;
  let actions = "";
  if (running) {
    actions += `<button class="btn small" data-dact="stop">${ICON.stop}停止</button><button class="btn small" data-dact="restart">${ICON.restart}重启</button>`;
  } else if (paused) {
    actions += `<button class="btn small" data-dact="unpause">${ICON.resume}继续</button><button class="btn small" data-dact="stop">${ICON.stop}停止</button>`;
  } else {
    actions += `<button class="btn small primary" data-dact="start">${ICON.play}启动</button>`;
  }
  actions += `<button class="btn small ghost danger-text" data-dact="remove">${ICON.trash}删除</button>`;
  actions += `<button class="btn small ghost" data-dtabjump="logs">${ICON.logs}查看日志</button>`;

  const cmdParts = [...(cfg.entrypoint || []), ...(cfg.cmd || [])].filter((x) => x !== undefined && x !== null && x !== "");
  const cmdDisplay = cmdParts.length ? cmdParts.join(" ") : [d.path, ...(d.args || [])].filter(Boolean).join(" ");

  const stateRows = [
    ["状态", `${esc(stateLabel(st.status))}${st.status ? `（${esc(st.status)}）` : ""}`],
    ["运行时长", running ? `${esc(fmtTime(st.startedAt))}启动` : "未运行"],
    ["退出码", esc(String(st.exitCode ?? "—"))],
    ["PID", esc(String(st.pid ?? "—"))],
    ["启动时间", esc(fmtAbsTime(st.startedAt))],
    ["结束时间", esc(fmtAbsTime(st.finishedAt))],
    ["重启策略", `${esc((hc.restartPolicy && hc.restartPolicy.name) || "no")}${hc.restartPolicy && hc.restartPolicy.maximumRetryCount ? " × " + hc.restartPolicy.maximumRetryCount : ""}`],
    ["网络模式", esc(hc.networkMode || "—")],
    ["特权模式", hc.privileged ? "是" : "否"],
    ["自动移除", hc.autoRemove ? "是" : "否"],
  ];
  if (st.oomKilled) stateRows.splice(3, 0, ["OOM 终止", "是（内存超限被终止）"]);

  const portsRows = [];
  const ports = (d.networkSettings && d.networkSettings.ports) || {};
  for (const [cport, binds] of Object.entries(ports)) {
    if (!binds || !binds.length) {
      portsRows.push([`<span class="mono">${esc(cport)}</span>`, `<span style="color:var(--faint)">仅暴露，未映射宿主端口</span>`]);
    } else {
      for (const b of binds) {
        const hp = `${b.HostIp && b.HostIp !== "0.0.0.0" && b.HostIp !== "::" ? b.HostIp + ":" : ""}${b.HostPort || ""}`;
        portsRows.push([`<span class="mono">${esc(hp || "随机")}</span>`, `<span class="mono">→ ${esc(cport)}</span>`]);
      }
    }
  }

  const netRows = Object.entries((d.networkSettings && d.networkSettings.networks) || {}).map(([name, n]) => [
    `<b>${esc(name)}</b>`,
    `<span class="mono">${esc(n.ipAddress || "—")}</span>`,
    `<span class="mono">${esc(n.gateway || "—")}</span>`,
  ]);

  const mountRows = (d.mounts || []).map((m) => [
    `<span class="tag-soft">${esc(m.type || "—")}</span>`,
    `<span class="mono">${esc(m.source || m.name || "—")}</span>`,
    `<span class="mono">${esc(m.destination || "—")}</span>`,
    `<span style="white-space:nowrap">${m.rw ? "读写" : "只读"}</span>`,
  ]);

  const envRows = (cfg.env || []).map((s) => {
    const i = s.indexOf("=");
    const k = i < 0 ? s : s.slice(0, i);
    const v = i < 0 ? "" : s.slice(i + 1);
    return [`<span class="mono">${esc(k)}</span>`, `<span class="mono">${esc(v)}</span>`];
  });

  const labels = cfg.labels || {};
  const labelKeys = Object.keys(labels).sort();
  const labelRows = labelKeys.map((k) => [`<span class="mono">${esc(k)}</span>`, `<span class="mono">${esc(labels[k])}</span>`]);

  $("#detailOverview").innerHTML = `
    <div class="ov-card">
      <div style="display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap;margin-bottom:10px">
        <div style="display:flex;align-items:center;gap:8px;min-width:0">
          <span class="state-pill ${esc(st.status || "")}"><span class="status-dot ${esc(st.status || "")}"></span>${esc(stateLabel(st.status || ""))}</span>
          <span class="cell-image" title="${esc(cfg.image || "")}">${esc(cfg.image || "")}</span>
        </div>
        <div class="ov-actions">${actions}</div>
      </div>
      <dl class="ov-kv">
        <dt>容器 ID</dt><dd class="mono"><span class="id-tag" data-copyval="${esc(d.id)}" style="cursor:pointer">${esc(d.id)}</span></dd>
        <dt>启动命令</dt><dd class="mono">${esc(cmdDisplay || "—")}</dd>
        <dt>创建时间</dt><dd>${esc(fmtAbsTime(d.created))}</dd>
        <dt>退出码</dt><dd>${st.exitCode ?? "—"}${st.error ? ` · <span style="color:var(--danger)">${esc(st.error)}</span>` : ""}</dd>
      </dl>
    </div>
    <div class="ov-grid">
      <div class="ov-card">
        <h4>状态详情</h4>
        <dl class="ov-kv">${stateRows.map(([k, v]) => `<dt>${esc(k)}</dt><dd>${v}</dd>`).join("")}</dl>
      </div>
      <div class="ov-card">
        <h4>网络与端口</h4>
        ${netRows.length ? miniTable(["网络", "IP 地址", "网关"], netRows) : `<div style="font-size:12px;color:var(--faint)">未连接网络</div>`}
        <div style="height:10px"></div>
        ${miniTable(["宿主端口", "容器端口"], portsRows)}
      </div>
      <div class="ov-card">
        <h4>挂载</h4>
        ${miniTable(["类型", "源", "容器内路径", "权限"], mountRows)}
      </div>
      <div class="ov-card">
        <h4>环境变量（${envRows.length}）</h4>
        <div style="max-height:230px;overflow:auto">${miniTable(["变量", "值"], envRows)}</div>
      </div>
      ${
        labelRows.length
          ? `<div class="ov-card" style="grid-column:1/-1"><h4>标签（${labelRows.length}）</h4>${miniTable(["键", "值"], labelRows)}</div>`
          : ""
      }
    </div>`;
}

async function loadLogs() {
  if (!state.detail) return;
  const id = state.detail.id;
  const box = $("#logBox");
  box.textContent = "加载日志中…";
  try {
    const r = await api("/api/docker/container/logs", { connId: state.current.id, id, tail: Number($("#logTail").value) || 300 });
    if (!state.detail || state.detail.id !== id) return;
    state.logsText = r.logs || "";
    box.textContent = state.logsText || "（暂无日志输出）";
    box.scrollTop = box.scrollHeight;
  } catch (e) {
    if (!state.detail || state.detail.id !== id) return;
    box.textContent = "加载日志失败：" + e.message;
  }
}

function startStats() {
  stopStats();
  pollStats();
  state.statsTimer = setInterval(pollStats, 2500);
}

function stopStats() {
  if (state.statsTimer) {
    clearInterval(state.statsTimer);
    state.statsTimer = null;
  }
}

async function pollStats() {
  if (!state.detail) return;
  const id = state.detail.id;
  try {
    const s = await api("/api/docker/container/stats", { connId: state.current.id, id });
    if (!state.detail || state.detail.id !== id) return;
    renderStats(s);
  } catch (e) {
    if (!state.detail || state.detail.id !== id) return;
    $("#statsUpdated").textContent = "读取监控失败：" + e.message;
  }
}

function renderStats(s) {
  const cpu = Math.max(0, Number(s.cpuPercent) || 0);
  $("#mCpu").textContent = `${cpu.toFixed(2)}%`;
  $("#mCpuBar").style.width = `${Math.min(100, cpu)}%`;
  const memPct = Math.max(0, Number(s.memPercent) || 0);
  $("#mMem").textContent = `${fmtBytes(s.memUsage)} / ${fmtBytes(s.memLimit)}`;
  $("#mMemBar").style.width = `${Math.min(100, memPct)}%`;
  $("#mMemSub").textContent = `占内存上限 ${memPct.toFixed(1)}%`;
  $("#mNet").textContent = `↓ ${fmtBytes(s.netRx)}  ↑ ${fmtBytes(s.netTx)}`;
  $("#mNetSub").textContent = "自容器启动累计（接收 / 发送）";
  $("#mPids").textContent = `${s.pids ?? 0} 个进程`;
  $("#mBlockSub").textContent = `磁盘读 ${fmtBytes(s.blockRead)} · 写 ${fmtBytes(s.blockWrite)}`;
  $("#statsUpdated").textContent = `更新于 ${new Date().toLocaleTimeString()}`;
}

async function runExec() {
  if (!state.detail) return;
  const cmd = $("#execInput").value.trim();
  if (!cmd) {
    $("#execInput").focus();
    return;
  }
  const out = $("#execOut");
  const btn = $("#btnExec");
  btn.disabled = true;
  out.textContent = `$ ${cmd}\n执行中…`;
  try {
    const r = await api("/api/docker/container/exec", { connId: state.current.id, id: state.detail.id, command: cmd });
    out.textContent = `$ ${cmd}\n${r.output || "（无输出）"}\n\n[exit ${r.exitCode} · ${r.durationMs} ms]`;
    out.scrollTop = out.scrollHeight;
  } catch (e) {
    out.textContent = `$ ${cmd}\n错误：${e.message}`;
  } finally {
    btn.disabled = false;
  }
}

/* ---------- Tab 切换 ---------- */

function updateTabCounts() {
  $("#tabCountContainers").textContent = String(state.counts.total ?? state.containers.length ?? 0);
  $("#tabCountImages").textContent = String(state.images.length);
  $("#tabCountVolumes").textContent = String(state.volumes.length);
  $("#tabCountNetworks").textContent = String(state.networks.length);
}

function switchTab(tab) {
  state.tab = tab;
  document.querySelectorAll("#tabs .tab").forEach((b) => b.classList.toggle("active", b.dataset.tab === tab));
  ["containers", "images", "volumes", "networks", "info"].forEach((t) => {
    $("#tab-" + t).hidden = t !== tab;
  });
  if (tab === "info") renderInfo();
}

/* ---------- 事件绑定 ---------- */

$("#btnNewConn").addEventListener("click", () => openConnModal(null));
$("#btnWelcomeNew").addEventListener("click", () => openConnModal(null));
$("#btnCloseConn").addEventListener("click", closeConnModal);
$("#btnCancelConn").addEventListener("click", closeConnModal);
$("#btnTestConn").addEventListener("click", testConn);
$("#btnSaveConn").addEventListener("click", saveConn);
$("#fMode").addEventListener("change", () => syncConnMode(false));
$("#fTls").addEventListener("change", () => {
  const p = $("#fPort");
  if ($("#fMode").value === "tcp" && (p.value === "2375" || p.value === "2376" || p.value === "")) p.value = $("#fTls").checked ? 2376 : 2375;
});
document.querySelectorAll("#connModal input").forEach((inp) =>
  inp.addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      saveConn();
    }
  }),
);

$("#connList").addEventListener("click", (e) => {
  const edit = e.target.closest("[data-edit]");
  if (edit) {
    e.stopPropagation();
    openConnModal(state.conns.find((c) => c.id === edit.dataset.edit));
    return;
  }
  const del = e.target.closest("[data-del]");
  if (del) {
    e.stopPropagation();
    removeConn(del.dataset.del);
    return;
  }
  const li = e.target.closest(".conn-item");
  if (li) {
    const c = state.conns.find((x) => x.id === li.dataset.id);
    if (c && (!state.current || state.current.id !== c.id)) selectConn(c);
  }
});

$("#btnRefreshAll").addEventListener("click", () => refreshAll(false));

$("#tabs").addEventListener("click", (e) => {
  const b = e.target.closest(".tab");
  if (b) switchTab(b.dataset.tab);
});

/* 容器列表事件 */
$("#containersBody").addEventListener("click", (e) => {
  const copy = e.target.closest("[data-copy]");
  if (copy) {
    e.stopPropagation();
    copyText(copy.dataset.copy, "已复制容器 ID");
    return;
  }
  const btn = e.target.closest("[data-cact]");
  if (btn) {
    e.stopPropagation();
    const tr = btn.closest("tr");
    handleContainerAction(tr.dataset.cid, tr.dataset.cname, btn.dataset.cact, btn);
    return;
  }
  const logsBtn = e.target.closest("[data-clogs]");
  if (logsBtn) {
    e.stopPropagation();
    const tr = logsBtn.closest("tr");
    openDetail(tr.dataset.cid, tr.dataset.cname, "logs");
    return;
  }
  const delBtn = e.target.closest("[data-cdel]");
  if (delBtn) {
    e.stopPropagation();
    const tr = delBtn.closest("tr");
    removeContainer(tr.dataset.cid, tr.dataset.cname);
    return;
  }
  const tr = e.target.closest("tr[data-cid]");
  if (tr) openDetail(tr.dataset.cid, tr.dataset.cname, "overview");
});

$("#containerSearch").addEventListener("input", (e) => {
  state.containerSearch = e.target.value;
  renderContainers();
});
$("#containerFilter").addEventListener("click", (e) => {
  const b = e.target.closest("button[data-filter]");
  if (!b) return;
  state.containerFilter = b.dataset.filter;
  document.querySelectorAll("#containerFilter button").forEach((x) => x.classList.toggle("active", x === b));
  renderContainers();
});
$("#btnRefreshContainers").addEventListener("click", () => loadContainers(false));

/* 镜像事件 */
$("#imagesBody").addEventListener("click", (e) => {
  const copy = e.target.closest("[data-copy]");
  if (copy) {
    copyText(copy.dataset.copy, "已复制镜像 ID");
    return;
  }
  const runBtn = e.target.closest("[data-runimg]");
  if (runBtn) {
    openRunModal(runBtn.dataset.runimg);
    return;
  }
  const delBtn = e.target.closest("[data-delimg]");
  if (delBtn) removeImage(delBtn.dataset.delimg);
});
$("#imageSearch").addEventListener("input", (e) => {
  state.imageSearch = e.target.value;
  renderImages();
});
$("#btnRefreshImages").addEventListener("click", () => loadImages(false));
$("#btnPull").addEventListener("click", openPullModal);
$("#btnPrune").addEventListener("click", pruneImages);
$("#btnClosePull").addEventListener("click", closePullModal);
$("#btnCancelPull").addEventListener("click", closePullModal);
$("#btnPullSubmit").addEventListener("click", submitPull);
$("#pullImage").addEventListener("keydown", (e) => {
  if (e.key === "Enter") {
    e.preventDefault();
    if (!state.pulling) submitPull();
  }
});

/* 数据卷 / 网络事件 */
$("#volumesBody").addEventListener("click", (e) => {
  const b = e.target.closest("[data-delvol]");
  if (b) removeVolume(b.dataset.delvol);
});
$("#volumeSearch").addEventListener("input", (e) => {
  state.volumeSearch = e.target.value;
  renderVolumes();
});
$("#btnRefreshVolumes").addEventListener("click", () => loadVolumes(false));
$("#btnNewVolume").addEventListener("click", () => openResourceModal("volume"));
$("#networksBody").addEventListener("click", (e) => {
  const copy = e.target.closest("[data-copy]");
  if (copy) {
    copyText(copy.dataset.copy, "已复制网络 ID");
    return;
  }
  const b = e.target.closest("[data-delnet]");
  if (b) removeNetwork(b.dataset.delnet);
});
$("#networkSearch").addEventListener("input", (e) => {
  state.networkSearch = e.target.value;
  renderNetworks();
});
$("#btnRefreshNetworks").addEventListener("click", () => loadNetworks(false));
$("#btnNewNetwork").addEventListener("click", () => openResourceModal("network"));
$("#btnRefreshInfo").addEventListener("click", () => loadOverview().catch((e) => toast(e.message, "error")));
$("#btnCloseResource").addEventListener("click", closeResourceModal);
$("#btnCancelResource").addEventListener("click", closeResourceModal);
$("#btnSaveResource").addEventListener("click", saveResource);
$("#resourceName").addEventListener("keydown", (e) => {
  if (e.key === "Enter") {
    e.preventDefault();
    saveResource();
  }
});

/* 运行容器弹窗 */
$("#btnRunContainer").addEventListener("click", () => openRunModal(""));
$("#btnCloseRun").addEventListener("click", closeRunModal);
$("#btnCancelRun").addEventListener("click", closeRunModal);
$("#btnRunSubmit").addEventListener("click", submitRun);

/* 详情弹窗 */
$("#btnCloseDetail").addEventListener("click", closeDetail);
$("#detailTabs").addEventListener("click", (e) => {
  const b = e.target.closest(".dt");
  if (b) switchDetailTab(b.dataset.dtab);
});
$("#detailOverview").addEventListener("click", async (e) => {
  const copy = e.target.closest("[data-copyval]");
  if (copy) {
    copyText(copy.dataset.copyval, "已复制容器 ID");
    return;
  }
  const jump = e.target.closest("[data-dtabjump]");
  if (jump) {
    switchDetailTab(jump.dataset.dtabjump);
    return;
  }
  const act = e.target.closest("[data-dact]");
  if (!act || !state.detail) return;
  const action = act.dataset.dact;
  const id = state.detail.id;
  const name = state.detail.name;
  if (action === "remove") {
    removeContainer(id, name);
    return;
  }
  act.disabled = true;
  await handleContainerAction(id, name, action, act);
});
$("#logTail").addEventListener("change", loadLogs);
$("#btnRefreshLogs").addEventListener("click", loadLogs);
$("#btnCopyLogs").addEventListener("click", () => copyText(state.logsText || "", "已复制日志"));
$("#btnStatsRefresh").addEventListener("click", pollStats);
$("#btnExec").addEventListener("click", runExec);
$("#execInput").addEventListener("keydown", (e) => {
  if (e.key === "Enter") {
    e.preventDefault();
    runExec();
  }
});

/* 点击遮罩关闭 / Esc 关闭 */
const maskClosers = [
  ["#connModal", closeConnModal],
  ["#runModal", closeRunModal],
  ["#pullModal", closePullModal],
  ["#resourceModal", closeResourceModal],
  ["#detailModal", closeDetail],
];
maskClosers.forEach(([sel, fn]) => {
  $(sel).addEventListener("mousedown", (e) => {
    if (e.target === $(sel)) fn();
  });
});
document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape") return;
  if (!$("#detailModal").hidden) return closeDetail();
  if (!$("#connModal").hidden) return closeConnModal();
  if (!$("#runModal").hidden) return closeRunModal();
  if (!$("#resourceModal").hidden) return closeResourceModal();
  if (!$("#pullModal").hidden) return closePullModal();
});

/* ---------- 初始化 ---------- */

(async () => {
  if (!TOKEN) {
    toast("缺少授权令牌，请从 Kite 启动器打开 Docker 插件", "error");
    return;
  }
  updateWelcome();
  renderContainers();
  renderImages();
  renderVolumes();
  renderNetworks();
  renderInfo();
  await loadConns();
  if (state.conns.length && !state.current) {
    try {
      const kv = await api("/api/kv/docker.lastConn");
      if (kv && kv.exists && typeof kv.value === "string") {
        const c = state.conns.find((x) => x.id === kv.value);
        if (c) {
          await selectConn(c);
          return;
        }
      }
    } catch {}
  }
  updateWelcome();
})();
