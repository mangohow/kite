/* Kite SSH — 应用主流程：连接库、多标签终端、模态编辑、设置、状态栏与快捷键 */
(function () {
  'use strict';

  const C = window.KiteCore;
  const S = window.KiteSSHStore;
  const $ = (sel, root) => (root || document).querySelector(sel);
  const $$ = (sel, root) => Array.from((root || document).querySelectorAll(sel));
  const esc = C.esc;
  const icon = C.icon;

  if (S.HIDDEN_PAGE) return; // 隐藏调度页只保留 store.js 中的命令处理器

  const MAX_TABS = 8;
  const state = S.state;
  state.tabs = [];
  state.activeTabId = null;
  state.sftpOpen = false;
  state.lastPendingTs = 0;

  const App = {
    C: C,
    S: S,
    state: state,
    getActiveTab: function () {
      for (const t of state.tabs) if (t.id === state.activeTabId) return t;
      return null;
    },
    getTab: function (id) {
      for (const t of state.tabs) if (t.id === id) return t;
      return null;
    },
  };
  window.KiteSSHApp = App;

  /* ================= 小工具 ================= */
  function iconify(root) {
    $$('[data-ic]', root).forEach((el) => {
      const name = el.dataset.ic;
      const size = Number(el.dataset.icSize) || 16;
      el.innerHTML = icon(name, size);
      el.classList.add('ic-wrap');
    });
  }
  const STATIC_ICONS = {
    '#btnNewTab': ['plus', 15],
    '#btnSettings': ['settings', 17],
    '#btnSideNew': ['plus', 15],
    '#connSearchClear': ['x', 12],
    '#btnExpandSide': ['chevronRight', 16],
    '#btnSftpRefresh': ['refresh', 15],
    '#btnSftpClose': ['x', 15],
    '#btnSftpBack': ['arrowLeft', 15],
    '#btnSftpFwd': ['arrowRight', 15],
    '#btnSftpUp': ['arrowUp', 15],
    '#btnSftpHome': ['home', 15],
    '#btnSftpEditPath': ['edit', 14],
    '#btnSftpHidden': ['eye', 14],
    '#sftpFilterClear': ['x', 12],
    '#termFindPrev': ['chevronUp', 14],
    '#termFindNext': ['chevronDown', 14],
    '#termFindClose': ['x', 14],
    '#connBannerClose': ['x', 14],
    '#tpClose': ['chevronDown', 14],
  };
  function fillStaticIcons() {
    Object.keys(STATIC_ICONS).forEach((sel) => {
      const el = $(sel);
      if (el && !el.querySelector('svg')) el.innerHTML = icon(STATIC_ICONS[sel][0], STATIC_ICONS[sel][1]);
    });
  }
  function baseNameAny(p) {
    p = String(p || '').replace(/[\\/]+$/, '');
    const i = Math.max(p.lastIndexOf('/'), p.lastIndexOf('\\'));
    return i >= 0 ? p.slice(i + 1) : p;
  }
  function avatarLetter(name) {
    const s = String(name || '?').trim();
    if (!s) return '?';
    return s[0].toUpperCase();
  }
  function policyLabel(v) {
    for (const p of S.KEY_POLICIES) if (p.value === v) return p.label;
    return '首次询问（推荐）';
  }
  function policyHint(v) {
    for (const p of S.KEY_POLICIES) if (p.value === v) return p.hint;
    return '';
  }

  let settingsTimer = 0;
  function scheduleSaveSettings() {
    if (settingsTimer) clearTimeout(settingsTimer);
    settingsTimer = setTimeout(() => {
      settingsTimer = 0;
      void S.saveSettings();
    }, 250);
  }
  let connsTimer = 0;
  function scheduleSaveConnections() {
    if (connsTimer) clearTimeout(connsTimer);
    connsTimer = setTimeout(() => {
      connsTimer = 0;
      void S.saveConnections();
    }, 300);
  }

  async function copyToClipboard(text) {
    if (!text) return false;
    try {
      await S.api('/api/clipboard', { text: String(text) });
      C.toast('已复制 ' + String(text).length + ' 个字符', 'success', 1400);
      return true;
    } catch (e) {
      C.toast('复制失败：' + (e.message || e), 'error');
      return false;
    }
  }
  async function readClipboard() {
    try {
      const r = await S.api('/api/clipboard');
      return (r && r.text) || '';
    } catch (e) {
      C.toast('读取剪贴板失败：' + (e.message || e), 'error');
      return '';
    }
  }
  App.copyToClipboard = copyToClipboard;
  App.readClipboard = readClipboard;

  function applyUiTheme() {
    const mode = state.settings.uiTheme === 'light' ? 'light' : 'dark';
    document.documentElement.dataset.uiTheme = mode;
  }

  function applyTerminalPrefs() {
    const prefs = S.terminalPrefs();
    const theme = window.KiteTermThemes.get(prefs.themeId);
    for (const tab of state.tabs) {
      const term = tab.term;
      if (!term) continue;
      if (tab.wrapEl) tab.wrapEl.style.background = theme.background;
      term.setTheme(theme);
      term.setFontSize(prefs.fontSize);
      term.setFontFamily(prefs.fontFamily);
      term.setCursorStyle(prefs.cursorStyle);
      term.setCursorBlink(prefs.cursorBlink);
      term.setCopyOnSelect(prefs.copyOnSelect);
      term.setScrollback(prefs.scrollback);
    }
    document.documentElement.dataset.termTheme = theme.id;
    updateStatusBar();
  }

  function applySidebarCollapsed() {
    const col = !!state.settings.sidebarCollapsed;
    const app = $('#app');
    if (app) app.classList.toggle('side-collapsed', col);
    const sb = $('#sidebar');
    if (sb) sb.hidden = col;
    const btn = $('#btnExpandSide');
    if (btn) btn.hidden = !col;
  }

  /* ================= 侧栏连接列表 ================= */
  function connOpenStatus(connId) {
    let connected = false;
    let connecting = false;
    for (const t of state.tabs) {
      if (t.connId !== connId) continue;
      if (t.state === 'connected') connected = true;
      else if (t.state === 'connecting') connecting = true;
    }
    return connected ? 'online' : connecting ? 'connecting' : '';
  }

  function renderConnList() {
    const listEl = $('#connList');
    if (!listEl) return;
    const total = state.connections.length;
    const countEl = $('#connCount');
    if (countEl) countEl.textContent = String(total);
    const q = ($('#connSearch').value || '').trim().toLowerCase();
    const clearBtn = $('#connSearchClear');
    if (clearBtn) clearBtn.hidden = !q;
    const tokens = q ? q.split(/\s+/).filter(Boolean) : [];
    const activeTab = App.getActiveTab();
    const conns = state.connections.filter((c) => {
      if (!tokens.length) return true;
      const hay = (c.name + ' ' + c.username + '@' + c.host + ':' + c.port + ' ' + c.group + ' ' + c.note).toLowerCase();
      return tokens.every((t) => hay.indexOf(t) >= 0);
    });
    if (!conns.length) {
      if (!total) {
        listEl.innerHTML =
          '<div class="side-empty"><span class="se-art">' + icon('server', 30) + '</span><b>还没有保存的连接</b><span>添加你的第一台服务器，开始安全连接</span><button type="button" class="btn primary sm" data-side-new>' + icon('plus', 14) + '<span>新建连接</span></button></div>';
      } else {
        listEl.innerHTML = '<div class="side-empty small"><span class="se-art">' + icon('search', 24) + '</span><b>没有匹配的连接</b><span>试试其它关键词，或清空搜索</span></div>';
      }
      return;
    }
    const groups = new Map();
    for (const c of conns) {
      const g = String(c.group || '').trim();
      if (!groups.has(g)) groups.set(g, []);
      groups.get(g).push(c);
    }
    const keys = Array.from(groups.keys()).sort((a, b) => (a === '' ? -1 : b === '' ? 1 : a.localeCompare(b, 'zh-CN')));
    let html = '';
    for (const g of keys) {
      const arr = groups.get(g).slice().sort((a, b) => (b.lastUsedAt || 0) - (a.lastUsedAt || 0) || (a.name || a.host).localeCompare(b.name || b.host, 'zh-CN'));
      if (keys.length > 1 || g) {
        html += '<div class="conn-group"><span class="cg-line"></span><span class="cg-name">' + esc(g || '未分组') + '</span><span class="cg-count">' + arr.length + '</span><span class="cg-line"></span></div>';
      }
      for (const c of arr) {
        const stt = connOpenStatus(c.id);
        const isActive = activeTab && activeTab.connId === c.id;
        const jump = c.jumpId ? S.getConn(c.jumpId) : null;
        const name = c.name || c.username + '@' + c.host || '未命名连接';
        const sub = (c.username || '?') + '@' + (c.host || '?') + (c.port && Number(c.port) !== 22 ? ':' + c.port : '');
        html +=
          '<div class="conn-item' +
          (isActive ? ' is-active' : '') +
          (stt ? ' is-' + stt : '') +
          '" data-conn-id="' +
          esc(c.id) +
          '" style="--c:' +
          esc(c.color || S.COLORS[0]) +
          '" title="' +
          esc(S.sshCommand(c) + (jump ? ' · 经跳板机 ' + (jump.name || jump.host) : '') + (c.note ? '\n' + c.note : '')) +
          '">' +
          '<span class="conn-avatar">' +
          esc(avatarLetter(name)) +
          '</span>' +
          '<div class="conn-tx"><b>' +
          esc(name) +
          '</b><small><span class="conn-sub">' +
          esc(sub) +
          '</span>' +
          (jump ? '<span class="conn-jump">' + icon('plug', 11) + esc(jump.name || jump.host) + '</span>' : '') +
          '</small></div>' +
          '<span class="conn-dot ' +
          stt +
          '"></span>' +
          '<button type="button" class="conn-more" data-act="menu" title="更多操作">' +
          icon('more', 15) +
          '</button>' +
          '</div>';
      }
    }
    listEl.innerHTML = html;
  }

  function openConnMenu(conn, x, y) {
    C.showMenu(x, y, [
      { label: '打开连接', icon: 'play', onClick: () => openConnection(conn) },
      { label: '复制 SSH 命令', icon: 'copy', onClick: () => void copyToClipboard(S.sshCommand(conn)) },
      { label: '复制主机地址', icon: 'link', onClick: () => void copyToClipboard((conn.username || '') + '@' + conn.host + ':' + (Number(conn.port) || 22)) },
      { separator: true },
      { label: '编辑连接', icon: 'edit', onClick: () => openConnEditor({ conn: conn }) },
      {
        label: '复制连接',
        icon: 'copy',
        onClick: async () => {
          const cp = await S.duplicateConnection(conn.id);
          if (cp) {
            renderConnList();
            updateWelcome();
            C.toast('已复制连接：' + cp.name, 'success');
          }
        },
      },
      { label: '删除连接', icon: 'trash', danger: true, onClick: () => void deleteConnConfirm(conn) },
    ]);
  }

  async function deleteConnConfirm(conn) {
    const ok = await C.confirmDialog({
      title: '删除连接',
      message: '确定删除连接「' + (conn.name || conn.host) + '」吗？已保存的密码 / 私钥也会一并从加密凭据库移除，此操作不可撤销。',
      confirmText: '删除连接',
      danger: true,
      icon: 'trash',
    });
    if (!ok) return;
    await S.deleteConnection(conn.id);
    renderConnList();
    updateWelcome();
    if (App.getActiveTab()) updateStatusBar();
    C.toast('已删除连接 ' + (conn.name || conn.host), 'success');
  }

  /* ================= 连接编辑弹窗 ================= */
  function openConnEditor(opts) {
    opts = opts || {};
    const editing = opts.conn ? S.getConn(opts.conn.id) || S.normalizeConn(opts.conn) : null;
    const quick = opts.quick || null;
    const isEdit = !!editing;
    const conn = editing ? Object.assign({}, editing) : S.newConnDefaults();
    if (!isEdit) {
      conn.hostKeyPolicy = '';
      if (quick) {
        conn.host = quick.host || '';
        conn.port = quick.port || 22;
        conn.username = quick.username || '';
      }
    }
    let authType = conn.authType || 'password';
    let color = conn.color || S.COLORS[0];
    let clearPwd = false;
    let clearKey = false;
    let clearPass = false;
    let saving = false;

    const byId = {};
    for (const c of state.connections) byId[c.id] = c;
    byId[conn.id] = conn;
    const jumpCandidates = state.connections.filter((c) => {
      if (c.id === conn.id) return false;
      let cur = c;
      let depth = 0;
      const seen = {};
      seen[conn.id] = true;
      while (cur) {
        if (seen[cur.id]) return false;
        seen[cur.id] = true;
        if (cur.jumpId) {
          depth++;
          cur = byId[cur.jumpId] || null;
        } else cur = null;
      }
      return depth <= 1;
    });
    const groups = Array.from(new Set(state.connections.map((c) => String(c.group || '').trim()).filter(Boolean)));

    const focusField = !isEdit && quick && quick.host ? (quick.username ? 'password' : 'user') : isEdit ? '' : 'name';
    const body = document.createElement('div');
    body.className = 'ce-form';
    body.innerHTML =
      '<div class="ce-grid">' +
      '<div class="form-field span2"><label class="field-label" for="ceName">连接名称</label><div class="name-row">' +
      '<input class="input" id="ceName" type="text" maxlength="60" placeholder="例如 生产环境 Web 01" value="' +
      esc(conn.name) +
      '" autocomplete="off"' +
      (focusField === 'name' ? ' autofocus' : '') +
      ' />' +
      '<div class="color-pick" id="ceColors">' +
      S.COLORS.map((c) => '<button type="button" class="color-dot' + (c === color ? ' active' : '') + '" data-color="' + c + '" style="--c:' + c + '" title="标签颜色" aria-label="颜色"></button>').join('') +
      '</div></div></div>' +
      '<div class="form-field"><label class="field-label" for="ceHost">主机地址 <i>*</i></label><input class="input mono" id="ceHost" type="text" placeholder="10.0.0.8 或 ssh.example.com" value="' +
      esc(conn.host) +
      '" spellcheck="false" autocomplete="off"' +
      (focusField === 'host' ? ' autofocus' : '') +
      ' /></div>' +
      '<div class="form-field port-field"><label class="field-label" for="cePort">端口</label><input class="input mono" id="cePort" type="number" min="1" max="65535" placeholder="22" value="' +
      esc(conn.port || 22) +
      '" /></div>' +
      '<div class="form-field"><label class="field-label" for="ceUser">用户名 <i>*</i></label><input class="input mono" id="ceUser" type="text" placeholder="root / ops / ubuntu" value="' +
      esc(conn.username) +
      '" spellcheck="false" autocomplete="off"' +
      (focusField === 'user' ? ' autofocus' : '') +
      ' /></div>' +
      '<div class="form-field"><label class="field-label">认证方式</label><div class="seg" id="ceAuthSeg">' +
      '<button type="button" class="seg-btn' +
      (authType === 'password' ? ' active' : '') +
      '" data-auth="password">密码</button>' +
      '<button type="button" class="seg-btn' +
      (authType === 'key' ? ' active' : '') +
      '" data-auth="key">SSH 私钥</button>' +
      '</div></div>' +
      '<div class="form-field span2 auth-pane" data-pane="password"' +
      (authType === 'password' ? '' : ' hidden') +
      '><label class="field-label" for="cePassword">密码</label><div class="input-wrap">' +
      '<input class="input mono" id="cePassword" type="password" autocomplete="new-password" placeholder="' +
      (conn.hasPassword ? '已加密保存，留空保持不变' : '输入登录密码（将加密保存到本机凭据库）') +
      '"' +
      (focusField === 'password' ? ' autofocus' : '') +
      ' /><button type="button" class="input-btn" id="cePwdEye" title="显示 / 隐藏密码">' +
      icon('eye', 15) +
      '</button></div><div class="field-hint" id="cePwdHint"></div></div>' +
      '<div class="form-field span2 auth-pane" data-pane="key"' +
      (authType === 'key' ? '' : ' hidden') +
      '><label class="field-label" for="cePrivateKey">SSH 私钥</label><div class="key-row">' +
      '<textarea class="input mono key-area" id="cePrivateKey" rows="4" spellcheck="false" autocomplete="off" placeholder="' +
      (conn.hasKey ? '已加密保存私钥，留空保持不变' : '-----BEGIN OPENSSH PRIVATE KEY-----\n粘贴私钥内容，或点击右侧从文件读取') +
      '"></textarea>' +
      '<div class="key-side"><button type="button" class="btn subtle sm" id="ceReadKey">' +
      icon('folderOpen', 14) +
      '<span>从文件读取…</span></button><button type="button" class="btn ghost sm" id="ceClearKeyToggle" hidden>' +
      icon('x', 13) +
      '<span>清除已保存</span></button></div></div>' +
      '<div class="field-hint" id="ceKeyHint"></div>' +
      '<label class="field-label sec-label" for="cePassphrase">私钥口令（可选）</label><div class="input-wrap">' +
      '<input class="input mono" id="cePassphrase" type="password" autocomplete="new-password" placeholder="' +
      (conn.hasPassphrase ? '已保存口令，留空保持不变' : '私钥没有口令时留空') +
      '" /><button type="button" class="input-btn" id="cePassEye" title="显示 / 隐藏口令">' +
      icon('eye', 15) +
      '</button></div><div class="field-hint" id="cePassHint"></div></div>' +
      '<div class="form-field"><label class="field-label" for="ceGroup">分组</label><input class="input" id="ceGroup" type="text" list="ceGroupList" placeholder="例如 生产环境（可留空）" value="' +
      esc(conn.group) +
      '" autocomplete="off" /><datalist id="ceGroupList">' +
      groups.map((g) => '<option value="' + esc(g) + '"></option>').join('') +
      '</datalist></div>' +
      '<div class="form-field"><label class="field-label" for="ceJump">跳板机</label><select class="input select" id="ceJump"><option value="">不使用跳板机</option>' +
      jumpCandidates
        .map((c) => '<option value="' + esc(c.id) + '"' + (conn.jumpId === c.id ? ' selected' : '') + '>' + esc(c.name || c.username + '@' + c.host) + '（' + esc((c.username || '') + '@' + c.host) + '）</option>')
        .join('') +
      '</select></div>' +
      '<div class="form-field"><label class="field-label" for="ceKeyPolicy">主机密钥校验</label><select class="input select" id="ceKeyPolicy"><option value="">跟随默认（' +
      esc(policyLabel(state.settings.defaultKeyPolicy)) +
      '）</option>' +
      S.KEY_POLICIES.map((p) => '<option value="' + p.value + '"' + (conn.hostKeyPolicy === p.value ? ' selected' : '') + '>' + esc(p.label) + '</option>').join('') +
      '</select></div>' +
      '<div class="form-field"><label class="field-label" for="ceStartup">登录后执行命令（可选）</label><input class="input mono" id="ceStartup" type="text" placeholder="例如 cd /var/www && ls -la" value="' +
      esc(conn.startupCommand) +
      '" spellcheck="false" autocomplete="off" /></div>' +
      '<div class="form-field span2"><label class="field-label" for="ceNote">备注</label><input class="input" id="ceNote" type="text" maxlength="120" placeholder="可选，例如所属项目、负责人" value="' +
      esc(conn.note) +
      '" /></div>' +
      '<div class="form-error span2" id="ceError" hidden></div>' +
      '</div>';

    const q = (sel) => body.querySelector(sel);
    const showError = (msg) => {
      const el = q('#ceError');
      el.textContent = msg;
      el.hidden = false;
      el.scrollIntoView({ block: 'nearest' });
    };
    const clearError = () => {
      const el = q('#ceError');
      el.hidden = true;
      el.textContent = '';
    };

    function syncAuthPanes() {
      body.querySelectorAll('[data-pane]').forEach((p) => {
        p.hidden = p.dataset.pane !== authType;
      });
      body.querySelectorAll('#ceAuthSeg .seg-btn').forEach((b) => b.classList.toggle('active', b.dataset.auth === authType));
    }
    function syncHints() {
      const pwdHint = q('#cePwdHint');
      if (clearPwd) pwdHint.innerHTML = '保存后将清除已保存的密码 <button type="button" class="link-btn" id="ceUndoPwd">撤销</button>';
      else if (conn.hasPassword) pwdHint.innerHTML = '<span class="saved-dot"></span>已加密保存密码，仅在 Kite 客户端本地使用 <button type="button" class="link-btn" id="ceClearPwd">清除已保存密码</button>';
      else pwdHint.textContent = '密码通过 Kite 加密凭据库保存，不会写入连接配置或日志';
      const keyHint = q('#ceKeyHint');
      const clearKeyBtn = q('#ceClearKeyToggle');
      if (clearKey) keyHint.innerHTML = '保存后将清除已保存的私钥 <button type="button" class="link-btn" id="ceUndoKey">撤销</button>';
      else if (conn.hasKey) keyHint.innerHTML = '<span class="saved-dot"></span>已加密保存私钥，连接时由运行时解密使用';
      else keyHint.textContent = '支持 OpenSSH / PEM 格式私钥；私钥与口令均加密保存，不写入连接配置';
      if (clearKeyBtn) clearKeyBtn.hidden = !(conn.hasKey || clearKey);
      const passHint = q('#cePassHint');
      if (clearPass) passHint.innerHTML = '保存后将清除已保存的口令 <button type="button" class="link-btn" id="ceUndoPass">撤销</button>';
      else if (conn.hasPassphrase) passHint.innerHTML = '<span class="saved-dot"></span>已加密保存私钥口令 <button type="button" class="link-btn" id="ceClearPass">清除口令</button>';
      else passHint.textContent = '';
      const hook = (id, fn) => {
        const el = q('#' + id);
        if (el) el.onclick = fn;
      };
      hook('ceClearPwd', () => { clearPwd = true; syncHints(); });
      hook('ceUndoPwd', () => { clearPwd = false; syncHints(); });
      hook('ceClearPass', () => { clearPass = true; syncHints(); });
      hook('ceUndoPass', () => { clearPass = false; syncHints(); });
      hook('ceUndoKey', () => { clearKey = false; syncHints(); });
    }
    syncAuthPanes();
    syncHints();

    function toggleInputType(input, btn) {
      if (!input) return;
      const isPwd = input.type === 'password';
      input.type = isPwd ? 'text' : 'password';
      if (btn) btn.innerHTML = icon(isPwd ? 'eyeOff' : 'eye', 15);
    }

    body.querySelector('#ceAuthSeg').addEventListener('click', (e) => {
      const b = e.target.closest('[data-auth]');
      if (!b) return;
      authType = b.dataset.auth === 'key' ? 'key' : 'password';
      clearError();
      syncAuthPanes();
    });
    body.querySelector('#ceColors').addEventListener('click', (e) => {
      const b = e.target.closest('[data-color]');
      if (!b) return;
      color = b.dataset.color;
      body.querySelectorAll('#ceColors .color-dot').forEach((d) => d.classList.toggle('active', d.dataset.color === color));
    });
    const pwdInput = q('#cePassword');
    const keyInput = q('#cePrivateKey');
    const passInput = q('#cePassphrase');
    body.querySelector('#cePwdEye').addEventListener('click', (e) => toggleInputType(pwdInput, e.currentTarget));
    body.querySelector('#cePassEye').addEventListener('click', (e) => toggleInputType(passInput, e.currentTarget));
    body.querySelector('#ceReadKey').addEventListener('click', async () => {
      if (!S.TOKEN) {
        C.toast('文件系统能力不可用', 'error');
        return;
      }
      try {
        const grants = await S.fsApi.pick({ mode: 'file', access: 'read', title: '选择 SSH 私钥文件' });
        if (!grants || !grants.length) return;
        const g = grants[0];
        const rel = baseNameAny(g.path);
        const text = await S.fsApi.readText(g.grantId, rel, { maxBytes: 128 * 1024 });
        keyInput.value = text;
        clearKey = false;
        syncHints();
        clearError();
        C.toast('已读取私钥文件：' + (rel || 'private key'), 'success', 1800);
      } catch (e) {
        C.toast('读取私钥文件失败：' + (e.message || e), 'error');
      }
    });
    body.querySelector('#ceClearKeyToggle').addEventListener('click', () => {
      clearKey = !clearKey;
      if (clearKey) keyInput.value = '';
      syncHints();
    });
    // 输入时清除错误
    body.addEventListener('input', (e) => {
      if (e.target && e.target.matches && e.target.matches('.input')) clearError();
    });

    async function doSave(connectAfter, modal) {
      if (saving) return;
      clearError();
      const name = q('#ceName').value.trim();
      const host = q('#ceHost').value.trim();
      const portRaw = q('#cePort').value.trim();
      const port = portRaw === '' ? 22 : Number(portRaw);
      const username = q('#ceUser').value.trim();
      const group = q('#ceGroup').value.trim();
      const jumpId = q('#ceJump').value;
      const hostKeyPolicy = q('#ceKeyPolicy').value;
      const startupCommand = q('#ceStartup').value.trim();
      const note = q('#ceNote').value.trim();
      if (!host) return showError('请填写主机地址');
      if (!username) return showError('请填写用户名');
      if (!Number.isInteger(port) || port < 1 || port > 65535) return showError('端口需为 1–65535 的整数');

      const next = Object.assign({}, conn);
      next.name = name || username + '@' + host;
      next.host = host;
      next.port = port;
      next.username = username;
      next.authType = authType;
      next.group = group;
      next.jumpId = jumpId || '';
      next.hostKeyPolicy = hostKeyPolicy || '';
      next.startupCommand = startupCommand;
      next.note = note;
      next.color = color;

      // 跳板机校验
      const all = state.connections.filter((c) => c.id !== next.id).concat([next]);
      const jumpErr = S.jumpChainError(next, all);
      if (jumpErr) return showError(jumpErr);

      // 凭据校验（在写入任何凭据前先确认输入完整）
      const pwdVal = pwdInput.value;
      const keyVal = keyInput.value.trim();
      const passVal = passInput.value;
      if (authType === 'password') {
        if (!pwdVal && !(conn.hasPassword && !clearPwd)) return showError(conn.hasPassword && clearPwd ? '已选择清除密码，请输入新密码或撤销清除' : '请填写登录密码（将加密保存到本机凭据库）');
      } else {
        if (keyVal && (keyVal.length > 60 * 1024 || keyVal.indexOf('PRIVATE KEY') < 0)) return showError('私钥内容无效：请粘贴 PEM / OpenSSH 私钥文本（-----BEGIN ... PRIVATE KEY-----）');
        if (!keyVal && !(conn.hasKey && !clearKey)) return showError(conn.hasKey && clearKey ? '已选择清除私钥，请粘贴新私钥或撤销清除' : '请粘贴私钥内容，或点击「从文件读取…」');
        if (passVal.length > 4096) return showError('私钥口令过长');
      }
      saving = true;
      const btns = modal ? modal.el.querySelectorAll('.modal-foot .btn') : [];
      btns.forEach((b) => (b.disabled = true));
      try {
        // 写入 / 更新 / 清除凭据
        if (authType === 'password') {
          if (pwdVal) {
            await S.setSecret(next.id, 'password', pwdVal);
            next.hasPassword = true;
            clearPwd = false;
          } else if (clearPwd) {
            await S.removeSecret(next.id, 'password');
            next.hasPassword = false;
            clearPwd = false;
          }
        } else {
          if (keyVal) {
            await S.setSecret(next.id, 'key', keyVal);
            next.hasKey = true;
            clearKey = false;
          } else if (clearKey) {
            await S.removeSecret(next.id, 'key');
            next.hasKey = false;
            clearKey = false;
          }
          if (passVal) {
            await S.setSecret(next.id, 'passphrase', passVal);
            next.hasPassphrase = true;
            clearPass = false;
          } else if (clearPass) {
            await S.removeSecret(next.id, 'passphrase');
            next.hasPassphrase = false;
            clearPass = false;
          }
        }
        await S.upsertConnection(next);
        modal.close();
        renderConnList();
        updateWelcome();
        C.toast('已保存连接「' + next.name + '」', 'success', 1800);
        if (connectAfter) openConnection(next);
      } catch (e) {
        saving = false;
        btns.forEach((b) => (b.disabled = false));
        showError('保存失败：' + (e.message || e));
      }
    }

    const footer = [];
    if (isEdit) {
      footer.push({
        label: '删除',
        kind: 'danger',
        icon: 'trash',
        close: false,
        onClick: async (m) => {
          const ok = await C.confirmDialog({ title: '删除连接', message: '确定删除连接「' + (conn.name || conn.host) + '」吗？已保存的凭据也会一并移除。', confirmText: '删除连接', danger: true, icon: 'trash' });
          if (!ok) return false;
          await S.deleteConnection(conn.id);
          m.close();
          renderConnList();
          updateWelcome();
          C.toast('已删除连接', 'success');
          return false;
        },
      });
    }
    footer.push({ spacer: true });
    footer.push({ label: '取消', kind: 'ghost', close: false, onClick: (m) => m.close() });
    footer.push({ label: '仅保存', kind: 'subtle', icon: 'check', close: false, onClick: async (m) => { await doSave(false, m); return false; } });
    footer.push({ label: isEdit ? '保存并连接' : '保存并连接', kind: 'primary', icon: 'play', close: false, onClick: async (m) => { await doSave(true, m); return false; } });

    const modal = C.openModal({
      title: isEdit ? '编辑连接' : '新建 SSH 连接',
      subtitle: isEdit ? conn.name || conn.host : '凭据将加密保存在本机，连接配置不含明文密码',
      icon: 'server',
      width: 660,
      boxClass: 'modal-conn',
      dismissable: false,
      body: body,
      footer: footer,
    });
    // 取消按钮 / X 关闭：dismissable false 时 X 不显示，所以取消手动关闭
    // 输入框内 Ctrl+Enter 直接保存并连接
    body.addEventListener('keydown', (e) => {
      if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
        e.preventDefault();
        void doSave(true, modal);
      }
    });
  }

  /* ================= 快速连接解析 ================= */
  function parseQuickConnect(text) {
    let s = String(text || '').trim();
    if (!s) return null;
    let user = '';
    let host = '';
    let port = 22;
    const parts = s.split(/\s+/);
    if (parts[0] === 'ssh') parts.shift();
    const positional = [];
    for (let i = 0; i < parts.length; i++) {
      const p = parts[i];
      if (p === '-p' && parts[i + 1]) {
        port = Number(parts[++i]) || 22;
      } else if (p.length > 2 && p.slice(0, 2) === '-p') {
        port = Number(p.slice(2)) || 22;
      } else if (p === '-l' && parts[i + 1]) {
        user = parts[++i];
      } else if (p === '-i' || p === '-o') {
        i++;
      } else if (p[0] !== '-') {
        positional.push(p);
      }
    }
    s = positional[0] || '';
    if (!s) return null;
    let m = s.match(/^(?:([^@\s]+)@)?(\[[^\]]+\]|[^:\s]+)(?::(\d+))?$/);
    if (!m) m = s.match(/^(?:([^@\s]+)@)?(.+)$/);
    if (!m) return null;
    if (m[1]) user = m[1];
    if (m[2]) host = m[2].replace(/^\[|\]$/g, '');
    if (m[3]) port = Number(m[3]) || 22;
    if (!host) return null;
    return { username: user, host: host, port: port >= 1 && port <= 65535 ? port : 22 };
  }
  function handleQuickConnect() {
    const input = $('#quickInput');
    const parsed = parseQuickConnect(input.value);
    if (!parsed) {
      input.focus();
      C.toast('请输入连接地址，例如 root@10.0.0.8:22 或粘贴 ssh 命令', 'info', 2200);
      return;
    }
    if (parsed.username) {
      const match = state.connections.find((c) => String(c.host || '').toLowerCase() === parsed.host.toLowerCase() && Number(c.port || 22) === parsed.port && String(c.username || '').toLowerCase() === parsed.username.toLowerCase());
      if (match) {
        input.value = '';
        openConnection(match);
        return;
      }
    }
    input.value = '';
    openConnEditor({ quick: parsed });
  }

  /* ================= 欢迎页 ================= */
  function renderWelcomeRecent() {
    const el = $('#wlRecent');
    if (!el) return;
    const recent = state.connections
      .slice()
      .sort((a, b) => (b.lastUsedAt || 0) - (a.lastUsedAt || 0))
      .filter((c) => (c.lastUsedAt || 0) > 0)
      .slice(0, 4);
    if (!recent.length) {
      el.innerHTML = state.connections.length ? '<div class="wl-recent-hint">已保存 ' + state.connections.length + ' 个连接 · 从左侧选择连接开始</div>' : '';
      return;
    }
    let html = '<div class="wl-recent-title">' + icon('history', 13) + '<span>最近连接</span></div><div class="wl-recent-cards">';
    for (const c of recent) {
      const name = c.name || c.username + '@' + c.host;
      html +=
        '<button type="button" class="wl-rc" data-recent-id="' +
        esc(c.id) +
        '" style="--c:' +
        esc(c.color || S.COLORS[0]) +
        '" title="' +
        esc(S.sshCommand(c)) +
        '"><span class="wl-rc-av">' +
        esc(avatarLetter(name)) +
        '</span><span class="wl-rc-tx"><b>' +
        esc(name) +
        '</b><small>' +
        esc((c.username || '') + '@' + c.host) +
        '</small></span></button>';
    }
    html += '</div>';
    el.innerHTML = html;
  }
  function updateWelcome() {
    const noTabs = state.tabs.length === 0;
    const wl = $('#welcome');
    if (wl) wl.hidden = !noTabs;
    if (noTabs) renderWelcomeRecent();
  }

  /* ================= 标签页 / 终端 ================= */
  function createTab(conn) {
    const snapshot = Object.assign({}, conn);
    const tab = {
      id: C.uid('t'),
      connId: conn.id,
      conn: snapshot,
      title: snapshot.name || snapshot.username + '@' + snapshot.host,
      state: 'connecting',
      connecting: false,
      error: '',
      sessionId: '',
      shell: null,
      term: null,
      wrapEl: null,
      termHost: null,
      connectedAt: 0,
      homeDir: '',
      homeReady: null,
      sftp: null,
      bannerDismissed: false,
      fingerprint: '',
      keyPolicyUsed: '',
      closing: false,
      disposed: false,
      _shellGen: 0,
      _closingRuntime: false,
      termTitle: '',
    };
    const wrap = document.createElement('div');
    wrap.className = 'term-wrap';
    wrap.dataset.tabId = tab.id;
    wrap.hidden = true;
    const host = document.createElement('div');
    host.className = 'term-host';
    wrap.appendChild(host);
    $('#termStack').appendChild(wrap);
    tab.wrapEl = wrap;
    tab.termHost = host;
    const prefs = S.terminalPrefs();
    wrap.style.background = window.KiteTermThemes.get(prefs.themeId).background;
    const term = new window.KiteTerminal(host, {
      theme: window.KiteTermThemes.get(prefs.themeId),
      fontSize: prefs.fontSize,
      fontFamily: prefs.fontFamily,
      cursorStyle: prefs.cursorStyle,
      cursorBlink: prefs.cursorBlink,
      copyOnSelect: prefs.copyOnSelect,
      scrollback: prefs.scrollback,
      onData: function (data) {
        handleTermData(tab, data);
      },
      onResize: function (cols, rows) {
        if (tab.shell) {
          try {
            tab.shell.resize(cols, rows);
          } catch (_) {}
        }
      },
      onTitle: function (title) {
        tab.termTitle = title;
      },
      onCopy: function (text) {
        void copyToClipboard(text);
      },
      onPaste: async function () {
        return await readClipboard();
      },
      onContextMenu: function (e) {
        showTermMenu(tab, e);
      },
      onScrollChange: function () {
        if (state.activeTabId === tab.id) updateScrollBottom();
      },
    });
    tab.term = term;
    return tab;
  }

  function renderTabs() {
    const tabsEl = $('#tabs');
    if (!tabsEl) return;
    let html = '';
    for (const tab of state.tabs) {
      const active = tab.id === state.activeTabId;
      html +=
        '<div class="tab st-' +
        tab.state +
        (active ? ' active' : '') +
        '" data-tab-id="' +
        tab.id +
        '" title="' +
        esc(tab.title + ' · ' + (tab.conn.username || '') + '@' + tab.conn.host) +
        '"><span class="tab-dot"></span><span class="tab-name">' +
        esc(tab.title) +
        '</span><button type="button" class="tab-close" data-tab-close="' +
        tab.id +
        '" title="关闭标签页 (Ctrl+Shift+W)">' +
        icon('x', 12) +
        '</button></div>';
    }
    tabsEl.innerHTML = html;
    const wl = $('#welcome');
    if (wl) wl.hidden = state.tabs.length > 0;
  }

  function setTabState(tab, st, error) {
    if (!tab || tab.disposed) return;
    tab.state = st;
    tab.error = error || '';
    renderTabs();
    if (state.activeTabId === tab.id) {
      showConnBanner(tab);
      updateStatusBar();
      updateScrollBottom();
      if (App.sftp) App.sftp.onTabStateChange(tab);
    }
    renderConnList();
    updateWelcome();
  }

  function openConnection(conn, opts) {
    if (!conn) return null;
    if (!window.kite || !window.kite.ssh) {
      C.toast('未检测到 Kite 桥接，请在 Kite 客户端中打开本插件', 'error');
      return null;
    }
    let live = 0;
    for (const t of state.tabs) if (t.sessionId || t.connecting || t.state === 'connected') live++;
    if (live >= MAX_TABS) {
      C.toast('最多同时保持 ' + MAX_TABS + ' 个 SSH 会话，请先关闭部分标签页', 'warn');
      return null;
    }
    const tab = createTab(conn);
    state.tabs.push(tab);
    state.activeTabId = tab.id;
    renderTabs();
    activateTab(tab, { focus: true });
    renderConnList();
    void connectTab(tab, {});
    return tab;
  }

  function activateTab(tab, opts) {
    opts = opts || {};
    if (!tab) return;
    state.activeTabId = tab.id;
    for (const t of state.tabs) {
      const isA = t.id === tab.id;
      if (t.wrapEl) t.wrapEl.hidden = !isA;
      if (t.term) t.term.setActive(isA);
    }
    renderTabs();
    showConnBanner(tab);
    updateStatusBar();
    closeFindBar();
    if (tab.term) {
      tab.term.resize();
      if (opts.focus && !C.modalStack.length) tab.term.focus();
    }
    renderConnList();
    if (App.sftp) App.sftp.onActivate();
    updateWelcome();
    updateScrollBottom();
  }

  function handleTermData(tab, data) {
    if (!tab || tab.disposed) return;
    if (tab.state !== 'connected' || !tab.shell) {
      if (data === '\r' && (tab.state === 'error' || tab.state === 'closed')) void reconnectTab(tab);
      return;
    }
    try {
      tab.shell.write(data);
    } catch (_) {}
  }

  async function cleanupRuntime(tab) {
    if (!tab) return;
    const oldShell = tab.shell;
    const oldSid = tab.sessionId;
    tab.shell = null;
    tab.sessionId = '';
    if (oldShell) {
      try {
        await oldShell.close();
      } catch (_) {}
    }
    if (oldSid) {
      try {
        await window.kite.ssh.close(oldSid);
      } catch (_) {}
    }
  }

  async function connectTab(tab, opts) {
    opts = opts || {};
    if (!tab || tab.disposed || tab.connecting) return;
    if (!window.kite || !window.kite.ssh) {
      setTabState(tab, 'error', 'Kite SSH 运行时不可用');
      return;
    }
    tab.connecting = true;
    tab.bannerDismissed = false;
    tab.state = 'connecting';
    tab.error = '';
    renderTabs();
    if (state.activeTabId === tab.id) {
      showConnBanner(tab);
      updateStatusBar();
      if (App.sftp) App.sftp.onTabStateChange(tab);
    }
    renderConnList();
    updateWelcome();

    const liveConn = S.getConn(tab.connId) || tab.conn;
    let cfg;
    try {
      cfg = S.buildConnectConfig(liveConn, opts);
    } catch (e) {
      tab.connecting = false;
      setTabState(tab, 'error', e.message || String(e));
      return;
    }
    let r;
    try {
      r = await window.kite.ssh.connect(cfg);
    } catch (e) {
      tab.connecting = false;
      if (tab.disposed) return;
      if (e && (e.code === 'host_key_unknown' || (e.data && e.data.code === 'host_key_unknown'))) {
        setTabState(tab, 'error', '等待确认主机密钥指纹…');
        showHostKeyDialog(tab, e, cfg);
        return;
      }
      setTabState(tab, 'error', S.humanizeSSHError(e));
      return;
    }
    if (tab.disposed) {
      try {
        await window.kite.ssh.close(r.sessionId);
      } catch (_) {}
      return;
    }
    tab.sessionId = r.sessionId;
    tab.fingerprint = r.fingerprint || '';
    tab.keyPolicyUsed = cfg.hostKeyPolicy;
    tab.homeDir = '/';
    tab.homeReady = window.kite.ssh
      .exec(r.sessionId, 'pwd', { timeoutMs: 5000 })
      .then((res) => {
        const p = ((res && res.stdout) || '').trim().split(/\r?\n/).pop();
        if (p && p[0] === '/') {
          tab.homeDir = p;
          const s = tab.sftp;
          if (s) {
            if (!s.home || s.home === '/') s.home = p;
            if (!s.loaded && (!s.path || s.path === '/')) s.path = p;
          }
        }
        return tab.homeDir;
      })
      .catch(() => tab.homeDir);

    const gen = (tab._shellGen = (tab._shellGen || 0) + 1);
    try {
      const term = tab.term;
      if (!term) throw new Error('终端未初始化');
      term.reset();
      term.resize();
      const cols = term.cols || 120;
      const rows = term.rows || 32;
      const shell = await window.kite.ssh.openShell(r.sessionId, {
        cols: cols,
        rows: rows,
        term: 'xterm-256color',
        onData: function (text) {
          if (tab.term && !tab.disposed) tab.term.write(text);
        },
        onClose: function (info) {
          handleShellClose(tab, info, gen);
        },
      });
      if (tab.disposed) {
        try {
          await shell.close();
        } catch (_) {}
        try {
          await window.kite.ssh.close(r.sessionId);
        } catch (_) {}
        return;
      }
      tab.shell = shell;
      tab.connecting = false;
      tab.state = 'connected';
      tab.error = '';
      tab.connectedAt = Date.now();
      renderTabs();
      if (state.activeTabId === tab.id) {
        showConnBanner(tab);
        updateStatusBar();
        tab.term.setActive(true);
        tab.term.resize();
        tab.term.focus();
        updateScrollBottom();
      }
      renderConnList();
      if (App.sftp) App.sftp.onTabConnected(tab);
      const live = S.getConn(tab.connId);
      if (live) {
        live.lastUsedAt = Date.now();
        scheduleSaveConnections();
      }
      updateWelcome();
      if (liveConn.startupCommand && liveConn.startupCommand.trim()) {
        const cmd = liveConn.startupCommand.trim();
        setTimeout(function () {
          if (tab.state === 'connected' && tab.shell && !tab.disposed) {
            try {
              tab.shell.write(cmd + '\r');
            } catch (_) {}
          }
        }, 500);
      }
    } catch (e) {
      tab.connecting = false;
      if (tab.disposed) return;
      tab._shellGen = (tab._shellGen || 0) + 1;
      await cleanupRuntime(tab);
      if (tab.disposed) return;
      setTabState(tab, 'error', S.humanizeSSHError(e));
    }
  }

  function handleShellClose(tab, info, gen) {
    if (!tab || tab.disposed || tab.closing) return;
    if (gen !== undefined && gen !== tab._shellGen) return;
    tab.shell = null;
    const sid = tab.sessionId;
    tab.sessionId = '';
    if (sid) {
      try {
        window.kite.ssh.close(sid);
      } catch (_) {}
    }
    if (App.transfers) App.transfers.cancelForTab(tab.id, true);
    let msg = '远程 Shell 已退出';
    if (info) {
      if (info.reason) msg = '会话已关闭：' + info.reason;
      else if (typeof info.exitCode === 'number' && info.exitCode !== 0) msg = '远程 Shell 已退出（退出码 ' + info.exitCode + '）';
      else msg = '远程 Shell 已退出（退出码 0）';
    }
    tab.connecting = false;
    tab.connectedAt = 0;
    setTabState(tab, 'closed', msg);
    if (state.activeTabId === tab.id) C.toast('连接已断开：' + tab.title, 'warn', 2400);
    if (App.sftp) App.sftp.onTabStateChange(tab);
  }

  async function reconnectTab(tab) {
    if (!tab || tab.disposed || tab.connecting) return;
    tab._shellGen = (tab._shellGen || 0) + 1;
    await cleanupRuntime(tab);
    if (tab.disposed) return;
    if (App.transfers) App.transfers.cancelForTab(tab.id, true);
    if (tab.term) {
      try {
        tab.term.reset();
      } catch (_) {}
    }
    tab.homeDir = '';
    tab.homeReady = null;
    tab.connectedAt = 0;
    tab.bannerDismissed = false;
    tab.sftp = null;
    if (state.activeTabId === tab.id && App.sftp) App.sftp.onTabStateChange(tab);
    await connectTab(tab, {});
  }

  async function disconnectTab(tab) {
    if (!tab || tab.disposed) return;
    tab._shellGen = (tab._shellGen || 0) + 1;
    tab.connecting = false;
    await cleanupRuntime(tab);
    if (tab.disposed) return;
    if (App.transfers) App.transfers.cancelForTab(tab.id, true);
    tab.connectedAt = 0;
    setTabState(tab, 'closed', '已断开连接');
    if (App.sftp) App.sftp.onTabStateChange(tab);
  }

  function openTabMenu(tab, x, y) {
    if (!tab) return;
    const idx = state.tabs.indexOf(tab);
    if (idx < 0) return;
    const left = state.tabs.slice(0, idx);
    const right = state.tabs.slice(idx + 1);
    const all = state.tabs.slice();
    C.showMenu(x, y, [
      { label: '复制 Session', icon: 'copy', onClick: () => duplicateSession(tab) },
      { separator: true },
      { label: '关闭左侧所有 Session', icon: 'chevronLeft', disabled: left.length === 0, onClick: () => void closeTabs(left) },
      { label: '关闭右侧所有 Session', icon: 'chevronRight', disabled: right.length === 0, onClick: () => void closeTabs(right) },
      { separator: true },
      { label: '关闭所有 Session', icon: 'x', danger: true, disabled: all.length === 0, onClick: () => void closeTabs(all) },
    ]);
  }

  function duplicateSession(tab) {
    if (!tab) return;
    const live = S.getConn(tab.connId);
    const src = live || tab.conn;
    if (!src) return;
    const nt = openConnection(src);
    if (nt) C.toast('已复制 Session：' + tab.title, 'success', 1500);
  }

  async function closeTabs(list) {
    const targets = (list || []).filter((t) => t && !t.closing);
    for (const t of targets) {
      if (!t || t.closing) continue;
      await closeTab(t);
    }
  }

  async function closeTab(tab) {
    if (!tab || tab.closing) return;
    const running = App.transfers ? App.transfers.activeCountForTab(tab.id) : 0;
    if (running > 0 && state.settings.confirmCloseTransfer !== false) {
      const ok = await C.confirmDialog({
        title: '关闭标签页',
        message: '「' + tab.title + '」还有 ' + running + ' 个传输任务正在进行，关闭标签页会取消这些任务。',
        confirmText: '仍要关闭',
        danger: true,
        icon: 'transfer',
      });
      if (!ok) return;
    }
    tab.closing = true;
    tab.disposed = true;
    tab._shellGen = (tab._shellGen || 0) + 1;
    if (App.transfers) App.transfers.cancelForTab(tab.id, true);
    await cleanupRuntime(tab);
    if (tab.term) {
      try {
        tab.term.dispose();
      } catch (_) {}
      tab.term = null;
    }
    if (tab.wrapEl) {
      try {
        tab.wrapEl.remove();
      } catch (_) {}
    }
    const idx = state.tabs.indexOf(tab);
    if (idx >= 0) state.tabs.splice(idx, 1);
    if (state.activeTabId === tab.id) {
      state.activeTabId = null;
      const next = state.tabs[Math.min(idx, state.tabs.length - 1)] || null;
      if (next) {
        activateTab(next, { focus: true });
      } else {
        renderTabs();
        updateWelcome();
        updateStatusBar();
        showConnBanner(null);
        updateScrollBottom();
        closeFindBar();
        if (App.sftp) App.sftp.onActivate();
      }
    } else {
      renderTabs();
    }
    renderConnList();
    updateWelcome();
    updateStatusBar();
  }

  function cycleTab(dir) {
    const n = state.tabs.length;
    if (n < 2) return;
    const idx = state.tabs.findIndex((t) => t.id === state.activeTabId);
    const next = state.tabs[(idx + (dir < 0 ? -1 : 1) + n) % n];
    if (next) activateTab(next, { focus: true });
  }

  /* ================= 横幅 / 状态栏 ================= */
  function showConnBanner(tab) {
    const el = $('#connBanner');
    if (!el) return;
    if (!tab) {
      el.hidden = true;
      return;
    }
    if (tab.state === 'connecting') {
      el.hidden = false;
      el.className = 'conn-banner is-connecting';
      $('#connBannerIcon').innerHTML = '<span class="cb-spin"></span>';
      $('#connBannerTitle').textContent = '正在连接 ' + (tab.conn.username || '') + '@' + tab.conn.host + '…';
      $('#connBannerMsg').textContent = '协商加密通道并验证主机身份';
      $('#connBannerRetry').hidden = true;
      $('#connBannerClose').hidden = true;
      return;
    }
    if ((tab.state === 'error' || tab.state === 'closed') && !tab.bannerDismissed) {
      el.hidden = false;
      el.className = 'conn-banner is-' + tab.state;
      $('#connBannerIcon').innerHTML = icon(tab.state === 'error' ? 'warning' : 'plug', 18);
      $('#connBannerTitle').textContent = tab.state === 'error' ? '连接失败' : '连接已断开';
      $('#connBannerMsg').textContent = tab.error || '';
      $('#connBannerRetry').hidden = false;
      $('#connBannerClose').hidden = false;
      return;
    }
    el.hidden = true;
  }

  function updateScrollBottom() {
    const btn = $('#scrollBottomBtn');
    if (!btn) return;
    const tab = App.getActiveTab();
    const show = !!(tab && tab.term && tab.term.scrollOffset > 0);
    btn.hidden = !show;
  }

  function updateStatusBar() {
    const left = $('#sbLeft');
    const mid = $('#sbMid');
    const dims = $('#sbDims');
    const fontEl = $('#sbFont');
    if (!left || !mid) return;
    const tab = App.getActiveTab();
    if (fontEl) fontEl.textContent = state.settings.fontSize + 'px';
    if (!tab) {
      left.innerHTML =
        '<span class="sb-dot idle"></span><span class="sb-name">就绪</span><span class="sb-sep"></span><span class="sb-sub">' +
        (state.connections.length ? '已保存 ' + state.connections.length + ' 个连接' : '还没有连接') +
        '</span>';
      mid.textContent = '';
      if (dims) dims.textContent = '—';
      return;
    }
    const conn = S.getConn(tab.connId) || tab.conn;
    const host = (conn.username || '') + '@' + conn.host + (conn.port && Number(conn.port) !== 22 ? ':' + conn.port : '');
    let stText = '';
    if (tab.state === 'connected') stText = '已连接 · ' + C.fmtDuration(Date.now() - (tab.connectedAt || Date.now()));
    else if (tab.state === 'connecting') stText = '连接中…';
    else if (tab.state === 'error') stText = '连接失败';
    else stText = '已断开';
    const jump = conn.jumpId ? S.getConn(conn.jumpId) : null;
    const policy = tab.keyPolicyUsed || conn.hostKeyPolicy || state.settings.defaultKeyPolicy;
    const polMap = { ask: '首次询问指纹', 'accept-new': '自动信任新主机', strict: '严格 known_hosts', insecure: '跳过主机校验' };
    left.innerHTML =
      '<span class="sb-dot ' +
      tab.state +
      '"></span><span class="sb-name">' +
      esc(tab.title) +
      '</span><span class="sb-sep"></span><span class="sb-sub">' +
      esc(host) +
      '</span>' +
      (jump ? '<span class="sb-chip" title="经跳板机连接">' + icon('plug', 11) + esc(jump.name || jump.host) + '</span>' : '') +
      (tab.state === 'connected'
        ? '<span class="sb-chip subtle" title="主机密钥策略">' + icon('shield', 11) + esc(polMap[policy] || policy) + '</span>'
        : '');
    mid.textContent = stText;
    if (dims) dims.textContent = tab.term ? tab.term.cols + ' × ' + tab.term.rows : '—';
  }

  function updateClock() {
    const tab = App.getActiveTab();
    if (tab && tab.state === 'connected') updateStatusBar();
  }

  /* ================= 终端内查找 ================= */
  let findCase = false;
  let findTimer = 0;
  function updateFindCount(count, index) {
    const el = $('#termFindCount');
    if (el) el.textContent = count > 0 ? index + 1 + '/' + count : '0/0';
    const n = $('#termFindNext');
    const p = $('#termFindPrev');
    if (n) n.disabled = !count;
    if (p) p.disabled = !count;
  }
  function runFind() {
    const tab = App.getActiveTab();
    if (!tab || !tab.term) return;
    const q = $('#termFindInput').value;
    const res = tab.term.search(q, { caseSensitive: findCase });
    updateFindCount(res.count, res.index);
  }
  function openFind() {
    const tab = App.getActiveTab();
    if (!tab || !tab.term) {
      C.toast('请先打开一个终端标签页', 'info', 1600);
      return;
    }
    const bar = $('#termFind');
    const input = $('#termFindInput');
    bar.hidden = false;
    input.focus();
    try {
      input.select();
    } catch (_) {}
    if (input.value) runFind();
    else updateFindCount(0, -1);
  }
  function closeFind(focusTerm) {
    const bar = $('#termFind');
    if (!bar) return;
    const was = !bar.hidden;
    bar.hidden = true;
    const tab = App.getActiveTab();
    if (tab && tab.term) {
      try {
        tab.term.searchClear();
      } catch (_) {}
      if ((was || focusTerm) && !C.modalStack.length) tab.term.focus();
    }
  }
  function closeFindBar() {
    const bar = $('#termFind');
    if (!bar) return;
    if (!bar.hidden) {
      bar.hidden = true;
      const tab = App.getActiveTab();
      if (tab && tab.term) {
        try {
          tab.term.searchClear();
        } catch (_) {}
      }
    }
    updateFindCount(0, -1);
  }
  function findStep(dir) {
    const tab = App.getActiveTab();
    if (!tab || !tab.term) return;
    const res = tab.term.searchNext(dir);
    updateFindCount(res.count, res.index);
  }

  /* ================= 终端右键菜单 ================= */
  function showTermMenu(tab, e) {
    const term = tab.term;
    if (!term) return;
    const hasSel = term.hasSelection();
    C.showMenu(e.clientX, e.clientY, [
      {
        label: '复制',
        icon: 'copy',
        shortcut: 'Ctrl+Shift+C',
        disabled: !hasSel,
        onClick: () => {
          const t = term.getSelectionText();
          if (t) void copyToClipboard(t);
          term.focus();
        },
      },
      {
        label: '粘贴',
        icon: 'clipboard',
        shortcut: 'Ctrl+Shift+V',
        onClick: async () => {
          const t = await readClipboard();
          if (t) term.paste(t);
          term.focus();
        },
      },
      {
        label: '全选',
        icon: 'check',
        shortcut: 'Ctrl+Shift+A',
        onClick: () => {
          term.selectAll();
          term.focus();
        },
      },
      { separator: true },
      { label: '查找…', icon: 'search', shortcut: 'Ctrl+Shift+F', onClick: () => openFind() },
      { label: '清屏（本地）', icon: 'trash', onClick: () => { term.clear(); term.focus(); } },
      { separator: true },
      { label: '重新连接', icon: 'refresh', disabled: tab.state === 'connecting', onClick: () => void reconnectTab(tab) },
      { label: '断开连接', icon: 'plug', disabled: tab.state !== 'connected', onClick: () => void disconnectTab(tab) },
      { label: '关闭标签页', icon: 'x', shortcut: 'Ctrl+Shift+W', onClick: () => void closeTab(tab) },
    ]);
  }

  /* ================= 主机密钥确认 ================= */
  function showHostKeyDialog(tab, err, cfg) {
    const fp = err.fingerprint || (err.data && err.data.fingerprint) || '';
    const mismatch = !!(err.mismatch || (err.data && err.data.mismatch));
    let confirmed = false;
    const hostLabel = (cfg.username || '') + '@' + cfg.host + ':' + cfg.port;
    const body = document.createElement('div');
    body.className = 'hk-body';
    body.innerHTML =
      '<div class="hk-warn' +
      (mismatch ? ' danger' : '') +
      '"><span class="hk-warn-ic">' +
      icon(mismatch ? 'warning' : 'shield', 20) +
      '</span><p>' +
      (mismatch
        ? '主机密钥与 known_hosts 中记录的不一致！这可能意味着服务器重装系统，也可能是中间人攻击。请务必核对服务器指纹后再决定是否继续。'
        : '这是首次连接到该主机。请向服务器管理员核对以下指纹，确认无误后信任该主机。') +
      '</p></div>' +
      '<div class="hk-host"><span>' +
      icon('server', 15) +
      '</span><b>' +
      esc(hostLabel) +
      '</b></div>' +
      '<div class="hk-fp-label">' +
      (mismatch ? '当前主机指纹' : '主机密钥指纹（SHA-256）') +
      '</div>' +
      '<div class="hk-fp"><code id="hkFpText">' +
      esc(fp || '（未提供指纹）') +
      '</code><button type="button" class="btn subtle sm" id="hkCopy">' +
      icon('copy', 13) +
      '<span>复制</span></button></div>' +
      '<p class="hk-hint">' +
      (mismatch
        ? '若确认这是预期内的服务器变更，可选择「跳过校验并连接」（仅本次生效）；长期方案是核对并更新 known_hosts。'
        : '信任后指纹会写入本机 known_hosts（保存在 Kite 配置目录），下次连接同一主机不再询问。') +
      '</p>';
    const modal = C.openModal({
      title: mismatch ? '主机密钥已变更' : '确认主机密钥指纹',
      subtitle: (tab.conn.name || tab.title) + ' · 主机身份校验',
      icon: mismatch ? 'warning' : 'lock',
      width: 580,
      boxClass: 'modal-hostkey',
      body: body,
      footer: [
        { label: '取消连接', kind: 'ghost', close: false, onClick: (m) => { m.close(); } },
        {
          label: mismatch ? '跳过校验并连接' : '信任并连接',
          kind: 'primary',
          icon: 'check',
          close: false,
          onClick: (m) => {
            confirmed = true;
            m.close();
            if (mismatch) void connectTab(tab, { insecureOnce: true });
            else void connectTab(tab, { trustFingerprint: fp });
          },
        },
      ],
      onClose: () => {
        if (!confirmed && !tab.disposed) {
          setTabState(tab, 'error', mismatch ? '已取消连接（主机密钥与记录不一致）' : '已取消连接（未确认主机密钥指纹）');
        }
      },
    });
    const cp = body.querySelector('#hkCopy');
    if (cp) cp.addEventListener('click', () => { if (fp) void copyToClipboard(fp); });
    void modal;
  }

  /* ================= 设置弹窗 ================= */
  function openSettings(initialTab) {
    const themes = window.KiteTermThemes.list;
    const s = state.settings;
    const groups = Array.from(new Set(state.connections.map((c) => String(c.group || '').trim()).filter(Boolean)));
    const exportJson = JSON.stringify(
      {
        app: 'kite-ssh',
        version: 1,
        exportedAt: new Date().toISOString(),
        connections: state.connections.map((c) => ({
          id: c.id,
          name: c.name,
          group: c.group,
          host: c.host,
          port: c.port,
          username: c.username,
          authType: c.authType,
          hostKeyPolicy: c.hostKeyPolicy,
          jumpId: c.jumpId,
          startupCommand: c.startupCommand,
          note: c.note,
          color: c.color,
          createdAt: c.createdAt,
          lastUsedAt: c.lastUsedAt,
        })),
      },
      null,
      2
    );
    const wrap = document.createElement('div');
    wrap.className = 'settings-wrap';
    wrap.innerHTML =
      '<nav class="settings-nav">' +
      '<button type="button" class="set-nav-btn active" data-stab="terminal">' + icon('terminal', 15) + '<span>终端外观</span></button>' +
      '<button type="button" class="set-nav-btn" data-stab="data">' + icon('history', 15) + '<span>数据与备份</span></button>' +
      '<button type="button" class="set-nav-btn" data-stab="about">' + icon('info', 15) + '<span>关于</span></button>' +
      '</nav>' +
      '<div class="settings-content">' +
      '<section data-spane="terminal">' +
      '<div class="set-section"><div class="set-sec-head"><h3>界面外观</h3><span>切换工作区的暗色 / 亮色配色，不影响终端主题</span></div><div class="seg" id="setUiTheme">' +
      '<button type="button" class="seg-btn" data-ui-theme="dark">暗色</button>' +
      '<button type="button" class="seg-btn" data-ui-theme="light">亮色</button>' +
      '</div></div>' +
      '<div class="set-section"><div class="set-sec-head"><h3>终端主题</h3><span>点击即时应用到所有已打开终端</span></div><div class="theme-grid" id="setThemes">' +
      themes
        .map(
          (t) =>
            '<button type="button" class="theme-card' +
            (t.id === s.themeId ? ' active' : '') +
            '" data-theme="' +
            t.id +
            '"><span class="tc-prev" style="background:' +
            t.background +
            ';color:' +
            t.foreground +
            '"><span class="tc-line"><i style="background:' +
            t.palette[1] +
            '"></i><i style="background:' +
            t.palette[2] +
            '"></i><i style="background:' +
            t.palette[3] +
            '"></i><i style="background:' +
            t.palette[4] +
            '"></i><i style="background:' +
            t.palette[5] +
            '"></i><i style="background:' +
            t.palette[6] +
            '"></i></span><span class="tc-prompt" style="color:' +
            t.palette[2] +
            '">~ $</span><span class="tc-cursor" style="background:' +
            t.cursor +
            '"></span></span><span class="tc-name">' +
            esc(t.name) +
            (t.dark ? '' : ' · 浅色') +
            '</span></button>'
        )
        .join('') +
      '</div></div>' +
      '<div class="set-section"><div class="set-sec-head"><h3>字体与光标</h3><span>仅影响终端显示</span></div>' +
      '<div class="set-grid">' +
      '<div class="form-field"><label class="field-label" for="setFontFamily">字体</label><select class="input select" id="setFontFamily">' +
      Object.keys(S.FONTS)
        .map((k) => '<option value="' + k + '"' + (s.fontFamilyId === k ? ' selected' : '') + '>' + esc(S.FONTS[k].label) + '</option>')
        .join('') +
      '</select></div>' +
      '<div class="form-field"><label class="field-label" for="setFontSize">字号 <b id="setFontSizeVal">' +
      s.fontSize +
      'px</b></label><input type="range" id="setFontSize" min="10" max="24" step="1" value="' +
      s.fontSize +
      '" /></div>' +
      '<div class="form-field"><label class="field-label">光标样式</label><div class="seg" id="setCursorStyle">' +
      [['block', '方块'], ['bar', '竖线'], ['underline', '下划线']]
        .map((x) => '<button type="button" class="seg-btn' + (s.cursorStyle === x[0] ? ' active' : '') + '" data-cursor="' + x[0] + '">' + x[1] + '</button>')
        .join('') +
      '</div></div>' +
      '<div class="form-field"><label class="field-label" for="setScrollback">回滚缓冲区</label><select class="input select" id="setScrollback">' +
      [1000, 3000, 5000, 10000].map((n) => '<option value="' + n + '"' + (Number(s.scrollback) === n ? ' selected' : '') + '>' + n.toLocaleString() + ' 行</option>').join('') +
      '</select></div>' +
      '</div>' +
      '<div class="set-switches">' +
      '<label class="switch-row"><span><b>光标闪烁</b><small>终端聚焦时闪烁提示光标位置</small></span><input type="checkbox" class="switch" id="setCursorBlink"' + (s.cursorBlink ? ' checked' : '') + ' /></label>' +
      '<label class="switch-row"><span><b>选中即复制</b><small>鼠标松开选中文本后自动复制到剪贴板</small></span><input type="checkbox" class="switch" id="setCopyOnSelect"' + (s.copyOnSelect ? ' checked' : '') + ' /></label>' +
      '<label class="switch-row"><span><b>关闭标签页前确认传输</b><small>还有上传 / 下载任务时先弹出确认</small></span><input type="checkbox" class="switch" id="setConfirmClose"' + (s.confirmCloseTransfer !== false ? ' checked' : '') + ' /></label>' +
      '</div></div>' +
      '<div class="set-section"><div class="set-sec-head"><h3>新连接默认值</h3><span>可被单个连接覆盖</span></div>' +
      '<div class="set-grid"><div class="form-field"><label class="field-label" for="setDefaultPolicy">默认主机密钥策略</label><select class="input select" id="setDefaultPolicy">' +
      S.KEY_POLICIES.map((p) => '<option value="' + p.value + '"' + (s.defaultKeyPolicy === p.value ? ' selected' : '') + '>' + esc(p.label) + '</option>').join('') +
      '</select><p class="field-hint" id="setPolicyHint">' +
      esc(policyHint(s.defaultKeyPolicy)) +
      '</p></div></div></div>' +
      '</section>' +
      '<section data-spane="data" hidden>' +
      '<div class="set-section"><div class="set-sec-head"><h3>连接库概览</h3></div><div class="stat-row">' +
      '<div class="stat"><b>' + state.connections.length + '</b><span>已保存连接</span></div>' +
      '<div class="stat"><b>' + groups.length + '</b><span>连接分组</span></div>' +
      '<div class="stat"><b>' + state.connections.filter((c) => c.authType === 'key').length + '</b><span>私钥认证</span></div>' +
      '<div class="stat"><b>' + state.connections.filter((c) => c.jumpId).length + '</b><span>使用跳板机</span></div>' +
      '</div></div>' +
      '<div class="set-section"><div class="set-sec-head"><h3>备份与迁移</h3><span>导出不包含密码、私钥与口令；凭据仅保存在 Kite 加密凭据库</span></div>' +
      '<div class="set-block"><div class="sb-head"><b>导出连接配置</b><div class="sb-actions"><button type="button" class="btn subtle sm" id="setExportCopy">' + icon('copy', 13) + '<span>复制 JSON</span></button><button type="button" class="btn subtle sm" id="setExportSave">' + icon('download', 13) + '<span>保存到文件…</span></button></div></div>' +
      '<textarea class="input mono json-area" id="setExportText" readonly spellcheck="false"></textarea></div>' +
      '<div class="set-block"><div class="sb-head"><b>导入连接配置</b><div class="sb-actions"><button type="button" class="btn subtle sm" id="setImportFile">' + icon('folderOpen', 13) + '<span>从文件读取…</span></button><button type="button" class="btn primary sm" id="setImportBtn">' + icon('check', 13) + '<span>导入</span></button></div></div>' +
      '<textarea class="input mono json-area" id="setImportText" placeholder="粘贴导出的 JSON（{ &quot;connections&quot;: [...] } 或连接数组）" spellcheck="false"></textarea>' +
      '<p class="field-hint">导入不会覆盖已有连接：id 冲突时自动分配新 id，跳板机引用会同步重映射；导入后请重新填写密码或私钥。</p></div>' +
      '</div>' +
      '<div class="set-section"><div class="set-sec-head"><h3>重置</h3></div><div class="set-reset-row"><span>恢复终端外观默认值（主题、字体、字号、光标、滚动缓冲），不影响连接库与凭据。</span><button type="button" class="btn subtle sm" id="setResetPrefs">' + icon('refresh', 13) + '<span>恢复外观默认</span></button></div></div>' +
      '</section>' +
      '<section data-spane="about" hidden>' +
      '<div class="about-head"><img src="icon.svg" width="52" height="52" alt="" /><div><b>Kite SSH Manager <span class="ver">v0.1.1</span></b><p>生产级 SSH 连接管理器插件：纯静态前端 + Kite Runtime 能力，无需改动客户端代码。</p></div></div>' +
      '<div class="about-grid"><div><h4>使用的权限</h4><ul class="about-list">' +
      '<li><b>ssh</b><span>SSH 会话、命令执行、交互终端、SFTP 与端口转发</span></li>' +
      '<li><b>storage</b><span>保存连接配置、偏好设置与启动器命令待办</span></li>' +
      '<li><b>secrets</b><span>加密保管密码、私钥与口令</span></li>' +
      '<li><b>filesystem</b><span>通过系统对话框授权目录，实现本地上传与下载</span></li>' +
      '<li><b>commands</b><span>注册启动器 &gt;ssh: 命令</span></li>' +
      '<li><b>clipboard</b><span>终端复制 / 粘贴与指纹复制</span></li></ul></div>' +
      '<div><h4>快捷键</h4><ul class="about-list shortcuts">' +
      '<li><span><kbd>Ctrl</kbd><kbd>Shift</kbd><kbd>T</kbd></span><span>新建连接</span></li>' +
      '<li><span><kbd>Ctrl</kbd><kbd>Shift</kbd><kbd>W</kbd></span><span>关闭当前标签页</span></li>' +
      '<li><span><kbd>Ctrl</kbd><kbd>Tab</kbd></span><span>切换标签页</span></li>' +
      '<li><span><kbd>Ctrl</kbd><kbd>Shift</kbd><kbd>K</kbd></span><span>聚焦快速连接</span></li>' +
      '<li><span><kbd>Ctrl</kbd><kbd>Shift</kbd><kbd>E</kbd></span><span>切换 SFTP 面板</span></li>' +
      '<li><span><kbd>Ctrl</kbd><kbd>Shift</kbd><kbd>F</kbd></span><span>在终端中查找</span></li>' +
      '<li><span><kbd>Ctrl</kbd><kbd>Shift</kbd><kbd>C</kbd> / <kbd>V</kbd></span><span>复制 / 粘贴</span></li>' +
      '<li><span><kbd>Ctrl</kbd><kbd>Shift</kbd><kbd>+</kbd> / <kbd>-</kbd></span><span>放大 / 缩小字号</span></li>' +
      '</ul></div></div>' +
      '<p class="about-foot">连接配置保存在本机插件存储；密码、私钥与口令通过 Kite 加密凭据库加密保存，保存后连接配置中只保留凭据引用，由 SSH 运行时在连接时解析。</p>' +
      '</section>' +
      '</div>';

    const q = (sel) => wrap.querySelector(sel);
    const themesEl = q('#setThemes');
    q('#setExportText').value = exportJson;

    // 页签切换
    wrap.querySelectorAll('.settings-nav [data-stab]').forEach((b) => {
      b.addEventListener('click', () => {
        wrap.querySelectorAll('.settings-nav [data-stab]').forEach((x) => x.classList.toggle('active', x === b));
        wrap.querySelectorAll('[data-spane]').forEach((p) => {
          p.hidden = p.dataset.spane !== b.dataset.stab;
        });
      });
    });
    if (initialTab === 'data' || initialTab === 'about' || initialTab === 'terminal') {
      const b = wrap.querySelector('.settings-nav [data-stab="' + initialTab + '"]');
      if (b) b.click();
    }

    function touch() {
      applyUiTheme();
      applyTerminalPrefs();
      scheduleSaveSettings();
    }
    function syncPrefsControls() {
      const cur = state.settings;
      wrap.querySelectorAll('#setUiTheme [data-ui-theme]').forEach((b) => b.classList.toggle('active', b.dataset.uiTheme === (cur.uiTheme === 'light' ? 'light' : 'dark')));
      themesEl.querySelectorAll('.theme-card').forEach((c) => c.classList.toggle('active', c.dataset.theme === cur.themeId));
      const ff = q('#setFontFamily');
      if (ff) ff.value = cur.fontFamilyId;
      const fs = q('#setFontSize');
      if (fs) fs.value = cur.fontSize;
      const fsv = q('#setFontSizeVal');
      if (fsv) fsv.textContent = cur.fontSize + 'px';
      wrap.querySelectorAll('#setCursorStyle [data-cursor]').forEach((b) => b.classList.toggle('active', b.dataset.cursor === cur.cursorStyle));
      const sb = q('#setScrollback');
      if (sb) sb.value = String(cur.scrollback);
      const cb = q('#setCursorBlink');
      if (cb) cb.checked = !!cur.cursorBlink;
      const cs = q('#setCopyOnSelect');
      if (cs) cs.checked = !!cur.copyOnSelect;
      const cc = q('#setConfirmClose');
      if (cc) cc.checked = cur.confirmCloseTransfer !== false;
      const dp = q('#setDefaultPolicy');
      if (dp) dp.value = cur.defaultKeyPolicy;
      const ph = q('#setPolicyHint');
      if (ph) ph.textContent = policyHint(cur.defaultKeyPolicy);
    }

    wrap.querySelectorAll('#setUiTheme [data-ui-theme]').forEach((b) => {
      b.addEventListener('click', () => {
        state.settings.uiTheme = b.dataset.uiTheme === 'light' ? 'light' : 'dark';
        wrap.querySelectorAll('#setUiTheme [data-ui-theme]').forEach((x) => x.classList.toggle('active', x === b));
        touch();
      });
    });
    themesEl.addEventListener('click', (e) => {
      const card = e.target.closest('[data-theme]');
      if (!card) return;
      state.settings.themeId = card.dataset.theme;
      themesEl.querySelectorAll('.theme-card').forEach((c) => c.classList.toggle('active', c === card));
      touch();
    });
    q('#setFontFamily').addEventListener('change', (e) => {
      state.settings.fontFamilyId = e.target.value;
      touch();
    });
    q('#setFontSize').addEventListener('input', (e) => {
      state.settings.fontSize = Number(e.target.value) || 14;
      q('#setFontSizeVal').textContent = state.settings.fontSize + 'px';
      touch();
    });
    wrap.querySelectorAll('#setCursorStyle [data-cursor]').forEach((b) => {
      b.addEventListener('click', () => {
        state.settings.cursorStyle = b.dataset.cursor;
        wrap.querySelectorAll('#setCursorStyle [data-cursor]').forEach((x) => x.classList.toggle('active', x === b));
        touch();
      });
    });
    q('#setScrollback').addEventListener('change', (e) => {
      state.settings.scrollback = Number(e.target.value) || 3000;
      touch();
    });
    q('#setCursorBlink').addEventListener('change', (e) => {
      state.settings.cursorBlink = e.target.checked;
      touch();
    });
    q('#setCopyOnSelect').addEventListener('change', (e) => {
      state.settings.copyOnSelect = e.target.checked;
      touch();
    });
    q('#setConfirmClose').addEventListener('change', (e) => {
      state.settings.confirmCloseTransfer = e.target.checked;
      touch();
    });
    q('#setDefaultPolicy').addEventListener('change', (e) => {
      state.settings.defaultKeyPolicy = e.target.value;
      q('#setPolicyHint').textContent = policyHint(state.settings.defaultKeyPolicy);
      scheduleSaveSettings();
    });
    q('#setResetPrefs').addEventListener('click', () => {
      const d = S.DEFAULT_SETTINGS;
      state.settings.uiTheme = d.uiTheme;
      state.settings.themeId = d.themeId;
      state.settings.fontFamilyId = d.fontFamilyId;
      state.settings.fontSize = d.fontSize;
      state.settings.cursorStyle = d.cursorStyle;
      state.settings.cursorBlink = d.cursorBlink;
      state.settings.copyOnSelect = d.copyOnSelect;
      state.settings.scrollback = d.scrollback;
      state.settings.confirmCloseTransfer = d.confirmCloseTransfer;
      syncPrefsControls();
      touch();
      C.toast('已恢复终端外观默认值', 'success', 1600);
    });

    // 导出
    q('#setExportCopy').addEventListener('click', () => void copyToClipboard(exportJson));
    q('#setExportSave').addEventListener('click', async () => {
      if (!S.TOKEN) {
        C.toast('文件系统能力不可用', 'error');
        return;
      }
      try {
        const grants = await S.fsApi.pick({ mode: 'save', access: 'write', title: '保存连接备份', defaultPath: 'kite-ssh-connections.json' });
        if (!grants || !grants.length) return;
        const g = grants[0];
        const rel = baseNameAny(g.path);
        await S.fsApi.writeText(g.grantId, rel, exportJson);
        C.toast('已保存备份：' + (g.path || rel), 'success');
      } catch (e) {
        C.toast('保存备份失败：' + (e.message || e), 'error');
      }
    });
    // 导入
    q('#setImportFile').addEventListener('click', async () => {
      if (!S.TOKEN) {
        C.toast('文件系统能力不可用', 'error');
        return;
      }
      try {
        const grants = await S.fsApi.pick({ mode: 'file', access: 'read', title: '选择连接备份 JSON' });
        if (!grants || !grants.length) return;
        const g = grants[0];
        const rel = baseNameAny(g.path);
        const text = await S.fsApi.readText(g.grantId, rel, { maxBytes: 2 * 1024 * 1024 });
        q('#setImportText').value = text;
        C.toast('已读取备份文件，点击「导入」完成导入', 'info', 2000);
      } catch (e) {
        C.toast('读取备份文件失败：' + (e.message || e), 'error');
      }
    });
    q('#setImportBtn').addEventListener('click', async () => {
      const raw = q('#setImportText').value.trim();
      if (!raw) {
        C.toast('请先粘贴备份 JSON 或从文件读取', 'info', 1800);
        return;
      }
      let data;
      try {
        data = JSON.parse(raw);
      } catch (e) {
        C.toast('JSON 解析失败：' + (e.message || e), 'error');
        return;
      }
      const list = Array.isArray(data) ? data : data && Array.isArray(data.connections) ? data.connections : null;
      if (!list) {
        C.toast('备份格式不正确：需要连接数组或 { connections: [...] }', 'error');
        return;
      }
      if (!list.length) {
        C.toast('备份里没有连接', 'warn');
        return;
      }
      const idMap = {};
      const incoming = [];
      const existingNames = new Set(state.connections.map((c) => (c.name || '').toLowerCase()));
      for (const rawItem of list) {
        if (!rawItem || typeof rawItem !== 'object') continue;
        const item = Object.assign({}, rawItem);
        const oldId = String(item.id || '');
        const newId = C.uid('c');
        if (oldId) idMap[oldId] = newId;
        const c = S.newConnDefaults();
        c.id = newId;
        c.name = String(item.name || '');
        if (c.name && existingNames.has(c.name.toLowerCase())) c.name = c.name + '（导入）';
        c.group = String(item.group || '');
        c.host = String(item.host || '');
        c.port = Number(item.port) || 22;
        c.username = String(item.username || '');
        c.authType = item.authType === 'key' ? 'key' : 'password';
        c.hostKeyPolicy = ['ask', 'accept-new', 'strict', 'insecure'].indexOf(item.hostKeyPolicy) >= 0 ? item.hostKeyPolicy : '';
        c.jumpId = String(item.jumpId || '');
        c.startupCommand = String(item.startupCommand || '');
        c.note = String(item.note || '');
        c.color = S.COLORS.indexOf(item.color) >= 0 ? item.color : S.COLORS[0];
        c.createdAt = Number(item.createdAt) || Date.now();
        c.updatedAt = Date.now();
        c.lastUsedAt = 0;
        c.hasPassword = false;
        c.hasKey = false;
        c.hasPassphrase = false;
        if (!c.host || !c.username) continue;
        incoming.push(c);
      }
      const existingIds = new Set(state.connections.map((c) => c.id));
      for (const c of incoming) {
        if (c.jumpId) {
          if (idMap[c.jumpId]) c.jumpId = idMap[c.jumpId];
          else if (!existingIds.has(c.jumpId)) c.jumpId = '';
        }
      }
      if (!incoming.length) {
        C.toast('没有可导入的有效连接（需要 host 与 username）', 'warn');
        return;
      }
      for (const c of incoming) state.connections.push(c);
      await S.saveConnections();
      renderConnList();
      updateWelcome();
      updateStatusBar();
      C.toast('已导入 ' + incoming.length + ' 个连接，请编辑连接补充密码或私钥', 'success', 3200);
      modal.close();
    });

    const modal = C.openModal({
      title: '设置',
      subtitle: '界面与终端外观 · 数据与备份 · 关于',
      icon: 'settings',
      width: 880,
      boxClass: 'modal-settings',
      body: wrap,
      footer: [{ spacer: true }, { label: '完成', kind: 'primary', onClick: () => {} }],
    });
  }

  /* ================= 快捷键 ================= */
  function focusQuick() {
    const input = $('#quickInput');
    if (!input) return;
    input.focus();
    try {
      input.select();
    } catch (_) {}
  }
  function zoomFont(delta) {
    const old = Number(state.settings.fontSize) || 14;
    const next = delta === 0 ? 14 : Math.max(9, Math.min(28, old + delta));
    if (next === old) return;
    state.settings.fontSize = next;
    applyTerminalPrefs();
    scheduleSaveSettings();
    C.toast('终端字号 ' + next + 'px', 'info', 1200);
  }

  function bindShortcuts() {
    window.addEventListener('keydown', (e) => {
      const ctrl = e.ctrlKey || e.metaKey;
      const shift = e.shiftKey;
      if (e.key === 'Escape') {
        if (C.modalStack.length) {
          const m = C.modalStack[C.modalStack.length - 1];
          if (m.dismissable) {
            e.preventDefault();
            m.close(null);
          }
          return;
        }
        const findBar = $('#termFind');
        if (findBar && !findBar.hidden) {
          e.preventDefault();
          closeFind(true);
          return;
        }
        if (document.activeElement === $('#quickInput')) {
          e.preventDefault();
          $('#quickInput').blur();
        }
        return;
      }
      // 模态框打开时不触发全局标签 / 面板快捷键
      if (C.modalStack.length) return;
      if (ctrl && e.key === 'Tab') {
        e.preventDefault();
        cycleTab(shift ? -1 : 1);
        return;
      }
      if (ctrl && shift) {
        const k = e.key.length === 1 ? e.key.toUpperCase() : e.key;
        if (k === 'T') {
          e.preventDefault();
          openConnEditor();
          return;
        }
        if (k === 'W') {
          e.preventDefault();
          const tab = App.getActiveTab();
          if (tab) void closeTab(tab);
          return;
        }
        if (k === 'E') {
          e.preventDefault();
          if (App.sftp) App.sftp.toggle();
          return;
        }
        if (k === 'F') {
          e.preventDefault();
          openFind();
          return;
        }
        if (k === 'K') {
          e.preventDefault();
          focusQuick();
          return;
        }
        if (e.key === '=' || e.key === '+' || e.key === '-' || e.key === '_' || e.key === '0') {
          e.preventDefault();
          zoomFont(e.key === '=' || e.key === '+' ? 1 : e.key === '-' || e.key === '_' ? -1 : 0);
          return;
        }
      }
      if (e.key === 'F5' && !ctrl) {
        if (state.sftpOpen && App.getActiveTab()) {
          e.preventDefault();
          if (App.sftp) App.sftp.refresh(true);
        }
      }
    });
  }

  /* ================= 启动器命令待办 ================= */
  let pendingBusy = false;
  async function checkPending() {
    if (pendingBusy) return;
    pendingBusy = true;
    try {
      const p = await S.storage.get(S.K_PENDING, null);
      if (p && p.connId && p.ts && Date.now() - p.ts < 60000 && p.ts > state.lastPendingTs) {
        state.lastPendingTs = p.ts;
        await S.storage.set(S.K_PENDING, null);
        const conn = S.getConn(p.connId);
        if (conn) openConnection(conn);
        else C.toast('未找到该连接，可能已被删除', 'warn');
      }
    } catch (_) {
    } finally {
      pendingBusy = false;
    }
  }

  /* ================= 静态事件绑定 ================= */
  function bindStaticEvents() {
    const on = (sel, ev, fn) => {
      const el = $(sel);
      if (el) el.addEventListener(ev, fn);
    };
    on('#btnNewConn', 'click', () => openConnEditor());
    on('#btnSideNew', 'click', () => openConnEditor());
    on('#btnNewTab', 'click', () => openConnEditor());
    on('#btnWelcomeNew', 'click', () => openConnEditor());
    on('#btnWelcomeQuick', 'click', () => focusQuick());
    on('#btnSettings', 'click', () => openSettings());
    on('#sbFont', 'click', () => openSettings('terminal'));

    // 快速连接
    on('#quickForm', 'submit', (e) => {
      e.preventDefault();
      handleQuickConnect();
    });

    // 侧栏
    on('#connSearch', 'input', renderConnList);
    on('#connSearchClear', 'click', () => {
      const i = $('#connSearch');
      i.value = '';
      i.focus();
      renderConnList();
    });
    const cl = $('#connList');
    if (cl) {
      cl.addEventListener('click', (e) => {
        if (e.target.closest('[data-side-new]')) {
          openConnEditor();
          return;
        }
        const item = e.target.closest('.conn-item');
        if (!item) return;
        const conn = S.getConn(item.dataset.connId);
        if (!conn) return;
        if (e.target.closest('[data-act="menu"]')) {
          const r = e.target.closest('button').getBoundingClientRect();
          openConnMenu(conn, Math.max(8, r.right - 190), r.bottom + 4);
          return;
        }
        openConnection(conn);
      });
      cl.addEventListener('contextmenu', (e) => {
        const item = e.target.closest('.conn-item');
        if (!item) return;
        const conn = S.getConn(item.dataset.connId);
        if (!conn) return;
        e.preventDefault();
        openConnMenu(conn, e.clientX, e.clientY);
      });
    }
    on('#btnCollapseSide', 'click', () => {
      state.settings.sidebarCollapsed = true;
      applySidebarCollapsed();
      scheduleSaveSettings();
    });
    on('#btnExpandSide', 'click', () => {
      state.settings.sidebarCollapsed = false;
      applySidebarCollapsed();
      scheduleSaveSettings();
    });

    // 欢迎页最近连接
    on('#wlRecent', 'click', (e) => {
      const card = e.target.closest('[data-recent-id]');
      if (!card) return;
      const conn = S.getConn(card.dataset.recentId);
      if (conn) openConnection(conn);
    });

    // 标签栏
    const tabsEl = $('#tabs');
    if (tabsEl) {
      tabsEl.addEventListener('click', (e) => {
        const closeBtn = e.target.closest('[data-tab-close]');
        if (closeBtn) {
          e.stopPropagation();
          const t = App.getTab(closeBtn.dataset.tabClose);
          if (t) void closeTab(t);
          return;
        }
        const tabEl = e.target.closest('[data-tab-id]');
        if (!tabEl) return;
        const t = App.getTab(tabEl.dataset.tabId);
        if (t) activateTab(t, { focus: true });
      });
      tabsEl.addEventListener('auxclick', (e) => {
        if (e.button !== 1) return;
        const tabEl = e.target.closest('[data-tab-id]');
        if (!tabEl) return;
        const t = App.getTab(tabEl.dataset.tabId);
        if (t) void closeTab(t);
      });
      tabsEl.addEventListener('contextmenu', (e) => {
        const tabEl = e.target.closest('[data-tab-id]');
        if (!tabEl) return;
        const t = App.getTab(tabEl.dataset.tabId);
        if (!t) return;
        e.preventDefault();
        openTabMenu(t, e.clientX, e.clientY);
      });
    }

    // 视图工具
    on('#btnToggleSftp', 'click', () => {
      if (App.sftp) App.sftp.toggle();
    });
    on('#btnFindTerm', 'click', openFind);
    on('#btnTransfersSide', 'click', () => { if (App.transfers) App.transfers.toggle(); });
    on('#btnTransfersTop', 'click', () => { if (App.transfers) App.transfers.toggle(); });

    // 横幅
    on('#connBannerRetry', 'click', () => {
      const tab = App.getActiveTab();
      if (tab) void reconnectTab(tab);
    });
    on('#connBannerClose', 'click', () => {
      const tab = App.getActiveTab();
      if (tab) {
        tab.bannerDismissed = true;
        showConnBanner(tab);
      }
    });
    on('#scrollBottomBtn', 'click', () => {
      const tab = App.getActiveTab();
      if (tab && tab.term) {
        tab.term.scrollToBottom();
        tab.term.focus();
      }
    });

    // 终端查找栏
    const findInput = $('#termFindInput');
    if (findInput) {
      findInput.addEventListener('input', () => {
        if (findTimer) clearTimeout(findTimer);
        findTimer = setTimeout(() => {
          findTimer = 0;
          runFind();
        }, 70);
      });
      findInput.addEventListener('keydown', (e) => {
        if (e.key === 'Enter') {
          e.preventDefault();
          findStep(e.shiftKey ? -1 : 1);
        } else if (e.key === 'Escape') {
          e.preventDefault();
          closeFind(true);
        }
      });
    }
    on('#termFindNext', 'click', () => findStep(1));
    on('#termFindPrev', 'click', () => findStep(-1));
    on('#termFindCase', 'click', () => {
      findCase = !findCase;
      $('#termFindCase').classList.toggle('active', findCase);
      if ($('#termFindInput').value) runFind();
    });
    on('#termFindClose', 'click', () => closeFind(true));
  }

  /* ================= 启动 ================= */
  async function boot() {
    fillStaticIcons();
    iconify();
    if (typeof window.KiteSFTPSetup === 'function') window.KiteSFTPSetup(App);
    bindStaticEvents();
    bindShortcuts();
    if (App.sftp) App.sftp.init();
    try {
      await S.loadAll();
    } catch (e) {
      console.error('kite-ssh: load failed', e);
    }
    applySidebarCollapsed();
    applyUiTheme();
    applyTerminalPrefs();
    renderConnList();
    renderTabs();
    updateWelcome();
    updateStatusBar();
    updateScrollBottom();
    showConnBanner(null);
    document.documentElement.dataset.termTheme = state.settings.themeId;

    window.addEventListener('focus', () => { void checkPending(); });
    document.addEventListener('visibilitychange', () => { if (!document.hidden) void checkPending(); });
    window.addEventListener('pagehide', () => {
      for (const tab of state.tabs) {
        if (tab.sessionId) {
          try {
            fetch('/api/ssh/close', {
              method: 'POST',
              headers: { 'X-Kite-Token': S.TOKEN, 'Content-Type': 'application/json' },
              body: JSON.stringify({ sessionId: tab.sessionId }),
              keepalive: true,
            });
          } catch (_) {}
        }
      }
    });
    setInterval(() => {
      if (document.hidden) return;
      updateClock();
      if (App.transfers) App.transfers.tick();
    }, 1000);
    setInterval(() => {
      if (!document.hidden) void checkPending();
    }, 2000);
    setTimeout(() => { void checkPending(); }, 200);
    if (!window.kite) C.toast('未检测到 Kite 桥接：请在 Kite 客户端中打开本插件以使用 SSH 功能', 'warn', 4000);
  }

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', () => void boot());
  else void boot();
})();
