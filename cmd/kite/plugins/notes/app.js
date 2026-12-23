(function () {
  "use strict";

  const TOKEN = new URLSearchParams(location.hash.slice(1) || location.search.slice(1)).get("token") || "";
  const HIDDEN = new URLSearchParams(location.hash.slice(1) || location.search.slice(1)).get("hidden") === "1";
  const STORAGE_KEY = "notes.v1";
  const PENDING_KEY = "notes.pendingOpen";
  const $ = (sel) => document.querySelector(sel);

  function esc(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  async function api(path, opts) {
    const res = await fetch(path, {
      method: (opts && opts.method) || "GET",
      headers: { "X-Kite-Token": TOKEN, "Content-Type": "application/json" },
      body: opts && opts.body !== undefined ? JSON.stringify(opts.body) : undefined,
    });
    let data = null;
    try { data = await res.json(); } catch (_) {}
    if (!res.ok) throw new Error((data && data.error) || "请求失败：" + res.status);
    return data;
  }

  // 存储优先走宿主桥接 utools.storage（storage 权限），dev --serve 环境下退回同协议的 HTTP 接口。
  const store = {
    async get(key) {
      if (window.utools && window.utools.storage) {
        try { return await window.utools.storage.getItem(key); } catch (_) {}
      }
      try {
        const r = await api("/api/storage/kv?key=" + encodeURIComponent(key));
        return r && r.exists ? r.value : null;
      } catch (_) {
        return null;
      }
    },
    async set(key, value) {
      if (window.utools && window.utools.storage) {
        await window.utools.storage.setItem(key, value);
        return;
      }
      await api("/api/storage/kv?key=" + encodeURIComponent(key), { method: "PUT", body: { value } });
    },
  };

  let toastTimer = 0;
  function toast(msg, isError) {
    const el = $("#toast");
    if (!el) return;
    el.textContent = msg;
    el.className = "toast" + (isError ? " error" : "");
    el.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => (el.hidden = true), 2400);
  }

  function uid() {
    return "n" + Date.now().toString(36) + Math.random().toString(36).slice(2, 7);
  }

  function welcomeNote() {
    const t = Date.now();
    return {
      id: uid(),
      title: "欢迎使用备忘录",
      content:
        "这里是你的第一条备忘录。\n\n" +
        "· 编辑内容会自动保存到本机\n" +
        "· Ctrl + N 新建，Ctrl + S 立即保存\n" +
        "· 在启动器输入 >memo:关键词 可以搜索备忘录并直接打开或复制\n\n" +
        "点击左上角「新建备忘录」，开始记录你的想法吧。",
      pinned: true,
      createdAt: t,
      updatedAt: t,
    };
  }

  async function loadNotes(seed) {
    let raw = null;
    try { raw = await store.get(STORAGE_KEY); } catch (_) {}
    if (Array.isArray(raw)) {
      return raw
        .filter((n) => n && typeof n === "object" && n.id)
        .map((n) => ({
          id: String(n.id),
          title: String(n.title || ""),
          content: String(n.content || ""),
          pinned: !!n.pinned,
          createdAt: Number(n.createdAt) || Date.now(),
          updatedAt: Number(n.updatedAt) || Number(n.createdAt) || Date.now(),
        }));
    }
    if (seed) {
      const first = [welcomeNote()];
      try { await store.set(STORAGE_KEY, first); } catch (_) {}
      return first;
    }
    return [];
  }

  function sortNotes(list) {
    return list.slice().sort((a, b) => {
      if (a.pinned !== b.pinned) return a.pinned ? -1 : 1;
      return b.updatedAt - a.updatedAt;
    });
  }

  function displayTitle(n) {
    return (n && n.title && n.title.trim()) || "无标题备忘录";
  }

  function snippet(content, max) {
    const s = String(content || "").replace(/\s+/g, " ").trim();
    if (!s) return "";
    return s.length > max ? s.slice(0, max) + "…" : s;
  }

  function fmtTimeShort(ms) {
    const d = new Date(ms);
    const now = new Date();
    const sameDay = d.toDateString() === now.toDateString();
    const pad = (x) => String(x).padStart(2, "0");
    if (sameDay) return pad(d.getHours()) + ":" + pad(d.getMinutes());
    if (d.getFullYear() === now.getFullYear()) return pad(d.getMonth() + 1) + "-" + pad(d.getDate());
    return d.getFullYear() + "-" + pad(d.getMonth() + 1) + "-" + pad(d.getDate());
  }

  function fmtTimeFull(ms) {
    const d = new Date(ms);
    const pad = (x) => String(x).padStart(2, "0");
    return d.getFullYear() + "-" + pad(d.getMonth() + 1) + "-" + pad(d.getDate()) + " " + pad(d.getHours()) + ":" + pad(d.getMinutes());
  }

  /* ---------- 启动器 > 命令（隐藏页 / 活跃页均会加载本脚本） ---------- */
  if (window.utools && typeof window.utools.onCommand === "function") {
    window.utools.onCommand("memo", async (query) => {
      const q = String(query == null ? "" : query).trim().toLowerCase();
      const notes = sortNotes(await loadNotes(true));
      const matched = notes.filter((n) => {
        if (!n.title.trim() && !n.content.trim()) return false; // 跳过尚未填写的空白笔记
        if (!q) return true;
        return (n.title + "\n" + n.content).toLowerCase().includes(q);
      });
      const items = matched.slice(0, 30).map((n) => {
        const meta = (n.pinned ? "已置顶 · " : "") + fmtTimeFull(n.updatedAt);
        const sn = snippet(n.content, 46);
        return {
          id: n.id,
          icon: "doc",
          title: displayTitle(n),
          subtitle: sn ? meta + " · " + sn : meta + " ·（暂无内容）",
          defaultAction: "open",
          buttons: [
            { id: "open", label: "打开", icon: "external", primary: true },
            { id: "copy", label: "复制内容", icon: "copy" },
          ],
        };
      });
      let message = "";
      if (!items.length) {
        message = q ? '没有找到包含 "' + String(query).trim() + '" 的备忘录' : "还没有备忘录，打开备忘录插件新建一条吧";
      } else {
        message = "共 " + items.length + " 条备忘录" + (q ? "（按关键词筛选）" : "");
      }
      return { items, message };
    });

    window.utools.onCommandAction("memo", async ({ itemId, action }) => {
      const id = String(itemId || "");
      const notes = await loadNotes(false);
      const note = notes.find((n) => n.id === id);
      if (!note) return { ok: false, error: "备忘录不存在或已被删除" };
      const act = String(action || "open");
      if (act === "copy") {
        const content = note.content || note.title || "";
        return { ok: true, copy: content, keepOpen: true, text: "已复制备忘录「" + displayTitle(note) + "」" };
      }
      if (act === "open" || act === "default") {
        try {
          await store.set(PENDING_KEY, id);
          await api("/api/plugin/open-self", { method: "POST" });
        } catch (e) {
          return { ok: false, error: "打开备忘录失败：" + (e && e.message ? e.message : e) };
        }
        return { ok: true };
      }
      return { ok: false, error: "不支持的操作：" + act };
    });
  }

  if (HIDDEN) return; // 隐藏页只负责响应 > 命令，不渲染界面

  /* ---------- 页面状态 ---------- */
  let notes = [];
  let currentId = "";
  let searchText = "";
  let saveTimer = 0;
  let saveState = "saved"; // saved | saving | error
  let deleteArmed = false;
  let deleteTimer = 0;

  function currentNote() {
    return notes.find((n) => n.id === currentId) || null;
  }

  function setSaveState(state, text) {
    saveState = state;
    const el = $("#saveState");
    if (!el) return;
    el.className = "save-state " + state;
    el.textContent = text || (state === "saving" ? "保存中…" : state === "error" ? "保存失败" : "已保存");
  }

  async function persistNow() {
    clearTimeout(saveTimer);
    saveTimer = 0;
    setSaveState("saving");
    try {
      await store.set(STORAGE_KEY, notes);
      setSaveState("saved");
    } catch (e) {
      setSaveState("error");
      toast("保存失败：" + (e && e.message ? e.message : e), true);
    }
  }

  function scheduleSave() {
    setSaveState("saving");
    clearTimeout(saveTimer);
    saveTimer = setTimeout(persistNow, 380);
  }

  function highlight(text, q) {
    const src = String(text || "");
    if (!q) return esc(src);
    const lower = src.toLowerCase();
    const needle = q.toLowerCase();
    let out = "";
    let from = 0;
    for (;;) {
      const i = lower.indexOf(needle, from);
      if (i < 0) {
        out += esc(src.slice(from));
        break;
      }
      out += esc(src.slice(from, i)) + "<mark>" + esc(src.slice(i, i + needle.length)) + "</mark>";
      from = i + needle.length;
      if (!needle.length) break;
    }
    return out;
  }

  function filteredNotes() {
    const q = searchText.trim().toLowerCase();
    const sorted = sortNotes(notes);
    if (!q) return sorted;
    return sorted.filter((n) => (n.title + "\n" + n.content).toLowerCase().includes(q));
  }

  function renderList() {
    const q = searchText.trim();
    const list = filteredNotes();
    const box = $("#noteList");
    const empty = $("#listEmpty");
    $("#countHint").textContent = notes.length + " 条笔记";
    if (!list.length) {
      box.innerHTML = "";
      empty.hidden = false;
      if (q && notes.length) {
        $("#listEmptyTitle").textContent = "没有匹配的备忘录";
        $("#listEmptySub").textContent = "换个关键词试试，或清空搜索框";
      } else {
        $("#listEmptyTitle").textContent = "还没有备忘录";
        $("#listEmptySub").textContent = "点击上方「新建备忘录」开始记录";
      }
      return;
    }
    empty.hidden = true;
    box.innerHTML = list
      .map((n) => {
        const title = displayTitle(n);
        const sn = snippet(n.content, 60);
        return (
          '<button type="button" class="note-item' + (n.id === currentId ? " active" : "") + '" data-id="' + esc(n.id) + '">' +
          '<span class="ni-top"><span class="ni-title">' + highlight(title, q) + "</span>" +
          (n.pinned ? '<span class="ni-pin">置顶</span>' : "") +
          "</span>" +
          '<span class="ni-snippet">' + (sn ? highlight(sn, q) : "（暂无内容）") + "</span>" +
          '<span class="ni-time">' + esc(fmtTimeShort(n.updatedAt)) + "</span>" +
          "</button>"
        );
      })
      .join("");
    const active = box.querySelector(".note-item.active");
    if (active) active.scrollIntoView({ block: "nearest" });
  }

  /* ---------- 行号边栏（自动换行时仍与每条逻辑行首行对齐） ---------- */
  let gutterRaf = 0;
  let gutterKey = "";
  let activeLineEl = null;
  let gutterObserver = null;

  function syncGutterScroll() {
    const body = $("#noteBody");
    const inner = $("#lineGutterInner");
    if (!body || !inner) return;
    inner.style.transform = "translateY(" + -body.scrollTop + "px)";
  }

  // 用隐藏镜像按正文同样的宽度 / 字体 / 换行规则排版，逐行量出视觉高度
  function measureVisualLines(text) {
    const body = $("#noteBody");
    const mirror = $("#lineMirror");
    if (!body || !mirror) return [];
    const cs = getComputedStyle(body);
    mirror.style.fontFamily = cs.fontFamily;
    mirror.style.fontSize = cs.fontSize;
    mirror.style.fontWeight = cs.fontWeight;
    mirror.style.fontStyle = cs.fontStyle;
    mirror.style.letterSpacing = cs.letterSpacing;
    mirror.style.lineHeight = cs.lineHeight;
    mirror.style.tabSize = cs.tabSize;
    mirror.style.paddingLeft = cs.paddingLeft;
    mirror.style.paddingRight = cs.paddingRight;
    const gutter = $("#lineGutter");
    mirror.style.left = (gutter ? gutter.offsetWidth : 0) + "px";
    mirror.style.right = Math.max(0, body.offsetWidth - body.clientWidth) + "px"; // 扣除纵向滚动条宽度
    const lines = String(text == null ? "" : text).split("\n");
    const frag = document.createDocumentFragment();
    for (let i = 0; i < lines.length; i++) {
      const d = document.createElement("div");
      d.className = "lm-line";
      d.textContent = lines[i].length ? lines[i] : "\u200b";
      frag.appendChild(d);
    }
    mirror.replaceChildren(frag);
    const nodes = mirror.children;
    const heights = new Array(nodes.length);
    for (let i = 0; i < nodes.length; i++) heights[i] = nodes[i].getBoundingClientRect().height;
    return heights;
  }

  function updateActiveLine() {
    const body = $("#noteBody");
    const inner = $("#lineGutterInner");
    if (!body || !inner) return;
    if (activeLineEl) activeLineEl.classList.remove("active");
    activeLineEl = null;
    if (document.activeElement !== body) return;
    const before = body.value.slice(0, body.selectionStart || 0);
    let line = 0;
    for (let i = 0; i < before.length; i++) if (before.charCodeAt(i) === 10) line++;
    const node = inner.children[Math.min(line, inner.children.length - 1)];
    if (node) {
      node.classList.add("active");
      activeLineEl = node;
    }
  }

  function renderGutter() {
    const body = $("#noteBody");
    const inner = $("#lineGutterInner");
    const editor = $("#editor");
    if (!body || !inner || !editor || editor.hidden) return;
    const cs = getComputedStyle(body);
    inner.style.paddingTop = cs.paddingTop;
    inner.style.paddingBottom = cs.paddingBottom;
    inner.style.lineHeight = cs.lineHeight;
    const heights = measureVisualLines(body.value);
    const key = heights.length + "|" + heights.join(",");
    if (key !== gutterKey) {
      gutterKey = key;
      const frag = document.createDocumentFragment();
      for (let i = 0; i < heights.length; i++) {
        const d = document.createElement("div");
        d.className = "ln";
        d.textContent = String(i + 1);
        d.style.height = heights[i] + "px";
        frag.appendChild(d);
      }
      inner.replaceChildren(frag);
      activeLineEl = null;
    }
    updateActiveLine();
    syncGutterScroll();
  }

  function scheduleGutter() {
    if (gutterRaf) return;
    gutterRaf = requestAnimationFrame(() => {
      gutterRaf = 0;
      renderGutter();
    });
  }

  function renderEditor() {
    const n = currentNote();
    const welcome = $("#welcome");
    const editor = $("#editor");
    if (!n) {
      welcome.hidden = false;
      editor.hidden = true;
      return;
    }
    welcome.hidden = true;
    editor.hidden = false;
    const titleEl = $("#noteTitle");
    const bodyEl = $("#noteBody");
    if (titleEl.value !== n.title) titleEl.value = n.title;
    if (bodyEl.value !== n.content) bodyEl.value = n.content;
    const chars = n.content.replace(/\s/g, "").length;
    const lineCount = n.content ? n.content.split("\n").length : 1;
    $("#noteMeta").textContent = "更新于 " + fmtTimeFull(n.updatedAt) + " · " + chars + " 字 · " + lineCount + " 行";
    $("#btnPin").textContent = n.pinned ? "取消置顶" : "置顶";
    const del = $("#btnDelete");
    del.textContent = deleteArmed ? "确认删除" : "删除";
    del.classList.toggle("confirming", deleteArmed);
    $("#btnCopy").disabled = !(n.title.trim() || n.content.trim());
    scheduleGutter();
  }

  function selectNote(id) {
    if (deleteArmed) disarmDelete();
    currentId = id || "";
    renderList();
    renderEditor();
  }

  function disarmDelete() {
    deleteArmed = false;
    clearTimeout(deleteTimer);
    renderEditor();
  }

  function newNote() {
    const t = Date.now();
    const n = { id: uid(), title: "", content: "", pinned: false, createdAt: t, updatedAt: t };
    notes.unshift(n);
    currentId = n.id;
    if (searchText) {
      searchText = "";
      $("#search").value = "";
    }
    renderList();
    renderEditor();
    scheduleSave();
    $("#noteTitle").focus();
  }

  function deleteCurrent() {
    const n = currentNote();
    if (!n) return;
    notes = notes.filter((x) => x.id !== n.id);
    const rest = filteredNotes();
    currentId = rest.length ? rest[0].id : "";
    deleteArmed = false;
    clearTimeout(deleteTimer);
    renderList();
    renderEditor();
    toast("已删除备忘录「" + displayTitle(n) + "」");
    persistNow();
  }

  async function copyContent() {
    const n = currentNote();
    if (!n) return;
    const text = n.content || n.title;
    if (!text.trim()) return toast("当前备忘录没有可复制的内容", true);
    try {
      await api("/api/clipboard", { method: "POST", body: { text } });
      toast("已复制备忘录内容");
    } catch (e) {
      toast("复制失败：" + (e && e.message ? e.message : e), true);
    }
  }

  async function checkPendingOpen() {
    try {
      const id = await store.get(PENDING_KEY);
      if (!id) return;
      await store.set(PENDING_KEY, null);
      if (notes.some((n) => n.id === id)) {
        selectNote(String(id));
      }
    } catch (_) {}
  }

  function onEdit() {
    const n = currentNote();
    if (!n) return;
    n.title = $("#noteTitle").value;
    n.content = $("#noteBody").value;
    n.updatedAt = Date.now();
    renderList();
    renderEditor();
    scheduleSave();
  }

  function bind() {
    $("#btnNew").addEventListener("click", newNote);
    $("#btnWelcomeNew").addEventListener("click", newNote);
    $("#search").addEventListener("input", (e) => {
      searchText = e.target.value;
      renderList();
    });
    $("#noteList").addEventListener("click", (e) => {
      const item = e.target.closest(".note-item");
      if (!item) return;
      selectNote(item.dataset.id);
    });
    $("#noteTitle").addEventListener("input", onEdit);
    $("#noteBody").addEventListener("input", onEdit);
    $("#noteBody").addEventListener("scroll", syncGutterScroll);
    $("#noteBody").addEventListener("click", updateActiveLine);
    $("#noteBody").addEventListener("focus", updateActiveLine);
    $("#noteBody").addEventListener("blur", () => {
      if (activeLineEl) activeLineEl.classList.remove("active");
      activeLineEl = null;
    });
    document.addEventListener("selectionchange", () => {
      if (document.activeElement === $("#noteBody")) updateActiveLine();
    });
    if (typeof ResizeObserver !== "undefined" && $("#bodyWrap")) {
      gutterObserver = new ResizeObserver(() => scheduleGutter());
      gutterObserver.observe($("#bodyWrap"));
    }
    window.addEventListener("resize", scheduleGutter);
    $("#btnPin").addEventListener("click", () => {
      const n = currentNote();
      if (!n) return;
      n.pinned = !n.pinned;
      n.updatedAt = Date.now();
      renderList();
      renderEditor();
      toast(n.pinned ? "已置顶" : "已取消置顶");
      persistNow();
    });
    $("#btnDelete").addEventListener("click", () => {
      const n = currentNote();
      if (!n) return;
      if (!deleteArmed) {
        deleteArmed = true;
        clearTimeout(deleteTimer);
        deleteTimer = setTimeout(() => {
          if (deleteArmed) disarmDelete();
        }, 4000);
        renderEditor();
        return;
      }
      deleteCurrent();
    });
    $("#btnCopy").addEventListener("click", copyContent);
    document.addEventListener("keydown", (e) => {
      const mod = e.ctrlKey || e.metaKey;
      if (mod && !e.shiftKey && !e.altKey && e.key.toLowerCase() === "n") {
        e.preventDefault();
        newNote();
      } else if (mod && e.key.toLowerCase() === "s") {
        e.preventDefault();
        if (saveTimer) persistNow();
        else {
          setSaveState("saving");
          persistNow();
        }
      } else if (e.key === "Escape" && deleteArmed) {
        disarmDelete();
      }
    });
    window.addEventListener("focus", () => { void checkPendingOpen(); });
    document.addEventListener("visibilitychange", () => {
      if (!document.hidden) void checkPendingOpen();
    });
    window.addEventListener("beforeunload", () => {
      if (saveTimer) clearTimeout(saveTimer);
    });
  }

  async function init() {
    bind();
    notes = sortNotes(await loadNotes(true));
    const preferred = new URLSearchParams(location.hash.slice(1)).get("note");
    const pending = await store.get(PENDING_KEY).catch(() => null);
    let initial = "";
    if (preferred && notes.some((n) => n.id === preferred)) initial = preferred;
    if (!initial && pending && notes.some((n) => n.id === pending)) {
      initial = String(pending);
      void store.set(PENDING_KEY, null).catch(() => {});
    }
    currentId = initial || (notes.length ? sortNotes(notes)[0].id : "");
    renderList();
    renderEditor();
    if (currentId && !preferred) {
      // 首次打开停在第一条笔记，不主动抢焦点；只有刚创建时才聚焦标题
    }
  }

  void init();
})();
