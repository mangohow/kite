import { events, Launcher } from "./mygo";
import type { Command } from "./mygo";
import { applyStaticI18n, setLang, t } from "./i18n";

const input = document.querySelector<HTMLInputElement>("#q")!;
const home = document.querySelector<HTMLElement>("#home")!;
const resultsWrap = document.querySelector<HTMLElement>("#resultsWrap")!;
const list = document.querySelector<HTMLUListElement>("#results")!;
const empty = document.querySelector<HTMLDivElement>("#empty")!;
const result = document.querySelector<HTMLPreElement>("#result")!;
const hotkey = document.querySelector<HTMLDivElement>("#hotkey")!;
const bgLayer = document.querySelector<HTMLDivElement>("#kite-bg")!;
const cmdPanel = document.querySelector<HTMLDivElement>("#cmdPanel")!;
const qlModal = document.querySelector<HTMLDivElement>("#qlModal")!;
const qlSearch = document.querySelector<HTMLInputElement>("#qlSearch")!;
const qlClose = document.querySelector<HTMLButtonElement>("#qlClose")!;
const qlPick = document.querySelector<HTMLButtonElement>("#qlPick")!;
const qlAddedWrap = document.querySelector<HTMLDivElement>("#qlAddedWrap")!;
const qlAdded = document.querySelector<HTMLDivElement>("#qlAdded")!;
const qlAddedCount = document.querySelector<HTMLSpanElement>("#qlAddedCount")!;
const qlApps = document.querySelector<HTMLDivElement>("#qlApps")!;
const qlAppsCount = document.querySelector<HTMLSpanElement>("#qlAppsCount")!;
const qlMsg = document.querySelector<HTMLDivElement>("#qlMsg")!;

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

type CmdItemButton = { id: string; label: string; icon?: string; primary?: boolean; danger?: boolean };
type CmdListItem = {
  id: string;
  icon?: string;
  title: string;
  subtitle?: string;
  defaultAction?: string;
  buttons?: CmdItemButton[];
};
type CmdListResult = {
  ok?: boolean;
  error?: string;
  namespace?: string;
  query?: string;
  hint?: string;
  message?: string;
  authRequired?: string;
  authExpired?: boolean;
  legacy?: boolean;
  title?: string;
  text?: string;
  items?: CmdListItem[];
};
type CmdActionResult = {
  ok?: boolean;
  error?: string;
  authRequired?: string;
  authExpired?: boolean;
  title?: string;
  text?: string;
  copied?: boolean;
  keepOpen?: boolean;
  refreshList?: boolean;
};
// >namespace:query 的异步结果列表：防抖 140ms 后请求宿主，过期响应按序号丢弃。
type CmdListState = {
  raw: string;
  namespace: string;
  query: string;
  loading: boolean;
  loaded: boolean;
  ok: boolean;
  error: string;
  message: string;
  authRequired: string;
  authExpired: boolean;
  legacy: boolean;
  title: string;
  text: string;
  items: CmdListItem[];
  index: number;
};

let cmdState: CmdState | null = null;
let refreshSeq = 0;
let refreshTimer: number | undefined;
let pendingAuth = "";
let cmdList: CmdListState | null = null;
let cmdListTimer: number | undefined;
let cmdListSeq = 0;
let cmdListPending: Promise<void> | null = null;
let btnFocus = 0; // 0 = 列表项默认动作（单击 / Enter）；1..n = 当前项第 n 个右侧按钮（Tab 切换）
const CMD_LIST_DEBOUNCE = 140;

type LauncherAppearance = {
  opacity?: number;
  wallpaper?: string;
  customUrl?: string;
  theme?: string;
  blur?: number;
  dim?: number;
  language?: string;
};

