import { events, Launcher } from "./mygo";
import type { Command } from "./mygo";

const input = document.querySelector<HTMLInputElement>("#q")!;
const home = document.querySelector<HTMLElement>("#home")!;
const resultsWrap = document.querySelector<HTMLElement>("#resultsWrap")!;
const list = document.querySelector<HTMLUListElement>("#results")!;
const empty = document.querySelector<HTMLDivElement>("#empty")!;
const result = document.querySelector<HTMLPreElement>("#result")!;
const hotkey = document.querySelector<HTMLDivElement>("#hotkey")!;
const bgLayer = document.querySelector<HTMLDivElement>("#kite-bg")!;
const cmdPanel = document.querySelector<HTMLDivElement>("#cmdPanel")!;

type CmdCandidate = {
  namespace: string;
  label: string;
  hint: string;
  group: string;
  usageCount: number;
  alphaKey: string;
  source: string;
  kind?: string;
  authService?: string;
};
type ResolvedInput = {
  mode: string;
  namespace?: string;
  query?: string;
  hint?: string;
  message?: string;
  authRequired?: string;
  authExpired?: boolean;
  candidates: CmdCandidate[];
};
type CmdState = { mode: string; res: ResolvedInput; items: CmdCandidate[]; index: number; raw: string };
let cmdState: CmdState | null = null;
let refreshSeq = 0;
let refreshTimer: number | undefined;
let pendingAuth = "";

type LauncherAppearance = { opacity?: number; wallpaper?: string; customUrl?: string };

function applyAppearance(a: LauncherAppearance | null | undefined) {
  if (!a) return;
  const wp = typeof a.wallpaper === "string" ? a.wallpaper : "";
  if (wp) {
    bgLayer.dataset.wp = wp;
    if (wp === "custom" && a.customUrl) {
      bgLayer.style.setProperty("--wp-custom", `url("${a.customUrl}")`);
    } else {
      bgLayer.style.removeProperty("--wp-custom");
    }
  } else {
    delete bgLayer.dataset.wp;
    bgLayer.style.removeProperty("--wp-custom");
  }
}
(window as unknown as { __kiteApplyAppearance?: (a: LauncherAppearance) => void }).__kiteApplyAppearance = applyAppearance;

Launcher.appearance()
  .then((raw) => {
    try {
      applyAppearance(JSON.parse(raw) as LauncherAppearance);
    } catch {}
  })
  .catch(() => {});

const ICONS: Record<string, string> = {
  spark:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3l1.8 5.2L19 10l-5.2 1.8L12 17l-1.8-5.2L5 10l5.2-1.8z"/><path d="M19 15l.8 2.2L22 18l-2.2.8L19 21l-.8-2.2L16 18l2.2-.8z"/></svg>',
  llm:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3l1.8 5.2L19 10l-5.2 1.8L12 17l-1.8-5.2L5 10l5.2-1.8z"/><path d="M19 15l.8 2.2L22 18l-2.2.8L19 21l-.8-2.2L16 18l2.2-.8z"/></svg>',
  clock:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="8.5"/><path d="M12 7.5V12l3 2"/></svg>',
  info:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="8.5"/><path d="M12 11v5"/><circle cx="12" cy="8" r=".6" fill="currentColor"/></svg>',
  puzzle:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M10 4a2.2 2.2 0 1 1 4 0v1h3a1 1 0 0 1 1 1v3h1a2.2 2.2 0 1 1 0 4h-1v3a1 1 0 0 1-1 1h-3v-1a2.2 2.2 0 1 0-4 0v1H7a1 1 0 0 1-1-1v-3H5a2.2 2.2 0 1 1 0-4h1V6a1 1 0 0 1 1-1h3z"/></svg>',
  app:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="4" y="4" width="7" height="7" rx="1.5"/><rect x="13" y="4" width="7" height="7" rx="1.5"/><rect x="4" y="13" width="7" height="7" rx="1.5"/><rect x="13" y="13" width="7" height="7" rx="1.5"/></svg>',
  db:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><ellipse cx="12" cy="5.5" rx="7.5" ry="3"/><path d="M4.5 5.5v6c0 1.7 3.4 3 7.5 3s7.5-1.3 7.5-3v-6"/><path d="M4.5 11.5v6c0 1.7 3.4 3 7.5 3s7.5-1.3 7.5-3v-6"/></svg>',
  zap:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M13 3 5 13.5h5L10 21l8-10.5h-5z"/></svg>',
  calc:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="5" y="3" width="14" height="18" rx="2.5"/><path d="M8.5 7.5h7"/><path d="M8.5 12h.01M12 12h.01M15.5 12h.01M8.5 16h.01M12 16h.01M15.5 16h.01"/></svg>',
  globe:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="8.5"/><path d="M3.5 12h17M12 3.5c2.6 2.4 4 5.3 4 8.5s-1.4 6.1-4 8.5c-2.6-2.4-4-5.3-4-8.5s1.4-6.1 4-8.5z"/></svg>',
  settings:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.7 1.7 0 0 0 .3 1.9l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.9-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 1 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.9.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.9 1.7 1.7 0 0 0-1.5-1H3a2 2 0 1 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.9l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.9.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 1 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.9-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.9V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 1 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z"/></svg>',
  docker:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="10.5" width="4" height="4" rx="0.6"/><rect x="8" y="10.5" width="4" height="4" rx="0.6"/><rect x="13" y="10.5" width="4" height="4" rx="0.6"/><rect x="8" y="5.8" width="4" height="4" rx="0.6"/><path d="M2 15.5c2.2 2.6 6 3.6 10.2 3.3 4.3-.3 7-2.2 8.8-5.2-1.3-.7-2.7-.7-3.8-.3-.3-1.4-1.1-2.4-2.1-3.1"/></svg>',
};

