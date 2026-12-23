const TOKEN = new URLSearchParams(location.hash.slice(1) || location.search.slice(1)).get("token") || "";
const $ = (sel) => document.querySelector(sel);
const esc = (s) =>
  String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

const ICON_EDIT =
  '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 20h4l10.5-10.5a2.1 2.1 0 0 0-3-3L5 17v3z"/><path d="M13.5 6.5l3 3"/></svg>';
const ICON_TRASH =
  '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 7h16M9 7V5h6v2M6.5 7l1 12.5h9L17.5 7M10 11v5M14 11v5"/></svg>';

const PAGE_LIMIT = 200;
const STR_SEG = 65536;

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
  truncated: false,
  selected: null,
  checked: new Set(),
  scanning: false,
  stopRequested: false,
  batchDelArmed: false,
  detail: null,
  info: null,
  infoSection: "",
};

let editingId = null;
let detailSeq = 0;
let batchDelTimer = null;

const DETAIL_EMPTY = `<div class="empty">
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">
    <rect x="3.5" y="4.5" width="17" height="15" rx="2.5" /><path d="M3.5 9.5h17M8 14h8" />
  </svg>
  <b>选择一个 Key</b><span>右侧会显示类型、TTL 与可编辑的具体内容</span>
</div>`;

const MODE_LABEL = { standalone: "单机", sentinel: "哨兵", cluster: "集群" };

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

function ttlBadge(ttl) {
  if (ttl === -1) return "TTL 永久";
  if (ttl === -2 || ttl === undefined) return "TTL -";
  return `TTL ${ttlText(ttl)}（${ttl}s）`;
}

