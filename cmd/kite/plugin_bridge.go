package main

import (
	"encoding/json"
	"path/filepath"
)

// hostBridgeScript 生成注入到插件页面（PreloadScript）的桥接层 window.kite。
//
// 依据 design.md §4：插件页面以 Untrusted 方式加载，不能调用 mygo.Bind；所有宿主
// 能力都由这层 JavaScript 通过带插件 token 的 HTTP 请求访问宿主接口，权限由 Go 侧
// 再次强制执行（manifest permissions 未声明的能力在 Go 侧直接 403，这里仅提供桩函数）。
//
// 桥接契约：
//
//	kite.registerCommand / onCommand / onCommandAction / requestSchedule / removeSchedule / onScheduleTrigger
//	kite.storage.{setItem,getItem,removeItem} / db.{put,get,remove} / dataFs.{readFile,writeFile}
//	kite.paths.{getTmpPath,getCachePath} / auth.{getStatus,startOAuth,logout}
//	kite.showNotification / getClipboard
//
// 同时注入宿主统一调度入口：window.__kite_dispatchSchedule / window.__kite_dispatchCommand /
// window.__kite_dispatchCommandAction。
func hostBridgeScript(pluginID string) string {
	perms := []string{}
	if p := findPlugin(pluginID); p != nil {
		perms = append(perms, p.Permissions...)
	}
	permSet := map[string]bool{}
	for _, p := range perms {
		permSet[p] = true
	}
	has := func(capability string) bool { return permSet[capability] || permSet["*"] }
	tmpDir, cacheDir := "", ""
	if pluginIDValid(pluginID) {
		_, tmpDir, cacheDir = pluginStorageDirs(pluginID)
	}
	cfg := map[string]any{
		"pluginId":    pluginID,
		"token":       pluginToken(pluginID),
		"permissions": perms,
		"sameOrigin":  true,
		"tmpBase":     tmpDir,
		"cacheBase":   cacheDir,
		"sep":         string(filepath.Separator),
	}
	cfgJSON, _ := json.Marshal(cfg)
	stubStorage := `{ setItem: function(){ return Promise.reject(new Error("插件 ` + pluginID + ` 未声明 storage 权限")); }, getItem: function(){ return Promise.reject(new Error("插件 ` + pluginID + ` 未声明 storage 权限")); }, removeItem: function(){ return Promise.reject(new Error("插件 ` + pluginID + ` 未声明 storage 权限")); } }`
	stubDB := `{ put: function(){ return Promise.reject(new Error("插件 ` + pluginID + ` 未声明 storage 权限")); }, get: function(){ return Promise.reject(new Error("插件 ` + pluginID + ` 未声明 storage 权限")); }, remove: function(){ return Promise.reject(new Error("插件 ` + pluginID + ` 未声明 storage 权限")); } }`
	stubFS := `{ readFile: function(){ return Promise.reject(new Error("插件 ` + pluginID + ` 未声明 storage 权限")); }, writeFile: function(){ return Promise.reject(new Error("插件 ` + pluginID + ` 未声明 storage 权限")); } }`
	stubPaths := `{ getTmpPath: function(){ throw new Error("插件 ` + pluginID + ` 未声明 storage 权限"); }, getCachePath: function(){ throw new Error("插件 ` + pluginID + ` 未声明 storage 权限"); } }`
	stubSchedule := `{ requestSchedule: function(){ return Promise.reject(new Error("插件 ` + pluginID + ` 未声明 schedule 权限")); }, removeSchedule: function(){ return Promise.reject(new Error("插件 ` + pluginID + ` 未声明 schedule 权限")); }, onScheduleTrigger: function(){ throw new Error("插件 ` + pluginID + ` 未声明 schedule 权限"); } }`
	stubAuth := `{ getStatus: function(){ return Promise.reject(new Error("插件 ` + pluginID + ` 未声明 auth 权限")); }, startOAuth: function(){ return Promise.reject(new Error("插件 ` + pluginID + ` 未声明 auth 权限")); }, logout: function(){ return Promise.reject(new Error("插件 ` + pluginID + ` 未声明 auth 权限")); } }`
	stubCommands := `{ registerCommand: function(){ return Promise.reject(new Error("插件 ` + pluginID + ` 未声明 commands 权限")); }, onCommand: function(){ throw new Error("插件 ` + pluginID + ` 未声明 commands 权限"); }, onCommandAction: function(){ throw new Error("插件 ` + pluginID + ` 未声明 commands 权限"); } }`
	stubNotify := `function(){ return Promise.reject(new Error("插件 ` + pluginID + ` 未声明 notification 权限")); }`
	stubClipboard := `function(){ return Promise.reject(new Error("插件 ` + pluginID + ` 未声明 clipboard 权限")); }`

	realStorage := `{
      setItem: async function(key, value) {
        await request("/api/storage/kv?key=" + enc(String(key)), { method: "PUT", body: { value: value === undefined ? null : value } });
        return true;
      },
      getItem: async function(key) {
        const r = await request("/api/storage/kv?key=" + enc(String(key)));
        return r && r.exists ? r.value : null;
      },
      removeItem: async function(key) {
        await request("/api/storage/kv?key=" + enc(String(key)), { method: "DELETE" });
        return true;
      }
    }`
	realDB := `{
      put: async function(doc) { return await request("/api/storage/doc/put", { method: "POST", body: doc }); },
      get: async function(id) {
        try { return await request("/api/storage/doc?id=" + enc(String(id))); }
        catch (e) { if (e && e.status === 404) return null; throw e; }
      },
      remove: async function(doc) { return await request("/api/storage/doc/remove", { method: "POST", body: doc }); }
    }`
	realFS := `{
      readFile: async function(path) {
        const r = await request("/api/storage/fs/read?path=" + enc(String(path)));
        return r.content;
      },
      writeFile: async function(path, content) {
        await request("/api/storage/fs/write", { method: "POST", body: { path: String(path), content: String(content) } });
        return true;
      }
    }`
	realPaths := `{
      getTmpPath: function(rel) { return joinBase(CFG.tmpBase, rel); },
      getCachePath: function(rel) { return joinBase(CFG.cacheBase, rel); }
    }`
	realSchedule := `{
      requestSchedule: async function(spec) {
        spec = spec || {};
        const body = {
          code: spec.code,
          cron: spec.cron || "",
          interval: spec.interval || 0,
          oneShot: spec.oneShot || 0,
          payload: Object.prototype.hasOwnProperty.call(spec, "payload") ? spec.payload : null,
          mode: spec.mode || "both"
        };
        const r = await request("/api/schedule/register", { method: "POST", body: body });
        return r && r.code ? r.code : spec.code;
      },
      removeSchedule: async function(code) {
        await request("/api/schedule/remove", { method: "POST", body: { code: String(code) } });
        return true;
      },
      onScheduleTrigger: function(handler) {
        if (typeof handler !== "function") throw new TypeError("onScheduleTrigger 需要函数");
        window.__kite_scheduleHandler = handler;
      }
    }`
	realAuth := `{
      getStatus: async function(service) { return await request("/api/auth/status?service=" + enc(String(service || "gitlab"))); },
      startOAuth: async function(service) {
        const r = await request("/api/auth/oauth/start", { method: "POST", body: { service: String(service || "gitlab") } });
        return !!(r && r.ok);
      },
      logout: async function(service) {
        await request("/api/auth/logout", { method: "POST", body: { service: String(service || "gitlab") } });
        return true;
      }
    }`
	realCommands := `{
      registerCommand: async function(namespace, label, hint) {
        const r = await request("/api/commands/register", { method: "POST", body: { namespace: String(namespace || ""), label: String(label || namespace || ""), hint: String(hint || "") } });
        return r && r.namespace ? r.namespace : String(namespace || "");
      },
      onCommand: function(namespace, handler) {
        if (typeof handler !== "function") throw new TypeError("onCommand 需要函数");
        if (!window.__commandHandlers) window.__commandHandlers = {};
        window.__commandHandlers[String(namespace)] = handler;
      },
      onCommandAction: function(namespace, handler) {
        if (typeof handler !== "function") throw new TypeError("onCommandAction 需要函数");
        if (!window.__commandActionHandlers) window.__commandActionHandlers = {};
        window.__commandActionHandlers[String(namespace)] = handler;
      }
    }`
	realNotify := `async function(msg) {
      const body = typeof msg === "string" ? { title: "Kite 通知", body: msg } : (msg || {});
      await request("/api/notification", { method: "POST", body: body });
      return true;
    }`
	realClipboard := `async function() { const r = await request("/api/clipboard"); return r.text; }`

	choose := func(ok bool, real, stub string) string {
		if ok {
			return real
		}
		return stub
	}

	js := `(function () {
  if (window.kite && window.kite.__kiteBridge) return;
  const CFG = ` + string(cfgJSON) + `;
  window.__commandHandlers = window.__commandHandlers || {};
  window.__commandActionHandlers = window.__commandActionHandlers || {};
  function enc(s) { return encodeURIComponent(s); }
  function request(path, opts) {
    opts = opts || {};
    const headers = { "X-Kite-Token": CFG.token };
    let body;
    if (Object.prototype.hasOwnProperty.call(opts, "body")) {
      headers["Content-Type"] = "application/json";
      body = JSON.stringify(opts.body);
    }
    return fetch(path, { method: opts.method || (body !== undefined ? "POST" : "GET"), headers: headers, body: body }).then(function (res) {
      return Promise.resolve().then(function () {
        if (!res.ok) {
          return res.json().catch(function () { return null; }).then(function (data) {
            const err = new Error((data && data.error) || ("请求失败：" + res.status));
            err.status = res.status;
            err.data = data;
            if (data && data.conflict) err.conflict = true;
            throw err;
          });
        }
        if (res.status === 204) return null;
        return res.json();
      });
    });
  }
  function safeRel(rel) {
    let s = String(rel == null ? "" : rel);
    if (!s || s.indexOf("\u0000") >= 0) throw new Error("路径不能为空或包含非法字符");
    s = s.replace(/\\/g, "/");
    if (s.charAt(0) === "/" || /^[A-Za-z]:/.test(s)) throw new Error("不允许绝对路径");
    const parts = [];
    const segs = s.split("/");
    for (let i = 0; i < segs.length; i++) {
      const seg = segs[i];
      if (seg === "" || seg === ".") continue;
      if (seg === "..") throw new Error("路径不能包含 ..");
      if (seg.indexOf(":") >= 0) throw new Error("路径包含非法字符");
      parts.push(seg);
    }
    if (!parts.length) throw new Error("路径不能为空");
    return parts.join(CFG.sep === "\\" ? "\\" : "/");
  }
  function joinBase(base, rel) {
    return String(base).replace(/[\\/]+$/, "") + CFG.sep + safeRel(rel);
  }

  const storage = ` + choose(has("storage"), realStorage, stubStorage) + `;
  const db = ` + choose(has("storage"), realDB, stubDB) + `;
  const dataFs = ` + choose(has("storage"), realFS, stubFS) + `;
  const paths = ` + choose(has("storage"), realPaths, stubPaths) + `;
  const schedule = ` + choose(has("schedule"), realSchedule, stubSchedule) + `;
  const auth = ` + choose(has("auth"), realAuth, stubAuth) + `;
  const commands = ` + choose(has("commands"), realCommands, stubCommands) + `;
  const showNotification = ` + choose(has("notification"), realNotify, stubNotify) + `;
  const getClipboard = ` + choose(has("clipboard"), realClipboard, stubClipboard) + `;
  const runtime = ` + runtimeBridgeJS() + `;

  window.kite = Object.freeze({
    __kiteBridge: true,
    storage: Object.freeze(storage),
    db: Object.freeze(db),
    dataFs: Object.freeze(dataFs),
    paths: Object.freeze(paths),
    registerCommand: commands.registerCommand,
    onCommand: commands.onCommand,
    onCommandAction: commands.onCommandAction,
    requestSchedule: schedule.requestSchedule,
    removeSchedule: schedule.removeSchedule,
    onScheduleTrigger: schedule.onScheduleTrigger,
    auth: Object.freeze(auth),
    showNotification: showNotification,
    getClipboard: getClipboard,
    http: runtime.http,
    sse: runtime.sse,
    ws: runtime.ws,
    ssh: runtime.ssh,
    agent: runtime.agent,
    secrets: runtime.secrets,
    fs: runtime.fs,
    oauth: runtime.oauth,
    socket: runtime.socket,
    capabilities: runtime.capabilities,
    __agentToolReady: runtime.__agentToolReady,
    __kiteBridgeVersion: 3,
    __scheduleHandlerReady: function () { return typeof window.__kite_scheduleHandler === "function"; },
    __commandHandlerReady: function (ns) { return !!(window.__commandHandlers && typeof window.__commandHandlers[ns] === "function"); }
  });

  window.__kite_dispatchSchedule = async function (code, payload) {
    const handler = window.__kite_scheduleHandler;
    if (typeof handler !== "function") throw new Error("no schedule handler registered");
    return await handler({ code: code, payload: payload });
  };
  window.__kite_dispatchCommand = async function (namespace, query) {
    const handler = window.__commandHandlers && window.__commandHandlers[namespace];
    if (typeof handler !== "function") throw new Error("no handler for command: " + namespace);
    return await handler(query);
  };
  window.__kite_dispatchCommandAction = async function (namespace, query, itemId, action) {
    const handler = window.__commandActionHandlers && window.__commandActionHandlers[namespace];
    if (typeof handler !== "function") throw new Error("no action handler for command: " + namespace);
    return await handler({ namespace: namespace, query: query, itemId: itemId, action: action });
  };
})();`
	return js
}
