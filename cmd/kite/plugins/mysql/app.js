const TOKEN = new URLSearchParams(location.hash.slice(1) || location.search.slice(1)).get("token") || "";
const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));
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

function copyText(text, okMsg) {
  navigator.clipboard
    .writeText(text)
    .then(() => toast(okMsg || "已复制"))
    .catch(() => toast("复制失败", true));
}

function downloadFile(filename, content, mime) {
  const blob = new Blob([content], { type: mime || "text/plain;charset=utf-8" });
  const a = document.createElement("a");
  a.href = URL.createObjectURL(blob);
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
}

function tsStamp() {
  return new Date().toISOString().replace(/[-:T]/g, "").slice(0, 14);
}

/* ---------- 通用确认 / 输入对话框 ---------- */
let confirmResolve = null;
function askConfirm({ title = "确认", message = "", okLabel = "确定", danger = false }) {
  return new Promise((resolve) => {
    $("#confirmTitle").textContent = title;
    $("#confirmMsg").innerHTML = message;
    const ok = $("#btnConfirmOk");
    ok.textContent = okLabel;
    ok.classList.toggle("danger-solid", !!danger);
    ok.classList.toggle("primary", !danger);
    $("#confirmModal").hidden = false;
    confirmResolve = (v) => {
      $("#confirmModal").hidden = true;
      confirmResolve = null;
      resolve(v);
    };
  });
}
$("#btnConfirmOk").addEventListener("click", () => confirmResolve && confirmResolve(true));
$("#btnConfirmCancel").addEventListener("click", () => confirmResolve && confirmResolve(false));

let promptResolve = null;
function askPrompt({ title = "输入", label = "名称", value = "", placeholder = "", hint = "", okLabel = "确定" }) {
  return new Promise((resolve) => {
    $("#promptTitle").textContent = title;
    $("#promptLabel").textContent = label;
    $("#promptHint").textContent = hint || "";
    $("#promptHint").hidden = !hint;
    const inp = $("#promptInput");
    inp.value = value;
    inp.placeholder = placeholder;
    $("#btnPromptOk").textContent = okLabel;
    $("#promptModal").hidden = false;
    setTimeout(() => {
      inp.focus();
      inp.select();
    }, 30);
    promptResolve = (v) => {
      $("#promptModal").hidden = true;
      promptResolve = null;
      resolve(v);
    };
  });
}
$("#btnPromptOk").addEventListener("click", () => promptResolve && promptResolve($("#promptInput").value.trim()));
$("#btnPromptCancel").addEventListener("click", () => promptResolve && promptResolve(null));
$("#promptInput").addEventListener("keydown", (e) => {
  if (e.key === "Enter") {
    e.preventDefault();
    promptResolve && promptResolve($("#promptInput").value.trim());
  }
});

/* ---------- 右键 / 下拉菜单 ---------- */
const ctxMenuEl = $("#ctxMenu");
function showMenu(x, y, items) {
  ctxMenuEl._items = items;
  ctxMenuEl.innerHTML = items
    .map((it, i) =>
      it.sep
        ? `<li class="sep"></li>`
        : `<li class="${it.danger ? "danger" : ""}${it.disabled ? " disabled" : ""}" data-mi="${i}"><span class="mk">${it.icon || ""}</span><span>${esc(it.label)}</span></li>`,
    )
    .join("");
  ctxMenuEl.hidden = false;
  const r = ctxMenuEl.getBoundingClientRect();
  ctxMenuEl.style.left = Math.max(4, Math.min(x, innerWidth - r.width - 6)) + "px";
  ctxMenuEl.style.top = Math.max(4, Math.min(y, innerHeight - r.height - 6)) + "px";
}
function hideMenu() {
  ctxMenuEl.hidden = true;
  ctxMenuEl._items = null;
}
ctxMenuEl.addEventListener("click", (e) => {
  const li = e.target.closest("li[data-mi]");
  if (!li) return;
  const it = (ctxMenuEl._items || [])[Number(li.dataset.mi)];
  hideMenu();
  if (it && it.run) it.run();
});
document.addEventListener(
  "mousedown",
  (e) => {
    if (!ctxMenuEl.hidden && !ctxMenuEl.contains(e.target)) hideMenu();
  },
  true,
);
window.addEventListener("resize", hideMenu);
document.addEventListener("scroll", () => { if (!ctxMenuEl.hidden) hideMenu(); }, true);

/* ---------- 常量：SQL 关键字 / 函数 / 类型 ---------- */
const SQL_KEYWORDS = new Set(
  `SELECT FROM WHERE GROUP BY HAVING ORDER LIMIT OFFSET UNION ALL DISTINCT INSERT INTO VALUES UPDATE SET DELETE REPLACE CREATE TABLE VIEW INDEX UNIQUE DATABASE DATABASES SCHEMA IF NOT EXISTS DROP ALTER ADD COLUMN MODIFY CHANGE RENAME TRUNCATE PRIMARY KEY FOREIGN REFERENCES CONSTRAINT DEFAULT NULL AUTO_INCREMENT COMMENT ENGINE CHARSET CHARACTER COLLATE JOIN INNER LEFT RIGHT OUTER CROSS ON USING AS AND OR NOT IN IS LIKE BETWEEN EXISTS CASE WHEN THEN ELSE END ASC DESC WITH RECURSIVE SHOW DESCRIBE DESC EXPLAIN USE GRANT REVOKE PROCEDURE FUNCTION TRIGGER EVENT BEGIN DECLARE DELIMITER CALL RETURNS DETERMINISTIC CURRENT_TIMESTAMP CURRENT_DATE CURRENT_TIME INTERVAL TRUE FALSE UNSIGNED ZEROFILL SIGNED INT INTEGER TINYINT SMALLINT MEDIUMINT BIGINT DECIMAL DECIMAL_FLOAT FLOAT DOUBLE REAL BIT BOOLEAN BOOL DATE DATETIME TIMESTAMP TIME YEAR CHAR VARCHAR BINARY VARBINARY TINYBLOB BLOB MEDIUMBLOB LONGBLOB TINYTEXT TEXT MEDIUMTEXT LONGTEXT ENUM JSON GEOMETRY SET DELAYED LOW_PRIORITY HIGH_PRIORITY IGNORE DUPLICATE SQL_CALC_FOUND_ROWS STRAIGHT_JOIN NATURAL OUTER APPLY OVER PARTITION WINDOW LOCK UNLOCK START TRANSACTION COMMIT ROLLBACK SAVEPOINT`.split(
    /\s+/,
  ),
);
const SQL_FUNCTIONS = new Set(
  `COUNT SUM AVG MIN MAX GROUP_CONCAT CONCAT CONCAT_WS COALESCE IFNULL NULLIF IF CASE CAST CONVERT NOW CURDATE CURTIME DATE_FORMAT DATE_ADD DATE_SUB DATEDIFF TIMESTAMPDIFF UNIX_TIMESTAMP FROM_UNIXTIME YEAR MONTH DAY HOUR MINUTE SECOND DATE ABS ROUND CEIL FLOOR MOD RAND POW SQRT LENGTH CHAR_LENGTH SUBSTRING SUBSTR LEFT RIGHT TRIM LTRIM RTRIM UPPER LOWER REPLACE INSTR LOCATE FIND_IN_SET JSON_EXTRACT JSON_OBJECT JSON_ARRAY JSON_TABLE ROW_NUMBER RANK DENSE_RANK LAG LEAD FIRST_VALUE LAST_VALUE NTILE MD5 SHA1 SHA2 UUID LAST_INSERT_ID FOUND_ROWS DATABASE USER VERSION CONNECTION_ID EXISTS VALUES`.split(
    /\s+/,
  ),
);
const COLUMN_TYPES = [
  "INT", "BIGINT", "SMALLINT", "TINYINT", "TINYINT(1)", "INT UNSIGNED", "BIGINT UNSIGNED",
  "VARCHAR(32)", "VARCHAR(64)", "VARCHAR(128)", "VARCHAR(255)", "CHAR(36)", "TEXT", "MEDIUMTEXT", "LONGTEXT",
  "DECIMAL(10,2)", "DECIMAL(16,4)", "DOUBLE", "FLOAT", "DATETIME", "TIMESTAMP", "DATE", "TIME", "JSON", "BLOB", "LONGBLOB",
];

/* ---------- 全局状态 ---------- */
const state = {
  modelId: localStorage.getItem("kite.mysql.model") || "",
  conns: [],
  current: null,
  databases: [],
  activeDb: "",
  expanded: new Set(),
  tables: {}, // db -> [table objects]
  routines: {}, // db -> [{name,type}]
  triggers: {}, // db -> [{name,table,event,timing}]
  events: {}, // db -> [{name,status}]
  columns: {}, // "db.table" -> [cols]
  expandedTables: new Set(),
  activeTable: null, // {db, table, type}
  search: "",
  readOnly: localStorage.getItem("kite.mysql.readonly") === "1",
  timeoutMs: Number(localStorage.getItem("kite.mysql.timeout") || 0) || 60000,
  running: false,
  querySeq: 0,
  currentQueryId: "",
  tabs: [],
  activeTabId: "",
};

let editingId = null;
let lastResults = [];
let resultIndex = 0;
let sortCol = -1;
let sortDir = 1;
let filterText = "";
let selectedRow = -1;
let lastRun = null; // {sql, database, maxRows}
let currentEditable = null; // {db, table, columns, pkCols, pkNames}
let lastError = null; // {sql, error}
let viewPreserve = null;

/* ---------- 查询标签 ---------- */
let tabSeq = 0;
function newTabId() {
  return "t" + Date.now().toString(36) + (++tabSeq);
}
function activeTab() {
  return state.tabs.find((t) => t.id === state.activeTabId) || null;
}
function persistTabs() {
  try {
    localStorage.setItem(
      "kite.mysql.tabs",
      JSON.stringify({ tabs: state.tabs.slice(0, 12), activeId: state.activeTabId }),
    );
  } catch {}
}
function loadStoredTabs() {
  try {
    const raw = JSON.parse(localStorage.getItem("kite.mysql.tabs") || "null");
    if (raw && Array.isArray(raw.tabs) && raw.tabs.length) {
      const tabs = raw.tabs
        .filter((t) => t && typeof t.sql === "string")
        .slice(0, 12)
        .map((t, i) => ({
          id: String(t.id || "t" + i),
          title: String(t.title || "查询 " + (i + 1)),
          sql: t.sql,
          tableKey: t.tableKey || "",
        }));
      if (tabs.length) {
        state.tabs = tabs;
        state.activeTabId = tabs.some((t) => t.id === raw.activeId) ? raw.activeId : tabs[0].id;
        return;
      }
    }
  } catch {}
  const t = { id: newTabId(), title: "查询 1", sql: "", tableKey: "" };
  state.tabs = [t];
  state.activeTabId = t.id;
}
function renderTabs() {
  const el = $("#queryTabs");
  el.innerHTML =
    state.tabs
      .map(
        (t) => `<div class="qtab${t.id === state.activeTabId ? " active" : ""}" data-tab="${esc(t.id)}" title="双击重命名">
          <span class="qtitle">${esc(t.title)}</span>
          ${state.tabs.length > 1 ? `<button class="qclose" data-close-tab="${esc(t.id)}" title="关闭标签">×</button>` : ""}
        </div>`,
      )
      .join("") + `<button class="qtab-add" id="btnAddTab" title="新建查询标签">＋</button>`;
  persistTabs();
}
function syncTabFromEditor() {
  const t = activeTab();
  if (t) t.sql = $("#sql").value;
}
function setEditorSQL(sql, opts = {}) {
  const ta = $("#sql");
  ta.value = sql;
  syncTabFromEditor();
  if (opts.resetScroll !== false) ta.scrollTop = 0;
  updateEditor();
  if (opts.focus) ta.focus();
  persistTabs();
}
function switchTab(id) {
  if (id === state.activeTabId) return;
  syncTabFromEditor();
  state.activeTabId = id;
  const t = activeTab();
  $("#sql").value = t ? t.sql : "";
  $("#sql").scrollTop = 0;
  updateEditor();
  renderTabs();
}
function addTab(sql = "", title) {
  syncTabFromEditor();
  const t = { id: newTabId(), title: title || "查询 " + (state.tabs.length + 1), sql, tableKey: "" };
  state.tabs.push(t);
  state.activeTabId = t.id;
  $("#sql").value = t.sql;
  updateEditor();
  renderTabs();
  $("#sql").focus();
  return t;
}
function closeTab(id) {
  if (state.tabs.length <= 1) return;
  const idx = state.tabs.findIndex((t) => t.id === id);
  if (idx < 0) return;
  const wasActive = state.activeTabId === id;
  state.tabs.splice(idx, 1);
  if (wasActive) {
    const next = state.tabs[Math.min(idx, state.tabs.length - 1)];
    state.activeTabId = next.id;
    $("#sql").value = next.sql;
    updateEditor();
  }
  renderTabs();
}
$("#queryTabs").addEventListener("click", (e) => {
  const close = e.target.closest("[data-close-tab]");
  if (close) {
    e.stopPropagation();
    closeTab(close.dataset.closeTab);
    return;
  }
  if (e.target.closest("#btnAddTab")) {
    addTab("", "查询 " + (state.tabs.length + 1));
    return;
  }
  const tab = e.target.closest(".qtab");
  if (tab) switchTab(tab.dataset.tab);
});
$("#queryTabs").addEventListener("dblclick", async (e) => {
  const tabEl = e.target.closest(".qtab");
  if (!tabEl) return;
  const t = state.tabs.find((x) => x.id === tabEl.dataset.tab);
  if (!t) return;
  const name = await askPrompt({ title: "重命名标签", label: "标签名称", value: t.title, okLabel: "重命名" });
  if (name) {
    t.title = name.slice(0, 30);
    renderTabs();
  }
});

/* ---------- SQL 编辑器：高亮 / 行号 / 补全 / 格式化 / 快捷键 ---------- */
const sqlTA = $("#sql");
const sqlHL = $("#sqlHL");
const sqlGutter = $("#sqlGutter");
const acEl = $("#autocomplete");
let editorMetrics = { charW: 7.8, lineH: 21.45 };

function measureEditorMetrics() {
  const span = document.createElement("span");
  span.style.cssText =
    "position:absolute;left:-9999px;top:0;visibility:hidden;white-space:pre;font:13px/1.65 ui-monospace,'Cascadia Code','JetBrains Mono',Consolas,'Courier New',monospace;";
  span.textContent = "MMMMMMMMMM";
  document.body.appendChild(span);
  const w = span.getBoundingClientRect().width / 10;
  span.remove();
  editorMetrics = { charW: w || 7.8, lineH: 13 * 1.65 };
}