let currentLang = "";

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
  // 主题：auto 跟随系统（不写 data 属性），light / dark 强制
  const theme = typeof a.theme === "string" ? a.theme : "auto";
  if (theme === "light" || theme === "dark") document.documentElement.dataset.kiteTheme = theme;
  else delete document.documentElement.dataset.kiteTheme;
  // 壁纸模糊半径（px）与压暗强度（0–0.8）
  const blur = typeof a.blur === "number" && Number.isFinite(a.blur) ? Math.min(24, Math.max(0, a.blur)) : 0;
  const dim = typeof a.dim === "number" && Number.isFinite(a.dim) ? Math.min(0.8, Math.max(0, a.dim)) : 0.44;
  bgLayer.style.setProperty("--wp-blur", `${blur}px`);
  bgLayer.style.setProperty("--wp-dim", String(dim));
  // 界面语言
  const lang = a.language === "en" ? "en" : "zh-CN";
  if (lang !== currentLang) {
    currentLang = lang;
    setLang(lang);
    applyStaticI18n();
    if (commands.length || input.value.trim() !== "") paint();
    paintCmd();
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
  // 命令结果列表项可用的图标（宿主的 file / dir 与插件 items[].icon 都按名字引用）
  folder:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M3.5 7.5A2 2 0 0 1 5.5 5.5h4l1.8 2.2h7.2a2 2 0 0 1 2 2v7.8a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z"/></svg>',
  file:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M7 3.5h7l4 4V19a1.5 1.5 0 0 1-1.5 1.5h-9A1.5 1.5 0 0 1 6 19V5a1.5 1.5 0 0 1 1-1.5z"/><path d="M14 3.5V8h4"/></svg>',
  doc:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M7 3.5h7l4 4V19a1.5 1.5 0 0 1-1.5 1.5h-9A1.5 1.5 0 0 1 6 19V5a1.5 1.5 0 0 1 1-1.5z"/><path d="M9 12h6M9 15.5h6M9 8.5h2.5"/></svg>',
  image:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3.5" y="5" width="17" height="14" rx="2.5"/><circle cx="9" cy="10" r="1.5"/><path d="M4.5 17l4.8-4.5 3.4 3.2 2.6-2.4 4.2 3.9"/></svg>',
  code:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M8.5 8l-4 4 4 4M15.5 8l4 4-4 4M13.5 5.5l-3 13"/></svg>',
  archive:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3.5" y="4.5" width="17" height="4.5" rx="1.2"/><path d="M5 9v9a1.5 1.5 0 0 0 1.5 1.5h11A1.5 1.5 0 0 0 19 18V9"/><path d="M10 13h4"/></svg>',
  run:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M8 5.5v13l10.5-6.5z"/></svg>',
  copy:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="8.5" y="8.5" width="11" height="11" rx="2"/><path d="M15.5 8.5V6a1.5 1.5 0 0 0-1.5-1.5H6A1.5 1.5 0 0 0 4.5 6v8A1.5 1.5 0 0 0 6 15.5h2.5"/></svg>',
  external:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M13.5 4.5h6v6"/><path d="M19.5 4.5l-8 8"/><path d="M17 13.5V18a1.5 1.5 0 0 1-1.5 1.5H6A1.5 1.5 0 0 1 4.5 18V8.5A1.5 1.5 0 0 1 6 7h4.5"/></svg>',
  gitlab:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="7" cy="5.5" r="2"/><circle cx="7" cy="18.5" r="2"/><circle cx="17" cy="8.5" r="2"/><path d="M7 7.5v9M17 10.5c0 3.2-4.2 3.7-7.2 3.8"/></svg>',
  terminal:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3.5" y="5" width="17" height="14" rx="2.5"/><path d="M7.5 10l3 2.5-3 2.5M12.5 15h4"/></svg>',
  shield:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3.5l7 2.7v5.4c0 4.2-2.8 7.4-7 8.9-4.2-1.5-7-4.7-7-8.9V6.2z"/><path d="M9 12l2.1 2.1L15.2 10"/></svg>',
  window:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3.5" y="4.5" width="17" height="15" rx="2.5"/><path d="M3.5 8.5h17"/><path d="M6.2 6.5h.01M8.6 6.5h.01"/></svg>',
  minimize:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3.5" y="4.5" width="17" height="15" rx="2.5"/><path d="M7.5 15.5h9"/></svg>',
  delete:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4.5 7h15M9.5 7V4.5h5V7M6.8 7l.8 12.2a1.5 1.5 0 0 0 1.5 1.3h5.8a1.5 1.5 0 0 0 1.5-1.3L17.2 7"/><path d="M10 11v5.5M14 11v5.5"/></svg>',
  plus:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M12 5v14M5 12h14"/></svg>',
  bookmark:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M6.5 4.5h11a1 1 0 0 1 1 1V20l-6.5-4-6.5 4V5.5a1 1 0 0 1 1-1z"/></svg>',
};

