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
  term: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4.5" width="18" height="15" rx="2.5"/><path d="M7 9.5l3 2.5-3 2.5M12.5 14.5H17"/></svg>',
  tag: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M3.5 12.2V4.5a1 1 0 0 1 1-1h7.7a1 1 0 0 1 .7.3l7.6 7.6a1 1 0 0 1 0 1.4l-7.7 7.7a1 1 0 0 1-1.4 0l-7.6-7.6a1 1 0 0 1-.3-.7z"/><circle cx="7.8" cy="7.8" r="1.25"/></svg>',
  push: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 15V4M7.5 8.5 12 4l4.5 4.5M5 14v4.5A1.5 1.5 0 0 0 6.5 20h11a1.5 1.5 0 0 0 1.5-1.5V14"/></svg>',
  history: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M3.5 12a8.5 8.5 0 1 0 2.6-6.1M3.5 4.5V9H8"/><path d="M12 7.5V12l3 1.8"/></svg>',
  download: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 4v11M7.5 10.5 12 15l4.5-4.5M5 19.5h14"/></svg>',
  folder: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M3.5 6.5A1.5 1.5 0 0 1 5 5h4l2 2h8a1.5 1.5 0 0 1 1.5 1.5v9A1.5 1.5 0 0 1 19 19H5a1.5 1.5 0 0 1-1.5-1.5z"/></svg>',
  file: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M6 3.5h8l4 4V20a.5.5 0 0 1-.5.5h-11A.5.5 0 0 1 6 20z"/><path d="M14 3.5v4h4"/></svg>',
  link: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1"/></svg>',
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
  // 0.10 扩展
  selectedContainers: new Set(),
  logsRaw: [],
  logsFollow: false,
  logsAbort: null,
  logsRenderScheduled: false,
  events: [],
  eventKeys: new Set(),
  eventFilter: "all",
  eventsActive: false,
  eventsPaused: false,
  eventsAbort: null,
  eventsRenderScheduled: false,
  eventsLastTime: 0,
  files: {
    id: null, name: "", path: "/", parent: "/", entries: [], truncated: false,
    loading: false, active: "", previewPath: "", previewName: "", previewSeq: 0, previewUrl: "",
  },
  statsHistory: { cpu: [], mem: [] },
  buildFiles: [],
  buildAbort: null,
  pullAbort: null,
  pushAbort: null,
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

async function apiGet(path) {
  const res = await fetch(path, { headers: { "X-Kite-Token": TOKEN } });
  let data = null;
  try {
    data = await res.json();
  } catch {}
  if (!res.ok) throw new Error((data && data.error) || "请求失败：" + res.status);
  return data;
}

// readNDJSON 逐行解析流式 NDJSON 响应；onEvent 返回 false 可提前中止读取。
async function readNDJSON(res, onEvent) {
  if (!res.body || !res.body.getReader) throw new Error("当前浏览器不支持流式读取");
  const reader = res.body.getReader();
  const dec = new TextDecoder();
  let buf = "";
  try {
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      buf += dec.decode(value, { stream: true });
      let idx;
      while ((idx = buf.indexOf("\n")) >= 0) {
        const line = buf.slice(0, idx).trim();
        buf = buf.slice(idx + 1);
        if (!line) continue;
        let ev;
        try {
          ev = JSON.parse(line);
        } catch {
          continue;
        }
        if (onEvent(ev) === false) return;
      }
    }
    buf += dec.decode();
    const rest = buf.trim();
    if (rest) {
      try {
        onEvent(JSON.parse(rest));
      } catch {}
    }
  } finally {
    try {
      reader.releaseLock();
    } catch {}
  }
}

async function postStream(url, body, onEvent, signal) {
  const res = await fetch(url, {
    method: "POST",
    headers: { "X-Kite-Token": TOKEN, "Content-Type": "application/json" },
    body: JSON.stringify(body),
    signal,
  });
  if (!res.ok) {
    let msg = "请求失败：" + res.status;
    try {
      const j = await res.json();
      if (j && j.error) msg = j.error;
    } catch {}
    throw new Error(msg);
  }
  await readNDJSON(res, onEvent);
}

async function getStream(url, onEvent, signal) {
  const res = await fetch(url, { headers: { "X-Kite-Token": TOKEN }, signal });
  if (!res.ok) {
    let msg = "请求失败：" + res.status;
    try {
      const j = await res.json();
      if (j && j.error) msg = j.error;
    } catch {}
    throw new Error(msg);
  }
  await readNDJSON(res, onEvent);
}

/* 统一二次确认弹窗 / 输入弹窗 */
let confirmResolver = null;
function askConfirm(title, message, okLabel) {
  return new Promise((resolve) => {
    if (confirmResolver) {
      const prev = confirmResolver;
      confirmResolver = null;
      prev(false);
    }
    confirmResolver = resolve;
    $("#confirmTitle").textContent = title || "确认操作";
    $("#confirmMessage").textContent = message || "";
    $("#btnConfirmOk").textContent = okLabel || "确认";
    $("#confirmModal").hidden = false;
    setTimeout(() => $("#btnConfirmOk").focus(), 30);
  });
}
function resolveConfirm(v) {
  const r = confirmResolver;
  confirmResolver = null;
  $("#confirmModal").hidden = true;
  if (r) r(v);
}
let inputResolver = null;
function askInput(opts) {
  return new Promise((resolve) => {
    if (inputResolver) {
      const prev = inputResolver;
      inputResolver = null;
      prev(null);
    }
    inputResolver = resolve;
    $("#inputTitle").textContent = opts.title || "输入";
    $("#inputLabel").textContent = opts.label || "值";
    $("#inputHint").textContent = opts.hint || "";
    const input = $("#inputValue");
    input.value = opts.value || "";
    input.placeholder = opts.placeholder || "";
    $("#inputModal").hidden = false;
    setTimeout(() => {
      input.focus();
      input.select();
    }, 30);
  });
}
function resolveInput(v) {
  const r = inputResolver;
  inputResolver = null;
  $("#inputModal").hidden = true;
  if (r) r(v);
}

