/* Kite SSH — SFTP 文件面板、流式传输队列、远程文本编辑与图片预览 */
(function (global) {
  'use strict';

  const C = global.KiteCore;
  const S = global.KiteSSHStore;

  /* ================= 路径工具（POSIX） ================= */
  function posixNormalize(p) {
    p = String(p === undefined || p === null ? '' : p).trim();
    if (!p) return '/';
    p = p.replace(/\\/g, '/');
    const abs = p[0] === '/';
    const parts = [];
    for (const seg of p.split('/')) {
      if (!seg || seg === '.') continue;
      if (seg === '..') {
        if (parts.length && parts[parts.length - 1] !== '..') parts.pop();
        else if (!abs) parts.push('..');
      } else parts.push(seg);
    }
    const out = (abs ? '/' : '') + parts.join('/');
    return out || (abs ? '/' : '.');
  }
  function joinPosix(dir, name) {
    if (!name) return posixNormalize(dir);
    if (String(name)[0] === '/') return posixNormalize(name);
    return posixNormalize((dir === '/' ? '' : posixNormalize(dir)) + '/' + name);
  }
  function dirnamePosix(p) {
    p = posixNormalize(p);
    if (p === '/') return '/';
    const i = p.lastIndexOf('/');
    return i <= 0 ? '/' : p.slice(0, i);
  }
  function baseNameAny(p) {
    p = String(p || '').replace(/[\\/]+$/, '');
    const i = Math.max(p.lastIndexOf('/'), p.lastIndexOf('\\'));
    return i >= 0 ? p.slice(i + 1) : p;
  }
  function joinRel(a, b) {
    a = String(a || '').replace(/^\/+|\/+$/g, '');
    b = String(b || '').replace(/^\/+|\/+$/g, '');
    if (!a) return b;
    if (!b) return a;
    return a + '/' + b;
  }
  function withQuery(path, params) {
    const qs = [];
    Object.keys(params || {}).forEach((k) => {
      const v = params[k];
      if (v !== undefined && v !== null) qs.push(encodeURIComponent(k) + '=' + encodeURIComponent(String(v)));
    });
    return path + (path.indexOf('?') >= 0 ? '&' : '?') + qs.join('&');
  }
  function abortError() {
    try {
      return new DOMException('传输已取消', 'AbortError');
    } catch (_) {
      const e = new Error('传输已取消');
      e.name = 'AbortError';
      return e;
    }
  }
  async function resError(res) {
    let msg = 'HTTP ' + res.status;
    try {
      const t = await res.text();
      if (t) {
        try {
          const j = JSON.parse(t);
          if (j && j.error) msg = j.error;
        } catch (_) {
          if (t.length < 200) msg = t;
        }
      }
    } catch (_) {}
    return new Error(msg);
  }
  let progressHook = null; // 由 setup 注入的任务进度刷新钩子
  // 将响应体读取为 Blob 并累计进度（WebView2 下流式请求体不可用，统一走缓冲请求）
  async function bodyToBlob(res, task) {
    const touch = progressHook || function () {};
    if (!res.body || typeof res.body.getReader !== 'function') {
      const buf = await res.arrayBuffer();
      task.loaded += buf.byteLength;
      touch(task);
      return new Blob([buf]);
    }
    const reader = res.body.getReader();
    const parts = [];
    while (true) {
      const r = await reader.read();
      if (r.done) break;
      parts.push(r.value);
      task.loaded += r.value.byteLength;
      touch(task);
    }
    return new Blob(parts);
  }

  const TEXT_EXT = new Set(
    ('txt md markdown rst log csv tsv json jsonc yaml yml toml ini cfg conf env properties js mjs cjs ts tsx jsx go py rb php java kt kts c h cc cpp hpp hh cs rs swift sh bash zsh fish ps1 bat cmd lua pl r dart scala html htm css scss sass less xml svg sql graphql proto vue svelte nginx service socket gitignore dockerignore editorconfig dockerfile makefile hosts').split(' ')
  );
  function isTextEditable(name, size) {
    if (size > 2 * 1024 * 1024) return false;
    const low = String(name || '').toLowerCase();
    if (low === 'dockerfile' || low === 'makefile' || low === 'license' || low === 'readme' || low === 'changelog') return true;
    const dot = low.lastIndexOf('.');
    if (dot < 0) return size <= 512 * 1024;
    const ext = low.slice(dot + 1);
    return TEXT_EXT.has(ext);
  }
  function isImageName(name) {
    return /\.(png|jpe?g|gif|webp|bmp|svg|ico|avif)$/i.test(String(name || ''));
  }
  function looksBinary(bytes) {
    if (!bytes || !bytes.length) return false;
    const n = Math.min(bytes.length, 8000);
    for (let i = 0; i < n; i++) if (bytes[i] === 0) return true;
    try {
      new TextDecoder('utf-8', { fatal: true }).decode(bytes);
      return false;
    } catch (_) {
      return true;
    }
  }

  function setup(App) {
    const doc = document;
    const $ = (sel) => doc.querySelector(sel);
    const st = () => S.state;
    const kite = global.kite || null;

    /* ================= DOM 缓存 ================= */
    let els = null;
    function cacheEls() {
      els = {
        panel: $('#sftpPanel'),
        hostLabel: $('#sftpHostLabel'),
        crumbs: $('#sftpCrumbs'),
        pathInput: $('#sftpPathInput'),
        rows: $('#sftpRows'),
        empty: $('#sftpEmpty'),
        filter: $('#sftpFilter'),
        filterClear: $('#sftpFilterClear'),
        selBar: $('#sftpSelBar'),
        selInfo: $('#sftpSelInfo'),
        count: $('#sftpCount'),
        drop: $('#sftpDrop'),
        termDrop: $('#termDrop'),
        termArea: $('#termArea'),
        tpPanel: $('#transferPanel'),
        tpList: $('#tpList'),
        tpSummary: $('#tpSummary'),
        tpClear: $('#tpClear'),
        tpClose: $('#tpClose'),
        badgeSide: $('#transferBadgeSide'),
        badgeTop: $('#transferBadgeTop'),
      };
    }

    function activeTab() {
      return App.getActiveTab();
    }
    function getTab(id) {
      return App.getTab(id);
    }
    function stateOf(tab) {
      if (!tab.sftp) {
        tab.sftp = {
          path: '',
          home: '',
          entries: [],
          view: [],
          loading: false,
          loaded: false,
          error: '',
          hist: [],
          histIdx: -1,
          sel: new Set(),
          sortKey: 'name',
          sortDir: 1,
          filter: '',
          editingPath: false,
          lastClickedIdx: -1,
        };
      }
      return tab.sftp;
    }
    function normalizeEntry(e, basePath, fallbackName) {
      const name = String(e && e.name !== undefined ? e.name : fallbackName || '');
      let p = e && e.path ? String(e.path) : '';
      if (!p || p[0] !== '/') p = joinPosix(basePath, name);
      return {
        name: name,
        path: p,
        size: Number(e && e.size) || 0,
        mode: e && e.mode ? String(e.mode) : '',
        isDir: !!(e && e.isDir),
        modTime: Number(e && e.modTime) || 0,
      };
    }

    /* ================= 渲染面板 ================= */
    function renderPanel() {
      if (!els) return;
      const tab = activeTab();
      const open = !!st().sftpOpen && !!tab;
      els.panel.hidden = !open;
      const toggleBtn = $('#btnToggleSftp');
      if (toggleBtn) toggleBtn.classList.toggle('is-on', !!st().sftpOpen);
      if (!open) return;
      const s = stateOf(tab);
      const connected = tab.state === 'connected' && !!tab.sessionId;

      // 切换标签时同步筛选框
      if (els.panel.dataset.tabId !== tab.id) {
        els.panel.dataset.tabId = tab.id;
        els.filter.value = s.filter || '';
        els.filterClear.hidden = !s.filter;
        s.editingPath = false;
      }

      const host = (tab.conn.username || '') + '@' + tab.conn.host + (tab.conn.port && tab.conn.port !== 22 ? ':' + tab.conn.port : '');
      els.hostLabel.textContent = connected ? host : host + ' · 未连接';

      // 路径 / 面包屑
      els.pathInput.hidden = !s.editingPath;
      els.crumbs.hidden = !!s.editingPath;
      if (s.editingPath) {
        if (doc.activeElement !== els.pathInput) els.pathInput.value = s.path || '/';
      } else {
        renderCrumbs(s);
      }

      // 导航按钮状态
      const setDis = (id, dis, on) => {
        const b = $(id);
        if (!b) return;
        b.disabled = !!dis;
        b.classList.toggle('is-on', !!on);
      };
      setDis('#btnSftpBack', !connected || s.histIdx <= 0);
      setDis('#btnSftpFwd', !connected || s.histIdx < 0 || s.histIdx >= s.hist.length - 1);
      setDis('#btnSftpUp', !connected || !s.path || s.path === '/');
      setDis('#btnSftpRefresh', !connected || s.loading);
      setDis('#btnSftpUpload', !connected);
      setDis('#btnSftpUploadDir', !connected);
      setDis('#btnSftpMkdir', !connected);
      setDis('#btnSftpEditPath', !connected, s.editingPath);
      setDis('#btnSftpHidden', false, !!st().settings.sftpShowHidden);
      const hs = $('#btnSftpHidden');
      if (hs) {
        hs.title = st().settings.sftpShowHidden ? '隐藏以 . 开头的文件（当前显示隐藏文件）' : '显示隐藏文件（当前隐藏隐藏文件）';
        hs.innerHTML = C.icon(st().settings.sftpShowHidden ? 'eye' : 'eyeOff', 14);
      }

      renderRowsAndSelection(tab, s, connected);
    }

    function renderCrumbs(s) {
      const path = s.path || '/';
      const segs = path === '/' ? [] : path.split('/').filter(Boolean);
      let html = '<button type="button" class="crumb' + (path === '/' ? ' current' : '') + '" data-crumb="/" title="根目录">' + C.icon('home', 12) + '<span>/</span></button>';
      let acc = '';
      for (const seg of segs) {
        acc += '/' + seg;
        html += '<span class="crumb-sep">' + C.icon('chevronRight', 11) + '</span>';
        html += '<button type="button" class="crumb' + (acc === path ? ' current' : '') + '" data-crumb="' + C.esc(acc) + '" title="' + C.esc(acc) + '">' + C.esc(seg) + '</button>';
      }
      els.crumbs.innerHTML = html;
      els.crumbs.scrollLeft = els.crumbs.scrollWidth;
    }

    function computeView(s) {
      const hidden = !!st().settings.sftpShowHidden;
      const filter = String(s.filter || '').trim().toLowerCase();
      const tokens = filter ? filter.split(/\s+/).filter(Boolean) : [];
      let list = (s.entries || []).filter((e) => {
        if (!hidden && e.name[0] === '.') return false;
        if (tokens.length) {
          const low = e.name.toLowerCase();
          if (!tokens.every((t) => low.indexOf(t) >= 0)) return false;
        }
        return true;
      });
      const cmp = (a, b) => {
        let r = 0;
        if (s.sortKey === 'size') r = (a.size || 0) - (b.size || 0);
        else if (s.sortKey === 'mtime') r = (a.modTime || 0) - (b.modTime || 0);
        else r = a.name.localeCompare(b.name, 'zh-CN', { numeric: true, sensitivity: 'base' });
        r *= s.sortDir;
        if (r === 0) r = a.name.localeCompare(b.name, 'zh-CN', { numeric: true });
        return r;
      };
      const dirs = list.filter((e) => e.isDir).sort(cmp);
      const files = list.filter((e) => !e.isDir).sort(cmp);
      s.view = dirs.concat(files);
      return s.view;
    }

    function renderRowsAndSelection(tab, s, connected) {
      // 先按当前过滤 / 排序刷新视图
      const view = computeView(s);
      const selNow = view.filter((e) => s.sel.has(e.name));
      const selSize = selNow.reduce((a, e) => a + (e.isDir ? 0 : e.size || 0), 0);
      const showSel = connected && selNow.length > 0;
      els.selBar.hidden = !showSel;
      if (showSel) {
        els.selInfo.textContent = '已选 ' + selNow.length + ' 项' + (selSize > 0 ? ' · ' + C.fmtBytes(selSize) : '');
      }

      // 排序指示
      doc.querySelectorAll('.sftp-cols [data-sort]').forEach((el) => {
        const k = el.dataset.sort;
        el.classList.toggle('sorted', k === s.sortKey);
        el.classList.toggle('asc', k === s.sortKey && s.sortDir > 0);
        el.classList.toggle('desc', k === s.sortKey && s.sortDir < 0);
      });

      if (!connected) {
        els.rows.innerHTML = '';
        els.empty.hidden = false;
        els.empty.innerHTML =
          '<div class="se-ico">' + C.icon('plug', 26) + '</div><b>未连接到服务器</b><span>连接建立后即可浏览远程目录、上传与下载文件</span>' +
          (tab.state === 'connecting' ? '<span class="se-loading">正在连接…</span>' : '');
        els.count.textContent = '—';
        return;
      }
      if (s.loading) {
        els.empty.hidden = true;
        let sk = '';
        for (let i = 0; i < 7; i++) {
          sk +=
            '<div class="sf-skel"><span class="sk-ck"></span><span class="sk-ic"></span><span class="sk-name" style="width:' +
            (38 + ((i * 17) % 40)) +
            '%"></span><span class="sk-size"></span><span class="sk-time"></span></div>';
        }
        els.rows.innerHTML = sk;
        els.count.textContent = '读取中…';
        return;
      }
      if (s.error) {
        els.rows.innerHTML = '';
        els.empty.hidden = false;
        els.empty.innerHTML =
          '<div class="se-ico err">' + C.icon('warning', 26) + '</div><b>无法读取远程目录</b><span>' +
          C.esc(s.error) +
          '</span><button type="button" class="btn sm subtle" data-sftp-act="retry">' +
          C.icon('refresh', 13) +
          '<span>重试</span></button>';
        els.count.textContent = '—';
        return;
      }
      if (!view.length) {
        els.rows.innerHTML = '';
        els.empty.hidden = false;
        const filtering = String(s.filter || '').trim();
        els.empty.innerHTML = filtering
          ? '<div class="se-ico">' + C.icon('search', 26) + '</div><b>没有匹配的文件</b><span>当前筛选：' + C.esc(filtering) + '</span><button type="button" class="btn sm subtle" data-sftp-act="clear-filter">清除筛选</button>'
          : '<div class="se-ico">' + C.icon('folderOpen', 26) + '</div><b>这个目录是空的</b><span>可以点击上方「上传文件」或直接拖拽文件到此处</span>';
        els.count.textContent = '0 项';
        return;
      }
      els.empty.hidden = true;
      let html = '';
      for (const e of view) {
        const sel = s.sel.has(e.name);
        html +=
          '<div class="sftp-row' +
          (e.isDir ? ' is-dir' : '') +
          (sel ? ' is-sel' : '') +
          '" data-name="' +
          C.esc(e.name) +
          '" title="' +
          C.esc(e.path || e.name) +
          ' · ' +
          C.esc(e.mode || '') +
          '">' +
          '<span class="r-ck' +
          (sel ? ' on' : '') +
          '" data-ck="' +
          C.esc(e.name) +
          '">' +
          (sel ? C.icon('check', 11) : '') +
          '</span>' +
          C.fileIcon(e.name, e.isDir) +
          '<span class="r-name">' +
          C.esc(e.name) +
          '</span>' +
          '<span class="r-size">' +
          (e.isDir ? '—' : C.esc(C.fmtBytes(e.size))) +
          '</span>' +
          '<span class="r-time" title="' +
          C.esc(C.fmtTimeFull(e.modTime)) +
          '">' +
          C.esc(C.fmtTimeSmart(e.modTime)) +
          '</span>' +
          '</div>';
      }
      els.rows.innerHTML = html;
      els.rows.scrollTop = 0;
      const totalFiles = (s.entries || []).length;
      els.count.textContent = view.length === totalFiles ? view.length + ' 项' : view.length + ' / ' + totalFiles + ' 项';
    }

    function refreshRowsOnly(tab) {
      if (!els || !tab || activeTab() !== tab) return;
      const s = stateOf(tab);
      renderRowsAndSelection(tab, s, tab.state === 'connected' && !!tab.sessionId);
    }

    /* ================= 加载目录 ================= */
    async function ensureLoaded(tab) {
      if (!tab) return;
      const s = stateOf(tab);
      if (tab.state !== 'connected' || !tab.sessionId) return;
      if (s.loading || s.loaded) return;
      if (tab.homeReady) {
        try {
          await tab.homeReady;
        } catch (_) {}
      }
      if (!s.home || s.home === '/') s.home = tab.homeDir || '/';
      if (!s.path || s.path === '/') s.path = s.home || '/';
      await loadPath(tab, s.path, { push: false });
    }

    async function loadPath(tab, path, opts) {
      opts = opts || {};
      const s = stateOf(tab);
      if (!tab || tab.state !== 'connected' || !tab.sessionId) {
        s.loading = false;
        renderPanel();
        return;
      }
      if (!kite || !kite.ssh || !kite.ssh.sftp) {
        s.error = 'SSH 运行时不可用';
        s.loading = false;
        renderPanel();
        return;
      }
      path = posixNormalize(path || s.path || '/');
      s.loading = true;
      s.error = '';
      if (opts.keepSel !== true) {
        s.sel.clear();
        s.lastClickedIdx = -1;
      }
      s.filter = opts.keepFilter === true ? s.filter : '';
      if (els) {
        els.filter.value = s.filter;
        els.filterClear.hidden = !s.filter;
      }
      renderPanel();
      try {
        const list = await kite.ssh.sftp.list(tab.sessionId, path);
        if (tab.disposed) return;
        s.entries = (Array.isArray(list) ? list : []).map((e) => normalizeEntry(e, path));
        s.path = path;
        s.loaded = true;
        s.loading = false;
        s.error = '';
        s.editingPath = false;
        if (opts.push !== false) {
          s.hist = s.hist.slice(0, s.histIdx + 1);
          s.hist.push(path);
          s.histIdx = s.hist.length - 1;
        }
        renderPanel();
      } catch (e) {
        if (tab.disposed) return;
        s.loading = false;
        s.loaded = false;
        s.entries = [];
        s.view = [];
        s.error = (e && e.message) || String(e);
        s.path = path;
        renderPanel();
      }
    }

    function refresh(keepSel) {
      const tab = activeTab();
      if (!tab || tab.state !== 'connected' || !tab.sessionId) return;
      const s = stateOf(tab);
      void loadPath(tab, s.path || '/', { push: false, keepSel: keepSel === true });
    }

    /* ================= 导航操作 ================= */
    function goBack() {
      const tab = activeTab();
      if (!tab) return;
      const s = stateOf(tab);
      if (s.histIdx <= 0) return;
      s.histIdx--;
      void loadPath(tab, s.hist[s.histIdx], { push: false });
    }
    function goFwd() {
      const tab = activeTab();
      if (!tab) return;
      const s = stateOf(tab);
      if (s.histIdx < 0 || s.histIdx >= s.hist.length - 1) return;
      s.histIdx++;
      void loadPath(tab, s.hist[s.histIdx], { push: false });
    }
    function goUp() {
      const tab = activeTab();
      if (!tab) return;
      const s = stateOf(tab);
      if (!s.path || s.path === '/') return;
      void loadPath(tab, dirnamePosix(s.path), { push: true });
    }
    function goHome() {
      const tab = activeTab();
      if (!tab) return;
      const s = stateOf(tab);
      const home = s.home || tab.homeDir || '/';
      void loadPath(tab, home, { push: true });
    }
    function startEditPath() {
      const tab = activeTab();
      if (!tab || tab.state !== 'connected') return;
      const s = stateOf(tab);
      s.editingPath = true;
      renderPanel();
      els.pathInput.value = s.path || '/';
      els.pathInput.focus();
      try {
        els.pathInput.select();
      } catch (_) {}
    }
    function finishEditPath(commit) {
      const tab = activeTab();
      if (!tab) return;
      const s = stateOf(tab);
      if (!s.editingPath) return;
      const val = els.pathInput.value;
      s.editingPath = false;
      if (commit && val.trim()) {
        void loadPath(tab, posixNormalize(val), { push: true });
      } else {
        renderPanel();
      }
    }

    /* ================= 选择 ================= */
    function syncSelBar(tab) {
      const s = stateOf(tab);
      const view = computeView(s);
      const selNow = view.filter((e) => s.sel.has(e.name));
      const size = selNow.reduce((a, e) => a + (e.isDir ? 0 : e.size || 0), 0);
      els.selBar.hidden = selNow.length === 0;
      els.selInfo.textContent = '已选 ' + selNow.length + ' 项' + (size > 0 ? ' · ' + C.fmtBytes(size) : '');
      // 只更新行的选中态，避免整表重绘
      if (els.rows) {
        els.rows.querySelectorAll('.sftp-row').forEach((row) => {
          const on = s.sel.has(row.dataset.name);
          row.classList.toggle('is-sel', on);
          const ck = row.querySelector('.r-ck');
          if (ck) {
            ck.classList.toggle('on', on);
            ck.innerHTML = on ? C.icon('check', 11) : '';
          }
        });
      }
    }
    function selectedEntries(tab) {
      const s = stateOf(tab);
      return computeView(s).filter((e) => s.sel.has(e.name));
    }
    function findEntry(s, name) {
      for (const e of s.view || []) if (e.name === name) return e;
      for (const e of s.entries || []) if (e.name === name) return e;
      return null;
    }

    /* ================= 传输队列 ================= */
    const tasks = [];
    let tpOpen = false;
    let tpTimer = 0;
    let tpPending = false;

    function activeCount() {
      return tasks.filter((t) => t.status === 'running').length;
    }
    function activeCountForTab(tabId) {
      return tasks.filter((t) => t.status === 'running' && t.tabId === tabId).length;
    }
    function touch(task) {
      if (task._touched) return;
      task._touched = true;
      if (tpTimer) return;
      tpTimer = setTimeout(() => {
        tpTimer = 0;
        for (const t of tasks) t._touched = false;
        renderTransfers();
      }, 120);
    }
    progressHook = touch;
    function scheduleTp() {
      if (tpTimer) return;
      tpTimer = setTimeout(() => {
        tpTimer = 0;
        renderTransfers();
      }, 120);
    }
    function openTransfers() {
      tpOpen = true;
      if (els.tpPanel) els.tpPanel.hidden = false;
      renderTransfers();
    }
    function closeTransfers() {
      tpOpen = false;
      if (els.tpPanel) els.tpPanel.hidden = true;
    }
    function toggleTransfers() {
      if (tpOpen) closeTransfers();
      else openTransfers();
    }

    function tick() {
      if (!tasks.some((t) => t.status === 'running')) return;
      const now = Date.now();
      for (const t of tasks) {
        if (t.status !== 'running') continue;
        if (!t._spdAt) {
          t._spdAt = now;
          t._spdLoaded = t.loaded;
          t.speed = 0;
        } else if (now - t._spdAt >= 400) {
          const dt = (now - t._spdAt) / 1000;
          const db = Math.max(0, t.loaded - t._spdLoaded);
          t.speed = db / dt;
          t._spdAt = now;
          t._spdLoaded = t.loaded;
        }
      }
      renderTransfers();
    }

    function startTask(opts) {
      const task = {
        id: C.uid('tr'),
        dir: opts.dir,
        name: opts.name,
        detail: opts.detail || '',
        total: opts.total || 0,
        loaded: 0,
        filesTotal: 0,
        filesDone: 0,
        status: 'running',
        error: '',
        tabId: opts.tabId || '',
        startedAt: Date.now(),
        finishedAt: 0,
        controller: new AbortController(),
        speed: 0,
        _spdAt: 0,
        _spdLoaded: 0,
        retry: opts.retry || null,
        quiet: !!opts.quiet,
      };
      tasks.unshift(task);
      if (tasks.length > 80) {
        for (let i = tasks.length - 1; i >= 0 && tasks.length > 80; i--) {
          if (tasks[i].status !== 'running') tasks.splice(i, 1);
        }
      }
      if (!tpOpen) openTransfers();
      else scheduleTp();
      (async () => {
        try {
          await opts.run(task);
          if (task.status === 'running') {
            task.status = 'done';
            if (task.total > 0 && task.loaded > task.total) task.loaded = task.total;
          }
        } catch (e) {
          if (task.status === 'running') {
            const aborted = e && (e.name === 'AbortError' || e.code === 20 || /abort/i.test(String(e.message || '')));
            if (aborted) task.status = 'cancelled';
            else {
              task.status = 'error';
              task.error = (e && e.message) || String(e);
            }
          }
        } finally {
          task.finishedAt = Date.now();
          task.speed = 0;
          scheduleTp();
          if (task.status === 'error' && !task.quiet) C.toast('传输失败：' + task.name + ' — ' + task.error, 'error');
          if (task.status === 'done' && task.dir === 'up') {
            const t2 = getTab(task.tabId);
            if (t2 && activeTab() === t2 && t2.state === 'connected') {
              const s = stateOf(t2);
              if (s.loaded && !s.loading) void loadPath(t2, s.path, { push: false, keepSel: true });
            }
          }
        }
      })();
      return task;
    }

    function renderTransfers() {
      if (!els) return;
      const active = activeCount();
      [els.badgeSide, els.badgeTop].forEach((el) => {
        if (!el) return;
        el.hidden = active === 0;
        el.textContent = String(active);
      });
      if (els.tpSummary) els.tpSummary.textContent = tasks.length ? (active ? active + ' 个进行中' : '全部完成') + ' · 共 ' + tasks.length + ' 项' : '';
      if (!els.tpList || !tpOpen) return;
      if (!tasks.length) {
        els.tpList.innerHTML = '<div class="tp-empty">' + C.icon('transfer', 24) + '<span>暂无传输任务</span><small>上传或下载文件时，进度会显示在这里</small></div>';
        return;
      }
      let html = '';
      for (const t of tasks) {
        const pct = t.total > 0 ? Math.min(100, Math.round((t.loaded / t.total) * 100)) : t.status === 'done' ? 100 : 0;
        let meta = '';
        if (t.status === 'running') {
          const parts = [];
          if (t.total > 0) parts.push(C.fmtBytes(t.loaded) + ' / ' + C.fmtBytes(t.total));
          else parts.push(C.fmtBytes(t.loaded));
          if (t.speed > 0) parts.push(C.fmtBytes(t.speed) + '/s');
          if (t.total > t.loaded && t.speed > 0) parts.push('剩余 ' + C.fmtDuration(((t.total - t.loaded) / t.speed) * 1000));
          if (t.filesTotal > 0) parts.push('文件 ' + (t.filesDone || 0) + '/' + t.filesTotal);
          meta = parts.join(' · ');
        } else if (t.status === 'done') {
          meta = '已完成 · ' + C.fmtBytes(t.total > 0 ? t.total : t.loaded) + (t.filesTotal > 0 ? ' · ' + t.filesTotal + ' 个文件' : '');
        } else if (t.status === 'cancelled') {
          meta = '已取消' + (t.loaded ? ' · ' + C.fmtBytes(t.loaded) : '');
        } else {
          meta = '失败：' + t.error;
        }
        const iconName = t.dir === 'up' ? 'arrowUp' : 'arrowDown';
        html +=
          '<div class="tp-row st-' +
          t.status +
          '" data-tid="' +
          t.id +
          '">' +
          '<span class="tp-ico ' +
          (t.dir === 'up' ? 'up' : 'down') +
          '">' +
          C.icon(t.status === 'done' ? 'check' : t.status === 'error' ? 'warning' : t.status === 'cancelled' ? 'x' : iconName, 14) +
          '</span>' +
          '<div class="tp-main">' +
          '<div class="tp-top"><b>' +
          C.esc(t.name) +
          '</b><span class="tp-pct">' +
          (t.status === 'done' ? '100%' : pct + '%') +
          '</span></div>' +
          (t.detail ? '<div class="tp-detail">' + C.esc(t.detail) + '</div>' : '') +
          (t.status === 'running' || t.status === 'done'
            ? '<div class="tp-bar"><i style="width:' + pct + '%"></i></div>'
            : '') +
          '<div class="tp-meta' + (t.status === 'error' ? ' err' : '') + '">' +
          C.esc(meta) +
          '</div>' +
          '</div>' +
          (t.status === 'running'
            ? '<button type="button" class="tp-act" data-tp-cancel="' + t.id + '" title="取消传输">' + C.icon('x', 13) + '</button>'
            : t.status === 'error' && t.retry
            ? '<button type="button" class="tp-act retry" data-tp-retry="' + t.id + '" title="重试">' + C.icon('refresh', 13) + '</button>'
            : '<button type="button" class="tp-act" data-tp-remove="' + t.id + '" title="移除">' + C.icon('x', 13) + '</button>') +
          '</div>';
      }
      els.tpList.innerHTML = html;
    }

    function cancelTask(id) {
      const t = tasks.find((x) => x.id === id);
      if (t && t.status === 'running') {
        try {
          t.controller.abort();
        } catch (_) {}
      }
    }
    function removeTask(id) {
      const i = tasks.findIndex((x) => x.id === id);
      if (i >= 0 && tasks[i].status !== 'running') {
        tasks.splice(i, 1);
        renderTransfers();
      }
    }
    function retryTask(id) {
      const i = tasks.findIndex((x) => x.id === id);
      if (i < 0) return;
      const t = tasks[i];
      if (t.status === 'running' || !t.retry) return;
      const fn = t.retry;
      tasks.splice(i, 1);
      try {
        fn();
      } catch (e) {
        C.toast('重试失败：' + (e.message || e), 'error');
      }
      renderTransfers();
    }
    function clearDone() {
      for (let i = tasks.length - 1; i >= 0; i--) if (tasks[i].status !== 'running') tasks.splice(i, 1);
      renderTransfers();
    }
    function cancelForTab(tabId, silent) {
      for (const t of tasks) {
        if (t.tabId === tabId && t.status === 'running') {
          if (silent) t.quiet = true;
          try {
            t.controller.abort();
          } catch (_) {}
        }
      }
    }

    /* ================= 上传 / 下载 ================= */
    async function ensureDownloadGrant(forcePrompt) {
      if (!S.TOKEN) {
        C.toast('文件系统能力不可用', 'error');
        return null;
      }
      const s = S.state.settings;
      if (!forcePrompt && s.downloadGrantId) {
        try {
          const entry = await S.fsApi.stat(s.downloadGrantId, '');
          if (entry && entry.isDir) return { grantId: s.downloadGrantId, path: s.downloadGrantPath || '' };
        } catch (_) {}
        s.downloadGrantId = '';
      }
      try {
        const grants = await S.fsApi.pick({ mode: 'directory', access: 'write', title: '选择下载保存到的文件夹' });
        if (!grants || !grants.length) return null;
        const g = grants[0];
        s.downloadGrantId = g.grantId;
        s.downloadGrantPath = g.path || '';
        void S.saveSettings();
        return g;
      } catch (e) {
        C.toast('选择保存目录失败：' + (e.message || e), 'error');
        return null;
      }
    }

    function uploadGrantFile(tab, grant, remoteDir) {
      const rel = baseNameAny(grant.path);
      const name = rel || '未命名文件';
      const remotePath = joinPosix(remoteDir, name);
      const detail = (tab.conn.username || '') + '@' + tab.conn.host + ':' + remotePath;
      const retry = () => uploadGrantFile(tab, grant, remoteDir);
      return startTask({
        dir: 'up',
        name: name,
        detail: detail,
        total: 0,
        tabId: tab.id,
        retry: retry,
        run: async (task) => {
          const sig = task.controller.signal;
          const src = await fetch(withQuery('/api/fs/download', { grantId: grant.grantId, path: rel }), {
            headers: { 'X-Kite-Token': S.TOKEN },
            signal: sig,
          });
          if (!src.ok) throw await resError(src);
          const len = Number(src.headers.get('content-length'));
          if (len > 0) task.total = len;
          const body = await bodyToBlob(src, task);
          const up = await fetch(withQuery('/api/ssh/sftp/upload', { sessionId: tab.sessionId, path: remotePath }), {
            method: 'POST',
            headers: { 'X-Kite-Token': S.TOKEN, 'Content-Type': 'application/octet-stream' },
            body: body,
            signal: sig,
          });
          if (!up.ok) throw await resError(up);
          const j = await up.json().catch(() => null);
          if (j && typeof j.size === 'number') {
            task.total = j.size;
            task.loaded = j.size;
          }
          scheduleTp();
        },
      });
    }

    function uploadFileObject(tab, file, remoteDir) {
      const remotePath = joinPosix(remoteDir, file.name);
      const detail = (tab.conn.username || '') + '@' + tab.conn.host + ':' + remotePath;
      const retry = () => uploadFileObject(tab, file, remoteDir);
      return startTask({
        dir: 'up',
        name: file.name,
        detail: detail,
        total: file.size || 0,
        tabId: tab.id,
        retry: retry,
        run: async (task) => {
          const sig = task.controller.signal;
          task.total = file.size || task.total;
          const up = await fetch(withQuery('/api/ssh/sftp/upload', { sessionId: tab.sessionId, path: remotePath }), {
            method: 'POST',
            headers: { 'X-Kite-Token': S.TOKEN, 'Content-Type': 'application/octet-stream' },
            body: file,
            signal: sig,
          });
          if (!up.ok) throw await resError(up);
          const j = await up.json().catch(() => null);
          if (j && typeof j.size === 'number') {
            task.total = j.size;
            task.loaded = j.size;
          }
          scheduleTp();
        },
      });
    }

    function uploadDirectoryGrant(tab, grant) {
      const rootName = baseNameAny(grant.path) || 'folder';
      const remoteBase = joinPosix(stateOf(tab).path || '/', rootName);
      const retry = () => uploadDirectoryGrant(tab, grant);
      return startTask({
        dir: 'up',
        name: rootName + '/',
        detail: '上传文件夹到 ' + remoteBase,
        total: 0,
        tabId: tab.id,
        retry: retry,
        run: async (task) => {
          const sig = task.controller.signal;
          const list = await S.fsApi.list(grant.grantId, '.', { recursive: true, maxEntries: 5000 });
          const dirs = (list || []).filter((e) => e.isDir);
          const files = (list || []).filter((e) => !e.isDir);
          if ((list || []).truncated || files.length >= 5000) throw new Error('文件夹内容超过单次上传上限（5000 项）');
          task.total = files.reduce((a, e) => a + (e.size || 0), 0);
          task.filesTotal = files.length;
          task.filesDone = 0;
          task.detail = '上传文件夹到 ' + remoteBase + ' · ' + files.length + ' 个文件';
          scheduleTp();
          for (const d of dirs) {
            if (sig.aborted) throw abortError();
            const rel = d.path || d.name;
            await kite.ssh.sftp.mkdir(tab.sessionId, joinPosix(remoteBase, rel), { recursive: true });
          }
          for (const f of files) {
            if (sig.aborted) throw abortError();
            const rel = f.path || f.name;
            task.detail = '上传 ' + rel;
            const src = await fetch(withQuery('/api/fs/download', { grantId: grant.grantId, path: rel }), {
              headers: { 'X-Kite-Token': S.TOKEN },
              signal: sig,
            });
            if (!src.ok) throw await resError(src);
            const body = await bodyToBlob(src, task);
            const up = await fetch(withQuery('/api/ssh/sftp/upload', { sessionId: tab.sessionId, path: joinPosix(remoteBase, rel) }), {
              method: 'POST',
              headers: { 'X-Kite-Token': S.TOKEN, 'Content-Type': 'application/octet-stream' },
              body: body,
              signal: sig,
            });
            if (!up.ok) throw await resError(up);
            task.filesDone = (task.filesDone || 0) + 1;
            scheduleTp();
          }
        },
      });
    }

    function downloadFileTask(tab, remotePath, localName, grantId, localRel) {
      const detail = remotePath + ' → 本地 ' + (S.state.settings.downloadGrantPath ? baseNameAny(S.state.settings.downloadGrantPath) + '/' + localRel : localRel);
      const retry = () => downloadFileTask(tab, remotePath, localName, grantId, localRel);
      return startTask({
        dir: 'down',
        name: localName,
        detail: detail,
        total: 0,
        tabId: tab.id,
        retry: retry,
        run: async (task) => {
          const sig = task.controller.signal;
          const res = await fetch(withQuery('/api/ssh/sftp/download', { sessionId: tab.sessionId, path: remotePath }), {
            headers: { 'X-Kite-Token': S.TOKEN },
            signal: sig,
          });
          if (!res.ok) throw await resError(res);
          const len = Number(res.headers.get('content-length'));
          if (len > 0) task.total = len;
          const body = await bodyToBlob(res, task);
          const up = await fetch(withQuery('/api/fs/upload', { grantId: grantId, path: localRel }), {
            method: 'POST',
            headers: { 'X-Kite-Token': S.TOKEN, 'Content-Type': 'application/octet-stream' },
            body: body,
            signal: sig,
          });
          if (!up.ok) throw await resError(up);
          const j = await up.json().catch(() => null);
          if (j && typeof j.size === 'number') {
            task.total = j.size;
            task.loaded = j.size;
          }
          scheduleTp();
        },
      });
    }

    function downloadDirectoryTask(tab, remoteDir, localBase, grantId, localRelBase) {
      const retry = () => downloadDirectoryTask(tab, remoteDir, localBase, grantId, localRelBase);
      return startTask({
        dir: 'down',
        name: localBase + '/',
        detail: '准备下载文件夹 ' + remoteDir,
        total: 0,
        tabId: tab.id,
        retry: retry,
        run: async (task) => {
          const sig = task.controller.signal;
          const files = [];
          const walk = async (dir, rel) => {
            if (sig.aborted) throw abortError();
            const list = await kite.ssh.sftp.list(tab.sessionId, dir);
            for (const e of list || []) {
              const r = rel ? rel + '/' + e.name : e.name;
              if (e.isDir) await walk(joinPosix(dir, e.name), r);
              else files.push({ remote: joinPosix(dir, e.name), rel: r, size: Number(e.size) || 0 });
              if (files.length > 3000) throw new Error('文件夹文件数量超过 3000，已停止递归下载');
            }
          };
          await walk(remoteDir, '');
          task.total = files.reduce((a, f) => a + f.size, 0);
          task.filesTotal = files.length;
          task.filesDone = 0;
          task.detail = '下载文件夹 ' + remoteDir + ' · ' + files.length + ' 个文件';
          scheduleTp();
          for (const f of files) {
            if (sig.aborted) throw abortError();
            task.detail = '下载 ' + f.rel;
            const localRel = joinRel(localRelBase, f.rel);
            const res = await fetch(withQuery('/api/ssh/sftp/download', { sessionId: tab.sessionId, path: f.remote }), {
              headers: { 'X-Kite-Token': S.TOKEN },
              signal: sig,
            });
            if (!res.ok) throw await resError(res);
            const body = await bodyToBlob(res, task);
            const up = await fetch(withQuery('/api/fs/upload', { grantId: grantId, path: localRel }), {
              method: 'POST',
              headers: { 'X-Kite-Token': S.TOKEN, 'Content-Type': 'application/octet-stream' },
              body: body,
              signal: sig,
            });
            if (!up.ok) throw await resError(up);
            task.filesDone = (task.filesDone || 0) + 1;
            scheduleTp();
          }
        },
      });
    }

    async function downloadEntries(tab, entries, opts) {
      opts = opts || {};
      if (!tab || tab.state !== 'connected' || !tab.sessionId) {
        C.toast('会话未连接', 'warn');
        return;
      }
      if (!entries.length) return;
      const grant = await ensureDownloadGrant(!!opts.promptDir);
      if (!grant) return;
      const s = stateOf(tab);
      for (const e of entries) {
        const remotePath = joinPosix(s.path, e.name);
        if (e.isDir) downloadDirectoryTask(tab, remotePath, e.name, grant.grantId, e.name);
        else downloadFileTask(tab, remotePath, e.name, grant.grantId, e.name);
      }
      if (!opts.silent) {
        const dest = S.state.settings.downloadGrantPath ? ' → ' + S.state.settings.downloadGrantPath : '';
        C.toast((opts.promptDir ? '开始下载 ' : '开始下载 ') + entries.length + ' 项' + dest, 'info', 2200);
      }
    }

    /* ================= 上传入口 ================= */
    async function pickAndUploadFiles(tab) {
      if (!tab || tab.state !== 'connected' || !tab.sessionId) {
        C.toast('会话未连接', 'warn');
        return;
      }
      if (!S.TOKEN) {
        C.toast('文件系统能力不可用', 'error');
        return;
      }
      try {
        const grants = await S.fsApi.pick({ mode: 'file', access: 'read', multiple: true, title: '选择要上传的文件' });
        if (!grants || !grants.length) return;
        const remoteDir = stateOf(tab).path || '/';
        for (const g of grants) uploadGrantFile(tab, g, remoteDir);
      } catch (e) {
        C.toast('选择文件失败：' + (e.message || e), 'error');
      }
    }
    async function pickAndUploadDir(tab) {
      if (!tab || tab.state !== 'connected' || !tab.sessionId) {
        C.toast('会话未连接', 'warn');
        return;
      }
      if (!S.TOKEN) {
        C.toast('文件系统能力不可用', 'error');
        return;
      }
      try {
        const grants = await S.fsApi.pick({ mode: 'directory', access: 'read', title: '选择要上传的文件夹' });
        if (!grants || !grants.length) return;
        uploadDirectoryGrant(tab, grants[0]);
      } catch (e) {
        C.toast('选择文件夹失败：' + (e.message || e), 'error');
      }
    }
    function uploadDroppedFiles(tab, files) {
      if (!tab || tab.state !== 'connected' || !tab.sessionId) {
        C.toast('会话未连接，无法上传', 'warn');
        return;
      }
      if (!st().sftpOpen) {
        C.toast('请先打开 SFTP 面板再拖拽上传', 'warn');
        return;
      }
      const remoteDir = stateOf(tab).path || '/';
      let n = 0;
      for (const f of files || []) {
        if (!f || !f.name) continue;
        void uploadFileObject(tab, f, remoteDir);
        n++;
      }
      if (n) C.toast('开始上传 ' + n + ' 个文件', 'info', 1800);
    }

    /* ================= 文件操作 ================= */
    async function mkdirPrompt(tab) {
      const s = stateOf(tab);
      const name = await C.promptDialog({ title: '新建文件夹', label: '文件夹名称', placeholder: '例如 logs、backup', confirmText: '创建', icon: 'folder', validate: (v) => (!v ? '请输入文件夹名称' : v.indexOf('/') >= 0 ? '名称不能包含 /' : v === '.' || v === '..' ? '名称无效' : '') });
      if (!name) return;
      try {
        await kite.ssh.sftp.mkdir(tab.sessionId, joinPosix(s.path, name), { recursive: true });
        C.toast('已创建文件夹 ' + name, 'success');
        await loadPath(tab, s.path, { push: false, keepSel: true });
      } catch (e) {
        C.toast('创建文件夹失败：' + e.message, 'error');
      }
    }
    async function renameEntry(tab, entry) {
      const s = stateOf(tab);
      const next = await C.promptDialog({ title: '重命名', label: '新名称', value: entry.name, confirmText: '重命名', icon: 'edit', selectText: true, validate: (v) => (!v ? '请输入新名称' : v.indexOf('/') >= 0 ? '名称不能包含 /' : v === '.' || v === '..' ? '名称无效' : '') });
      if (next === null || next === entry.name) return;
      try {
        await kite.ssh.sftp.rename(tab.sessionId, joinPosix(s.path, entry.name), joinPosix(s.path, next));
        C.toast('已重命名为 ' + next, 'success');
        await loadPath(tab, s.path, { push: false });
      } catch (e) {
        C.toast('重命名失败：' + e.message, 'error');
      }
    }
    async function deleteEntries(tab, entries) {
      if (!entries.length) return;
      const s = stateOf(tab);
      const hasDir = entries.some((e) => e.isDir);
      const names = entries.slice(0, 3).map((e) => e.name).join('、') + (entries.length > 3 ? ' 等共 ' + entries.length + ' 项' : '');
      const ok = await C.confirmDialog({
        title: '删除远程' + (hasDir ? (entries.length > 1 ? '项目' : '文件夹') : '文件'),
        message: '将永久删除远程服务器上的 ' + names + '，此操作不可撤销。' + (hasDir ? '文件夹内的所有内容会一并删除。' : ''),
        confirmText: '永久删除',
        danger: true,
        icon: 'trash',
      });
      if (!ok) return;
      const failed = [];
      for (const e of entries) {
        try {
          await kite.ssh.sftp.remove(tab.sessionId, joinPosix(s.path, e.name), { recursive: !!e.isDir });
          s.sel.delete(e.name);
        } catch (err) {
          failed.push(e.name + '（' + (err.message || err) + '）');
        }
      }
      if (failed.length) C.toast('部分删除失败：' + failed[0], 'error');
      else C.toast('已删除 ' + entries.length + ' 项', 'success');
      await loadPath(tab, s.path, { push: false });
    }
    async function downloadSelected(tab, promptDir) {
      const entries = selectedEntries(tab);
      if (!entries.length) return;
      await downloadEntries(tab, entries, { promptDir: promptDir });
    }
    async function deleteSelected(tab) {
      const entries = selectedEntries(tab);
      if (!entries.length) return;
      await deleteEntries(tab, entries);
    }

    /* ================= 远程编辑器 ================= */
    async function openRemoteEditor(tab, entry) {
      const s = stateOf(tab);
      const remotePath = joinPosix(s.path, entry.name);
      if ((entry.size || 0) > 2 * 1024 * 1024) {
        C.toast('文件超过 2 MB，无法在线编辑；请右键下载后编辑', 'warn');
        return;
      }
      let bytes;
      try {
        bytes = await kite.ssh.sftp.readBytes(tab.sessionId, remotePath);
      } catch (e) {
        C.toast('读取远程文件失败：' + (e.message || e), 'error');
        return;
      }
      if (looksBinary(bytes)) {
        C.toast('检测到二进制内容，无法在线编辑；请右键下载后使用本地编辑器', 'warn');
        return;
      }
      const originalText = new TextDecoder('utf-8').decode(bytes);
      const wrap = doc.createElement('div');
      wrap.className = 'editor-wrap';
      wrap.innerHTML =
        '<div class="editor-bar"><span class="ed-file">' +
        C.icon('edit', 14) +
        '<span class="ed-path"></span></span><span class="ed-state" id="edState">已保存</span></div>' +
        '<div class="editor-main"><div class="editor-gutter" id="edGutter" aria-hidden="true"></div>' +
        '<textarea class="editor-text" id="edText" spellcheck="false" wrap="off" autocomplete="off" aria-label="远程文件内容"></textarea></div>';
      wrap.querySelector('.ed-path').textContent = remotePath;
      const ta = wrap.querySelector('#edText');
      const gutter = wrap.querySelector('#edGutter');
      const stateEl = wrap.querySelector('#edState');
      ta.value = originalText;

      let original = originalText;
      let saving = false;
      let closed = false;
      const isDirty = () => ta.value !== original;
      const countLines = () => {
        const n = ta.value.split('\n').length;
        const arr = new Array(n);
        for (let i = 0; i < n; i++) arr[i] = String(i + 1);
        gutter.textContent = arr.join('\n');
        gutter.scrollTop = ta.scrollTop;
      };
      const syncState = () => {
        const d = isDirty();
        stateEl.textContent = d ? '未保存修改' : '已保存';
        stateEl.classList.toggle('dirty', d);
      };
      countLines();
      ta.addEventListener('input', () => {
        countLines();
        syncState();
      });
      ta.addEventListener('scroll', () => {
        gutter.scrollTop = ta.scrollTop;
      });
      ta.addEventListener('keydown', (e) => {
        if (e.key === 'Tab' && !e.shiftKey && !e.ctrlKey && !e.altKey) {
          e.preventDefault();
          const st0 = ta.selectionStart;
          const en = ta.selectionEnd;
          ta.value = ta.value.slice(0, st0) + '  ' + ta.value.slice(en);
          ta.selectionStart = ta.selectionEnd = st0 + 2;
          countLines();
          syncState();
        }
      });

      async function doSave() {
        if (saving) return false;
        if (!isDirty()) {
          C.toast('没有未保存的修改', 'info', 1400);
          return true;
        }
        saving = true;
        stateEl.textContent = '保存中…';
        const val = ta.value;
        try {
          await kite.ssh.sftp.writeText(tab.sessionId, remotePath, val);
          original = val;
          syncState();
          C.toast('已保存 ' + remotePath, 'success', 1900);
          refreshAfterSave(tab);
          return true;
        } catch (e) {
          syncState();
          C.toast('保存失败：' + (e.message || e), 'error');
          return false;
        } finally {
          saving = false;
        }
      }
      async function doSaveAs(modal) {
        const target = await C.promptDialog({ title: '另存为远程文件', label: '新的远程路径', value: remotePath, confirmText: '保存', icon: 'copy', hint: '输入完整的远程绝对路径，例如 /home/ops/notes/new.txt' });
        if (!target) return;
        if (target[0] !== '/') {
          C.toast('请输入以 / 开头的远程路径', 'warn');
          return;
        }
        try {
          await kite.ssh.sftp.writeText(tab.sessionId, posixNormalize(target), ta.value);
          C.toast('已另存为 ' + target, 'success');
          modal.close();
          refreshAfterSave(tab);
        } catch (e) {
          C.toast('另存失败：' + (e.message || e), 'error');
        }
      }
      const modal = C.openModal({
        title: entry.name,
        subtitle: (tab.conn.username || '') + '@' + tab.conn.host + ' · ' + remotePath,
        icon: 'edit',
        width: 920,
        boxClass: 'modal-editor',
        dismissable: false,
        body: wrap,
        footer: [
          { label: '删除文件', kind: 'ghost', close: false, icon: 'trash', onClick: async (m) => { const ok = await C.confirmDialog({ title: '删除远程文件', message: '将永久删除远程文件 ' + remotePath + '，此操作不可撤销。', confirmText: '永久删除', danger: true, icon: 'trash' }); if (!ok) return; try { await kite.ssh.sftp.remove(tab.sessionId, remotePath, { recursive: false }); C.toast('已删除 ' + entry.name, 'success'); m.close(); refreshAfterSave(tab); } catch (e) { C.toast('删除失败：' + (e.message || e), 'error'); } } },
          { spacer: true },
          { label: '取消', kind: 'ghost', close: false, onClick: async (m) => { if (isDirty() && !(await C.confirmDialog({ title: '放弃修改？', message: '当前文件有未保存的修改，关闭后将丢失。', confirmText: '放弃修改', danger: true, icon: 'warning' }))) return; m.close(); } },
          { label: '另存为…', kind: 'ghost', close: false, onClick: async (m) => { await doSaveAs(m); } },
          { label: '保存 (Ctrl+S)', kind: 'primary', icon: 'check', close: false, onClick: async () => { await doSave(); return false; } },
        ],
        onClose: () => {
          closed = true;
          setTimeout(() => { if (!doc.querySelector('.modal-editor')) refreshAfterSave(tab); }, 60);
        },
      });
      modal.el.addEventListener('keydown', (e) => {
        if ((e.ctrlKey || e.metaKey) && (e.key === 's' || e.key === 'S')) {
          e.preventDefault();
          e.stopPropagation();
          void doSave();
        }
      });
      setTimeout(() => {
        try {
          ta.focus();
          ta.setSelectionRange(0, 0);
        } catch (_) {}
      }, 60);
    }
    function refreshAfterSave(tab) {
      if (!tab || tab.disposed) return;
      if (activeTab() === tab && tab.state === 'connected') {
        const s = stateOf(tab);
        void loadPath(tab, s.path, { push: false, keepSel: true });
      }
    }

    async function openImagePreview(tab, entry) {
      const s = stateOf(tab);
      const remotePath = joinPosix(s.path, entry.name);
      if ((entry.size || 0) > 10 * 1024 * 1024) {
        C.toast('图片超过 10 MB，请下载后查看', 'warn');
        return;
      }
      let bytes;
      try {
        bytes = await kite.ssh.sftp.download(tab.sessionId, remotePath, {});
      } catch (e) {
        C.toast('读取图片失败：' + (e.message || e), 'error');
        return;
      }
      const ext = (entry.name.split('.').pop() || 'png').toLowerCase();
      const mime = ext === 'svg' ? 'image/svg+xml' : ext === 'jpg' || ext === 'jpeg' ? 'image/jpeg' : ext === 'gif' ? 'image/gif' : ext === 'webp' ? 'image/webp' : ext === 'bmp' ? 'image/bmp' : 'image/png';
      const blob = new Blob([bytes], { type: mime });
      const url = URL.createObjectURL(blob);
      const body = doc.createElement('div');
      body.className = 'img-prev';
      body.innerHTML = '<div class="img-prev-stage"><img alt="" /></div><div class="img-prev-meta"></div>';
      body.querySelector('img').src = url;
      body.querySelector('.img-prev-meta').textContent = remotePath + ' · ' + C.fmtBytes(bytes.length);
      const modal = C.openModal({
        title: entry.name,
        subtitle: (tab.conn.username || '') + '@' + tab.conn.host + ' · 图片预览',
        icon: 'eye',
        width: 820,
        body: body,
        footer: [
          { spacer: true },
          { label: '下载到本地', kind: 'subtle', icon: 'download', onClick: () => { void downloadEntries(tab, [entry], { promptDir: false }); return false; } },
          { label: '关闭', kind: 'primary', onClick: () => {} },
        ],
        onClose: () => {
          try {
            URL.revokeObjectURL(url);
          } catch (_) {}
        },
      });
      return modal;
    }

    async function openFileEntry(tab, entry) {
      if (!entry) return;
      if (entry.isDir) {
        void loadPath(tab, joinPosix(stateOf(tab).path, entry.name), { push: true });
        return;
      }
      if (isImageName(entry.name)) {
        void openImagePreview(tab, entry);
        return;
      }
      if (isTextEditable(entry.name, entry.size || 0)) {
        void openRemoteEditor(tab, entry);
        return;
      }
      C.toast('该文件不是可在线编辑的文本类型，可右键下载到本地打开', 'info', 2400);
    }

    function showEntryProperties(tab, entry) {
      const remotePath = joinPosix(stateOf(tab).path, entry.name);
      const rows = [
        ['名称', entry.name],
        ['完整路径', remotePath],
        ['类型', entry.isDir ? '文件夹' : '文件'],
        ['大小', entry.isDir ? '—' : C.fmtBytes(entry.size) + '（' + (entry.size || 0) + ' 字节）'],
        ['权限', entry.mode || '—'],
        ['修改时间', C.fmtTimeFull(entry.modTime)],
      ];
      C.openModal({
        title: '属性',
        subtitle: (tab.conn.username || '') + '@' + tab.conn.host,
        icon: 'info',
        width: 500,
        body:
          '<div class="prop-list">' +
          rows.map((r) => '<div class="prop-row"><span>' + C.esc(r[0]) + '</span><b>' + C.esc(r[1]) + '</b></div>').join('') +
          '</div>',
        footer: [
          { label: '复制路径', kind: 'subtle', icon: 'copy', onClick: () => { void App.copyToClipboard(remotePath); return false; } },
          { spacer: true },
          { label: '关闭', kind: 'primary', onClick: () => {} },
        ],
      });
    }

    /* ================= 右键菜单 ================= */
    function showSftpMenu(tab, entry, x, y) {
      const s = stateOf(tab);
      const sel = selectedEntries(tab);
      const items = [];
      if (entry && sel.length > 1) {
        items.push({ heading: '已选 ' + sel.length + ' 项' });
        items.push({ label: '下载所选…', icon: 'download', onClick: () => void downloadEntries(tab, sel, { promptDir: false }) });
        items.push({ label: '下载到…', icon: 'folderOpen', onClick: () => void downloadEntries(tab, sel, { promptDir: true }) });
        items.push({ separator: true });
        items.push({ label: '删除所选（' + sel.length + ' 项）', icon: 'trash', danger: true, onClick: () => void deleteEntries(tab, sel) });
        items.push({ separator: true });
        items.push({ label: '取消选择', icon: 'x', onClick: () => { s.sel.clear(); syncSelBar(tab); } });
        C.showMenu(x, y, items);
        return;
      }
      if (entry && !entry.isDir) {
        if (isTextEditable(entry.name, entry.size || 0)) items.push({ label: '编辑文件', icon: 'edit', onClick: () => void openRemoteEditor(tab, entry) });
        if (isImageName(entry.name)) items.push({ label: '预览图片', icon: 'eye', onClick: () => void openImagePreview(tab, entry) });
        items.push({ label: '下载', icon: 'download', shortcut: '双击无效', onClick: () => void downloadEntries(tab, [entry], { promptDir: false }) });
        items.push({ label: '下载到…', icon: 'folderOpen', onClick: () => void downloadEntries(tab, [entry], { promptDir: true }) });
        items.push({ separator: true });
      } else if (entry && entry.isDir) {
        items.push({ label: '打开文件夹', icon: 'folderOpen', onClick: () => void loadPath(tab, joinPosix(s.path, entry.name), { push: true }) });
        items.push({ label: '下载文件夹', icon: 'download', onClick: () => void downloadEntries(tab, [entry], { promptDir: false }) });
        items.push({ label: '下载到…', icon: 'folderOpen', onClick: () => void downloadEntries(tab, [entry], { promptDir: true }) });
        items.push({ separator: true });
      }
      if (entry) {
        items.push({ label: '重命名', icon: 'edit', onClick: () => void renameEntry(tab, entry) });
        items.push({ label: '复制路径', icon: 'link', onClick: () => void App.copyToClipboard(joinPosix(s.path, entry.name)) });
        items.push({ label: '复制文件名', icon: 'copy', onClick: () => void App.copyToClipboard(entry.name) });
        items.push({ label: '属性', icon: 'info', onClick: () => showEntryProperties(tab, entry) });
        items.push({ separator: true });
        items.push({ label: '删除', icon: 'trash', danger: true, onClick: () => void deleteEntries(tab, [entry]) });
        items.push({ separator: true });
      }
      items.push({ label: '上传文件…', icon: 'upload', onClick: () => void pickAndUploadFiles(tab) });
      items.push({ label: '上传文件夹…', icon: 'folderOpen', onClick: () => void pickAndUploadDir(tab) });
      items.push({ label: '新建文件夹…', icon: 'plus', onClick: () => void mkdirPrompt(tab) });
      items.push({ label: '刷新', icon: 'refresh', shortcut: 'F5', onClick: () => refresh(false) });
      if (tab.state === 'connected' && tab.sessionId) {
        items.push({ separator: true });
        items.push({ label: '复制当前路径', icon: 'link', onClick: () => void App.copyToClipboard(s.path || '/') });
      }
      C.showMenu(x, y, items);
    }

    /* ================= 事件绑定 ================= */
    function bind() {
      cacheEls();
      // 工具栏
      const on = (id, ev, fn) => {
        const el = $(id);
        if (el) el.addEventListener(ev, fn);
      };
      on('#btnSftpClose', 'click', () => close());
      on('#btnSftpRefresh', 'click', () => refresh(true));
      on('#btnSftpBack', 'click', goBack);
      on('#btnSftpFwd', 'click', goFwd);
      on('#btnSftpUp', 'click', goUp);
      on('#btnSftpHome', 'click', goHome);
      on('#btnSftpEditPath', 'click', startEditPath);
      on('#btnSftpUpload', 'click', () => { const t = activeTab(); if (t) void pickAndUploadFiles(t); });
      on('#btnSftpUploadDir', 'click', () => { const t = activeTab(); if (t) void pickAndUploadDir(t); });
      on('#btnSftpMkdir', 'click', () => { const t = activeTab(); if (t) void mkdirPrompt(t); });
      on('#btnSftpHidden', 'click', () => {
        S.state.settings.sftpShowHidden = !S.state.settings.sftpShowHidden;
        void S.saveSettings();
        renderPanel();
      });
      on('#btnSftpDownloadSel', 'click', () => { const t = activeTab(); if (t) void downloadSelected(t, false); });
      on('#btnSftpDeleteSel', 'click', () => { const t = activeTab(); if (t) void deleteSelected(t); });
      on('#btnSftpClearSel', 'click', () => {
        const t = activeTab();
        if (!t) return;
        stateOf(t).sel.clear();
        syncSelBar(t);
      });

      // 面包屑
      els.crumbs.addEventListener('click', (e) => {
        const b = e.target.closest('[data-crumb]');
        const tab = activeTab();
        if (!b || !tab) return;
        void loadPath(tab, b.dataset.crumb || '/', { push: true });
      });

      // 路径输入
      els.pathInput.addEventListener('keydown', (e) => {
        if (e.key === 'Enter') {
          e.preventDefault();
          finishEditPath(true);
        } else if (e.key === 'Escape') {
          e.preventDefault();
          finishEditPath(false);
        }
      });
      els.pathInput.addEventListener('blur', () => finishEditPath(false));

      // 筛选
      els.filter.addEventListener('input', () => {
        const tab = activeTab();
        if (!tab) return;
        const s = stateOf(tab);
        s.filter = els.filter.value;
        els.filterClear.hidden = !s.filter;
        refreshRowsOnly(tab);
      });
      els.filterClear.addEventListener('click', () => {
        const tab = activeTab();
        if (!tab) return;
        const s = stateOf(tab);
        s.filter = '';
        els.filter.value = '';
        els.filterClear.hidden = true;
        refreshRowsOnly(tab);
        els.filter.focus();
      });

      // 排序表头
      doc.querySelectorAll('.sftp-cols [data-sort]').forEach((el) => {
        el.addEventListener('click', () => {
          const tab = activeTab();
          if (!tab) return;
          const s = stateOf(tab);
          const k = el.dataset.sort;
          if (s.sortKey === k) s.sortDir = -s.sortDir;
          else {
            s.sortKey = k;
            s.sortDir = 1;
          }
          refreshRowsOnly(tab);
        });
      });

      // 行点击 / 双击 / 右键
      els.rows.addEventListener('click', (e) => {
        const tab = activeTab();
        if (!tab) return;
        const row = e.target.closest('.sftp-row');
        if (!row) return;
        const s = stateOf(tab);
        const name = row.dataset.name;
        const view = computeView(s);
        const idx = view.findIndex((x) => x.name === name);
        if (e.target.closest('.r-ck')) {
          if (s.sel.has(name)) s.sel.delete(name);
          else s.sel.add(name);
          s.lastClickedIdx = idx;
          syncSelBar(tab);
          return;
        }
        if (e.ctrlKey || e.metaKey) {
          if (s.sel.has(name)) s.sel.delete(name);
          else s.sel.add(name);
          s.lastClickedIdx = idx;
        } else if (e.shiftKey && s.lastClickedIdx >= 0) {
          const a = Math.min(s.lastClickedIdx, idx);
          const b = Math.max(s.lastClickedIdx, idx);
          s.sel.clear();
          for (let i = a; i <= b; i++) s.sel.add(view[i].name);
        } else {
          s.sel.clear();
          s.sel.add(name);
          s.lastClickedIdx = idx;
        }
        syncSelBar(tab);
      });
      els.rows.addEventListener('dblclick', (e) => {
        const tab = activeTab();
        if (!tab) return;
        const row = e.target.closest('.sftp-row');
        if (!row) return;
        const s = stateOf(tab);
        const entry = findEntry(s, row.dataset.name);
        if (entry) void openFileEntry(tab, entry);
      });
      els.rows.addEventListener('contextmenu', (e) => {
        const tab = activeTab();
        if (!tab) return;
        e.preventDefault();
        const row = e.target.closest('.sftp-row');
        const s = stateOf(tab);
        let entry = null;
        if (row) {
          entry = findEntry(s, row.dataset.name);
          if (entry && !s.sel.has(entry.name)) {
            s.sel.clear();
            s.sel.add(entry.name);
            syncSelBar(tab);
          }
        } else {
          s.sel.clear();
          syncSelBar(tab);
        }
        showSftpMenu(tab, entry, e.clientX, e.clientY);
      });
      els.empty.addEventListener('click', (e) => {
        const b = e.target.closest('[data-sftp-act]');
        const tab = activeTab();
        if (!b || !tab) return;
        if (b.dataset.sftpAct === 'retry') refresh(false);
        if (b.dataset.sftpAct === 'clear-filter') {
          const s = stateOf(tab);
          s.filter = '';
          els.filter.value = '';
          els.filterClear.hidden = true;
          refreshRowsOnly(tab);
        }
      });

      // 传输面板
      on('#tpClear', 'click', clearDone);
      on('#tpClose', 'click', closeTransfers);
      els.tpList.addEventListener('click', (e) => {
        const b = e.target.closest('[data-tp-cancel],[data-tp-remove],[data-tp-retry]');
        if (!b) return;
        if (b.dataset.tpCancel) cancelTask(b.dataset.tpCancel);
        else if (b.dataset.tpRemove) removeTask(b.dataset.tpRemove);
        else if (b.dataset.tpRetry) retryTask(b.dataset.tpRetry);
      });

      // 拖拽上传
      const hasFiles = (e) => {
        const dt = e.dataTransfer;
        if (!dt) return false;
        const types = dt.types ? Array.from(dt.types) : [];
        return types.indexOf('Files') >= 0;
      };
      let dragDepth = 0;
      const bindDropZone = (zone, overlay, onFiles, allowFn) => {
        if (!zone) return;
        let depth = 0;
        zone.addEventListener('dragenter', (e) => {
          if (!hasFiles(e)) return;
          if (allowFn && !allowFn()) return;
          e.preventDefault();
          depth++;
          if (overlay) overlay.hidden = false;
        });
        zone.addEventListener('dragover', (e) => {
          if (!hasFiles(e)) return;
          if (allowFn && !allowFn()) return;
          e.preventDefault();
          e.dataTransfer.dropEffect = 'copy';
        });
        zone.addEventListener('dragleave', (e) => {
          if (!hasFiles(e)) return;
          depth = Math.max(0, depth - 1);
          if (depth === 0 && overlay) overlay.hidden = true;
        });
        zone.addEventListener('drop', (e) => {
          if (!hasFiles(e)) return;
          e.preventDefault();
          depth = 0;
          if (overlay) overlay.hidden = true;
          if (allowFn && !allowFn()) return;
          const files = Array.from(e.dataTransfer.files || []);
          if (files.length) onFiles(files);
        });
      };
      bindDropZone(els.panel, els.drop, (files) => {
        const t = activeTab();
        if (t) uploadDroppedFiles(t, files);
      }, () => {
        const t = activeTab();
        return !!(t && t.state === 'connected' && t.sessionId);
      });
      bindDropZone(els.termArea, els.termDrop, (files) => {
        const t = activeTab();
        if (t) uploadDroppedFiles(t, files);
      }, () => {
        const t = activeTab();
        return !!(t && t.state === 'connected' && t.sessionId && st().sftpOpen);
      });
      // 防止文件拖到页面其它位置时浏览器直接打开
      doc.addEventListener('dragover', (e) => {
        if (hasFiles(e)) e.preventDefault();
      });
      doc.addEventListener('drop', (e) => {
        if (hasFiles(e)) e.preventDefault();
      });
    }

    /* ================= 对外 API ================= */
    function open() {
      const tab = activeTab();
      if (!tab) {
        C.toast('请先打开或新建一个 SSH 连接', 'info', 2000);
        return;
      }
      st().sftpOpen = true;
      renderPanel();
      if (tab.state === 'connected' && tab.sessionId) void ensureLoaded(tab);
    }
    function close() {
      st().sftpOpen = false;
      renderPanel();
      const term = activeTab() && activeTab().term;
      if (term) term.focus();
    }
    function toggle() {
      if (st().sftpOpen) close();
      else open();
    }
    function onActivate() {
      renderPanel();
      const tab = activeTab();
      if (st().sftpOpen && tab && tab.state === 'connected' && tab.sessionId) void ensureLoaded(tab);
    }
    function onTabConnected(tab) {
      if (!tab) return;
      const s = stateOf(tab);
      // 家目录由 pwd 异步探测：尚未返回时不要用默认 "/" 占位，避免覆盖真实家目录
      if (!s.home && tab.homeDir && tab.homeDir !== '/') {
        s.home = tab.homeDir;
        if (!s.path) s.path = s.home;
      }
      if (tab === activeTab()) renderPanel();
      if (st().sftpOpen && tab === activeTab() && !s.loaded) void ensureLoaded(tab);
    }
    function onTabStateChange(tab) {
      if (tab && tab === activeTab()) renderPanel();
    }
    function initTabHome(tab) {
      const s = stateOf(tab);
      if (!s.home && tab.homeDir && tab.homeDir !== '/') s.home = tab.homeDir;
      if (!s.path && s.home) s.path = s.home;
      if (s.editingPath) s.editingPath = false;
      renderPanel();
    }

    App.sftp = {
      init: function () {
        cacheEls();
        bind();
        renderPanel();
        renderTransfers();
      },
      toggle: toggle,
      open: open,
      close: close,
      render: renderPanel,
      refresh: refresh,
      loadPath: loadPath,
      ensureLoaded: ensureLoaded,
      onActivate: onActivate,
      onTabConnected: onTabConnected,
      onTabStateChange: onTabStateChange,
      initTabHome: initTabHome,
      startEditPath: startEditPath,
      uploadDroppedFiles: uploadDroppedFiles,
      openRemoteEditor: openRemoteEditor,
      openImagePreview: openImagePreview,
      openFileEntry: openFileEntry,
    };
    App.transfers = {
      list: tasks,
      open: openTransfers,
      close: closeTransfers,
      toggle: toggleTransfers,
      activeCount: activeCount,
      activeCountForTab: activeCountForTab,
      cancelForTab: cancelForTab,
      cancel: cancelTask,
      clearDone: clearDone,
      tick: tick,
      render: renderTransfers,
    };
    App.sftpHelpers = { posixNormalize: posixNormalize, joinPosix: joinPosix, dirnamePosix: dirnamePosix, baseNameAny: baseNameAny };
  }

  global.KiteSFTPSetup = setup;
})(typeof window !== 'undefined' ? window : globalThis);