const esc = (s: string) =>
  s.replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]!);

function highlight(text: string, q: string): string {
  if (!q) return esc(text);
  const i = text.toLowerCase().indexOf(q);
  if (i < 0) return esc(text);
  return esc(text.slice(0, i)) + "<mark>" + esc(text.slice(i, i + q.length)) + "</mark>" + esc(text.slice(i + q.length));
}

let commands: Command[] = [];
let selected = 0;

type Indexed = { c: Command; i: number };

function glyphHTML(c: Command): string {
  if (c.iconUrl) return `<img class="glyph-img" src="${esc(c.iconUrl)}" alt="" draggable="false" />`;
  if (c.image) return `<img class="glyph-img app-img" src="${esc(c.image)}" alt="" draggable="false" />`;
  return ICONS[c.icon || "spark"] ?? ICONS.spark ?? "";
}

function paint() {
  if (input.value.trim() === "") paintHome();
  else paintList(input.value.trim());
}

// ---------- 首页：分区图标网格 ----------
function tileHTML(c: Command, i: number): string {
  const icon = c.icon || "spark";
  const hasImg = !!(c.iconUrl || c.image);
  const isApp = !c.iconUrl && !!c.image;
  const cls = `tile-ic ic-${esc(icon)}${hasImg ? " has-img" : ""}${isApp ? " is-app" : ""}`;
  return `<button type="button" class="tile${i === selected ? " active" : ""}" data-i="${i}" title="${esc(c.title)}${c.subtitle ? " · " + esc(c.subtitle) : ""}">
    <span class="${cls}">${glyphHTML(c)}</span>
    <span class="tile-tx">${esc(c.title)}</span>
  </button>`;
}

function fillSection(secId: string, tilesId: string, items: Indexed[]) {
  (document.getElementById(secId) as HTMLElement).hidden = items.length === 0;
  (document.getElementById(tilesId) as HTMLElement).innerHTML = items.map((x) => tileHTML(x.c, x.i)).join("");
}

function paintHome() {
  home.hidden = false;
  resultsWrap.hidden = true;
  const indexed: Indexed[] = commands.map((c, i) => ({ c, i }));
  const recent = indexed.filter((x) => x.c.kind === "recent");
  const pinned = indexed.filter((x) => x.c.kind === "pinned");
  const tools = indexed.filter((x) => x.c.kind !== "recent" && x.c.kind !== "pinned");
  fillSection("secRecent", "tilesRecent", recent);
  fillSection("secPinned", "tilesPinned", pinned);
  fillSection("secTools", "tilesTools", tools);
  updateSelection();
}

