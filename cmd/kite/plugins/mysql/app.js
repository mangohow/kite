const TOKEN = new URLSearchParams(location.hash.slice(1) || location.search.slice(1)).get("token") || "";
const $ = (sel) => document.querySelector(sel);
const esc = (s) =>
  String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

const ICON_EDIT =
  '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 20h4l10.5-10.5a2.1 2.1 0 0 0-3-3L5 17v3z"/><path d="M13.5 6.5l3 3"/></svg>';
const ICON_TRASH =
  '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 7h16M9 7V5h6v2M6.5 7l1 12.5h9L17.5 7M10 11v5M14 11v5"/></svg>';

const RESULT_EMPTY = `<div class="empty">
  <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">
    <rect x="3.5" y="5" width="17" height="14" rx="2.5" /><path d="M3.5 9.5h17M9 9.5V19" />
  </svg>
  <b>暂无查询结果</b><span>执行一条 SQL，或点击左侧的表名查看数据</span>
</div>`;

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

/* ---------- 查询历史（localStorage） ---------- */
function loadHistory() {
  try {
    const v = JSON.parse(localStorage.getItem(HISTORY_KEY) || "[]");
    return Array.isArray(v) ? v : [];
  } catch {
    return [];
  }
}

function saveHistory(list) {
  try {
    localStorage.setItem(HISTORY_KEY, JSON.stringify(list.slice(0, 30)));
  } catch {}
}

function addHistory(sql) {
  const list = loadHistory();
  if (list[0] && list[0].sql === sql) return; // 连续重复不记录
  list.unshift({ sql, db: state.activeDb || (state.current && state.current.database) || "", at: Date.now() });
  saveHistory(list);
}

function renderHistory() {
  const list = loadHistory();
  const el = $("#histList");
  if (!list.length) {
    el.innerHTML = `<div class="hist-empty">还没有查询历史，执行过的 SQL 会出现在这里</div>`;
    return;
  }
  el.innerHTML = list
    .map(
      (h, i) => `
    <div class="hist-item" data-hist="${i}">
      <div class="hist-meta">
        <span class="chip">${esc(h.db || "未选库")}</span>
        <time>${new Date(h.at).toLocaleString()}</time>
      </div>
      <pre class="hist-sql">${esc(h.sql)}</pre>
    </div>`,
    )
    .join("");
}

function openHistory() {
  renderHistory();
  $("#historyModal").hidden = false;
}

/* ---------- 首屏引导 ---------- */
function updateWelcome() {
  const show = state.conns.length === 0;
  $("#main").classList.toggle("is-welcome", show);
  $("#welcome").hidden = !show;
}

const state = {
  modelId: localStorage.getItem("kite.mysql.model") || "",
  conns: [],
  current: null,
  databases: [],
  activeDb: "",
  expanded: new Set(),
  tables: {}, // db -> [{name, comment, rows}]
  columns: {}, // "db.table" -> [{name, type, ...}]
};

let editingId = null;
let lastResult = null;
let sortCol = -1;
let sortDir = 1;
let filterText = "";

const HISTORY_KEY = "kite.mysql.history";

function setConnState(text, ok) {
  const el = $("#connState");
  el.textContent = text;
  el.classList.toggle("on", !!ok);
}

function renderConns() {
  const ul = $("#connList");
  ul.innerHTML =
    state.conns
      .map(
        (c) => `
    <li class="conn-item${state.current && state.current.id === c.id ? " active" : ""}" data-id="${esc(c.id)}"
        title="${esc(c.user + "@" + c.host + ":" + c.port + (c.database ? "/" + c.database : ""))}">
      <span class="dot"></span>
      <span class="name">${esc(c.name)}</span>
      <span class="conn-tools">
        <button class="icon-btn" data-edit="${esc(c.id)}" title="编辑">${ICON_EDIT}</button>
        <button class="icon-btn danger" data-del="${esc(c.id)}" title="删除">${ICON_TRASH}</button>
      </span>
    </li>`,
      )
      .join("") || `<li class="sub-empty" style="padding: 10px 8px">还没有连接，点右上角 ＋ 新建</li>`;
}