// 初始化静态界面翻译
applyStaticI18n();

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
  const quick = indexed.filter((x) => x.c.kind === "quick" || x.c.kind === "quickAdd");
  const frequent = indexed.filter((x) => x.c.kind === "frequent");
  const pinned = indexed.filter((x) => x.c.kind === "pinned");
  const tools = indexed.filter((x) => !["quick", "quickAdd", "frequent", "pinned"].includes(x.c.kind));
  fillSection("secQuick", "tilesQuick", quick);
  fillSection("secFrequent", "tilesFrequent", frequent);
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
  frequent: "常用",
  recent: "常用",
  cmd: "命令",
  plugin: "插件",
  app: "本机应用",
  web: "网页",
  quick: "快捷启动",
  quickAdd: "快捷启动",
  bookmark: "Chrome 书签",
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
    clearCmdList();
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
      clearCmdList();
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
    if (resolved.mode === "args") startCmdList(q, resolved);
    else clearCmdList();
    paintCmd();
    return;
  }
  cmdState = null;
  clearCmdList();
  paintCmd();
  const list = await Launcher.search(q);
  if (seq !== refreshSeq) return;
  commands = list;
  selected = 0;
  paint();
}

async function run(id: string) {
  if (id === "quick" || id === "quick:add") {
    openQuickModal();
    return;
  }
  result.hidden = false;
  result.textContent = await Launcher.run(id);
}

/* ---------- 快捷启动：添加快捷面板 ---------- */
type QuickLaunchEntryView = { id: string; name: string; kind: string; appId?: string; path?: string };
type InstalledAppOption = { id: string; name: string };
type QuickLaunchPayload = { ok?: boolean; error?: string; cancelled?: boolean; duplicate?: boolean; entries?: QuickLaunchEntryView[] };

let qlEntries: QuickLaunchEntryView[] = [];
let qlAppOptions: InstalledAppOption[] = [];
let qlBusy = false;

function qlSetMsg(text: string) {
  qlMsg.hidden = text === "";
  qlMsg.textContent = text;
}

function qlEntryAdded(kind: string, id: string): boolean {
  return qlEntries.some((e) => (kind === "app" ? e.kind === "app" && e.appId === id : e.kind === "exe" && (e.path || "").toLowerCase() === id.toLowerCase()));
}

function renderQuickModal() {
  const addedHtml = qlEntries
    .map(
      (e) => `<div class="ql-row">
        <span class="ql-ic">${e.kind === "exe" ? QL_ICON_EXE : QL_ICON_APP}</span>
        <span class="ql-tx"><b>${esc(e.name)}</b><small>${esc(e.kind === "exe" ? e.path || "" : t("已安装应用"))}</small></span>
        <button type="button" class="ql-btn danger" data-remove="${esc(e.id)}" data-i18n="移除">${esc(t("移除"))}</button>
      </div>`,
    )
    .join("");
  qlAdded.innerHTML = addedHtml || `<div class="ql-empty">${esc(t("还没有添加快捷启动"))}</div>`;
  qlAddedWrap.hidden = qlEntries.length === 0;
  qlAddedCount.textContent = qlEntries.length ? String(qlEntries.length) : "";

  const f = qlSearch.value.trim().toLowerCase();
  const filtered = qlAppOptions.filter((a) => !f || a.name.toLowerCase().includes(f) || a.id.toLowerCase().includes(f));
  const shown = filtered.slice(0, 300);
  qlAppsCount.textContent = filtered.length > shown.length ? `${shown.length} / ${filtered.length}` : String(filtered.length);
  qlApps.innerHTML = shown.length
    ? shown
        .map((a) => {
          const added = qlEntryAdded("app", a.id);
          return `<div class="ql-row${added ? " is-added" : ""}">
            <span class="ql-ic">${QL_ICON_APP}</span>
            <span class="ql-tx"><b>${esc(a.name)}</b><small>${esc(a.id)}</small></span>
            ${
              added
                ? `<span class="ql-added-tx">${esc(t("已添加"))}</span>`
                : `<button type="button" class="ql-btn primary" data-add="${esc(a.id)}" data-i18n="添加">${esc(t("添加"))}</button>`
            }
          </div>`;
        })
        .join("")
    : `<div class="ql-empty">${esc(f ? t("没有匹配的已安装程序") : t("没有读取到已安装的程序，可使用「从可执行文件添加…」"))}</div>`;
}