function highlightSQL(sql) {
  let out = "";
  let i = 0;
  const n = sql.length;
  const isWord = (ch) => /[A-Za-z0-9_$]/.test(ch);
  while (i < n) {
    const c = sql[i];
    const two = sql.slice(i, i + 2);
    if (c === "-" && sql[i + 1] === "-" && (i + 2 >= n || /[\s]/.test(sql[i + 2] || ""))) {
      let j = i;
      while (j < n && sql[j] !== "\n") j++;
      out += `<span class="tok-comment">${esc(sql.slice(i, j))}</span>`;
      i = j;
      continue;
    }
    if (c === "#") {
      let j = i;
      while (j < n && sql[j] !== "\n") j++;
      out += `<span class="tok-comment">${esc(sql.slice(i, j))}</span>`;
      i = j;
      continue;
    }
    if (two === "/*") {
      const end = sql.indexOf("*/", i + 2);
      const j = end < 0 ? n : end + 2;
      out += `<span class="tok-comment">${esc(sql.slice(i, j))}</span>`;
      i = j;
      continue;
    }
    if (c === "'" || c === '"') {
      let j = i + 1;
      while (j < n) {
        if (sql[j] === "\\") {
          j += 2;
          continue;
        }
        if (sql[j] === c) {
          if (sql[j + 1] === c) {
            j += 2;
            continue;
          }
          j++;
          break;
        }
        j++;
      }
      out += `<span class="tok-str">${esc(sql.slice(i, j))}</span>`;
      i = Math.min(j, n);
      continue;
    }
    if (c === "`") {
      let j = i + 1;
      while (j < n) {
        if (sql[j] === "`") {
          if (sql[j + 1] === "`") {
            j += 2;
            continue;
          }
          j++;
          break;
        }
        j++;
      }
      out += `<span class="tok-ident">${esc(sql.slice(i, j))}</span>`;
      i = Math.min(j, n);
      continue;
    }
    if (/[0-9]/.test(c) && (i === 0 || !isWord(sql[i - 1]))) {
      let j = i;
      while (j < n && /[0-9a-fA-FxX.]/.test(sql[j])) j++;
      out += `<span class="tok-num">${esc(sql.slice(i, j))}</span>`;
      i = j;
      continue;
    }
    if (/[A-Za-z_$\u0080-\uffff]/.test(c)) {
      let j = i;
      while (j < n && /[A-Za-z0-9_$\u0080-\uffff]/.test(sql[j])) j++;
      const word = sql.slice(i, j);
      const up = word.toUpperCase();
      let k = j;
      while (k < n && /\s/.test(sql[k])) k++;
      if (SQL_KEYWORDS.has(up)) out += `<span class="tok-kw">${esc(word)}</span>`;
      else if (SQL_FUNCTIONS.has(up) || sql[k] === "(") out += `<span class="tok-fn">${esc(word)}</span>`;
      else out += esc(word);
      i = j;
      continue;
    }
    // 普通字符成段输出，减少 span 数量
    let j = i;
    while (
      j < n &&
      !/['"`#]/.test(sql[j]) &&
      !(sql[j] === "-" && sql[j + 1] === "-") &&
      !(sql[j] === "/" && sql[j + 1] === "*") &&
      !/[A-Za-z_0-9$\u0080-\uffff]/.test(sql[j])
    )
      j++;
    if (j === i) j++;
    out += esc(sql.slice(i, j));
    i = j;
  }
  return out;
}

function currentLineIndex() {
  const before = sqlTA.value.slice(0, sqlTA.selectionStart);
  return before.split("\n").length - 1;
}
function updateGutter() {
  const count = sqlTA.value.split("\n").length;
  const cur = currentLineIndex();
  if (sqlGutter.childElementCount !== count) {
    let html = "";
    for (let i = 0; i < count; i++) html += `<div${i === cur ? ' class="cur"' : ""}>${i + 1}</div>`;
    sqlGutter.innerHTML = html;
  } else {
    $$("div", sqlGutter).forEach((d, i) => d.classList.toggle("cur", i === cur));
  }
}
function syncEditorScroll() {
  sqlHL.scrollTop = sqlTA.scrollTop;
  sqlHL.scrollLeft = sqlTA.scrollLeft;
  sqlGutter.scrollTop = sqlTA.scrollTop;
}
function updateEditor() {
  const val = sqlTA.value;
  sqlHL.innerHTML = highlightSQL(val) + "\n";
  updateGutter();
  syncEditorScroll();
}

/* ----- 补全 ----- */
let acItems = [];
let acIndex = 0;
let acWordStart = 0;
let acWord = "";

function completionCandidates() {
  const list = [];
  const seen = new Set();
  const add = (label, kind, sub = "") => {
    if (!label) return;
    const key = kind + "|" + label.toLowerCase();
    if (seen.has(key)) return;
    seen.add(key);
    list.push({ label, kind, sub });
  };
  const db = state.activeDb;
  if (db) {
    for (const t of state.tables[db] || []) add(t.name, "table", t.type === "view" ? "视图" : "表");
    for (const [key, cols] of Object.entries(state.columns)) {
      const dot = key.indexOf(".");
      if (dot < 0 || key.slice(0, dot) !== db) continue;
      const tbl = key.slice(dot + 1);
      for (const c of cols) add(c.name, "column", tbl);
    }
  }
  for (const k of SQL_KEYWORDS) add(k, "kw");
  for (const f of SQL_FUNCTIONS) add(f, "fn");
  return list;
}

function wordBeforeCaret() {
  const start = sqlTA.selectionStart;
  let i = start;
  while (i > 0 && /[A-Za-z0-9_$]/.test(sqlTA.value[i - 1])) i--;
  return { word: sqlTA.value.slice(i, start), start: i, end: start };
}

function showAutocomplete(force) {
  const { word, start, end } = wordBeforeCaret();
  if (!force && !word) {
    hideAutocomplete();
    return;
  }
  const w = word.toLowerCase();
  let items = completionCandidates();
  if (w) {
    items = items.filter((it) => it.label.toLowerCase().startsWith(w));
    items.sort((a, b) => {
      const prio = { table: 0, column: 1, kw: 2, fn: 3 };
      const d = prio[a.kind] - prio[b.kind];
      if (d !== 0) return d;
      return a.label.localeCompare(b.label);
    });
  } else {
    items = items.filter((it) => it.kind === "table" || it.kind === "column").slice(0, 20);
  }
  if (!items.length) {
    hideAutocomplete();
    return;
  }
  acItems = items.slice(0, 14);
  acIndex = 0;
  acWord = word;
  acWordStart = start;
  acWordEnd = end;
  renderAutocomplete();

  // 计算下拉位置（基于光标所在行列）
  const before = sqlTA.value.slice(0, start);
  const lines = before.split("\n");
  const lineIdx = lines.length - 1;
  const col = lines[lineIdx].length;
  const rect = sqlTA.getBoundingClientRect();
  const padL = 14;
  const padT = 12;
  let x = rect.left + padL + col * editorMetrics.charW - sqlTA.scrollLeft;
  let y = rect.top + padT + (lineIdx + 1) * editorMetrics.lineH - sqlTA.scrollTop;
  acEl.hidden = false;
  const box = acEl.getBoundingClientRect();
  if (x + box.width > innerWidth - 8) x = innerWidth - box.width - 8;
  if (x < 4) x = 4;
  if (y + box.height > innerHeight - 8) y = y - box.height - editorMetrics.lineH - 4;
  acEl.style.left = x + "px";
  acEl.style.top = Math.max(4, y) + "px";
}
let acWordEnd = 0;

function renderAutocomplete() {
  const kindLabel = { table: "表", column: "列", kw: "KW", fn: "FN" };
  acEl.innerHTML = acItems
    .map(
      (it, i) =>
        `<div class="ac-item${i === acIndex ? " active" : ""}" data-aci="${i}"><span class="ac-kind">${kindLabel[it.kind] || ""}</span><span class="ac-label">${esc(it.label)}</span>${it.sub ? `<span class="ac-sub">${esc(it.sub)}</span>` : ""}</div>`,
    )
    .join("");
  const active = acEl.querySelector(".ac-item.active");
  if (active) active.scrollIntoView({ block: "nearest" });
}
function hideAutocomplete() {
  acEl.hidden = true;
  acItems = [];
  acIndex = 0;
}
function applyAutocomplete(idx) {
  const it = acItems[idx];
  if (!it) return;
  const insert = it.kind === "fn" ? it.label + "(" : it.label;
  const ta = sqlTA;
  const start = acWordStart;
  const end = acWordEnd;
  const before = ta.value.slice(0, start);
  const after = ta.value.slice(end);
  ta.value = before + insert + after;
  const caret = before.length + insert.length;
  ta.selectionStart = ta.selectionEnd = caret;
  hideAutocomplete();
  syncTabFromEditor();
  updateEditor();
  ta.focus();
}
acEl.addEventListener("mousedown", (e) => {
  e.preventDefault();
  const item = e.target.closest(".ac-item");
  if (item) applyAutocomplete(Number(item.dataset.aci));
});

/* ----- 格式化 ----- */
function tokenizeSQL(sql) {
  const tokens = [];
  let i = 0;
  const n = sql.length;
  const isWordChar = (ch) => /[A-Za-z0-9_$]/.test(ch);
  while (i < n) {
    const c = sql[i];
    if (/\s/.test(c)) {
      while (i < n && /\s/.test(sql[i])) i++;
      continue;
    }
    if (c === "-" && sql[i + 1] === "-" && (i + 2 >= n || /\s/.test(sql[i + 2] || ""))) {
      let j = i;
      while (j < n && sql[j] !== "\n") j++;
      tokens.push({ t: "comment", v: sql.slice(i, j) });
      i = j;
      continue;
    }
    if (c === "#") {
      let j = i;
      while (j < n && sql[j] !== "\n") j++;
      tokens.push({ t: "comment", v: sql.slice(i, j) });
      i = j;
      continue;
    }
    if (c === "/" && sql[i + 1] === "*") {
      const end = sql.indexOf("*/", i + 2);
      const j = end < 0 ? n : end + 2;
      tokens.push({ t: "comment", v: sql.slice(i, j) });
      i = j;
      continue;
    }
    if (c === "'" || c === '"') {
      let j = i + 1;
      while (j < n) {
        if (sql[j] === "\\") {
          j += 2;
          continue;
        }
        if (sql[j] === c) {
          if (sql[j + 1] === c) {
            j += 2;
            continue;
          }
          j++;
          break;
        }
        j++;
      }
      tokens.push({ t: "str", v: sql.slice(i, j) });
      i = Math.min(j, n);
      continue;
    }
    if (c === "`") {
      let j = i + 1;
      while (j < n) {
        if (sql[j] === "`") {
          if (sql[j + 1] === "`") {
            j += 2;
            continue;
          }
          j++;
          break;
        }
        j++;
      }
      tokens.push({ t: "ident", v: sql.slice(i, j) });
      i = Math.min(j, n);
      continue;
    }
    if (/[0-9]/.test(c)) {
      let j = i;
      while (j < n && /[0-9a-fA-FxX.]/.test(sql[j])) j++;
      tokens.push({ t: "num", v: sql.slice(i, j) });
      i = j;
      continue;
    }
    if (isWordChar(c) || /[\u0080-\uffff]/.test(c)) {
      let j = i;
      while (j < n && (isWordChar(sql[j]) || /[\u0080-\uffff]/.test(sql[j]))) j++;
      tokens.push({ t: "word", v: sql.slice(i, j) });
      i = j;
      continue;
    }
    const op2 = sql.slice(i, i + 2);
    if (["<>", "!=", "<=", ">=", ":=", "||", "&&"].includes(op2)) {
      tokens.push({ t: "punct", v: op2 });
      i += 2;
      continue;
    }
    tokens.push({ t: "punct", v: c });
    i++;
  }
  return tokens;
}

const FORMAT_PHRASES = [
  ["ON", "DUPLICATE", "KEY", "UPDATE"],
  ["PRIMARY", "KEY"],
  ["FOREIGN", "KEY"],
  ["NOT", "NULL"],
  ["IF", "NOT", "EXISTS"],
  ["IF", "EXISTS"],
  ["GROUP", "BY"],
  ["ORDER", "BY"],
  ["UNION", "ALL"],
  ["UNION", "DISTINCT"],
  ["INSERT", "INTO"],
  ["REPLACE", "INTO"],
  ["DELETE", "FROM"],
  ["LEFT", "OUTER", "JOIN"],
  ["RIGHT", "OUTER", "JOIN"],
  ["LEFT", "JOIN"],
  ["RIGHT", "JOIN"],
  ["INNER", "JOIN"],
  ["CROSS", "JOIN"],
  ["OUTER", "JOIN"],
  ["CREATE", "TABLE"],
  ["CREATE", "DATABASE"],
  ["CREATE", "INDEX"],
  ["CREATE", "UNIQUE", "INDEX"],
  ["CREATE", "VIEW"],
  ["ALTER", "TABLE"],
  ["DROP", "TABLE"],
  ["DROP", "DATABASE"],
  ["DROP", "INDEX"],
  ["DROP", "VIEW"],
  ["TRUNCATE", "TABLE"],
  ["ADD", "COLUMN"],
  ["DROP", "COLUMN"],
  ["MODIFY", "COLUMN"],
  ["CHANGE", "COLUMN"],
  ["ADD", "UNIQUE", "INDEX"],
  ["ADD", "INDEX"],
  ["DROP", "INDEX"],
  ["RENAME", "TABLE"],
  ["IS", "NOT", "NULL"],
  ["NOT", "IN"],
  ["NOT", "LIKE"],
  ["NOT", "EXISTS"],
];
const TOP_CLAUSES = new Set([
  "SELECT", "FROM", "WHERE", "GROUP BY", "HAVING", "ORDER BY", "LIMIT", "OFFSET", "UNION", "UNION ALL", "UNION DISTINCT",
  "SET", "VALUES", "ON DUPLICATE KEY UPDATE",
  "INSERT INTO", "REPLACE INTO", "DELETE FROM", "UPDATE",
  "CREATE TABLE", "CREATE DATABASE", "CREATE INDEX", "CREATE UNIQUE INDEX", "CREATE VIEW",
  "ALTER TABLE", "DROP TABLE", "DROP DATABASE", "DROP INDEX", "DROP VIEW", "TRUNCATE TABLE", "RENAME TABLE",
  "SHOW", "DESCRIBE", "DESC", "EXPLAIN", "USE",
]);
const JOIN_PHRASES = new Set(["JOIN", "LEFT JOIN", "RIGHT JOIN", "INNER JOIN", "CROSS JOIN", "OUTER JOIN", "LEFT OUTER JOIN", "RIGHT OUTER JOIN"]);
const STATEMENT_START_KEYWORDS = new Set(["SHOW", "DESCRIBE", "DESC", "EXPLAIN", "USE"]);

function matchPhrase(sig, i) {
  for (const phrase of FORMAT_PHRASES) {
    let ok = true;
    for (let k = 0; k < phrase.length; k++) {
      const t = sig[i + k];
      if (!t || t.t !== "word" || t.v.toUpperCase() !== phrase[k]) {
        ok = false;
        break;
      }
    }
    if (ok) return phrase.join(" ");
  }
  if (sig[i].t === "word") {
    const up = sig[i].v.toUpperCase();
    if (JOIN_PHRASES.has(up)) return up;
  }
  return "";
}

function formatSQL(sql) {
  const sig = tokenizeSQL(sql);
  if (!sig.length) return sql;
  const lines = [];
  let line = "";
  let depth = 0;
  let lastNonSpace = "";

  const indentOf = () => "  ".repeat(Math.min(depth, 4));
  const ensureSpace = () => {
    if (line && !/\s$/.test(line) && !/[(.]$/.test(line)) line += " ";
  };
  const flush = () => {
    const s = line.replace(/\s+$/, "");
    if (s.trim()) lines.push(s);
    line = "";
  };
  const writeWord = (text, forceSpace = true) => {
    if (forceSpace) ensureSpace();
    line += text;
  };
  const newlineWith = (text) => {
    if (line.trim()) {
      flush();
    } else {
      line = "";
    }
    line = indentOf() + text;
  };

  for (let i = 0; i < sig.length; i++) {
    const tok = sig[i];
    if (tok.t === "comment") {
      flush();
      lines.push(indentOf() + tok.v);
      continue;
    }
    if (tok.t === "word") {
      const phrase = matchPhrase(sig, i);
      if (phrase) {
        const parts = phrase.split(" ");
        i += parts.length - 1;
        const up = phrase;
        if (JOIN_PHRASES.has(up) && depth === 0) {
          flush();
          line = indentOf() + up + " ";
        } else if (TOP_CLAUSES.has(up) && depth === 0 && (!STATEMENT_START_KEYWORDS.has(up) || !line.trim())) {
          if (up === "SHOW" || up === "DESCRIBE" || up === "DESC" || up === "EXPLAIN" || up === "USE") {
            if (line.trim()) flush();
            line = indentOf() + up + " ";
          } else if (up.startsWith("UNION")) {
            flush();
            line = up + " ";
            flush();
          } else if (up === "UPDATE" || up === "SELECT") {
            flush();
            line = indentOf() + up + " ";
          } else {
            newlineWith(up + " ");
            if (up === "VALUES") {
              // VALUES 后换行排元组
              flush();
              line = indentOf() + "  ";
            }
          }
        } else if ((up === "AND" || up === "OR") && depth === 0) {
          if (line.replace(/\s/g, "").length > 64) {
            flush();
            line = indentOf() + "  " + up + " ";
          } else {
            writeWord(up);
          }
        } else if (up === "ON" && depth === 0) {
          writeWord(up);
        } else {
          writeWord(up);
        }
        lastNonSpace = up;
        continue;
      }
      // 单个词
      const up = tok.v.toUpperCase();
      const nextTok = sig[i + 1];
      const isFuncCall = nextTok && nextTok.t === "punct" && nextTok.v === "(";
      let text = tok.v;
      if (SQL_KEYWORDS.has(up)) text = up;
      else if (isFuncCall && (SQL_FUNCTIONS.has(up) || /^[A-Za-z_]+$/.test(tok.v))) text = tok.v; // 保持函数名原样
      if (TOP_CLAUSES.has(up) && depth === 0 && (!STATEMENT_START_KEYWORDS.has(up) || !line.trim())) {
        if (up === "SHOW" || up === "DESCRIBE" || up === "DESC" || up === "EXPLAIN" || up === "USE") {
          if (line.trim()) flush();
          line = indentOf() + up + " ";
        } else if (up === "SELECT" || up === "UPDATE") {
          flush();
          line = indentOf() + up + " ";
        } else if (up === "VALUES") {
          newlineWith(up + " ");
          flush();
          line = indentOf() + "  ";
        } else {
          newlineWith(up + " ");
        }
      } else if (up === "AND" || up === "OR") {
        if (depth === 0 && line.replace(/\s/g, "").length > 64) {
          flush();
          line = indentOf() + "  " + up + " ";
        } else {
          writeWord(up);
        }
      } else {
        writeWord(text);
      }
      lastNonSpace = text;
      continue;
    }
    if (tok.t === "punct") {
      const v = tok.v;
      if (v === "(") {
        if (lastNonSpace && /[A-Za-z0-9_$`]$/.test(lastNonSpace) && !/^(SELECT|FROM|WHERE|AND|OR|IN|EXISTS|VALUES|SET|ON|USING|AS|BY|JOIN|INTO|TABLE|KEY|INDEX|UNIQUE|PRIMARY|NOT|NULL|LIKE|BETWEEN|CASE|WHEN|THEN|ELSE|INSERT|UPDATE|DELETE|CREATE|ALTER|DROP|ADD|MODIFY|CHANGE)$/i.test(lastNonSpace)) {
          line = line.replace(/\s+$/, "");
        }
        ensureSpace();
        line += "(";
        depth++;
        lastNonSpace = "(";
      } else if (v === ")") {
        line = line.replace(/\s+$/, "");
        line += ")";
        depth = Math.max(0, depth - 1);
        lastNonSpace = ")";
      } else if (v === ",") {
        line = line.replace(/\s+$/, "");
        if (depth === 0 && line.replace(/\s/g, "").length > 92) {
          flush();
          line = indentOf() + "  ";
        } else {
          line += ", ";
        }
        lastNonSpace = ",";
      } else if (v === ".") {
        line = line.replace(/\s+$/, "") + ".";
        lastNonSpace = ".";
      } else if (v === ";") {
        line = line.replace(/\s+$/, "") + ";";
        flush();
        lines.push("");
        lastNonSpace = ";";
      } else {
        ensureSpace();
        line += v + " ";
        lastNonSpace = v;
      }
      continue;
    }
    // 字符串 / 标识符 / 数字
    writeWord(tok.v);
    lastNonSpace = tok.v.endsWith("`") ? "`" : "x";
  }
  flush();
  while (lines.length && !lines[lines.length - 1].trim()) lines.pop();
  return lines.join("\n");
}

/* ----- 注释切换 / 缩进 / 换行 ----- */
function toggleComment() {
  const ta = sqlTA;
  const val = ta.value;
  let start = ta.selectionStart;
  let end = ta.selectionEnd;
  const lineStart = val.lastIndexOf("\n", start - 1) + 1;
  let lineEnd = val.indexOf("\n", end);
  if (lineEnd < 0) lineEnd = val.length;
  const seg = val.slice(lineStart, lineEnd);
  const lines = seg.split("\n");
  const nonEmpty = lines.filter((l) => l.trim() !== "");
  const allCommented = nonEmpty.length > 0 && nonEmpty.every((l) => /^\s*--(\s|$)/.test(l));
  const newLines = lines.map((l) => {
    if (allCommented) return l.replace(/^(\s*)--(\s)?/, "$1");
    if (!l.trim()) return l;
    return l.replace(/^(\s*)/, "$1-- ");
  });
  const replacement = newLines.join("\n");
  ta.value = val.slice(0, lineStart) + replacement + val.slice(lineEnd);
  ta.selectionStart = lineStart;
  ta.selectionEnd = lineStart + replacement.length;
  syncTabFromEditor();
  updateEditor();
  ta.focus();
}

function indentSelection(dedent) {
  const ta = sqlTA;
  const val = ta.value;
  let start = ta.selectionStart;
  let end = ta.selectionEnd;
  const lineStart = val.lastIndexOf("\n", start - 1) + 1;
  let lineEnd = val.indexOf("\n", end);
  if (lineEnd < 0) lineEnd = val.length;
  const seg = val.slice(lineStart, lineEnd);
  const lines = seg.split("\n");
  const changed = lines.map((l) => {
    if (dedent) return l.replace(/^( {1,2}|\t)/, "");
    return "  " + l;
  });
  const replacement = changed.join("\n");
  ta.value = val.slice(0, lineStart) + replacement + val.slice(lineEnd);
  ta.selectionStart = lineStart;
  ta.selectionEnd = lineStart + replacement.length;
  syncTabFromEditor();
  updateEditor();
  ta.focus();
}

sqlTA.addEventListener("scroll", () => { syncEditorScroll(); if (!acEl.hidden) hideAutocomplete(); });
sqlTA.addEventListener("blur", () => setTimeout(() => { if (document.activeElement !== sqlTA) hideAutocomplete(); }, 120));
sqlTA.addEventListener("input", () => {
  syncTabFromEditor();
  const before = sqlTA.value.slice(0, sqlTA.selectionStart);
  const chars = before.slice(-1);
  updateEditor();
  if (!isComposingEvent && /[A-Za-z0-9_$]/.test(chars)) showAutocomplete(false);
  else hideAutocomplete();
  persistTabsSoon();
});
let isComposingEvent = false;
sqlTA.addEventListener("compositionstart", () => (isComposingEvent = true));
sqlTA.addEventListener("compositionend", () => (isComposingEvent = false));
let persistTimer = null;
function persistTabsSoon() {
  clearTimeout(persistTimer);
  persistTimer = setTimeout(() => persistTabs(), 600);
}
sqlTA.addEventListener("click", () => {
  hideAutocomplete();
  updateGutter();
});
sqlTA.addEventListener("keyup", (e) => {
  if (["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown", "Home", "End"].includes(e.key)) {
    hideAutocomplete();
    updateGutter();
  }
});

sqlTA.addEventListener("keydown", (e) => {
  const acOpen = !acEl.hidden && acItems.length > 0;
  if (acOpen) {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      acIndex = (acIndex + 1) % acItems.length;
      renderAutocomplete();
      return;
    }
    if (e.key === "ArrowUp") {
      e.preventDefault();
      acIndex = (acIndex - 1 + acItems.length) % acItems.length;
      renderAutocomplete();
      return;
    }
    if (e.key === "Enter" || e.key === "Tab") {
      e.preventDefault();
      applyAutocomplete(acIndex);
      return;
    }
    if (e.key === "Escape") {
      e.preventDefault();
      hideAutocomplete();
      return;
    }
  }
  if ((e.ctrlKey || e.metaKey) && e.code === "Space") {
    e.preventDefault();
    showAutocomplete(true);
    return;
  }
  if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
    e.preventDefault();
    runSQL();
    return;
  }
  if ((e.ctrlKey || e.metaKey) && e.shiftKey && e.key.toLowerCase() === "f") {
    e.preventDefault();
    formatEditorSQL();
    return;
  }
  if ((e.ctrlKey || e.metaKey) && e.key === "/") {
    e.preventDefault();
    toggleComment();
    return;
  }
  if (e.key === "Tab") {
    e.preventDefault();
    const hasSel = sqlTA.selectionStart !== sqlTA.selectionEnd && sqlTA.value.slice(sqlTA.selectionStart, sqlTA.selectionEnd).includes("\n");
    if (hasSel) {
      indentSelection(e.shiftKey);
    } else if (e.shiftKey) {
      indentSelection(true);
    } else {
      const s = sqlTA.selectionStart;
      const en = sqlTA.selectionEnd;
      sqlTA.value = sqlTA.value.slice(0, s) + "  " + sqlTA.value.slice(en);
      sqlTA.selectionStart = sqlTA.selectionEnd = s + 2;
      syncTabFromEditor();
      updateEditor();
    }
    return;
  }
  if (e.key === "Enter" && !e.shiftKey && !e.ctrlKey && !e.metaKey && !e.altKey) {
    const ta = sqlTA;
    const s = ta.selectionStart;
    const val = ta.value;
    const lineStart = val.lastIndexOf("\n", s - 1) + 1;
    const curLine = val.slice(lineStart, s);
    const indentMatch = curLine.match(/^\s*/);
    let indent = indentMatch ? indentMatch[0] : "";
    const trimmedEnd = curLine.replace(/\s+$/, "");
    if (/\($/.test(trimmedEnd) || /\b(BEGIN|THEN)$/i.test(trimmedEnd)) indent += "  ";
    e.preventDefault();
    const insert = "\n" + indent;
    ta.value = val.slice(0, s) + insert + val.slice(ta.selectionEnd);
    ta.selectionStart = ta.selectionEnd = s + insert.length;
    syncTabFromEditor();
    updateEditor();
    ta.scrollTop = ta.scrollHeight;
    syncEditorScroll();
  }
});

function formatEditorSQL() {
  const ta = sqlTA;
  const selected = ta.selectionStart !== ta.selectionEnd ? ta.value.slice(ta.selectionStart, ta.selectionEnd) : "";
  const src = selected || ta.value;
  if (!src.trim()) return;
  const formatted = formatSQL(src);
  if (selected) {
    const s = ta.selectionStart;
    const en = ta.selectionEnd;
    ta.value = ta.value.slice(0, s) + formatted + ta.value.slice(en);
    ta.selectionStart = s;
    ta.selectionEnd = s + formatted.length;
  } else {
    ta.value = formatted;
  }
  syncTabFromEditor();
  updateEditor();
  persistTabs();
  ta.focus();
  toast("已格式化 SQL");
}

/* ---------- 首屏引导 ---------- */
function updateWelcome() {
  const show = state.conns.length === 0;
  $("#main").classList.toggle("is-welcome", show);
  $("#welcome").hidden = !show;
}

/* ---------- 连接列表 ---------- */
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
        title="${esc(c.user + "@" + c.host + ":" + c.port + (c.database ? "/" + c.database : "") + (c.sshHost ? " · SSH " + c.sshHost : ""))}">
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

function updateEditorTarget() {
  const el = $("#editorTarget");
  if (!state.current) {
    el.textContent = "选择连接后执行 SQL";
    return;
  }
  let text = "连接 " + state.current.name;
  if (state.activeTable) text += ` · ${state.activeTable.db}.${state.activeTable.table}`;
  else if (state.activeDb) text += " · 当前库 " + state.activeDb;
  el.textContent = text;
}

async function selectConn(c) {
  if (!c) return;
  state.current = c;
  state.readOnly = !!c.readOnly;
  updateReadOnlyUI();
  state.databases = [];
  state.tables = {};
  state.routines = {};
  state.triggers = {};
  state.events = {};
  state.columns = {};
  state.expanded = new Set();
  state.expandedTables = new Set();
  state.activeTable = null;
  state.activeDb = c.database || "";
  renderConns();
  renderTree();
  setConnState("连接中…", false);
  $("#editorTarget").textContent = "加载数据库…";
  try {
    const r = await api("/api/mysql/databases", { connId: c.id });
    state.databases = r.databases || [];
    setConnState(c.host + ":" + c.port, true);
    updateEditorTarget();
    renderTree();
    if (state.activeDb && state.databases.includes(state.activeDb)) {
      await toggleDb(state.activeDb);
    }
  } catch (e) {
    setConnState("连接失败", false);
    $("#editorTarget").textContent = "连接失败，请检查配置";
    toast(e.message, true);
  }
}

function updateReadOnlyUI() {
  const btn = $("#btnReadOnly");
  btn.classList.toggle("on", state.readOnly);
  btn.title = state.readOnly
    ? "只读模式已开启：拒绝一切写语句（点击关闭）"
    : "只读模式：拒绝一切写语句（增删改、DDL、导入）";
  btn.lastChild.textContent = state.readOnly ? " 只读中" : " 只读";
  localStorage.setItem("kite.mysql.readonly", state.readOnly ? "1" : "0");
}

/* ---------- 对象树 ---------- */
function dbObjectsLoaded(db) {
  return !!state.tables[db];
}
async function loadDbObjects(db, opts = {}) {
  if (!state.current) return;
  if (dbObjectsLoaded(db) && !opts.force) return;
  try {
    const [obj, sch] = await Promise.all([
      api("/api/mysql/objects", { connId: state.current.id, database: db }),
      api("/api/mysql/schema", { connId: state.current.id, database: db }),
    ]);
    state.tables[db] = obj.tables || [];
    state.routines[db] = obj.routines || [];
    state.triggers[db] = obj.triggers || [];
    state.events[db] = obj.events || [];
    const schemaTables = sch.tables || {};
    // 先清掉该库旧列的缓存
    for (const key of Object.keys(state.columns)) {
      if (key.startsWith(db + ".")) delete state.columns[key];
    }
    for (const [tbl, cols] of Object.entries(schemaTables)) {
      state.columns[db + "." + tbl] = cols || [];
    }
  } catch (e) {
    state.tables[db] = [];
    toast(e.message, true);
  }
  renderTree();
}

async function refreshTree(keepScroll = true) {
  if (!state.current) return;
  const ul = $("#dbList");
  const st = keepScroll ? ul.scrollTop : 0;
  const btn = $("#btnRefreshTree");
  btn.disabled = true;
  try {
    const r = await api("/api/mysql/databases", { connId: state.current.id });
    state.databases = r.databases || [];
    // 清空已展开库的对象缓存，再重新加载
    const opened = Array.from(state.expanded).filter((d) => state.databases.includes(d));
    for (const d of Object.keys(state.tables)) delete state.tables[d];
    for (const d of Object.keys(state.routines)) delete state.routines[d];
    for (const d of Object.keys(state.triggers)) delete state.triggers[d];
    for (const d of Object.keys(state.events)) delete state.events[d];
    for (const d of opened) await loadDbObjects(d, { force: true });
  } catch (e) {
    toast(e.message, true);
  }
  btn.disabled = false;
  renderTree();
  if (keepScroll) ul.scrollTop = st;
}

async function refreshDb(db) {
  if (!state.current || !db) return;
  delete state.tables[db];
  for (const key of Object.keys(state.columns)) {
    if (key.startsWith(db + ".")) delete state.columns[key];
  }
  await loadDbObjects(db, { force: true });
}

async function toggleDb(db, forceExpand) {
  if (!state.current) return;
  const wasOpen = state.expanded.has(db);
  state.activeDb = db;
  updateEditorTarget();
  if (wasOpen && !forceExpand) {
    state.expanded.delete(db);
    renderTree();
    return;
  }
  state.expanded.add(db);
  renderTree();
  if (!dbObjectsLoaded(db)) {
    await loadDbObjects(db, { force: true });
  }
}

function dbHasMatch(db, filter) {
  if (!filter) return true;
  if (db.toLowerCase().includes(filter)) return true;
  const list = state.tables[db] || [];
  if (list.some((t) => t.name.toLowerCase().includes(filter) || (t.comment || "").toLowerCase().includes(filter))) return true;
  const routines = state.routines[db] || [];
  if (routines.some((r) => r.name.toLowerCase().includes(filter))) return true;
  const triggers = state.triggers[db] || [];
  if (triggers.some((t) => t.name.toLowerCase().includes(filter))) return true;
  const events = state.events[db] || [];
  if (events.some((e) => e.name.toLowerCase().includes(filter))) return true;
  return false;
}

function renderTree() {
  const ul = $("#dbList");
  const count = $("#dbCount");
  count.textContent = state.databases.length ? String(state.databases.length) : "";
  if (!state.current) {
    ul.innerHTML = `<li class="empty">先选择一个连接</li>`;
    return;
  }
  if (!state.databases.length) {
    ul.innerHTML = `<li class="empty">没有数据库</li>`;
    return;
  }
  const filter = state.search.trim().toLowerCase();
  const scrollTop = ul.scrollTop;
  ul.innerHTML = "";
  const frag = document.createDocumentFragment();

  for (const db of state.databases) {
    const dbMatches = !filter || db.toLowerCase().includes(filter);
    if (filter && !dbHasMatch(db, filter)) continue;
    const expanded = state.expanded.has(db) || (!dbMatches && filter && dbObjectsLoaded(db));
    const li = document.createElement("li");
    li.dataset.db = db;
    const dbRow = document.createElement("div");
    dbRow.className = `node-row db-row${state.activeDb === db ? " active" : ""}`;
    dbRow.dataset.db = db;
    dbRow.innerHTML = `<span class="caret" data-caret>${expanded ? "▾" : "▸"}</span><span class="node-name" title="${esc(db)}">${esc(db)}</span>
      <span class="row-actions">
        <button class="icon-btn" data-db-newtable title="新建表"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M12 5v14M5 12h14"/></svg></button>
        <button class="icon-btn" data-db-more title="更多操作"><svg viewBox="0 0 24 24" fill="currentColor"><circle cx="5" cy="12" r="1.7"/><circle cx="12" cy="12" r="1.7"/><circle cx="19" cy="12" r="1.7"/></svg></button>
      </span>`;
    li.appendChild(dbRow);

    if (expanded) {
      const sub = document.createElement("div");
      sub.className = "tree-sub";
      if (!dbObjectsLoaded(db)) {
        sub.innerHTML = `<div class="sub-empty">加载中…</div>`;
        // 若该库仍在加载（非用户主动展开触发），这里不主动再拉，由用户点击触发
      } else {
        const tables = (state.tables[db] || []).filter((t) => !filter || dbMatches || t.name.toLowerCase().includes(filter) || (t.comment || "").toLowerCase().includes(filter));
        const views = tables.filter((t) => t.type === "view");
        const baseTables = tables.filter((t) => t.type !== "view");
        const buildTableRow = (t) => {
          const key = db + "." + t.name;
          const cols = state.columns[key] || [];
          const isSelected = state.activeTable && state.activeTable.db === db && state.activeTable.table === t.name;
          const tli = document.createElement("li");
          const row = document.createElement("div");
          row.className = `node-row table-row${isSelected ? " selected" : ""}`;
          row.dataset.db = db;
          row.dataset.table = t.name;
          row.dataset.type = t.type || "table";
          row.title = `${t.name}${t.comment ? " · " + t.comment : ""}${t.rows ? " · 约 " + t.rows + " 行" : ""}`;
          row.innerHTML = `<span class="caret" data-colcaret>${state.expandedTables.has(key) ? "▾" : "▸"}</span>
            <span class="node-name">${esc(t.name)}</span>
            ${t.type === "view" ? `<span class="mini-tag">视图</span>` : ""}
            <span class="rows">${t.rows ? (t.rows >= 10000 ? (t.rows / 1000).toFixed(0) + "k" : t.rows) : ""}</span>
            <span class="row-actions">
              <button class="struct-btn" data-struct title="查看结构">结构</button>
              <button class="icon-btn" data-table-more title="更多操作"><svg viewBox="0 0 24 24" fill="currentColor"><circle cx="5" cy="12" r="1.7"/><circle cx="12" cy="12" r="1.7"/><circle cx="19" cy="12" r="1.7"/></svg></button>
            </span>`;
          tli.appendChild(row);
          if (state.expandedTables.has(key) && cols.length) {
            const cl = document.createElement("ul");
            cl.className = "cols";
            for (const col of cols) {
              const cli = document.createElement("li");
              cli.innerHTML = `<span class="col-name">${esc(col.name)}${col.key === "PRI" ? " 🔑" : ""}</span><span class="col-type">${esc(col.type)}</span>`;
              cli.title = [col.type, col.comment, col.key, col.nullable === "NO" ? "NOT NULL" : "NULL"].filter(Boolean).join(" · ");
              cl.appendChild(cli);
            }
            tli.appendChild(cl);
          }
          return tli;
        };
        const addGroup = (title, items) => {
          if (!items.length) return;
          const g = document.createElement("div");
          g.className = "tree-group";
          g.textContent = `${title} ${items.length}`;
          sub.appendChild(g);
          for (const t of items) sub.appendChild(buildTableRow(t));
        };
        addGroup("表", baseTables);
        addGroup("视图", views);

        const addObjRows = (title, items, kind, badgeFn, rowTextFn) => {
          if (!items.length) return;
          const g = document.createElement("div");
          g.className = "tree-group";
          g.textContent = `${title} ${items.length}`;
          sub.appendChild(g);
          for (const it of items) {
            const el = document.createElement("div");
            el.className = "node-row obj-row";
            el.dataset.db = db;
            el.dataset.name = it.name;
            el.dataset.kind = kind;
            el.title = rowTextFn(it);
            el.innerHTML = `<span class="badge ${badgeFn(it)}">${kind === "routine" ? (it.type === "function" ? "FN" : "PROC") : kind === "trigger" ? "TRG" : "EVT"}</span><span class="node-name">${esc(it.name)}</span>`;
            sub.appendChild(el);
          }
        };
        const routineFilter = (r) => !filter || dbMatches || r.name.toLowerCase().includes(filter);
        addObjRows("存储过程 / 函数", (state.routines[db] || []).filter(routineFilter), "routine", (r) => (r.type === "function" ? "func" : "proc"), (r) => `${r.type} · ${r.name}`);
        addObjRows("触发器", (state.triggers[db] || []).filter((t) => !filter || dbMatches || t.name.toLowerCase().includes(filter)), "trigger", () => "trig", (t) => `${t.timing} ${t.event} on ${t.table}`);
        addObjRows("事件", (state.events[db] || []).filter((ev) => !filter || dbMatches || ev.name.toLowerCase().includes(filter)), "event", () => "evt", (ev) => `${ev.name} · ${ev.status || ""}`);
      }
      li.appendChild(sub);
    }
    frag.appendChild(li);
  }
  ul.appendChild(frag);
  ul.scrollTop = scrollTop;
}

/* 树的事件委托 */
$("#dbList").addEventListener("click", (e) => {
  const dbRow = e.target.closest(".db-row");
  if (dbRow) {
    const db = dbRow.dataset.db;
    if (e.target.closest("[data-caret]")) {
      toggleDb(db);
      return;
    }
    if (e.target.closest("[data-db-newtable]")) {
      e.stopPropagation();
      openCreateTableModal(db);
      return;
    }
    if (e.target.closest("[data-db-more]")) {
      e.stopPropagation();
      const r = e.target.closest("[data-db-more]").getBoundingClientRect();
      showDbMenu(db, r.left, r.bottom + 4);
      return;
    }
    toggleDb(db);
    return;
  }
  const tableRow = e.target.closest(".table-row");
  if (tableRow) {
    const db = tableRow.dataset.db;
    const table = tableRow.dataset.table;
    const type = tableRow.dataset.type || "table";
    if (e.target.closest("[data-colcaret]")) {
      const key = db + "." + table;
      if (state.expandedTables.has(key)) state.expandedTables.delete(key);
      else state.expandedTables.add(key);
      renderTree();
      return;
    }
    if (e.target.closest("[data-struct]")) {
      e.stopPropagation();
      showDDL(db, table, type);
      return;
    }
    if (e.target.closest("[data-table-more]")) {
      e.stopPropagation();
      const r = e.target.closest("[data-table-more]").getBoundingClientRect();
      showTableMenu(db, table, type, r.left, r.bottom + 4);
      return;
    }
    pickTable(db, table, type);
    return;
  }
  const objRow = e.target.closest(".obj-row");
  if (objRow) {
    const { db, name, kind } = objRow.dataset;
    if (kind === "trigger" || kind === "event") {
      const trg = (state.triggers[db] || []).find((t) => t.name === name);
      showDDL(db, name, kind);
      void trg;
    } else {
      const r = (state.routines[db] || []).find((x) => x.name === name);
      showDDL(db, name, r && r.type === "function" ? "function" : "procedure");
    }
  }
});

$("#dbList").addEventListener("contextmenu", (e) => {
  const tableRow = e.target.closest(".table-row");
  if (tableRow) {
    e.preventDefault();
    showTableMenu(tableRow.dataset.db, tableRow.dataset.table, tableRow.dataset.type || "table", e.clientX, e.clientY);
    return;
  }
  const dbRow = e.target.closest(".db-row");
  if (dbRow) {
    e.preventDefault();
    showDbMenu(dbRow.dataset.db, e.clientX, e.clientY);
    return;
  }
  const objRow = e.target.closest(".obj-row");
  if (objRow) {
    e.preventDefault();
    showObjectMenu(objRow.dataset.db, objRow.dataset.name, objRow.dataset.kind, e.clientX, e.clientY);
  }
});

$("#treeSearch").addEventListener("input", () => {
  state.search = $("#treeSearch").value;
  renderTree();
});

async function pickTable(db, table, type = "table") {
  if (!state.current) return;
  state.activeDb = db;
  state.activeTable = { db, table, type };
  const key = db + "." + table;
  state.expandedTables.add(key);
  if (!state.columns[key]) {
    try {
      const r = await api("/api/mysql/columns", { connId: state.current.id, database: db, table });
      state.columns[key] = r.columns || [];
    } catch (e) {
      toast(e.message, true);
    }
  }
  const tab = activeTab();
  const sql = `SELECT * FROM \`${db}\`.\`${table}\` LIMIT 100;`;
  setEditorSQL(sql);
  if (tab) {
    tab.title = table;
    tab.tableKey = key;
    renderTabs();
  }
  updateEditorTarget();
  renderTree();
  await runSQL({ tableKey: key });
}

/* ---------- 结果渲染 ---------- */
function activeResult() {
  return lastResults[resultIndex] || null;
}

function formatCell(v) {
  if (v !== null && typeof v === "object") return JSON.stringify(v);
  return String(v);
}

function detectEditable(res) {
  if (lastResults.length !== 1 || !state.activeTable || !lastRun) return null;
  const at = state.activeTable;
  if (at.type === "view") return null;
  const sql = lastRun.sql.replace(/`/g, "");
  if (/\b(join|union|group\s+by|having)\b/i.test(sql)) return null;
  const m = sql.match(/^\s*select\b[\s\S]*?\bfrom\s+(?:([A-Za-z0-9_$]+)\.)?([A-Za-z0-9_$]+)(?:\s|;|$)/i);
  if (!m) return null;
  const db = m[1] || lastRun.database || at.db;
  const tbl = m[2];
  if (db !== at.db || tbl !== at.table) return null;
  const cols = state.columns[db + "." + tbl];
  if (!cols || !cols.length) return null;
  const pkCols = cols.filter((c) => String(c.key || "").toUpperCase() === "PRI");
  const required = pkCols.length ? pkCols : cols;
  const resCols = new Set(res.columns);
  if (!required.every((c) => resCols.has(c.name))) return null;
  return { db, table: tbl, columns: cols, pkCols, pkNames: pkCols.map((c) => c.name) };
}

function renderResults(resp, opts = {}) {
  const raw = resp && Array.isArray(resp.results) && resp.results.length ? resp.results : [resp];
  lastResults = raw.map((r) => ({
    statement: r.statement || "",
    columns: Array.isArray(r.columns) ? r.columns : [],
    rows: Array.isArray(r.rows) ? r.rows : [],
    rowsAffected: r.rowsAffected || 0,
    lastInsertId: r.lastInsertId || 0,
    durationMs: r.durationMs || 0,
    truncated: !!r.truncated,
    hasMore: !!r.hasMore,
    error: r.error || "",
  }));
  resultIndex = 0;
  if (opts.preserve) {
    sortCol = opts.preserve.sortCol;
    sortDir = opts.preserve.sortDir;
    filterText = opts.preserve.filterText;
    selectedRow = opts.preserve.selectedRow;
  } else {
    sortCol = -1;
    sortDir = 1;
    filterText = "";
    selectedRow = -1;
  }
  lastError = null;
  renderResultTabs();
  renderActiveResult();
}

function renderResultTabs() {
  const el = $("#resultTabs");
  if (lastResults.length <= 1) {
    el.hidden = true;
    el.innerHTML = "";
    return;
  }
  el.hidden = false;
  el.innerHTML = lastResults
    .map(
      (r, i) =>
        `<button class="rtab${i === resultIndex ? " active" : ""}${r.error ? " has-error" : ""}" data-ri="${i}" title="${esc((r.statement || "结果 " + (i + 1)).slice(0, 260))}">${r.error ? "⚠ " : ""}结果 ${i + 1}${r.columns.length ? ` · ${r.rows.length} 行` : ""}</button>`,
    )
    .join("");
}
$("#resultTabs").addEventListener("click", (e) => {
  const btn = e.target.closest(".rtab");
  if (!btn) return;
  resultIndex = Number(btn.dataset.ri);
  sortCol = -1;
  sortDir = 1;
  filterText = "";
  selectedRow = -1;
  renderResultTabs();
  renderActiveResult();
});

function showQueryError(msg, sql) {
  lastResults = [];
  resultIndex = 0;
  currentEditable = null;
  selectedRow = -1;
  lastError = { sql: sql || "", error: msg, db: state.activeDb || (state.current && state.current.database) || "" };
  const soft = /已取消|超时/.test(msg);
  $("#resultTabs").hidden = true;
  $("#resultMeta").innerHTML =
    `<span class="chip ${soft ? "warn" : "err"}">${soft ? esc(msg) : "执行失败"}</span><span class="spacer"></span>` +
    (soft ? "" : `<button class="btn ghost small" data-fix-error>让 AI 修复</button>`);
  $("#resultBody").innerHTML = `<div class="sql-error${soft ? " cancel" : ""}">${esc(msg)}</div>`;
}

function renderActiveResult() {
  const res = activeResult();
  const meta = $("#resultMeta");
  const body = $("#resultBody");
  if (!res) {
    currentEditable = null;
    meta.innerHTML = `<span class="muted">查询结果</span>`;
    body.innerHTML = RESULT_EMPTY;
    return;
  }
  if (res.error) {
    currentEditable = null;
    const stmt = res.statement || (lastRun && lastRun.sql) || "";
    lastError = { sql: stmt, error: res.error, db: (lastRun && lastRun.database) || "" };
    meta.innerHTML = `<span class="chip err">${lastResults.length > 1 ? "第 " + (resultIndex + 1) + " 条语句失败" : "执行失败"}</span><span class="chip">${res.durationMs} ms</span><span class="spacer"></span><button class="btn ghost small" data-fix-error>让 AI 修复</button>`;
    body.innerHTML = `<div class="sql-error">${esc(res.error)}</div>`;
    return;
  }
  if (res.columns.length) {
    currentEditable = detectEditable(res);
    const editableBtns = currentEditable
      ? `<button class="btn ghost small" data-row-add ${state.readOnly ? "disabled" : ""} title="新增一行">＋ 行</button>` +
        `<button class="btn ghost small" data-row-edit ${state.readOnly || selectedRow < 0 ? "disabled" : ""}>编辑行</button>` +
        `<button class="btn ghost small danger" data-row-del ${state.readOnly || selectedRow < 0 ? "disabled" : ""}>删除行</button>`
      : "";
    meta.innerHTML =
      `<span class="chip ok">${res.rows.length} 行</span>` +
      (res.hasMore ? `<span class="chip warn">还有更多</span>` : "") +
      `<span class="chip">${res.durationMs} ms</span>` +
      (currentEditable ? `<span class="chip accent" title="可直接编辑 / 删除数据行">可编辑 · ${esc(currentEditable.table)}</span>` : "") +
      (state.readOnly ? `<span class="chip warn" title="只读模式已开启">只读</span>` : "") +
      `<span class="spacer"></span>` +
      `<input class="result-filter" id="resultFilter" placeholder="筛选当前结果…" spellcheck="false" />` +
      `<button class="btn ghost small" data-menu="result-copy">复制 ▾</button>` +
      `<button class="btn ghost small" data-menu="result-export">导出 ▾</button>` +
      editableBtns;
    renderTable();
    const f = $("#resultFilter");
    if (f) {
      f.value = filterText;
      f.addEventListener("input", () => {
        filterText = f.value.trim();
        renderTable();
      });
    }
  } else {
    currentEditable = null;
    meta.innerHTML =
      `<span class="chip ok">执行成功</span><span class="chip">${res.durationMs} ms</span>` +
      (res.statement
        ? `<span class="more-note" title="${esc(res.statement)}">${esc(res.statement.replace(/\s+/g, " ").slice(0, 70))}</span>`
        : "");
    body.innerHTML = `<div class="ok-wrap"><div class="ok-line">执行成功 · 影响 ${res.rowsAffected} 行${res.lastInsertId ? " · 最后插入 ID " + res.lastInsertId : ""}</div></div>`;
  }
}

function getDisplayRows(res) {
  let list = res.rows.map((row, i) => ({ row, i }));
  if (filterText) {
    const f = filterText.toLowerCase();
    list = list.filter(({ row }) => row.some((v) => v !== null && formatCell(v).toLowerCase().includes(f)));
  }
  if (sortCol >= 0) {
    list = list.slice().sort((a, b) => {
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
  return list;
}

function renderTable() {
  const res = activeResult();
  if (!res || !res.columns.length) return;
  const body = $("#resultBody");
  const cols = res.columns;
  const list = getDisplayRows(res);

  const head =
    "<tr><th class='rownum'>#</th>" +
    cols
      .map((c, i) => {
        const arrow = i === sortCol ? (sortDir > 0 ? " ▲" : " ▼") : "";
        return `<th class="sortable${i === sortCol ? " sorted" : ""}" data-sort="${i}" title="点击排序">${esc(c)}${arrow}</th>`;
      })
      .join("") +
    "</tr>";
  const bodyRows = list
    .map(({ row, i }, idx) => {
      const cells = row
        .map((v, ci) => {
          if (v === null || v === undefined)
            return `<td class="null" data-r="${i}" data-c="${ci}" title="NULL · 双击查看详情">NULL</td>`;
          const str = formatCell(v);
          if (str === "")
            return `<td class="cell empty-str" data-r="${i}" data-c="${ci}" title="空字符串 · 双击查看详情"><span class="mark">""</span></td>`;
          return `<td class="cell${str.length > 60 ? " long" : ""}" data-r="${i}" data-c="${ci}" title="${esc(str.slice(0, 300))}">${esc(str)}</td>`;
        })
        .join("");
      return `<tr data-row="${i}" class="${i === selectedRow ? "selected" : ""}"><td class="rownum" data-r="${i}" title="点击选择该行">${idx + 1}</td>${cells}</tr>`;
    })
    .join("");

  let html = "";
  if (list.length) {
    html = `<table class="grid"><thead>${head}</thead><tbody>${bodyRows}</tbody></table>`;
  } else {
    html = `<div class="empty"><b>没有匹配的行</b><span>换一个筛选关键词试试</span></div>`;
  }
  if (res.hasMore) {
    if (lastResults.length === 1 && !filterText) {
      html += `<div class="more-bar"><span class="more-note">已显示 ${res.rows.length} 行，还有更多</span><button class="btn small" data-load-more>加载更多（+200 行）</button></div>`;
    } else if (!filterText) {
      html += `<div class="more-bar"><span class="more-note">已显示 ${res.rows.length} 行，还有更多（单独执行该语句后可继续加载）</span></div>`;
    }
  }
  body.innerHTML = html;
}

function updateSelectionUI() {
  for (const tr of $$("#resultBody tbody tr")) tr.classList.toggle("selected", Number(tr.dataset.row) === selectedRow);
  const dis = selectedRow < 0 || state.readOnly || state.running;
  for (const sel of ["[data-row-edit]", "[data-row-del]"]) {
    const b = $(sel, $("#resultMeta"));
    if (b) b.disabled = dis;
  }
}
function toggleSelectedRow(i) {
  selectedRow = selectedRow === i ? -1 : i;
  updateSelectionUI();
}

let cellClickTimer = null;
$("#resultBody").addEventListener("click", (e) => {
  const th = e.target.closest("th[data-sort]");
  if (th) {
    const i = Number(th.dataset.sort);
    if (sortCol === i) sortDir = -sortDir;
    else {
      sortCol = i;
      sortDir = 1;
    }
    renderTable();
    return;
  }
  const rn = e.target.closest("td.rownum");
  if (rn) {
    toggleSelectedRow(Number(rn.dataset.r));
    return;
  }
  if (e.target.closest("[data-load-more]")) {
    loadMoreRows();
    return;
  }
  const td = e.target.closest("td[data-c]");
  if (td) {
    const r = Number(td.dataset.r);
    const c = Number(td.dataset.c);
    clearTimeout(cellClickTimer);
    cellClickTimer = setTimeout(() => {
      const res = activeResult();
      if (!res) return;
      const v = res.rows[r] ? res.rows[r][c] : null;
      copyText(v === null || v === undefined ? "" : formatCell(v), "已复制单元格");
    }, 230);
  }
});
$("#resultBody").addEventListener("dblclick", (e) => {
  const td = e.target.closest("td[data-c]");
  if (!td) return;
  clearTimeout(cellClickTimer);
  openCellModal(Number(td.dataset.r), Number(td.dataset.c));
});

$("#resultMeta").addEventListener("click", (e) => {
  if (e.target.closest("[data-fix-error]")) {
    runAIFix();
    return;
  }
  if (e.target.closest("[data-row-add]")) {
    openRowModal("insert");
    return;
  }
  if (e.target.closest("[data-row-edit]")) {
    openRowModal("edit");
    return;
  }
  if (e.target.closest("[data-row-del]")) {
    deleteSelectedRow();
    return;
  }
  const mb = e.target.closest("[data-menu]");
  if (mb) {
    const r = mb.getBoundingClientRect();
    if (mb.dataset.menu === "result-copy") showResultCopyMenu(r.left, r.bottom + 4);
    else if (mb.dataset.menu === "result-export") showResultExportMenu(r.left, r.bottom + 4);
  }
});

/* ---------- 结果复制 / 导出 ---------- */
function sqlLiteral(v) {
  if (v === null || v === undefined) return "NULL";
  if (typeof v === "number") return String(v);
  if (typeof v === "boolean") return v ? "1" : "0";
  const s = typeof v === "object" ? JSON.stringify(v) : String(v);
  return "'" + s.replace(/\\/g, "\\\\").replace(/'/g, "''") + "'";
}

function resultTableForExport() {
  const res = activeResult();
  if (!res || !res.columns.length) return null;
  const list = getDisplayRows(res);
  return { res, columns: res.columns, rows: list.map((x) => x.row) };
}

function resultToTSV() {
  const t = resultTableForExport();
  if (!t) return "";
  const cell = (v) => (v === null || v === undefined ? "" : formatCell(v).replace(/\t/g, " ").replace(/\r?\n/g, " "));
  const lines = [t.columns.map((c) => c.replace(/\t/g, " ")).join("\t")];
  for (const row of t.rows) lines.push(row.map(cell).join("\t"));
  return lines.join("\n");
}
function resultToJSON() {
  const t = resultTableForExport();
  if (!t) return "";
  const objs = t.rows.map((row) => {
    const o = {};
    t.columns.forEach((c, i) => (o[c] = row[i] === undefined ? null : row[i]));
    return o;
  });
  return JSON.stringify(objs, null, 2);
}
function csvEscape(v) {
  if (v === null || v === undefined) return "";
  const s = formatCell(v);
  return /[",\n\r]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s;
}
function resultToCSV() {
  const t = resultTableForExport();
  if (!t) return "";
  const lines = [t.columns.map(csvEscape).join(",")];
  for (const row of t.rows) lines.push(row.map(csvEscape).join(","));
  return lines.join("\r\n");
}
function resultToMarkdown() {
  const t = resultTableForExport();
  if (!t) return "";
  const cell = (v) => (v === null || v === undefined ? "NULL" : formatCell(v).replace(/\|/g, "\\|").replace(/\r?\n/g, "<br>"));
  const lines = [
    "| " + t.columns.map((c) => c.replace(/\|/g, "\\|")).join(" | ") + " |",
    "| " + t.columns.map(() => "---").join(" | ") + " |",
  ];
  for (const row of t.rows) lines.push("| " + row.map(cell).join(" | ") + " |");
  return lines.join("\n");
}
function resultToInsertSQL() {
  const t = resultTableForExport();
  if (!t) return "";
  const table = (currentEditable && currentEditable.table) || "table_name";
  const cols = t.columns.map((c) => "`" + String(c).replace(/`/g, "``") + "`").join(", ");
  const out = [];
  for (const row of t.rows) {
    const vals = t.columns.map((_, i) => sqlLiteral(row[i])).join(", ");
    out.push(`INSERT INTO \`${table.replace(/`/g, "``")}\` (${cols}) VALUES (${vals});`);
  }
  return out.join("\n");
}

function showResultCopyMenu(x, y) {
  const items = [
    { label: "复制全部为 TSV", run: () => copyText(resultToTSV(), "已复制 TSV") },
    { label: "复制为 JSON", run: () => copyText(resultToJSON(), "已复制 JSON") },
    { label: "复制为 CSV", run: () => copyText(resultToCSV(), "已复制 CSV") },
    { label: "复制为 Markdown 表格", run: () => copyText(resultToMarkdown(), "已复制 Markdown") },
    { label: "复制为 INSERT 语句", run: () => copyText(resultToInsertSQL(), "已复制 INSERT 语句") },
  ];
  showMenu(x, y, items);
}
function exportResultAs(kind) {
  const t = resultTableForExport();
  if (!t) {
    toast("当前没有可导出的结果", true);
    return;
  }
  const ts = tsStamp();
  if (kind === "csv") {
    downloadFile(`kite-query-${ts}.csv`, "\ufeff" + resultToCSV(), "text/csv;charset=utf-8");
  } else if (kind === "json") {
    downloadFile(`kite-query-${ts}.json`, resultToJSON(), "application/json;charset=utf-8");
  } else if (kind === "sql") {
    downloadFile(`kite-query-${ts}.sql`, resultToInsertSQL() + "\n", "text/plain;charset=utf-8");
  } else if (kind === "md") {
    downloadFile(`kite-query-${ts}.md`, resultToMarkdown() + "\n", "text/markdown;charset=utf-8");
  }
  toast(`已导出 ${t.rows.length} 行`);
}
function showResultExportMenu(x, y) {
  showMenu(x, y, [
    { label: "导出 CSV", run: () => exportResultAs("csv") },
    { label: "导出 JSON", run: () => exportResultAs("json") },
    { label: "导出 SQL（INSERT）", run: () => exportResultAs("sql") },
    { label: "导出 Markdown 表格", run: () => exportResultAs("md") },
  ]);
}

/* ---------- 单元格详情 ---------- */
let cellState = { text: "", json: "", hex: "", isNull: false, tab: "text" };

function hexDump(str) {
  const bytes = new TextEncoder().encode(str);
  if (!bytes.length) return "(空)";
  const lines = [];
  for (let off = 0; off < bytes.length; off += 16) {
    const chunk = bytes.slice(off, off + 16);
    const hex = Array.from(chunk).map((b) => b.toString(16).padStart(2, "0")).join(" ").padEnd(47, " ");
    const ascii = Array.from(chunk).map((b) => (b >= 32 && b < 127 ? String.fromCharCode(b) : ".")).join("");
    lines.push(off.toString(16).padStart(4, "0") + "  " + hex + "  " + ascii);
  }
  return lines.join("\n");
}

function openCellModal(r, c) {
  const res = activeResult();
  if (!res) return;
  const col = res.columns[c];
  const v = res.rows[r] ? res.rows[r][c] : null;
  const isNull = v === null || v === undefined;
  const text = isNull ? "" : formatCell(v);
  let jsonPretty = "";
  if (!isNull) {
    try {
      const parsed = JSON.parse(text);
      if (parsed !== null && typeof parsed === "object") jsonPretty = JSON.stringify(parsed, null, 2);
    } catch {}
  }
  cellState = { text, json: jsonPretty, hex: hexDump(text), isNull, raw: v };
  $("#cellTitle").textContent = `第 ${r + 1} 行 · ${col}`;
  setCellTab(jsonPretty ? "json" : "text");
  $("#cellModal").hidden = false;
}
function setCellTab(tab) {
  cellState.tab = tab;
  for (const b of $$("#cellTabs .seg-tab")) b.classList.toggle("active", b.dataset.ctab === tab);
  const body = $("#cellBody");
  if (cellState.isNull) {
    body.textContent = tab === "text" ? "NULL（SQL NULL 值，不是字符串）" : tab === "json" ? "NULL 不是 JSON" : "(NULL)";
  } else if (tab === "text") body.textContent = cellState.text === "" ? "（空字符串）" : cellState.text;
  else if (tab === "json") body.textContent = cellState.json || "该值不是 JSON 对象 / 数组";
  else body.textContent = cellState.hex;
}
$("#cellTabs").addEventListener("click", (e) => {
  const b = e.target.closest("[data-ctab]");
  if (b) setCellTab(b.dataset.ctab);
});
$("#btnCloseCell").addEventListener("click", () => ($("#cellModal").hidden = true));
$("#btnCopyCell").addEventListener("click", () => {
  const body = $("#cellBody").textContent || "";
  copyText(body, "已复制");
});

/* ---------- 执行查询 ---------- */
function runKeywordOf(stmt) {
  const words = sqlWords(stmt);
  return words.length ? words[0] : "";
}
function isWriteSQL(stmt) {
  const w = sqlWords(stmt);
  if (!w.length) return false;
  const kw = w[0] === "(" ? "SELECT" : w[0];
  if (["SELECT", "SHOW", "DESC", "DESCRIBE", "EXPLAIN", "TABLE", "VALUES"].includes(kw)) {
    if (kw === "SELECT" && w.includes("OUTFILE")) return true;
    return false;
  }
  if (kw === "WITH") return w.some((x) => ["INSERT", "UPDATE", "DELETE", "REPLACE"].includes(x));
  return true;
}
function isDangerousSQL(stmt) {
  const w = sqlWords(stmt);
  if (!w.length) return false;
  const kw = w[0] === "(" ? "SELECT" : w[0];
  if (["DROP", "TRUNCATE"].includes(kw)) return true;
  if (["UPDATE", "DELETE"].includes(kw) && !w.includes("WHERE")) return true;
  return false;
}
function sqlWords(stmt) {
  return tokenizeSQL(stmt)
    .filter((t) => t.t === "word")
    .map((t) => t.v.toUpperCase());
}
function splitSQLText(src) {
  const out = [];
  let cur = "";
  let state = 0; // 0 normal, 1 single, 2 double, 3 backtick, 4 line comment, 5 block comment
  let delim = ";";
  let i = 0;
  const n = src.length;
  const flush = () => {
    const s = cur.trim();
    cur = "";
    if (s && sqlWords(s).length) out.push(s);
  };
  while (i < n) {
    if (state === 0 && (i === 0 || src[i - 1] === "\n") && !cur.trim()) {
      const rest = src.slice(i);
      const m = rest.match(/^[ \t]*DELIMITER[ \t]+(\S+)[ \t]*(?:\r?\n|$)/i);
      if (m) {
        delim = m[1];
        i += m[0].length;
        continue;
      }
    }
    const c = src[i];
    if (state === 0) {
      if (src.startsWith(delim, i)) {
        flush();
        i += delim.length;
        continue;
      }
      if (c === "'") { state = 1; cur += c; i++; continue; }
      if (c === '"') { state = 2; cur += c; i++; continue; }
      if (c === "`") { state = 3; cur += c; i++; continue; }
      if (c === "#") { state = 4; cur += c; i++; continue; }
      if (c === "-" && src[i + 1] === "-" && (i + 2 >= n || /[\s]/.test(src[i + 2] || ""))) {
        state = 4;
        cur += "--";
        i += 2;
        continue;
      }
      if (c === "/" && src[i + 1] === "*") { state = 5; cur += "/*"; i += 2; continue; }
      cur += c;
      i++;
    } else if (state === 1 || state === 2) {
      const q = state === 1 ? "'" : '"';
      cur += c;
      if (c === "\\" && i + 1 < n) { cur += src[i + 1]; i += 2; continue; }
      if (c === q) {
        if (src[i + 1] === q) { cur += q; i += 2; continue; }
        state = 0;
      }
      i++;
    } else if (state === 3) {
      cur += c;
      if (c === "`") {
        if (src[i + 1] === "`") { cur += "`"; i += 2; continue; }
        state = 0;
      }
      i++;
    } else if (state === 4) {
      cur += c;
      if (c === "\n") state = 0;
      i++;
    } else if (state === 5) {
      if (c === "*" && src[i + 1] === "/") { cur += "*/"; i += 2; state = 0; continue; }
      cur += c;
      i++;
    }
  }
  flush();
  return out;
}

async function runSQL(opts = {}) {
  if (state.running) return;
  const ta = $("#sql");
  const selected = !opts.sql && ta.selectionStart !== ta.selectionEnd ? ta.value.slice(ta.selectionStart, ta.selectionEnd).trim() : "";
  const sqlText = (opts.sql !== undefined ? opts.sql : selected || ta.value).trim();
  if (!sqlText) return;
  if (!state.current) {
    toast("请先在左侧选择一个连接", true);
    return;
  }
  const database = opts.database !== undefined ? opts.database : state.activeDb || state.current.database || "";
  if (!opts.skipChecks) {
    const stmts = splitSQLText(sqlText);
    if (state.readOnly) {
      const bad = stmts.find((s) => isWriteSQL(s));
      if (bad) {
        toast("只读模式：只能执行查询语句（SELECT / SHOW / DESC / EXPLAIN 等）", true);
        return;
      }
    } else {
      const dangerous = stmts.filter((s) => isDangerousSQL(s));
      if (dangerous.length) {
        const preview = dangerous.map((s, i) => `${i + 1}. ${s.slice(0, 220)}${s.length > 220 ? "…" : ""}`).join("\n");
        const ok = await askConfirm({
          title: "确认执行危险语句",
          message: `以下语句可能修改大量数据或删除对象，请确认：\n<b>${esc(preview)}</b>`,
          okLabel: "仍然执行",
          danger: true,
        });
        if (!ok) return;
      }
    }
  }
  state.running = true;
  const jobId = ++state.querySeq;
  const queryId = "q-" + Date.now().toString(36) + "-" + jobId;
  state.currentQueryId = queryId;
  const runBtn = $("#btnRun");
  const cancelBtn = $("#btnCancel");
  runBtn.disabled = true;
  cancelBtn.hidden = false;
  $("#resultMeta").innerHTML = `<span class="chip">执行中…</span><span class="more-note">点击「停止」可取消查询</span>`;
  $("#resultTabs").hidden = true;
  $("#resultBody").innerHTML = "";
  const maxRows = Math.min(5000, Math.max(1, opts.maxRows || 200));
  const preserved = opts.keepView ? { sortCol, sortDir, filterText, selectedRow } : null;
  const t0 = performance.now();
  try {
    const r = await api("/api/mysql/query", {
      connId: state.current.id,
      database,
      sql: sqlText,
      queryId,
      timeoutMs: state.timeoutMs,
      maxRows,
      readOnly: state.readOnly,
    });
    lastRun = { sql: sqlText, database, maxRows };
    const elapsed = r.durationMs != null ? r.durationMs : Math.round(performance.now() - t0);
    renderResults(r, { preserve: preserved });
    if (!opts.silentHistory) {
      addHistory(sqlText, { db: database, durationMs: elapsed, ok: true, rows: r.rows ? r.rows.length : undefined });
      const tab = activeTab();
      if (tab) {
        if (state.activeTable && database === state.activeTable.db) tab.tableKey = state.activeTable.db + "." + state.activeTable.table;
        else tab.tableKey = "";
      }
    }
  } catch (e) {
    const msg = (e && e.message) || String(e);
    if (opts.silentHistory && /已取消/.test(msg)) {
      // 静默刷新被取消：忽略
    } else {
      showQueryError(msg, sqlText);
      if (!opts.silentHistory) addHistory(sqlText, { db: database, ok: false, error: msg });
    }
  } finally {
    state.running = false;
    state.currentQueryId = "";
    runBtn.disabled = false;
    cancelBtn.hidden = true;
  }
}

$("#btnRun").addEventListener("click", () => runSQL());
$("#btnCancel").addEventListener("click", async () => {
  if (!state.currentQueryId) return;
  try {
    await api("/api/mysql/cancel", { queryId: state.currentQueryId });
    toast("正在取消查询…");
  } catch (e) {
    toast(e.message, true);
  }
});
$("#selTimeout").addEventListener("change", () => {
  state.timeoutMs = Number($("#selTimeout").value) || 60000;
  localStorage.setItem("kite.mysql.timeout", String(state.timeoutMs));
});

async function loadMoreRows() {
  if (!lastRun || state.running) return;
  const res = activeResult();
  if (!res || !res.hasMore) return;
  const nextMax = Math.min(5000, res.rows.length + 200);
  if (nextMax <= res.rows.length) return;
  await runSQL({
    sql: lastRun.sql,
    database: lastRun.database,
    maxRows: nextMax,
    keepView: true,
    silentHistory: true,
    skipChecks: true,
  });
}

/* ---------- 行编辑 ---------- */
let rowModalState = null;

function openRowModal(mode) {
  if (!currentEditable) return;
  if (state.readOnly) {
    toast("只读模式：不允许修改数据", true);
    return;
  }
  const res = activeResult();
  if (!res) return;
  const original = {};
  if (mode === "edit") {
    if (selectedRow < 0) {
      toast("请先点击结果行号选择一行", true);
      return;
    }
    res.columns.forEach((c, i) => {
      original[c] = res.rows[selectedRow][i];
    });
  }
  const info = currentEditable;
  rowModalState = { mode, info, original };
  $("#rowTitle").textContent = `${mode === "insert" ? "新增行" : "编辑行"} · ${info.db}.${info.table}`;
  $("#rowHint").textContent =
    mode === "insert"
      ? "留空的列：有默认值的会使用默认值，其余写入空字符串；要写入 NULL 请勾选 NULL。"
      : info.pkNames.length
        ? "主键列（PRI）不可修改；勾选 NULL 可写入 NULL。"
        : "该表没有主键，将按修改前的整行数据定位；勾选 NULL 可写入 NULL。";
  const wrap = $("#rowFields");
  wrap.innerHTML = info.columns
    .map((col) => {
      const exists = Object.prototype.hasOwnProperty.call(original, col.name);
      const oval = exists ? original[col.name] : null;
      const isPk = String(col.key || "").toUpperCase() === "PRI";
      const isAuto = /auto_increment/i.test(col.extra || "");
      const disabled = mode === "edit" && isPk;
      const isNull = mode === "edit" ? oval === null : isAuto;
      const text = oval === null || oval === undefined ? "" : formatCell(oval);
      const long = /text|blob|json/i.test(col.type || "") || text.length > 70;
      const nullable = String(col.nullable || "").toUpperCase() === "YES" || isAuto;
      const ctrl = long
        ? `<textarea rows="2" data-rf="${esc(col.name)}" ${disabled ? "disabled" : ""} spellcheck="false">${esc(text)}</textarea>`
        : `<input type="text" data-rf="${esc(col.name)}" value="${esc(text)}" ${disabled ? "disabled" : ""} spellcheck="false" />`;
      return `<div class="row-field" data-col="${esc(col.name)}">
        <div class="rf-label">
          <b>${esc(col.name)}${isPk ? ' <span class="mini-tag pk">PRI</span>' : ""}${isAuto ? ' <span class="mini-tag">自增</span>' : ""}</b>
          <small title="${esc(col.type)}">${esc(col.type)}${col.comment ? " · " + esc(col.comment) : ""}</small>
        </div>
        <div class="rf-input">
          ${ctrl}
          <label class="null-check" title="${nullable ? "勾选后写入 NULL" : "该列不可为空，无法写入 NULL"}"><input type="checkbox" data-null="${esc(col.name)}" ${isNull ? "checked" : ""} ${nullable && !disabled ? "" : "disabled"} />NULL</label>
        </div>
      </div>`;
    })
    .join("");
  $("#rowMsg").hidden = true;
  $("#rowModal").hidden = false;
}

function collectRowForm(mode, info, original) {
  const fields = {};
  for (const el of $$(".row-field", $("#rowFields"))) {
    const name = el.dataset.col;
    const input = el.querySelector("[data-rf]");
    const nullBox = el.querySelector("[data-null]");
    fields[name] = { value: input ? input.value : "", isNull: nullBox ? nullBox.checked : false, disabled: input ? input.disabled : false };
  }
  const values = {};
  const where = {};
  if (mode === "insert") {
    for (const col of info.columns) {
      const f = fields[col.name];
      if (!f) continue;
      const hasDefault = col.default !== null && col.default !== undefined;
      const isAuto = /auto_increment/i.test(col.extra || "");
      if (f.isNull) values[col.name] = null;
      else if (f.value === "" && (hasDefault || isAuto)) continue; // 留空使用默认值
      else values[col.name] = f.value;
    }
  } else {
    if (info.pkNames.length) {
      for (const pk of info.pkNames) {
        where[pk] = Object.prototype.hasOwnProperty.call(original, pk) ? original[pk] : null;
      }
    } else {
      for (const col of info.columns) {
        if (Object.prototype.hasOwnProperty.call(original, col.name)) where[col.name] = original[col.name];
      }
    }
    for (const col of info.columns) {
      if (info.pkNames.includes(col.name)) continue;
      const f = fields[col.name];
      if (!f) continue;
      values[col.name] = f.isNull ? null : f.value;
    }
  }
  return { values, where };
}

async function saveRow() {
  if (!rowModalState || !state.current) return;
  const { mode, info, original } = rowModalState;
  const { values, where } = collectRowForm(mode, info, original);
  if (mode === "update" && !Object.keys(values).length) {
    const m = $("#rowMsg");
    m.textContent = "没有可更新的列（主键列不可修改）";
    m.hidden = false;
    return;
  }
  const btn = $("#btnRowSave");
  btn.disabled = true;
  try {
    const body = {
      connId: state.current.id,
      database: info.db,
      table: info.table,
      action: mode === "insert" ? "insert" : "update",
      values,
      readOnly: state.readOnly,
    };
    if (mode === "edit") body.where = where;
    const r = await api("/api/mysql/row", body);
    $("#rowModal").hidden = true;
    toast(mode === "insert" ? (r.lastInsertId ? `已新增行（ID ${r.lastInsertId}）` : "已新增行") : `已更新 ${r.rowsAffected} 行`);
    await rerunAfterWrite();
  } catch (e) {
    const m = $("#rowMsg");
    m.textContent = e.message;
    m.hidden = false;
  } finally {
    btn.disabled = false;
  }
}

async function deleteSelectedRow() {
  if (!currentEditable || selectedRow < 0) return;
  if (state.readOnly) {
    toast("只读模式：不允许修改数据", true);
    return;
  }
  const res = activeResult();
  const info = currentEditable;
  const original = {};
  res.columns.forEach((c, i) => (original[c] = res.rows[selectedRow][i]));
  const where = {};
  if (info.pkNames.length) for (const pk of info.pkNames) where[pk] = original[pk];
  else for (const col of info.columns) if (Object.prototype.hasOwnProperty.call(original, col.name)) where[col.name] = original[col.name];
  const ok = await askConfirm({
    title: "删除这一行？",
    message: `表 <b>${esc(info.db)}.${esc(info.table)}</b>\n定位条件：<b>${esc(JSON.stringify(where))}</b>\n删除后无法恢复。`,
    okLabel: "删除",
    danger: true,
  });
  if (!ok) return;
  try {
    const r = await api("/api/mysql/row", {
      connId: state.current.id,
      database: info.db,
      table: info.table,
      action: "delete",
      where,
      readOnly: state.readOnly,
    });
    toast(r.rowsAffected ? `已删除 ${r.rowsAffected} 行` : "没有匹配的行（可能已被修改）");
    await rerunAfterWrite();
  } catch (e) {
    toast(e.message, true);
  }
}

async function rerunAfterWrite() {
  if (!lastRun) return;
  await runSQL({
    sql: lastRun.sql,
    database: lastRun.database,
    maxRows: lastRun.maxRows,
    keepView: true,
    silentHistory: true,
    skipChecks: true,
  });
}

$("#btnRowSave").addEventListener("click", saveRow);
$("#btnRowCancel").addEventListener("click", () => ($("#rowModal").hidden = true));
$("#btnCloseRow").addEventListener("click", () => ($("#rowModal").hidden = true));

/* ---------- 查询历史 ---------- */
const HISTORY_KEY = "kite.mysql.history";
function loadHistory() {
  try {
    const v = JSON.parse(localStorage.getItem(HISTORY_KEY) || "[]");
    if (!Array.isArray(v)) return [];
    return v
      .filter((h) => h && typeof h.sql === "string")
      .map((h) => ({
        sql: h.sql,
        db: h.db || "",
        at: Number(h.at) || Date.now(),
        durationMs: h.durationMs != null ? Number(h.durationMs) : null,
        ok: h.ok !== false,
        error: h.error || "",
        favorite: !!h.favorite,
        rows: h.rows != null ? Number(h.rows) : null,
      }));
  } catch {
    return [];
  }
}
function saveHistory(list) {
  try {
    const sorted = [...list].sort((a, b) => b.at - a.at);
    const kept = [];
    let nonFav = 0;
    for (const h of sorted) {
      if (h.favorite) kept.push(h);
      else if (nonFav < 100) {
        kept.push(h);
        nonFav++;
      }
    }
    localStorage.setItem(HISTORY_KEY, JSON.stringify(kept));
  } catch {}
}
function addHistory(sql, meta = {}) {
  const list = loadHistory();
  const now = Date.now();
  if (list.length && list[0].sql === sql) {
    list[0].at = now;
    if (meta.db !== undefined) list[0].db = meta.db;
    if (meta.ok !== undefined) {
      list[0].ok = meta.ok;
      list[0].error = meta.error || "";
    }
    if (meta.durationMs !== undefined) list[0].durationMs = meta.durationMs;
    if (meta.rows !== undefined) list[0].rows = meta.rows;
  } else {
    list.unshift({
      sql: sql.slice(0, 20000),
      db: meta.db || "",
      at: now,
      durationMs: meta.durationMs != null ? meta.durationMs : null,
      ok: meta.ok !== false,
      error: meta.error || "",
      favorite: false,
      rows: meta.rows != null ? meta.rows : null,
    });
  }
  saveHistory(list);
}

let histQuery = "";
let histMode = "all";
function renderHistory() {
  const all = loadHistory();
  const q = histQuery.trim().toLowerCase();
  const list = all.filter((h) => {
    if (histMode === "fav" && !h.favorite) return false;
    if (histMode === "ok" && !h.ok) return false;
    if (histMode === "fail" && h.ok) return false;
    if (q && !(h.sql.toLowerCase().includes(q) || (h.db || "").toLowerCase().includes(q))) return false;
    return true;
  });
  const el = $("#histList");
  if (!list.length) {
    el.innerHTML = `<div class="hist-empty">${all.length ? "没有匹配的历史记录" : "还没有查询历史，执行过的 SQL 会出现在这里"}</div>`;
    return;
  }
  el.innerHTML = list
    .map((h) => {
      const idx = all.indexOf(h);
      const meta = [];
      meta.push(`<span class="chip">${esc(h.db || "未选库")}</span>`);
      if (h.durationMs != null) meta.push(`<span class="chip">${h.durationMs} ms</span>`);
      if (h.rows != null && h.ok) meta.push(`<span class="chip">${h.rows} 行</span>`);
      meta.push(h.ok ? `<span class="chip ok">成功</span>` : `<span class="chip err">失败</span>`);
      meta.push(
        `<span class="hist-actions"><button class="fav${h.favorite ? " on" : ""}" data-hfav="${idx}" title="${h.favorite ? "取消收藏" : "收藏"}">${h.favorite ? "★" : "☆"}</button><button class="del" data-hdel="${idx}" title="删除这条">×</button></span>`,
      );
      meta.push(`<time>${new Date(h.at).toLocaleString()}</time>`);
      return `<div class="hist-item" data-hist="${idx}">
        <div class="hist-meta">${meta.join("")}</div>
        <pre class="hist-sql">${esc(h.sql)}</pre>
        ${!h.ok && h.error ? `<div class="hist-err" title="${esc(h.error)}">${esc(h.error)}</div>` : ""}
      </div>`;
    })
    .join("");
}
function openHistory() {
  renderHistory();
  $("#historyModal").hidden = false;
}
$("#btnHistory").addEventListener("click", openHistory);
$("#btnCloseHist").addEventListener("click", () => ($("#historyModal").hidden = true));
$("#histSearch").addEventListener("input", () => {
  histQuery = $("#histSearch").value;
  renderHistory();
});
$("#histFilter").addEventListener("change", () => {
  histMode = $("#histFilter").value;
  renderHistory();
});
$("#btnClearHist").addEventListener("click", async () => {
  const ok = await askConfirm({ title: "清空查询历史？", message: "将删除全部历史记录（包含收藏的 SQL）。", okLabel: "清空", danger: true });
  if (!ok) return;
  saveHistory([]);
  renderHistory();
});
$("#histList").addEventListener("click", (e) => {
  const fav = e.target.closest("[data-hfav]");
  if (fav) {
    e.stopPropagation();
    const list = loadHistory();
    const h = list[Number(fav.dataset.hfav)];
    if (!h) return;
    h.favorite = !h.favorite;
    saveHistory(list);
    renderHistory();
    return;
  }
  const del = e.target.closest("[data-hdel]");
  if (del) {
    e.stopPropagation();
    const list = loadHistory();
    const idx = Number(del.dataset.hdel);
    if (!list[idx]) return;
    list.splice(idx, 1);
    saveHistory(list);
    renderHistory();
    return;
  }
  const item = e.target.closest("[data-hist]");
  if (!item) return;
  const h = loadHistory()[Number(item.dataset.hist)];
  if (!h) return;
  setEditorSQL(h.sql, { focus: true });
  if (h.db && state.databases.includes(h.db)) {
    state.activeDb = h.db;
    updateEditorTarget();
  }
  $("#historyModal").hidden = true;
});

/* ---------- AI：流式请求 / 面板 / 动作 ---------- */
let aiStream = null;

function cleanSQLText(s) {
  let t = String(s || "").trim();
  const m = t.match(/^```[a-zA-Z]*\s*\n?([\s\S]*?)\n?```$/);
  if (m) t = m[1].trim();
  return t;
}
function aiExtractSQL(text) {
  const m = String(text || "").match(/```sql\s*([\s\S]*?)```/i) || String(text || "").match(/```\s*([\s\S]*?)```/);
  return m ? m[1].trim() : "";
}
function updateAIButtons() {
  const streaming = !!(aiStream && !aiStream.completed);
  const genBtn = $("#btnGen");
  if (genBtn) {
    genBtn.disabled = streaming;
    genBtn.textContent = streaming && aiStream.action === "generate" ? "生成中…" : "生成 SQL";
  }
  if (aiStream) $("#btnAiStop").hidden = !streaming;
}

function aiCurrentSQL() {
  const ta = $("#sql");
  if (ta.selectionStart !== ta.selectionEnd) return ta.value.slice(ta.selectionStart, ta.selectionEnd).trim();
  return ta.value.trim();
}

function applySQLToActiveTab(sql) {
  setEditorSQL(sql, { focus: true });
}

function finalizeAIStream(stream, ev) {
  if (aiStream !== stream) return;
  stream.completed = true;
  const action = stream.action;
  const modelDesc = [ev.profileName, ev.model].filter(Boolean).join(" · ");
  const used = ev.tablesUsed ? ` · 参考 ${ev.tablesUsed} 张表` : "";
  $("#aiPanelModel").textContent = (modelDesc || "模型") + used;
  $("#aiPanelBody").classList.remove("streaming");
  $("#btnAiStop").hidden = true;
  const content = ev.text !== undefined ? ev.text : stream.content;
  if (action === "generate" || action === "fix") {
    const sql = ev.sql !== undefined ? ev.sql : cleanSQLText(stream.content);
    stream.finalSql = sql || "";
    stream.content = content || stream.finalSql;
    $("#aiPanelBody").textContent = stream.finalSql || content;
    $("#btnAiCopy").hidden = false;
    $("#btnAiApply").hidden = !stream.finalSql;
    $("#btnAiRun").hidden = !stream.finalSql;
    $("#btnAiApply").textContent = "应用到编辑器";
    if (action === "generate" && stream.finalSql) {
      applySQLToActiveTab(stream.finalSql);
      toast(`已用 ${ev.model || "模型"} 生成 SQL，检查后点击执行`);
    } else if (action === "fix" && stream.finalSql) {
      toast("已生成修复后的 SQL，点击「应用并执行」");
    }
  } else {
    const text = content || stream.content;
    stream.content = text;
    $("#aiPanelBody").textContent = text;
    $("#btnAiCopy").hidden = false;
    const extracted = aiExtractSQL(text);
    if (action === "optimize" && extracted) {
      stream.finalSql = cleanSQLText(extracted);
      $("#btnAiApply").hidden = false;
      $("#btnAiRun").hidden = false;
      $("#btnAiApply").textContent = "应用建议 SQL";
    } else {
      $("#btnAiApply").hidden = true;
      $("#btnAiRun").hidden = true;
    }
  }
  updateAIButtons();
}

function failAIStream(stream, msg) {
  if (aiStream !== stream) return;
  stream.completed = true;
  $("#aiPanelBody").classList.remove("streaming");
  $("#btnAiStop").hidden = true;
  const body = $("#aiPanelBody");
  body.textContent = (body.textContent ? body.textContent + "\n\n" : "") + "生成失败：" + msg;
  $("#aiPanelModel").textContent = "失败";
  toast(msg, true);
  updateAIButtons();
}

async function runAI(opts) {
  const action = opts.action || "generate";
  if (!state.current) {
    toast("请先在左侧选择一个连接", true);
    return;
  }
  const titles = { generate: "AI 生成 SQL", explain: "解释 SQL", optimize: "优化建议", fix: "修复 SQL" };
  if (opts.prompt !== undefined) opts.prompt = String(opts.prompt).trim();
  if (opts.sql !== undefined) opts.sql = String(opts.sql).trim();

  if (action === "generate") {
    if (!opts.prompt) {
      toast("请先描述你想查什么", true);
      return;
    }
    if (!state.activeDb) {
      toast("请先在左侧点开一个数据库，选中当前库", true);
      return;
    }
  } else if (action === "explain") {
    if (!opts.sql) {
      toast("请先在编辑器中写好要解释的 SQL", true);
      return;
    }
  } else if (action === "optimize") {
    if (!opts.sql) {
      toast("请先在编辑器中写好要优化的 SQL", true);
      return;
    }
    if (!state.activeDb) {
      toast("请先在左侧选择一个数据库（优化需要结合表结构与执行计划）", true);
      return;
    }
  } else if (action === "fix") {
    if (!opts.sql || !opts.error) {
      toast("没有可修复的 SQL 或报错信息", true);
      return;
    }
  }

  if (aiStream && aiStream.controller) {
    try {
      aiStream.controller.abort();
    } catch {}
  }
  const controller = new AbortController();
  const stream = { controller, action, content: "", finalSql: "", completed: false };
  aiStream = stream;
  $("#aiPanel").hidden = false;
  $("#aiPanelTitle").textContent = titles[action];
  $("#aiPanelModel").textContent = "正在连接模型…";
  const bodyEl = $("#aiPanelBody");
  bodyEl.textContent = "";
  bodyEl.classList.add("streaming");
  $("#btnAiApply").hidden = true;
  $("#btnAiRun").hidden = true;
  $("#btnAiCopy").hidden = true;
  updateAIButtons();

  const payload = {
    connId: state.current.id,
    database: state.activeDb || (state.current.database || ""),
    model: state.modelId || "",
    action,
    stream: true,
  };
  if (opts.prompt !== undefined) payload.prompt = opts.prompt;
  if (opts.sql !== undefined) payload.sql = opts.sql;
  if (opts.error !== undefined) payload.error = opts.error;
  if (action === "fix") $("#aiPanelModel").textContent = "正在分析报错…";

  try {
    const res = await fetch("/api/mysql/generate", {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-Kite-Token": TOKEN },
      body: JSON.stringify(payload),
      signal: controller.signal,
    });
    if (!res.ok) {
      let data = null;
      try {
        data = await res.json();
      } catch {}
      throw new Error((data && data.error) || "请求失败：" + res.status);
    }
    const ctype = res.headers.get("Content-Type") || "";
    if (!ctype.includes("text/event-stream")) {
      const data = await res.json();
      if (data.error) throw new Error(data.error);
      finalizeAIStream(stream, data);
      return;
    }
    const reader = res.body.getReader();
    const decoder = new TextDecoder();
    let buf = "";
    let finished = false;
    while (!finished) {
      const { value, done } = await reader.read();
      if (done) break;
      buf += decoder.decode(value, { stream: true });
      let idx;
      while ((idx = buf.indexOf("\n\n")) >= 0) {
        const block = buf.slice(0, idx);
        buf = buf.slice(idx + 2);
        for (const line of block.split("\n")) {
          if (!line.startsWith("data:")) continue;
          let ev;
          try {
            ev = JSON.parse(line.slice(5).trim());
          } catch {
            continue;
          }
          if (aiStream !== stream) return;
          if (ev.delta) {
            stream.content += ev.delta;
            bodyEl.textContent = stream.content;
            bodyEl.scrollTop = bodyEl.scrollHeight;
          } else if (ev.error) {
            throw new Error(ev.error);
          } else if (ev.done) {
            finalizeAIStream(stream, ev);
            finished = true;
            try {
              reader.cancel();
            } catch {}
            break;
          }
        }
      }
    }
    if (!finished && aiStream === stream && !stream.completed) {
      finalizeAIStream(stream, {});
    }
  } catch (err) {
    if (err && err.name === "AbortError") {
      if (aiStream === stream) {
        stream.completed = true;
        $("#aiPanelModel").textContent = "已停止";
        bodyEl.classList.remove("streaming");
        $("#btnAiStop").hidden = true;
        if (stream.content) $("#btnAiCopy").hidden = false;
        if (stream.finalSql) {
          $("#btnAiApply").hidden = false;
          $("#btnAiRun").hidden = false;
        }
        updateAIButtons();
      }
      return;
    }
    failAIStream(stream, (err && err.message) || String(err));
  }
}

function stopAIStream() {
  if (aiStream && !aiStream.completed && aiStream.controller) {
    try {
      aiStream.controller.abort();
    } catch {}
  }
}

function runAIGenerate() {
  const prompt = $("#nl").value.trim();
  if (!prompt) {
    toast("先描述你想查什么", true);
    $("#nl").focus();
    return;
  }
  void runAI({ action: "generate", prompt });
}
function runAIFix() {
  if (!lastError || !lastError.sql) {
    toast("没有需要修复的报错", true);
    return;
  }
  void runAI({ action: "fix", sql: lastError.sql, error: lastError.error });
}

$("#btnGen").addEventListener("click", runAIGenerate);
$("#nl").addEventListener("keydown", (e) => {
  if (e.key === "Enter") {
    e.preventDefault();
    runAIGenerate();
  }
});
$("#btnAiStop").addEventListener("click", stopAIStream);
$("#btnAiClose").addEventListener("click", () => {
  stopAIStream();
  aiStream = null;
  $("#aiPanel").hidden = true;
  updateAIButtons();
});
$("#btnAiApply").addEventListener("click", () => {
  if (!aiStream || !aiStream.finalSql) return;
  applySQLToActiveTab(aiStream.finalSql);
  toast("已应用到编辑器");
});
$("#btnAiRun").addEventListener("click", () => {
  if (!aiStream || !aiStream.finalSql) return;
  const sql = aiStream.finalSql;
  applySQLToActiveTab(sql);
  aiStream = null;
  $("#aiPanel").hidden = true;
  updateAIButtons();
  void runSQL();
});
$("#btnAiCopy").addEventListener("click", () => {
  if (!aiStream) return;
  copyText(aiStream.finalSql || aiStream.content, "已复制 AI 输出");
});
$("#btnAiMenu").addEventListener("click", (e) => {
  const r = e.currentTarget.getBoundingClientRect();
  const sql = aiCurrentSQL();
  showMenu(r.left, r.bottom + 4, [
    { label: "解释当前 SQL", run: () => runAI({ action: "explain", sql }) },
    { label: "优化当前 SQL（结合 EXPLAIN）", run: () => runAI({ action: "optimize", sql }) },
    { sep: true },
    { label: "修复上次报错", disabled: !(lastError && lastError.sql), run: () => runAIFix() },
  ]);
});

/* ---------- 直接执行 SQL（管理操作用） ---------- */
async function execDirect(sql, { database, confirmMsg, danger = false, title = "确认操作", okLabel = "执行" } = {}) {
  if (!state.current) return null;
  if (state.readOnly) {
    toast("只读模式：不允许执行写操作", true);
    return null;
  }
  if (confirmMsg) {
    const ok = await askConfirm({ title, message: confirmMsg, okLabel: okLabel, danger: !!danger });
    if (!ok) return null;
  }
  try {
    return await api("/api/mysql/query", {
      connId: state.current.id,
      database: database !== undefined ? database : state.activeDb || "",
      sql,
      readOnly: state.readOnly,
    });
  } catch (e) {
    toast(e.message, true);
    return null;
  }
}

/* ---------- 库 / 表 / 对象菜单 ---------- */
function quoteIdent(s) {
  return "`" + String(s).replace(/`/g, "``") + "`";
}

function showDbMenu(db, x, y) {
  showMenu(x, y, [
    { label: "新建表…", run: () => openCreateTableModal(db) },
    {
      label: "新建查询",
      run: () => {
        state.activeDb = db;
        updateEditorTarget();
        void toggleDb(db, true);
        addTab("", db);
      },
    },
    { label: "导入 SQL / CSV…", run: () => openImportModal(db) },
    { label: "导出 SQL…", run: () => openExportModal(db) },
    { label: "刷新", run: () => refreshDb(db) },
    { sep: true },
    { label: "删除数据库…", danger: true, run: () => dropDatabase(db) },
  ]);
}

function showTableMenu(db, table, type, x, y) {
  const items = [
    { label: "查询数据", run: () => pickTable(db, table, type) },
    { label: "按条件打开…", run: () => openWhereModal(db, table, type) },
    { label: type === "view" ? "查看定义" : "查看结构", run: () => showDDL(db, table, type) },
    { label: "复制表名", run: () => copyText(table, "已复制表名") },
    { sep: true },
  ];
  if (type === "view") {
    items.push({ label: "删除视图…", danger: true, run: () => dropTable(db, table, "view") });
  } else {
    items.push({ label: "重命名…", run: () => renameTable(db, table) });
    items.push({ label: "清空表（TRUNCATE）…", danger: true, run: () => truncateTable(db, table) });
    items.push({ label: "删除表…", danger: true, run: () => dropTable(db, table, "table") });
  }
  showMenu(x, y, items);
}

function showObjectMenu(db, name, kind, x, y) {
  const routine = kind === "routine" ? (state.routines[db] || []).find((r) => r.name === name) : null;
  const objType = kind === "routine" ? (routine && routine.type === "function" ? "function" : "procedure") : kind;
  showMenu(x, y, [
    { label: "查看定义", run: () => showDDL(db, name, objType) },
    { label: "复制名称", run: () => copyText(name, "已复制名称") },
    { sep: true },
    { label: "删除…", danger: true, run: () => dropObject(db, name, objType) },
  ]);
}

async function dropDatabase(db) {
  const typed = await askPrompt({
    title: "删除数据库",
    label: `请输入数据库名「${db}」以确认`,
    placeholder: db,
    hint: "将删除该数据库及其中所有表与数据，不可恢复。",
    okLabel: "删除",
  });
  if (typed === null) return;
  if (typed !== db) {
    toast("数据库名不一致，已取消", true);
    return;
  }
  const r = await execDirect(`DROP DATABASE ${quoteIdent(db)}`, { database: "", danger: true, title: "确认删除数据库", confirmMsg: `将删除数据库 <b>${esc(db)}</b> 及其所有数据，不可恢复。`, okLabel: "删除" });
  if (r) {
    toast(`已删除数据库 ${db}`);
    state.expanded.delete(db);
    delete state.tables[db];
    if (state.activeDb === db) state.activeDb = "";
    await refreshTree();
  }
}

async function createDatabase() {
  if (!state.current) {
    toast("请先连接数据库", true);
    return;
  }
  if (state.readOnly) {
    toast("只读模式：不允许创建数据库", true);
    return;
  }
  const name = await askPrompt({ title: "新建数据库", label: "数据库名称", placeholder: "例如：my_app", hint: "默认字符集 utf8mb4。", okLabel: "创建" });
  if (!name) return;
  const r = await execDirect(`CREATE DATABASE ${quoteIdent(name)} DEFAULT CHARACTER SET utf8mb4`, { database: "" });
  if (r) {
    toast(`已创建数据库 ${name}`);
    await refreshTree();
  }
}

async function renameTable(db, table) {
  const next = await askPrompt({ title: "重命名表", label: "新表名", value: table, placeholder: "新表名", okLabel: "重命名" });
  if (!next || next === table) return;
  const r = await execDirect(`RENAME TABLE ${quoteIdent(db)}.${quoteIdent(table)} TO ${quoteIdent(db)}.${quoteIdent(next)}`, { database: db, confirmMsg: `将表 <b>${esc(table)}</b> 重命名为 <b>${esc(next)}</b>。`, okLabel: "重命名" });
  if (r) {
    toast(`已重命名为 ${next}`);
    const key = db + "." + table;
    const newKey = db + "." + next;
    if (state.expandedTables.has(key)) {
      state.expandedTables.delete(key);
      state.expandedTables.add(newKey);
    }
    if (state.activeTable && state.activeTable.db === db && state.activeTable.table === table) state.activeTable.table = next;
    await refreshDb(db);
    updateEditorTarget();
  }
}

async function truncateTable(db, table) {
  const r = await execDirect(`TRUNCATE TABLE ${quoteIdent(db)}.${quoteIdent(table)}`, {
    database: db,
    danger: true,
    title: "清空表",
    confirmMsg: `将清空表 <b>${esc(db)}.${esc(table)}</b> 的全部数据（不可恢复）。`,
    okLabel: "清空",
  });
  if (r) {
    toast(`已清空表 ${table}`);
    await refreshDb(db);
    if (state.activeTable && state.activeTable.db === db && state.activeTable.table === table) await rerunAfterWrite();
  }
}

async function dropTable(db, table, type) {
  const label = type === "view" ? "视图" : "表";
  const r = await execDirect(`DROP ${type === "view" ? "VIEW" : "TABLE"} ${quoteIdent(db)}.${quoteIdent(table)}`, {
    database: db,
    danger: true,
    title: `删除${label}`,
    confirmMsg: `将删除${label} <b>${esc(db)}.${esc(table)}</b>${type === "view" ? "" : " 及其中的全部数据"}，不可恢复。`,
    okLabel: "删除",
  });
  if (r) {
    toast(`已删除${label} ${table}`);
    const key = db + "." + table;
    state.expandedTables.delete(key);
    delete state.columns[key];
    if (state.activeTable && state.activeTable.db === db && state.activeTable.table === table) {
      state.activeTable = null;
      updateEditorTarget();
    }
    await refreshDb(db);
  }
}

async function dropObject(db, name, objType) {
  const kw = { procedure: "PROCEDURE", function: "FUNCTION", trigger: "TRIGGER", event: "EVENT" }[objType];
  if (!kw) return;
  const scope = objType === "trigger" || objType === "event" ? quoteIdent(db) + "." + quoteIdent(name) : quoteIdent(db) + "." + quoteIdent(name);
  const r = await execDirect(`DROP ${kw} ${scope}`, {
    database: db,
    danger: true,
    title: "删除对象",
    confirmMsg: `将删除 <b>${esc(objType)} ${esc(name)}</b>，不可恢复。`,
    okLabel: "删除",
  });
  if (r) {
    toast(`已删除 ${name}`);
    await refreshDb(db);
  }
}

/* ---------- 按条件打开 ---------- */
let whereTarget = null;
function openWhereModal(db, table, type = "table") {
  if (!state.current) return;
  whereTarget = { db, table, type };
  $("#whereTitle").textContent = `按条件打开 · ${db}.${table}`;
  $("#whereInput").value = "";
  $("#whereOrder").value = "";
  $("#whereLimit").value = 100;
  updateWherePreview();
  $("#whereModal").hidden = false;
  setTimeout(() => $("#whereInput").focus(), 40);
}
function updateWherePreview() {
  if (!whereTarget) return;
  const { db, table } = whereTarget;
  let sql = `SELECT * FROM ${quoteIdent(db)}.${quoteIdent(table)}`;
  const w = $("#whereInput").value.trim();
  if (w) sql += `\nWHERE ${w}`;
  const o = $("#whereOrder").value.trim();
  if (o) sql += `\nORDER BY ${o}`;
  const l = Number($("#whereLimit").value);
  if (l > 0) sql += `\nLIMIT ${Math.floor(l)}`;
  sql += ";";
  $("#wherePreview").textContent = sql;
}
$("#whereInput").addEventListener("input", updateWherePreview);
$("#whereOrder").addEventListener("input", updateWherePreview);
$("#whereLimit").addEventListener("input", updateWherePreview);
["#whereInput", "#whereOrder", "#whereLimit"].forEach((sel) =>
  $(sel).addEventListener("keydown", (e) => {
    if (e.key === "Enter") {
      e.preventDefault();
      runWhere();
    }
  }),
);
async function runWhere() {
  if (!whereTarget) return;
  const { db, table, type } = whereTarget;
  const sql = $("#wherePreview").textContent.trim();
  $("#whereModal").hidden = true;
  state.activeDb = db;
  state.activeTable = { db, table, type };
  state.expandedTables.add(db + "." + table);
  setEditorSQL(sql);
  const tab = activeTab();
  if (tab) {
    tab.title = table;
    tab.tableKey = db + "." + table;
    renderTabs();
  }
  updateEditorTarget();
  renderTree();
  await runSQL({ tableKey: db + "." + table });
}
$("#btnWhereRun").addEventListener("click", runWhere);
$("#btnWhereCancel").addEventListener("click", () => ($("#whereModal").hidden = true));
$("#btnCloseWhere").addEventListener("click", () => ($("#whereModal").hidden = true));

/* ---------- 表结构 / 索引弹窗 ---------- */
let currentStruct = null;
let currentStructTab = "cols";
let colFormMode = "add";

function setStructTab(tab) {
  currentStructTab = tab;
  for (const b of $$("#structTabs .seg-tab")) b.classList.toggle("active", b.dataset.stab === tab);
  $("#stabCols").hidden = tab !== "cols";
  $("#stabIndexes").hidden = tab !== "indexes";
  $("#stabDdl").hidden = tab !== "ddl";
}

async function fetchStruct(db, table, type) {
  const [ddlRes, colRes] = await Promise.all([
    api("/api/mysql/ddl", { connId: state.current.id, database: db, table, tableType: type }),
    type === "table" || type === "view"
      ? api("/api/mysql/columns", { connId: state.current.id, database: db, table })
      : Promise.resolve({ columns: [] }),
  ]);
  const cols = colRes.columns || [];
  const indexMap = new Map();
  for (const row of ddlRes.indexes || []) {
    const name = row.key_name;
    if (!name) continue;
    if (!indexMap.has(name))
      indexMap.set(name, { name, unique: String(row.non_unique) === "0", primary: name === "PRIMARY", columns: [] });
    indexMap.get(name).columns.push({ seq: Number(row.seq_in_index) || 0, col: row.column_name });
  }
  const indexes = Array.from(indexMap.values()).map((ix) => ({
    ...ix,
    columns: ix.columns.sort((a, b) => a.seq - b.seq),
  }));
  return { db, table, type, ddl: ddlRes.ddl || "", columns: cols, indexes };
}

function renderStructColumns() {
  if (!currentStruct) return;
  const canEdit = currentStruct.type === "table" && !state.readOnly;
  const rows = currentStruct.columns || [];
  if (!rows.length) {
    $("#structColsBody").innerHTML = `<tr><td colspan="7" class="muted">没有列信息</td></tr>`;
    return;
  }
  $("#structColsBody").innerHTML = rows
    .map((c) => {
      const isPk = String(c.key || "").toUpperCase() === "PRI";
      const def = c.default === null || c.default === undefined ? '<span class="muted">NULL</span>' : esc(formatCell(c.default));
      const extra = [c.extra, c.key && c.key !== "PRI" ? c.key : ""].filter(Boolean).join(" ");
      return `<tr>
        <td class="mono">${esc(c.name)} ${isPk ? '<span class="mini-tag pk">PRI</span>' : ""}</td>
        <td class="mono">${esc(c.type)}</td>
        <td>${String(c.nullable || "").toUpperCase() === "YES" ? "YES" : "NO"}</td>
        <td class="mono">${def}</td>
        <td>${esc(extra)}</td>
        <td title="${esc(c.comment || "")}">${esc(c.comment || "")}</td>
        <td class="actions">${canEdit ? `<button class="icon-btn" data-editcol="${esc(c.name)}" title="修改列">${ICON_EDIT}</button><button class="icon-btn danger" data-delcol="${esc(c.name)}" title="删除列">${ICON_TRASH}</button>` : ""}</td>
      </tr>`;
    })
    .join("");
}

function renderStructIndexes() {
  if (!currentStruct) return;
  const canEdit = currentStruct.type === "table" && !state.readOnly;
  const rows = currentStruct.indexes || [];
  if (!rows.length) {
    $("#structIdxBody").innerHTML = `<tr><td colspan="4" class="muted">没有索引</td></tr>`;
    return;
  }
  $("#structIdxBody").innerHTML = rows
    .map(
      (ix) => `<tr>
      <td class="mono">${esc(ix.name)} ${ix.primary ? '<span class="mini-tag pk">PRIMARY</span>' : ix.unique ? '<span class="mini-tag uniq">UNIQUE</span>' : ""}</td>
      <td>${ix.primary ? "主键" : ix.unique ? "唯一索引" : "普通索引"}</td>
      <td class="mono">${esc(ix.columns.map((c) => c.col).join(", "))}</td>
      <td class="actions">${canEdit && !ix.primary ? `<button class="icon-btn danger" data-delidx="${esc(ix.name)}" title="删除索引">${ICON_TRASH}</button>` : ""}</td>
    </tr>`,
    )
    .join("");
}

function renderStructModal(st, preferTab) {
  currentStruct = st;
  const typeName = { table: "表结构", view: "视图定义", procedure: "存储过程", function: "函数", trigger: "触发器", event: "事件" }[st.type] || "对象定义";
  $("#ddlTitle").textContent = `${st.db}.${st.table} · ${typeName}`;
  $("#ddlBody").textContent = st.ddl || "(空)";
  const isTable = st.type === "table";
  $("#structTabs").hidden = !isTable;
  const canEdit = isTable && !state.readOnly;
  $("#btnAddCol").hidden = !canEdit;
  $("#btnAddIdx").hidden = !canEdit;
  $("#structColsHint").textContent = !isTable ? "只有表支持查看与编辑列" : state.readOnly ? "只读模式：不可修改结构" : "";
  $("#structIdxHint").textContent = isTable ? (state.readOnly ? "只读模式：不可修改索引" : "") : "只有表有索引";
  $("#colForm").hidden = true;
  $("#idxForm").hidden = true;
  renderStructColumns();
  renderStructIndexes();
  if (!isTable) {
    setStructTab("ddl");
  } else {
    setStructTab(preferTab === "indexes" || preferTab === "ddl" ? preferTab : "cols");
  }
  $("#ddlModal").hidden = false;
}

async function showDDL(db, table, type = "table") {
  if (!state.current) return;
  try {
    const st = await fetchStruct(db, table, type);
    renderStructModal(st, type === "table" ? "cols" : "ddl");
  } catch (e) {
    toast(e.message, true);
  }
}
async function reloadStruct(preferTab) {
  const st = currentStruct;
  if (!st) return;
  try {
    const fresh = await fetchStruct(st.db, st.table, st.type);
    renderStructModal(fresh, preferTab || currentStructTab);
  } catch (e) {
    toast(e.message, true);
  }
}

$("#structTabs").addEventListener("click", (e) => {
  const b = e.target.closest("[data-stab]");
  if (!b || !currentStruct || currentStruct.type !== "table") return;
  setStructTab(b.dataset.stab);
});
$("#btnCloseDDL").addEventListener("click", () => ($("#ddlModal").hidden = true));
$("#btnCopyDDL").addEventListener("click", () => copyText($("#ddlBody").textContent || "", "已复制 DDL"));

function openColForm(mode, col) {
  if (!currentStruct) return;
  colFormMode = mode;
  const c = col || { name: "", type: "", nullable: "YES", key: "", default: null, extra: "", comment: "" };
  $("#colFormTitle").textContent = mode === "add" ? "添加列" : `修改列 · ${c.name}`;
  $("#cfName").value = c.name || "";
  $("#cfName").disabled = mode === "edit";
  $("#cfType").value = c.type || "";
  $("#cfNotNull").checked = String(c.nullable || "YES").toUpperCase() === "NO" || /auto_increment/i.test(c.extra || "");
  const hasDef = c.default !== null && c.default !== undefined;
  $("#cfHasDefault").checked = hasDef;
  $("#cfDefault").value = hasDef ? formatCell(c.default) : "";
  $("#cfDefault").disabled = !hasDef;
  $("#cfAutoInc").checked = /auto_increment/i.test(c.extra || "");
  $("#cfAutoInc").disabled = mode === "edit";
  $("#cfPrimary").checked = String(c.key || "").toUpperCase() === "PRI";
  $("#cfPrimaryWrap").hidden = mode === "edit";
  $("#cfComment").value = c.comment || "";
  $("#idxForm").hidden = true;
  $("#colForm").hidden = false;
  $("#cfPrimary").disabled = false;
  if (mode === "add") $("#cfName").focus();
  else $("#cfType").focus();
}

$("#btnAddCol").addEventListener("click", () => openColForm("add"));
$("#btnColCancel").addEventListener("click", () => ($("#colForm").hidden = true));
$("#cfAutoInc").addEventListener("change", () => {
  if ($("#cfAutoInc").checked) {
    $("#cfNotNull").checked = true;
    if (colFormMode === "add") $("#cfPrimary").checked = true;
  }
});
$("#cfPrimary").addEventListener("change", () => {
  if ($("#cfPrimary").checked) $("#cfNotNull").checked = true;
  else if (colFormMode === "add") $("#cfAutoInc").checked = false;
});
$("#cfHasDefault").addEventListener("change", () => {
  $("#cfDefault").disabled = !$("#cfHasDefault").checked;
  if ($("#cfHasDefault").checked) $("#cfDefault").focus();
});

$("#btnColSave").addEventListener("click", async () => {
  if (!currentStruct) return;
  const name = $("#cfName").value.trim();
  const type = $("#cfType").value.trim();
  if (!name) {
    toast("请填写列名", true);
    return;
  }
  if (!type) {
    toast("请填写类型", true);
    return;
  }
  const def = {
    name,
    type,
    notNull: $("#cfNotNull").checked,
    hasDefault: $("#cfHasDefault").checked,
    default: $("#cfDefault").value.trim(),
    autoIncrement: $("#cfAutoInc").checked,
    primary: colFormMode === "add" && $("#cfPrimary").checked,
    comment: $("#cfComment").value.trim(),
  };
  const btn = $("#btnColSave");
  btn.disabled = true;
  try {
    await api("/api/mysql/alter-table", {
      connId: state.current.id,
      database: currentStruct.db,
      table: currentStruct.table,
      action: colFormMode === "add" ? "add-column" : "modify-column",
      column: def,
      readOnly: state.readOnly,
    });
    $("#colForm").hidden = true;
    toast(colFormMode === "add" ? `已添加列 ${name}` : `已修改列 ${name}`);
    await refreshDb(currentStruct.db);
    await reloadStruct("cols");
  } catch (e) {
    toast(e.message, true);
  } finally {
    btn.disabled = false;
  }
});

$("#structColsBody").addEventListener("click", async (e) => {
  if (!currentStruct) return;
  const edit = e.target.closest("[data-editcol]");
  if (edit) {
    const col = currentStruct.columns.find((c) => c.name === edit.dataset.editcol);
    if (col) openColForm("edit", col);
    return;
  }
  const del = e.target.closest("[data-delcol]");
  if (del) {
    const name = del.dataset.delcol;
    const ok = await askConfirm({
      title: "删除列？",
      message: `将从表 <b>${esc(currentStruct.db)}.${esc(currentStruct.table)}</b> 删除列 <b>${esc(name)}</b>，该列数据会永久丢失。`,
      okLabel: "删除列",
      danger: true,
    });
    if (!ok) return;
    try {
      await api("/api/mysql/alter-table", {
        connId: state.current.id,
        database: currentStruct.db,
        table: currentStruct.table,
        action: "drop-column",
        columnName: name,
        readOnly: state.readOnly,
      });
      toast(`已删除列 ${name}`);
      await refreshDb(currentStruct.db);
      await reloadStruct("cols");
    } catch (err) {
      toast(err.message, true);
    }
  }
});

$("#btnAddIdx").addEventListener("click", () => {
  $("#idxFormTitle").textContent = "添加索引";
  $("#ifName").value = "";
  $("#ifColumns").value = "";
  $("#ifUnique").checked = false;
  $("#colForm").hidden = true;
  $("#idxForm").hidden = false;
  $("#ifColumns").focus();
});
$("#btnIdxCancel").addEventListener("click", () => ($("#idxForm").hidden = true));
$("#btnIdxSave").addEventListener("click", async () => {
  if (!currentStruct) return;
  const cols = $("#ifColumns")
    .value.split(/[,\s]+/)
    .map((s) => s.trim())
    .filter(Boolean);
  if (!cols.length) {
    toast("请填写索引列（逗号分隔）", true);
    return;
  }
  const btn = $("#btnIdxSave");
  btn.disabled = true;
  try {
    await api("/api/mysql/alter-table", {
      connId: state.current.id,
      database: currentStruct.db,
      table: currentStruct.table,
      action: "add-index",
      indexName: $("#ifName").value.trim(),
      indexColumns: cols,
      unique: $("#ifUnique").checked,
      readOnly: state.readOnly,
    });
    $("#idxForm").hidden = true;
    toast("已添加索引");
    await refreshDb(currentStruct.db);
    await reloadStruct("indexes");
  } catch (e) {
    toast(e.message, true);
  } finally {
    btn.disabled = false;
  }
});
$("#structIdxBody").addEventListener("click", async (e) => {
  const del = e.target.closest("[data-delidx]");
  if (!del || !currentStruct) return;
  const name = del.dataset.delidx;
  const ok = await askConfirm({ title: "删除索引？", message: `将删除表 <b>${esc(currentStruct.table)}</b> 的索引 <b>${esc(name)}</b>。`, okLabel: "删除索引", danger: true });
  if (!ok) return;
  try {
    await api("/api/mysql/alter-table", {
      connId: state.current.id,
      database: currentStruct.db,
      table: currentStruct.table,
      action: "drop-index",
      indexName: name,
      readOnly: state.readOnly,
    });
    toast(`已删除索引 ${name}`);
    await refreshDb(currentStruct.db);
    await reloadStruct("indexes");
  } catch (err) {
    toast(err.message, true);
  }
});

/* ---------- 新建表 ---------- */
let ctState = null;
function newCtRow(patch = {}) {
  return { name: "", type: "VARCHAR(64)", notNull: false, primary: false, autoIncrement: false, default: "", comment: "", ...patch };
}
function openCreateTableModal(db) {
  if (!state.current) {
    toast("请先连接数据库", true);
    return;
  }
  if (state.readOnly) {
    toast("只读模式：不允许建表", true);
    return;
  }
  const target = db || state.activeDb || state.current.database || "";
  if (!target) {
    toast("请先在左侧点开一个数据库", true);
    return;
  }
  ctState = {
    db: target,
    rows: [
      newCtRow({ name: "id", type: "INT", notNull: true, primary: true, autoIncrement: true }),
      newCtRow({ name: "name", type: "VARCHAR(64)", notNull: true }),
    ],
  };
  $("#ctTitle").textContent = `新建表 · ${target}`;
  $("#ctName").value = "";
  $("#ctEngine").value = "InnoDB";
  $("#ctCharset").value = "utf8mb4";
  $("#ctMsg").hidden = true;
  renderCtRows();
  $("#createTableModal").hidden = false;
  setTimeout(() => $("#ctName").focus(), 40);
}
function renderCtRows() {
  if (!ctState) return;
  $("#ctColumns").innerHTML = ctState.rows
    .map(
      (r, i) => `<tr data-cti="${i}">
      <td><input type="text" class="col-name" data-ctf="name" value="${esc(r.name)}" placeholder="列名" spellcheck="false" /></td>
      <td><input type="text" class="col-type" data-ctf="type" list="colTypeList" value="${esc(r.type)}" spellcheck="false" /></td>
      <td><input type="text" class="col-default" data-ctf="default" value="${esc(r.default)}" placeholder="默认值" spellcheck="false" /></td>
      <td><input type="checkbox" data-ctf="notNull" ${r.notNull ? "checked" : ""} title="NOT NULL" /></td>
      <td><input type="checkbox" data-ctf="primary" ${r.primary ? "checked" : ""} title="主键" /></td>
      <td><input type="checkbox" data-ctf="autoIncrement" ${r.autoIncrement ? "checked" : ""} title="自增" /></td>
      <td><input type="text" class="col-comment" data-ctf="comment" value="${esc(r.comment)}" placeholder="注释" spellcheck="false" /></td>
      <td class="rem"><button class="icon-btn danger" type="button" data-ctdel title="移除列">×</button></td>
    </tr>`,
    )
    .join("");
}
$("#ctColumns").addEventListener("input", (e) => {
  const tr = e.target.closest("tr[data-cti]");
  if (!tr || !ctState) return;
  const f = e.target.dataset.ctf;
  if (!f) return;
  const row = ctState.rows[Number(tr.dataset.cti)];
  if (!row) return;
  if (e.target.type === "checkbox") {
    row[f] = e.target.checked;
    if (f === "autoIncrement" && row.autoIncrement) {
      row.primary = true;
      row.notNull = true;
    }
    if (f === "primary") {
      if (row.primary) row.notNull = true;
      else row.autoIncrement = false;
    }
    renderCtRows();
  } else {
    row[f] = e.target.value;
  }
});
$("#ctColumns").addEventListener("click", (e) => {
  const del = e.target.closest("[data-ctdel]");
  if (!del || !ctState) return;
  const tr = del.closest("tr[data-cti]");
  if (!tr) return;
  if (ctState.rows.length <= 1) {
    toast("至少保留一列", true);
    return;
  }
  ctState.rows.splice(Number(tr.dataset.cti), 1);
  renderCtRows();
});
$("#btnCtAddCol").addEventListener("click", () => {
  if (!ctState) return;
  ctState.rows.push(newCtRow());
  renderCtRows();
  const inputs = $$("#ctColumns .col-name");
  if (inputs.length) inputs[inputs.length - 1].focus();
});
$("#btnCtCancel").addEventListener("click", () => ($("#createTableModal").hidden = true));
$("#btnCloseCt").addEventListener("click", () => ($("#createTableModal").hidden = true));
function showCtMsg(text) {
  const m = $("#ctMsg");
  m.textContent = text;
  m.classList.add("error-text");
  m.hidden = false;
}
$("#btnCtSave").addEventListener("click", async () => {
  if (!ctState || !state.current) return;
  const name = $("#ctName").value.trim();
  if (!name) {
    showCtMsg("请填写表名");
    return;
  }
  const rows = ctState.rows.filter((r) => r.name.trim() !== "");
  if (!rows.length) {
    showCtMsg("请至少填写一个列名");
    return;
  }
  const seen = new Set();
  for (const r of rows) {
    const n = r.name.trim();
    if (seen.has(n)) {
      showCtMsg("列名重复：" + n);
      return;
    }
    seen.add(n);
    if (!r.type.trim()) {
      showCtMsg(`列 ${n} 缺少类型`);
      return;
    }
    if (r.autoIncrement && !r.primary) {
      showCtMsg(`列 ${n} 设置了自增，必须同时设为主键`);
      return;
    }
  }
  const payload = {
    connId: state.current.id,
    database: ctState.db,
    name,
    engine: $("#ctEngine").value,
    charset: $("#ctCharset").value,
    columns: rows.map((r) => ({
      name: r.name.trim(),
      type: r.type.trim(),
      notNull: r.notNull,
      primary: r.primary,
      autoIncrement: r.autoIncrement,
      hasDefault: r.default.trim() !== "",
      default: r.default.trim(),
      comment: r.comment.trim(),
    })),
  };
  const btn = $("#btnCtSave");
  btn.disabled = true;
  try {
    await api("/api/mysql/create-table", payload);
    $("#createTableModal").hidden = true;
    toast(`已创建表 ${ctState.db}.${name}`);
    state.expanded.add(ctState.db);
    await refreshDb(ctState.db);
    renderTree();
  } catch (e) {
    showCtMsg(e.message);
  } finally {
    btn.disabled = false;
  }
});

/* ---------- 导入 ---------- */
function fillDbSelect(sel, prefer) {
  const el = $(sel);
  const dbs = state.databases.length ? state.databases : prefer ? [prefer] : [];
  el.innerHTML = dbs.map((d) => `<option value="${esc(d)}">${esc(d)}</option>`).join("");
  if (prefer && dbs.includes(prefer)) el.value = prefer;
  else if (dbs.length) el.value = dbs[0];
}
function updateImportModeUI() {
  const csv = $("#impMode").value === "csv";
  $("#impSqlPane").hidden = csv;
  $("#impCsvPane").hidden = !csv;
  $("#importMsg").hidden = true;
}
function importMsg(text, kind) {
  const el = $("#importMsg");
  el.textContent = text;
  el.className = "import-msg " + (kind || "ok");
  el.hidden = false;
}
async function fillCsvTableList(db) {
  const dl = $("#csvTableList");
  if (!db) {
    dl.innerHTML = "";
    return;
  }
  if (!state.tables[db]) {
    try {
      const obj = await api("/api/mysql/objects", { connId: state.current.id, database: db });
      dl.innerHTML = (obj.tables || []).map((t) => `<option value="${esc(t.name)}"></option>`).join("");
      return;
    } catch {
      dl.innerHTML = "";
      return;
    }
  }
  dl.innerHTML = (state.tables[db] || []).map((t) => `<option value="${esc(t.name)}"></option>`).join("");
}
function openImportModal(db) {
  if (!state.current) {
    toast("请先连接数据库", true);
    return;
  }
  const prefer = db || state.activeDb || state.current.database || "";
  fillDbSelect("#impDb", prefer);
  $("#impMode").value = "sql";
  $("#importSql").value = "";
  $("#csvTable").value = "";
  $("#csvText").value = "";
  $("#csvInfo").textContent = "";
  $("#importFileInfo").textContent = "";
  $("#impFile").value = "";
  $("#csvFile").value = "";
  $("#csvHeader").checked = true;
  $("#csvFile").value = "";
  updateImportModeUI();
  fillCsvTableList($("#impDb").value);
  $("#importModal").hidden = false;
}
$("#btnImport").addEventListener("click", () => openImportModal(""));
$("#btnCloseImport").addEventListener("click", () => ($("#importModal").hidden = true));
$("#impMode").addEventListener("change", updateImportModeUI);
$("#impDb").addEventListener("change", () => fillCsvTableList($("#impDb").value));
$("#impFile").addEventListener("change", async () => {
  const f = $("#impFile").files && $("#impFile").files[0];
  if (!f) return;
  if (f.size > 10 * 1024 * 1024) {
    toast("文件过大（上限 10MB）", true);
    return;
  }
  const text = await f.text();
  $("#importSql").value = text;
  $("#importFileInfo").textContent = `${f.name} · ${(f.size / 1024).toFixed(1)} KB`;
});

function parseDelimited(text, delim) {
  const rows = [];
  let row = [];
  let cell = "";
  let inQuotes = false;
  let i = 0;
  const n = text.length;
  while (i < n) {
    const c = text[i];
    if (inQuotes) {
      if (c === '"') {
        if (text[i + 1] === '"') {
          cell += '"';
          i += 2;
          continue;
        }
        inQuotes = false;
        i++;
        continue;
      }
      cell += c;
      i++;
      continue;
    }
    if (c === '"' && cell === "") {
      inQuotes = true;
      i++;
      continue;
    }
    if (c === delim) {
      row.push(cell);
      cell = "";
      i++;
      continue;
    }
    if (c === "\r") {
      i++;
      continue;
    }
    if (c === "\n") {
      row.push(cell);
      rows.push(row);
      row = [];
      cell = "";
      i++;
      continue;
    }
    cell += c;
    i++;
  }
  if (cell !== "" || row.length) {
    row.push(cell);
    rows.push(row);
  }
  // 去掉末尾空行
  while (rows.length && rows[rows.length - 1].every((x) => x === "")) rows.pop();
  return rows;
}

function detectDelimiter(text) {
  const firstLine = (text.split(/\r?\n/)[0] || "");
  let inQ = false;
  let tabs = 0,
    commas = 0,
    semis = 0;
  for (const ch of firstLine) {
    if (ch === '"') inQ = !inQ;
    else if (!inQ) {
      if (ch === "\t") tabs++;
      else if (ch === ",") commas++;
      else if (ch === ";") semis++;
    }
  }
  if (tabs >= commas && tabs >= semis && tabs > 0) return "\t";
  if (semis > commas) return ";";
  return ",";
}

function updateCsvInfo() {
  const text = $("#csvText").value.trim();
  const info = $("#csvInfo");
  if (!text) {
    info.textContent = "";
    return;
  }
  const delim = detectDelimiter(text);
  const rows = parseDelimited(text, delim);
  if (!rows.length) {
    info.textContent = "";
    return;
  }
  const cols = rows[0] ? rows[0].length : 0;
  const dataRows = $("#csvHeader").checked ? rows.length - 1 : rows.length;
  info.textContent = `识别到分隔符「${delim === "\t" ? "Tab" : delim}」，${Math.max(0, dataRows)} 行数据，${cols} 列${$("#csvHeader").checked ? "（首行将作为列名）" : ""}。空单元格按空字符串写入；要写 NULL 可留空后手动编辑。`;
}
$("#csvFile").addEventListener("change", async () => {
  const f = $("#csvFile").files && $("#csvFile").files[0];
  if (!f) return;
  if (f.size > 20 * 1024 * 1024) {
    toast("CSV 文件过大（上限 20MB）", true);
    return;
  }
  const text = await f.text();
  $("#csvText").value = text;
  updateCsvInfo();
});
$("#csvText").addEventListener("input", updateCsvInfo);
$("#csvHeader").addEventListener("change", updateCsvInfo);

$("#btnImportRun").addEventListener("click", async () => {
  if (!state.current) return;
  const sql = $("#importSql").value.trim();
  const db = $("#impDb").value;
  if (!db) {
    importMsg("请选择目标数据库", "err");
    return;
  }
  if (!sql) {
    importMsg("请选择 .sql 文件或粘贴 SQL 脚本", "err");
    return;
  }
  const btn = $("#btnImportRun");
  btn.disabled = true;
  importMsg("正在导入脚本…", "info");
  try {
    const r = await api("/api/mysql/import", { connId: state.current.id, database: db, sql, readOnly: state.readOnly });
    if (r.error) {
      importMsg(`导入中止：第 ${r.failedIndex} / ${r.total} 条语句失败\n错误：${r.error}\n语句：${r.statement || ""}\n已成功执行 ${r.executed} 条（耗时 ${r.durationMs} ms）`, "err");
    } else {
      importMsg(`导入完成：已执行 ${r.executed} / ${r.total} 条语句，耗时 ${r.durationMs} ms`, "ok");
      toast("SQL 脚本导入完成");
    }
    await refreshDb(db);
  } catch (e) {
    importMsg("导入失败：" + e.message, "err");
  } finally {
    btn.disabled = false;
  }
});

$("#btnCsvRun").addEventListener("click", async () => {
  if (!state.current) return;
  const db = $("#impDb").value;
  const table = $("#csvTable").value.trim();
  const text = $("#csvText").value.trim();
  if (!db) {
    importMsg("请选择目标数据库", "err");
    return;
  }
  if (!table) {
    importMsg("请填写目标表名", "err");
    return;
  }
  if (!text) {
    importMsg("请选择 CSV 文件或粘贴 CSV 内容", "err");
    return;
  }
  if (!$("#csvHeader").checked) {
    importMsg("请勾选「首行是表头」，用表头作为列名", "err");
    return;
  }
  const delim = detectDelimiter(text);
  const parsed = parseDelimited(text, delim);
  const columns = (parsed[0] || []).map((c) => c.trim());
  const dataRows = parsed.slice(1).filter((r) => r.some((c) => c !== ""));
  if (!columns.length || columns.some((c) => !c)) {
    importMsg("表头存在空列名，请检查首行", "err");
    return;
  }
  if (!dataRows.length) {
    importMsg("没有可导入的数据行", "err");
    return;
  }
  const badIdx = dataRows.findIndex((r) => r.length !== columns.length);
  if (badIdx >= 0) {
    importMsg(`第 ${badIdx + 2} 行的列数（${dataRows[badIdx].length}）与表头（${columns.length}）不一致，请检查`, "err");
    return;
  }
  const btn = $("#btnCsvRun");
  btn.disabled = true;
  importMsg(`正在导入 ${dataRows.length} 行数据…`, "info");
  try {
    const r = await api("/api/mysql/import-rows", {
      connId: state.current.id,
      database: db,
      table,
      columns,
      rows: dataRows,
      readOnly: state.readOnly,
    });
    importMsg(`导入完成：已写入 ${r.inserted} 行到 ${table}（${r.batches} 批，耗时 ${r.durationMs} ms）`, "ok");
    toast(`已导入 ${r.inserted} 行`);
    await refreshDb(db);
  } catch (e) {
    importMsg("CSV 导入失败：" + e.message, "err");
  } finally {
    btn.disabled = false;
  }
});

/* ---------- 导出 SQL ---------- */
function openExportModal(db) {
  if (!state.current) {
    toast("请先连接数据库", true);
    return;
  }
  if (!state.databases.length) {
    toast("还没有可导出的数据库", true);
    return;
  }
  const prefer = db || state.activeDb || state.current.database || "";
  fillDbSelect("#expDb", prefer);
  if (!$("#expDb").value) {
    toast("请先选择一个数据库", true);
    return;
  }
  $("#expTables").value = "";
  $("#expData").checked = true;
  $("#expDrop").checked = true;
  $("#expInfo").textContent = "生成 .sql 文件并自动下载（最多导出 10 万行 / 16MB）。";
  $("#exportModal").hidden = false;
}
$("#btnExport").addEventListener("click", () => openExportModal(""));
$("#btnCloseExport").addEventListener("click", () => ($("#exportModal").hidden = true));
$("#btnCloseExport2").addEventListener("click", () => ($("#exportModal").hidden = true));
$("#btnExpRun").addEventListener("click", async () => {
  if (!state.current) return;
  const db = $("#expDb").value;
  if (!db) {
    toast("请选择数据库", true);
    return;
  }
  const tables = $("#expTables")
    .value.split(/[,\s]+/)
    .map((s) => s.trim())
    .filter(Boolean);
  const btn = $("#btnExpRun");
  btn.disabled = true;
  $("#expInfo").textContent = "正在生成导出文件…";
  try {
    const r = await api("/api/mysql/export", {
      connId: state.current.id,
      database: db,
      tables,
      withData: $("#expData").checked,
      withDrop: $("#expDrop").checked,
    });
    downloadFile(`kite-${db}-${tsStamp()}.sql`, r.sql, "text/plain;charset=utf-8");
    $("#expInfo").textContent = `已生成并下载：${r.tables} 张表 · ${r.rows} 行 · ${(r.sql.length / 1024).toFixed(1)} KB${r.truncated ? "（内容超过上限，已截断）" : ""}`;
    toast("已生成导出文件");
  } catch (e) {
    $("#expInfo").textContent = "导出失败：" + e.message;
    toast(e.message, true);
  } finally {
    btn.disabled = false;
  }
});

/* ---------- 服务器状态 / 进程 ---------- */
let statusResult = null;
let procList = [];
let statusTab = "overview";

function formatUptime(sec) {
  const s = Number(sec) || 0;
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (d > 0) return `${d} 天 ${h} 小时 ${m} 分`;
  if (h > 0) return `${h} 小时 ${m} 分`;
  return `${m} 分 ${s % 60} 秒`;
}
function formatBytes(n) {
  const v = Number(n) || 0;
  if (v < 1024) return v + " B";
  if (v < 1024 * 1024) return (v / 1024).toFixed(1) + " KB";
  if (v < 1024 * 1024 * 1024) return (v / 1024 / 1024).toFixed(1) + " MB";
  return (v / 1024 / 1024 / 1024).toFixed(2) + " GB";
}

function setStatusTab(tab) {
  statusTab = tab;
  for (const b of $$("#statusTabs .seg-tab")) b.classList.toggle("active", b.dataset.ntab === tab);
  $("#ntabOverview").hidden = tab !== "overview";
  $("#ntabDbs").hidden = tab !== "dbs";
  $("#ntabProcs").hidden = tab !== "procs";
}

function renderStatusPanes() {
  if (!statusResult) return;
  setStatusTab(statusTab);
  const sv = statusResult.server || {};
  const st = statusResult.status || {};
  const kv = (label, val, wide) => `<div class="kv-item${wide ? " wide" : ""}"><small>${esc(label)}</small><b title="${esc(val)}">${esc(val)}</b></div>`;
  const metric = (label, val) => `<div class="metric"><small>${esc(label)}</small><b>${esc(val)}</b></div>`;
  const ro = String(sv.is_read_only ?? "0") === "1" ? "是（read_only）" : "否";
  $("#ntabOverview").innerHTML = `
    <div class="status-section-title">服务器信息</div>
    <div class="kv-grid">
      ${kv("版本", sv.version || "")}
      ${kv("当前用户", sv.conn_user || "")}
      ${kv("字符集", (sv.charset || "") + (sv.collation ? " / " + sv.collation : ""))}
      ${kv("时区", (sv.tz || "") + (sv.system_tz ? "（系统 " + sv.system_tz + "）" : ""))}
      ${kv("只读实例", ro)}
      ${kv("最大连接数", sv.max_connections != null ? String(sv.max_connections) : "")}
      ${kv("lower_case_table_names", sv.lctn != null ? String(sv.lctn) : "")}
      ${kv("端口", sv.port != null ? String(sv.port) : "")}
      ${kv("sql_mode", sv.sql_mode || "（空）", true)}
    </div>
    <div class="status-section-title">运行指标</div>
    <div class="metric-row">
      ${metric("运行时长", formatUptime(st.Uptime))}
      ${metric("当前连接", st.Threads_connected || "0")}
      ${metric("活跃线程", st.Threads_running || "0")}
      ${metric("慢查询", st.Slow_queries || "0")}
      ${metric("总查询", st.Questions || st.Queries || "0")}
      ${metric("SELECT", st.Com_select || "0")}
      ${metric("INSERT / UPDATE", (st.Com_insert || "0") + " / " + (st.Com_update || "0"))}
      ${metric("DELETE", st.Com_delete || "0")}
      ${metric("接收流量", formatBytes(st.Bytes_received))}
      ${metric("发送流量", formatBytes(st.Bytes_sent))}
      ${metric("连接总数", st.Connections || "0")}
      ${metric("异常中断", st.Aborted_connects || "0")}
    </div>
    <div class="status-section-title">权限（SHOW GRANTS）</div>
    <pre class="grants-box">${esc((statusResult.grants || []).join("\n") || "（无）")}</pre>`;

  const dbs = statusResult.databases || [];
  $("#ntabDbs").innerHTML = dbs.length
    ? `<table class="mini-grid"><thead><tr><th>数据库</th><th>对象数</th><th>占用空间</th></tr></thead><tbody>
      ${dbs.map((d) => `<tr><td class="mono">${esc(d.name)}</td><td>${esc(d.tables ?? "")}</td><td>${d.size_mb != null ? esc(String(d.size_mb)) + " MB" : "-"}</td></tr>`).join("")}
    </tbody></table>`
    : `<div class="status-loading">没有数据库统计信息</div>`;

  const procs = procList || [];
  $("#ntabProcs").innerHTML = `
    <div class="proc-toolbar"><span>共 ${procs.length} 个会话</span><span class="spacer"></span><span>终止会话会中断该连接上正在执行的语句</span></div>
    ${
      procs.length
        ? `<table class="mini-grid proc-table"><thead><tr><th>ID</th><th>用户</th><th>主机</th><th>库</th><th>命令</th><th>耗时</th><th>状态</th><th>SQL</th><th></th></tr></thead><tbody>
      ${procs
        .map((p) => {
          const pid = Number(p.id) || 0;
          const idle = String(p.command || "").toLowerCase() === "sleep";
          return `<tr>
            <td class="mono">${esc(pid)}</td>
            <td>${esc(p.user || "")}</td>
            <td title="${esc(p.host || "")}">${esc(p.host || "")}</td>
            <td>${esc(p.db || "")}</td>
            <td>${esc(p.command || "")}</td>
            <td>${esc(p.time != null ? String(p.time) + "s" : "")}</td>
            <td title="${esc(p.state || "")}">${esc(p.state || "")}</td>
            <td><span class="proc-info" title="${esc(p.info || "")}">${esc(p.info || "")}</span></td>
            <td class="actions">${pid > 0 ? `<button class="btn ghost small danger" data-killpid="${pid}" title="${idle ? "该会话正在空闲（Sleep）" : "终止该会话"}">终止</button>` : ""}</td>
          </tr>`;
        })
        .join("")}
    </tbody></table>`
        : `<div class="status-loading">没有进程信息</div>`
    }`;
}

async function loadStatus() {
  if (!state.current) return;
  $("#ntabOverview").innerHTML = `<div class="status-loading">加载中…</div>`;
  $("#ntabDbs").innerHTML = `<div class="status-loading">加载中…</div>`;
  $("#ntabProcs").innerHTML = `<div class="status-loading">加载中…</div>`;
  try {
    const [st, pl] = await Promise.all([
      api("/api/mysql/status", { connId: state.current.id }),
      api("/api/mysql/processlist", { connId: state.current.id }),
    ]);
    statusResult = st;
    procList = pl.processes || [];
    renderStatusPanes();
  } catch (e) {
    statusResult = null;
    $("#ntabOverview").innerHTML = `<div class="sql-error">${esc(e.message)}</div>`;
    $("#ntabDbs").innerHTML = "";
    $("#ntabProcs").innerHTML = "";
    toast(e.message, true);
  }
}

function openStatusModal() {
  if (!state.current) {
    toast("请先连接数据库", true);
    return;
  }
  statusResult = null;
  procList = [];
  statusTab = "overview";
  $("#statusTitle").textContent = `服务器状态 · ${state.current.name}`;
  setStatusTab("overview");
  $("#statusModal").hidden = false;
  void loadStatus();
}
$("#btnStatus").addEventListener("click", () => {
  if (!$("#statusModal").hidden) {
    $("#statusModal").hidden = true;
    return;
  }
  openStatusModal();
});
$("#btnCloseStatus").addEventListener("click", () => ($("#statusModal").hidden = true));
$("#btnStatusRefresh").addEventListener("click", () => void loadStatus());
$("#statusTabs").addEventListener("click", (e) => {
  const b = e.target.closest("[data-ntab]");
  if (b) setStatusTab(b.dataset.ntab);
});
$("#ntabProcs").addEventListener("click", async (e) => {
  const kill = e.target.closest("[data-killpid]");
  if (!kill || !state.current) return;
  const pid = Number(kill.dataset.killpid);
  const ok = await askConfirm({
    title: `终止会话 #${pid}？`,
    message: `将断开进程 <b>#${pid}</b>，该连接上正在执行的语句会被中断。`,
    okLabel: "终止会话",
    danger: true,
  });
  if (!ok) return;
  try {
    await api("/api/mysql/kill", { connId: state.current.id, processId: pid });
    toast(`已终止会话 #${pid}`);
    await loadStatus();
  } catch (err) {
    toast(err.message, true);
  }
});

/* ---------- 连接编辑 / 模型选择 ---------- */
function openConnModal(c) {
  editingId = c ? c.id : null;
  $("#connModalTitle").textContent = c ? "编辑连接" : "新建连接";
  $("#fName").value = c ? c.name : "";
  $("#fHost").value = c ? c.host : "127.0.0.1";
  $("#fPort").value = c ? c.port : 3306;
  $("#fUser").value = c ? c.user : "root";
  $("#fPass").value = "";
  $("#fPass").placeholder = c && c.hasPassword ? "已保存（留空表示不修改）" : "留空表示无密码";
  $("#fDb").value = c ? c.database || "" : "";
  $("#fTls").value = c ? c.tls || "" : "";
  $("#fSshHost").value = c ? c.sshHost || "" : "";
  $("#fSshPort").value = c && c.sshPort ? c.sshPort : 22;
  $("#fSshUser").value = c ? c.sshUser || "" : "";
  $("#fSshPass").value = "";
  $("#fSshPass").placeholder = c && c.hasSshPassword ? "已保存（留空表示不修改）" : "留空表示无密码 / 用私钥";
  $("#fSshKey").value = c ? c.sshKeyPath || "" : "";
  $("#fDefaultReadOnly").checked = c ? !!c.readOnly : false;
  $("#sshBox").open = !!(c && (c.sshHost || c.hasSshPassword || c.sshKeyPath));
  $("#connModal").hidden = false;
  setTimeout(() => $("#fName").focus(), 30);
}
function closeConnModal() {
  $("#connModal").hidden = true;
}
function collectConnForm() {
  return {
    id: editingId || "",
    name: $("#fName").value.trim(),
    host: $("#fHost").value.trim() || "127.0.0.1",
    port: Number($("#fPort").value) || 3306,
    user: $("#fUser").value.trim(),
    password: $("#fPass").value,
    database: $("#fDb").value.trim(),
    tls: $("#fTls").value,
    sshHost: $("#fSshHost").value.trim(),
    sshPort: Number($("#fSshPort").value) || 22,
    sshUser: $("#fSshUser").value.trim(),
    sshPassword: $("#fSshPass").value,
    sshKeyPath: $("#fSshKey").value.trim(),
    readOnly: $("#fDefaultReadOnly").checked,
  };
}
async function saveConn() {
  const payload = collectConnForm();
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
      state.readOnly = !!r.conn.readOnly;
      updateReadOnlyUI();
      setConnState(r.conn.host + ":" + r.conn.port, true);
      renderConns();
      updateEditorTarget();
    }
    toast("已保存");
  } catch (e) {
    toast(e.message, true);
  }
}
async function testConn() {
  const payload = collectConnForm();
  payload.connId = payload.id;
  try {
    await api("/api/mysql/test", payload);
    toast(payload.sshHost ? "SSH 隧道连接成功" : "连接成功");
  } catch (e) {
    toast(e.message, true);
  }
}
async function removeConn(id) {
  const ok = await askConfirm({ title: "删除连接？", message: "只删除本地保存的连接配置，不会影响数据库本身。", okLabel: "删除", danger: true });
  if (!ok) return;
  try {
    await api("/api/mysql/conns?id=" + encodeURIComponent(id), undefined, "DELETE");
    if (state.current && state.current.id === id) {
      state.current = null;
      state.databases = [];
      state.tables = {};
      state.routines = {};
      state.triggers = {};
      state.events = {};
      state.columns = {};
      state.expanded = new Set();
      state.expandedTables = new Set();
      state.activeTable = null;
      state.activeDb = "";
      lastResults = [];
      currentEditable = null;
      setConnState("未连接", false);
      $("#editorTarget").textContent = "选择连接后执行 SQL";
      renderTree();
      $("#resultMeta").innerHTML = `<span class="muted">查询结果</span>`;
      $("#resultBody").innerHTML = RESULT_EMPTY;
      $("#resultTabs").hidden = true;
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
      models.map((m) => opt(m.id, m.name, m.model, existed && sel === m.id)).join("");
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
    void removeConn(del.dataset.del);
    return;
  }
  const li = e.target.closest(".conn-item");
  if (li) void selectConn(state.conns.find((c) => c.id === li.dataset.id));
});
$("#btnNewConn").addEventListener("click", () => openConnModal(null));
$("#btnSaveConn").addEventListener("click", saveConn);
$("#btnTestConn").addEventListener("click", testConn);
$("#btnCancelConn").addEventListener("click", closeConnModal);
$("#btnCloseConn").addEventListener("click", closeConnModal);
$("#btnWelcomeNew").addEventListener("click", () => openConnModal(null));
$("#btnWelcomeModel").addEventListener("click", openModelModal);
$("#btnModel").addEventListener("click", openModelModal);
$("#btnSaveModel").addEventListener("click", saveModel);
$("#btnCancelModel").addEventListener("click", () => ($("#modelModal").hidden = true));
$("#btnCloseModel").addEventListener("click", () => ($("#modelModal").hidden = true));

$("#btnReadOnly").addEventListener("click", () => {
  state.readOnly = !state.readOnly;
  updateReadOnlyUI();
  toast(state.readOnly ? "已开启只读模式：拒绝一切写语句" : "已关闭只读模式");
  if (lastResults.length) renderActiveResult();
});
$("#btnFormat").addEventListener("click", formatEditorSQL);
$("#btnRefreshTree").addEventListener("click", () => void refreshTree());
$("#btnNewDb").addEventListener("click", createDatabase);

/* 弹窗通用关闭：点击遮罩关闭？保持显式按钮关闭，避免误触（点击外部不关） */

/* Escape 关闭最上层弹窗 */
const MODAL_CLOSE_ORDER = [
  "#cellModal",
  "#whereModal",
  "#rowModal",
  "#createTableModal",
  "#importModal",
  "#exportModal",
  "#statusModal",
  "#ddlModal",
  "#historyModal",
  "#modelModal",
  "#connModal",
];
document.addEventListener("keydown", (e) => {
  if (e.key !== "Escape") return;
  if (!ctxMenuEl.hidden) {
    hideMenu();
    return;
  }
  if (!acEl.hidden) {
    hideAutocomplete();
    return;
  }
  if (confirmResolve) {
    confirmResolve(false);
    return;
  }
  if (promptResolve) {
    promptResolve(null);
    return;
  }
  for (const sel of MODAL_CLOSE_ORDER) {
    const m = $(sel);
    if (m && !m.hidden) {
      m.hidden = true;
      break;
    }
  }
});

/* ---------- 初始化 ---------- */
function initEditorDatalist() {
  $("#colTypeList").innerHTML = COLUMN_TYPES.map((t) => `<option value="${esc(t)}"></option>`).join("");
}

function init() {
  measureEditorMetrics();
  initEditorDatalist();
  loadStoredTabs();
  renderTabs();
  $("#sql").value = activeTab() ? activeTab().sql : "";
  updateEditor();
  const timeoutSel = $("#selTimeout");
  if ([...timeoutSel.options].some((o) => o.value === String(state.timeoutMs))) timeoutSel.value = String(state.timeoutMs);
  else timeoutSel.value = "60000";
  updateReadOnlyUI();
  updateEditorTarget();
  updateWelcome();
  updateAIButtons();
  void loadConns();
}
init();
