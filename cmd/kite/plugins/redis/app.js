const TOKEN = new URLSearchParams(location.hash.slice(1) || location.search.slice(1)).get("token") || "";
const $ = (sel) => document.querySelector(sel);
const esc = (s) =>
  String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

const ICON_EDIT =
  '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 20h4l10.5-10.5a2.1 2.1 0 0 0-3-3L5 17v3z"/><path d="M13.5 6.5l3 3"/></svg>';
const ICON_TRASH =
  '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 7h16M9 7V5h6v2M6.5 7l1 12.5h9L17.5 7M10 11v5M14 11v5"/></svg>';

async function api(path, body, method) {
  const opts = {
    method: method || (body !== undefined ? "POST" : "GET"),
    headers: { "X-Kite-Token": TOKEN },
  };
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

const state = {
  conns: [],
  current: null,
  db: 0,
  dbs: [],
  keys: [],
  cursor: "0",
  done: true,
  selected: null,
};

let editingId = null;

const DETAIL_EMPTY = `<div class="empty">
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">
    <rect x="3.5" y="4.5" width="17" height="15" rx="2.5" /><path d="M3.5 9.5h17M8 14h8" />
  </svg>
  <b>选择一个 Key</b><span>右侧会显示类型、TTL 与具体内容</span>
</div>`;

function setConnState(text, ok) {
  const el = $("#connState");
  el.textContent = text;
  el.classList.toggle("on", !!ok);
}

function ttlText(ttl) {
  if (ttl === -1) return "永久";
  if (ttl === -2 || ttl === undefined) return "-";
  if (ttl < 60) return ttl + "s";
  if (ttl < 3600) return Math.floor(ttl / 60) + "m";
  if (ttl < 86400) return Math.round((ttl / 3600) * 10) / 10 + "h";
  return Math.round((ttl / 86400) * 10) / 10 + "d";
}

function renderConns() {
  const ul = $("#connList");
  ul.innerHTML =
    state.conns
      .map(
        (c) => `
    <li class="conn-item${state.current && state.current.id === c.id ? " active" : ""}" data-id="${esc(c.id)}"
        title="${esc(c.host + ":" + c.port)}">
      <span class="dot"></span>
      <span class="name">${esc(c.name)}</span>
      <span class="conn-tools">
        <button class="icon-btn" data-edit="${esc(c.id)}" title="编辑">${ICON_EDIT}</button>
        <button class="icon-btn danger" data-del="${esc(c.id)}" title="删除">${ICON_TRASH}</button>
      </span>
    </li>`,
      )
      .join("") || `<li class="sub-empty">还没有连接，点右上角 ＋ 新建</li>`;
}

function updateWelcome() {
  const show = state.conns.length === 0;
  $("#main").classList.toggle("is-welcome", show);
  $("#welcome").hidden = !show;
}

async function copyText(text, okMsg) {
  try {
    await navigator.clipboard.writeText(text);
    toast(okMsg);
  } catch {
    toast("复制失败，请手动选择复制", true);
  }
}

async function loadConns() {
  try {
    const r = await api("/api/redis/conns");
    state.conns = r.conns || [];
  } catch (e) {
    toast(e.message, true);
  }
  renderConns();
  updateWelcome();
}

async function selectConn(c) {
  if (!c) return;
  state.current = c;
  state.keys = [];
  state.cursor = "0";
  state.done = true;
  state.selected = null;
  renderConns();
  $("#detail").innerHTML = DETAIL_EMPTY;
  setConnState("连接中…", false);
  const sel = $("#dbSelect");
  sel.innerHTML = `<option value="0">db0</option>`;
  try {
    const r = await api("/api/redis/databases", { connId: c.id });
    state.dbs = r.databases || [];
    state.db = c.db || 0;
    sel.innerHTML = state.dbs
      .map(
        (d) =>
          `<option value="${d.index}"${d.index === state.db ? " selected" : ""}>db${d.index} · ${d.keys} keys</option>`,
      )
      .join("");
    if (!state.dbs.length) sel.innerHTML = `<option value="0">db0</option>`;
    setConnState(c.host + ":" + c.port, true);
  } catch (e) {
    setConnState("连接失败", false);
    toast(e.message, true);
    renderKeys();
    return;
  }
  await scan(true);
}

async function scan(reset) {
  if (!state.current) {
    toast("请先选择一个连接", true);
    return;
  }
  if (reset) {
    state.keys = [];
    state.cursor = "0";
    state.done = false;
    state.selected = null;
  }
  if (state.done && !reset) return;
  $("#btnScan").disabled = true;
  try {
    const r = await api("/api/redis/scan", {
      connId: state.current.id,
      db: state.db,
      pattern: $("#pattern").value.trim() || "*",
      cursor: state.cursor,
    });
    state.keys = state.keys.concat(r.keys || []);
    state.cursor = r.cursor || "0";
    state.done = state.cursor === "0";
    renderKeys();
    if (reset) $("#detail").innerHTML = DETAIL_EMPTY;
  } catch (e) {
    toast(e.message, true);
    state.done = true;
    renderKeys();
  }
  $("#btnScan").disabled = false;
}

function renderKeys() {
  const tbody = $("#keysBody");
  const more = $("#btnMore");
  $("#keyCount").textContent = state.keys.length ? `已加载 ${state.keys.length} 个 Key` : "";
  more.hidden = state.done || !state.keys.length;
  if (!state.keys.length) {
    tbody.innerHTML = `<tr><td colspan="3" class="empty-cell">没有匹配的 Key</td></tr>`;
    return;
  }
  tbody.innerHTML = state.keys
    .map(
      (k) => `
    <tr class="key-row${state.selected === k.key ? " active" : ""}" data-key="${esc(k.key)}">
      <td class="key-name" title="${esc(k.key)}">${esc(k.key)}</td>
      <td><span class="badge t-${esc(k.type)}">${esc(k.type)}</span></td>
      <td class="ttl">${ttlText(k.ttl)}</td>
    </tr>`,
    )
    .join("");
}

async function showKey(key) {
  const el = $("#detail");
  el.innerHTML = `<div class="empty"><b>读取中…</b></div>`;
  try {
    const d = await api("/api/redis/key", { connId: state.current.id, db: state.db, key });
    renderDetail(d);
  } catch (e) {
    el.innerHTML = `<div class="empty"><b style="color: var(--danger)">读取失败</b><span>${esc(e.message)}</span></div>`;
  }
}

function renderDetail(d) {
  const el = $("#detail");
  if (!d.exists) {
    el.innerHTML = `<div class="empty"><b>Key 不存在或已过期</b><span>${esc(d.key)}</span></div>`;
    return;
  }
  const ttl = d.ttl < 0 ? (d.ttl === -1 ? "永久" : "不存在") : d.ttl + " 秒";
  let body = "";
  let copyValBtn = "";

  if (d.type === "string") {
    const raw = d.value || "";
    let shown = raw;
    let isJSON = false;
    try {
      const parsed = JSON.parse(raw);
      if (parsed !== null && typeof parsed === "object") {
        shown = JSON.stringify(parsed, null, 2);
        isJSON = true;
      }
    } catch {}
    copyValBtn = `<button class="btn small" id="btnCopyVal">复制值</button>`;
    body += `<div class="section-title">值 · ${d.length ?? 0} 字符${isJSON ? " · JSON 已格式化" : ""}</div><pre class="value-box">${esc(shown)}</pre>`;
  } else if (d.type === "hash") {
    const pairs = d.pairs || [];
    body +=
      `<div class="section-title">Hash · ${pairs.length} 个字段</div><div class="scroll"><table class="kv"><tbody>` +
      pairs.map(([f, v]) => `<tr><td class="k">${esc(f)}</td><td class="v">${esc(v)}</td></tr>`).join("") +
      `</tbody></table></div>`;
  } else if (d.type === "list") {
    const items = d.items || [];
    body +=
      `<div class="section-title">List · 共 ${d.length ?? items.length} 个元素，显示前 ${items.length} 个</div>` +
      items
        .map((v, i) => `<div class="list-item"><span class="idx">${i}</span><span class="li-val">${esc(v)}</span></div>`)
        .join("");
  } else if (d.type === "set") {
    const items = d.items || [];
    body +=
      `<div class="section-title">Set · 共 ${d.length ?? items.length} 个元素</div><div class="tags">` +
      items.map((v) => `<span class="tag-item">${esc(v)}</span>`).join("") +
      `</div>`;
  } else if (d.type === "zset") {
    const items = d.items || [];
    body +=
      `<div class="section-title">ZSet · 共 ${d.length ?? items.length} 个元素</div><div class="scroll"><table class="kv"><thead><tr><th>Member</th><th>Score</th></tr></thead><tbody>` +
      items.map((z) => `<tr><td class="v">${esc(z.member)}</td><td>${esc(z.score)}</td></tr>`).join("") +
      `</tbody></table></div>`;
  } else if (d.type === "stream") {
    const items = d.items || [];
    body +=
      `<div class="section-title">Stream · 共 ${d.length ?? 0} 条，显示前 ${items.length} 条</div>` +
      items
        .map(
          (m) =>
            `<div class="stream-item"><div class="stream-id">${esc(m.id)}</div><pre class="value-box small">${esc(JSON.stringify(m.values || {}, null, 2))}</pre></div>`,
        )
        .join("");
  } else {
    body += `<div class="empty"><b>暂不支持展开 ${esc(d.type)} 类型</b><span>只显示类型与 TTL</span></div>`;
  }

  el.innerHTML = `
    <div class="detail-head">
      <div class="detail-title" title="${esc(d.key)}">${esc(d.key)}</div>
      <div class="detail-tools">
        <span class="badge t-${esc(d.type)}">${esc(d.type)}</span>
        <span class="badge">TTL ${esc(ttl)}</span>
        ${copyValBtn}
        <button class="btn small" id="btnCopyKey">复制</button>
        <button class="btn small danger" id="btnDelKey">删除</button>
      </div>
    </div>
    <div class="detail-body">${body}</div>`;
  const del = el.querySelector("#btnDelKey");
  if (del) del.addEventListener("click", () => deleteKey(d.key));
  const copyKey = el.querySelector("#btnCopyKey");
  if (copyKey) copyKey.addEventListener("click", () => copyText(d.key, "已复制 Key"));
  const copyVal = el.querySelector("#btnCopyVal");
  if (copyVal)
    copyVal.addEventListener("click", () => {
      copyText(String(d.value ?? ""), "已复制值");
    });
}

async function deleteKey(key) {
  if (!confirm(`删除 key「${key}」？`)) return;
  try {
    await api("/api/redis/delete", { connId: state.current.id, db: state.db, keys: [key] });
    state.keys = state.keys.filter((k) => k.key !== key);
    state.selected = null;
    renderKeys();
    $("#detail").innerHTML = DETAIL_EMPTY;
    toast("已删除 " + key);
  } catch (e) {
    toast(e.message, true);
  }
}

function openConnModal(c) {
  editingId = c ? c.id : null;
  $("#connModalTitle").textContent = c ? "编辑连接" : "新建连接";
  $("#fName").value = c ? c.name : "";
  $("#fHost").value = c ? c.host : "127.0.0.1";
  $("#fPort").value = c ? c.port : 6379;
  $("#fPass").value = "";
  $("#fPass").placeholder = c && c.hasPassword ? "已保存（留空表示不修改）" : "没有密码可留空";
  $("#fDb").value = c ? c.db || 0 : 0;
  $("#fUser").value = c ? c.username || "" : "";
  $("#fTls").checked = c ? !!c.tls : false;
  $("#connModal").hidden = false;
  setTimeout(() => $("#fName").focus(), 30);
}

function closeConnModal() {
  $("#connModal").hidden = true;
}

async function saveConn() {
  const payload = {
    id: editingId || "",
    name: $("#fName").value.trim(),
    host: $("#fHost").value.trim() || "127.0.0.1",
    port: Number($("#fPort").value) || 6379,
    password: $("#fPass").value,
    db: Number($("#fDb").value) || 0,
    username: $("#fUser").value.trim(),
    tls: $("#fTls").checked,
  };
  if (!payload.name) {
    toast("请填写连接名称", true);
    return;
  }
  try {
    const r = await api("/api/redis/conns", payload);
    const wasEditing = !!editingId;
    closeConnModal();
    await loadConns();
    if (!wasEditing) {
      await selectConn(r.conn);
    } else if (state.current && state.current.id === r.conn.id) {
      state.current = r.conn;
      setConnState(r.conn.host + ":" + r.conn.port, true);
      renderConns();
    }
    toast("已保存");
  } catch (e) {
    toast(e.message, true);
  }
}

async function testConn() {
  const payload = {
    connId: editingId || "",
    host: $("#fHost").value.trim() || "127.0.0.1",
    port: Number($("#fPort").value) || 6379,
    password: $("#fPass").value,
    db: Number($("#fDb").value) || 0,
    username: $("#fUser").value.trim(),
    tls: $("#fTls").checked,
  };
  try {
    await api("/api/redis/test", payload);
    toast("连接成功");
  } catch (e) {
    toast(e.message, true);
  }
}

async function removeConn(id) {
  if (!confirm("删除这个连接？")) return;
  try {
    await api("/api/redis/conns?id=" + encodeURIComponent(id), undefined, "DELETE");
    if (state.current && state.current.id === id) {
      state.current = null;
      state.db = 0;
      state.keys = [];
      state.selected = null;
      state.done = true;
      setConnState("未连接", false);
      $("#detail").innerHTML = DETAIL_EMPTY;
      $("#keysBody").innerHTML = `<tr><td colspan="3" class="empty-cell">选择左侧连接后浏览 Key</td></tr>`;
      $("#keyCount").textContent = "";
      $("#btnMore").hidden = true;
    }
    await loadConns();
    toast("已删除连接");
  } catch (e) {
    toast(e.message, true);
  }
}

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
  if (li) selectConn(state.conns.find((c) => c.id === li.dataset.id));
});