// ---------- 搜索结果：列表 ----------
function paintList(rawQ: string) {
  home.hidden = true;
  resultsWrap.hidden = false;
  if (!commands.length) {
    list.innerHTML = "";
    empty.hidden = false;
    return;
  }
  empty.hidden = true;
  const q = rawQ.toLowerCase();
  list.innerHTML = commands
    .map((c, i) => {
      const kind = c.kind || "cmd";
      return `<li class="item${i === selected ? " active" : ""}" data-i="${i}" style="animation-delay:${Math.min(i, 12) * 12}ms">
        <span class="glyph icon-${esc(c.icon || "")}">${glyphHTML(c)}</span>
        <span class="text">
          <span class="title">${highlight(c.title, q)}</span>
          <span class="sub">${esc(c.subtitle)}</span>
        </span>
        <span class="tag">${KIND_LABEL[kind] || "命令"}</span>
        <span class="enter">↵</span>
      </li>`;
    })
    .join("");
  updateSelection();
}

const KIND_LABEL: Record<string, string> = {
  recent: "最近使用",
  cmd: "命令",
  plugin: "插件",
  app: "本机应用",
  web: "网页",
};

function activeRoot(): HTMLElement {
  return home.hidden ? list : home;
}

function updateSelection() {
  const root = activeRoot();
  for (const el of root.querySelectorAll<HTMLElement>(".tile, .item")) {
    const on = Number(el.dataset.i) === selected;
    el.classList.toggle("active", on);
    if (on) el.scrollIntoView({ block: "nearest" });
  }
}

function selectIndex(i: number) {
  if (i === selected || Number.isNaN(i)) return;
  selected = i;
  updateSelection();
}

function move(delta: number) {
  if (!commands.length) return;
  selected = (selected + delta + commands.length) % commands.length;
  updateSelection();
}

async function refresh(q: string) {
  const seq = ++refreshSeq;
  result.hidden = true;
  pendingAuth = "";
  if (q.trim() === "") {
    cmdState = null;
    paintCmd();
    const list = await Launcher.search("");
    if (seq !== refreshSeq) return;
    commands = list;
    selected = 0;
    paint();
    return;
  }
  let resolved: ResolvedInput | null = null;
  try {
    resolved = JSON.parse(await Launcher.resolve(q)) as ResolvedInput;
  } catch {
    resolved = null;
  }
  if (seq !== refreshSeq) return;
  if (resolved && resolved.mode !== "normal") {
    if (resolved.mode === "content") {
      // 内容感知候选与普通搜索结果并集展示
      const list = await Launcher.search(q);
      if (seq !== refreshSeq) return;
      commands = list;
      selected = 0;
      cmdState = { mode: "content", res: resolved, items: resolved.candidates || [], index: 0, raw: q };
      paintList(q);
      paintCmd();
      return;
    }
    cmdState = { mode: resolved.mode, res: resolved, items: resolved.candidates || [], index: 0, raw: q };
    commands = [];
    selected = 0;
    home.hidden = true;
    resultsWrap.hidden = true;
    paintCmd();
    return;
  }
  cmdState = null;
  paintCmd();
  const list = await Launcher.search(q);
  if (seq !== refreshSeq) return;
  commands = list;
  selected = 0;
  paint();
}

async function run(id: string) {
  result.hidden = false;
  result.textContent = await Launcher.run(id);
}

/* ---------- 命令模式补全下拉（design.md §3） ---------- */

function candidateListHTML(items: CmdCandidate[], index: number): string {
  let lastGroup = "";
  let html = "";
  items.forEach((c, i) => {
    if (c.group && c.group !== lastGroup) {
      lastGroup = c.group;
      html += `<div class="cmd-group">${c.group === "common" ? "常用" : "全部"}</div>`;
    }
    const isAuth = c.kind === "auth";
    const nsLabel = isAuth ? "授权" : ">" + esc(c.namespace);
    html += `<button type="button" class="cmd-item${i === index ? " active" : ""}${isAuth ? " is-auth" : ""}" data-i="${i}">
      <span class="cmd-item-label">${esc(c.label)}</span>
      <span class="cmd-item-hint">${esc(c.hint)}</span>
      <span class="cmd-item-ns">${nsLabel}</span>
    </button>`;
  });
  return html;
}

