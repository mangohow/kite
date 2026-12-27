/* Kite SSH — 数据层：API 封装、连接库、加密凭据引用、设置与启动器命令路由 */
(function (global) {
  'use strict';

  const C = global.KiteCore;
  const params = new URLSearchParams((global.location && global.location.hash || '').replace(/^#/, ''));
  const TOKEN = params.get('token') || (global.location ? new URLSearchParams(global.location.search || '').get('token') || '' : '');
  const HIDDEN_PAGE = params.get('hidden') === '1';

  const K_CONNS = 'ssh.connections.v1';
  const K_SETTINGS = 'ssh.settings.v1';
  const K_PENDING = 'ssh.pending.v1';

  const COLORS = ['#6d8bff', '#8b5cf6', '#ec4899', '#f97316', '#eab308', '#22c55e', '#14b8a6', '#64748b'];

  const FONTS = {
    cascadia: { label: 'Cascadia Mono', stack: '"Cascadia Mono", "Cascadia Code", Consolas, "Courier New", monospace' },
    consolas: { label: 'Consolas', stack: 'Consolas, "Cascadia Mono", "Courier New", monospace' },
    jetbrains: { label: 'JetBrains Mono', stack: '"JetBrains Mono", "Cascadia Mono", Consolas, monospace' },
    fira: { label: 'Fira Code', stack: '"Fira Code", "Cascadia Mono", Consolas, monospace' },
  };

  const KEY_POLICIES = [
    { value: 'ask', label: '首次询问（推荐）', hint: '未知主机弹出指纹确认，已记录主机直接放行；主机密钥变更时拒绝连接' },
    { value: 'accept-new', label: '自动信任新主机', hint: '首次连接自动写入 known_hosts，主机密钥变更时拒绝连接' },
    { value: 'strict', label: '严格校验', hint: '只允许 known_hosts 中已记录的主机，未知主机直接拒绝' },
    { value: 'insecure', label: '不校验（不推荐）', hint: '跳过主机密钥校验，存在中间人攻击风险，仅用于临时调试' },
  ];

  const DEFAULT_SETTINGS = {
    fontSize: 14,
    fontFamilyId: 'cascadia',
    uiTheme: 'dark',
    themeId: 'kite-dark',
    cursorStyle: 'block',
    cursorBlink: true,
    copyOnSelect: false,
    scrollback: 3000,
    confirmCloseTransfer: true,
    defaultKeyPolicy: 'ask',
    downloadGrantId: '',
    downloadGrantPath: '',
    sftpShowHidden: false,
    sidebarCollapsed: false,
  };

  const state = {
    connections: [],
    settings: Object.assign({}, DEFAULT_SETTINGS),
    loaded: false,
  };

  /* ---------- HTTP ---------- */
  async function api(path, body, method) {
    const headers = { 'X-Kite-Token': TOKEN };
    let payload;
    if (body !== undefined) {
      headers['Content-Type'] = 'application/json';
      payload = JSON.stringify(body);
    }
    const res = await fetch(path, { method: method || (body !== undefined ? 'POST' : 'GET'), headers: headers, body: payload });
    let data = null;
    const text = await res.text();
    if (text) {
      try {
        data = JSON.parse(text);
      } catch (_) {
        data = null;
      }
    }
    if (!res.ok) {
      const err = new Error((data && data.error) || '请求失败 HTTP ' + res.status);
      err.status = res.status;
      err.data = data;
      if (data) {
        if (data.code) err.code = data.code;
        if (data.fingerprint) err.fingerprint = data.fingerprint;
        if (data.mismatch !== undefined) err.mismatch = data.mismatch;
      }
      throw err;
    }
    return data;
  }

  const storage = {
    async get(key, def) {
      try {
        if (global.kite && global.kite.storage) {
          const v = await global.kite.storage.getItem(key);
          return v === null || v === undefined ? def : v;
        }
        const raw = global.localStorage.getItem(key);
        return raw ? JSON.parse(raw) : def;
      } catch (e) {
        return def;
      }
    },
    async set(key, val) {
      try {
        if (global.kite && global.kite.storage) {
          await global.kite.storage.setItem(key, val === undefined ? null : val);
        } else {
          global.localStorage.setItem(key, JSON.stringify(val));
        }
        return true;
      } catch (e) {
        console.warn('kite-ssh: storage set failed', key, e);
        return false;
      }
    },
  };

  /* ---------- 连接模型 ---------- */
  function normalizeConn(c) {
    c = c && typeof c === 'object' ? c : {};
    return {
      id: String(c.id || C.uid('c')),
      name: String(c.name || ''),
      group: String(c.group || ''),
      host: String(c.host || ''),
      port: Number(c.port) || 22,
      username: String(c.username || ''),
      authType: c.authType === 'key' ? 'key' : 'password',
      hostKeyPolicy: ['ask', 'accept-new', 'strict', 'insecure'].indexOf(c.hostKeyPolicy) >= 0 ? c.hostKeyPolicy : '',
      jumpId: String(c.jumpId || ''),
      startupCommand: String(c.startupCommand || ''),
      note: String(c.note || ''),
      color: COLORS.indexOf(c.color) >= 0 ? c.color : COLORS[0],
      createdAt: Number(c.createdAt) || Date.now(),
      updatedAt: Number(c.updatedAt) || Date.now(),
      lastUsedAt: Number(c.lastUsedAt) || 0,
      hasPassword: !!c.hasPassword,
      hasKey: !!c.hasKey,
      hasPassphrase: !!c.hasPassphrase,
    };
  }

  function newConnDefaults() {
    return normalizeConn({ id: C.uid('c'), createdAt: Date.now(), updatedAt: Date.now(), hostKeyPolicy: '' });
  }

  async function loadAll() {
    const raw = await storage.get(K_CONNS, null);
    let conns = [];
    if (raw && Array.isArray(raw.connections)) conns = raw.connections;
    else if (Array.isArray(raw)) conns = raw;
    const seen = {};
    state.connections = conns
      .filter((c) => c && typeof c === 'object')
      .map(normalizeConn)
      .filter((c) => {
        if (seen[c.id]) return false;
        seen[c.id] = true;
        return true;
      });
    const st = await storage.get(K_SETTINGS, null);
    state.settings = Object.assign({}, DEFAULT_SETTINGS, st && typeof st === 'object' ? st : {});
    state.settings.fontSize = Math.max(9, Math.min(28, Number(state.settings.fontSize) || 14));
    if (state.settings.uiTheme !== 'light') state.settings.uiTheme = 'dark';
    state.loaded = true;
    return state;
  }

  async function saveConnections() {
    return storage.set(K_CONNS, { connections: state.connections });
  }

  async function saveSettings() {
    return storage.set(K_SETTINGS, state.settings);
  }

  function getConn(id) {
    for (const c of state.connections) if (c.id === id) return c;
    return null;
  }

  async function upsertConnection(conn) {
    conn.updatedAt = Date.now();
    const i = state.connections.findIndex((c) => c.id === conn.id);
    if (i >= 0) state.connections[i] = conn;
    else state.connections.push(conn);
    await saveConnections();
    return conn;
  }

  function secretKey(id, kind) {
    return 'conn.' + id + '.' + kind;
  }

  // 直接调用 Kite 运行时 HTTP 接口（window.kite 桥接未暴露秘密库 / 文件系统对象，使用插件 token 访问同源 API）
  const secretsApi = {
    async set(key, value) {
      await api('/api/secrets/set', { key: String(key), value: String(value) });
    },
    async remove(key) {
      try {
        await api('/api/secrets/remove', { key: String(key) });
      } catch (_) {}
    },
    async get(key) {
      try {
        const r = await api('/api/secrets/get', { key: String(key) });
        return r && r.value !== undefined ? r.value : '';
      } catch (e) {
        if (e && e.status === 404) return '';
        throw e;
      }
    },
    async list() {
      const r = await api('/api/secrets/list');
      return (r && r.keys) || [];
    },
  };

  const fsApi = {
    async pick(opts) {
      opts = opts || {};
      const r = await api('/api/fs/pick', {
        mode: opts.mode || 'file',
        access: opts.access || 'read',
        title: opts.title || '',
        multiple: !!opts.multiple,
        defaultPath: opts.defaultPath || '',
      });
      return (r && r.grants) || [];
    },
    async grants() {
      const r = await api('/api/fs/grants');
      return (r && r.grants) || [];
    },
    async list(grantId, path, opts) {
      opts = opts || {};
      const r = await api('/api/fs/list', {
        grantId: String(grantId),
        path: path || '',
        recursive: !!opts.recursive,
        maxEntries: opts.maxEntries || 0,
      });
      const arr = (r && r.entries) || [];
      try {
        arr.truncated = !!(r && r.truncated);
      } catch (_) {}
      return arr;
    },
    async stat(grantId, path) {
      const r = await api('/api/fs/stat', { grantId: String(grantId), path: path || '' });
      return r && r.entry;
    },
    async readText(grantId, path, opts) {
      opts = opts || {};
      const r = await api('/api/fs/read', {
        grantId: String(grantId),
        path: path || '',
        binary: false,
        maxBytes: opts.maxBytes || 0,
      });
      if (!r) return '';
      if (typeof r.text === 'string') return r.text;
      if (r.base64) {
        const bin = atob(r.base64);
        const bytes = new Uint8Array(bin.length);
        for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
        return new TextDecoder('utf-8').decode(bytes);
      }
      return '';
    },
    async writeText(grantId, path, text, opts) {
      opts = opts || {};
      const body = { grantId: String(grantId), path: path || '', text: String(text), append: !!opts.append };
      if (opts.createDirs !== undefined) body.createDirs = !!opts.createDirs;
      return await api('/api/fs/write', body);
    },
  };

  async function setSecret(id, kind, value) {
    await secretsApi.set(secretKey(id, kind), value);
  }

  async function removeSecret(id, kind) {
    await secretsApi.remove(secretKey(id, kind));
  }

  async function deleteConnection(id) {
    const i = state.connections.findIndex((c) => c.id === id);
    if (i < 0) return false;
    state.connections.splice(i, 1);
    for (const c of state.connections) {
      if (c.jumpId === id) c.jumpId = '';
    }
    await removeSecret(id, 'password');
    await removeSecret(id, 'key');
    await removeSecret(id, 'passphrase');
    await saveConnections();
    return true;
  }

  async function duplicateConnection(id) {
    const src = getConn(id);
    if (!src) return null;
    const copy = normalizeConn(Object.assign({}, src, { id: C.uid('c'), name: src.name + ' 副本', createdAt: Date.now(), updatedAt: Date.now(), lastUsedAt: 0 }));
    if (src.authType === 'key') {
      if (src.hasKey) {
        try {
          const r = await api('/api/secrets/get', { key: secretKey(id, 'key') });
          if (r && r.value) {
            await setSecret(copy.id, 'key', r.value);
            copy.hasKey = true;
          } else copy.hasKey = false;
        } catch (_) {
          copy.hasKey = false;
        }
      }
      if (src.hasPassphrase) {
        try {
          const r = await api('/api/secrets/get', { key: secretKey(id, 'passphrase') });
          if (r && r.value) {
            await setSecret(copy.id, 'passphrase', r.value);
            copy.hasPassphrase = true;
          } else copy.hasPassphrase = false;
        } catch (_) {
          copy.hasPassphrase = false;
        }
      }
    } else if (src.hasPassword) {
      try {
        const r = await api('/api/secrets/get', { key: secretKey(id, 'password') });
        if (r && r.value) {
          await setSecret(copy.id, 'password', r.value);
          copy.hasPassword = true;
        } else copy.hasPassword = false;
      } catch (_) {
        copy.hasPassword = false;
      }
    }
    state.connections.push(copy);
    await saveConnections();
    return copy;
  }

  function jumpChainError(conn, all) {
    const list = all || state.connections;
    const byId = {};
    for (const c of list) byId[c.id] = c;
    let cur = conn;
    let depth = 0;
    const seen = {};
    seen[conn.id] = true;
    while (cur && cur.jumpId) {
      depth++;
      if (depth > 2) return '跳板机最多支持 2 层（目标 → 跳板机 → 二级跳板机）';
      const j = byId[cur.jumpId];
      if (!j) return '所选跳板机连接不存在，请重新选择';
      if (seen[j.id]) return '跳板机配置存在循环引用';
      seen[j.id] = true;
      cur = j;
    }
    return '';
  }

  function buildConnectConfig(conn, opts) {
    opts = opts || {};
    if (!conn) throw new Error('连接不存在');
    const host = String(conn.host || '').trim();
    const username = String(conn.username || '').trim();
    if (!host) throw new Error('连接缺少主机地址');
    if (!username) throw new Error('连接缺少用户名');
    const port = Number(conn.port) || 22;
    if (port < 1 || port > 65535) throw new Error('端口需在 1–65535 之间');
    const policy = opts.insecure ? 'insecure' : opts.hostKeyPolicy || conn.hostKeyPolicy || state.settings.defaultKeyPolicy || 'ask';
    const out = {
      host: host,
      port: port,
      username: username,
      hostKeyPolicy: ['ask', 'accept-new', 'strict', 'insecure'].indexOf(policy) >= 0 ? policy : 'ask',
      timeoutMs: 15000,
    };
    if (opts.trustFingerprint) out.trustFingerprint = String(opts.trustFingerprint);
    if (conn.authType === 'key') {
      if (!conn.hasKey) throw new Error('连接「' + (conn.name || host) + '」尚未保存私钥，请编辑连接补充');
      out.privateKeyRef = 'secrets:' + secretKey(conn.id, 'key');
      if (conn.hasPassphrase) out.passphraseRef = 'secrets:' + secretKey(conn.id, 'passphrase');
    } else {
      if (!conn.hasPassword) throw new Error('连接「' + (conn.name || host) + '」尚未保存密码，请编辑连接补充');
      out.passwordRef = 'secrets:' + secretKey(conn.id, 'password');
    }
    if (conn.jumpId) {
      const seen = opts._seen || {};
      if (seen[conn.id]) throw new Error('跳板机配置存在循环引用');
      seen[conn.id] = true;
      const j = getConn(conn.jumpId);
      if (!j) throw new Error('所选跳板机连接已不存在，请编辑连接重新选择');
      const depth = (opts._depth || 0) + 1;
      if (depth > 2) throw new Error('跳板机最多支持 2 层（目标 → 跳板机 → 二级跳板机）');
      out.jump = buildConnectConfig(j, Object.assign({}, opts, { _depth: depth, _seen: seen }));
    }
    return out;
  }

  function humanizeSSHError(e) {
    let msg = e && e.message ? e.message : String(e);
    if (e && e.code === 'host_key_unknown') return msg;
    const rules = [
      [/refused|积极拒绝/i, '连接被拒绝：请检查主机地址、端口以及目标 SSH 服务是否运行'],
      [/timeout|timed out|超时|deadline/i, '连接超时：请检查网络、防火墙或主机是否可达'],
      [/no route to host|unreachable|网络不可达/i, '网络不可达：请检查主机地址与路由'],
      [/no such host|lookup .* failed|getaddrinfo|无法解析/i, '无法解析主机名：请检查主机地址拼写'],
      [/unable to authenticate|authentication failed|handshake failed|no supported methods/i, '认证失败：请检查用户名、密码 / 私钥与口令是否正确'],
      [/parse private key|private key|私钥/i, '私钥解析失败：请检查私钥内容与口令是否正确'],
      [/host key|known_hosts|主机密钥/i, '主机密钥校验失败：请确认目标主机指纹或连接策略'],
      [/已达上限|too many/i, '会话数量已达上限，请先关闭部分标签页'],
    ];
    for (const [re, friendly] of rules) {
      if (re.test(msg)) return msg.indexOf(friendly) >= 0 ? msg : friendly + '（' + msg + '）';
    }
    return msg;
  }

  function sshCommand(conn) {
    const port = Number(conn.port) || 22;
    let host = String(conn.host || '');
    if (host.indexOf(':') >= 0 && host[0] !== '[') host = '[' + host + ']';
    const user = String(conn.username || '').trim();
    return 'ssh' + (port !== 22 ? ' -p ' + port : '') + ' ' + (user ? user + '@' : '') + host;
  }

  function resolveFont(id) {
    return FONTS[id] || FONTS.cascadia;
  }

  function terminalPrefs() {
    const s = state.settings;
    return {
      fontSize: s.fontSize,
      fontFamilyId: s.fontFamilyId,
      fontFamily: resolveFont(s.fontFamilyId).stack,
      themeId: s.themeId,
      cursorStyle: s.cursorStyle,
      cursorBlink: s.cursorBlink,
      copyOnSelect: !!s.copyOnSelect,
      scrollback: s.scrollback,
    };
  }

  /* ---------- 启动器 >ssh: 命令 ---------- */
  async function cmdList(query) {
    const data = await storage.get(K_CONNS, { connections: [] });
    const conns = (data && Array.isArray(data.connections) ? data.connections : []).map(normalizeConn);
    const q = String(query || '').trim().toLowerCase();
    const tokens = q ? q.split(/\s+/).filter(Boolean) : [];
    const matched = conns
      .filter((c) => {
        if (!tokens.length) return true;
        const hay = (c.name + ' ' + c.username + '@' + c.host + ':' + c.port + ' ' + c.group + ' ' + c.note).toLowerCase();
        return tokens.every((t) => hay.indexOf(t) >= 0);
      })
      .sort((a, b) => (b.lastUsedAt || 0) - (a.lastUsedAt || 0) || a.name.localeCompare(b.name, 'zh-CN'));
    const items = matched.slice(0, 30).map((c) => ({
      id: c.id,
      title: c.name || c.username + '@' + c.host,
      subtitle: (c.username ? c.username + '@' : '') + c.host + ':' + (c.port || 22) + (c.group ? ' · ' + c.group : '') + ' · 回车打开并连接',
      icon: 'terminal',
      defaultAction: 'open',
      buttons: [{ id: 'copy', label: '复制 ssh 命令', icon: 'copy' }],
    }));
    if (!items.length) {
      items.push({
        id: '__open',
        title: '打开 SSH 连接管理器',
        subtitle: q ? '没有匹配的连接，打开管理器新建或调整搜索词' : '还没有保存的连接，点击打开管理器新建',
        icon: 'terminal',
        defaultAction: 'open',
      });
    }
    return { message: q ? '匹配 ' + matched.length + ' 个连接' : '共 ' + conns.length + ' 个已保存连接', items: items };
  }

  async function openSelf() {
    const res = await fetch('/api/plugin/open-self', { method: 'POST', headers: { 'X-Kite-Token': TOKEN } });
    if (!res.ok) {
      let msg = '打开插件窗口失败 HTTP ' + res.status;
      try {
        const j = await res.json();
        if (j && j.error) msg = j.error;
      } catch (_) {}
      throw new Error(msg);
    }
  }

  async function cmdAction(ctx) {
    const itemId = ctx && ctx.itemId ? ctx.itemId : '';
    const action = ctx && ctx.action ? ctx.action : 'open';
    if (!itemId || itemId === '__open') {
      try {
        await openSelf();
        return { ok: true };
      } catch (e) {
        return { ok: false, error: e.message || '打开插件窗口失败' };
      }
    }
    const data = await storage.get(K_CONNS, { connections: [] });
    const conns = (data && Array.isArray(data.connections) ? data.connections : []).map(normalizeConn);
    const conn = conns.find((c) => c.id === itemId);
    if (!conn) return { ok: false, error: '连接不存在，可能已被删除' };
    if (action === 'copy') {
      return { ok: true, copy: sshCommand(conn), title: '已复制 SSH 命令' };
    }
    try {
      await storage.set(K_PENDING, { connId: conn.id, ts: Date.now() });
      await openSelf();
      return { ok: true, title: '正在打开 SSH 管理器并连接…' };
    } catch (e) {
      return { ok: false, error: e.message || '打开插件窗口失败' };
    }
  }

  if (global.kite && typeof global.kite.onCommand === 'function') {
    try {
      global.kite.onCommand('ssh', cmdList);
    } catch (e) {
      console.warn('kite-ssh: onCommand register failed', e);
    }
  }
  if (global.kite && typeof global.kite.onCommandAction === 'function') {
    try {
      global.kite.onCommandAction('ssh', cmdAction);
    } catch (e) {
      console.warn('kite-ssh: onCommandAction register failed', e);
    }
  }

  global.KiteSSHStore = {
    TOKEN,
    HIDDEN_PAGE,
    K_CONNS,
    K_SETTINGS,
    K_PENDING,
    COLORS,
    FONTS,
    KEY_POLICIES,
    DEFAULT_SETTINGS,
    state,
    api,
    storage,
    secretsApi,
    fsApi,
    normalizeConn,
    newConnDefaults,
    loadAll,
    saveConnections,
    saveSettings,
    getConn,
    upsertConnection,
    deleteConnection,
    duplicateConnection,
    secretKey,
    setSecret,
    removeSecret,
    jumpChainError,
    buildConnectConfig,
    humanizeSSHError,
    sshCommand,
    resolveFont,
    terminalPrefs,
    openSelf,
  };
})(typeof window !== 'undefined' ? window : globalThis);