function renderTree() {
  const ul = $("#dbList");
  const count = $("#dbCount");
  count.textContent = state.databases.length ? String(state.databases.length) : "";
  if (!state.current) {
    ul.innerHTML = `<li class="sub-empty">先选择一个连接</li>`;
    return;
  }
  if (!state.databases.length) {
    ul.innerHTML = `<li class="sub-empty">没有数据库</li>`;
    return;
  }
  ul.innerHTML = "";
  for (const db of state.databases) {
    const li = document.createElement("li");
    const expanded = state.expanded.has(db);
    li.innerHTML = `<div class="node-row db-row"><span class="caret">${expanded ? "▾" : "▸"}</span><span class="node-name">${esc(db)}</span></div>`;
    li.querySelector(".db-row").addEventListener("click", () => toggleDb(db));
    if (expanded) {
      const sub = document.createElement("ul");
      sub.className = "tree-sub";
      const tables = state.tables[db];
      if (!tables) {
        sub.innerHTML = `<li class="sub-empty">加载中…</li>`;
      } else if (!tables.length) {
        sub.innerHTML = `<li class="sub-empty">没有表</li>`;
      } else {
        for (const t of tables) {
          const tli = document.createElement("li");
          tli.innerHTML = `<div class="node-row table-row" title="点击预览数据${t.comment ? " · " + esc(t.comment) : ""}"><span class="node-name">${esc(t.name)}</span><span class="rows">${t.rows ? t.rows : ""}</span><button class="struct-btn" type="button" title="查看建表语句与索引">结构</button></div>`;
          tli.querySelector(".table-row").addEventListener("click", (ev) => {
            if (ev.target.closest(".struct-btn")) return;
            pickTable(db, t.name);
          });
          tli.querySelector(".struct-btn").addEventListener("click", (ev) => {
            ev.stopPropagation();
            showDDL(db, t.name);
          });
          tli.querySelector(".table-row").addEventListener("dblclick", (ev) => {
            if (ev.target.closest(".struct-btn")) return;
            ev.stopPropagation();
            showDDL(db, t.name);
          });
          sub.appendChild(tli);
          const cols = state.columns[db + "." + t.name];
          if (cols) {
            const cl = document.createElement("ul");
            cl.className = "cols";
            for (const col of cols) {
              const cli = document.createElement("li");
              cli.innerHTML = `<span class="col-name">${esc(col.name)}</span><span class="col-type">${esc(col.type)}</span>`;
              cli.title = [col.type, col.comment, col.key, col.nullable === "NO" ? "NOT NULL" : ""].filter(Boolean).join(" · ");
              cl.appendChild(cli);
            }
            sub.appendChild(cl);
          }
        }
      }
      li.appendChild(sub);
    }
    ul.appendChild(li);
  }
}

