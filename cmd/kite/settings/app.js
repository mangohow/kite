const params = new URLSearchParams(location.hash.slice(1) || location.search.slice(1));
const TOKEN = params.get("token") || "";
const $ = (sel) => document.querySelector(sel);
const esc = (s) => String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c]));

let recording = false;
let savedCurrent = "";
let previewTimer = null;

function keysHTML(acc) {
  if (!acc) return "";
  return acc
    .split("+")
    .filter(Boolean)
    .map((p) => `<kbd>${esc(p.replace("CmdOrCtrl", "Ctrl"))}</kbd>`)
    .join("");
}

function renderCurrent(acc, notice) {
  savedCurrent = acc || "";
  const el = $("#currentShortcut");
  if (acc) {
    el.className = "keys";
    el.innerHTML = keysHTML(acc);
  } else {
    el.className = "keys none";
    el.textContent = "未注册（快捷键冲突）";
  }
  const n = $("#notice");
  if (notice) {
    n.textContent = notice;
    n.hidden = false;
  } else {
    n.hidden = true;
  }
}

function showMsg(text, kind) {
  const el = $("#msg");
  if (!text) {
    el.hidden = true;
    return;
  }
  el.textContent = text;
  el.className = "msg " + (kind === "err" ? "err" : "ok");
  el.hidden = false;
}

async function api(path, body) {
  const opts = { method: body !== undefined ? "POST" : "GET", headers: { "X-Kite-Token": TOKEN } };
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

// ---------- 快捷键录制 ----------
const MODIFIER_KEYS = new Set(["Control", "Alt", "Shift", "Meta", "OS"]);
const CODE_KEYS = {
  Space: "Space",
  Enter: "Enter",
  NumpadEnter: "Enter",
  Tab: "Tab",
  Backspace: "Backspace",
  Delete: "Delete",
  Insert: "Insert",
  Home: "Home",
  End: "End",
  PageUp: "PageUp",
  PageDown: "PageDown",
  ArrowUp: "Up",
  ArrowDown: "Down",
  ArrowLeft: "Left",
  ArrowRight: "Right",
  Minus: "-",
  Equal: "=",
  BracketLeft: "[",
  BracketRight: "]",
  Backslash: "\\",
  Semicolon: ";",
  Quote: "'",
  Comma: ",",
  Period: ".",
  Slash: "/",
  Backquote: "`",
};

function keyFromEvent(e) {
  const c = e.code || "";
  if (/^Key[A-Z]$/.test(c)) return c.slice(3).toLowerCase();
  if (/^Digit[0-9]$/.test(c)) return c.slice(5);
  if (/^Numpad[0-9]$/.test(c)) return "num" + c.slice(6);
  if (/^F([1-9]|1[0-2])$/.test(c)) return c.toLowerCase();
  if (CODE_KEYS[c]) return CODE_KEYS[c];
  return "";
}

function modsFromEvent(e) {
  const m = [];
  if (e.ctrlKey) m.push("Ctrl");
  if (e.altKey) m.push("Alt");
  if (e.shiftKey) m.push("Shift");
  if (e.metaKey) m.push("Super");
  return m;
}

function startRecord() {
  recording = true;
  $("#inputRow").classList.add("recording");
  $("#recordLabel").textContent = "按下组合键…";
  $("#shortcutInput").readOnly = true;
  $("#shortcutInput").value = "";
  $("#shortcutInput").placeholder = "请按下组合键（Esc 取消）";
  $("#shortcutInput").focus();
  showMsg("", "");
}

function stopRecord() {
  recording = false;
  $("#inputRow").classList.remove("recording");
  $("#recordLabel").textContent = "录制";
  $("#shortcutInput").readOnly = false;
  $("#shortcutInput").placeholder = "例如 Ctrl+Alt+Space；留空保存表示自动选择";
}

$("#btnRecord").addEventListener("click", () => (recording ? stopRecord() : startRecord()));

document.addEventListener("keydown", (e) => {
  if (!recording) return;
  if (e.key === "Escape") {
    e.preventDefault();
    stopRecord();
    return;
  }
  const mods = modsFromEvent(e);
  e.preventDefault();
  if (MODIFIER_KEYS.has(e.key)) {
    // 只按了修饰键：显示当前已按下的修饰键预览
    $("#shortcutInput").value = mods.length ? mods.join("+") + "+…" : "";
    return;
  }
  const key = keyFromEvent(e);
  if (!key) return;
  if (!mods.length) {
    showMsg("全局快捷键至少需要包含一个修饰键（Ctrl / Alt / Shift / Win）", "err");
    return;
  }
  $("#shortcutInput").value = [...mods, key].join("+");
  showMsg("", "");
  stopRecord();
});
document.addEventListener("keyup", (e) => {
  if (recording && MODIFIER_KEYS.has(e.key)) {
    const mods = modsFromEvent(e);
    if ($("#shortcutInput").value.endsWith("…")) {
      $("#shortcutInput").value = mods.length ? mods.join("+") + "+…" : "";
    }
  }
});

// ---------- 保存 ----------
async function save(pref) {
  const btnSave = $("#btnSave");
  const btnReset = $("#btnReset");
  btnSave.disabled = true;
  btnReset.disabled = true;
  try {
    const r = await api("/api/settings", { shortcut: pref });
    renderCurrent(r.shortcut, r.notice);
    if (pref) {
      showMsg(`已保存并生效：${r.shortcut}`, "ok");
    } else {
      showMsg(`已恢复自动选择，当前生效：${r.shortcut || "无"}`, "ok");
    }
  } catch (e) {
    showMsg(e.message, "err");
  } finally {
    btnSave.disabled = false;
    btnReset.disabled = false;
  }
}

$("#btnSave").addEventListener("click", () => {
  const value = $("#shortcutInput").value.trim();
  if (recording) stopRecord();
  if (value.includes("…")) {
    showMsg("请先完成组合键录制", "err");
    return;
  }
  save(value);
});

$("#btnReset").addEventListener("click", () => {
  if (recording) stopRecord();
  $("#shortcutInput").value = "";
  save("");
});

(async () => {
  if (!TOKEN) {
    showMsg("缺少授权令牌", "err");
    return;
  }
  try {
    const r = await api("/api/settings");
    renderCurrent(r.shortcut, r.notice);
    $("#version").textContent = r.version ? "v" + r.version : "";
  } catch (e) {
    showMsg(e.message, "err");
  }
})();