$("#keysBody").addEventListener("click", (e) => {
  const tr = e.target.closest(".key-row");
  if (!tr) return;
  state.selected = tr.dataset.key;
  renderKeys();
  showKey(tr.dataset.key);
});

$("#btnNewConn").addEventListener("click", () => openConnModal(null));
$("#btnSaveConn").addEventListener("click", saveConn);
$("#btnTestConn").addEventListener("click", testConn);
$("#btnCancelConn").addEventListener("click", closeConnModal);
$("#btnCloseConn").addEventListener("click", closeConnModal);

$("#btnScan").addEventListener("click", () => scan(true));
$("#pattern").addEventListener("keydown", (e) => {
  if (e.key === "Enter") scan(true);
});
$("#dbSelect").addEventListener("change", () => {
  state.db = Number($("#dbSelect").value) || 0;
  state.selected = null;
  $("#detail").innerHTML = DETAIL_EMPTY;
  scan(true);
});
$("#btnMore").addEventListener("click", () => scan(false));
$("#btnRefresh").addEventListener("click", () => scan(true));
$("#btnWelcomeNew").addEventListener("click", () => openConnModal(null));

function openKeyModal() {
  $("#kKey").value = "";
  $("#kVal").value = "";
  $("#kTTL").value = "";
  $("#keyModal").hidden = false;
  setTimeout(() => $("#kKey").focus(), 30);
}

