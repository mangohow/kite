package main

// runtimeBridgeJS 返回注入 window.kite 的运行时扩展对象（http / sse / ws / ssh / agent）。
// 该脚本在主桥接脚本内部执行，可使用 CFG / request / enc；权限由 Go 侧再次强制校验。
func runtimeBridgeJS() string {
	return `(function () {
  const encoder = new TextEncoder();
  const decoder = new TextDecoder("utf-8");
  function hasScope(name) {
    return CFG.permissions.indexOf(name) >= 0 || CFG.permissions.indexOf("*") >= 0;
  }
  function denied(scope, msg) {
    const err = new Error(msg || ("插件未声明 " + scope + " 权限"));
    err.code = "PERMISSION_DENIED";
    return Promise.reject(err);
  }
  function b64FromBytes(bytes) {
    let s = "";
    for (let i = 0; i < bytes.length; i += 0x8000) {
      s += String.fromCharCode.apply(null, bytes.subarray(i, Math.min(i + 0x8000, bytes.length)));
    }
    return btoa(s);
  }
  function b64ToBytes(b64) {
    const s = atob(b64 || "");
    const out = new Uint8Array(s.length);
    for (let i = 0; i < s.length; i++) out[i] = s.charCodeAt(i);
    return out;
  }
  function toBytes(v) {
    if (typeof v === "string") return encoder.encode(v);
    if (v instanceof Uint8Array) return v;
    if (v instanceof ArrayBuffer) return new Uint8Array(v);
    if (ArrayBuffer.isView(v)) return new Uint8Array(v.buffer, v.byteOffset, v.byteLength);
    return encoder.encode(String(v == null ? "" : v));
  }
  function decodeText(bytes) { return decoder.decode(bytes); }
  function withQuery(base, params) {
    const qs = [];
    Object.keys(params || {}).forEach(function (k) {
      const v = params[k];
      if (v !== undefined && v !== null) qs.push(encodeURIComponent(k) + "=" + encodeURIComponent(String(v)));
    });
    return base + (base.indexOf("?") >= 0 ? "&" : "?") + qs.join("&");
  }
  function scopeError(e, scope) {
    if (e && !e.code) e.code = "UPSTREAM_ERROR";
    return e;
  }

  /* ---------- HTTP / SSE ---------- */
  const http = {
    fetch: async function (url, opts) {
      if (!hasScope("http")) return denied("http");
      opts = opts || {};
      const meta = { url: String(url), method: opts.method || "GET", headers: opts.headers || {} };
      if (opts.timeout !== undefined) meta.timeoutMs = opts.timeout;
      if (opts.timeoutMs !== undefined) meta.timeoutMs = opts.timeoutMs;
      if (opts.maxRedirects !== undefined) meta.maxRedirects = opts.maxRedirects;
      if (opts.insecureSkipVerify) meta.insecureSkipVerify = true;
      if (opts.auth) meta.auth = String(opts.auth);
      let body = opts.body;
      if (body && typeof Blob !== "undefined" && body instanceof Blob) body = await body.arrayBuffer();
      if (typeof body === "string") body = encoder.encode(body);
      const headers = { "X-Kite-Token": CFG.token, "X-Kite-Fetch": b64FromBytes(encoder.encode(JSON.stringify(meta))) };
      if (opts.headers && opts.headers["Content-Type"] && !Object.keys(headers).some(function (k) { return k.toLowerCase() === "content-type"; })) {
        headers["Content-Type"] = opts.headers["Content-Type"];
      }
      return fetch("/api/http/proxy", { method: "POST", headers: headers, body: body, signal: opts.signal });
    },
    request: async function (url, opts) {
      if (!hasScope("http")) return denied("http");
      opts = opts || {};
      const headers = opts.headers || {};
      const body = {
        url: String(url), method: opts.method || "GET", headers: headers, auth: opts.auth,
        timeoutMs: opts.timeoutMs !== undefined ? opts.timeoutMs : opts.timeout,
        maxRedirects: opts.maxRedirects, insecureSkipVerify: !!opts.insecureSkipVerify,
        maxBytes: opts.maxBytes,
      };
      if (opts.bodyBase64) body.bodyBase64 = opts.bodyBase64;
      else if (opts.body !== undefined) {
        if (typeof opts.body === "string") body.bodyText = opts.body;
        else body.bodyBase64 = b64FromBytes(toBytes(opts.body));
      }
      return await request("/api/http/request", { method: "POST", body: body });
    },
    download: async function (url, dest, opts) {
      if (!hasScope("http")) return denied("http");
      opts = opts || {};
      return await request("/api/http/download", { method: "POST", body: {
        url: String(url), dest: String(dest || ""), method: opts.method || "GET", headers: opts.headers || {}, auth: opts.auth,
        timeoutMs: opts.timeoutMs !== undefined ? opts.timeoutMs : opts.timeout,
        maxBytes: opts.maxBytes, maxRedirects: opts.maxRedirects, insecureSkipVerify: !!opts.insecureSkipVerify,
      } });
    },
  };

  const sse = {
    connect: function (url, opts) {
      opts = opts || {};
      if (!hasScope("http")) {
        const err = new Error("插件未声明 http 权限");
        err.code = "PERMISSION_DENIED";
        if (opts.onError) opts.onError(err);
        return { close: function () {} };
      }
      let closed = false;
      let ctrl = null;
      let timer = null;
      let lastEventId = opts.lastEventId || "";
      let retryMs = opts.retryMs || 3000;
      function close() {
        closed = true;
        if (timer) { clearTimeout(timer); timer = null; }
        if (ctrl) { try { ctrl.abort(); } catch (_) {} ctrl = null; }
      }
      async function run() {
        if (closed) return;
        ctrl = new AbortController();
        try {
          const headers = Object.assign({ Accept: "text/event-stream" }, opts.headers || {});
          if (lastEventId) headers["Last-Event-ID"] = lastEventId;
          const res = await http.fetch(url, { method: opts.method || "GET", headers: headers, timeout: opts.timeout, signal: ctrl.signal });
          if (!res.ok) {
            let msg = "SSE 请求失败 HTTP " + res.status;
            try { const t = await res.text(); const j = JSON.parse(t); if (j && j.error) msg = j.error; } catch (_) {}
            throw new Error(msg);
          }
          const reader = res.body.getReader();
          const dec = new TextDecoder("utf-8");
          let buf = "";
          while (!closed) {
            const r = await reader.read();
            if (r.done) break;
            buf += dec.decode(r.value, { stream: true });
            let idx;
            while ((idx = buf.indexOf("\n\n")) >= 0 || (idx = buf.indexOf("\r\n\r\n")) >= 0) {
              const sep = buf.substr(idx, 4) === "\r\n\r\n" ? 4 : 2;
              const block = buf.slice(0, idx);
              buf = buf.slice(idx + sep);
              let ev = "", data = [], hasData = false, id = null;
              block.split(/\r?\n/).forEach(function (line) {
                if (!line || line.charAt(0) === ":") return;
                const p = line.indexOf(":");
                const field = p >= 0 ? line.slice(0, p) : line;
                let val = p >= 0 ? line.slice(p + 1) : "";
                if (val.charAt(0) === " ") val = val.slice(1);
                if (field === "event") ev = val;
                else if (field === "data") { data.push(val); hasData = true; }
                else if (field === "id") { id = val; if (val) lastEventId = val; }
                else if (field === "retry") { const n = parseInt(val, 10); if (!isNaN(n) && n >= 0) retryMs = n; }
              });
              if (hasData && opts.onEvent) {
                try { opts.onEvent({ event: ev || "message", data: data.join("\n"), id: lastEventId || null }); } catch (_) {}
              }
            }
          }
          if (!closed && opts.autoReconnect) {
            timer = setTimeout(function () { run(); }, Math.max(100, retryMs));
          }
        } catch (e) {
          if (closed || (e && e.name === "AbortError")) return;
          if (opts.onError) { try { opts.onError(e); } catch (_) {} }
          if (opts.autoReconnect) timer = setTimeout(function () { run(); }, Math.max(100, retryMs));
        }
      }
      run();
      return { close: close, get lastEventId() { return lastEventId; } };
    },
  };

  /* ---------- 统一流通道 / WebSocket ---------- */
  let streamWS = null;
  let streamConnecting = null;
  const streamChannels = {};
  let streamNextId = 1;
  function ensureStream() {
    if (streamWS && streamWS.readyState === 1) return Promise.resolve();
    if (streamConnecting) return streamConnecting;
    streamConnecting = new Promise(function (resolve, reject) {
      const proto = location.protocol === "https:" ? "wss:" : "ws:";
      const ws = new WebSocket(proto + "//" + location.host + "/api/stream", [CFG.token]);
      streamWS = ws;
      ws.onopen = function () { streamConnecting = null; resolve(); };
      ws.onerror = function () {
        streamConnecting = null;
        const err = new Error("流通道连接失败");
        err.code = "STREAM_ERROR";
        reject(err);
      };
      ws.onclose = function () {
        streamConnecting = null;
        if (streamWS === ws) streamWS = null;
        Object.keys(streamChannels).forEach(function (id) {
          const ch = streamChannels[id];
          delete streamChannels[id];
          if (ch && !ch.opened && ch.reject) ch.reject(new Error("流通道已关闭"));
          else if (ch && ch.opts && ch.opts.onClose) { try { ch.opts.onClose({ code: 1006, reason: "stream closed" }); } catch (_) {} }
        });
      };
      ws.onmessage = function (ev) {
        let msg;
        try { msg = JSON.parse(ev.data); } catch (_) { return; }
        const ch = streamChannels[msg.id];
        if (!ch) return;
        if (msg.op === "opened") {
          ch.opened = true;
          if (ch.resolve) ch.resolve(ch.api);
          return;
        }
        if (msg.op === "data") {
          const bytes = b64ToBytes(msg.data);
          const data = msg.binary ? bytes : decodeText(bytes);
          if (ch.opts && ch.opts.onData) { try { ch.opts.onData(data, !!msg.binary, msg.stream || ""); } catch (_) {} }
          return;
        }
        if (msg.op === "error") {
          const err = new Error(msg.message || "流通道错误");
          err.code = "STREAM_ERROR";
          if (!ch.opened && ch.reject) { delete streamChannels[msg.id]; ch.reject(err); return; }
          if (ch.opts && ch.opts.onError) { try { ch.opts.onError(err); } catch (_) {} }
          return;
        }
        if (msg.op === "close") {
          delete streamChannels[msg.id];
          ch.closed = true;
          if (ch.opts && ch.opts.onClose) { try { ch.opts.onClose(msg); } catch (_) {} }
        }
      };
    });
    return streamConnecting;
  }
  function openStream(kind, params, opts) {
    return ensureStream().then(function () {
      return new Promise(function (resolve, reject) {
        const id = "ch" + (streamNextId++);
        const sendRaw = function (obj) {
          obj.id = id;
          try { streamWS.send(JSON.stringify(obj)); } catch (e) { reject(e); }
        };
        const api = {
          id: id,
          send: function (data, binary) {
            const bytes = typeof data === "string" ? encoder.encode(data) : toBytes(data);
            sendRaw({ op: "send", data: b64FromBytes(bytes), binary: !!binary });
          },
          sendText: function (text) { api.send(String(text), false); },
          resize: function (cols, rows) { sendRaw({ op: "resize", cols: cols, rows: rows }); },
          close: function () { sendRaw({ op: "close" }); },
        };
        streamChannels[id] = { id: id, opts: opts || {}, opened: false, resolve: resolve, reject: reject, api: api };
        const openMsg = Object.assign({ op: "open", id: id, kind: kind }, params || {});
        try { streamWS.send(JSON.stringify(openMsg)); } catch (e) { delete streamChannels[id]; reject(e); }
      });
    });
  }

  const ws = {
    connect: async function (url, opts) {
      if (!hasScope("websocket")) return denied("websocket");
      opts = opts || {};
      const handlers = {};
      const ch = await openStream("ws", {
        url: String(url), headers: opts.headers || {}, protocols: opts.protocols || [],
      }, {
        onData: function (data, binary, stream) {
          if (handlers.onMessage) {
            try { handlers.onMessage({ data: data, binary: binary }); } catch (_) {}
          }
        },
        onClose: function (msg) {
          if (handlers.onClose) { try { handlers.onClose({ code: msg.code || 1000, reason: msg.reason || "" }); } catch (_) {} }
        },
        onError: function (err) { if (handlers.onError) { try { handlers.onError(err); } catch (_) {} } },
      });
      const obj = {
        id: ch.id,
        onOpen: function (cb) { handlers.onOpen = cb; },
        onMessage: function (cb) { handlers.onMessage = cb; },
        onClose: function (cb) { handlers.onClose = cb; },
        onError: function (cb) { handlers.onError = cb; },
        send: function (value) {
          if (typeof value === "string") ch.send(value, false);
          else ch.send(toBytes(value), true);
        },
        close: function (code, reason) { ch.close(); },
        get readyState() { return 1; },
      };
      handlers.onOpen = opts.onOpen; handlers.onMessage = opts.onMessage; handlers.onClose = opts.onClose; handlers.onError = opts.onError;
      if (handlers.onOpen) { try { handlers.onOpen({}); } catch (_) {} }
      return obj;
    },
  };

  /* ---------- SSH ---------- */
  function sshSessionId(x) {
    if (typeof x === "string") return x;
    if (x && typeof x === "object") return x.sessionId || x.id || "";
    return "";
  }
  const ssh = {
    connect: async function (config) {
      if (!hasScope("ssh")) return denied("ssh");
      try {
        const r = await request("/api/ssh/connect", { method: "POST", body: config || {} });
        if (r && r.sessionId && !r.id) r.id = r.sessionId;
        return r;
      } catch (e) {
        if (e && e.data) {
          if (e.data.code) e.code = e.data.code;
          if (e.data.fingerprint) e.fingerprint = e.data.fingerprint;
          if (e.data.mismatch !== undefined) e.mismatch = e.data.mismatch;
        }
        throw e;
      }
    },
    close: async function (session) {
      if (!hasScope("ssh")) return denied("ssh");
      return await request("/api/ssh/close", { method: "POST", body: { sessionId: sshSessionId(session) } });
    },
    sftp: {
      list: async function (session, path) {
        if (!hasScope("ssh")) return denied("ssh");
        const r = await request("/api/ssh/sftp/list", { method: "POST", body: { sessionId: sshSessionId(session), path: path || "" } });
        return r.entries || [];
      },
      stat: async function (session, path) {
        if (!hasScope("ssh")) return denied("ssh");
        const r = await request("/api/ssh/sftp/stat", { method: "POST", body: { sessionId: sshSessionId(session), path: path || "" } });
        return r.entry;
      },
      readBytes: async function (session, path) {
        if (!hasScope("ssh")) return denied("ssh");
        const r = await request("/api/ssh/sftp/read", { method: "POST", body: { sessionId: sshSessionId(session), path: path } });
        return b64ToBytes(r.contentBase64);
      },
      readText: async function (session, path) {
        return decodeText(await ssh.sftp.readBytes(session, path));
      },
      writeBytes: async function (session, path, data, opts) {
        if (!hasScope("ssh")) return denied("ssh");
        return await request("/api/ssh/sftp/write", { method: "POST", body: {
          sessionId: sshSessionId(session), path: path, contentBase64: b64FromBytes(toBytes(data)), mode: opts && opts.mode,
        } });
      },
      writeText: async function (session, path, text, opts) {
        return await ssh.sftp.writeBytes(session, path, String(text), opts);
      },
      mkdir: async function (session, path, opts) {
        if (!hasScope("ssh")) return denied("ssh");
        return await request("/api/ssh/sftp/mkdir", { method: "POST", body: {
          sessionId: sshSessionId(session), path: path, recursive: !!(opts && opts.recursive), mode: opts && opts.mode,
        } });
      },
      rename: async function (session, oldPath, newPath) {
        if (!hasScope("ssh")) return denied("ssh");
        return await request("/api/ssh/sftp/rename", { method: "POST", body: { sessionId: sshSessionId(session), oldPath: oldPath, newPath: newPath } });
      },
      remove: async function (session, path, opts) {
        if (!hasScope("ssh")) return denied("ssh");
        return await request("/api/ssh/sftp/remove", { method: "POST", body: {
          sessionId: sshSessionId(session), path: path, recursive: !!(opts && opts.recursive),
        } });
      },
      download: async function (session, path, opts) {
        if (!hasScope("ssh")) return denied("ssh");
        opts = opts || {};
        const res = await fetch(withQuery("/api/ssh/sftp/download", { sessionId: sshSessionId(session), path: path }), {
          headers: { "X-Kite-Token": CFG.token }, signal: opts.signal,
        });
        if (!res.ok) {
          let msg = "下载失败 HTTP " + res.status;
          try { const j = await res.json(); if (j && j.error) msg = j.error; } catch (_) {}
          throw new Error(msg);
        }
        return new Uint8Array(await res.arrayBuffer());
      },
      upload: async function (session, path, data, opts) {
        if (!hasScope("ssh")) return denied("ssh");
        opts = opts || {};
        const res = await fetch(withQuery("/api/ssh/sftp/upload", { sessionId: sshSessionId(session), path: path }), {
          method: "POST", headers: { "X-Kite-Token": CFG.token, "Content-Type": "application/octet-stream" },
          body: toBytes(data), signal: opts.signal,
        });
        const j = await res.json().catch(function () { return null; });
        if (!res.ok) throw new Error((j && j.error) || ("上传失败 HTTP " + res.status));
        return j;
      },
    },
  };
  // ssh.exec / openShell 需要 openStream promise 包装（上面 exec 占位实现替换）
  ssh.exec = function (session, command, opts) {
    if (!hasScope("ssh")) return denied("ssh");
    opts = opts || {};
    return new Promise(function (resolve, reject) {
      let stdout = "", stderr = "", errorMsg = "", done = false;
      openStream("ssh.exec", {
        sessionId: sshSessionId(session), command: String(command),
        timeoutMs: opts.timeoutMs !== undefined ? opts.timeoutMs : opts.timeout,
      }, {
        onData: function (data, binary, stream) {
          if (typeof data !== "string") data = decodeText(data);
          if (stream === "stderr") { stderr += data; if (opts.onStderr) { try { opts.onStderr(data); } catch (_) {} } }
          else { stdout += data; if (opts.onStdout) { try { opts.onStdout(data); } catch (_) {} } }
        },
        onError: function (err) { errorMsg = err && err.message ? err.message : String(err); },
        onClose: function (msg) {
          if (done) return; done = true;
          if (errorMsg) { const e = new Error(errorMsg); e.code = "SSH_EXEC_ERROR"; reject(e); return; }
          resolve({ exitCode: typeof msg.exitCode === "number" ? msg.exitCode : 0, stdout: stdout, stderr: stderr });
        },
      }).catch(function (err) { if (!done) { done = true; reject(err); } });
    });
  };
  ssh.openShell = function (session, opts) {
    if (!hasScope("ssh")) return denied("ssh");
    opts = opts || {};
    return new Promise(function (resolve, reject) {
      let settled = false, dec = new TextDecoder("utf-8");
      const handlers = {};
      openStream("ssh.shell", {
        sessionId: sshSessionId(session), term: opts.term || "xterm-256color",
        cols: opts.cols || 120, rows: opts.rows || 32,
      }, {
        onData: function (data, binary, stream) {
          const text = typeof data === "string" ? data : dec.decode(data, { stream: true });
          if (handlers.onData) { try { handlers.onData(text); } catch (_) {} }
        },
        onError: function (err) {
          if (!settled) { settled = true; reject(err); return; }
          if (handlers.onError) { try { handlers.onError(err); } catch (_) {} }
        },
        onClose: function (msg) {
          if (!settled) { settled = true; reject(new Error("终端已关闭")); return; }
          if (handlers.onClose) { try { handlers.onClose({ exitCode: msg.exitCode, code: msg.code, reason: msg.reason }); } catch (_) {} }
        },
      }).then(function (ch) {
        settled = true;
        const term = {
          onData: function (cb) { handlers.onData = cb; },
          onClose: function (cb) { handlers.onClose = cb; },
          onError: function (cb) { handlers.onError = cb; },
          write: function (text) { ch.send(String(text), false); },
          resize: function (cols, rows) { ch.resize(cols, rows); },
          close: function () { ch.close(); },
        };
        handlers.onData = opts.onData; handlers.onClose = opts.onClose; handlers.onError = opts.onError;
        resolve(term);
      }).catch(function (err) { if (!settled) { settled = true; reject(err); } });
    });
  };

  /* ---------- SSH 端口转发 / 本地回环转发 ---------- */
  ssh.forward = async function (session, host, port, opts) {
    if (!hasScope("ssh")) return denied("ssh");
    opts = opts || {};
    if (typeof port === "object" && port !== null) {
      opts = port;
      port = opts.port;
    }
    const handlers = {};
    const ch = await openStream("ssh.forward", {
      sessionId: sshSessionId(session), host: String(host || ""), port: Number(port || 0),
      timeoutMs: opts.timeoutMs,
    }, {
      onData: function (data, binary) {
        let payload = data;
        if (binary && typeof data === "string") payload = toBytes(data);
        if (handlers.onData) { try { handlers.onData(payload); } catch (_) {} }
      },
      onClose: function (msg) {
        if (handlers.onClose) { try { handlers.onClose({ code: msg.code || 0, reason: msg.reason || "" }); } catch (_) {} }
      },
      onError: function (err) {
        if (handlers.onError) { try { handlers.onError(err); } catch (_) {} }
      },
    });
    handlers.onData = opts.onData;
    handlers.onClose = opts.onClose;
    handlers.onError = opts.onError;
    let ended = false;
    const api = {
      id: ch.id,
      onData: function (cb) { handlers.onData = cb; return api; },
      onClose: function (cb) { handlers.onClose = cb; return api; },
      onError: function (cb) { handlers.onError = cb; return api; },
      write: function (v) {
        if (typeof v === "string") ch.send(encoder.encode(v), false);
        else ch.send(toBytes(v), true);
      },
      send: function (v) { api.write(v); },
      end: function () { if (ended) return; ended = true; ch.close(); },
      close: function () { api.end(); },
    };
    return api;
  };
  ssh.localForward = async function (session, opts) {
    if (!hasScope("ssh")) return denied("ssh");
    opts = opts || {};
    const r = await request("/api/ssh/local-forward/start", { method: "POST", body: {
      sessionId: sshSessionId(session), host: String(opts.host || ""), port: Number(opts.port || 0),
      listenPort: opts.listenPort ? Number(opts.listenPort) : 0,
    } });
    r.stop = async function () {
      try { return await request("/api/ssh/local-forward/stop", { method: "POST", body: { id: r.id } }); } catch (_) { return null; }
    };
    return r;
  };
  ssh.localForwards = async function () {
    if (!hasScope("ssh")) return denied("ssh");
    const r = await request("/api/ssh/local-forward/list");
    return (r && r.forwards) || [];
  };

  /* ---------- Agent ---------- */
  window.__agentToolHandlers = window.__agentToolHandlers || {};
  window.__kite_dispatchAgentTool = async function (name, args, callId) {
    const h = window.__agentToolHandlers[name];
    if (typeof h !== "function") throw new Error("插件未注册工具处理器：" + name);
    return await h(args || {}, { callId: callId, toolName: name });
  };
  function agentToolReady(name) {
    return typeof window.__agentToolHandlers[name] === "function";
  }
  function parseSSEStream(res, onEvent) {
    return (async function () {
      const reader = res.body.getReader();
      const dec = new TextDecoder("utf-8");
      let buf = "";
      while (true) {
        const r = await reader.read();
        if (r.done) break;
        buf += dec.decode(r.value, { stream: true });
        let idx;
        while ((idx = buf.indexOf("\n\n")) >= 0 || (idx = buf.indexOf("\r\n\r\n")) >= 0) {
          const sep = buf.substr(idx, 4) === "\r\n\r\n" ? 4 : 2;
          const block = buf.slice(0, idx);
          buf = buf.slice(idx + sep);
          let data = [];
          block.split(/\r?\n/).forEach(function (line) {
            if (line.indexOf("data:") === 0) data.push(line.slice(5).replace(/^ /, ""));
          });
          if (data.length) {
            try {
              const obj = JSON.parse(data.join("\n"));
              onEvent(obj);
            } catch (_) {}
          }
        }
      }
    })();
  }
  const agent = {
    createSession: async function (opts) {
      if (!hasScope("agent")) return denied("agent");
      opts = opts || {};
      const r = await request("/api/agent/sessions", { method: "POST", body: {
        model: opts.model || "", system: opts.system || "", temperature: opts.temperature, maxTokens: opts.maxTokens || 0,
      } });
      return r.session;
    },
    listSessions: async function () {
      if (!hasScope("agent")) return denied("agent");
      const r = await request("/api/agent/sessions", { method: "GET" });
      return r.sessions || [];
    },
    getSession: async function (id) {
      if (!hasScope("agent")) return denied("agent");
      const r = await request("/api/agent/sessions/" + enc(String(id)), { method: "GET" });
      return r.session;
    },
    deleteSession: async function (id) {
      if (!hasScope("agent")) return denied("agent");
      return await request("/api/agent/sessions/" + enc(String(id)), { method: "DELETE" });
    },
    messages: async function (id) {
      if (!hasScope("agent")) return denied("agent");
      const r = await request("/api/agent/sessions/" + enc(String(id)) + "/messages", { method: "GET" });
      return r.messages || [];
    },
    compress: async function (id) {
      if (!hasScope("agent")) return denied("agent");
      return await request("/api/agent/sessions/" + enc(String(id)) + "/compress", { method: "POST", body: {} });
    },
    cancel: async function (runId) {
      if (!hasScope("agent")) return denied("agent");
      return await request("/api/agent/runs/" + enc(String(runId)) + "/cancel", { method: "POST", body: {} });
    },
    tools: async function () {
      if (!hasScope("agent")) return denied("agent");
      const r = await request("/api/agent/tools", { method: "GET" });
      return r.tools || [];
    },
    onToolCall: function (name, handler) {
      if (typeof handler !== "function") throw new TypeError("onToolCall 需要函数");
      window.__agentToolHandlers[String(name)] = handler;
    },
    run: function (session, message, opts) {
      opts = opts || {};
      const sid = typeof session === "string" ? session : (session && session.id) || "";
      let runId = "";
      let stopped = false;
      let abortCtrl = new AbortController();
      let resolveResult, rejectResult;
      const result = new Promise(function (resolve, reject) { resolveResult = resolve; rejectResult = reject; });
      (async function () {
        try {
          if (!hasScope("agent")) throw new Error("插件未声明 agent 权限");
          const res = await fetch("/api/agent/sessions/" + enc(sid) + "/runs", {
            method: "POST",
            headers: { "X-Kite-Token": CFG.token, "Content-Type": "application/json", Accept: "text/event-stream" },
            body: JSON.stringify({ message: String(message || "") }),
            signal: abortCtrl.signal,
          });
          if (!res.ok) {
            const j = await res.json().catch(function () { return null; });
            const e = new Error((j && j.error) || ("Agent 请求失败 HTTP " + res.status));
            e.status = res.status;
            throw e;
          }
          let finalEv = null;
          await parseSSEStream(res, function (ev) {
            if (ev.type === "run.started" && ev.runId) runId = ev.runId;
            if (opts.onEvent) { try { opts.onEvent(ev); } catch (_) {} }
            if (ev.type === "run.completed") finalEv = { content: ev.content || "", finishReason: ev.finishReason || "stop" };
            if (ev.type === "run.error") {
              const e = new Error(ev.message || "Agent 运行失败");
              e.code = ev.code || "AGENT_ERROR";
              rejectResult(e);
              stopped = true;
            }
          });
          if (!stopped) {
            if (finalEv) resolveResult(finalEv);
            else rejectResult(new Error("Agent 运行结束但没有收到完成事件"));
          }
        } catch (e) {
          if (!stopped) rejectResult(e);
        }
      })();
      return {
        get runId() { return runId; },
        result: result,
        cancel: function () {
          stopped = true;
          if (runId) { agent.cancel(runId).catch(function () {}); }
          try { abortCtrl.abort(); } catch (_) {}
          const e = new Error("运行已取消"); e.code = "CANCELLED"; rejectResult(e);
        },
      };
    },
  };

  /* ---------- 加密凭据库（secrets） ---------- */
  const secrets = {
    list: async function () {
      if (!hasScope("secrets")) return denied("secrets");
      const r = await request("/api/secrets/list");
      return (r && r.keys) || [];
    },
    get: async function (key) {
      if (!hasScope("secrets")) return denied("secrets");
      const r = await request("/api/secrets/get", { method: "POST", body: { key: String(key) } });
      return r ? r.value : "";
    },
    set: async function (key, value) {
      if (!hasScope("secrets")) return denied("secrets");
      return await request("/api/secrets/set", { method: "POST", body: { key: String(key), value: String(value) } });
    },
    remove: async function (key) {
      if (!hasScope("secrets")) return denied("secrets");
      return await request("/api/secrets/remove", { method: "POST", body: { key: String(key) } });
    },
    has: async function (key) {
      const keys = await secrets.list();
      return keys.some(function (k) { return k && k.key === key; });
    },
  };

  /* ---------- 授权目录读写（filesystem） ---------- */
  const fs = {
    pick: async function (opts) {
      if (!hasScope("filesystem")) return denied("filesystem");
      opts = opts || {};
      const r = await request("/api/fs/pick", { method: "POST", body: {
        mode: opts.mode || "file", access: opts.access || "read", title: opts.title || "",
        multiple: !!opts.multiple, defaultPath: opts.defaultPath || "",
      } });
      return (r && r.grants) || [];
    },
    grants: async function () {
      if (!hasScope("filesystem")) return denied("filesystem");
      const r = await request("/api/fs/grants");
      return (r && r.grants) || [];
    },
    revoke: async function (grantId) {
      if (!hasScope("filesystem")) return denied("filesystem");
      return await request("/api/fs/revoke", { method: "POST", body: { grantId: String(grantId) } });
    },
    list: async function (grantId, path, opts) {
      if (!hasScope("filesystem")) return denied("filesystem");
      opts = opts || {};
      const r = await request("/api/fs/list", { method: "POST", body: {
        grantId: String(grantId), path: path || "", recursive: !!opts.recursive, maxEntries: opts.maxEntries,
      } });
      const entries = (r && r.entries) || [];
      try { entries.truncated = !!(r && r.truncated); } catch (_) {}
      return entries;
    },
    stat: async function (grantId, path) {
      if (!hasScope("filesystem")) return denied("filesystem");
      const r = await request("/api/fs/stat", { method: "POST", body: { grantId: String(grantId), path: path || "" } });
      return r && r.entry;
    },
    readText: async function (grantId, path, opts) {
      if (!hasScope("filesystem")) return denied("filesystem");
      opts = opts || {};
      const r = await request("/api/fs/read", { method: "POST", body: {
        grantId: String(grantId), path: path || "", binary: false, maxBytes: opts.maxBytes,
      } });
      if (r && r.encoding === "utf8") return r.text || "";
      return decodeText(b64ToBytes((r && r.base64) || ""));
    },
    readBytes: async function (grantId, path, opts) {
      if (!hasScope("filesystem")) return denied("filesystem");
      opts = opts || {};
      const r = await request("/api/fs/read", { method: "POST", body: {
        grantId: String(grantId), path: path || "", binary: true, maxBytes: opts.maxBytes,
      } });
      return b64ToBytes((r && r.base64) || "");
    },
    writeText: async function (grantId, path, text, opts) {
      if (!hasScope("filesystem")) return denied("filesystem");
      opts = opts || {};
      const body = { grantId: String(grantId), path: path || "", text: String(text), append: !!opts.append };
      if (opts.createDirs !== undefined) body.createDirs = !!opts.createDirs;
      return await request("/api/fs/write", { method: "POST", body: body });
    },
    writeBytes: async function (grantId, path, data, opts) {
      if (!hasScope("filesystem")) return denied("filesystem");
      opts = opts || {};
      const body = { grantId: String(grantId), path: path || "", contentBase64: b64FromBytes(toBytes(data)), append: !!opts.append };
      if (opts.createDirs !== undefined) body.createDirs = !!opts.createDirs;
      return await request("/api/fs/write", { method: "POST", body: body });
    },
    mkdir: async function (grantId, path, opts) {
      if (!hasScope("filesystem")) return denied("filesystem");
      return await request("/api/fs/mkdir", { method: "POST", body: {
        grantId: String(grantId), path: path || "", recursive: !!(opts && opts.recursive),
      } });
    },
    rename: async function (grantId, from, to) {
      if (!hasScope("filesystem")) return denied("filesystem");
      return await request("/api/fs/rename", { method: "POST", body: { grantId: String(grantId), from: from || "", to: to || "" } });
    },
    remove: async function (grantId, path, opts) {
      if (!hasScope("filesystem")) return denied("filesystem");
      opts = opts || {};
      return await request("/api/fs/remove", { method: "POST", body: {
        grantId: String(grantId), path: path || "", recursive: !!opts.recursive, permanent: !!opts.permanent,
      } });
    },
    download: async function (grantId, path, opts) {
      if (!hasScope("filesystem")) return denied("filesystem");
      opts = opts || {};
      const res = await fetch(withQuery("/api/fs/download", { grantId: String(grantId), path: path || "" }), {
        headers: { "X-Kite-Token": CFG.token }, signal: opts.signal,
      });
      if (!res.ok) {
        let msg = "读取文件失败 HTTP " + res.status;
        try { const j = await res.json(); if (j && j.error) msg = j.error; } catch (_) {}
        throw new Error(msg);
      }
      return new Uint8Array(await res.arrayBuffer());
    },
    upload: async function (grantId, path, data, opts) {
      if (!hasScope("filesystem")) return denied("filesystem");
      opts = opts || {};
      const res = await fetch(withQuery("/api/fs/upload", { grantId: String(grantId), path: path || "" }), {
        method: "POST", headers: { "X-Kite-Token": CFG.token, "Content-Type": "application/octet-stream" },
        body: toBytes(data), signal: opts.signal,
      });
      const j = await res.json().catch(function () { return null; });
      if (!res.ok) throw new Error((j && j.error) || ("上传失败 HTTP " + res.status));
      return j;
    },
    watch: async function (grantId, path, opts) {
      if (!hasScope("filesystem")) return denied("filesystem");
      opts = opts || {};
      const ch = await openStream("fs.watch", {
        grantId: String(grantId), path: path || "", recursive: !!opts.recursive,
      }, {
        onData: function (data, binary, stream) {
          if (stream !== "fs") return;
          let payload = data;
          if (typeof data !== "string") payload = decodeText(data);
          try { payload = JSON.parse(payload); } catch (_) { return; }
          if (opts.onEvent) { try { opts.onEvent(payload); } catch (_) {} }
        },
        onClose: function (msg) {
          if (opts.onClose) { try { opts.onClose({ code: msg.code || 0, reason: msg.reason || "" }); } catch (_) {} }
        },
        onError: function (err) {
          if (opts.onError) { try { opts.onError(err); } catch (_) {} }
        },
      });
      return {
        id: ch.id,
        close: function () { ch.close(); },
      };
    },
  };

  /* ---------- 通用 OAuth 2.0 / OIDC（oauth） ---------- */
  const oauth = {
    authorize: async function (cfg) {
      if (!hasScope("oauth")) return denied("oauth");
      cfg = Object.assign({}, cfg || {});
      if (typeof cfg.scopes === "string") cfg.scopes = cfg.scopes.split(/\s+/).filter(Boolean);
      return await request("/api/oauth/authorize", { method: "POST", body: cfg });
    },
    status: async function (provider) {
      if (!hasScope("oauth")) return denied("oauth");
      return await request("/api/oauth/status?provider=" + encodeURIComponent(String(provider || "")));
    },
    logout: async function (provider) {
      if (!hasScope("oauth")) return denied("oauth");
      return await request("/api/oauth/logout", { method: "POST", body: { provider: String(provider || "") } });
    },
    refresh: async function (provider) {
      if (!hasScope("oauth")) return denied("oauth");
      return await request("/api/oauth/refresh", { method: "POST", body: { provider: String(provider || "") } });
    },
    providers: async function () {
      if (!hasScope("oauth")) return denied("oauth");
      const r = await request("/api/oauth/providers");
      return (r && r.providers) || [];
    },
  };

  /* ---------- 原始 TCP / UDP / TLS（socket） ---------- */
  async function openSocketStream(kind, opts) {
    if (!hasScope("socket")) return denied("socket");
    opts = opts || {};
    const handlers = {};
    const ch = await openStream(kind, {
      host: String(opts.host || ""), port: Number(opts.port || 0),
      tls: !!opts.tls, insecureSkipVerify: !!opts.insecureSkipVerify,
      serverName: opts.serverName || "", caPem: opts.caPem || "",
      timeoutMs: opts.timeoutMs,
    }, {
      onData: function (data, binary) {
        let payload = data;
        if (binary && typeof data === "string") payload = toBytes(data);
        if (handlers.onData) { try { handlers.onData(payload); } catch (_) {} }
      },
      onClose: function (msg) {
        if (handlers.onClose) { try { handlers.onClose({ code: msg.code || 0, reason: msg.reason || "" }); } catch (_) {} }
      },
      onError: function (err) {
        if (handlers.onError) { try { handlers.onError(err); } catch (_) {} }
      },
    });
    handlers.onData = opts.onData;
    handlers.onClose = opts.onClose;
    handlers.onError = opts.onError;
    let ended = false;
    const api = {
      id: ch.id,
      onData: function (cb) { handlers.onData = cb; return api; },
      onMessage: function (cb) { handlers.onData = cb; return api; },
      onClose: function (cb) { handlers.onClose = cb; return api; },
      onError: function (cb) { handlers.onError = cb; return api; },
      write: function (v) {
        if (typeof v === "string") ch.send(encoder.encode(v), false);
        else ch.send(toBytes(v), true);
      },
      send: function (v) { api.write(v); },
      end: function () { if (ended) return; ended = true; ch.close(); },
      close: function () { api.end(); },
    };
    return api;
  }
  const socket = {
    connect: async function (opts) { return await openSocketStream("socket.tcp", opts); },
    udp: async function (opts) { return await openSocketStream("socket.udp", opts); },
  };

  return {
    http: Object.freeze(http), sse: Object.freeze(sse), ws: Object.freeze(ws), ssh: Object.freeze(ssh), agent: Object.freeze(agent),
    secrets: Object.freeze(secrets), fs: Object.freeze(fs), oauth: Object.freeze(oauth), socket: Object.freeze(socket),
    capabilities: Object.freeze({ http: true, sse: true, websocket: true, ssh: true, sshForward: true, sshLocalForward: true, agent: true, agentStreaming: true, agentArtifacts: true, sftp: true, secrets: true, filesystem: true, oauth: true, socket: true }),
    __agentToolReady: agentToolReady,
  };
})()`
}