function paintCmd() {
  if (!cmdState) {
    cmdPanel.hidden = true;
    cmdPanel.innerHTML = "";
    cmdPanel.classList.remove("compact");
    return;
  }
  const st = cmdState;
  const res = st.res;
  cmdPanel.hidden = false;
  cmdPanel.classList.toggle("compact", st.mode === "content");
  let html = "";
  if (st.mode === "args") {
    html += `<div class="cmd-args-head"><span class="cmd-ns">&gt;${esc(res.namespace || "")}:</span><span class="cmd-hint">${esc(res.hint || "")}</span></div>`;
    if (res.message) html += `<div class="cmd-msg warn">${esc(res.message)}</div>`;
    html += candidateListHTML(st.items, st.index);
  } else if (st.mode === "complete") {
    if (res.message) html += `<div class="cmd-msg">${esc(res.message)}</div>`;
    html += candidateListHTML(st.items, st.index);
  } else {
    html += `<div class="cmd-msg">检测到内容，按 ↵ 用命令处理 · ${esc(st.raw.trim().slice(0, 60))}</div>`;
    html += candidateListHTML(st.items, st.index);
  }
  cmdPanel.innerHTML = html;
  const active = cmdPanel.querySelector<HTMLElement>(".cmd-item.active");
  if (active) active.scrollIntoView({ block: "nearest" });
}

function moveCmd(delta: number) {
  if (!cmdState || !cmdState.items.length) return;
  const n = cmdState.items.length;
  cmdState.index = (cmdState.index + delta + n) % n;
  paintCmd();
}

function completeNamespace(ns: string) {
  input.value = ">" + ns + ":";
  const end = input.value.length;
  input.focus();
  input.setSelectionRange(end, end);
  void refresh(input.value);
}

async function executeCommand(namespace: string, query: string) {
  result.hidden = false;
  pendingAuth = "";
  result.textContent = `正在执行 >${namespace}:${query}…`;
  try {
    const raw = await Launcher.executeCommand(namespace, query);
    const out = JSON.parse(raw) as {
      ok?: boolean;
      error?: string;
      authRequired?: string;
      authExpired?: boolean;
      result?: { title?: string; text?: string };
    };
    if (out.ok) {
      const r = out.result || {};
      result.textContent = (r.title ? r.title + "\n\n" : "") + (r.text || "（无输出）");
    } else {
      result.textContent = "执行失败：" + (out.error || "未知错误");
      if (out.authRequired) {
        pendingAuth = out.authRequired;
        result.textContent += `\n\n点击此处或按 Enter 打开浏览器重新授权 ${out.authRequired}`;
      }
    }
  } catch (e) {
    result.textContent = "执行失败：" + String(e);
  }
}

async function authorize(service: string) {
  result.hidden = false;
  pendingAuth = "";
  result.textContent = `正在打开浏览器授权 ${service}…`;
  try {
    const raw = await Launcher.startAuth(service);
    const out = JSON.parse(raw) as { ok?: boolean; error?: string };
    if (!out.ok) {
      result.textContent = "授权失败：" + (out.error || "未知错误");
      return;
    }
    result.hidden = true;
    await refresh(input.value);
  } catch (e) {
    result.textContent = "授权失败：" + String(e);
  }
}

async function activateCommandItem() {
  if (!cmdState) return;
  const st = cmdState;
  if (st.mode === "complete") {
    const c = st.items[st.index];
    if (!c) return;
    if (c.kind === "auth") {
      await authorize(c.authService || st.res.authRequired || "gitlab");
      return;
    }
    completeNamespace(c.namespace);
    return;
  }
  if (st.mode === "content") {
    const c = st.items[st.index];
    if (!c) return;
    await executeCommand(c.namespace, st.raw.trim());
    return;
  }
  if (st.mode === "args") {
    const c = st.items[st.index];
    if (c && c.kind === "auth") {
      await authorize(c.authService || st.res.authRequired || "gitlab");
      return;
    }
    if (st.res.authRequired) {
      await authorize(st.res.authRequired);
      return;
    }
    await executeCommand(st.res.namespace || "", st.res.query || "");
  }
}