async function saveKey() {
  const key = $("#kKey").value.trim();
  if (!key) {
    toast("Key 不能为空", true);
    return;
  }
  if (!state.current) {
    toast("请先选择一个连接", true);
    return;
  }
  try {
    await api("/api/redis/set", {
      connId: state.current.id,
      db: state.db,
      key,
      value: $("#kVal").value,
      ttl: Number($("#kTTL").value) || 0,
    });
    $("#keyModal").hidden = true;
    toast("已保存 Key " + key);
    await scan(true);
  } catch (e) {
    toast(e.message, true);
  }
}

$("#btnNewKey").addEventListener("click", () => {
  if (!state.current) {
    toast("请先选择一个连接", true);
    return;
  }
  openKeyModal();
});
$("#btnSaveKey").addEventListener("click", saveKey);
$("#btnCancelKey").addEventListener("click", () => ($("#keyModal").hidden = true));
$("#btnCloseKey").addEventListener("click", () => ($("#keyModal").hidden = true));
/* ---------- 命令台 ---------- */
let cmdBusy = false;

function openCmdModal() {
  if (!state.current) {
    toast("请先选择一个连接", true);
    return;
  }
  $("#cmdDb").textContent = "db" + state.db + " · " + state.current.name;
  $("#cmdOut").hidden = true;
  $("#cmdModal").hidden = false;
  setTimeout(() => $("#cmdInput").focus(), 30);
}

