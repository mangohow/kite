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

// ---------- 页签 ----------
const tabs = Array.from(document.querySelectorAll(".tab"));
const panels = { general: $("#panel-general"), appearance: $("#panel-appearance"), llm: $("#panel-llm") };
let appearanceLoaded = false;

function setTab(name) {
  const tab = panels[name] ? name : "general";
  for (const t of tabs) t.classList.toggle("active", t.dataset.tab === tab);
  for (const [k, el] of Object.entries(panels)) el.hidden = k !== tab;
  if (recording && tab !== "general") stopRecord();
  if (tab === "appearance" && !appearanceLoaded) void loadAppearance();
  if (tab === "llm") void loadLLM();
  return tab;
}
window.__kiteSettingsTab = setTab;

tabs.forEach((t) => t.addEventListener("click", () => setTab(t.dataset.tab)));

// ---------- 大模型管理 ----------
const presets = {
  deepseek: { name: "DeepSeek", baseUrl: "https://api.deepseek.com/v1", model: "deepseek-chat" },
  openai: { name: "OpenAI", baseUrl: "https://api.openai.com/v1", model: "gpt-4o-mini" },
  dashscope: { name: "通义千问", baseUrl: "https://dashscope.aliyuncs.com/compatible-mode/v1", model: "qwen-plus" },
  ollama: { name: "Ollama（本地）", baseUrl: "http://127.0.0.1:11434/v1", model: "qwen2.5" },
};

let llmState = { profiles: [], defaultId: "" };
let editingId = null;
let editingHasKey = false;

function llmMsg(text, kind) {
  const el = $("#llmMsg");
  if (!text) {
    el.hidden = true;
    return;
  }
  el.textContent = text;
  el.className = "msg " + (kind === "err" ? "err" : "ok");
  el.hidden = false;
}

function formMsg(text, kind) {
  const el = $("#llmFormMsg");
  if (!text) {
    el.hidden = true;
    return;
  }
  el.textContent = text;
  el.className = "msg " + (kind === "err" ? "err" : "ok");
  el.hidden = false;
}

function applyLLMState(data) {
  if (data && Array.isArray(data.profiles)) llmState.profiles = data.profiles;
  if (data && typeof data.defaultId === "string") llmState.defaultId = data.defaultId;
  renderLLM();
}

function renderLLM() {
  const list = $("#llmList");
  const empty = $("#llmEmpty");
  const items = llmState.profiles || [];
  empty.hidden = items.length > 0;
  list.innerHTML = items
    .map(
      (p) => `
    <div class="llm-item${p.default ? " is-default" : ""}" data-id="${esc(p.id)}">
      <div class="llm-main">
        <div class="llm-title">
          <b>${esc(p.name)}</b>
          <span class="tag model">${esc(p.model)}</span>
          ${p.default ? `<span class="tag default">默认</span>` : ""}
          ${p.hasKey ? `<span class="tag key">Key 已保存</span>` : `<span class="tag key off">未设置 Key</span>`}
        </div>
        <div class="llm-url" title="${esc(p.baseUrl)}">${esc(p.baseUrl)}</div>
      </div>
      <div class="llm-actions">
        ${p.default ? "" : `<button class="btn small" data-default="${esc(p.id)}" type="button">设为默认</button>`}
        <button class="btn small" data-test="${esc(p.id)}" type="button">测试</button>
        <button class="btn small" data-edit="${esc(p.id)}" type="button">编辑</button>
        <button class="btn small danger" data-del="${esc(p.id)}" type="button">删除</button>
      </div>
    </div>`,
    )
    .join("");
}

async function loadLLM() {
  try {
    applyLLMState(await api("/api/llm/profiles"));
  } catch (e) {
    llmMsg(e.message, "err");
  }
}

