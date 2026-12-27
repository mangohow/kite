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
    $("#updateVersion").textContent = r.version ? "v" + r.version : "";
  } catch (e) {
    showMsg(e.message, "err");
  }
})();

// ---------- 软件更新（mygo.Updater） ----------
const updateState = { version: "", available: false };
function updateMsg(text, kind) {
  const el = $("#updateMsg");
  if (!text) { el.hidden = true; return; }
  el.className = "msg " + (kind === "err" ? "err" : "ok");
  el.textContent = text;
  el.hidden = false;
}
$("#btnCheckUpdate").addEventListener("click", async () => {
  const btn = $("#btnCheckUpdate");
  btn.disabled = true;
  updateMsg("正在检查更新…", "ok");
  try {
    const r = await api("/api/update/check");
    if (r.current) $("#updateVersion").textContent = "v" + r.current;
    if (!r.enabled) {
      updateMsg(r.error || "当前构建未启用自动更新", "err");
      return;
    }
    if (!r.ok) {
      updateMsg("检查更新失败：" + (r.error || "未知错误"), "err");
      return;
    }
    if (!r.available) {
      $("#btnInstallUpdate").hidden = true;
      updateMsg("已是最新版本 v" + r.current, "ok");
      return;
    }
    updateState.version = r.version;
    updateState.available = true;
    $("#btnInstallUpdate").hidden = false;
    $("#btnInstallUpdate").textContent = "下载并安装 v" + r.version;
    updateMsg("发现新版本 v" + r.version + (r.date ? "（" + r.date + "）" : "") + (r.notes ? "\n" + r.notes : ""), "ok");
  } catch (e) {
    updateMsg("检查更新失败：" + e.message, "err");
  } finally {
    btn.disabled = false;
  }
});
$("#btnInstallUpdate").addEventListener("click", async () => {
  const btn = $("#btnInstallUpdate");
  btn.disabled = true;
  updateMsg("正在下载并安装更新，请稍候，不要关闭 Kite…", "ok");
  try {
    const r = await api("/api/update/install", {});
    if (!r.ok) throw new Error(r.error || "安装失败");
    updateMsg("更新 v" + r.version + " 已安装，正在重启 Kite…", "ok");
  } catch (e) {
    updateMsg("安装更新失败：" + e.message, "err");
    btn.disabled = false;
  }
});
(async () => {
  const el = $("#updateVersion");
  if (el && $("#version").textContent) el.textContent = $("#version").textContent;
})();

// ---------- 页签 ----------
const tabs = Array.from(document.querySelectorAll(".tab"));
const panels = {
  general: $("#panel-general"),
  appearance: $("#panel-appearance"),
  files: $("#panel-files"),
  schedules: $("#panel-schedules"),
  llm: $("#panel-llm"),
  agent: $("#panel-agent"),
};
let appearanceLoaded = false;
let filesLoaded = false;