function formatCmdResult(v) {
  if (v === null || v === undefined) return "(nil)";
  if (typeof v === "object") return JSON.stringify(v, null, 2);
  return String(v);
}

async function runCmd() {
  if (cmdBusy) return;
  const command = $("#cmdInput").value.trim();
  if (!command) return;
  cmdBusy = true;
  $("#btnRunCmd").disabled = true;
  const out = $("#cmdOut");
  try {
    const r = await api("/api/redis/cmd", { connId: state.current.id, db: state.db, command });
    out.hidden = false;
    out.textContent = formatCmdResult(r.result);
    out.style.color = "";
    $("#cmdInput").select();
    setTimeout(() => scan(true), 350);
  } catch (e) {
    out.hidden = false;
    out.textContent = "错误：" + e.message;
    out.style.color = "var(--danger)";
  } finally {
    cmdBusy = false;
    $("#btnRunCmd").disabled = false;
  }
}

$("#btnCmd").addEventListener("click", openCmdModal);
$("#btnCloseCmd").addEventListener("click", () => ($("#cmdModal").hidden = true));
$("#btnRunCmd").addEventListener("click", runCmd);
$("#cmdInput").addEventListener("keydown", (e) => {
  if (e.key === "Enter") {
    e.preventDefault();
    runCmd();
  }
});

document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape") return;
  if (!$("#keyModal").hidden) $("#keyModal").hidden = true;
  else if (!$("#cmdModal").hidden) $("#cmdModal").hidden = true;
});

loadConns();