async function openQuickModal() {
  qlModal.hidden = false;
  qlBusy = false;
  qlSearch.value = "";
  qlSetMsg("");
  qlEntries = [];
  qlAppOptions = [];
  renderQuickModal();
  try {
    const [appsRaw, entriesRaw] = await Promise.all([Launcher.installedApps(), Launcher.quickLaunches()]);
    qlAppOptions = ((JSON.parse(appsRaw) as { apps?: InstalledAppOption[] }).apps || []).slice();
    qlEntries = ((JSON.parse(entriesRaw) as { entries?: QuickLaunchEntryView[] }).entries || []).slice();
    renderQuickModal();
    qlSearch.focus();
  } catch (e) {
    qlSetMsg(t("读取已安装程序失败：{0}", String(e)));
  }
}

function closeQuickModal() {
  qlModal.hidden = true;
  qlSetMsg("");
  input.focus();
}

async function quickModalAdd(appId: string) {
  if (qlBusy) return;
  qlBusy = true;
  qlSetMsg("");
  try {
    const out = JSON.parse(await Launcher.addQuickLaunch(appId)) as QuickLaunchPayload;
    if (out.entries) qlEntries = out.entries;
    if (out.error) qlSetMsg(out.error);
    renderQuickModal();
    if (out.ok) void refresh(input.value);
  } catch (e) {
    qlSetMsg(t("添加失败：{0}", String(e)));
  } finally {
    qlBusy = false;
  }
}

async function quickModalRemove(id: string) {
  if (qlBusy) return;
  qlBusy = true;
  qlSetMsg("");
  try {
    const out = JSON.parse(await Launcher.removeQuickLaunch(id)) as QuickLaunchPayload;
    if (out.entries) qlEntries = out.entries;
    if (out.error) qlSetMsg(out.error);
    renderQuickModal();
    if (out.ok) void refresh(input.value);
  } catch (e) {
    qlSetMsg(t("移除失败：{0}", String(e)));
  } finally {
    qlBusy = false;
  }
}

async function quickModalPickFile() {
  if (qlBusy) return;
  qlBusy = true;
  qlSetMsg("");
  try {
    const out = JSON.parse(await Launcher.pickQuickLaunchProgram()) as QuickLaunchPayload;
    if (out.entries) qlEntries = out.entries;
    if (out.error) qlSetMsg(out.error);
    else if (out.duplicate) qlSetMsg(t("该程序已在快捷启动中"));
    else if (!out.cancelled) qlSetMsg(out.ok ? t("已添加快捷启动") : "");
    renderQuickModal();
    if (out.ok) void refresh(input.value);
  } catch (e) {
    qlSetMsg(t("添加失败：{0}", String(e)));
  } finally {
    qlBusy = false;
  }
}

const QL_ICON_APP =
  '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="4" y="4" width="7" height="7" rx="1.5"/><rect x="13" y="4" width="7" height="7" rx="1.5"/><rect x="4" y="13" width="7" height="7" rx="1.5"/><rect x="13" y="13" width="7" height="7" rx="1.5"/></svg>';
const QL_ICON_EXE =
  '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3.5" y="5" width="17" height="14" rx="2.5"/><path d="M7.5 10l3 2.5-3 2.5M12.5 15h4"/></svg>';