function renderConns() {
  const ul = $("#connList");
  ul.innerHTML =
    state.conns
      .map((c) => {
        const mode = c.mode && c.mode !== "standalone" ? `<span class="conn-mode">${MODE_LABEL[c.mode] || esc(c.mode)}</span>` : "";
        const addr = c.mode === "cluster" || c.mode === "sentinel" ? (c.nodes || []).join(", ") : `${c.host}:${c.port}`;
        return `
    <li class="conn-item${state.current && state.current.id === c.id ? " active" : ""}" data-id="${esc(c.id)}"
        title="${esc(addr)}">
      <span class="dot"></span>
      <span class="name">${esc(c.name)}${mode}</span>
      <span class="conn-tools">
        <button class="icon-btn" data-edit="${esc(c.id)}" title="编辑">${ICON_EDIT}</button>
        <button class="icon-btn danger" data-del="${esc(c.id)}" title="删除">${ICON_TRASH}</button>
      </span>
    </li>`;
      })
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

function connEndpoint(c) {
  if (c.mode === "cluster" || c.mode === "sentinel") {
    const nodes = c.nodes || [];
    return `${MODE_LABEL[c.mode] || c.mode} · ${nodes[0] || ""}${nodes.length > 1 ? ` +${nodes.length - 1}` : ""}`;
  }
  return `${c.host}:${c.port}`;
}

function dbSelectHtml(selected) {
  const dbs = state.dbs.length ? state.dbs : [{ index: 0, keys: 0 }];
  return dbs
    .map((d) => `<option value="${d.index}"${d.index === selected ? " selected" : ""}>db${d.index} · ${d.keys} keys</option>`)
    .join("");
}

async function refreshDbs() {
  if (!state.current) return;
  try {
    const r = await api("/api/redis/databases", { connId: state.current.id });
    state.dbs = r.databases || [];
    const sel = $("#dbSelect");
    if (state.current.mode !== "cluster") sel.innerHTML = dbSelectHtml(state.db);
  } catch {}
}

async function selectConn(c) {
  if (!c) return;
  state.current = c;
  state.keys = [];
  state.checked.clear();
  state.batchDelArmed = false;
  state.cursor = "0";
  state.done = true;
  state.truncated = false;
  state.selected = null;
  state.detail = null;
  detailSeq++;
  renderConns();
  $("#detail").innerHTML = DETAIL_EMPTY;
  setConnState("连接中…", false);
  const sel = $("#dbSelect");
  sel.innerHTML = `<option value="0">db0</option>`;
  try {
    const r = await api("/api/redis/databases", { connId: c.id });
    state.dbs = r.databases || [];
    state.db = c.mode === "cluster" ? 0 : c.db || 0;
    sel.innerHTML = dbSelectHtml(state.db);
    sel.disabled = c.mode === "cluster";
    setConnState(connEndpoint(c), true);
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
    state.truncated = false;
    state.selected = null;
    state.detail = null;
    state.checked.clear();
    state.batchDelArmed = false;
    detailSeq++;
  }
  if (state.done && !reset) return;
  const count = Math.min(1000, Math.max(1, Math.round(Number($("#scanCount").value) || 200)));
  const type = $("#typeFilter").value;
  $("#btnScan").disabled = true;
  try {
    const r = await api("/api/redis/scan", {
      connId: state.current.id,
      db: state.db,
      pattern: $("#pattern").value.trim() || "*",
      cursor: state.cursor,
      count,
      type,
    });
    const seen = new Set(state.keys.map((k) => k.key));
    for (const k of r.keys || []) {
      if (seen.has(k.key)) continue;
      state.keys.push(k);
      seen.add(k.key);
    }
    state.cursor = r.cursor || "0";
    state.done = state.cursor === "0";
    state.truncated = !!r.truncated;
    renderKeys();
    if (reset) $("#detail").innerHTML = DETAIL_EMPTY;
  } catch (e) {
    toast(e.message, true);
    state.done = true;
    renderKeys();
  }
  $("#btnScan").disabled = false;
}

function updateScanAllBtn() {
  const btn = $("#btnScanAll");
  btn.textContent = state.scanning ? "停止扫描" : "扫描全部";
  btn.classList.toggle("danger", state.scanning);
}

async function scanAll() {
  if (!state.current) {
    toast("请先选择一个连接", true);
    return;
  }
  if (state.scanning) {
    state.stopRequested = true;
    return;
  }
  state.scanning = true;
  state.stopRequested = false;
  updateScanAllBtn();
  try {
    await scan(true);
    let guard = 0;
    while (!state.done && !state.stopRequested && guard < 500) {
      guard++;
      await scan(false);
      if (state.keys.length >= 50000) {
        toast("已加载 50000 个 Key，停止继续扫描（可使用更精确的匹配模式）", true);
        break;
      }
    }
    if (state.stopRequested) toast(`已停止扫描，已加载 ${state.keys.length} 个 Key`);
  } finally {
    state.scanning = false;
    state.stopRequested = false;
    updateScanAllBtn();
  }
}

function updateCheckedUI() {
  const n = state.checked.size;
  $("#checkedInfo").textContent = n ? `已选 ${n} 个` : "";
  const btn = $("#btnBatchDel");
  btn.disabled = n === 0;
  btn.classList.toggle("confirming", state.batchDelArmed);
  btn.textContent = state.batchDelArmed ? `确认删除 ${n} 个` : n ? `批量删除 (${n})` : "批量删除";
  const all = $("#chkAll");
  if (all) {
    all.checked = state.keys.length > 0 && n === state.keys.length;
    all.indeterminate = n > 0 && n < state.keys.length;
  }
}

function renderKeys() {
  const tbody = $("#keysBody");
  const more = $("#btnMore");
  $("#keyCount").textContent = state.keys.length
    ? state.truncated
      ? `已加载 ${state.keys.length} 个 Key（集群结果已截断，请缩小匹配）`
      : `已加载 ${state.keys.length} 个 Key`
    : "";
  more.hidden = state.done || !state.keys.length;
  updateCheckedUI();
  if (!state.keys.length) {
    tbody.innerHTML = `<tr><td colspan="4" class="empty-cell">没有匹配的 Key</td></tr>`;
    return;
  }
  tbody.innerHTML = state.keys
    .map(
      (k) => `
    <tr class="key-row${state.selected === k.key ? " active" : ""}" data-key="${esc(k.key)}">
      <td class="col-chk"><input type="checkbox" class="key-chk" data-key="${esc(k.key)}"${state.checked.has(k.key) ? " checked" : ""} /></td>
      <td class="key-name" title="${esc(k.key)}">${esc(k.key)}</td>
      <td><span class="badge t-${esc(k.type)}">${esc(k.type)}</span></td>
      <td class="ttl">${ttlText(k.ttl)}</td>
    </tr>`,
    )
    .join("");
}

async function onBatchDelete() {
  if (!state.current) return;
  const keys = [...state.checked];
  if (!keys.length) return;
  const btn = $("#btnBatchDel");
  if (!state.batchDelArmed) {
    state.batchDelArmed = true;
    updateCheckedUI();
    clearTimeout(batchDelTimer);
    batchDelTimer = setTimeout(() => {
      state.batchDelArmed = false;
      updateCheckedUI();
    }, 4000);
    toast(`再次点击将删除所选 ${keys.length} 个 Key，无法恢复`);
    return;
  }
  state.batchDelArmed = false;
  clearTimeout(batchDelTimer);
  btn.disabled = true;
  try {
    const r = await api("/api/redis/delete", { connId: state.current.id, db: state.db, keys });
    const removed = new Set(keys);
    state.keys = state.keys.filter((k) => !removed.has(k.key));
    if (state.selected && removed.has(state.selected)) {
      state.selected = null;
      state.detail = null;
      detailSeq++;
      $("#detail").innerHTML = DETAIL_EMPTY;
    }
    state.checked.clear();
    renderKeys();
    toast(`已删除 ${r.deleted ?? keys.length} 个 Key`);
    void refreshDbs();
  } catch (e) {
    toast(e.message, true);
  } finally {
    updateCheckedUI();
  }
}

function exportKeys() {
  if (!state.keys.length) {
    toast("当前没有可导出的 Key", true);
    return;
  }
  const fmt = $("#exportFmt").value;
  const stamp = new Date().toISOString().replace(/[-:T]/g, "").slice(0, 14);
  let content = "";
  let mime = "text/plain;charset=utf-8";
  if (fmt === "json") {
    content = JSON.stringify(
      state.keys.map((k) => ({ key: k.key, type: k.type, ttl: k.ttl })),
      null,
      2,
    );
    mime = "application/json;charset=utf-8";
  } else {
    const q = (v) => `"${String(v ?? "").replace(/"/g, '""')}"`;
    content = "\ufeff" + "key,type,ttl\n" + state.keys.map((k) => [q(k.key), q(k.type), k.ttl].join(",")).join("\n") + "\n";
    mime = "text/csv;charset=utf-8";
  }
  const blob = new Blob([content], { type: mime });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = `redis-db${state.db}-keys-${stamp}.${fmt}`;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
  toast(`已导出 ${state.keys.length} 个 Key（${fmt.toUpperCase()}）`);
}

/* ---------- Key 详情 ---------- */

function detailBase(key) {
  return { connId: state.current.id, db: state.db, key };
}

async function showKey(key) {
  const el = $("#detail");
  state.selected = key;
  state.detail = null;
  renderKeys();
  el.innerHTML = `<div class="empty"><b>读取中…</b></div>`;
  const seq = ++detailSeq;
  try {
    // 不传 limit：服务端对 String 默认每次 64KB 分段，其余类型默认每页 200 条。
    const d = await api("/api/redis/key", { ...detailBase(key) });
    if (seq !== detailSeq) return;
    state.detail = { ...d, key };
    renderDetail();
  } catch (e) {
    if (seq !== detailSeq) return;
    state.detail = null;
    el.innerHTML = `<div class="empty"><b style="color: var(--danger)">读取失败</b><span>${esc(e.message)}</span></div>`;
  }
}

async function reloadDetail() {
  if (!state.detail || !state.current) return;
  await showKey(state.detail.key);
}

function moreRow(d, loaded, unit) {
  if (!d.hasMore) return `<div class="more-row done">已加载全部 ${loaded} ${unit}（共 ${d.length ?? loaded}）</div>`;
  return `<div class="more-row"><span>已加载 ${loaded} / ${d.length ?? "?"} ${unit}</span><button class="btn small" data-act="more">加载更多</button></div>`;
}

function parseFieldLines(text) {
  const fields = {};
  let count = 0;
  for (const raw of String(text || "").split(/\r?\n/)) {
    const line = raw.trim();
    if (!line) continue;
    const i = line.indexOf("=");
    if (i <= 0) return { ok: false, error: `字段格式应为 field=value：${line}` };
    fields[line.slice(0, i).trim()] = line.slice(i + 1);
    count++;
  }
  if (!count) return { ok: false, error: "至少填写一行 field=value" };
  return { ok: true, fields };
}

function renderDetail() {
  const el = $("#detail");
  const d = state.detail;
  if (!d) return;
  if (!d.exists) {
    el.innerHTML = `<div class="empty"><b>Key 不存在或已过期</b><span>${esc(d.key)}</span></div>`;
    return;
  }
  let body = "";

  if (d.type === "string") {
    const shown = d.value || "";
    const total = d.length ?? shown.length;
    const loaded = d.loaded ?? shown.length;
    const hasMore = !!d.hasMore;
    let isJSON = false;
    try {
      const parsed = JSON.parse(shown);
      if (parsed !== null && typeof parsed === "object") isJSON = true;
    } catch {}
    body = `<div class="section-title">值 · ${total} 字符${hasMore ? `（已加载 ${loaded}）` : ""}${isJSON ? " · JSON" : ""}</div>
      <textarea id="strValue" class="value-box editor" rows="10" spellcheck="false"${hasMore ? " readonly" : ""}>${esc(shown)}</textarea>
      <div class="edit-actions">
        <button class="btn small primary" id="btnStrSave"${hasMore ? " disabled" : ""}>保存</button>
        <button class="btn small" id="btnStrFormat"${hasMore ? " disabled" : ""}>格式化 JSON</button>
        <button class="btn small" id="btnCopyVal">复制值</button>
        ${hasMore ? `<button class="btn small" data-act="more">加载更多（+64KB）</button>` : ""}
        <span class="hint-inline">${hasMore ? "值过长尚未完整加载：请先加载完整后再编辑保存" : "保存会覆盖整个值，原 TTL 保持不变"}</span>
      </div>`;
  } else if (d.type === "hash") {
    const pairs = d.pairs || [];
    const rows = pairs
      .map(
        ([f, v], i) => `<tr data-idx="${i}">
          <td class="k">${esc(f)}</td>
          <td class="v"><span class="cell-text" title="${esc(v)}">${esc(v)}</span><input class="cell-input" type="text" hidden spellcheck="false" /></td>
          <td class="ops"><button class="btn tiny" data-act="edit">编辑</button><button class="btn tiny primary" data-act="save" hidden>保存</button><button class="btn tiny" data-act="cancel" hidden>取消</button><button class="btn tiny danger" data-act="del">删除</button></td>
        </tr>`,
      )
      .join("");
    body = `<div class="section-title">Hash · 共 ${d.length ?? pairs.length} 个字段${d.hasMore ? `（已加载 ${pairs.length}）` : ""}</div>
      <div class="add-row"><input id="hashField" placeholder="新字段" spellcheck="false" /><input id="hashValue" placeholder="值" spellcheck="false" /><button class="btn small primary" id="btnHashAdd">添加字段</button></div>
      ${rows ? `<div class="scroll"><table class="kv edit-table hash-table"><thead><tr><th>字段</th><th>值</th><th class="ops">操作</th></tr></thead><tbody>${rows}</tbody></table></div>` : `<div class="hint-inline">该 Hash 还没有字段</div>`}
      ${moreRow(d, pairs.length, "个字段")}`;
  } else if (d.type === "list") {
    const items = d.items || [];
    const base = d.offset || 0;
    body = `<div class="section-title">List · 共 ${d.length ?? items.length} 个元素${d.hasMore ? `（已加载 ${items.length}）` : ""}</div>
      <div class="add-row"><input id="listValue" placeholder="新元素值" spellcheck="false" /><button class="btn small" id="btnListHead">头部插入</button><button class="btn small primary" id="btnListTail">尾部追加</button></div>
      ${
        items.length
          ? items
              .map(
                (v, i) => `<div class="list-item" data-idx="${i}">
          <span class="idx">${base + i}</span>
          <span class="li-val" title="${esc(v)}">${esc(v)}</span>
          <input class="cell-input li-input" type="text" hidden spellcheck="false" />
          <span class="row-ops"><button class="btn tiny" data-act="edit">编辑</button><button class="btn tiny primary" data-act="save" hidden>保存</button><button class="btn tiny" data-act="cancel" hidden>取消</button><button class="btn tiny danger" data-act="del">删除</button></span>
        </div>`,
              )
              .join("")
          : `<div class="hint-inline">该 List 为空</div>`
      }
      ${moreRow(d, items.length, "个元素")}`;
  } else if (d.type === "set") {
    const items = d.items || [];
    body = `<div class="section-title">Set · 共 ${d.length ?? items.length} 个元素${d.hasMore ? `（已加载 ${items.length}）` : ""}</div>
      <div class="add-row"><input id="setMember" placeholder="新成员" spellcheck="false" /><button class="btn small primary" id="btnSetAdd">添加成员</button></div>
      <div class="tags">${items.map((v, i) => `<span class="tag-item">${esc(v)}<button class="tag-x" data-act="del" data-idx="${i}" title="移除">×</button></span>`).join("") || `<span class="hint-inline">该 Set 为空</span>`}</div>
      ${moreRow(d, items.length, "个元素")}`;
  } else if (d.type === "zset") {
    const items = d.items || [];
    const base = d.offset || 0;
    const rows = items
      .map(
        (z, i) => `<tr data-idx="${i}">
          <td class="rank">${base + i + 1}</td>
          <td class="v">${esc(z.member)}</td>
          <td class="score"><span class="cell-text">${esc(z.score)}</span><input class="cell-input score-input" type="number" step="any" hidden /></td>
          <td class="ops"><button class="btn tiny" data-act="edit">改分</button><button class="btn tiny primary" data-act="save" hidden>保存</button><button class="btn tiny" data-act="cancel" hidden>取消</button><button class="btn tiny danger" data-act="del">删除</button></td>
        </tr>`,
      )
      .join("");
    body = `<div class="section-title">ZSet · 共 ${d.length ?? items.length} 个元素${d.hasMore ? `（已加载 ${items.length}）` : ""}</div>
      <div class="add-row"><input id="zsetMember" placeholder="成员" spellcheck="false" /><input id="zsetScore" class="score-input" type="number" step="any" placeholder="分值" /><button class="btn small primary" id="btnZsetAdd">添加 / 更新</button></div>
      ${rows ? `<div class="scroll"><table class="kv edit-table zset-table"><thead><tr><th class="rank-col">#</th><th>Member</th><th class="score-col">Score</th><th class="ops">操作</th></tr></thead><tbody>${rows}</tbody></table></div>` : `<div class="hint-inline">该 ZSet 为空</div>`}
      ${moreRow(d, items.length, "个元素")}`;
  } else if (d.type === "stream") {
    const items = d.items || [];
    const groups = d.groups || [];
    const groupRows = groups
      .map((g) => {
        const chips = (g.consumerList || [])
          .map(
            (c) =>
              `<span class="consumer-chip" title="待处理 ${esc(c.pending)} · 空闲 ${esc(c.idle)}s">${esc(c.name)}${
                c.pending ? ` · ${esc(c.pending)}` : ""
              }</span>`,
          )
          .join("");
        return `<tr>
          <td class="k">${esc(g.name)}</td>
          <td class="v">${esc(g.consumers)}${chips ? `<div class="consumer-list">${chips}</div>` : ""}</td>
          <td>${esc(g.pending)}</td>
          <td class="mono-cell">${esc(g.lastDeliveredId || "—")}</td>
          <td>${g.lag != null ? esc(g.lag) : "—"}</td>
        </tr>`;
      })
      .join("");
    body = `<div class="section-title">Stream · 共 ${d.length ?? items.length} 条消息${d.hasMore ? `（已加载 ${items.length}）` : ""}</div>
      <div class="add-row stream-add">
        <textarea id="streamFields" rows="2" placeholder="每行一个字段：field=value（例如 type=paid）" spellcheck="false"></textarea>
        <button class="btn small primary" id="btnStreamAdd">追加消息</button>
      </div>
      ${
        items.length
          ? items
              .map(
                (m, i) => `<div class="stream-item" data-idx="${i}">
          <div class="stream-id"><span>${esc(m.id)}</span><button class="btn tiny danger" data-act="del">删除</button></div>
          <pre class="value-box small">${esc(JSON.stringify(m.values || {}, null, 2))}</pre>
        </div>`,
              )
              .join("")
          : `<div class="hint-inline">该 Stream 没有消息</div>`
      }
      ${moreRow(d, items.length, "条消息")}
      <div class="section-title">消费组 · ${groups.length}</div>
      ${
        groups.length
          ? `<div class="scroll"><table class="kv group-table"><thead><tr><th>组名</th><th>消费者</th><th>Pending</th><th>最后投递 ID</th><th>Lag</th></tr></thead><tbody>${groupRows}</tbody></table></div>`
          : `<div class="hint-inline">该 Stream 还没有消费组（可用命令台执行 XGROUP CREATE 创建）</div>`
      }`;
  } else {
    body = `<div class="empty"><b>暂不支持展开 ${esc(d.type)} 类型</b><span>只显示类型与 TTL</span></div>`;
  }

  el.innerHTML = `
    <div class="detail-head">
      <div class="detail-title" title="${esc(d.key)}">${esc(d.key)}</div>
      <div class="detail-tools">
        <span class="badge t-${esc(d.type)}">${esc(d.type)}</span>
        <button class="btn small" id="btnTtl" title="修改过期时间">${esc(ttlBadge(d.ttl))}</button>
        <button class="btn small" id="btnCopyKey">复制 Key</button>
        <button class="btn small danger" id="btnDelKey">删除</button>
      </div>
    </div>
    <div class="detail-body">${body}</div>`;
  bindDetailStatic();
}

function bindDetailStatic() {
  const d = state.detail;
  if (!d) return;
  const on = (sel, ev, fn) => {
    const el = $(sel);
    if (el) el.addEventListener(ev, fn);
  };
  on("#btnCopyKey", "click", () => copyText(d.key, "已复制 Key"));
  on("#btnDelKey", "click", () => deleteKey(d.key));
  on("#btnTtl", "click", openTtlModal);
  if (d.type === "string") {
    const ta = $("#strValue");
    on("#btnStrSave", "click", () => saveString(ta.value));
    on("#btnStrFormat", "click", () => {
      try {
        ta.value = JSON.stringify(JSON.parse(ta.value), null, 2);
        toast("已格式化 JSON");
      } catch {
        toast("不是合法的 JSON，无法格式化", true);
      }
    });
    on("#btnCopyVal", "click", () => copyText(ta.value, "已复制值"));
  } else if (d.type === "hash") {
    const add = () => {
      const f = $("#hashField").value;
      const v = $("#hashValue").value;
      if (!f) {
        toast("请填写字段名", true);
        $("#hashField").focus();
        return;
      }
      void editOp({ op: "hset", field: f, value: v }, `已写入字段 ${f}`);
    };
    on("#btnHashAdd", "click", add);
    on("#hashField", "keydown", (e) => {
      if (e.key === "Enter") add();
    });
  } else if (d.type === "list") {
    const push = (head) => {
      const inp = $("#listValue");
      if (inp.value === "" && !confirm("插入空字符串元素？")) return;
      void editOp({ op: head ? "lpush" : "rpush", value: inp.value }, head ? "已在头部插入" : "已在尾部追加");
    };
    on("#btnListHead", "click", () => push(true));
    on("#btnListTail", "click", () => push(false));
  } else if (d.type === "set") {
    on("#btnSetAdd", "click", () => {
      const m = $("#setMember").value;
      if (!m) {
        toast("请填写成员", true);
        return;
      }
      void editOp({ op: "sadd", member: m }, "已添加成员");
    });
  } else if (d.type === "zset") {
    on("#btnZsetAdd", "click", () => {
      const m = $("#zsetMember").value;
      const s = $("#zsetScore").value;
      const sc = Number(s);
      if (!m) {
        toast("请填写成员", true);
        return;
      }
      if (s.trim() === "" || !Number.isFinite(sc)) {
        toast("请填写有效的分值", true);
        return;
      }
      void editOp({ op: "zadd", member: m, score: sc }, "已写入 ZSet");
    });
  } else if (d.type === "stream") {
    on("#btnStreamAdd", "click", () => {
      const parsed = parseFieldLines($("#streamFields").value);
      if (!parsed.ok) {
        toast(parsed.error, true);
        return;
      }
      void editOp({ op: "xadd", fields: parsed.fields }, "已追加消息");
    });
  }
}

async function saveString(value) {
  const d = state.detail;
  if (!d || !state.current) return;
  try {
    await api("/api/redis/set", { ...detailBase(d.key), value, keepTTL: true });
    toast("已保存值");
    await reloadDetail();
  } catch (e) {
    toast(e.message, true);
  }
}

async function editOp(body, okMsg) {
  const d = state.detail;
  if (!d || !state.current) return false;
  try {
    await api("/api/redis/edit", { ...detailBase(d.key), ...body });
    toast(okMsg || "已保存");
    await reloadDetail();
    void refreshDbs();
    return true;
  } catch (e) {
    toast(e.message, true);
    return false;
  }
}

async function loadMoreDetail() {
  const d = state.detail;
  if (!d || !state.current) return;
  const btn = $("#detail [data-act='more']");
  if (btn) btn.disabled = true;
  try {
    let req;
    if (d.type === "string") req = { offset: d.loaded ?? 0, limit: STR_SEG };
    else if (d.type === "hash") req = { cursor: d.cursor || "0", limit: PAGE_LIMIT };
    else if (d.type === "list") req = { offset: (d.offset || 0) + (d.items || []).length, limit: PAGE_LIMIT };
    else if (d.type === "set") req = { cursor: d.cursor || "0", limit: PAGE_LIMIT };
    else if (d.type === "zset") req = { offset: (d.offset || 0) + (d.items || []).length, limit: PAGE_LIMIT };
    else if (d.type === "stream") req = { limit: 50, start: d.nextStart || "" };
    else return;
    const r = await api("/api/redis/key", { ...detailBase(d.key), ...req });
    if (state.detail !== d) return;
    mergeDetail(d, r);
    renderDetail();
  } catch (e) {
    toast(e.message, true);
    if (btn) btn.disabled = false;
  }
}

function mergeDetail(d, r) {
  if (d.type === "string") {
    d.value = (d.value || "") + (r.value || "");
    d.loaded = r.loaded;
    d.length = r.length;
    d.hasMore = !!r.hasMore;
  } else if (d.type === "hash") {
    const seen = new Set((d.pairs || []).map((p) => p[0]));
    for (const p of r.pairs || []) {
      if (seen.has(p[0])) continue;
      d.pairs.push(p);
      seen.add(p[0]);
    }
    d.cursor = r.cursor || "0";
    d.hasMore = !!r.hasMore;
    d.length = r.length;
  } else if (d.type === "list" || d.type === "zset") {
    d.items = (d.items || []).concat(r.items || []);
    d.hasMore = !!r.hasMore;
    d.length = r.length;
  } else if (d.type === "set") {
    const seen = new Set(d.items || []);
    for (const it of r.items || []) {
      if (seen.has(it)) continue;
      d.items.push(it);
      seen.add(it);
    }
    d.cursor = r.cursor || "0";
    d.hasMore = !!r.hasMore;
    d.length = r.length;
  } else if (d.type === "stream") {
    d.items = (d.items || []).concat(r.items || []);
    if (r.nextStart) d.nextStart = r.nextStart;
    d.hasMore = !!r.hasMore;
    d.length = r.length;
    if (r.groups) d.groups = r.groups;
  }
}

async function deleteKey(key) {
  if (!confirm(`删除 key「${key}」？`)) return;
  try {
    await api("/api/redis/delete", { ...detailBase(key), keys: [key] });
    state.keys = state.keys.filter((k) => k.key !== key);
    state.checked.delete(key);
    if (state.selected === key) {
      state.selected = null;
      state.detail = null;
      detailSeq++;
      $("#detail").innerHTML = DETAIL_EMPTY;
    }
    renderKeys();
    toast("已删除 " + key);
    void refreshDbs();
  } catch (e) {
    toast(e.message, true);
  }
}

/* ---------- Key 详情点击代理 ---------- */

$("#detail").addEventListener("click", async (e) => {
  const btn = e.target.closest("[data-act]");
  if (!btn) return;
  const act = btn.dataset.act;
  const d = state.detail;
  if (!d) return;
  if (act === "more") {
    void loadMoreDetail();
    return;
  }
  const row = btn.closest("[data-idx]");
  const idx = row ? Number(row.dataset.idx) : -1;
  if (act === "edit") {
    if (!row || idx < 0) return;
    const input = row.querySelector(".cell-input");
    if (!input) return;
    let cur = "";
    if (d.type === "hash") cur = ((d.pairs || [])[idx] || [])[1] ?? "";
    else if (d.type === "list") cur = (d.items || [])[idx] ?? "";
    else if (d.type === "zset") cur = String(((d.items || [])[idx] || {}).score ?? "");
    input.value = cur;
    input.hidden = false;
    const text = row.querySelector(".cell-text") || row.querySelector(".li-val");
    if (text) text.hidden = true;
    row.querySelectorAll('[data-act="edit"],[data-act="del"]').forEach((b) => (b.hidden = true));
    row.querySelectorAll('[data-act="save"],[data-act="cancel"]').forEach((b) => (b.hidden = false));
    input.focus();
    if (input.select) input.select();
    return;
  }
  if (act === "cancel") {
    if (!row) return;
    const input = row.querySelector(".cell-input");
    if (input) input.hidden = true;
    const text = row.querySelector(".cell-text") || row.querySelector(".li-val");
    if (text) text.hidden = false;
    row.querySelectorAll('[data-act="edit"],[data-act="del"]').forEach((b) => (b.hidden = false));
    row.querySelectorAll('[data-act="save"],[data-act="cancel"]').forEach((b) => (b.hidden = true));
    return;
  }
  if (act === "save") {
    if (!row || idx < 0) return;
    const input = row.querySelector(".cell-input");
    if (!input) return;
    const val = input.value;
    if (d.type === "hash") {
      const f = ((d.pairs || [])[idx] || [])[0];
      if (f == null) return;
      await editOp({ op: "hset", field: f, value: val }, "已保存字段");
    } else if (d.type === "list") {
      await editOp({ op: "lset", index: (d.offset || 0) + idx, value: val }, `已修改索引 ${(d.offset || 0) + idx}`);
    } else if (d.type === "zset") {
      const m = ((d.items || [])[idx] || {}).member;
      const sc = Number(val);
      if (val.trim() === "" || !Number.isFinite(sc)) {
        toast("请输入有效的分值", true);
        return;
      }
      await editOp({ op: "zadd", member: m, score: sc }, "已更新分值");
    }
    return;
  }
  if (act === "del") {
    if (idx < 0) return;
    if (d.type === "hash") {
      const f = ((d.pairs || [])[idx] || [])[0];
      if (f == null || !confirm(`删除字段「${f}」？`)) return;
      await editOp({ op: "hdel", field: f }, "已删除字段");
    } else if (d.type === "list") {
      const abs = (d.offset || 0) + idx;
      const v = (d.items || [])[idx];
      if (v == null || !confirm(`删除索引 ${abs} 的元素「${v}」？`)) return;
      await editOp({ op: "lrem", index: abs }, `已删除索引 ${abs} 的元素`);
    } else if (d.type === "set") {
      const m = (d.items || [])[idx];
      if (m == null || !confirm(`移除成员「${m}」？`)) return;
      await editOp({ op: "srem", member: m }, "已移除成员");
    } else if (d.type === "zset") {
      const m = ((d.items || [])[idx] || {}).member;
      if (m == null || !confirm(`删除成员「${m}」？`)) return;
      await editOp({ op: "zrem", member: m }, "已删除成员");
    } else if (d.type === "stream") {
      const id = ((d.items || [])[idx] || {}).id;
      if (!id || !confirm(`删除消息「${id}」？`)) return;
      await editOp({ op: "xdel", id }, "已删除消息");
    }
  }
});

/* ---------- TTL 弹窗 ---------- */

function openTtlModal() {
  const d = state.detail;
  if (!d) return;
  $("#ttlKey").textContent = `${d.key} · 当前 ${d.ttl === -1 ? "永久" : d.ttl < 0 ? "-" : `${d.ttl} 秒`}`;
  $("#ttlInput").value = d.ttl > 0 ? String(d.ttl) : "";
  $("#ttlModal").hidden = false;
  setTimeout(() => $("#ttlInput").focus(), 30);
}

async function saveTtl() {
  const v = Number($("#ttlInput").value);
  if (!Number.isInteger(v) || v <= 0) {
    toast("请输入大于 0 的整数秒数", true);
    return;
  }
  if (await editOp({ op: "expire", ttl: v }, `已设置 TTL ${v} 秒`)) $("#ttlModal").hidden = true;
}

async function persistTtl() {
  if (await editOp({ op: "persist" }, "已设为永久（移除过期时间）")) $("#ttlModal").hidden = true;
}

$("#btnTTLSave").addEventListener("click", () => void saveTtl());
$("#btnTTLPersist").addEventListener("click", () => void persistTtl());
$("#btnTTLCancel").addEventListener("click", () => ($("#ttlModal").hidden = true));
$("#btnCloseTTL").addEventListener("click", () => ($("#ttlModal").hidden = true));
$("#ttlInput").addEventListener("keydown", (e) => {
  if (e.key === "Enter") {
    e.preventDefault();
    void saveTtl();
  }
});
$("#ttlQuick").addEventListener("click", (e) => {
  const btn = e.target.closest("[data-ttl]");
  if (!btn) return;
  $("#ttlInput").value = btn.dataset.ttl;
  $("#ttlInput").focus();
});

/* ---------- 连接表单 ---------- */

function parseNodesText(t) {
  return String(t || "")
    .split(/[\s,;]+/)
    .map((s) => s.trim())
    .filter(Boolean);
}

function syncConnModeFields() {
  const mode = $("#fMode").value;
  $("#fMasterWrap").hidden = mode !== "sentinel";
  $("#fNodesWrap").hidden = mode === "standalone";
  if (mode === "sentinel") {
    $("#fNodesLabel").textContent = "哨兵地址（host:port，每行或逗号分隔）";
    $("#fNodes").placeholder = "例如 127.0.0.1:26379";
  } else if (mode === "cluster") {
    $("#fNodesLabel").textContent = "集群种子节点（host:port，每行或逗号分隔）";
    $("#fNodes").placeholder = "例如 127.0.0.1:7000";
  }
  $("#fDb").disabled = mode === "cluster";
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
  $("#fMode").value = (c && c.mode) || "standalone";
  $("#fTimeout").value = c && c.timeoutSec ? String(c.timeoutSec) : "";
  $("#fMaster").value = c ? c.masterName || "" : "";
  $("#fNodes").value = c && c.nodes ? c.nodes.join("\n") : "";
  syncConnModeFields();
  $("#connModal").hidden = false;
  setTimeout(() => $("#fName").focus(), 30);
}

function closeConnModal() {
  $("#connModal").hidden = true;
}

function connPayload() {
  const mode = $("#fMode").value;
  return {
    id: editingId || "",
    name: $("#fName").value.trim(),
    host: $("#fHost").value.trim() || "127.0.0.1",
    port: Number($("#fPort").value) || 6379,
    password: $("#fPass").value,
    db: mode === "cluster" ? 0 : Number($("#fDb").value) || 0,
    username: $("#fUser").value.trim(),
    tls: $("#fTls").checked,
    mode,
    masterName: mode === "sentinel" ? $("#fMaster").value.trim() : "",
    nodes: mode === "standalone" ? [] : parseNodesText($("#fNodes").value),
    timeoutSec: Number($("#fTimeout").value) || 0,
  };
}

async function saveConn() {
  const payload = connPayload();
  if (!payload.name) {
    toast("请填写连接名称", true);
    return;
  }
  if (payload.mode === "sentinel" && !payload.masterName) {
    toast("哨兵模式需要填写主节点名称（Master Name）", true);
    return;
  }
  if (payload.mode !== "standalone" && !payload.nodes.length) {
    toast(payload.mode === "sentinel" ? "请填写至少一个哨兵地址" : "请填写至少一个集群种子节点", true);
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
      setConnState(connEndpoint(r.conn), true);
      renderConns();
    }
    toast("已保存");
  } catch (e) {
    toast(e.message, true);
  }
}

async function testConn() {
  const p = connPayload();
  try {
    await api("/api/redis/test", {
      connId: p.id,
      host: p.host,
      port: p.port,
      password: p.password,
      db: p.db,
      username: p.username,
      tls: p.tls,
      mode: p.mode,
      masterName: p.masterName,
      nodes: p.nodes,
      timeoutSec: p.timeoutSec,
    });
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
      state.checked.clear();
      state.selected = null;
      state.detail = null;
      detailSeq++;
      state.done = true;
      setConnState("未连接", false);
      $("#detail").innerHTML = DETAIL_EMPTY;
      $("#keysBody").innerHTML = `<tr><td colspan="4" class="empty-cell">选择左侧连接后浏览 Key</td></tr>`;
      $("#keyCount").textContent = "";
      $("#btnMore").hidden = true;
      updateCheckedUI();
    }
    await loadConns();
    toast("已删除连接");
  } catch (e) {
    toast(e.message, true);
  }
}

/* ---------- 新建 Key（多类型） ---------- */

function syncKeyTypeFields() {
  const t = $("#kType").value;
  const fieldWrap = $("#kFieldWrap");
  const valLabel = $("#kValLabel");
  const val = $("#kVal");
  const hint = $("#keyModalHint");
  fieldWrap.hidden = t !== "hash";
  $("#kScoreWrap").hidden = t !== "zset";
  $("#kTTLWrap").hidden = false;
  if (t === "string") {
    valLabel.textContent = "值";
    val.placeholder = "要写入的字符串值（支持多行 / JSON）";
    hint.textContent = "写入一个 String 类型的 Key；同名 Key 会被覆盖。";
  } else if (t === "hash") {
    $("#kFieldLabel").textContent = "字段（Field）";
    $("#kField").placeholder = "例如 name";
    valLabel.textContent = "值";
    val.placeholder = "字段对应的值";
    hint.textContent = "通过 HSET 创建 Hash；同名 Key 会写入 / 更新该字段。";
  } else if (t === "list") {
    valLabel.textContent = "元素值";
    val.placeholder = "将追加到列表尾部（RPUSH）";
    hint.textContent = "通过 RPUSH 创建 List。";
  } else if (t === "set") {
    valLabel.textContent = "成员（Member）";
    val.placeholder = "将加入 Set（SADD）";
    hint.textContent = "通过 SADD 创建 Set。";
  } else if (t === "zset") {
    valLabel.textContent = "成员（Member）";
    val.placeholder = "将加入 ZSet（ZADD）";
    hint.textContent = "通过 ZADD 创建 ZSet，并填写分值。";
  } else if (t === "stream") {
    valLabel.textContent = "消息内容";
    val.placeholder = "每行一个字段：field=value\n例如：\ntype=created\namount=399";
    hint.textContent = "通过 XADD 追加一条消息。";
  }
}

async function openKeyModal() {
  $("#kKey").value = "";
  $("#kVal").value = "";
  $("#kField").value = "";
  $("#kTTL").value = "";
  $("#kScore").value = "0";
  $("#kType").value = "string";
  syncKeyTypeFields();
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
  const t = $("#kType").value;
  const val = $("#kVal").value;
  const ttl = Number($("#kTTL").value) || 0;
  const base = { connId: state.current.id, db: state.db, key };
  try {
    if (t === "string") {
      await api("/api/redis/set", { ...base, value: val, ttl });
    } else {
      let op;
      if (t === "hash") {
        const f = $("#kField").value;
        if (!f) {
          toast("请填写字段名", true);
          return;
        }
        op = { op: "hset", field: f, value: val };
      } else if (t === "list") {
        op = { op: "rpush", value: val };
      } else if (t === "set") {
        if (!val) {
          toast("请填写成员", true);
          return;
        }
        op = { op: "sadd", member: val };
      } else if (t === "zset") {
        const s = $("#kScore").value;
        const sc = Number(s);
        if (!val) {
          toast("请填写成员", true);
          return;
        }
        if (s.trim() === "" || !Number.isFinite(sc)) {
          toast("请填写有效的分值", true);
          return;
        }
        op = { op: "zadd", member: val, score: sc };
      } else if (t === "stream") {
        const parsed = parseFieldLines(val);
        if (!parsed.ok) {
          toast(parsed.error, true);
          return;
        }
        op = { op: "xadd", fields: parsed.fields };
      }
      await api("/api/redis/edit", { ...base, ...op });
      if (ttl > 0) await api("/api/redis/edit", { ...base, op: "expire", ttl });
    }
    $("#keyModal").hidden = true;
    toast("已保存 Key " + key);
    await scan(true);
    await showKey(key);
  } catch (e) {
    toast(e.message, true);
  }
}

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
  const prevKey = state.detail ? state.detail.key : "";
  try {
    const r = await api("/api/redis/cmd", { connId: state.current.id, db: state.db, command });
    out.hidden = false;
    out.textContent = formatCmdResult(r.result);
    out.style.color = "";
    $("#cmdInput").select();
    setTimeout(async () => {
      await scan(true);
      if (prevKey && state.keys.some((k) => k.key === prevKey)) await showKey(prevKey);
    }, 300);
  } catch (e) {
    out.hidden = false;
    out.textContent = "错误：" + e.message;
    out.style.color = "var(--danger)";
  } finally {
    cmdBusy = false;
    $("#btnRunCmd").disabled = false;
  }
}

/* ---------- 主机信息 INFO / SLOWLOG ---------- */

function fmtUptime(sec) {
  sec = Number(sec) || 0;
  const d = Math.floor(sec / 86400);
  const h = Math.floor((sec % 86400) / 3600);
  const m = Math.floor((sec % 3600) / 60);
  if (d > 0) return `${d} 天 ${h} 小时`;
  if (h > 0) return `${h} 小时 ${m} 分`;
  return `${m} 分 ${sec % 60} 秒`;
}

function fmtSlowTime(ts) {
  const d = new Date((Number(ts) || 0) * 1000);
  if (Number.isNaN(d.getTime())) return "—";
  return d.toLocaleString("zh-CN", {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  });
}

function fmtMicros(us) {
  const v = Number(us) || 0;
  return v < 1000 ? `${v} µs` : `${(v / 1000).toFixed(2)} ms`;
}

async function openInfo() {
  if (!state.current) {
    toast("请先选择一个连接", true);
    return;
  }
  $("#infoSub").textContent = `${state.current.name} · db${state.db}`;
  $("#infoModal").hidden = false;
  await loadInfo();
}

async function loadInfo() {
  const box = $("#infoBody");
  box.innerHTML = `<div class="info-loading">正在读取 INFO…</div>`;
  try {
    const r = await api("/api/redis/info", { connId: state.current.id, db: state.db });
    state.info = r;
    const names = (r.sections || []).map((s) => s.name);
    if (!state.infoSection || !names.includes(state.infoSection)) {
      state.infoSection = names.includes("Server") ? "Server" : names[0] || "";
    }
    renderInfo();
  } catch (e) {
    box.innerHTML = `<div class="info-loading" style="color: var(--danger)">读取失败：${esc(e.message)}</div>`;
  }
}

function renderInfo() {
  const r = state.info || {};
  const s = r.summary || {};
  const cards = [
    ["版本", s.version || "—", s.mode ? `模式 ${s.mode}` : ""],
    ["角色", s.role || "—", s.connMode === "cluster" ? "集群连接" : s.connMode === "sentinel" ? "哨兵连接" : "单机连接"],
    ["运行时间", fmtUptime(s.uptimeSeconds), ""],
    ["连接数", s.connectedClients ?? "—", s.rejectedConnections ? `拒绝连接 ${s.rejectedConnections}` : ""],
    ["内存", s.usedMemoryHuman || "—", s.maxMemoryHuman ? `上限 ${s.maxMemoryHuman}` : "未设置上限"],
    [
      "Key 总数",
      s.keysTotal ?? "—",
      `命中率 ${(Number(s.hitRate || 0) * 100).toFixed(1)}%（${s.keyspaceHits ?? 0} / ${s.keyspaceMisses ?? 0}）`,
    ],
    ["OPS", s.opsPerSec ?? "—", s.maxMemoryPolicy ? `淘汰策略 ${s.maxMemoryPolicy}` : ""],
    [
      "持久化",
      s.aofEnabled ? "AOF 开启" : s.rdbLastStatus ? `RDB ${s.rdbLastStatus}` : "—",
      s.memFragmentation ? `碎片率 ${s.memFragmentation}` : "",
    ],
  ];
  const summaryHtml = `<div class="info-cards">${cards
    .map(
      ([k, v, sub]) =>
        `<div class="info-card"><span>${esc(k)}</span><b title="${esc(String(v))}">${esc(String(v))}</b>${
          sub ? `<em>${esc(sub)}</em>` : ""
        }</div>`,
    )
    .join("")}</div>`;

  const slow = r.slowlog || [];
  const slowHtml = `<div class="info-block">
    <div class="info-block-head"><b>慢查询日志</b><span>SLOWLOG GET 30${r.slowlogLen ? ` · 共 ${r.slowlogLen} 条` : ""}</span></div>
    ${
      r.slowlogError
        ? `<div class="hint-inline">当前服务不支持 SLOWLOG 或读取失败：${esc(r.slowlogError)}</div>`
        : slow.length
          ? `<div class="scroll small-scroll"><table class="kv slow-table"><thead><tr><th>时间</th><th>耗时</th><th>命令</th><th>客户端</th></tr></thead><tbody>${slow
              .map(
                (it) =>
                  `<tr><td class="mono-cell">${esc(fmtSlowTime(it.ts))}</td><td class="mono-cell">${esc(
                    fmtMicros(it.durationUs),
                  )}</td><td class="v">${esc((it.argv || []).join(" "))}</td><td class="mono-cell">${esc(
                    it.clientAddr || "—",
                  )}${it.clientName ? " · " + esc(it.clientName) : ""}</td></tr>`,
              )
              .join("")}</tbody></table></div>`
          : `<div class="hint-inline">暂无慢查询记录（可通过命令台 CONFIG SET slowlog-log-slower-than 10000 调整阈值）</div>`
    }
  </div>`;

  const sections = r.sections || [];
  const chips = `<div class="info-chips">${sections
    .map(
      (sec) =>
        `<button class="chip${sec.name === state.infoSection ? " active" : ""}" data-info-sec="${esc(
          sec.name,
        )}" type="button">${esc(sec.name)}</button>`,
    )
    .join("")}</div>`;
  const sec = sections.find((x) => x.name === state.infoSection);
  const secHtml = `<div class="info-block">
    <div class="info-block-head"><b>INFO 明细</b><span>${sections.length} 个分段</span></div>
    ${chips}
    ${
      sec
        ? `<div class="scroll small-scroll"><table class="kv info-table"><tbody>${
            (sec.items || [])
              .map(([k, v]) => `<tr><td class="k">${esc(k)}</td><td class="v">${esc(v)}</td></tr>`)
              .join("") || `<tr><td class="hint-inline">该分段暂无内容</td></tr>`
          }</tbody></table></div>`
        : `<div class="hint-inline">没有可显示的 INFO 分段</div>`
    }
  </div>`;
  $("#infoBody").innerHTML = summaryHtml + slowHtml + secHtml;
}

$("#infoBody").addEventListener("click", (e) => {
  const chip = e.target.closest("[data-info-sec]");
  if (!chip) return;
  state.infoSection = chip.dataset.infoSec;
  renderInfo();
});

/* ---------- 事件绑定 ---------- */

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
  const chk = e.target.closest(".key-chk");
  if (chk) {
    // 勾选状态统一交给 change 事件处理，这里只阻止触发行选中。
    e.stopPropagation();
    return;
  }
  const tr = e.target.closest(".key-row");
  if (!tr) return;
  showKey(tr.dataset.key);
});

$("#keysBody").addEventListener("change", (e) => {
  const chk = e.target.closest(".key-chk");
  if (!chk) return;
  if (chk.checked) state.checked.add(chk.dataset.key);
  else state.checked.delete(chk.dataset.key);
  state.batchDelArmed = false;
  updateCheckedUI();
});

$("#chkAll").addEventListener("change", () => {
  const on = $("#chkAll").checked;
  state.checked.clear();
  if (on) for (const k of state.keys) state.checked.add(k.key);
  state.batchDelArmed = false;
  renderKeys();
});

$("#btnNewConn").addEventListener("click", () => openConnModal(null));
$("#btnSaveConn").addEventListener("click", () => void saveConn());
$("#btnTestConn").addEventListener("click", () => void testConn());
$("#btnCancelConn").addEventListener("click", closeConnModal);
$("#btnCloseConn").addEventListener("click", closeConnModal);
$("#fMode").addEventListener("change", syncConnModeFields);

$("#btnScan").addEventListener("click", () => void scan(true));
$("#pattern").addEventListener("keydown", (e) => {
  if (e.key === "Enter") {
    e.preventDefault();
    void scan(true);
  }
});
$("#typeFilter").addEventListener("change", () => {
  if (state.current) void scan(true);
});
$("#dbSelect").addEventListener("change", () => {
  state.db = Number($("#dbSelect").value) || 0;
  state.selected = null;
  state.detail = null;
  detailSeq++;
  $("#detail").innerHTML = DETAIL_EMPTY;
  void scan(true);
});
$("#btnMore").addEventListener("click", () => void scan(false));
$("#btnRefresh").addEventListener("click", () => void scan(true));
$("#btnScanAll").addEventListener("click", () => void scanAll());
$("#btnExport").addEventListener("click", exportKeys);
$("#btnBatchDel").addEventListener("click", () => void onBatchDelete());
$("#btnWelcomeNew").addEventListener("click", () => openConnModal(null));

$("#btnNewKey").addEventListener("click", () => {
  if (!state.current) {
    toast("请先选择一个连接", true);
    return;
  }
  void openKeyModal();
});
$("#btnSaveKey").addEventListener("click", () => void saveKey());
$("#btnCancelKey").addEventListener("click", () => ($("#keyModal").hidden = true));
$("#btnCloseKey").addEventListener("click", () => ($("#keyModal").hidden = true));
$("#kType").addEventListener("change", syncKeyTypeFields);

$("#btnCmd").addEventListener("click", openCmdModal);
$("#btnCloseCmd").addEventListener("click", () => ($("#cmdModal").hidden = true));
$("#btnRunCmd").addEventListener("click", () => void runCmd());
$("#cmdInput").addEventListener("keydown", (e) => {
  if (e.key === "Enter") {
    e.preventDefault();
    void runCmd();
  }
});

$("#btnInfo").addEventListener("click", () => void openInfo());
$("#btnCloseInfo").addEventListener("click", () => ($("#infoModal").hidden = true));
$("#btnInfoRefresh").addEventListener("click", () => void loadInfo());

document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape") return;
  if (!$("#ttlModal").hidden) $("#ttlModal").hidden = true;
  else if (!$("#keyModal").hidden) $("#keyModal").hidden = true;
  else if (!$("#cmdModal").hidden) $("#cmdModal").hidden = true;
  else if (!$("#infoModal").hidden) $("#infoModal").hidden = true;
  else if (!$("#connModal").hidden) $("#connModal").hidden = true;
});

loadConns();