function joinContainerPath(dir, name) {
  if (!dir || dir === "/") return "/" + name;
  return dir.replace(/\/+$/, "") + "/" + name;
}
function datetimeToUnix(val) {
  if (!val) return "";
  const d = new Date(val);
  if (isNaN(d.getTime())) return "";
  return String(Math.floor(d.getTime() / 1000));
}
function arrayBufferToBase64(buf) {
  const bytes = new Uint8Array(buf);
  let binary = "";
  const chunk = 0x8000;
  for (let i = 0; i < bytes.length; i += chunk) {
    binary += String.fromCharCode.apply(null, bytes.subarray(i, i + chunk));
  }
  return btoa(binary);
}
function downloadBlob(blob, filename) {
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename || "download.bin";
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 4000);
}
function filenameFromDisposition(header, fallback) {
  if (!header) return fallback;
  const star = /filename\*=UTF-8''([^;]+)/i.exec(header);
  if (star) {
    try {
      return decodeURIComponent(star[1]);
    } catch {}
  }
  const plain = /filename="?([^";]+)"?/i.exec(header);
  return plain ? plain[1] : fallback;
}
async function fetchErrorMsg(res) {
  let msg = "请求失败：" + res.status;
  try {
    const j = await res.json();
    if (j && j.error) msg = j.error;
  } catch {}
  return msg;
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
  stopEventsStream();
  resetFilesState(null);
  state.selectedContainers = new Set();
  clearEvents();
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
  closeDetail();
  stopEventsStream();
  resetFilesState(null);
  state.selectedContainers = new Set();
  clearEvents();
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
  const tls = $("#fTls").checked;
  $("#tlsFields").hidden = !(mode === "tcp" && tls);
  $("#connHint").textContent =
    mode === "ssh"
      ? "通过 SSH 登录服务器后访问远端 Docker Socket（默认 /var/run/docker.sock），无需开放 2375。主机指纹留空时首次连接自动信任并记录（TOFU），之后指纹变化会拒绝连接。"
      : tls
        ? "HTTPS 连接 Docker Engine API（默认 2376）：未填 CA 证书时跳过证书校验；填写 CA 后按 CA 校验，勾选「跳过校验」可关闭；同时填写客户端证书与私钥启用 mTLS。"
        : "直连远程 Docker Engine API（默认 2375，明文 HTTP）。请仅在可信内网中使用。";
  const portEl = $("#fPort");
  const known = ["22", "2375", "2376"];
  if (force || portEl.value === "" || known.includes(portEl.value)) {
    portEl.value = defaultPortFor(mode, tls);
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
  const keyPass = $("#fKeyPass");
  keyPass.value = "";
  keyPass.placeholder = c && c.hasKeyPassphrase ? "已保存（留空表示不修改）" : "私钥未加密可留空";
  $("#fSocket").value = c ? c.socket || "/var/run/docker.sock" : "/var/run/docker.sock";
  $("#fFingerprint").value = c ? c.hostFingerprint || "" : "";
  $("#fTls").checked = c ? !!c.tls : false;
  $("#fTlsSkipVerify").checked = c ? !!c.tlsSkipVerify : false;
  $("#fTlsCA").value = c ? c.tlsCaCert || "" : "";
  $("#fTlsCert").value = c ? c.tlsClientCert || "" : "";
  const tlsKey = $("#fTlsKey");
  tlsKey.value = "";
  tlsKey.placeholder = c && c.hasTlsClientKey ? "已保存（留空表示不修改）" : "-----BEGIN PRIVATE KEY-----…";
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
    keyPassphrase: $("#fKeyPass").value,
    socket: $("#fSocket").value.trim(),
    hostFingerprint: $("#fFingerprint").value.trim(),
    tlsSkipVerify: $("#fTlsSkipVerify").checked,
    tlsCaCert: $("#fTlsCA").value.trim(),
    tlsClientCert: $("#fTlsCert").value.trim(),
    tlsClientKey: $("#fTlsKey").value,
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
  if (state.tab === "events") startEventsStream(true);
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
    const alive = new Set(state.containers.map((x) => x.id));
    state.selectedContainers = new Set([...state.selectedContainers].filter((id) => alive.has(id)));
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
  const canTerm = c.state === "running";
  return (
    main +
    `<button class="act-btn act-icon" data-cterm title="${canTerm ? "打开交互式终端（exec）" : "容器未运行，无法打开终端"}" ${canTerm ? "" : "disabled"}>${ICON.term}</button>` +
    `<button class="act-btn act-icon" data-clogs title="查看日志与详情">${ICON.logs}</button>` +
    `<button class="act-btn danger act-icon" data-cdel title="删除容器">${ICON.trash}</button>`
  );
}

function renderContainers() {
  const body = $("#containersBody");
  const list = filteredContainers();
  if (!state.current) {
    body.innerHTML = "";
    updateBatchBar();
    return;
  }
  if (state.errors.containers && !state.containers.length) {
    body.innerHTML = `<tr><td colspan="7" class="empty-cell"><b>加载容器失败</b><span>${esc(state.errors.containers)}</span></td></tr>`;
    updateBatchBar();
    return;
  }
  if (!state.containers.length) {
    body.innerHTML = `<tr><td colspan="7" class="empty-cell"><b>还没有容器</b><span>点击右上角「运行容器」，或从镜像页启动一个</span></td></tr>`;
    updateBatchBar();
    return;
  }
  if (!list.length) {
    body.innerHTML = `<tr><td colspan="7" class="empty-cell"><b>没有匹配的容器</b><span>调整搜索词或筛选条件</span></td></tr>`;
    updateBatchBar();
    return;
  }
  body.innerHTML = list
    .map((c) => {
      const sid = c.id.slice(0, 12);
      const checked = state.selectedContainers.has(c.id);
      return `
      <tr class="clickable${checked ? " selected" : ""}" data-cid="${esc(c.id)}" data-cname="${esc(c.name)}">
        <td class="chk-col"><input type="checkbox" class="row-check" data-check="${esc(c.id)}" ${checked ? "checked" : ""} title="选择容器" /></td>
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
  updateBatchBar();
}

function updateBatchBar() {
  const bar = $("#containerBatchBar");
  if (!bar) return;
  const n = state.selectedContainers.size;
  bar.hidden = n === 0;
  $("#batchCount").textContent = String(n);
  const list = state.current ? filteredContainers() : [];
  const all = $("#checkAllContainers");
  if (all) {
    const sel = list.filter((c) => state.selectedContainers.has(c.id)).length;
    all.disabled = list.length === 0;
    all.checked = list.length > 0 && sel === list.length;
    all.indeterminate = sel > 0 && sel < list.length;
  }
}

function toggleContainerSelect(id, on) {
  if (on) state.selectedContainers.add(id);
  else state.selectedContainers.delete(id);
  renderContainers();
}

async function batchContainerAction(action) {
  if (!state.current) return;
  const ids = [...state.selectedContainers];
  if (!ids.length) return;
  const labels = { start: "启动", stop: "停止", restart: "重启", remove: "删除" };
  let targets = state.containers.filter((c) => state.selectedContainers.has(c.id));
  if (action === "start") targets = targets.filter((c) => c.state !== "running" && c.state !== "paused");
  if (action === "stop" || action === "restart") targets = targets.filter((c) => c.state === "running" || c.state === "paused");
  if (!targets.length) {
    toast(`选中的容器中没有可${labels[action] || action}的容器`, "error");
    return;
  }
  if (action === "remove") {
    const ok = await askConfirm(
      `批量删除 ${targets.length} 个容器`,
      `将强制停止并删除以下容器：\n${targets.slice(0, 8).map((c) => "· " + c.name).join("\n")}${targets.length > 8 ? `\n… 以及另外 ${targets.length - 8} 个` : ""}\n\n未持久化到数据卷的数据将丢失，操作不可恢复。`,
      `删除 ${targets.length} 个`,
    );
    if (!ok) return;
  }
  let okCount = 0;
  const failures = [];
  for (let i = 0; i < targets.length; i++) {
    const c = targets[i];
    toast(`正在批量${labels[action] || action}（${i + 1}/${targets.length}）· ${c.name}`);
    try {
      if (action === "remove") {
        await api("/api/docker/container/remove", { connId: state.current.id, id: c.id, force: true });
      } else {
        await api("/api/docker/container/action", { connId: state.current.id, id: c.id, action });
      }
      okCount++;
    } catch (e) {
      failures.push(`${c.name}：${e.message}`);
    }
  }
  if (action === "remove") {
    targets.forEach((c) => state.selectedContainers.delete(c.id));
  } else {
    state.selectedContainers.clear();
  }
  const doneLabel = labels[action] || action;
  if (failures.length) {
    toast(`批量${doneLabel}完成：成功 ${okCount} 个，失败 ${failures.length} 个（${failures[0]}${failures.length > 1 ? " 等" : ""}）`, "error");
  } else {
    toast(`已批量${doneLabel} ${okCount} 个容器`, "ok");
  }
  await loadContainers(true);
  loadOverview().catch(() => {});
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
  const ok = await askConfirm(
    "删除容器",
    `删除容器「${name}」？\n运行中的容器会被强制停止；未持久化到数据卷的数据将丢失，操作不可恢复。`,
    "删除容器",
  );
  if (!ok) return;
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
            <button class="act-btn act-icon" data-tagimg title="打标签（docker tag）">${ICON.tag}</button>
            <button class="act-btn act-icon" data-pushimg title="推送到镜像仓库（docker push）">${ICON.push}</button>
            <button class="act-btn act-icon" data-histimg title="查看镜像历史与层">${ICON.history}</button>
            <button class="act-btn act-icon" data-exportimg title="导出为 tar（docker save）">${ICON.download}</button>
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
  const ok = await askConfirm("删除镜像", `删除镜像「${label}」？\n若仍有容器使用该镜像会删除失败，需要先删除相关容器。`, "删除镜像");
  if (!ok) return;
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
  const ok = await askConfirm("清理悬空镜像", "清理所有悬空（无标签且未被使用）的镜像？\n可释放磁盘空间，不影响已有容器与带标签镜像。", "清理");
  if (!ok) return;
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
  $("#pullStatusText").textContent = "正在拉取…";
  $("#btnPullSubmit").disabled = false;
  $("#btnCancelPull").disabled = false;
  state.pulling = false;
  state.pullAbort = null;
  $("#pullModal").hidden = false;
  setTimeout(() => $("#pullImage").focus(), 30);
}

function closePullModal() {
  if (state.pulling && state.pullAbort) {
    // 拉取进行中：取消按钮作为「中止拉取」使用
    state.pullAbort.abort();
    return;
  }
  if (state.pulling) return;
  $("#pullModal").hidden = true;
}

async function submitPull() {
  const image = $("#pullImage").value.trim();
  if (!image) {
    toast("请填写要拉取的镜像，例如 nginx:latest", "error");
    return;
  }
  if (!state.current || state.pulling) return;
  const connId = state.current.id;
  const btn = $("#btnPullSubmit");
  const statusText = $("#pullStatusText");
  const ac = new AbortController();
  state.pulling = true;
  state.pullAbort = ac;
  btn.disabled = true;
  $("#btnCancelPull").disabled = false;
  $("#pullStatus").hidden = false;
  statusText.textContent = `正在拉取 ${image}…（大镜像可能需要几分钟，可点取消中止）`;
  let lastLine = "";
  let streamErr = "";
  let done = false;
  try {
    await postStream(
      "/api/docker/image/pull/stream",
      { connId, image },
      (ev) => {
        if (ev.t === "error") {
          streamErr = ev.message || "拉取失败";
          return false;
        }
        if (ev.t === "done") {
          done = true;
          return;
        }
        if (ev.t === "progress" && ev.status) {
          const line = `${ev.status}${ev.id ? " · " + ev.id : ""}${ev.progress ? " " + ev.progress : ""}`;
          if (line !== lastLine) {
            lastLine = line;
            statusText.textContent = `正在拉取 ${image}… ${line}`;
          }
        }
      },
      ac.signal,
    );
    if (streamErr) throw new Error(streamErr);
    if (!done) throw new Error("拉取连接已中断，请重试");
    state.pulling = false;
    state.pullAbort = null;
    toast(`已拉取镜像 ${image}`, "ok");
    $("#pullModal").hidden = true;
    await loadImages(true);
    loadOverview().catch(() => {});
  } catch (e) {
    if (e && e.name === "AbortError") {
      statusText.textContent = "已取消拉取";
      toast("已取消拉取镜像", "error");
    } else {
      statusText.textContent = "拉取失败：" + (e.message || e);
      toast(e.message || String(e), "error");
    }
  } finally {
    state.pulling = false;
    state.pullAbort = null;
    btn.disabled = false;
    $("#btnCancelPull").disabled = false;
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
  const ok = await askConfirm("删除数据卷", `删除数据卷「${name}」？\n卷中的所有数据都会被永久删除，无法恢复。`, "删除数据卷");
  if (!ok) return;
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
  const ok = await askConfirm("删除网络", `删除网络「${n ? n.name : id}」？\n只有未连接容器的自定义网络可以删除。`, "删除网络");
  if (!ok) return;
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
  $("#rBinds").value = "";
  $("#rLabels").value = "";
  $("#rNetwork").value = "";
  $("#rRestart").value = "no";
  $("#rRestartRetry").value = "3";
  $("#rRestartRetryWrap").hidden = true;
  $("#rUser").value = "";
  $("#rWorkdir").value = "";
  $("#rHostname").value = "";
  $("#rMemory").value = "";
  $("#rCpus").value = "";
  ["rPrivileged", "rReadOnly", "rAutoRemove", "rTty", "rInit"].forEach((id) => ($("#" + id).checked = false));
  $("#rAutoStart").checked = true;
  const dl = $("#runNetworkList");
  dl.innerHTML = (state.networks || [])
    .filter((n) => n && n.name)
    .map((n) => `<option value="${esc(n.name)}">${esc(n.driver || "")}${n.builtin ? " · 内置" : ""}</option>`)
    .join("");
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
    const restart = $("#rRestart").value;
    const payload = {
      connId: state.current.id,
      image,
      name: $("#rName").value.trim(),
      command: $("#rCmd").value.trim(),
      env: splitLines($("#rEnv").value),
      ports: splitLines($("#rPorts").value),
      binds: splitLines($("#rBinds").value),
      labels: splitLines($("#rLabels").value),
      networkMode: $("#rNetwork").value.trim(),
      restartPolicy: restart === "on-failure" ? `on-failure:${Math.max(0, Number($("#rRestartRetry").value) || 0)}` : restart,
      runUser: $("#rUser").value.trim(),
      workingDir: $("#rWorkdir").value.trim(),
      hostname: $("#rHostname").value.trim(),
      memoryMB: Math.max(0, Math.floor(Number($("#rMemory").value) || 0)),
      cpus: Math.max(0, Number($("#rCpus").value) || 0),
      privileged: $("#rPrivileged").checked,
      readOnlyRootfs: $("#rReadOnly").checked,
      autoRemove: $("#rAutoRemove").checked,
      tty: $("#rTty").checked,
      init: $("#rInit").checked,
      autoStart: $("#rAutoStart").checked,
    };
    const r = await api("/api/docker/container/run", payload);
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
  stopLogFollow(true);
  state.logsRaw = [];
  state.logsFollow = false;
  state.logsText = "";
  state.logsRenderScheduled = false;
  state.statsHistory = { cpu: [], mem: [] };
  resetFilesState(id, name || id.slice(0, 12));
  state.detail = { id, name: name || id.slice(0, 12) };
  state.detailInspect = null;
  $("#detailTitle").textContent = state.detail.name;
  $("#detailSub").textContent = id;
  $("#detailOverview").innerHTML = `<div class="empty"><span class="spinner"></span><b>正在读取容器信息…</b></div>`;
  $("#logBox").textContent = "选择「日志」后自动加载…";
  $("#logFilter").value = "";
  $("#logSince").value = "";
  $("#logUntil").value = "";
  $("#logTimestamps").checked = false;
  $("#logStatus").textContent = "";
  $("#logStatus").className = "log-status";
  updateLogFollowBtn();
  $("#execOut").textContent = "尚未执行命令";
  $("#execInput").value = "";
  $("#statsUpdated").textContent = "";
  ["mCpu", "mMem"].forEach((k) => ($("#" + k).textContent = "—"));
  $("#mCpuBar").style.width = "0%";
  $("#mMemBar").style.width = "0%";
  renderSparks();
  $("#detailModal").hidden = false;
  switchDetailTab(tab || "overview");
  await loadDetailOverview();
}

function closeDetail() {
  stopStats();
  stopLogFollow(true);
  if (state.files.previewUrl) {
    URL.revokeObjectURL(state.files.previewUrl);
    state.files.previewUrl = "";
  }
  state.files.previewSeq++;
  resetFilesState(null);
  $("#detailModal").hidden = true;
  state.detail = null;
  state.detailInspect = null;
}

function refreshDetail() {
  if (!state.detail) return;
  loadDetailOverview();
  if (state.detailTab === "logs") loadLogs();
  if (state.detailTab === "stats") pollStats();
  if (state.detailTab === "files") loadFiles(state.files.path || "/");
}

function switchDetailTab(tab) {
  state.detailTab = tab;
  document.querySelectorAll("#detailTabs .dt").forEach((b) => b.classList.toggle("active", b.dataset.dtab === tab));
  ["overview", "logs", "stats", "exec", "files"].forEach((t) => {
    $("#dtab-" + t).hidden = t !== tab;
  });
  if (tab !== "logs") stopLogFollow(true);
  if (tab === "logs") loadLogs();
  else if (tab === "stats") startStats();
  else stopStats();
  if (tab === "exec") setTimeout(() => $("#execInput").focus(), 30);
  if (tab === "files" && state.detail) {
    if (state.files.id !== state.detail.id) resetFilesState(state.detail.id, state.detail.name);
    loadFiles(state.files.path || "/");
  }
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
  if (cfg.hostname) stateRows.push(["主机名", esc(cfg.hostname)]);
  if (cfg.user) stateRows.push(["运行用户", esc(cfg.user)]);
  if (cfg.workingDir) stateRows.push(["工作目录", `<span class="mono">${esc(cfg.workingDir)}</span>`]);
  if (Number(hc.memory) > 0) stateRows.push(["内存限制", fmtBytes(hc.memory)]);
  if (Number(hc.nanoCpus) > 0) stateRows.push(["CPU 限制", `${(Number(hc.nanoCpus) / 1e9).toFixed(2)} 核`]);
  if (hc.readonlyRootfs) stateRows.push(["只读根文件系统", "是"]);
  if (cfg.init || hc.init) stateRows.push(["Init 进程", "已启用"]);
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

function updateLogFollowBtn() {
  const btn = $("#btnLogFollow");
  if (!btn) return;
  btn.classList.toggle("follow-on", state.logsFollow);
  btn.textContent = state.logsFollow ? "■ 停止跟随" : "▶ 实时跟随";
}

function stopLogFollow(silent) {
  const was = state.logsFollow;
  if (state.logsAbort) {
    const ac = state.logsAbort;
    state.logsAbort = null;
    try {
      ac.abort();
    } catch {}
  }
  state.logsFollow = false;
  updateLogFollowBtn();
  if (was && !silent && state.detail) {
    state.logStatusNote = "已停止跟随";
    state.logStatusErr = false;
    renderLogsView(false);
  }
}

function renderLogsView(toBottom) {
  const box = $("#logBox");
  if (!box) return;
  const raw = state.logsRaw || [];
  const kw = ($("#logFilter").value || "").trim().toLowerCase();
  const lines = kw ? raw.filter((l) => l.toLowerCase().includes(kw)) : raw;
  let text;
  if (!raw.length) text = state.logsFollow ? "等待新日志…" : "（暂无日志输出）";
  else if (!lines.length) text = kw ? "（没有匹配关键字的日志行）" : "（暂无日志输出）";
  else text = lines.join("\n");
  box.textContent = text;
  state.logsText = lines.join("\n");
  const status = $("#logStatus");
  if (status) {
    const parts = [];
    if (state.logsFollow) parts.push("实时跟随中");
    parts.push(`共 ${raw.length} 行`);
    if (kw) parts.push(`匹配 ${lines.length} 行`);
    if (state.logStatusNote) parts.push(state.logStatusNote);
    status.textContent = parts.join(" · ");
    status.className = "log-status" + (state.logsFollow ? " on" : state.logStatusErr ? " err" : "");
  }
  if (toBottom) box.scrollTop = box.scrollHeight;
}

function scheduleLogsRender() {
  if (state.logsRenderScheduled) return;
  state.logsRenderScheduled = true;
  requestAnimationFrame(() => {
    state.logsRenderScheduled = false;
    const box = $("#logBox");
    let stick = true;
    if (box) stick = box.scrollHeight - box.scrollTop - box.clientHeight < 90;
    renderLogsView(stick);
  });
}

async function startLogFollow() {
  if (!state.detail || state.logsFollow) return;
  const id = state.detail.id;
  stopLogFollow(true);
  state.logsRaw = [];
  state.logsFollow = true;
  state.logStatusNote = "";
  state.logStatusErr = false;
  updateLogFollowBtn();
  renderLogsView(true);

  const ac = new AbortController();
  state.logsAbort = ac;
  const params = new URLSearchParams({
    connId: state.current.id,
    id,
    tail: String(Number($("#logTail").value) || 300),
    follow: "1",
    timestamps: $("#logTimestamps").checked ? "1" : "0",
  });
  const since = datetimeToUnix($("#logSince").value);
  if (since) params.set("since", since);
  const until = datetimeToUnix($("#logUntil").value);
  if (until) params.set("until", until);
  try {
    await getStream(
      "/api/docker/container/logs/stream?" + params.toString(),
      (ev) => {
        if (!state.detail || state.detail.id !== id) return false;
        if (ev.t === "start") return;
        if (ev.t === "line") {
          state.logsRaw.push(String(ev.text ?? ""));
          if (state.logsRaw.length > 5000) state.logsRaw.splice(0, state.logsRaw.length - 5000);
          scheduleLogsRender();
          return;
        }
        if (ev.t === "error") {
          state.logStatusNote = "跟随出错：" + (ev.message || "未知错误");
          state.logStatusErr = true;
          return false;
        }
        if (ev.t === "end") {
          state.logStatusNote = "日志流已结束";
          return false;
        }
      },
      ac.signal,
    );
    if (state.logsAbort === ac) {
      state.logsFollow = false;
      state.logsAbort = null;
      if (!state.logStatusNote) state.logStatusNote = "日志流已结束";
      updateLogFollowBtn();
      renderLogsView(false);
    }
  } catch (e) {
    if (e && e.name === "AbortError") return;
    if (state.logsAbort === ac) {
      state.logsFollow = false;
      state.logsAbort = null;
      state.logStatusNote = "跟随失败：" + (e.message || e);
      state.logStatusErr = true;
      updateLogFollowBtn();
      renderLogsView(false);
    }
  }
}

function toggleLogFollow() {
  if (state.logsFollow) stopLogFollow(false);
  else startLogFollow();
}

async function loadLogs() {
  if (!state.detail) return;
  stopLogFollow(true);
  const id = state.detail.id;
  const box = $("#logBox");
  box.textContent = "加载日志中…";
  state.logStatusNote = "";
  state.logStatusErr = false;
  const status = $("#logStatus");
  if (status) {
    status.textContent = "";
    status.className = "log-status";
  }
  try {
    const r = await api("/api/docker/container/logs", {
      connId: state.current.id,
      id,
      tail: Number($("#logTail").value) || 300,
      since: datetimeToUnix($("#logSince").value),
      until: datetimeToUnix($("#logUntil").value),
      timestamps: $("#logTimestamps").checked,
    });
    if (!state.detail || state.detail.id !== id) return;
    const text = String(r.logs || "");
    state.logsRaw = text ? text.replace(/\n$/, "").split(/\r?\n/) : [];
    renderLogsView(true);
  } catch (e) {
    if (!state.detail || state.detail.id !== id) return;
    state.logsRaw = [];
    state.logStatusNote = "加载失败：" + e.message;
    state.logStatusErr = true;
    renderLogsView(false);
    box.textContent = "加载日志失败：" + e.message;
  }
}

async function downloadLogs() {
  if (!state.detail) return;
  const params = new URLSearchParams({
    connId: state.current.id,
    id: state.detail.id,
    tail: String(Number($("#logTail").value) || 500),
    timestamps: $("#logTimestamps").checked ? "1" : "0",
  });
  const since = datetimeToUnix($("#logSince").value);
  if (since) params.set("since", since);
  const until = datetimeToUnix($("#logUntil").value);
  if (until) params.set("until", until);
  const kw = ($("#logFilter").value || "").trim();
  if (kw) params.set("filter", kw);
  try {
    const res = await fetch("/api/docker/container/logs/download?" + params.toString(), { headers: { "X-Kite-Token": TOKEN } });
    if (!res.ok) throw new Error(await fetchErrorMsg(res));
    const blob = await res.blob();
    const name = filenameFromDisposition(res.headers.get("Content-Disposition"), `container-${state.detail.id.slice(0, 12)}-logs.txt`);
    downloadBlob(blob, name);
    toast("日志已开始下载", "ok");
  } catch (e) {
    toast(e.message || String(e), "error");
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
  const hist = state.statsHistory;
  hist.cpu.push(Math.min(100, Math.max(0, cpu)));
  hist.mem.push(Math.min(100, Math.max(0, memPct)));
  if (hist.cpu.length > 40) hist.cpu.shift();
  if (hist.mem.length > 40) hist.mem.shift();
  renderSparks();
}

function renderSparks() {
  const NS = "http://www.w3.org/2000/svg";
  const draw = (sel, arr, kind) => {
    const svg = $(sel);
    if (!svg) return;
    while (svg.firstChild) svg.removeChild(svg.firstChild);
    for (const y of [8, 23, 38]) {
      const l = document.createElementNS(NS, "line");
      l.setAttribute("x1", "0");
      l.setAttribute("x2", "300");
      l.setAttribute("y1", String(y));
      l.setAttribute("y2", String(y));
      l.setAttribute("class", "spark-grid-line");
      svg.appendChild(l);
    }
    const data = arr || [];
    if (data.length < 2) {
      const txt = document.createElementNS(NS, "text");
      txt.setAttribute("x", "150");
      txt.setAttribute("y", "27");
      txt.setAttribute("text-anchor", "middle");
      txt.setAttribute("class", "spark-empty");
      txt.textContent = "采样中，等待下一次刷新…";
      svg.appendChild(txt);
      return;
    }
    const peak = Math.max(...data.map((v) => Math.min(100, Math.max(0, Number(v) || 0))), 0.1);
    const want = peak * 1.25;
    const steps = [1, 2, 5, 10, 25, 50, 100];
    const niceMax = steps.find((s) => want <= s) || 100;
    svg.setAttribute("data-max", String(niceMax));
    const label = document.createElementNS(NS, "title");
    label.textContent = `纵轴 0–${niceMax}%（最近 ${data.length} 次采样）`;
    svg.appendChild(label);
    const pts = data
      .map((v, i) => `${((i / (data.length - 1)) * 300).toFixed(1)},${(42 - (Math.min(niceMax, Math.max(0, v)) / niceMax) * 36).toFixed(2)}`)
      .join(" ");
    const poly = document.createElementNS(NS, "polygon");
    poly.setAttribute("points", `0,46 ${pts} 300,46`);
    poly.setAttribute("class", "spark-fill" + (kind === "mem" ? " mem" : ""));
    svg.appendChild(poly);
    const line = document.createElementNS(NS, "polyline");
    line.setAttribute("points", pts);
    line.setAttribute("class", "spark-line" + (kind === "mem" ? " mem" : ""));
    svg.appendChild(line);
  };
  draw("#cpuSpark", state.statsHistory.cpu, "cpu");
  draw("#memSpark", state.statsHistory.mem, "mem");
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
  const ev = $("#tabCountEvents");
  if (ev) ev.textContent = String(state.events.length);
}

function switchTab(tab) {
  state.tab = tab;
  document.querySelectorAll("#tabs .tab").forEach((b) => b.classList.toggle("active", b.dataset.tab === tab));
  ["containers", "images", "volumes", "networks", "events", "info"].forEach((t) => {
    $("#tab-" + t).hidden = t !== tab;
  });
  if (tab === "info") renderInfo();
  if (tab === "events" && state.current) startEventsStream(false);
  else if (tab !== "events") stopEventsStream();
}

/* ---------- 事件绑定 ---------- */

$("#btnNewConn").addEventListener("click", () => openConnModal(null));
$("#btnWelcomeNew").addEventListener("click", () => openConnModal(null));
$("#btnCloseConn").addEventListener("click", closeConnModal);
$("#btnCancelConn").addEventListener("click", closeConnModal);
$("#btnTestConn").addEventListener("click", testConn);
$("#btnSaveConn").addEventListener("click", saveConn);
$("#fMode").addEventListener("change", () => syncConnMode(false));
$("#fTls").addEventListener("change", () => syncConnMode(false));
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
  const chk = e.target.closest("input[data-check]");
  if (chk) {
    e.stopPropagation();
    toggleContainerSelect(chk.dataset.check, chk.checked);
    return;
  }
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
  const termBtn = e.target.closest("[data-cterm]");
  if (termBtn) {
    e.stopPropagation();
    if (termBtn.disabled) return;
    const tr = termBtn.closest("tr");
    openTerminal(tr.dataset.cid, tr.dataset.cname);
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
$("#checkAllContainers").addEventListener("change", (e) => {
  const list = filteredContainers();
  if (e.target.checked) list.forEach((c) => state.selectedContainers.add(c.id));
  else list.forEach((c) => state.selectedContainers.delete(c.id));
  renderContainers();
});
$("#containerBatchBar").addEventListener("click", (e) => {
  const b = e.target.closest("[data-batch]");
  if (!b) return;
  const action = b.dataset.batch;
  if (action === "clear") {
    state.selectedContainers.clear();
    renderContainers();
    return;
  }
  batchContainerAction(action);
});

/* 镜像事件 */
$("#imagesBody").addEventListener("click", (e) => {
  const copy = e.target.closest("[data-copy]");
  if (copy) {
    copyText(copy.dataset.copy, "已复制镜像 ID");
    return;
  }
  const row = e.target.closest("tr[data-iid]");
  const im = row ? state.images.find((x) => x.id === row.dataset.iid) : null;
  if (e.target.closest("[data-tagimg]")) {
    if (im) openTagModal(im);
    return;
  }
  if (e.target.closest("[data-pushimg]")) {
    if (im) openPushModal(im.tags && im.tags[0] ? im.tags[0] : im.id);
    return;
  }
  if (e.target.closest("[data-histimg]")) {
    if (im) openHistoryModal(im);
    return;
  }
  if (e.target.closest("[data-exportimg]")) {
    if (im) exportImage(im);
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
$("#btnBuildImage").addEventListener("click", openBuildModal);
$("#btnImportImage").addEventListener("click", () => $("#imageImportFile").click());
$("#imageImportFile").addEventListener("change", async (e) => {
  const file = e.target.files && e.target.files[0];
  e.target.value = "";
  if (!file) return;
  if (!state.current) return;
  const btn = $("#btnImportImage");
  btn.disabled = true;
  const old = btn.textContent;
  btn.textContent = "导入中…";
  toast(`正在导入镜像（${fmtBytes(file.size)}）…`);
  try {
    const res = await fetch("/api/docker/image/import?connId=" + encodeURIComponent(state.current.id), {
      method: "POST",
      headers: { "X-Kite-Token": TOKEN, "Content-Type": "application/x-tar" },
      body: file,
    });
    if (!res.ok) throw new Error(await fetchErrorMsg(res));
    const r = await res.json();
    const loaded = r.loaded && r.loaded.length ? r.loaded.join("、") : "完成";
    toast(`镜像已导入：${loaded}`, "ok");
    await loadImages(true);
    loadOverview().catch(() => {});
  } catch (err) {
    toast("导入镜像失败：" + (err.message || err), "error");
  } finally {
    btn.disabled = false;
    btn.textContent = old;
  }
});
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
$("#btnLogFollow").addEventListener("click", toggleLogFollow);
$("#btnDownloadLogs").addEventListener("click", downloadLogs);
$("#logFilter").addEventListener("input", () => renderLogsView(false));
$("#logTimestamps").addEventListener("change", () => {
  if (state.logsFollow) startLogFollow();
  else loadLogs();
});
$("#logSince").addEventListener("change", () => {
  if (state.logsFollow) startLogFollow();
  else loadLogs();
});
$("#logUntil").addEventListener("change", () => {
  if (state.logsFollow) startLogFollow();
  else loadLogs();
});
$("#btnStatsRefresh").addEventListener("click", pollStats);

/* 文件页签 */
$("#btnFileUp").addEventListener("click", () => {
  if (!state.detail) return;
  loadFiles(state.files.parent || "/");
});
$("#btnFileGo").addEventListener("click", () => loadFiles(($("#filePath").value || "/").trim()));
$("#filePath").addEventListener("keydown", (e) => {
  if (e.key === "Enter") {
    e.preventDefault();
    loadFiles(($("#filePath").value || "/").trim());
  }
});
$("#btnFileRefresh").addEventListener("click", () => loadFiles(state.files.path || "/"));
$("#btnFileUpload").addEventListener("click", () => $("#fileUploadInput").click());
$("#fileUploadInput").addEventListener("change", async (e) => {
  const files = [...(e.target.files || [])];
  e.target.value = "";
  if (!files.length) return;
  await uploadFilesToContainer(files);
});
$("#btnFileMkdir").addEventListener("click", mkdirInContainer);
$("#filesBody").addEventListener("click", (e) => {
  const tr = e.target.closest("tr[data-fname]");
  if (!tr) return;
  const entry = state.files.entries.find((x) => x.name === tr.dataset.fname);
  if (!entry) return;
  const dl = e.target.closest("[data-fdownload]");
  if (dl) {
    e.stopPropagation();
    if (!dl.disabled) downloadFileEntry(entry);
    return;
  }
  const del = e.target.closest("[data-fdel]");
  if (del) {
    e.stopPropagation();
    deleteFileEntry(entry);
    return;
  }
  if (entry.type === "dir") loadFiles(joinContainerPath(state.files.path, entry.name));
  else previewFileEntry(entry);
});
$("#btnFilePreviewDownload").addEventListener("click", () => {
  if (state.files.previewPath) downloadContainerPath(state.files.previewPath, state.files.previewName);
});

/* 事件页签 */
$("#eventFilter").addEventListener("click", (e) => {
  const b = e.target.closest("button[data-etype]");
  if (!b) return;
  state.eventFilter = b.dataset.etype;
  document.querySelectorAll("#eventFilter button").forEach((x) => x.classList.toggle("active", x === b));
  renderEvents();
});
$("#btnEventToggle").addEventListener("click", toggleEvents);
$("#btnEventClear").addEventListener("click", clearEvents);
$("#btnEventRefresh").addEventListener("click", () => startEventsStream(true));

/* 运行容器扩展绑定 */
$("#rRestart").addEventListener("change", () => {
  $("#rRestartRetryWrap").hidden = $("#rRestart").value !== "on-failure";
});

/* 构建 / 推送 / 标签 / 历史 / 清理 弹窗 */
$("#btnCloseBuild").addEventListener("click", closeBuildModal);
$("#btnBuildClose2").addEventListener("click", closeBuildModal);
$("#btnBuildCancel").addEventListener("click", () => {
  if (state.buildAbort) {
    try {
      state.buildAbort.abort();
    } catch {}
  }
});
$("#btnBuildSubmit").addEventListener("click", submitBuild);
$("#btnBuildAddFiles").addEventListener("click", () => $("#buildFilesInput").click());
$("#buildFilesInput").addEventListener("change", (e) => {
  const picked = [...(e.target.files || [])];
  e.target.value = "";
  for (const f of picked) {
    const idx = state.buildFiles.findIndex((x) => x.name === f.name);
    if (idx >= 0) state.buildFiles[idx] = f;
    else state.buildFiles.push(f);
  }
  renderBuildFiles();
});
$("#btnBuildClearFiles").addEventListener("click", () => {
  state.buildFiles = [];
  renderBuildFiles();
});

$("#btnClosePush").addEventListener("click", closePushModal);
$("#btnCancelPush").addEventListener("click", closePushModal);
$("#btnPushSubmit").addEventListener("click", submitPush);
$("#btnPushCancel").addEventListener("click", () => {
  if (state.pushAbort) {
    try {
      state.pushAbort.abort();
    } catch {}
  }
});

$("#btnCloseTag").addEventListener("click", closeTagModal);
$("#btnCancelTag").addEventListener("click", closeTagModal);
$("#btnSubmitTag").addEventListener("click", submitTag);
$("#btnCloseHistory").addEventListener("click", closeHistoryModal);
$("#btnClosePrune").addEventListener("click", closePruneModal);
$("#btnCancelPrune").addEventListener("click", closePruneModal);
$("#btnSubmitPrune").addEventListener("click", submitPrune);
$("#btnPrunePanel").addEventListener("click", openPruneModal);

/* 通用确认 / 输入弹窗 */
$("#btnConfirmOk").addEventListener("click", () => resolveConfirm(true));
$("#btnConfirmCancel").addEventListener("click", () => resolveConfirm(false));
$("#btnCloseConfirm").addEventListener("click", () => resolveConfirm(false));
$("#btnSubmitInput").addEventListener("click", () => resolveInput($("#inputValue").value));
$("#btnCancelInput").addEventListener("click", () => resolveInput(null));
$("#btnCloseInput").addEventListener("click", () => resolveInput(null));
$("#inputValue").addEventListener("keydown", (e) => {
  if (e.key === "Enter") {
    e.preventDefault();
    resolveInput($("#inputValue").value);
  }
});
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
  ["#buildModal", closeBuildModal],
  ["#pushModal", closePushModal],
  ["#tagModal", closeTagModal],
  ["#historyModal", closeHistoryModal],
  ["#pruneModal", closePruneModal],
  ["#confirmModal", () => resolveConfirm(false)],
  ["#inputModal", () => resolveInput(null)],
];
maskClosers.forEach(([sel, fn]) => {
  $(sel).addEventListener("mousedown", (e) => {
    if (e.target === $(sel)) fn();
  });
});
document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape") return;
  if (!$("#terminalModal").hidden) return; // 终端打开时 Esc 留给容器内程序（vim 等）
  if (!$("#confirmModal").hidden) return resolveConfirm(false);
  if (!$("#inputModal").hidden) return resolveInput(null);
  if (!$("#buildModal").hidden) return closeBuildModal();
  if (!$("#pushModal").hidden) return closePushModal();
  if (!$("#tagModal").hidden) return closeTagModal();
  if (!$("#historyModal").hidden) return closeHistoryModal();
  if (!$("#pruneModal").hidden) return closePruneModal();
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


/* ---------- 交互式容器终端（xterm.js + WebSocket + Docker exec TTY） ---------- */
const termState = {
  ws: null,
  terminal: null,
  fit: null,
  container: null,
  open: false,
  connected: false,
  exited: false,
  gotReady: false,
  serverError: "",
  resizeObs: null,
};

function terminalGlobals() {
  const TC = window.Terminal || (window.xterm && window.xterm.Terminal);
  const FA = window.FitAddon;
  const FC = FA && (FA.FitAddon || FA);
  return { TerminalCtor: TC, FitCtor: FC };
}
function setTermStatus(text, cls) {
  const el = $("#termStatus");
  el.textContent = text;
  el.className = "term-status" + (cls ? " " + cls : "");
}
function showTermOverlay(text, isError) {
  const ov = $("#termOverlay");
  ov.hidden = false;
  ov.classList.toggle("error", !!isError);
  const sp = ov.querySelector(".spinner");
  if (sp) sp.hidden = !!isError;
  $("#termOverlayText").textContent = text;
}
function hideTermOverlay() {
  $("#termOverlay").hidden = true;
}
function termWrite(text) {
  if (termState.terminal) termState.terminal.write(text);
}
function termWriteBytes(bytes) {
  if (termState.terminal) termState.terminal.write(bytes);
}

function ensureTerminal() {
  if (termState.terminal) return true;
  const { TerminalCtor, FitCtor } = terminalGlobals();
  if (!TerminalCtor || !FitCtor) {
    toast("终端组件加载失败（vendor/xterm.js）", "error");
    return false;
  }
  const term = new TerminalCtor({
    cursorBlink: true,
    cursorStyle: "block",
    convertEol: false,
    allowTransparency: false,
    scrollback: 5000,
    fontSize: 13,
    lineHeight: 1.15,
    fontFamily: 'ui-monospace, "Cascadia Code", "JetBrains Mono", Consolas, "Courier New", monospace',
    theme: {
      background: "#0e1117",
      foreground: "#d7e2f0",
      cursor: "#7aa2ff",
      cursorAccent: "#0e1117",
      selectionBackground: "rgba(110, 134, 255, 0.35)",
      black: "#1b2130",
      red: "#ff6b6b",
      green: "#34d399",
      yellow: "#fbbf24",
      blue: "#6e86ff",
      magenta: "#c084fc",
      cyan: "#67e8f9",
      white: "#d7e2f0",
      brightBlack: "#667085",
      brightRed: "#ff8a8a",
      brightGreen: "#6ee7b7",
      brightYellow: "#fcd34d",
      brightBlue: "#93b4ff",
      brightMagenta: "#d8b4fe",
      brightCyan: "#a5f3fc",
      brightWhite: "#ffffff",
    },
  });
  const fit = new FitCtor();
  term.loadAddon(fit);
  term.open($("#termWrap"));
  termState.terminal = term;
  termState.fit = fit;
  term.onData((data) => sendTerminalInput(data));
  term.onResize(({ cols, rows }) => {
    if (termState.connected) sendTerminalMsg({ type: "resize", cols, rows });
  });
  term.attachCustomKeyEventHandler((e) => {
    if (e.type !== "keydown") return true;
    const key = (e.key || "").toLowerCase();
    if ((e.ctrlKey || e.metaKey) && e.shiftKey && key === "c") {
      const sel = term.getSelection();
      if (sel) copyText(sel, "已复制选中文本");
      return false;
    }
    if ((e.ctrlKey || e.metaKey) && !e.altKey && key === "v") {
      terminalPasteFromClipboard();
      return false;
    }
    return true;
  });
  termState.resizeObs = new ResizeObserver(() => {
    if (termState.open) fitTerminal();
  });
  termState.resizeObs.observe($("#termWrap"));
  $("#termWrap").addEventListener("contextmenu", async (e) => {
    e.preventDefault();
    const sel = term.getSelection();
    if (sel) {
      copyText(sel, "已复制选中文本");
      return;
    }
    await terminalPasteFromClipboard();
  });
  // 浏览器自带粘贴事件（右键菜单 / 触屏 / 系统粘贴），避免重复发送
  document.addEventListener("paste", (e) => {
    if (!termState.open) return;
    const ae = document.activeElement;
    if (!ae || !ae.closest || !ae.closest("#termWrap")) return;
    const text = e.clipboardData && e.clipboardData.getData("text");
    if (text) {
      e.preventDefault();
      termPasteText(text);
    }
  });
  return true;
}
async function terminalPasteFromClipboard() {
  try {
    const text = await navigator.clipboard.readText();
    if (text) termPasteText(text);
  } catch (e) {
    toast("无法读取剪贴板，请使用 Ctrl+Shift+V 或右键菜单粘贴", "error");
  }
}
function termPasteText(text) {
  if (!termState.connected) return;
  const t = termState.terminal;
  if (t && typeof t.paste === "function") t.paste(text);
  else sendTerminalInput(text);
}
function fitTerminal() {
  if (!termState.fit) return;
  try {
    termState.fit.fit();
  } catch {}
}
function sendTerminalMsg(msg) {
  const ws = termState.ws;
  if (!ws || ws.readyState !== WebSocket.OPEN) return false;
  try {
    ws.send(JSON.stringify(msg));
    return true;
  } catch {
    return false;
  }
}
function sendTerminalInput(data) {
  if (!data) return;
  sendTerminalMsg({ type: "input", data });
}
function closeTerminalSocket() {
  const ws = termState.ws;
  termState.ws = null;
  termState.connected = false;
  if (ws) {
    try {
      ws.close();
    } catch {}
  }
}
function openTerminal(id, name) {
  if (!state.current) {
    toast("请先选择连接", "error");
    return;
  }
  if (!TOKEN) {
    toast("缺少授权令牌，请从 Kite 启动器打开 Docker 插件", "error");
    return;
  }
  if (!/^https?:$/.test(location.protocol)) {
    toast("当前页面地址不支持 WebSocket 终端", "error");
    return;
  }
  termState.container = { id, name: name || id.slice(0, 12) };
  $("#termTitle").textContent = "终端 · " + termState.container.name;
  $("#termSub").textContent = id;
  $("#termExitInfo").textContent = "";
  $("#termExitInfo").className = "";
  const savedShell = localStorage.getItem("kite.docker.termShell");
  if (savedShell && Array.from($("#termShell").options).some((o) => o.value === savedShell)) $("#termShell").value = savedShell;
  const savedUser = localStorage.getItem("kite.docker.termUser");
  if (savedUser !== null) $("#termUser").value = savedUser;
  $("#terminalModal").hidden = false;
  termState.open = true;
  ensureTerminal();
  if (termState.terminal) termState.terminal.reset();
  requestAnimationFrame(() => {
    fitTerminal();
    connectTerminal();
  });
}
function connectTerminal() {
  if (!termState.container || !state.current) return;
  closeTerminalSocket();
  const shell = $("#termShell").value;
  const user = $("#termUser").value.trim();
  localStorage.setItem("kite.docker.termShell", shell);
  localStorage.setItem("kite.docker.termUser", user);
  const params = new URLSearchParams({ connId: state.current.id, container: termState.container.id, shell, user });
  const proto = location.protocol === "https:" ? "wss:" : "ws:";
  const url = `${proto}//${location.host}/api/docker/exec/ws?${params.toString()}`;
  termState.exited = false;
  termState.gotReady = false;
  termState.connected = false;
  termState.serverError = "";
  setTermStatus("连接中…", "connecting");
  $("#termExitInfo").textContent = "";
  $("#termExitInfo").className = "";
  let ws;
  try {
    ws = new WebSocket(url, TOKEN);
  } catch (e) {
    setTermStatus("连接失败", "err");
    showTermOverlay("无法创建终端连接：" + e.message, true);
    return;
  }
  termState.ws = ws;
  showTermOverlay("正在连接容器 " + termState.container.name + "…", false);
  ws.onopen = () => {
    if (termState.ws !== ws) return;
    termState.connected = true;
    setTermStatus("已连接", "on");
    fitTerminal();
    const t = termState.terminal;
    sendTerminalMsg({ type: "resize", cols: (t && t.cols) || 80, rows: (t && t.rows) || 24 });
    hideTermOverlay();
    if (t) t.focus();
  };
  ws.onmessage = (ev) => {
    if (termState.ws !== ws) return;
    let msg;
    try {
      msg = JSON.parse(ev.data);
    } catch {
      return;
    }
    if (msg.type === "output") {
      try {
        const bin = atob(msg.data || "");
        const bytes = new Uint8Array(bin.length);
        for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
        termWriteBytes(bytes);
      } catch {}
      return;
    }
    if (msg.type === "ready") {
      termState.gotReady = true;
      $("#termSub").textContent = `${termState.container.id} · ${msg.shell || "shell"}`;
      hideTermOverlay();
      setTermStatus("已连接", "on");
      return;
    }
    if (msg.type === "exit") {
      termState.exited = true;
      termState.connected = false;
      if (typeof msg.code === "number") {
        termWrite(`\r\n\x1b[90m[进程已退出 · 退出码 ${msg.code}]\x1b[0m\r\n`);
        setTermStatus("已退出", "");
        const info = $("#termExitInfo");
        info.textContent = `退出码 ${msg.code}`;
        info.className = msg.code === 0 ? "term-ok" : "term-err";
      } else {
        const text = msg.message || "终端会话已结束";
        termWrite(`\r\n\x1b[90m[${text}]\x1b[0m\r\n`);
        setTermStatus("已断开", "");
        const info = $("#termExitInfo");
        info.textContent = text;
        info.className = "";
      }
      hideTermOverlay();
      return;
    }
    if (msg.type === "error") {
      const text = msg.message || "终端连接失败";
      termState.gotReady = false;
      termState.connected = false;
      termState.serverError = text;
      setTermStatus("连接失败", "err");
      showTermOverlay(text, true);
      const info = $("#termExitInfo");
      info.textContent = text;
      info.className = "term-err";
      termWrite(`\r\n\x1b[31m[错误] ${text}\x1b[0m\r\n`);
      toast(text, "error");
    }
  };
  ws.onerror = () => {
    if (termState.ws !== ws || termState.serverError) return;
    setTermStatus("连接异常", "err");
    if (!termState.gotReady) showTermOverlay("无法连接终端（请检查连接与容器状态）", true);
  };
  ws.onclose = () => {
    if (termState.ws !== ws) return;
    termState.ws = null;
    const wasConnected = termState.connected;
    termState.connected = false;
    if (!termState.exited) {
      if (wasConnected) {
        termWrite("\r\n\x1b[90m[连接已断开]\x1b[0m\r\n");
        setTermStatus("已断开", "");
        const info = $("#termExitInfo");
        info.textContent = "连接已断开";
        info.className = "";
      } else if (!termState.gotReady && !termState.serverError && !$("#terminalModal").hidden) {
        if ($("#termOverlay").hidden) showTermOverlay("终端连接已关闭，可点击「重连」重试", true);
      }
    }
  };
}
function closeTerminal() {
  closeTerminalSocket();
  termState.open = false;
  termState.container = null;
  $("#terminalModal").hidden = true;
  const ae = document.activeElement;
  if (ae && ae.closest && ae.closest("#terminalModal")) ae.blur();
}

/* 终端相关事件 */
$("#btnOpenTerminal").addEventListener("click", () => {
  if (!state.detail) return;
  openTerminal(state.detail.id, state.detail.name);
});
$("#btnCloseTerm").addEventListener("click", closeTerminal);
$("#terminalModal").addEventListener("mousedown", (e) => {
  if (e.target === $("#terminalModal")) closeTerminal();
});
$("#btnTermClear").addEventListener("click", () => {
  if (termState.terminal) {
    termState.terminal.clear();
    termState.terminal.focus();
  }
});
$("#btnTermReconnect").addEventListener("click", () => {
  if (!termState.container) return;
  if (termState.terminal) termState.terminal.reset();
  fitTerminal();
  connectTerminal();
});
$("#termShell").addEventListener("change", () => {
  if (!termState.open || !termState.connected) return;
  if (termState.terminal) termState.terminal.reset();
  connectTerminal();
});
window.addEventListener("beforeunload", () => closeTerminalSocket());

/* ================= 0.10 扩展功能 ================= */

function stripAnsi(s) {
  return String(s || "").replace(/\x1b\[[0-9;?]*[ -/]*[@-~]/g, "");
}

/* ---------- Docker events 事件流 ---------- */

function eventTypeLabel(t) {
  return (
    {
      container: "容器",
      image: "镜像",
      network: "网络",
      volume: "数据卷",
      daemon: "守护进程",
      service: "服务",
      node: "节点",
      secret: "密钥",
      config: "配置",
      plugin: "插件",
    }[t] || t || "其他"
  );
}
function setEventStatus(text, cls) {
  const el = $("#eventStatus");
  if (!el) return;
  el.textContent = text;
  el.className = "ev-status" + (cls ? " " + cls : "");
}
function updateEventToggleBtn() {
  const btn = $("#btnEventToggle");
  if (!btn) return;
  btn.textContent = state.eventsActive ? "暂停" : "继续";
  btn.disabled = !state.current;
  btn.classList.toggle("active", state.eventsPaused && !state.eventsActive);
}
function stopEventsStream() {
  if (state.eventsAbort) {
    const ac = state.eventsAbort;
    state.eventsAbort = null;
    try {
      ac.abort();
    } catch {}
  }
  state.eventsActive = false;
  updateEventToggleBtn();
}
function clearEvents() {
  state.events = [];
  state.eventKeys = new Set();
  state.eventsLastTime = 0;
  state.eventsPaused = false;
  renderEvents();
  updateTabCounts();
  updateEventToggleBtn();
}
function scheduleEventsRender() {
  if (state.eventsRenderScheduled) return;
  state.eventsRenderScheduled = true;
  requestAnimationFrame(() => {
    state.eventsRenderScheduled = false;
    renderEvents();
  });
}
function renderEvents() {
  const body = $("#eventsBody");
  if (!body) return;
  if (!state.current) {
    body.innerHTML = `<tr><td colspan="5" class="empty-cell"><b>未连接</b><span>选择左侧连接后查看 Docker 事件</span></td></tr>`;
    return;
  }
  if (!state.events.length) {
    body.innerHTML = `<tr><td colspan="5" class="empty-cell"><b>正在监听事件…</b><span>新事件会实时出现在这里，例如容器启停、镜像拉取、网络与数据卷变更</span></td></tr>`;
    return;
  }
  const f = state.eventFilter || "all";
  const list = f === "all" ? state.events : state.events.filter((ev) => ev.type === f);
  if (!list.length) {
    body.innerHTML = `<tr><td colspan="5" class="empty-cell"><b>没有匹配的事件</b><span>切换上方类型筛选或清空后等待新事件</span></td></tr>`;
    return;
  }
  body.innerHTML = list
    .map((ev) => {
      const t = ev.time || Math.floor((ev.timeNano || 0) / 1e9);
      const timeText = t ? fmtAbsTime(t) : "—";
      const actorName = ev.name || (ev.id ? ev.id.slice(0, 12) : "—");
      const attrs = Object.entries(ev.attrs || {})
        .filter(([k]) => k !== "name")
        .slice(0, 5)
        .map(([k, v]) => `${esc(k)}=${esc(v)}`)
        .join(" · ");
      return `<tr>
        <td class="time-cell">${esc(timeText)}</td>
        <td><span class="ev-type ${esc(ev.type)}">${esc(eventTypeLabel(ev.type))}</span></td>
        <td><span class="ev-action">${esc(ev.action || "—")}</span></td>
        <td><div class="ev-actor"><b title="${esc(actorName)}">${esc(actorName)}</b><span>${esc((ev.id || "").slice(0, 12) || "—")}</span></div></td>
        <td><div class="ev-attrs">${attrs || "—"}</div></td>
      </tr>`;
    })
    .join("");
}
function addIncomingEvent(ev) {
  const tSec = ev.timeNano ? ev.timeNano / 1e9 : ev.time || Date.now() / 1000;
  const key = `${ev.timeNano || ev.time || ""}|${ev.type}|${ev.action}|${ev.id}`;
  if (state.eventKeys.has(key)) return;
  state.eventKeys.add(key);
  state.events.unshift({
    key,
    type: ev.type || "",
    action: ev.action || "",
    id: ev.id || "",
    name: ev.name || "",
    time: ev.time || Math.floor(tSec),
    timeNano: ev.timeNano || 0,
    attrs: ev.attrs || {},
  });
  while (state.events.length > 300) {
    const old = state.events.pop();
    if (old) state.eventKeys.delete(old.key);
  }
  if (tSec > state.eventsLastTime) state.eventsLastTime = tSec;
  updateTabCounts();
  scheduleEventsRender();
}
async function startEventsStream(reset) {
  if (!state.current) return;
  const connId = state.current.id;
  stopEventsStream();
  if (reset) {
    state.events = [];
    state.eventKeys = new Set();
    state.eventsLastTime = 0;
    state.eventsPaused = false;
    renderEvents();
    updateTabCounts();
  }
  state.eventsPaused = false;
  state.eventsActive = true;
  updateEventToggleBtn();
  setEventStatus("正在连接事件流…", "");
  const ac = new AbortController();
  state.eventsAbort = ac;
  const params = new URLSearchParams({ connId });
  if (!reset && state.eventsLastTime > 0) params.set("since", String(Math.max(0, Math.floor(state.eventsLastTime) - 1)));
  try {
    await getStream(
      "/api/docker/events/stream?" + params.toString(),
      (ev) => {
        if (!state.current || state.current.id !== connId || state.eventsAbort !== ac) return false;
        if (ev.t === "start") {
          setEventStatus("实时接收中…", "on");
          return;
        }
        if (ev.t === "event") {
          addIncomingEvent(ev);
          return;
        }
        if (ev.t === "error") {
          setEventStatus("事件流错误：" + (ev.message || "未知错误"), "err");
          return false;
        }
        if (ev.t === "end") {
          setEventStatus("事件流已结束", "");
          return false;
        }
      },
      ac.signal,
    );
    if (state.eventsAbort === ac) {
      state.eventsAbort = null;
      state.eventsActive = false;
      if (state.eventsPaused) setEventStatus("已暂停（点击「继续」恢复监听）", "");
      else if (!/错误|结束|断开/.test($("#eventStatus").textContent || "")) setEventStatus("事件流已结束", "");
      updateEventToggleBtn();
    }
  } catch (e) {
    if (e && e.name === "AbortError") return;
    if (state.eventsAbort === ac) {
      state.eventsAbort = null;
      state.eventsActive = false;
      setEventStatus("事件流断开：" + (e.message || e), "err");
      updateEventToggleBtn();
    }
  }
}
function toggleEvents() {
  if (!state.current) return;
  if (state.eventsActive) {
    state.eventsPaused = true;
    stopEventsStream();
    setEventStatus("已暂停（点击「继续」恢复监听）", "");
    updateEventToggleBtn();
    return;
  }
  state.eventsPaused = false;
  startEventsStream(state.events.length === 0);
}

/* ---------- 容器文件管理 ---------- */

function clearFilePreview(message) {
  state.files.previewPath = "";
  state.files.previewName = "";
  state.files.active = "";
  const box = $("#filePreviewBox");
  if (!box) return;
  box.textContent = message || "点击左侧文件查看文本内容（≤ 512 KB）";
  box.classList.add("empty-hint");
  const nameEl = $("#filePreviewName");
  if (nameEl) nameEl.textContent = "文件预览";
  const dl = $("#btnFilePreviewDownload");
  if (dl) dl.hidden = true;
}

function resetFilesState(id, name) {
  const prevSeq = state.files && state.files.previewSeq ? state.files.previewSeq : 0;
  state.files = {
    id: id || null,
    name: name || "",
    path: "/",
    parent: "/",
    entries: [],
    truncated: false,
    loading: false,
    error: "",
    active: "",
    previewPath: "",
    previewName: "",
    previewSeq: prevSeq + 1,
    loadSeq: 0,
  };
  const pathInput = $("#filePath");
  if (pathInput) pathInput.value = "/";
  const hint = $("#fileHint");
  if (hint) hint.textContent = id ? `容器：${name || id.slice(0, 12)}` : "打开容器详情的「文件」页签后浏览容器内文件";
  clearFilePreview();
  renderFiles();
}

function renderFiles() {
  const body = $("#filesBody");
  if (!body) return;
  const hint = $("#fileHint");
  const up = $("#btnFileUp");
  if (!state.files.id || !state.current) {
    body.innerHTML = `<tr><td colspan="4" class="empty-cell"><b>未打开容器</b></td></tr>`;
    if (up) up.disabled = true;
    return;
  }
  if (up) up.disabled = state.files.path === "/";
  if (hint) {
    const parts = [`当前目录：${state.files.path}`];
    if (state.files.loading) parts.push("加载中…");
    if (state.files.truncated) parts.push("目录过大，仅显示前 32 MB / 20000 条归档内容");
    if (state.files.error) parts.push("读取失败");
    hint.textContent = parts.join(" · ");
  }
  if (state.files.loading && !state.files.entries.length) {
    body.innerHTML = `<tr><td colspan="4" class="empty-cell"><span class="spinner"></span><b>正在读取目录…</b></td></tr>`;
    return;
  }
  if (state.files.error && !state.files.entries.length) {
    body.innerHTML = `<tr><td colspan="4" class="empty-cell"><b>无法读取目录</b><span>${esc(state.files.error)}</span></td></tr>`;
    return;
  }
  if (!state.files.entries.length) {
    body.innerHTML = `<tr><td colspan="4" class="empty-cell"><b>空目录</b><span>可以点击右上角「上传文件」或「新建目录」</span></td></tr>`;
    return;
  }
  body.innerHTML = state.files.entries
    .map((e) => {
      const isDir = e.type === "dir";
      const cls = isDir ? "dir" : e.type === "symlink" ? "link" : "";
      const icon = isDir ? ICON.folder : e.type === "symlink" ? ICON.link : ICON.file;
      const active = state.files.active === e.name;
      const mode = e.mode ? ` <span class="tag-soft" title="权限">${esc(e.mode)}</span>` : "";
      const canDl = e.type === "file";
      return `<tr class="file-row${active ? " active" : ""}" data-fname="${esc(e.name)}" data-ftype="${esc(e.type)}">
        <td><div class="file-name ${cls}">${icon}<span title="${esc(e.name)}${e.link ? " → " + esc(e.link) : ""}">${esc(e.name)}</span>${e.type === "symlink" && e.link ? `<span class="form-hint" style="margin:0">→ ${esc(e.link)}</span>` : ""}${mode}</div></td>
        <td class="size-cell">${isDir ? "—" : fmtBytes(e.size)}</td>
        <td class="time-cell">${e.mtime ? esc(fmtAbsTime(e.mtime)) : "—"}</td>
        <td class="right"><div class="file-acts">
          ${isDir ? "" : `<button class="act-btn act-icon" data-fdownload title="${canDl ? "下载到本机" : "符号链接不支持直接下载"}" ${canDl ? "" : "disabled"}>${ICON.download}</button>`}
          <button class="act-btn danger act-icon" data-fdel title="删除">${ICON.trash}</button>
        </div></td>
      </tr>`;
    })
    .join("");
}

async function loadFiles(path) {
  if (!state.detail || !state.current) return;
  const id = state.detail.id;
  const connId = state.current.id;
  let target = String(path || state.files.path || "/").trim() || "/";
  if (!target.startsWith("/")) target = "/" + target;
  if (state.files.loadSeq === undefined) state.files.loadSeq = 0;
  const seq = ++state.files.loadSeq;
  state.files.loading = true;
  state.files.error = "";
  if (state.files.path !== target) {
    state.files.entries = [];
    clearFilePreview();
  }
  if ($("#filePath")) $("#filePath").value = target;
  renderFiles();
  try {
    const r = await apiGet(
      `/api/docker/container/files?connId=${encodeURIComponent(connId)}&id=${encodeURIComponent(id)}&path=${encodeURIComponent(target)}`,
    );
    if (!state.detail || state.detail.id !== id || seq !== state.files.loadSeq) return;
    const prevPath = state.files.path;
    state.files.path = r.path || target;
    state.files.parent = r.parent || "/";
    state.files.entries = r.entries || [];
    state.files.truncated = !!r.truncated;
    state.files.loading = false;
    state.files.error = "";
    if (prevPath !== state.files.path) clearFilePreview();
    if ($("#filePath")) $("#filePath").value = state.files.path;
    renderFiles();
  } catch (e) {
    if (!state.detail || state.detail.id !== id || seq !== state.files.loadSeq) return;
    state.files.loading = false;
    state.files.entries = [];
    state.files.error = e.message || String(e);
    state.files.path = target;
    if ($("#filePath")) $("#filePath").value = target;
    renderFiles();
  }
}

async function previewFileEntry(entry) {
  if (!state.detail || !state.current) return;
  const connId = state.current.id;
  const id = state.detail.id;
  const full = joinContainerPath(state.files.path, entry.name);
  state.files.active = entry.name;
  state.files.previewPath = "";
  state.files.previewName = entry.name;
  renderFiles();
  const seq = ++state.files.previewSeq;
  const box = $("#filePreviewBox");
  const nameEl = $("#filePreviewName");
  const dl = $("#btnFilePreviewDownload");
  nameEl.textContent = entry.name + (entry.type === "symlink" && entry.link ? " → " + entry.link : "");
  box.classList.remove("empty-hint");
  box.textContent = "读取中…";
  dl.hidden = true;
  if (entry.type === "symlink") {
    box.textContent = `符号链接 → ${entry.link || "?"}\n\n暂不支持直接预览或下载符号链接，请进入其指向的路径查看。`;
    box.classList.add("empty-hint");
    return;
  }
  if (entry.type !== "file") {
    box.textContent = "特殊文件（设备 / 管道 / Socket 等），无法预览或下载。";
    box.classList.add("empty-hint");
    return;
  }
  if (entry.size > 512 * 1024) {
    box.textContent = `文件较大（${fmtBytes(entry.size)}），超过 512 KB 在线预览上限。\n请点击右上角「下载」保存到本机查看。`;
    box.classList.add("empty-hint");
    state.files.previewPath = full;
    state.files.previewName = entry.name;
    dl.hidden = false;
    return;
  }
  try {
    const res = await fetch(
      `/api/docker/container/file/download?connId=${encodeURIComponent(connId)}&id=${encodeURIComponent(id)}&path=${encodeURIComponent(full)}`,
      { headers: { "X-Kite-Token": TOKEN } },
    );
    if (!res.ok) throw new Error(await fetchErrorMsg(res));
    const buf = await res.arrayBuffer();
    if (seq !== state.files.previewSeq || !state.detail || state.detail.id !== id) return;
    const bytes = new Uint8Array(buf);
    let binary = false;
    const sample = Math.min(bytes.length, 8192);
    for (let i = 0; i < sample; i++) {
      if (bytes[i] === 0) {
        binary = true;
        break;
      }
    }
    if (binary) {
      box.textContent = `二进制文件（${fmtBytes(bytes.length)}），无法以文本预览。\n请点击右上角「下载」保存到本机查看。`;
      box.classList.add("empty-hint");
    } else {
      const text = new TextDecoder("utf-8", { fatal: false }).decode(bytes);
      box.textContent = text || "（空文件）";
      box.classList.remove("empty-hint");
    }
    state.files.previewPath = full;
    state.files.previewName = entry.name;
    dl.hidden = false;
  } catch (err) {
    if (seq !== state.files.previewSeq) return;
    box.textContent = "读取文件失败：" + (err.message || err);
    box.classList.add("empty-hint");
  }
}

async function downloadContainerPath(full, nameHint) {
  if (!state.detail || !state.current) return;
  try {
    const res = await fetch(
      `/api/docker/container/file/download?connId=${encodeURIComponent(state.current.id)}&id=${encodeURIComponent(state.detail.id)}&path=${encodeURIComponent(full)}`,
      { headers: { "X-Kite-Token": TOKEN } },
    );
    if (!res.ok) throw new Error(await fetchErrorMsg(res));
    const blob = await res.blob();
    const filename = filenameFromDisposition(res.headers.get("Content-Disposition"), nameHint || full.split("/").pop() || "file");
    downloadBlob(blob, filename);
    toast(`已开始下载 ${filename}`, "ok");
  } catch (e) {
    toast(e.message || String(e), "error");
  }
}

function downloadFileEntry(entry) {
  const full = joinContainerPath(state.files.path, entry.name);
  return downloadContainerPath(full, entry.name);
}

async function uploadFilesToContainer(files) {
  if (!state.detail || !state.current) return;
  const total = files.reduce((s, f) => s + (f.size || 0), 0);
  if (total > 64 * 1024 * 1024) {
    toast("上传内容过大（单次上限 64 MB），请分批上传", "error");
    return;
  }
  const btn = $("#btnFileUpload");
  const oldText = btn.textContent;
  btn.disabled = true;
  btn.textContent = "上传中…";
  try {
    const payloadFiles = [];
    for (const f of files) {
      const buf = await f.arrayBuffer();
      payloadFiles.push({ name: f.name, dataBase64: arrayBufferToBase64(buf) });
    }
    const r = await api("/api/docker/container/file/upload", {
      connId: state.current.id,
      id: state.detail.id,
      dir: state.files.path,
      files: payloadFiles,
    });
    toast(`已上传 ${(r.uploaded || files.map((f) => f.name)).join("、")} 到 ${r.dir || state.files.path}`, "ok");
    await loadFiles(state.files.path);
  } catch (e) {
    toast("上传失败：" + (e.message || e), "error");
  } finally {
    btn.disabled = false;
    btn.textContent = oldText;
  }
}

async function mkdirInContainer() {
  if (!state.detail || !state.current) return;
  const name = await askInput({
    title: "新建目录",
    label: "目录名称",
    placeholder: "例如 logs",
    hint: `将在 ${state.files.path} 下创建目录（mkdir -p）`,
  });
  if (name === null) return;
  const n = String(name).trim();
  if (!n) return;
  if (n.includes("/") || n === "." || n === "..") {
    toast("目录名称不能包含 / 或为 . / ..", "error");
    return;
  }
  try {
    await api("/api/docker/container/file/mkdir", {
      connId: state.current.id,
      id: state.detail.id,
      path: joinContainerPath(state.files.path, n),
    });
    toast(`已创建目录 ${n}`, "ok");
    await loadFiles(state.files.path);
  } catch (e) {
    toast(e.message || String(e), "error");
  }
}

async function deleteFileEntry(entry) {
  if (!state.detail || !state.current) return;
  const full = joinContainerPath(state.files.path, entry.name);
  const ok = await askConfirm(
    "删除容器内文件",
    `确定删除 ${full} ？\n${entry.type === "dir" ? "目录及其中的所有内容会被递归删除（rm -rf），无法恢复。" : "删除后无法恢复。"}`,
    "删除",
  );
  if (!ok) return;
  try {
    await api("/api/docker/container/file/delete", { connId: state.current.id, id: state.detail.id, path: full });
    toast(`已删除 ${entry.name}`, "ok");
    if (state.files.previewPath === full || state.files.active === entry.name) clearFilePreview();
    await loadFiles(state.files.path);
  } catch (e) {
    toast("删除失败：" + (e.message || e), "error");
  }
}

/* ---------- 镜像工作流：构建 / 推送 / 标签 / 历史 / 导出 ---------- */

function appendProgressText(box, text, maxChars) {
  if (!box || !text) return;
  let next = box.textContent + text;
  const limit = maxChars || 160000;
  if (next.length > limit) next = next.slice(next.length - limit);
  box.textContent = next;
  box.scrollTop = box.scrollHeight;
}

function openBuildModal() {
  if (!state.current) return;
  $("#bTag").value = "";
  $("#bArgs").value = "";
  $("#bDockerfile").value = "";
  $("#bNoCache").checked = false;
  $("#bPull").checked = false;
  state.buildFiles = [];
  renderBuildFiles();
  $("#buildProgressWrap").hidden = true;
  $("#buildProgressBox").textContent = "";
  $("#buildSpinner").hidden = false;
  $("#btnBuildCancel").hidden = false;
  $("#btnBuildSubmit").disabled = false;
  state.buildAbort = null;
  $("#buildModal").hidden = false;
  setTimeout(() => $("#bTag").focus(), 30);
}
function closeBuildModal() {
  if (state.buildAbort) {
    try {
      state.buildAbort.abort();
    } catch {}
    state.buildAbort = null;
  }
  $("#buildModal").hidden = true;
}
function renderBuildFiles() {
  const info = $("#buildFilesInfo");
  const clear = $("#btnBuildClearFiles");
  if (!info) return;
  const n = state.buildFiles.length;
  if (!n) {
    info.textContent = "尚未添加附加文件";
    clear.hidden = true;
    return;
  }
  const total = state.buildFiles.reduce((s, f) => s + (f.size || 0), 0);
  const names = state.buildFiles
    .slice(0, 4)
    .map((f) => f.name)
    .join("、");
  info.textContent = `${n} 个文件（${fmtBytes(total)}）：${names}${n > 4 ? " 等" : ""}`;
  clear.hidden = false;
}
async function submitBuild() {
  if (!state.current || state.buildAbort) return;
  const tag = $("#bTag").value.trim();
  const dockerfile = $("#bDockerfile").value;
  if (!tag) {
    toast("请填写镜像标签，例如 myapp:latest", "error");
    $("#bTag").focus();
    return;
  }
  if (!dockerfile.trim()) {
    toast("请填写 Dockerfile 内容", "error");
    $("#bDockerfile").focus();
    return;
  }
  const connId = state.current.id;
  const btn = $("#btnBuildSubmit");
  const wrap = $("#buildProgressWrap");
  const box = $("#buildProgressBox");
  const title = $("#buildProgressTitle");
  btn.disabled = true;
  wrap.hidden = false;
  box.textContent = "";
  title.textContent = "正在准备构建上下文…";
  $("#buildSpinner").hidden = false;
  $("#btnBuildCancel").hidden = false;
  const ac = new AbortController();
  state.buildAbort = ac;
  let streamErr = "";
  let done = false;
  let imageId = "";
  try {
    const filesData = [];
    let total = 0;
    for (const f of state.buildFiles) {
      if (f.size > 64 * 1024 * 1024) throw new Error(`附加文件 ${f.name} 过大（上限 64 MB）`);
      total += f.size || 0;
      if (total > 64 * 1024 * 1024) throw new Error("附加文件总大小超过 64 MB");
      const buf = await f.arrayBuffer();
      filesData.push({ name: f.name, dataBase64: arrayBufferToBase64(buf) });
    }
    title.textContent = `正在构建 ${tag}…`;
    await postStream(
      "/api/docker/image/build/stream",
      {
        connId,
        tag,
        dockerfile,
        buildArgs: splitLines($("#bArgs").value),
        noCache: $("#bNoCache").checked,
        pull: $("#bPull").checked,
        files: filesData,
      },
      (ev) => {
        if (ev.t === "error") {
          streamErr = ev.message || "构建失败";
          return false;
        }
        if (ev.t === "done") {
          done = true;
          if (ev.imageId) imageId = ev.imageId;
          return;
        }
        if (ev.t === "log" && ev.text) {
          appendProgressText(box, stripAnsi(ev.text));
          if (ev.imageId) imageId = ev.imageId;
          return;
        }
        if (ev.t === "progress" && ev.status) {
          appendProgressText(box, `${ev.status}${ev.id ? " · " + ev.id : ""}${ev.progress ? " " + ev.progress : ""}\n`);
          if (ev.imageId) imageId = ev.imageId;
        }
      },
      ac.signal,
    );
    if (streamErr) throw new Error(streamErr);
    if (!done) throw new Error("构建连接已中断，请检查上方构建输出");
    title.textContent = `构建完成${imageId ? " · " + shortImageId(imageId) : ""}`;
    toast(`已构建镜像 ${tag}`, "ok");
    await loadImages(true);
    loadOverview().catch(() => {});
  } catch (e) {
    if (e && e.name === "AbortError") {
      title.textContent = "已取消构建";
      appendProgressText(box, "\n[已取消构建]");
    } else {
      title.textContent = "构建失败";
      appendProgressText(box, `\n[失败] ${e.message || e}`);
      toast(e.message || String(e), "error");
    }
  } finally {
    if (state.buildAbort === ac) state.buildAbort = null;
    btn.disabled = false;
    $("#buildSpinner").hidden = true;
    $("#btnBuildCancel").hidden = true;
  }
}
function shortImageId(id) {
  const s = String(id || "").replace(/^sha256:/, "");
  return s.slice(0, 12);
}

function openPushModal(image) {
  if (!state.current) return;
  $("#pImage").value = image || "";
  $("#pUser").value = "";
  $("#pPass").value = "";
  $("#pServer").value = "";
  $("#pushProgressWrap").hidden = true;
  $("#pushProgressBox").textContent = "";
  $("#pushSpinner").hidden = false;
  $("#btnPushCancel").hidden = false;
  $("#btnPushSubmit").disabled = false;
  state.pushAbort = null;
  $("#pushModal").hidden = false;
  setTimeout(() => (image ? $("#pUser") : $("#pImage")).focus(), 30);
}
function closePushModal() {
  if (state.pushAbort) {
    try {
      state.pushAbort.abort();
    } catch {}
    state.pushAbort = null;
  }
  $("#pushModal").hidden = true;
}
async function submitPush() {
  if (!state.current || state.pushAbort) return;
  const image = $("#pImage").value.trim();
  if (!image) {
    toast("请填写要推送的镜像引用", "error");
    $("#pImage").focus();
    return;
  }
  if (!image.includes("/") && !image.includes(":") && !image.includes(".")) {
    // 仍允许，交给 Docker 判断；这里只做温和提示
  }
  const connId = state.current.id;
  const btn = $("#btnPushSubmit");
  const wrap = $("#pushProgressWrap");
  const box = $("#pushProgressBox");
  const title = $("#pushProgressTitle");
  btn.disabled = true;
  wrap.hidden = false;
  box.textContent = "";
  title.textContent = `正在推送 ${image}…`;
  $("#pushSpinner").hidden = false;
  $("#btnPushCancel").hidden = false;
  const ac = new AbortController();
  state.pushAbort = ac;
  let streamErr = "";
  let done = false;
  const lastByLayer = new Map();
  try {
    await postStream(
      "/api/docker/image/push/stream",
      {
        connId,
        image,
        username: $("#pUser").value,
        password: $("#pPass").value,
        serverAddress: $("#pServer").value.trim(),
      },
      (ev) => {
        if (ev.t === "error") {
          streamErr = ev.message || "推送失败";
          return false;
        }
        if (ev.t === "done") {
          done = true;
          return;
        }
        if (ev.t === "progress" && ev.status) {
          const key = ev.id || ev.status;
          if (lastByLayer.get(key) !== ev.status) {
            lastByLayer.set(key, ev.status);
            appendProgressText(box, `${ev.status}${ev.id ? " · " + ev.id : ""}\n`);
          }
        } else if (ev.t === "log" && ev.text) {
          appendProgressText(box, stripAnsi(ev.text));
        }
      },
      ac.signal,
    );
    if (streamErr) throw new Error(streamErr);
    if (!done) throw new Error("推送连接已中断，请检查输出");
    title.textContent = `推送完成 · ${image}`;
    toast(`已推送镜像 ${image}`, "ok");
    $("#pPass").value = "";
    await loadImages(true);
  } catch (e) {
    if (e && e.name === "AbortError") {
      title.textContent = "已取消推送";
      appendProgressText(box, "\n[已取消推送]");
    } else {
      title.textContent = "推送失败";
      appendProgressText(box, `\n[失败] ${e.message || e}`);
      toast(e.message || String(e), "error");
    }
  } finally {
    if (state.pushAbort === ac) state.pushAbort = null;
    btn.disabled = false;
    $("#pushSpinner").hidden = true;
    $("#btnPushCancel").hidden = true;
  }
}

function openTagModal(im) {
  if (!state.current || !im) return;
  const ref = im.tags && im.tags.length ? im.tags[0] : im.id;
  $("#tSource").value = ref;
  $("#tRepo").value = "";
  $("#tTag").value = "latest";
  $("#tagModal").hidden = false;
  setTimeout(() => $("#tRepo").focus(), 30);
}
function closeTagModal() {
  $("#tagModal").hidden = true;
}
async function submitTag() {
  if (!state.current) return;
  const source = $("#tSource").value.trim();
  const repo = $("#tRepo").value.trim();
  const tag = $("#tTag").value.trim() || "latest";
  if (!repo) {
    toast("请填写目标仓库名", "error");
    $("#tRepo").focus();
    return;
  }
  const btn = $("#btnSubmitTag");
  btn.disabled = true;
  try {
    const r = await api("/api/docker/image/tag", { connId: state.current.id, id: source, repo, tag });
    toast(`已打标签 ${r.ref || repo + ":" + tag}`, "ok");
    closeTagModal();
    await loadImages(true);
  } catch (e) {
    toast(e.message || String(e), "error");
  } finally {
    btn.disabled = false;
  }
}

function openHistoryModal(im) {
  if (!state.current || !im) return;
  const label = im.tags && im.tags.length ? im.tags[0] : shortImageId(im.id);
  historyState.im = im;
  $("#historyTitle").textContent = `镜像历史 · ${label}`;
  $("#historySub").textContent = im.id;
  $("#historySummary").textContent = "正在读取镜像层…";
  $("#historyBody").innerHTML = `<tr><td colspan="4" class="empty-cell"><span class="spinner"></span><b>加载中…</b></td></tr>`;
  $("#historyModal").hidden = false;
  loadImageHistory(im);
}
const historyState = { im: null, seq: 0 };
function closeHistoryModal() {
  historyState.seq++;
  historyState.im = null;
  $("#historyModal").hidden = true;
}
async function loadImageHistory(im) {
  const connId = state.current ? state.current.id : "";
  const seq = ++historyState.seq;
  try {
    const r = await api("/api/docker/image/history", { connId, id: im.id });
    if (seq !== historyState.seq) return;
    const list = r.history || [];
    let total = 0;
    let layerCount = 0;
    for (const h of list) {
      if (h.size > 0) {
        total += h.size;
        layerCount++;
      }
    }
    $("#historySummary").textContent = `共 ${list.length} 条构建记录（其中 ${layerCount} 层有大小，合计 ${fmtBytes(total)}；含共享基础层，实际占用以镜像大小 ${fmtBytes(im.size)} 为准）`;
    if (!list.length) {
      $("#historyBody").innerHTML = `<tr><td colspan="4" class="empty-cell"><b>没有历史记录</b></td></tr>`;
      return;
    }
    $("#historyBody").innerHTML = list
      .map((h) => {
        let cmd = String(h.createdBy || h.comment || "").trim();
        if (cmd.startsWith("/bin/sh -c ")) cmd = cmd.slice("/bin/sh -c ".length);
        else if (cmd.startsWith("/bin/sh -c #(nop) ")) cmd = cmd.slice("/bin/sh -c ".length);
        const tags = (h.tags || []).map((t) => `<span class="tag-soft">${esc(t)}</span>`).join("");
        const idText = h.id === "<missing>" ? "&lt;missing&gt;" : shortImageId(h.id);
        return `<tr>
          <td><span class="mono">${esc(idText)}</span></td>
          <td class="time-cell">${esc(fmtAbsTime(h.created))}</td>
          <td class="size-cell">${h.size > 0 ? fmtBytes(h.size) : "—"}</td>
          <td><div class="history-cmd">${tags}${esc(cmd || "—")}</div></td>
        </tr>`;
      })
      .join("");
  } catch (e) {
    if (seq !== historyState.seq) return;
    $("#historySummary").textContent = "";
    $("#historyBody").innerHTML = `<tr><td colspan="4" class="empty-cell"><b>读取镜像历史失败</b><span>${esc(e.message || e)}</span></td></tr>`;
  }
}

async function exportImage(im) {
  if (!state.current || !im) return;
  const label = im.tags && im.tags.length ? im.tags[0] : shortImageId(im.id);
  toast(`正在导出镜像 ${label}…（大镜像需要一些时间）`);
  try {
    const res = await fetch(
      `/api/docker/image/export?connId=${encodeURIComponent(state.current.id)}&id=${encodeURIComponent(im.id)}`,
      { headers: { "X-Kite-Token": TOKEN } },
    );
    if (!res.ok) throw new Error(await fetchErrorMsg(res));
    const blob = await res.blob();
    const fallback = `image-${shortImageId(im.id)}.tar`;
    const name = filenameFromDisposition(res.headers.get("Content-Disposition"), fallback);
    downloadBlob(blob, name);
    toast(`已导出镜像 ${label}（${fmtBytes(blob.size)}）`, "ok");
  } catch (e) {
    toast("导出镜像失败：" + (e.message || e), "error");
  }
}

/* ---------- 批量清理（prune） ---------- */

function openPruneModal() {
  if (!state.current) return;
  $("#pruneContainers").checked = true;
  $("#pruneImages").checked = true;
  $("#pruneImagesAll").checked = false;
  $("#pruneVolumes").checked = false;
  $("#pruneVolumesAll").checked = false;
  $("#pruneNetworks").checked = false;
  $("#pruneBuilder").checked = false;
  $("#pruneResultWrap").hidden = true;
  $("#pruneResultBox").innerHTML = "";
  $("#pruneSummary").textContent = "";
  $("#btnSubmitPrune").disabled = false;
  $("#pruneModal").hidden = false;
}
function closePruneModal() {
  $("#pruneModal").hidden = true;
}
async function submitPrune() {
  if (!state.current) return;
  const targets = [];
  if ($("#pruneContainers").checked) targets.push("containers");
  if ($("#pruneImages").checked) targets.push("images");
  if ($("#pruneVolumes").checked) targets.push("volumes");
  if ($("#pruneNetworks").checked) targets.push("networks");
  if ($("#pruneBuilder").checked) targets.push("builder");
  if (!targets.length) {
    toast("请至少勾选一项要清理的内容", "error");
    return;
  }
  const imagesAll = $("#pruneImagesAll").checked;
  const volumesAll = $("#pruneVolumesAll").checked;
  const lines = [];
  if ($("#pruneContainers").checked) lines.push("· 所有已停止的容器");
  if ($("#pruneImages").checked) lines.push(imagesAll ? "· 所有未被容器使用的镜像（含带标签镜像）" : "· 悬空镜像（无标签且未被使用）");
  if ($("#pruneVolumes").checked) lines.push(volumesAll ? "· 所有未使用的数据卷（包括具名卷，卷内数据将永久删除）" : "· 未使用的匿名数据卷");
  if ($("#pruneNetworks").checked) lines.push("· 未使用的自定义网络");
  if ($("#pruneBuilder").checked) lines.push("· 构建缓存");
  const ok = await askConfirm("清理未使用的资源", `将清理以下资源：\n${lines.join("\n")}\n\n清理后不可恢复，是否继续？`, "开始清理");
  if (!ok) return;
  const btn = $("#btnSubmitPrune");
  btn.disabled = true;
  const oldText = btn.textContent;
  btn.textContent = "清理中…";
  try {
    const r = await api("/api/docker/prune", {
      connId: state.current.id,
      targets,
      imagesAll,
      volumesAll,
    });
    const labels = { containers: "已停止容器", images: "镜像", volumes: "数据卷", networks: "网络", builder: "构建缓存" };
    const rows = (r.results || []).map((x) => {
      if (x.ok) {
        const reclaimed = x.reclaimed ? `，释放 ${fmtBytes(x.reclaimed)}` : "";
        return `<div class="prune-result-row"><span>${esc(labels[x.target] || x.target)}</span><span class="spacer"></span><span class="ok">✓ 清理 ${x.deleted} 项${esc(reclaimed)}</span></div>`;
      }
      return `<div class="prune-result-row"><span>${esc(labels[x.target] || x.target)}</span><span class="spacer"></span><span class="err">✗ ${esc(x.error || "失败")}</span></div>`;
    });
    $("#pruneResultBox").innerHTML = rows.join("") || `<div class="prune-result-row">没有执行任何清理</div>`;
    $("#pruneSummary").textContent = `共清理 ${r.deleted ?? 0} 项${r.reclaimed ? `，释放 ${fmtBytes(r.reclaimed)}` : ""}`;
    $("#pruneResultWrap").hidden = false;
    toast(`清理完成：${r.deleted ?? 0} 项${r.reclaimed ? "，释放 " + fmtBytes(r.reclaimed) : ""}`, "ok");
    await refreshAll(true);
  } catch (e) {
    toast(e.message || String(e), "error");
  } finally {
    btn.disabled = false;
    btn.textContent = oldText;
  }
}