qlClose.addEventListener("click", closeQuickModal);
qlModal.addEventListener("click", (e) => {
  if (e.target === qlModal) closeQuickModal();
});
qlSearch.addEventListener("input", renderQuickModal);
qlPick.addEventListener("click", () => void quickModalPickFile());
qlAdded.addEventListener("click", (e) => {
  const btn = (e.target as HTMLElement).closest<HTMLElement>("[data-remove]");
  if (btn) void quickModalRemove(btn.dataset.remove || "");
});
qlApps.addEventListener("click", (e) => {
  const btn = (e.target as HTMLElement).closest<HTMLElement>("[data-add]");
  if (btn) void quickModalAdd(btn.dataset.add || "");
});
window.addEventListener(
  "keydown",
  (e) => {
    if (qlModal.hidden) return;
    if (e.key === "Escape") {
      e.preventDefault();
      e.stopPropagation();
      closeQuickModal();
    }
  },
  true,
);

/* ---------- 命令模式补全下拉（design.md §3） ---------- */

function candidateListHTML(items: CmdCandidate[], index: number): string {
  let lastGroup = "";
  let html = "";
  items.forEach((c, i) => {
    if (c.group && c.group !== lastGroup) {
      lastGroup = c.group;
      html += `<div class="cmd-group">${c.group === "common" ? t("常用") : t("全部")}</div>`;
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

/* ---------- > 命令结果列表：防抖加载 / 渲染 / 动作分发 ---------- */

function clearCmdList() {
  if (cmdListTimer !== undefined) {
    clearTimeout(cmdListTimer);
    cmdListTimer = undefined;
  }
  cmdListSeq++;
  cmdListPending = null;
  cmdList = null;
  btnFocus = 0;
}

function startCmdList(raw: string, res: ResolvedInput) {
  clearCmdList();
  // 未授权（或授权过期）时不请求命令列表，沿用 resolve 给出的授权候选；授权成功后 refresh 会重新进入这里
  if (res.authRequired) return;
  cmdList = {
    raw,
    namespace: res.namespace || "",
    query: res.query || "",
    loading: true,
    loaded: false,
    ok: true,
    error: "",
    message: "",
    authRequired: "",
    authExpired: false,
    legacy: false,
    title: "",
    text: "",
    items: [],
    index: 0,
  };
  const at = raw;
  cmdListTimer = window.setTimeout(() => {
    cmdListTimer = undefined;
    if (!cmdState || cmdState.mode !== "args" || cmdState.raw !== at) return;
    cmdListPending = fetchCmdList();
  }, CMD_LIST_DEBOUNCE);
}

async function fetchCmdList(): Promise<void> {
  const cur = cmdList;
  if (!cur) return;
  const seq = ++cmdListSeq;
  cur.loading = true;
  paintCmd();
  let out: CmdListResult;
  try {
    out = JSON.parse(await Launcher.listCommand(cur.namespace, cur.query)) as CmdListResult;
  } catch (e) {
    out = { ok: false, error: String(e) };
  }
  // 丢弃过期响应：序号变化、列表被重建，或输入已切到别的命令 / 模式
  if (seq !== cmdListSeq || cmdList !== cur) return;
  if (!cmdState || cmdState.mode !== "args") return;
  cmdList = {
    raw: cur.raw,
    namespace: cur.namespace,
    query: cur.query,
    loading: false,
    loaded: true,
    ok: out.ok !== false,
    error: out.error || "",
    message: out.message || "",
    authRequired: out.authRequired || "",
    authExpired: !!out.authExpired,
    legacy: !!out.legacy,
    title: out.title || "",
    text: out.text || "",
    items: Array.isArray(out.items) ? out.items : [],
    index: 0,
  };
  btnFocus = 0;
  paintCmd();
}

// 回车时若防抖计时器还没到点（或请求还在路上），先立即取回结果再决定动作。
async function ensureCmdListReady(): Promise<void> {
  if (cmdListTimer !== undefined) {
    clearTimeout(cmdListTimer);
    cmdListTimer = undefined;
    cmdListPending = fetchCmdList();
  }
  if (cmdListPending) {
    try {
      await cmdListPending;
    } catch {
      /* fetchCmdList 内部已把错误写进状态 */
    }
    cmdListPending = null;
  }
}

function cmdIconHTML(icon?: string): string {
  const name = (icon || "").trim();
  if (name.startsWith("data:image/")) {
    return `<img class="cmd-ic-img" src="${esc(name)}" alt="" draggable="false" />`;
  }
  return ICONS[name] ?? ICONS.spark ?? "";
}

function cmdResultItemHTML(item: CmdListItem, i: number, active: boolean, focus: number): string {
  const btns = (item.buttons || [])
    .map((b, bi) => {
      const cls = `cmd-btn${b.primary ? " primary" : ""}${b.danger ? " danger" : ""}${focus === bi + 1 ? " kb-focus" : ""}`;
      return `<button type="button" class="${cls}" data-bi="${bi}" title="${esc(b.label)}">${
        b.icon ? `<span class="cmd-btn-ic">${cmdIconHTML(b.icon)}</span>` : ""
      }<span>${esc(b.label)}</span></button>`;
    })
    .join("");
  return `<div class="cmd-result-item${active ? " active" : ""}" data-i="${i}" role="option" aria-selected="${active}">
    <span class="cmd-ic">${cmdIconHTML(item.icon)}</span>
    <span class="cmd-item-text">
      <span class="cmd-item-title">${esc(item.title)}</span>
      ${item.subtitle ? `<span class="cmd-item-sub">${esc(item.subtitle)}</span>` : ""}
    </span>
    <span class="cmd-item-actions">${btns}</span>
  </div>`;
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
    const list = cmdList && cmdList.namespace === (res.namespace || "") && cmdList.query === (res.query || "") ? cmdList : null;
    const loading = !!(list && list.loading);
    html += `<div class="cmd-args-head"><span class="cmd-ns">&gt;${esc(res.namespace || "")}:</span><span class="cmd-hint">${esc(
      res.hint || "",
    )}</span>${loading ? `<span class="cmd-loading" title="正在搜索">…</span>` : ""}</div>`;
    if (res.authRequired) {
      if (res.message) html += `<div class="cmd-msg warn">${esc(res.message)}</div>`;
      html += candidateListHTML(st.items, st.index);
    } else if (!list) {
      html += `<div class="cmd-msg">${esc(t("正在准备…"))}</div>`;
    } else if (!list.ok) {
      html += `<div class="cmd-msg warn">${esc(list.error || t("命令执行失败"))}</div>`;
    } else if (list.authRequired) {
      html += `<div class="cmd-msg warn">${esc(list.message || t("需要授权"))}</div>`;
      html += `<button type="button" class="cmd-item is-auth" data-auth="1">
        <span class="cmd-item-label">${list.authExpired ? t("重新授权") : t("授权")}</span>
        <span class="cmd-item-hint">${esc(list.message || t("按回车打开浏览器授权"))}</span>
        <span class="cmd-item-ns">${esc(t("授权"))}</span>
      </button>`;
    } else if (list.items.length) {
      html += `<div class="cmd-result-list" role="listbox">${list.items
        .map((it, i) => cmdResultItemHTML(it, i, i === list.index, i === list.index ? btnFocus : 0))
        .join("")}</div>`;
      if (list.message) html += `<div class="cmd-count">${esc(list.message)}</div>`;
    } else if (list.legacy) {
      html += `<pre class="cmd-legacy">${esc((list.title ? list.title + "\n\n" : "") + (list.text || "（无输出）"))}</pre>`;
    } else if (list.loading) {
      html += `<div class="cmd-msg">${esc(t("正在搜索…"))}</div>`;
    } else {
      html += `<div class="cmd-msg">${esc(list.message || (res.query ? t("没有匹配的结果") : res.hint || t("输入关键词开始搜索")))}</div>`;
    }
  } else if (st.mode === "complete") {
    if (res.message) html += `<div class="cmd-msg">${esc(res.message)}</div>`;
    html += candidateListHTML(st.items, st.index);
  } else {
    html += `<div class="cmd-msg">${esc(t("检测到内容，按 ↵ 用命令处理 · {0}", st.raw.trim().slice(0, 60)))}</div>`;
    html += candidateListHTML(st.items, st.index);
  }
  cmdPanel.innerHTML = html;
  const active = cmdPanel.querySelector<HTMLElement>(".cmd-item.active, .cmd-result-item.active");
  if (active) active.scrollIntoView({ block: "nearest" });
}

function moveCmd(delta: number) {
  if (!cmdState) return;
  if (cmdState.mode === "args" && !cmdState.res.authRequired && cmdList && cmdList.items.length) {
    const n = cmdList.items.length;
    cmdList.index = (cmdList.index + delta + n) % n;
    btnFocus = 0;
    paintCmd();
    return;
  }
  if (!cmdState.items.length) return;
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
  result.textContent = t("正在执行 {0}…", `>${namespace}:${query}`);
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
      result.textContent = (r.title ? r.title + "\n\n" : "") + (r.text || t("（无输出）"));
    } else {
      result.textContent = t("执行失败：{0}", out.error || t("未知错误"));
      if (out.authRequired) {
        pendingAuth = out.authRequired;
        result.textContent += "\n\n" + t("点击此处或按 Enter 打开浏览器重新授权 {0}", out.authRequired);
      }
    }
  } catch (e) {
    result.textContent = t("执行失败：{0}", String(e));
  }
}

// runCmdItemAction 触发列表项动作：action 为按钮 id；鼠标单击项 / 按 Enter 传 defaultAction。
async function runCmdItemAction(item: CmdListItem, action: string) {
  if (!cmdState || cmdState.mode !== "args" || !cmdList) return;
  const ns = cmdList.namespace;
  const q = cmdList.query;
  const btn = (item.buttons || []).find((b) => b.id === action);
  const isDefault = !btn || action === item.defaultAction || action === "default";
  pendingAuth = "";
  result.hidden = false;
  result.textContent = isDefault ? t("正在执行 {0}…", item.title) : t("正在执行「{1}」…", item.title, btn.label);
  try {
    const raw = await Launcher.runCommandAction(ns, q, item.id, action);
    const out = JSON.parse(raw) as CmdActionResult;
    if (out.ok === false) {
      result.hidden = false;
      result.textContent = t("执行失败：{0}", out.error || t("未知错误"));
      if (out.authRequired) {
        pendingAuth = out.authRequired;
        result.textContent += "\n\n" + t("点击此处或按 Enter 打开浏览器重新授权 {0}", out.authRequired);
      }
      return;
    }
    const msg = [out.title, out.text || (out.copied ? t("已复制到剪贴板") : "")].filter(Boolean).join("\n");
    if (out.keepOpen) {
      if (out.refreshList && cmdList && cmdList.namespace === ns) await fetchCmdList();
      if (msg) {
        result.hidden = false;
        result.textContent = msg;
      } else {
        result.hidden = true;
      }
    } else {
      result.hidden = true;
      result.textContent = "";
      await Launcher.hide();
    }
  } catch (e) {
    result.hidden = false;
    result.textContent = t("执行失败：{0}", String(e));
  }
}

async function authorize(service: string) {
  result.hidden = false;
  pendingAuth = "";
  result.textContent = t("正在打开浏览器授权 {0}…", service);
  try {
    const raw = await Launcher.startAuth(service);
    const out = JSON.parse(raw) as { ok?: boolean; error?: string };
    if (!out.ok) {
      result.textContent = t("授权失败：{0}", out.error || t("未知错误"));
      return;
    }
    result.hidden = true;
    await refresh(input.value);
  } catch (e) {
    result.textContent = t("授权失败：{0}", String(e));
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
    await ensureCmdListReady();
    if (!cmdState || cmdState.mode !== "args") return;
    const list = cmdList;
    if (!list) return;
    if (list.authRequired) {
      await authorize(list.authRequired);
      return;
    }
    if (!list.ok) return; // 错误已显示在下拉面板里
    if (list.loaded && !list.legacy) {
      if (!list.items.length) return; // 空结果：不执行旧命令
      const item = list.items[list.index] ?? list.items[0];
      if (!item) return;
      const btn = btnFocus > 0 ? (item.buttons || [])[btnFocus - 1] : undefined;
      // 鼠标单击项与 Enter 是同一个事件：默认触发 defaultAction（右侧按钮聚焦时触发该按钮）
      await runCmdItemAction(item, btn ? btn.id : item.defaultAction || "default");
      return;
    }
    // 旧协议文本命令（插件只返回 {title,text} / 字符串）：回车仍走 ExecuteCommand，显示结果并计频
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
  if (!c || c.kind === "quickAdd") return;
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
  const target = e.target as HTMLElement;
  if (cmdState && cmdState.mode === "args" && cmdList && cmdList.items.length) {
    const row = target.closest<HTMLElement>(".cmd-result-item");
    if (row) {
      const i = Number(row.dataset.i);
      if (!Number.isNaN(i) && (i !== cmdList.index || btnFocus !== 0)) {
        cmdList.index = i;
        btnFocus = 0;
        paintCmd();
      }
    }
    return;
  }
  const item = target.closest<HTMLElement>(".cmd-item");
  if (!item || !cmdState) return;
  const i = Number(item.dataset.i);
  if (!Number.isNaN(i) && i !== cmdState.index) {
    cmdState.index = i;
    paintCmd();
  }
});

cmdPanel.addEventListener("click", (e) => {
  const target = e.target as HTMLElement;
  if (cmdState && cmdState.mode === "args" && cmdList && cmdList.items.length) {
    const btnEl = target.closest<HTMLElement>(".cmd-btn");
    if (btnEl) {
      const row = btnEl.closest<HTMLElement>(".cmd-result-item");
      const i = row ? Number(row.dataset.i) : -1;
      const item = cmdList.items[i];
      const b = item && item.buttons ? item.buttons[Number(btnEl.dataset.bi)] : undefined;
      if (item && b) {
        cmdList.index = i;
        btnFocus = 0;
        void runCmdItemAction(item, b.id);
      }
      return;
    }
    const row = target.closest<HTMLElement>(".cmd-result-item");
    if (row) {
      const i = Number(row.dataset.i);
      const item = cmdList.items[i];
      if (item) {
        cmdList.index = i;
        btnFocus = 0;
        // 鼠标单击列表项与按 Enter 是同一个事件：都触发默认动作
        void runCmdItemAction(item, item.defaultAction || "default");
      }
      return;
    }
  }
  const authEl = target.closest<HTMLElement>("[data-auth]");
  if (authEl) {
    const svc = (cmdList && cmdList.authRequired) || (cmdState && cmdState.res.authRequired) || "gitlab";
    void authorize(svc);
    return;
  }
  const item = target.closest<HTMLElement>(".cmd-item");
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
    if (cmdState) moveCmd(1);
    else move(1);
    e.preventDefault();
  } else if (e.key === "ArrowUp") {
    if (cmdState) moveCmd(-1);
    else move(-1);
    e.preventDefault();
  } else if (e.key === "Tab" && cmdState?.mode === "args" && !cmdState.res.authRequired && cmdList && cmdList.items.length) {
    // Tab / Shift+Tab 在当前项「默认动作」与右侧按钮之间循环，Enter 触发聚焦项
    const item = cmdList.items[cmdList.index];
    const n = item && item.buttons ? item.buttons.length : 0;
    if (n > 0) {
      e.preventDefault();
      btnFocus = (btnFocus + (e.shiftKey ? n : 1)) % (n + 1);
      paintCmd();
    }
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
  if (!qlModal.hidden) closeQuickModal();
  if (refreshTimer !== undefined) {
    clearTimeout(refreshTimer);
    refreshTimer = undefined;
  }
  input.value = "";
  result.hidden = true;
  pendingAuth = "";
  clearCmdList();
  cmdState = null;
  paintCmd();
  void refresh("");
  input.focus();
  input.select();
});

hotkey.title = t("点击打开设置，自定义全局快捷键");
hotkey.style.cursor = "pointer";
hotkey.addEventListener("click", () => {
  void Launcher.settings();
});

Launcher.shortcut()
  .then((s) => {
    if (!s) {
      hotkey.innerHTML = `<span style="font-size:11px;color:var(--muted)">${esc(t("未注册"))}</span>`;
      return;
    }
    hotkey.innerHTML = s
      .split("+")
      .map((p) => `<kbd>${esc(p.replace("CmdOrCtrl", "Ctrl"))}</kbd>`)
      .join("");
  })
  .catch(() => {});

void refresh("");