async function loadConns() {
  try {
    const r = await api("/api/mysql/conns");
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
  state.databases = [];
  state.tables = {};
  state.columns = {};
  state.expanded = new Set();
  state.activeDb = c.database || "";
  state.selected = null;
  renderConns();
  renderTree();
  setConnState("连接中…", false);
  $("#editorTarget").textContent = "加载数据库…";
  try {
    const r = await api("/api/mysql/databases", { connId: c.id });
    state.databases = r.databases || [];
    setConnState(c.host + ":" + c.port, true);
    $("#editorTarget").textContent = "连接 " + c.name + (state.activeDb ? " · 默认库 " + state.activeDb : "");
    renderTree();
  } catch (e) {
    setConnState("连接失败", false);
    $("#editorTarget").textContent = "连接失败，请检查配置";
    toast(e.message, true);
  }
}

async function toggleDb(db) {
  state.activeDb = db;
  if (state.current) {
    $("#editorTarget").textContent = "连接 " + state.current.name + " · 当前库 " + db;
  }
  if (state.expanded.has(db)) {
    state.expanded.delete(db);
    renderTree();
    return;
  }
  state.expanded.add(db);
  renderTree();
  if (!state.tables[db]) {
    try {
      const r = await api("/api/mysql/tables", { connId: state.current.id, database: db });
      state.tables[db] = r.tables || [];
    } catch (e) {
      state.tables[db] = [];
      toast(e.message, true);
    }
    renderTree();
  }
}

async function pickTable(db, table) {
  state.activeDb = db;
  const key = db + "." + table;
  if (!state.columns[key]) {
    try {
      const r = await api("/api/mysql/columns", { connId: state.current.id, database: db, table });
      state.columns[key] = r.columns || [];
      renderTree();
    } catch (e) {
      toast(e.message, true);
    }
  }
  $("#sql").value = "SELECT * FROM `" + db + "`.`" + table + "` LIMIT 100;";
  if (state.current) {
    $("#editorTarget").textContent = "连接 " + state.current.name + " · 当前库 " + db;
  }
  await runSQL();
}

function formatCell(v) {
  if (v !== null && typeof v === "object") return JSON.stringify(v);
  return String(v);
}

function renderResult(r) {
  lastResult = r;
  sortCol = -1;
  sortDir = 1;
  filterText = "";
  const meta = $("#resultMeta");
  const body = $("#resultBody");
  const cols = r.columns || [];
  const rows = r.rows || [];
  if (cols.length) {
    meta.innerHTML =
      `<span class="chip ok">${rows.length} 行</span>` +
      (r.truncated ? `<span class="chip warn">已截断 · 显示前 500 行</span>` : "") +
      `<span class="chip">${r.durationMs} ms</span><span class="spacer"></span>` +
      `<input class="result-filter" id="resultFilter" placeholder="筛选结果…" spellcheck="false" />` +
      `<button class="btn ghost small" data-export="1">导出 CSV</button>`;
    renderTable();
    const f = $("#resultFilter");
    f.addEventListener("input", () => {
      filterText = f.value.trim();
      renderTable();
    });
  } else {
    meta.innerHTML = `<span class="chip ok">执行成功</span><span class="chip">${r.durationMs} ms</span>`;
    body.innerHTML =
      `<div class="ok-line">影响 ${r.rowsAffected} 行` +
      (r.lastInsertId ? ` · 最后插入 ID ${r.lastInsertId}` : "") +
      `</div>`;
  }
}

// renderTable 按当前排序 / 筛选条件重绘结果表（纯前端，不动 meta 区）。
function renderTable() {
  if (!lastResult || !(lastResult.columns || []).length) return;
  const body = $("#resultBody");
  const cols = lastResult.columns;
  let rows = (lastResult.rows || []).map((row, i) => ({ row, i }));

  if (filterText) {
    const f = filterText.toLowerCase();
    rows = rows.filter(({ row }) =>
      row.some((v) => v !== null && formatCell(v).toLowerCase().includes(f)),
    );
  }
  if (sortCol >= 0) {
    rows.sort((a, b) => {
      const x = a.row[sortCol];
      const y = b.row[sortCol];
      if (x === null && y === null) return 0;
      if (x === null) return 1;
      if (y === null) return -1;
      const nx = Number(x);
      const ny = Number(y);
      const bothNum = !Number.isNaN(nx) && !Number.isNaN(ny) && String(x).trim() !== "" && String(y).trim() !== "";
      const cmp = bothNum ? nx - ny : String(x).localeCompare(String(y), "zh-Hans-CN");
      return cmp * sortDir;
    });
  }

  const head =
    "<tr><th class='rownum'>#</th>" +
    cols
      .map((c, i) => {
        const arrow = i === sortCol ? (sortDir > 0 ? " ▲" : " ▼") : "";
        return `<th class="sortable${i === sortCol ? " sorted" : ""}" data-sort="${i}" title="点击排序">${esc(c)}${arrow}</th>`;
      })
      .join("") +
    "</tr>";
  const bodyRows = rows
    .map(
      ({ row, i }, idx) =>
        `<tr><td class="rownum">${idx + 1}</td>` +
        row
          .map((v, ci) =>
            v === null
              ? `<td class="null">NULL</td>`
              : `<td class="cell" data-r="${i}" data-c="${ci}" title="点击复制">${esc(formatCell(v))}</td>`,
          )
          .join("") +
        `</tr>`,
    )
    .join("");
  body.innerHTML = rows.length
    ? `<table class="grid"><thead>${head}</thead><tbody>${bodyRows}</tbody></table>`
    : `<div class="empty"><b>没有匹配的行</b><span>换一个筛选关键词试试</span></div>`;
}

function csvEscape(v) {
  const s = v === null || v === undefined ? "" : typeof v === "object" ? JSON.stringify(v) : String(v);
  return /[",\n\r]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s;
}

function exportCSV() {
  if (!lastResult || !lastResult.columns || !lastResult.columns.length) return;
  const lines = [lastResult.columns.map(csvEscape).join(",")];
  for (const row of lastResult.rows || []) lines.push(row.map(csvEscape).join(","));
  const blob = new Blob(["\ufeff" + lines.join("\r\n")], { type: "text/csv;charset=utf-8" });
  const a = document.createElement("a");
  const ts = new Date().toISOString().replace(/[-:T]/g, "").slice(0, 14);
  a.href = URL.createObjectURL(blob);
  a.download = `kite-query-${ts}.csv`;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  toast("已导出 CSV");
}

let running = false;
async function runSQL() {
  if (running) return;
  const ta = $("#sql");
  const selectedText = ta.value.slice(ta.selectionStart, ta.selectionEnd).trim();
  const sqlText = (selectedText || ta.value).trim();
  if (!sqlText) return;
  if (!state.current) {
    toast("请先在左侧选择一个连接", true);
    return;
  }
  running = true;
  const btn = $("#btnRun");
  btn.disabled = true;
  $("#resultMeta").innerHTML = `<span class="chip">执行中…</span>`;
  $("#resultBody").innerHTML = "";
  try {
    const r = await api("/api/mysql/query", {
      connId: state.current.id,
      database: state.activeDb || state.current.database || "",
      sql: sqlText,
    });
    renderResult(r);
    addHistory(sqlText);
  } catch (e) {
    $("#resultMeta").innerHTML = `<span class="chip err">执行失败</span>`;
    $("#resultBody").innerHTML = `<div class="sql-error">${esc(e.message)}</div>`;
  } finally {
    running = false;
    btn.disabled = false;
  }
}

async function generateSQL() {
  const prompt = $("#nl").value.trim();
  if (!prompt) {
    toast("先描述你想查什么", true);
    return;
  }
  if (!state.current) {
    toast("请先在左侧选择一个连接", true);
    return;
  }
  if (!state.activeDb) {
    toast("请先在左侧点开一个数据库，选中当前库", true);
    return;
  }
  const btn = $("#btnGen");
  btn.disabled = true;
  const old = btn.textContent;
  btn.textContent = "生成中…";
  try {
    const r = await api("/api/mysql/generate", {
      connId: state.current.id,
      database: state.activeDb,
      prompt,
      model: state.modelId || "",
    });
    $("#sql").value = r.sql || "";
    $("#sql").focus();
    toast("已用 " + r.model + " 生成 SQL，检查后点击执行");
  } catch (e) {
    toast(e.message, true);
  } finally {
    btn.disabled = false;
    btn.textContent = old;
  }
}

function openConnModal(c) {
  editingId = c ? c.id : null;
  $("#connModalTitle").textContent = c ? "编辑连接" : "新建连接";
  $("#fName").value = c ? c.name : "";
  $("#fHost").value = c ? c.host : "127.0.0.1";
  $("#fPort").value = c ? c.port : 3306;
  $("#fUser").value = c ? c.user : "root";
  $("#fPass").value = "";
  $("#fPass").placeholder = c && c.hasPassword ? "已保存（留空表示不修改）" : "留空表示无密码";
  $("#fDb").value = c ? c.database : "";
  $("#fTls").value = c ? c.tls || "" : "";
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
    port: Number($("#fPort").value) || 3306,
    user: $("#fUser").value.trim(),
    password: $("#fPass").value,
    database: $("#fDb").value.trim(),
    tls: $("#fTls").value,
  };
  if (!payload.name) {
    toast("请填写连接名称", true);
    return;
  }
  try {
    const r = await api("/api/mysql/conns", payload);
    closeConnModal();
    const wasEditing = !!editingId;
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
    port: Number($("#fPort").value) || 3306,
    user: $("#fUser").value.trim(),
    password: $("#fPass").value,
    database: $("#fDb").value.trim(),
    tls: $("#fTls").value,
  };
  try {
    await api("/api/mysql/test", payload);
    toast("连接成功");
  } catch (e) {
    toast(e.message, true);
  }
}

async function removeConn(id) {
  if (!confirm("删除这个连接？")) return;
  try {
    await api("/api/mysql/conns?id=" + encodeURIComponent(id), undefined, "DELETE");
    if (state.current && state.current.id === id) {
      state.current = null;
      state.databases = [];
      state.tables = {};
      state.expanded = new Set();
      state.activeDb = "";
      setConnState("未连接", false);
      $("#editorTarget").textContent = "选择连接后执行 SQL";
      renderTree();
      $("#resultBody").innerHTML = RESULT_EMPTY;
      $("#resultMeta").innerHTML = `<span class="muted">查询结果</span>`;
    }
    await loadConns();
    toast("已删除连接");
  } catch (e) {
    toast(e.message, true);
  }
}

async function openModelModal() {
  const list = $("#modelList");
  const empty = $("#modelEmpty");
  const saveBtn = $("#btnSaveModel");
  list.innerHTML = `<div class="hint">正在读取模型列表…</div>`;
  empty.hidden = true;
  saveBtn.disabled = true;
  $("#modelModal").hidden = false;
  try {
    const r = await api("/api/llm/models");
    const models = r.models || [];
    const def = models.find((m) => m.default);
    if (!models.length) {
      list.innerHTML = "";
      empty.hidden = false;
      return;
    }
    const sel = state.modelId || "";
    const opt = (value, title, sub, checked) => `
      <label class="model-opt${checked ? " active" : ""}">
        <input type="radio" name="pickModel" value="${esc(value)}" ${checked ? "checked" : ""} />
        <span class="model-opt-main"><b>${esc(title)}</b><span>${esc(sub)}</span></span>
        ${value === "" ? `<span class="tag mini">默认</span>` : optBadge(r.defaultId, value)}
      </label>`;
    const existed = models.some((m) => m.id === sel);
    list.innerHTML =
      opt("", "跟随默认", def ? `${def.name} · ${def.model}` : "使用宿主设置的默认模型", !existed) +
      models
        .map((m) => opt(m.id, m.name, m.model, existed && sel === m.id))
        .join("");
    saveBtn.disabled = false;
  } catch (e) {
    list.innerHTML = `<div class="hint">${esc(e.message)}</div>`;
  }
}

function optBadge(defaultId, id) {
  return defaultId === id ? `<span class="tag mini">默认</span>` : "";
}

$("#modelList").addEventListener("change", (e) => {
  if (!e.target.matches('input[name="pickModel"]')) return;
  for (const el of $("#modelList").querySelectorAll(".model-opt")) el.classList.remove("active");
  const row = e.target.closest(".model-opt");
  if (row) row.classList.add("active");
});

function saveModel() {
  const picked = $("#modelList").querySelector('input[name="pickModel"]:checked');
  const val = picked ? picked.value : "";
  state.modelId = val;
  if (val) localStorage.setItem("kite.mysql.model", val);
  else localStorage.removeItem("kite.mysql.model");
  $("#modelModal").hidden = true;
  toast(val ? "已切换生成 SQL 使用的模型" : "已改为跟随默认模型");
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

$("#btnNewConn").addEventListener("click", () => openConnModal(null));
$("#btnSaveConn").addEventListener("click", saveConn);
$("#btnTestConn").addEventListener("click", testConn);
$("#btnCancelConn").addEventListener("click", closeConnModal);
$("#btnCloseConn").addEventListener("click", closeConnModal);
$("#btnRun").addEventListener("click", runSQL);
$("#btnGen").addEventListener("click", generateSQL);
$("#btnModel").addEventListener("click", openModelModal);
$("#btnSaveModel").addEventListener("click", saveModel);
$("#btnCancelModel").addEventListener("click", () => ($("#modelModal").hidden = true));
$("#btnCloseModel").addEventListener("click", () => ($("#modelModal").hidden = true));

$("#sql").addEventListener("keydown", (e) => {
  if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
    e.preventDefault();
    runSQL();
  }
});
async function showDDL(db, table) {
  try {
    const r = await api("/api/mysql/ddl", { connId: state.current.id, database: db, table });
    $("#ddlTitle").textContent = db + "." + table + " · 建表语句";
    $("#ddlBody").textContent = r.ddl || "(空)";
    $("#ddlModal").hidden = false;
  } catch (e) {
    toast(e.message, true);
  }
}

$("#btnHistory").addEventListener("click", openHistory);
$("#btnCloseHist").addEventListener("click", () => ($("#historyModal").hidden = true));
$("#btnClearHist").addEventListener("click", () => {
  if (!confirm("清空全部查询历史？")) return;
  saveHistory([]);
  renderHistory();
});
$("#histList").addEventListener("click", (e) => {
  const item = e.target.closest("[data-hist]");
  if (!item) return;
  const h = loadHistory()[Number(item.dataset.hist)];
  if (!h) return;
  $("#sql").value = h.sql;
  $("#historyModal").hidden = true;
  $("#sql").focus();
});
$("#btnWelcomeNew").addEventListener("click", () => openConnModal(null));
$("#btnWelcomeModel").addEventListener("click", openModelModal);
$("#resultMeta").addEventListener("click", (e) => {
  if (e.target.closest("[data-export]")) exportCSV();
});
$("#resultBody").addEventListener("click", (e) => {
  const th = e.target.closest("th[data-sort]");
  if (th) {
    const i = Number(th.dataset.sort);
    if (sortCol === i) {
      sortDir = -sortDir;
    } else {
      sortCol = i;
      sortDir = 1;
    }
    renderTable();
    return;
  }
  const td = e.target.closest("td.cell");
  if (td && lastResult) {
    const v = lastResult.rows[Number(td.dataset.r)][Number(td.dataset.c)];
    navigator.clipboard
      .writeText(v === null || v === undefined ? "" : String(v))
      .then(() => toast("已复制单元格"))
      .catch(() => toast("复制失败", true));
  }
});
$("#btnCloseDDL").addEventListener("click", () => ($("#ddlModal").hidden = true));
$("#btnCopyDDL").addEventListener("click", () => {
  navigator.clipboard
    .writeText($("#ddlBody").textContent || "")
    .then(() => toast("已复制建表语句"))
    .catch(() => toast("复制失败", true));
});
document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape") return;
  for (const sel of ["#connModal", "#modelModal", "#historyModal", "#ddlModal"]) {
    const m = document.querySelector(sel);
    if (m && !m.hidden) {
      m.hidden = true;
      return;
    }
  }
});

$("#nl").addEventListener("keydown", (e) => {
  if (e.key === "Enter") {
    e.preventDefault();
    generateSQL();
  }
});

loadConns();