function setTab(name) {
  const tab = panels[name] ? name : "general";
  for (const t of tabs) t.classList.toggle("active", t.dataset.tab === tab);
  for (const [k, el] of Object.entries(panels)) el.hidden = k !== tab;
  if (recording && tab !== "general") stopRecord();
  if (tab === "appearance" && !appearanceLoaded) void loadAppearance();
  if (tab === "files" && !filesLoaded) void loadFiles();
  if (tab === "schedules") void loadSchedules();
  if (tab === "llm") void loadLLM();
  if (tab === "agent") void loadAgentSettings();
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
const appearance = { opacity: 1, wallpaper: "", customUrl: "", theme: "auto", blur: 0, dim: 0.44, language: "zh-CN" };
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
  if (typeof data.theme === "string") appearance.theme = data.theme === "light" || data.theme === "dark" ? data.theme : "auto";
  if (typeof data.blur === "number") appearance.blur = Math.min(24, Math.max(0, Math.round(data.blur)));
  if (typeof data.dim === "number") appearance.dim = Math.min(0.8, Math.max(0, data.dim));
  if (typeof data.language === "string") appearance.language = data.language === "en" ? "en" : "zh-CN";
  if (window.KiteI18n) window.KiteI18n.setLang(appearance.language);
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

  // 主题分段 / 语言下拉
  document.querySelectorAll("#themeSeg .seg-btn").forEach((b) => {
    b.classList.toggle("active", (b.dataset.theme || "auto") === appearance.theme);
  });
  const langSel = $("#langSelect");
  if (langSel && langSel.value !== appearance.language) langSel.value = appearance.language;

  // 模糊度 / 压暗滑块
  const blur = Math.min(24, Math.max(0, Math.round(appearance.blur || 0)));
  const dimPct = Math.round(Math.min(0.8, Math.max(0, appearance.dim)) * 100);
  const blurRange = $("#blurRange");
  if (blurRange) {
    blurRange.value = String(blur);
    blurRange.style.setProperty("--pct", ((blur / 24) * 100).toFixed(1) + "%");
    $("#blurValue").textContent = blur + "px";
  }
  const dimRange = $("#dimRange");
  if (dimRange) {
    dimRange.value = String(dimPct);
    dimRange.style.setProperty("--pct", ((dimPct / 80) * 100).toFixed(1) + "%");
    $("#dimValue").textContent = dimPct + "%";
  }

  const preview = $("#wpPreview");
  const wp = appearance.wallpaper || "";
  const customUsable = wp === "custom" && !!appearance.customUrl;
  preview.dataset.wp = customUsable ? "custom" : wp === "custom" ? "" : wp;
  preview.dataset.theme = appearance.theme || "auto";
  preview.style.setProperty("--pv-dim", String(appearance.dim));
  $("#wpPreviewWindow").style.opacity = String(appearance.opacity);
  const bg = $("#wpPreviewBg");
  if (customUsable) {
    bg.style.backgroundImage = `url("${appearance.customUrl}")`;
  } else {
    bg.style.backgroundImage = "";
  }
  if (wp) {
    bg.style.filter = blur > 0 ? `blur(${blur}px)` : "";
    bg.style.transform = blur > 0 ? "scale(1.12)" : "";
  } else {
    bg.style.filter = "";
    bg.style.transform = "";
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

$("#themeSeg").addEventListener("click", (e) => {
  const btn = e.target.closest(".seg-btn");
  if (!btn) return;
  const theme = btn.dataset.theme || "auto";
  appearance.theme = theme === "light" || theme === "dark" ? theme : "auto";
  renderAppearance();
  void saveAppearance({ theme: appearance.theme });
});

$("#langSelect").addEventListener("change", (e) => {
  const lang = e.target.value === "en" ? "en" : "zh-CN";
  appearance.language = lang;
  if (window.KiteI18n) window.KiteI18n.setLang(lang);
  void saveAppearance({ language: lang });
});

function saveBlurDimDebounced(patch) {
  clearTimeout(appearanceTimer);
  appearanceTimer = setTimeout(() => void saveAppearance(patch), 160);
}
$("#blurRange").addEventListener("input", () => {
  appearance.blur = Math.min(24, Math.max(0, Math.round(Number($("#blurRange").value) || 0)));
  renderAppearance();
  saveBlurDimDebounced({ blur: appearance.blur });
});
$("#blurRange").addEventListener("change", () => {
  appearance.blur = Math.min(24, Math.max(0, Math.round(Number($("#blurRange").value) || 0)));
  renderAppearance();
  void saveAppearance({ blur: appearance.blur });
});
$("#dimRange").addEventListener("input", () => {
  const pct = Math.min(80, Math.max(0, Math.round(Number($("#dimRange").value) || 0)));
  appearance.dim = pct / 100;
  renderAppearance();
  saveBlurDimDebounced({ dim: appearance.dim });
});
$("#dimRange").addEventListener("change", () => {
  const pct = Math.min(80, Math.max(0, Math.round(Number($("#dimRange").value) || 0)));
  appearance.dim = pct / 100;
  renderAppearance();
  void saveAppearance({ dim: appearance.dim });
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
  appearance.theme = "auto";
  appearance.blur = 0;
  appearance.dim = 0.44;
  renderAppearance();
  void saveAppearance({ opacity: 1, wallpaper: "", theme: "auto", blur: 0, dim: 0.44 });
});

// ---------- 文件搜索设置 ----------
let filesState = {
  roots: [],
  folders: [],
  defaultFolders: [],
  fixedDrives: [],
  bundled: {},
  channels: null,
  platform: "",
  headless: false,
  esEffective: "",
};

function filesMsg(text, kind) {
  const el = $("#filesMsg");
  if (!text) {
    el.hidden = true;
    return;
  }
  el.textContent = text;
  el.className = "msg " + (kind === "err" ? "err" : "ok");
  el.hidden = false;
}

function fmtSize(n) {
  const v = Number(n) || 0;
  if (v <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  let x = v;
  while (x >= 1024 && i < units.length - 1) {
    x /= 1024;
    i++;
  }
  return i === 0 ? `${v} B` : `${x.toFixed(1)} ${units[i]}`;
}

function filesChannelCards() {
  const ch = filesState.channels || {};
  const b = (ch.bundled && typeof ch.bundled === "object" ? ch.bundled : filesState.bundled) || {};
  const ev = ch.everything || null;
  const es = ch.es || null;
  const cards = [];

  let bBadge = `<span class="tag off">未启用</span>`;
  let bSub = "KITE_EVERYTHING_BUNDLED=0 已禁用，或非 Windows 平台";
  if (b.ready) {
    bBadge = `<span class="tag ok">就绪</span>`;
    bSub = `${b.endpoint || ""} · 实例 ${b.instance || "kite"}${b.dir ? " · " + b.dir : ""}`;
  } else if (b.enabled) {
    bBadge = `<span class="tag warn">启动中</span>`;
    bSub = `实例 ${b.instance || "kite"} · 正在释放 / 建立索引`;
  } else if (filesState.headless) {
    bSub = "--serve 无界面模式不启动内置 Everything";
  } else if (filesState.platform && filesState.platform !== "windows") {
    bSub = "内置绿色版 Everything 仅支持 Windows";
  }
  cards.push(`<div class="chan-card"><div class="chan-top"><b>内置绿色版 Everything</b>${bBadge}</div><div class="chan-sub mono" title="${esc(bSub)}">${esc(bSub)}</div></div>`);

  let evBadge = `<span class="tag off">未检测</span>`;
  let evSub = "点击右上角「检测通道」探测";
  if (ev) {
    if (ev.available) {
      evBadge = `<span class="tag ok">可用</span>`;
      evSub = ev.endpoint || "已连接";
    } else {
      evBadge = `<span class="tag off">不可用</span>`;
      evSub = ev.error || "未探测到 Everything HTTP";
    }
  }
  cards.push(`<div class="chan-card"><div class="chan-top"><b>外部 Everything HTTP</b>${evBadge}</div><div class="chan-sub mono" title="${esc(evSub)}">${esc(evSub)}</div></div>`);

  const esPath = (es && es.path) || filesState.esEffective || "";
  cards.push(
    `<div class="chan-card"><div class="chan-top"><b>es.exe 命令行</b>${
      esPath ? `<span class="tag ok">可用</span>` : `<span class="tag off">未找到</span>`
    }</div><div class="chan-sub mono" title="${esc(esPath || "未配置 es.exe，PATH 中也没有")}">${esc(
      esPath || "未配置 es.exe，PATH 中也没有",
    )}</div></div>`,
  );

  const roots = filesState.roots || [];
  const defs = filesState.defaultFolders || [];
  cards.push(
    `<div class="chan-card"><div class="chan-top"><b>宿主最小索引</b><span class="tag">兜底</span></div><div class="chan-sub">自定义目录 ${roots.length} 个 · 默认目录 ${defs.length} 个</div></div>`,
  );
  return cards.join("");
}

function renderFiles() {
  const list = $("#filesRootList");
  const roots = filesState.roots || [];
  const drives = filesState.fixedDrives || [];
  if (!roots.length) {
    const driveTxt = drives.length ? `（${drives.join("、")}）` : "";
    list.innerHTML = `<li class="root-empty">暂无额外索引目录；内置 Everything 默认索引所有本地磁盘${esc(driveTxt)}以及桌面 / 文档 / 下载目录</li>`;
  } else {
    list.innerHTML = roots
      .map(
        (p) => `<li class="root-item"><span class="root-path" title="${esc(p)}">${esc(p)}</span><button class="root-x" type="button" data-remove-root="${esc(p)}" title="移除">×</button></li>`,
      )
      .join("");
  }
  const folders = filesState.folders || [];
  $("#filesFoldersHint").textContent = folders.length
    ? `内置 Everything 当前索引位置（修改保存后，下次启动 Kite 会自动重启并重建索引；首次全盘索引可能需要几十秒）：${folders.join(" · ")}`
    : "当前没有可索引的目录：未检测到本地固定磁盘，且未配置额外目录。";
  $("#filesChannels").innerHTML = filesChannelCards();
}

function applyFilesPayload(r) {
  filesState = {
    ...filesState,
    roots: Array.isArray(r.roots) ? r.roots.slice() : [],
    folders: r.folders || [],
    defaultFolders: r.defaultFolders || [],
    fixedDrives: r.fixedDrives || [],
    bundled: r.bundled || {},
    platform: r.platform || filesState.platform,
    headless: !!r.headless,
    esEffective: r.esEffective || "",
  };
  $("#fileEvHost").value = r.everythingHost || "";
  $("#fileEvPort").value = r.everythingPort ? String(r.everythingPort) : "";
  $("#fileEsPath").value = r.esPath || "";
  renderFiles();
}

async function refreshFilesChannels(silent) {
  const btn = $("#btnFilesTest");
  btn.disabled = true;
  if (!silent) filesMsg("正在检测索引通道…", "ok");
  try {
    const r = await api("/api/settings/files/test", { query: "" });
    filesState.channels = r.channels || null;
    if (r.channels && r.channels.bundled) filesState.bundled = r.channels.bundled;
    renderFiles();
    if (!silent) filesMsg("通道检测完成", "ok");
  } catch (e) {
    if (!silent) filesMsg("检测失败：" + e.message, "err");
  } finally {
    btn.disabled = false;
  }
}

async function loadFiles() {
  try {
    const r = await api("/api/settings/files");
    filesLoaded = true;
    applyFilesPayload(r);
    filesState.channels = null;
    renderFiles();
    void refreshFilesChannels(true);
  } catch (e) {
    filesLoaded = false;
    filesMsg(e.message, "err");
  }
}

function addRootLocal(raw) {
  const p = String(raw || "").trim();
  if (!p) return;
  if ((filesState.roots || []).includes(p)) {
    filesMsg("该目录已在列表中", "err");
    return;
  }
  if ((filesState.roots || []).length >= 32) {
    filesMsg("索引目录最多 32 个", "err");
    return;
  }
  filesState.roots.push(p);
  renderFiles();
  filesMsg("已添加到列表，点击「保存设置」生效", "ok");
}

async function saveFilesConfig() {
  const btn = $("#btnFilesSave");
  btn.disabled = true;
  const portRaw = $("#fileEvPort").value.trim();
  let port = 0;
  if (portRaw !== "") {
    if (!/^\d+$/.test(portRaw) || Number(portRaw) > 65535) {
      filesMsg("Everything 端口需为 0–65535 的整数（0 表示自动探测 80 / 8080）", "err");
      btn.disabled = false;
      return;
    }
    port = Number(portRaw);
  }
  try {
    const r = await api("/api/settings/files", {
      roots: filesState.roots || [],
      everythingHost: $("#fileEvHost").value.trim(),
      everythingPort: port,
      esPath: $("#fileEsPath").value.trim(),
    });
    const prevRoots = (filesState.roots || []).join("|");
    applyFilesPayload(r);
    filesMsg(
      prevRoots !== (r.roots || []).join("|")
        ? "已保存。索引目录已变化，下次启动 Kite 时会自动重启内置 Everything 并重建索引。"
        : "已保存。",
      "ok",
    );
    void refreshFilesChannels(true);
  } catch (e) {
    filesMsg(e.message, "err");
  } finally {
    btn.disabled = false;
  }
}

async function testFileSearch() {
  const q = $("#fileTestQuery").value.trim();
  if (!q) {
    filesMsg("请输入要测试的文件名关键词", "err");
    $("#fileTestQuery").focus();
    return;
  }
  const btn = $("#btnFileSearchTest");
  btn.disabled = true;
  const box = $("#fileTestResult");
  box.innerHTML = `<div class="file-test-empty">正在搜索…</div>`;
  try {
    const r = await api("/api/settings/files/test", { query: q });
    if (r.channels) {
      filesState.channels = r.channels;
      if (r.channels.bundled) filesState.bundled = r.channels.bundled;
      renderFiles();
    }
    if (!r.ok) {
      box.innerHTML = `<div class="file-test-empty">${esc(r.error || "搜索失败")}</div>`;
      filesMsg("测试搜索失败：" + (r.error || ""), "err");
      return;
    }
    const labels = {
      everything: "外部 Everything HTTP",
      es: "es.exe",
      bundled: "内置 Everything",
      minimal: "宿主最小索引",
    };
    const results = r.results || [];
    let html = `<div class="file-result-head">命中来源 <span class="tag">${esc(
      labels[r.source] || r.source || "未知",
    )}</span><span>${results.length ? `共 ${results.length} 条` : "无结果"}</span></div>`;
    if (results.length) {
      html += results
        .map(
          (f) => `<div class="file-result-item">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">${
            f.isDir
              ? '<path d="M3.5 7.5A2 2 0 0 1 5.5 5.5h4l1.8 2.2h7.2a2 2 0 0 1 2 2v7.8a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2z"/>'
              : '<path d="M7 3.5h7l4 4V19a1.5 1.5 0 0 1-1.5 1.5h-9A1.5 1.5 0 0 1 6 19V5a1.5 1.5 0 0 1 1-1.5z"/><path d="M14 3.5V8h4"/>'
          }</svg>
          <div class="file-result-main"><b title="${esc(f.path)}">${esc(f.name)}</b><span title="${esc(f.path)}">${esc(f.path)}</span></div>
          <span class="file-result-size">${f.isDir ? "目录" : esc(fmtSize(f.size))}</span>
        </div>`,
        )
        .join("");
    } else {
      html += `<div class="file-test-empty">没有找到匹配文件。可检查索引目录、等待内置 Everything 完成首次扫描，或配置外部 Everything。</div>`;
    }
    box.innerHTML = html;
    filesMsg("测试搜索完成", "ok");
  } catch (e) {
    box.innerHTML = `<div class="file-test-empty">${esc(e.message)}</div>`;
    filesMsg("测试搜索失败：" + e.message, "err");
  } finally {
    btn.disabled = false;
  }
}

$("#btnFilesTest").addEventListener("click", () => void refreshFilesChannels(false));
$("#btnFilesSave").addEventListener("click", () => void saveFilesConfig());
$("#btnFileRootAdd").addEventListener("click", () => {
  addRootLocal($("#fileRootInput").value);
  $("#fileRootInput").value = "";
  $("#fileRootInput").focus();
});
$("#fileRootInput").addEventListener("keydown", (e) => {
  if (e.key !== "Enter") return;
  e.preventDefault();
  addRootLocal($("#fileRootInput").value);
  $("#fileRootInput").value = "";
});
$("#btnFileRootPick").addEventListener("click", async () => {
  try {
    const r = await api("/api/dialog/open", { title: "选择要索引的目录", directory: true, multiple: true });
    for (const p of r.paths || []) addRootLocal(p);
  } catch (e) {
    filesMsg("无法打开目录选择框：" + e.message + "（可在输入框中手动粘贴路径）", "err");
  }
});
$("#filesRootList").addEventListener("click", (e) => {
  const btn = e.target.closest("[data-remove-root]");
  if (!btn) return;
  const p = btn.getAttribute("data-remove-root");
  filesState.roots = (filesState.roots || []).filter((x) => x !== p);
  renderFiles();
  filesMsg("已从列表移除，点击「保存设置」生效", "ok");
});
$("#btnFileSearchTest").addEventListener("click", () => void testFileSearch());
$("#fileTestQuery").addEventListener("keydown", (e) => {
  if (e.key === "Enter") {
    e.preventDefault();
    void testFileSearch();
  }
});

// ---------- 后台任务管理 ----------
let schedState = {
  tasks: [],
  stats: {},
  maxConcurrent: 1,
  timeoutSec: 60,
  runsFor: null,
  runs: [],
  confirmKey: "",
  confirmTimer: null,
};

function schedMsg(text, kind) {
  const el = $("#schedMsg");
  if (!text) {
    el.hidden = true;
    return;
  }
  el.textContent = text;
  el.className = "msg " + (kind === "err" ? "err" : "ok");
  el.hidden = false;
}

function fmtTime(ms) {
  if (!ms) return "—";
  const d = new Date(ms);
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

function fmtDuration(ms) {
  const v = Math.max(0, Number(ms) || 0);
  if (v < 1000) return `${v}ms`;
  if (v < 60000) return `${(v / 1000).toFixed(1)}s`;
  return `${Math.floor(v / 60000)}m${Math.round((v % 60000) / 1000)}s`;
}

function fmtInterval(ms) {
  const v = Number(ms) || 0;
  if (v % 3600000 === 0) return `${v / 3600000} 小时`;
  if (v % 60000 === 0) return `${v / 60000} 分钟`;
  if (v % 1000 === 0) return `${v / 1000} 秒`;
  return `${v} 毫秒`;
}

function schedTriggerText(t) {
  if (t.cron) return `cron  ${t.cron}`;
  if (t.intervalMs) return `每 ${fmtInterval(t.intervalMs)}`;
  if (t.oneShotAt) return `一次性 ${fmtTime(t.oneShotAt)}`;
  return "未设置触发";
}

function schedModeLabel(mode) {
  return { host: "仅活跃页", launch: "隐藏页", both: "活跃页 / 隐藏页" }[mode] || mode || "both";
}

function schedStatusTag(status) {
  const map = {
    success: ["成功", "ok"],
    failure: ["失败", "err"],
    timeout: ["超时", "warn"],
    skipped: ["跳过", "off"],
    running: ["运行中", "mode"],
  };
  const x = map[status] || [status || "未知", "off"];
  return `<span class="tag ${x[1]}">${esc(x[0])}</span>`;
}

function schedStatusLabel(status) {
  return { success: "成功", failure: "失败", timeout: "超时", skipped: "跳过", running: "运行中" }[status] || status || "未知";
}

function renderSchedules() {
  const tasks = schedState.tasks || [];
  const stats = schedState.stats || {};
  const counts = stats.statusCounts || {};
  $("#schedEmpty").hidden = tasks.length > 0;
  $("#schedSummary").innerHTML = [
    `<span class="stat">任务 <b>${tasks.length}</b></span>`,
    `<span class="stat">启用 <b>${stats.enabled != null ? stats.enabled : tasks.filter((t) => t.enabled).length}</b></span>`,
    `<span class="stat">运行中 <b>${stats.running || 0}</b></span>`,
    `<span class="stat">成功 <b>${counts.success || 0}</b></span>`,
    `<span class="stat">失败 / 超时 <b>${(counts.failure || 0) + (counts.timeout || 0)}</b></span>`,
    `<span class="stat">并发上限 <b>${schedState.maxConcurrent || 1}</b></span>`,
  ].join("");
  $("#schedList").innerHTML = tasks
    .map((t) => {
      const key = `${t.pluginId}\u0000${t.code}`;
      const lr = t.lastRun;
      const confirm = schedState.confirmKey === key;
      return `<div class="sched-item${t.enabled ? "" : " is-off"}" data-plugin="${esc(t.pluginId)}" data-code="${esc(t.code)}">
        <div class="sched-main">
          <div class="sched-title">
            <b>${esc(t.pluginName || t.pluginId)} · ${esc(t.code)}</b>
            ${t.enabled ? `<span class="tag ok">启用中</span>` : `<span class="tag off">已暂停</span>`}
            ${t.running > 0 ? `<span class="tag mode">运行中 ${t.running}</span>` : ""}
            ${t.pluginAvailable === false ? `<span class="tag err" title="插件不存在 / 已禁用 / 未授权">插件不可用</span>` : ""}
            <span class="tag mode">${esc(schedModeLabel(t.mode))}</span>
          </div>
          <div class="sched-rule">${esc(schedTriggerText(t))}${
            t.payloadPreview ? ` <span class="payload">· payload ${esc(t.payloadPreview)}</span>` : ""
          }</div>
          <div class="sched-meta">
            <span>下次运行 ${esc(t.enabled ? fmtTime(t.nextRunAt) : "—（已暂停）")}</span>
            <span>上次运行 ${
              lr
                ? `${schedStatusTag(lr.status)} ${esc(fmtTime(lr.startedAt))}${
                    lr.durationMs ? " · " + esc(fmtDuration(lr.durationMs)) : ""
                  }`
                : "暂无记录"
            }</span>
            ${lr && lr.error ? `<span class="err-text" title="${esc(lr.error)}">${esc(lr.error)}</span>` : ""}
          </div>
        </div>
        <div class="sched-actions">
          <button class="btn small" type="button" data-sched-run title="立即执行一次（不改变下次计划时间）">立即运行</button>
          <button class="btn small" type="button" data-sched-toggle>${t.enabled ? "暂停" : "启用"}</button>
          <button class="btn small" type="button" data-sched-runs>记录</button>
          <button class="btn small danger${confirm ? " confirming" : ""}" type="button" data-sched-delete>${
            confirm ? "确认删除" : "删除"
          }</button>
        </div>
      </div>`;
    })
    .join("");
}

function renderSchedRuns() {
  const box = $("#schedRunsBox");
  const runs = schedState.runs || [];
  if (!runs.length) {
    box.innerHTML = `<div class="runs-empty">暂无运行记录</div>`;
    return;
  }
  box.innerHTML = `<table class="runs-table">
    <thead><tr><th>开始时间</th><th>状态</th><th>耗时</th><th>错误 / 说明</th></tr></thead>
    <tbody>${runs
      .map(
        (r) => `<tr>
          <td class="mono">${esc(fmtTime(r.startedAt))}</td>
          <td>${schedStatusTag(r.status)}</td>
          <td class="mono">${r.durationMs ? esc(fmtDuration(r.durationMs)) : "—"}</td>
          <td class="err-text">${esc(r.error || "—")}</td>
        </tr>`,
      )
      .join("")}</tbody>
  </table>`;
}

async function loadSchedRuns(target) {
  schedState.runsFor = target;
  $("#schedRunsCard").hidden = false;
  $("#schedRunsTitle").textContent = `${target.title} · 运行记录`;
  $("#schedRunsSub").textContent = "最近 50 次执行（宿主 SQLite 持久化）";
  const box = $("#schedRunsBox");
  box.innerHTML = `<div class="runs-empty">加载中…</div>`;
  try {
    const r = await api(
      `/api/schedules/runs?pluginId=${encodeURIComponent(target.pluginId)}&code=${encodeURIComponent(target.code)}&limit=50`,
    );
    if (!schedState.runsFor || schedState.runsFor.pluginId !== target.pluginId || schedState.runsFor.code !== target.code) return;
    schedState.runs = r.runs || [];
    renderSchedRuns();
  } catch (e) {
    box.innerHTML = `<div class="runs-empty">加载失败：${esc(e.message)}</div>`;
  }
}

function closeSchedRuns() {
  schedState.runsFor = null;
  schedState.runs = [];
  $("#schedRunsCard").hidden = true;
}

async function loadSchedules() {
  const btn = $("#btnSchedRefresh");
  if (btn) btn.disabled = true;
  try {
    const r = await api("/api/schedules");
    schedState.tasks = r.tasks || [];
    schedState.stats = r.stats || {};
    schedState.maxConcurrent = r.maxConcurrent || 1;
    schedState.timeoutSec = r.timeoutSec || 60;
    if (schedState.runsFor && !schedState.tasks.some((t) => t.pluginId === schedState.runsFor.pluginId && t.code === schedState.runsFor.code)) {
      closeSchedRuns();
    }
    renderSchedules();
  } catch (e) {
    schedMsg(e.message, "err");
  } finally {
    if (btn) btn.disabled = false;
  }
}

function schedTask(pluginId, code) {
  return (schedState.tasks || []).find((t) => t.pluginId === pluginId && t.code === code) || null;
}

$("#btnSchedRefresh").addEventListener("click", () => {
  schedMsg("", "");
  void loadSchedules().then(() => {
    if (schedState.runsFor) void loadSchedRuns(schedState.runsFor);
  });
});
$("#btnCloseSchedRuns").addEventListener("click", () => closeSchedRuns());

$("#schedList").addEventListener("click", async (e) => {
  const item = e.target.closest(".sched-item");
  if (!item) return;
  const pluginId = item.dataset.plugin;
  const code = item.dataset.code;
  const key = `${pluginId}\u0000${code}`;
  const task = schedTask(pluginId, code);

  const deleteBtn = e.target.closest("[data-sched-delete]");
  if (deleteBtn) {
    if (schedState.confirmKey !== key) {
      schedState.confirmKey = key;
      clearTimeout(schedState.confirmTimer);
      schedState.confirmTimer = setTimeout(() => {
        if (schedState.confirmKey === key) {
          schedState.confirmKey = "";
          renderSchedules();
        }
      }, 4000);
      renderSchedules();
      schedMsg("再次点击「确认删除」将删除该任务定义与全部运行记录，无法恢复", "ok");
      return;
    }
    schedState.confirmKey = "";
    clearTimeout(schedState.confirmTimer);
    deleteBtn.disabled = true;
    try {
      await api("/api/schedules/delete", { pluginId, code });
      schedMsg(`已删除任务 ${code}（含运行记录）`, "ok");
      if (schedState.runsFor && schedState.runsFor.pluginId === pluginId && schedState.runsFor.code === code) closeSchedRuns();
      await loadSchedules();
    } catch (err) {
      schedMsg("删除失败：" + err.message, "err");
      deleteBtn.disabled = false;
    }
    return;
  }
  if (schedState.confirmKey && schedState.confirmKey !== key) {
    schedState.confirmKey = "";
    clearTimeout(schedState.confirmTimer);
    renderSchedules();
  }

  const toggleBtn = e.target.closest("[data-sched-toggle]");
  if (toggleBtn) {
    if (!task) return;
    toggleBtn.disabled = true;
    try {
      const r = await api("/api/schedules/toggle", { pluginId, code, enabled: !task.enabled });
      schedMsg(r.enabled ? `已启用 ${code}，下次运行 ${fmtTime(r.nextRunAt)}` : `已暂停 ${code}`, "ok");
      await loadSchedules();
    } catch (err) {
      schedMsg("操作失败：" + err.message, "err");
      toggleBtn.disabled = false;
    }
    return;
  }

  const runBtn = e.target.closest("[data-sched-run]");
  if (runBtn) {
    runBtn.disabled = true;
    schedMsg(`正在运行 ${code}…（最长等待 ${schedState.timeoutSec || 60} 秒）`, "ok");
    try {
      const r = await api("/api/schedules/run", { pluginId, code });
      if (r.status === "success") {
        schedMsg(`运行成功 · ${code} · 耗时 ${fmtDuration(r.durationMs || 0)}`, "ok");
      } else {
        schedMsg(`运行结果：${schedStatusLabel(r.status)}${r.error ? " — " + r.error : ""}`, "err");
      }
      await loadSchedules();
      if (schedState.runsFor && schedState.runsFor.pluginId === pluginId && schedState.runsFor.code === code) {
        await loadSchedRuns(schedState.runsFor);
      }
    } catch (err) {
      schedMsg("运行失败：" + err.message, "err");
      runBtn.disabled = false;
    }
    return;
  }

  const runsBtn = e.target.closest("[data-sched-runs]");
  if (runsBtn) {
    void loadSchedRuns({
      pluginId,
      code,
      title: `${(task && task.pluginName) || pluginId} · ${code}`,
    });
    $("#schedRunsCard").scrollIntoView({ behavior: "smooth", block: "nearest" });
  }
});

// 初始页签：hash 里的 tab=llm / tab=appearance 直接打开对应页签。
setTab(params.get("tab") || "general");
if (TOKEN) void loadAppearance();

// ---------- Agent 全局设置 ----------
const agentSettingsDefaults = { contextWindow: 32000, compressAt: 70, maxSteps: 8, maxToolResultChars: 24000 };
let agentSettingsLoaded = false;
function agentSettingsMsg(text, kind) {
  const el = $("#agentSettingsMsg");
  if (!el) return;
  if (!text) { el.hidden = true; return; }
  el.className = "msg " + (kind === "err" ? "err" : "ok");
  el.textContent = text;
  el.hidden = false;
}
function applyAgentSettings(data) {
  if (!data) return;
  const d = data.defaults || agentSettingsDefaults;
  Object.assign(agentSettingsDefaults, d);
  const set = (id, v) => { const el = $(id); if (el) el.value = v; };
  set("#agentContextWindow", data.contextWindow || agentSettingsDefaults.contextWindow);
  set("#agentCompressAt", data.compressAt || agentSettingsDefaults.compressAt);
  set("#agentMaxSteps", data.maxSteps || agentSettingsDefaults.maxSteps);
  set("#agentMaxToolResultChars", data.maxToolResultChars || agentSettingsDefaults.maxToolResultChars);
}
async function loadAgentSettings() {
  if (agentSettingsLoaded) return;
  try {
    const r = await api("/api/agent/settings");
    applyAgentSettings(r);
    agentSettingsLoaded = true;
  } catch (e) {
    agentSettingsMsg("读取 Agent 设置失败：" + e.message, "err");
  }
}
async function saveAgentSettings() {
  const btn = $("#btnSaveAgent");
  const payload = {
    contextWindow: Math.round(Number($("#agentContextWindow").value)),
    compressAt: Math.round(Number($("#agentCompressAt").value)),
    maxSteps: Math.round(Number($("#agentMaxSteps").value)),
    maxToolResultChars: Math.round(Number($("#agentMaxToolResultChars").value)),
  };
  if (!Number.isFinite(payload.contextWindow) || !Number.isFinite(payload.compressAt) || !Number.isFinite(payload.maxSteps) || !Number.isFinite(payload.maxToolResultChars)) {
    agentSettingsMsg("请填写有效的数字", "err");
    return;
  }
  if (btn) btn.disabled = true;
  try {
    const r = await api("/api/agent/settings", payload);
    applyAgentSettings(r);
    agentSettingsMsg("已保存，所有插件的 Agent 将使用新配置", "ok");
  } catch (e) {
    agentSettingsMsg("保存失败：" + e.message, "err");
  } finally {
    if (btn) btn.disabled = false;
  }
}
if ($("#btnSaveAgent")) $("#btnSaveAgent").addEventListener("click", () => void saveAgentSettings());
if ($("#btnResetAgent")) $("#btnResetAgent").addEventListener("click", async () => {
  const d = agentSettingsDefaults;
  const el = (id, v) => { const x = $(id); if (x) x.value = v; };
  el("#agentContextWindow", d.contextWindow); el("#agentCompressAt", d.compressAt);
  el("#agentMaxSteps", d.maxSteps); el("#agentMaxToolResultChars", d.maxToolResultChars);
  agentSettingsLoaded = false;
  try {
    const r = await api("/api/agent/settings", {
      contextWindow: d.contextWindow, compressAt: d.compressAt, maxSteps: d.maxSteps, maxToolResultChars: d.maxToolResultChars,
    });
    applyAgentSettings(r);
    agentSettingsMsg("已恢复默认值并保存", "ok");
  } catch (e) {
    agentSettingsMsg("恢复默认失败：" + e.message, "err");
  }
});
if (params.get("tab") === "agent") void loadAgentSettings();