function openForm(profile) {
  editingId = profile ? profile.id : null;
  editingHasKey = !!(profile && profile.hasKey);
  $("#llmFormTitle").textContent = profile ? "编辑模型" : "添加模型";
  $("#fName").value = profile ? profile.name || "" : "";
  $("#fModel").value = profile ? profile.model || "" : "";
  $("#fBase").value = profile ? profile.baseUrl || "" : "";
  $("#fKey").value = "";
  $("#fKey").placeholder = editingHasKey ? "已保存（留空表示不修改）" : "sk-…（本地模型可留空）";
  $("#fClearKey").checked = false;
  $("#fClearWrap").hidden = !editingHasKey;
  $("#fKeyHint").textContent = editingHasKey
    ? "Key 已加密保存；留空保持不变，勾选上方可清除。"
    : "Key 加密保存，保存后不会再回显。";
  formMsg("", "");
  $("#llmForm").hidden = false;
  $("#fName").focus();
  $("#llmForm").scrollIntoView({ block: "nearest", behavior: "smooth" });
}

function closeForm() {
  editingId = null;
  editingHasKey = false;
  $("#llmForm").hidden = true;
  formMsg("", "");
}

$("#btnAddModel").addEventListener("click", () => openForm(null));
$("#btnCancelModel").addEventListener("click", closeForm);

$("#llmPresets").addEventListener("click", (e) => {
  const chip = e.target.closest("[data-preset]");
  if (!chip) return;
  const p = presets[chip.dataset.preset];
  if (!p) return;
  if (!$("#fName").value.trim()) $("#fName").value = p.name;
  $("#fBase").value = p.baseUrl;
  $("#fModel").value = p.model;
  $("#fKey").focus();
});

async function saveModel() {
  const btn = $("#btnSaveModel");
  btn.disabled = true;
  try {
    const body = {
      name: $("#fName").value.trim(),
      baseUrl: $("#fBase").value.trim(),
      model: $("#fModel").value.trim(),
    };
    if (editingId) body.id = editingId;
    const key = $("#fKey").value.trim();
    if (key) body.apiKey = key;
    if (editingHasKey && $("#fClearKey").checked) body.clearKey = true;
    const res = await api("/api/llm/profiles", body);
    applyLLMState(res);
    llmMsg(editingId ? "已保存修改" : "已添加模型", "ok");
    closeForm();
  } catch (e) {
    formMsg(e.message, "err");
  } finally {
    btn.disabled = false;
  }
}
$("#btnSaveModel").addEventListener("click", saveModel);

async function testModel() {
  const btn = $("#btnTestModel");
  const old = btn.textContent;
  btn.disabled = true;
  btn.textContent = "测试中…";
  formMsg("", "");
  try {
    const body = {
      baseUrl: $("#fBase").value.trim(),
      model: $("#fModel").value.trim(),
    };
    if (editingId) body.id = editingId;
    const key = $("#fKey").value.trim();
    if (key) body.apiKey = key;
    const r = await api("/api/llm/test", body);
    formMsg(`连接成功（${r.latencyMs} ms，${r.model}）：${r.reply || "pong"}`, "ok");
  } catch (e) {
    formMsg(e.message, "err");
  } finally {
    btn.disabled = false;
    btn.textContent = old;
  }
}
$("#btnTestModel").addEventListener("click", testModel);