// ---------- 首页交互 ----------
home.addEventListener("mousemove", (e) => {
  const tile = (e.target as HTMLElement).closest<HTMLElement>(".tile");
  if (tile) selectIndex(Number(tile.dataset.i));
});

home.addEventListener("click", (e) => {
  const tile = (e.target as HTMLElement).closest<HTMLElement>(".tile");
  if (!tile) return;
  selected = Number(tile.dataset.i);
  updateSelection();
  const c = commands[selected];
  if (c) void run(c.id);
});

home.addEventListener("contextmenu", (e) => {
  const tile = (e.target as HTMLElement).closest<HTMLElement>(".tile");
  if (!tile) return;
  e.preventDefault();
  const c = commands[Number(tile.dataset.i)];
  if (!c) return;
  void Launcher.togglePin(c.id).then(() => refresh(input.value));
});

// ---------- 列表交互 ----------
list.addEventListener("mousemove", (e) => {
  const li = (e.target as HTMLElement).closest<HTMLElement>(".item");
  if (li) selectIndex(Number(li.dataset.i));
});

list.addEventListener("click", (e) => {
  const li = (e.target as HTMLElement).closest<HTMLElement>(".item");
  if (!li) return;
  selected = Number(li.dataset.i);
  const c = commands[selected];
  if (c) void run(c.id);
});

// 输入防抖 40ms（design.md §3.7）：Go 侧解析是纯内存操作，防抖主要用于减少桥接调用
input.addEventListener("input", () => {
  if (refreshTimer !== undefined) clearTimeout(refreshTimer);
  refreshTimer = window.setTimeout(() => {
    refreshTimer = undefined;
    void refresh(input.value);
  }, 40);
});

cmdPanel.addEventListener("mousemove", (e) => {
  const item = (e.target as HTMLElement).closest<HTMLElement>(".cmd-item");
  if (!item || !cmdState) return;
  const i = Number(item.dataset.i);
  if (!Number.isNaN(i) && i !== cmdState.index) {
    cmdState.index = i;
    paintCmd();
  }
});

cmdPanel.addEventListener("click", (e) => {
  const item = (e.target as HTMLElement).closest<HTMLElement>(".cmd-item");
  if (!item || !cmdState) return;
  cmdState.index = Number(item.dataset.i);
  void activateCommandItem();
});

result.addEventListener("click", () => {
  if (!pendingAuth) return;
  const svc = pendingAuth;
  pendingAuth = "";
  void authorize(svc);
});

input.addEventListener("keydown", (e) => {
  if (e.key === "ArrowDown") {
    if (cmdState && cmdState.items.length) {
      moveCmd(1);
    } else {
      move(1);
    }
    e.preventDefault();
  } else if (e.key === "ArrowUp") {
    if (cmdState && cmdState.items.length) {
      moveCmd(-1);
    } else {
      move(-1);
    }
    e.preventDefault();
  } else if (e.key === "Enter") {
    e.preventDefault();
    if (pendingAuth && !result.hidden) {
      const svc = pendingAuth;
      pendingAuth = "";
      void authorize(svc);
      return;
    }
    if (cmdState) {
      void activateCommandItem();
      return;
    }
    const c = commands[selected];
    if (c) void run(c.id);
  } else if (e.key === "Escape") {
    void Launcher.hide();
  }
});

events.shown.on(() => {
  if (refreshTimer !== undefined) {
    clearTimeout(refreshTimer);
    refreshTimer = undefined;
  }
  input.value = "";
  result.hidden = true;
  pendingAuth = "";
  cmdState = null;
  paintCmd();
  void refresh("");
  input.focus();
  input.select();
});

hotkey.title = "点击打开设置，自定义全局快捷键";
hotkey.style.cursor = "pointer";
hotkey.addEventListener("click", () => {
  void Launcher.settings();
});

Launcher.shortcut()
  .then((s) => {
    if (!s) {
      hotkey.innerHTML = `<span style="font-size:11px;color:var(--muted)">未注册</span>`;
      return;
    }
    hotkey.innerHTML = s
      .split("+")
      .map((p) => `<kbd>${esc(p.replace("CmdOrCtrl", "Ctrl"))}</kbd>`)
      .join("");
  })
  .catch(() => {});

void refresh("");
