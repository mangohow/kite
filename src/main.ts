import { events, Launcher } from "./mygo";
import type { Command } from "./mygo";

const input = document.querySelector<HTMLInputElement>("#q")!;
const list = document.querySelector<HTMLUListElement>("#results")!;
const empty = document.querySelector<HTMLDivElement>("#empty")!;
const result = document.querySelector<HTMLPreElement>("#result")!;
const hotkey = document.querySelector<HTMLDivElement>("#hotkey")!;

const ICONS: Record<string, string> = {
  spark:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3l1.8 5.2L19 10l-5.2 1.8L12 17l-1.8-5.2L5 10l5.2-1.8z"/><path d="M19 15l.8 2.2L22 18l-2.2.8L19 21l-.8-2.2L16 18l2.2-.8z"/></svg>',
  clock:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="8.5"/><path d="M12 7.5V12l3 2"/></svg>',
  info:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="8.5"/><path d="M12 11v5"/><circle cx="12" cy="8" r=".6" fill="currentColor"/></svg>',
  puzzle:
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M10 4a2 2 0 1 1 4 0v1h3a1 1 0 0 1 1 1v3h1a2 2 0 1 1 0 4h-1v3a1 1 0 0 1-1 1h-3v-1a2 2 0 1 0-4 0v1H7a1 1 0 0 1-1-1v-3H5a2 2 0 1 1 0-4h1V6a1 1 0 0 1 1-1h3z"/></svg>',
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

const KIND_LABEL: Record<string, string> = {
  recent: "最近使用",
  cmd: "命令",
  plugin: "插件",
  app: "本机应用",
  web: "网页",
};

let commands: Command[] = [];
let selected = 0;

const esc = (s: string) =>
  s.replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]!);

function highlight(text: string, q: string): string {
  if (!q) return esc(text);
  const i = text.toLowerCase().indexOf(q);
  if (i < 0) return esc(text);
  return esc(text.slice(0, i)) + "<mark>" + esc(text.slice(i, i + q.length)) + "</mark>" + esc(text.slice(i + q.length));
}

function paint() {
  if (!commands.length) {
    list.innerHTML = "";
    empty.hidden = false;
    return;
  }
  empty.hidden = true;
  const q = input.value.trim().toLowerCase();
  list.innerHTML = commands
    .map((c, i) => {
      const kind = c.kind || "cmd";
      const icon = c.iconUrl
        ? `<img class="glyph-img" src="${esc(c.iconUrl)}" alt="" draggable="false" />`
        : ICONS[c.icon || "spark"] || ICONS.spark;
      return `<li class="item${i === selected ? " active" : ""}" data-i="${i}" style="animation-delay:${Math.min(i, 12) * 12}ms">
        <span class="glyph icon-${esc(c.icon || "")}">${icon}</span>
        <span class="text">
          <span class="title">${highlight(c.title, q)}</span>
          <span class="sub">${esc(c.subtitle)}</span>
        </span>
        <span class="tag">${KIND_LABEL[kind] || "命令"}</span>
        <span class="enter">↵</span>
      </li>`;
    })
    .join("");
}

async function refresh(q: string) {
  commands = await Launcher.search(q);
  selected = 0;
  result.hidden = true;
  paint();
}

function move(delta: number) {
  if (!commands.length) return;
  selected = (selected + delta + commands.length) % commands.length;
  for (const el of list.querySelectorAll<HTMLElement>(".item")) {
    const on = Number(el.dataset.i) === selected;
    el.classList.toggle("active", on);
    if (on) el.scrollIntoView({ block: "nearest" });
  }
}

async function run(id: string) {
  result.hidden = false;
  result.textContent = await Launcher.run(id);
}

list.addEventListener("mousemove", (e) => {
  const li = (e.target as HTMLElement).closest<HTMLLIElement>(".item");
  if (!li) return;
  const i = Number(li.dataset.i);
  if (i === selected) return;
  selected = i;
  for (const el of list.querySelectorAll<HTMLElement>(".item")) {
    el.classList.toggle("active", Number(el.dataset.i) === selected);
  }
});

list.addEventListener("click", (e) => {
  const li = (e.target as HTMLElement).closest<HTMLLIElement>(".item");
  if (!li) return;
  selected = Number(li.dataset.i);
  const c = commands[selected];
  if (c) void run(c.id);
});

input.addEventListener("input", () => void refresh(input.value));

input.addEventListener("keydown", (e) => {
  if (e.key === "ArrowDown") {
    move(1);
    e.preventDefault();
  } else if (e.key === "ArrowUp") {
    move(-1);
    e.preventDefault();
  } else if (e.key === "Enter") {
    const c = commands[selected];
    if (c) void run(c.id);
  } else if (e.key === "Escape") {
    void Launcher.hide();
  }
});

events.shown.on(() => {
  input.value = "";
  result.hidden = true;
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