$("#llmList").addEventListener("click", async (e) => {
  const btn = e.target.closest("button");
  if (!btn) return;
  const row = btn.closest(".llm-item");
  const id = row && row.dataset.id;
  if (!id) return;
  const p = llmState.profiles.find((x) => x.id === id);

  if (btn.dataset.default) {
    try {
      applyLLMState(await api("/api/llm/default", { id }));
      llmMsg(`已把「${p ? p.name : id}」设为默认模型`, "ok");
    } catch (err) {
      llmMsg(err.message, "err");
    }
  } else if (btn.dataset.edit) {
    openForm(p);
  } else if (btn.dataset.del) {
    if (!confirm(`删除模型「${p ? p.name : id}」？`)) return;
    try {
      applyLLMState(await api("/api/llm/profiles?id=" + encodeURIComponent(id), undefined, "DELETE"));
      if (editingId === id) closeForm();
      llmMsg("已删除", "ok");
    } catch (err) {
      llmMsg(err.message, "err");
    }
  } else if (btn.dataset.test) {
    const old = btn.textContent;
    btn.disabled = true;
    btn.textContent = "测试中…";
    try {
      const r = await api("/api/llm/test", { id });
      llmMsg(`「${p ? p.name : id}」连接成功（${r.latencyMs} ms，${r.model}）：${r.reply || "pong"}`, "ok");
    } catch (err) {
      llmMsg(`「${p ? p.name : id}」连接失败：${err.message}`, "err");
    } finally {
      btn.disabled = false;
      btn.textContent = old;
    }
  }
});

// ---------- 外观：不透明度 + 壁纸 ----------
const appearance = { opacity: 1, wallpaper: "", customUrl: "" };
let appearanceTimer = null;
let appearanceMsgTimer = null;

function showAppearanceMsg(text, kind, autoHideMs) {
  const el = $("#appearanceMsg");
  clearTimeout(appearanceMsgTimer);
  if (!text) {
    el.hidden = true;
    return;
  }
  el.textContent = text;
  el.className = "msg " + (kind === "err" ? "err" : "ok");
  el.hidden = false;
  if (autoHideMs > 0) {
    appearanceMsgTimer = setTimeout(() => {
      el.hidden = true;
    }, autoHideMs);
  }
}

function applyAppearanceState(data) {
  if (!data) return;
  if (typeof data.opacity === "number") appearance.opacity = Math.min(1, Math.max(0.3, data.opacity));
  if (typeof data.wallpaper === "string") appearance.wallpaper = data.wallpaper;
  if (typeof data.customUrl === "string") appearance.customUrl = data.customUrl;
  else if (data.customUrl === undefined && data.wallpaper !== "custom") {
    // 保留已有自定义图；首次加载时后端会返回 customUrl（存在文件时）
  }
  renderAppearance();
}

function renderAppearance() {
  const pct = Math.round(appearance.opacity * 100);
  const range = $("#opacityRange");
  // 滑块 thumb 位置按 min..max 的比例计算，轨道填充也必须用同一比例，
  // 否则直接把 56% 当填充宽度会跑在滑块右边（min 是 30 时错位明显）。
  const min = Number(range.min) || 0;
  const max = Number(range.max) || 100;
  const frac = max > min ? ((pct - min) / (max - min)) * 100 : 100;
  range.value = String(pct);
  range.style.setProperty("--pct", Math.min(100, Math.max(0, frac)) + "%");
  $("#opacityValue").textContent = pct + "%";

  const preview = $("#wpPreview");
  const wp = appearance.wallpaper || "";
  const customUsable = wp === "custom" && !!appearance.customUrl;
  preview.dataset.wp = customUsable ? "custom" : wp === "custom" ? "" : wp;
  $("#wpPreviewWindow").style.opacity = String(appearance.opacity);
  const bg = $("#wpPreviewBg");
  if (customUsable) {
    bg.style.backgroundImage = `url("${appearance.customUrl}")`;
  } else {
    bg.style.backgroundImage = "";
  }

  for (const tile of document.querySelectorAll(".wp-tile")) {
    if (tile.id === "wpCustomBtn") tile.classList.toggle("active", wp === "custom");
    else tile.classList.toggle("active", wp === (tile.dataset.wp || ""));
  }
  const customThumb = $("#wpCustomThumb");
  if (appearance.customUrl) {
    customThumb.style.backgroundImage = `url("${appearance.customUrl}")`;
    customThumb.classList.add("has-img");
  } else {
    customThumb.style.backgroundImage = "";
    customThumb.classList.remove("has-img");
  }
}

async function loadAppearance() {
  try {
    const r = await api("/api/appearance");
    appearanceLoaded = true;
    applyAppearanceState(r);
  } catch (e) {
    showAppearanceMsg(e.message, "err");
  }
}

async function saveAppearance(patch) {
  clearTimeout(appearanceTimer);
  try {
    const r = await api("/api/appearance", patch);
    applyAppearanceState(r);
    showAppearanceMsg("已应用", "ok", 1400);
  } catch (e) {
    showAppearanceMsg(e.message, "err");
    void loadAppearance();
  }
}

$("#opacityRange").addEventListener("input", () => {
  const pct = Math.min(100, Math.max(30, Number($("#opacityRange").value) || 100));
  appearance.opacity = Math.round(pct) / 100;
  renderAppearance();
  clearTimeout(appearanceTimer);
  appearanceTimer = setTimeout(() => void saveAppearance({ opacity: appearance.opacity }), 160);
});
$("#opacityRange").addEventListener("change", () => {
  clearTimeout(appearanceTimer);
  void saveAppearance({ opacity: appearance.opacity });
});

$("#wpGrid").addEventListener("click", (e) => {
  const customBtn = e.target.closest("#wpCustomBtn");
  if (customBtn) {
    $("#wpFile").click();
    return;
  }
  const tile = e.target.closest(".wp-tile[data-wp]");
  if (!tile) return;
  const wp = tile.dataset.wp || "";
  appearance.wallpaper = wp;
  renderAppearance();
  void saveAppearance({ wallpaper: wp });
});

async function wallpaperFromFile(file) {
  if (!file) throw new Error("没有选择图片");
  if (!/^image\//.test(file.type || "")) throw new Error("请选择图片文件（PNG / JPEG / WebP / GIF / BMP）");
  if (file.size > 15 * 1024 * 1024) throw new Error("图片过大（上限 15 MB）");
  const url = URL.createObjectURL(file);
  try {
    const img = await new Promise((resolve, reject) => {
      const im = new Image();
      im.onload = () => resolve(im);
      im.onerror = () => reject(new Error("无法读取这张图片"));
      im.src = url;
    });
    const iw = img.naturalWidth || img.width || 1;
    const ih = img.naturalHeight || img.height || 1;
    const maxSide = 1920;
    const scale = Math.min(1, maxSide / Math.max(iw, ih));
    const w = Math.max(1, Math.round(iw * scale));
    const h = Math.max(1, Math.round(ih * scale));
    const canvas = document.createElement("canvas");
    canvas.width = w;
    canvas.height = h;
    const ctx = canvas.getContext("2d");
    ctx.fillStyle = "#0b1120";
    ctx.fillRect(0, 0, w, h);
    ctx.drawImage(img, 0, 0, w, h);
    return canvas.toDataURL("image/jpeg", 0.86);
  } finally {
    URL.revokeObjectURL(url);
  }
}

$("#wpFile").addEventListener("change", async () => {
  const file = $("#wpFile").files && $("#wpFile").files[0];
  $("#wpFile").value = "";
  if (!file) return;
  showAppearanceMsg("正在处理图片…", "ok");
  try {
    const dataUrl = await wallpaperFromFile(file);
    appearance.wallpaper = "custom";
    appearance.customUrl = dataUrl;
    renderAppearance();
    const r = await api("/api/appearance", { wallpaper: "custom", wallpaperData: dataUrl });
    applyAppearanceState(r);
    showAppearanceMsg("壁纸已更新", "ok", 1600);
  } catch (e) {
    showAppearanceMsg(e.message, "err");
  }
});

$("#btnAppearanceReset").addEventListener("click", () => {
  appearance.opacity = 1;
  appearance.wallpaper = "";
  renderAppearance();
  void saveAppearance({ opacity: 1, wallpaper: "" });
});

// 初始页签：hash 里的 tab=llm / tab=appearance 直接打开对应页签。
setTab(params.get("tab") || "general");
if (TOKEN) void loadAppearance();
