# 桥接与 HTTP API 参考

## 页面加载与 token

插件页面由 Kite 客户端以独立来源加载：

```
http://127.0.0.1:<随机端口>/plugins/<id>/index.html#token=<plugin-token>
```

- token 位于 `#` fragment，不发送给服务器、不出现在 Referer。
- 所有 `/api/*` 请求必须带 `X-Kite-Token: <token>`（或使用 Kite 注入的 `window.kite`）。
- 每个插件独占 `127.0.0.1:<端口>` 来源，`localStorage` / `sessionStorage` / `IndexedDB` 与其他插件隔离。
- 严格 CSP：脚本仅本地 `.js`（禁止内联脚本 / `onclick=` / `eval`）；禁止外链 CDN；不能直连外网，联网能力由 Kite API 提供。

```js
const TOKEN =
  new URLSearchParams(location.hash.slice(1)).get("token") ||
  new URLSearchParams(location.search).get("token") || "";

async function api(path, body, method = body ? "POST" : "GET") {
  const res = await fetch(path, {
    method,
    headers: { "X-Kite-Token": TOKEN, ...(body ? { "Content-Type": "application/json" } : {}) },
    body: body ? JSON.stringify(body) : undefined,
  });
  const data = await res.json().catch(() => null);
  if (!res.ok) throw new Error(data?.error || `请求失败 ${res.status}`);
  return data;
}
```

## window.kite 桥接（真实插件窗口 / 隐藏调度窗口）

`--serve` 模式的普通浏览器里没有 `window.kite`，此时使用 `api()`；真实 Kite 窗口中两种方式都可用。桥接按 `plugin.json` 的 `permissions` 裁剪，Kite 客户端接口仍会强制鉴权。

```js
// 键值存储（JSON 值；单值 ≤ 1MB；key 不存在返回 null）
await kite.storage.setItem(key, value);
const value = await kite.storage.getItem(key);
await kite.storage.removeItem(key);

// 乐观并发文档（_rev CAS；冲突时 err.conflict = true）
await kite.db.put({ _id: "doc-1", text: "hello" });       // 新建（无 _rev）
await kite.db.put({ _id: "doc-1", _rev: "1", text: "hi" }); // 更新必须带当前 _rev
const doc = await kite.db.get("doc-1");
await kite.db.remove({ _id: "doc-1", _rev: "2" });

// 插件 data/ 目录内文件（相对路径，单文件 ≤ 8MB，data.db* 为保留名）
await kite.dataFs.writeFile("notes/a.txt", "content");
const text = await kite.dataFs.readFile("notes/a.txt");
kite.paths.getTmpPath("preview.png");   // 同步返回 tmp/ 下安全绝对路径（启动时清理）
kite.paths.getCachePath("cache.bin");   // 同步返回 cache/ 下安全绝对路径

// 后台任务（schedule）
const code = await kite.requestSchedule({ code: "refresh", interval: 60_000, payload: {}, mode: "both" });
kite.onScheduleTrigger(async ({ code, payload }) => { /* resolve=success, throw=failure */ });
await kite.removeSchedule("refresh");

// 命令（commands）
await kite.registerCommand("notes", "笔记搜索", "输入笔记关键词");
kite.onCommand("notes", async (query) => ({ items: [], message: "" }));
kite.onCommandAction("notes", async ({ namespace, query, itemId, action }) => ({ ok: true }));

// 其他（按权限）
kite.auth.getStatus("gitlab");   // / startOAuth / logout
kite.showNotification({ title: "完成", body: "…" }); // 需要 notification
kite.getClipboard();             // 需要 clipboard
```

后台任务 `code`：字母数字开头，可含 `_ . : -`，≤ 64；触发规则 `cron`（5/6 字段）或 `interval`（毫秒 ≥ 50）或 `oneShot`（Unix 毫秒）三选一；`mode`：`host`（仅活跃窗口）/ `launch`（无活跃窗口时在后台拉起页面执行）/ `both`（默认）。

## 常用 HTTP 接口

### 剪贴板与系统能力

| 接口 | 说明 | 权限 |
|---|---|---|
| `GET /api/clipboard` | `{text}` 读取剪贴板 | `clipboard` |
| `POST /api/clipboard {text}` | 写入剪贴板 | `clipboard` |
| `POST /api/notification {title, body, silent?}` | 发送通知 | `notification` |
| `POST /api/shell/open-external {url}` | 用默认程序打开 http(s)/mailto | `shell` |
| `POST /api/dialog/open {title?, directory?, multiple?, filters?}` | 文件 / 目录选择 → `{paths}` | `dialog` |
| `POST /api/plugin/open-self` | 打开 / 聚焦当前插件自己的窗口 | 无（仅插件 token） |

### 存储与设置

| 接口 | 说明 | 权限 |
|---|---|---|
| `GET /api/kv/{key}` → `{exists, value}`；`POST /api/kv/{key} {value}`；`DELETE /api/kv/{key}`；`GET /api/kv` → `{keys}` | 旧版轻量 KV（保留兼容） | 默认 |
| `GET /api/plugin/settings` → `{settings, secretsSet}`；`POST /api/plugin/settings {values}` | 插件自身设置（按 schema 校验） | 无 |
| `POST /api/commands/register {namespace,label,hint,keywords?,match?,authService?}` | 运行时注册命令（静态声明用 `registryCommands`） | `commands` |
| `POST /api/schedule/register` / `POST /api/schedule/remove` | 后台任务注册 / 取消 | `schedule` |
| `/api/storage/kv`、`/api/storage/doc`、`/api/storage/fs/*`、`/api/storage/path` | 私有存储 HTTP 等价接口 | `storage` |

### 大模型（`llm`）

```js
const { models, defaultId } = await api("/api/llm/models"); // 只暴露 id / 名称 / 模型名，不含 Key / Base URL
const r = await api("/api/llm/chat", { modelId: defaultId, messages: [{ role: "user", content: "你好" }] });
// 返回示例：{ content, model, profileId, profileName, usage? }
```

### 错误语义

- 未授权 / 被拒绝：HTTP 403 `{"error":"插件 X 尚未获得权限授权"}`（或「权限已被拒绝…」）。
- 未声明 scope：HTTP 403 `{"error":"插件 X 未声明 <scope> 权限"}`。
- 插件命令需要 OAuth 且未授权：返回 401 / `{authRequired: "<service>", authExpired?}`，启动器会显示授权入口。
- 所有失败响应体都是 `{ "error": "中文说明" }`，前端应把 `error` 展示给用户而不是静默吞掉。

## 典型版本检查写法

```js
try {
  const list = await api("/api/kv");
  // ...
} catch (e) {
  if (String(e.message).includes("授权")) {
    document.body.innerHTML = "<p>请先在插件管理中允许本插件的权限后刷新。</p>";
  } else {
    throw e;
  }
}
```

## 运行时网络与 Agent 能力（0.18+）

详细示例见官网开发者文档「运行时扩展能力」；桥接对象均可通过 `window.kite.capabilities` 检测。

```js
// HTTP/HTTPS + SSE（scope: http）
const res = await kite.http.fetch("https://api.example.com/items", { method: "GET", headers: { "X-Test": "1" } });
const data = await res.json();
const meta = await kite.http.request("https://api.example.com/echo", { method: "POST", body: "hi" });
await kite.http.download("https://example.com/report.pdf", "downloads/report.pdf");
const sse = kite.sse.connect("https://example.com/events", { onEvent(ev) {}, onError(e) {}, autoReconnect: true });
sse.close();

// WebSocket（scope: websocket）
const ws = await kite.ws.connect("wss://example.com/socket", { headers: {}, onMessage(ev) { ev.data; ev.binary; } });
ws.send("text or Uint8Array"); ws.close();

// SSH / SFTP（scope: ssh）
const sess = await kite.ssh.connect({ host: "10.0.0.8", port: 22, username: "ops", passwordRef: "settings:sshPassword", hostKeyPolicy: "ask" });
// 首次返回 host_key_unknown（err.code + err.fingerprint），确认后带 trustFingerprint 重试
const out = await kite.ssh.exec(sess, "uptime", { onStdout(t) {}, onStderr(t) {}, timeoutMs: 30000 }); // {exitCode,stdout,stderr}
const term = await kite.ssh.openShell(sess, { cols: 120, rows: 32 }); term.onData((t) => {}); term.write("ls\r"); term.resize(140, 40); term.close();
await kite.ssh.sftp.mkdir(sess, "/tmp/work", { recursive: true });
await kite.ssh.sftp.writeText(sess, "/tmp/work/a.txt", "hello");
const files = await kite.ssh.sftp.list(sess, "/tmp/work");
const bytes = await kite.ssh.sftp.download(sess, "/tmp/work/a.txt"); // Uint8Array
await kite.ssh.sftp.upload(sess, "/tmp/work/b.bin", bytes);
// 端口转发：直连通道（流通道复用，双向二进制）与 127.0.0.1 本地回环转发
const tun = await kite.ssh.forward(sess, { host: "127.0.0.1", port: 6379 });
tun.onData((buf) => {}); tun.write(new Uint8Array([1, 2])); tun.end();
const lf = await kite.ssh.localForward(sess, { host: "127.0.0.1", port: 6379, listenPort: 0 }); // { id, listen, target, stop() }
await lf.stop();
// 跳板机：connect 时传 jump: {host, port, username, ...} 或 jumpSessionId 复用已有会话
const inner = await kite.ssh.connect({ host: "10.0.0.5", username: "ops", passwordRef: "settings:sshPassword", hostKeyPolicy: "ask",
  jump: { host: "jump.example.com", port: 22, username: "ops", passwordRef: "settings:jumpPassword", hostKeyPolicy: "accept-new" } });
await kite.ssh.close(sess);
await kite.ssh.close(inner);

// Agent（scope: agent）
kite.agent.onToolCall("lookup", async (args, ctx) => ({ content: "结果文本" }));
const session = await kite.agent.createSession({ model: "", system: "你是运维助手" });
const run = kite.agent.run(session.id, "帮我分析磁盘使用率", {
  onEvent(ev) { /* message.delta / tool.call / tool.result / context.compressed / message.completed / run.error */ },
});
const final = await run.result; // { content, finishReason }
run.cancel();
await kite.agent.compress(session.id);
```

- Agent 上下文窗口、压缩触发比例、最大步数、工具结果最大字符数在 Kite「设置 → Agent」统一配置，对所有插件生效（`GET/POST /api/agent/settings` 仅宿主 token 可用）。
- Agent 采用流式请求：`message.delta` 按文本增量多次推送；若上游不返回 SSE 会自动兼容 JSON 响应。
- 工具结果超过上限会被截断并保存为工件；运行时自动提供内置工具 `runtime__read_artifact`（参数 `artifactId` / `offset` / `limit`）供模型分页读取完整结果，插件无需实现。
- `kite.agent.run` 事件与返回：`run.started` / `message.delta` / `tool.call` / `tool.result` / `context.compressed` / `message.completed` / `run.completed` / `run.error`。
- `kite.ssh.connect` 使用 `passwordRef` / `privateKeyRef` / `passphraseRef` 引用插件设置中的 `password` 字段（如 `"settings:sshPassword"`），不需要把明文写进页面代码。
- HTTP 代理只允许 `http://` / `https://`；WebSocket 只允许 `ws://` / `wss://`；插件 token 不会被转发到上游。

## 文件系统、OAuth、凭据库与原始 Socket（0.18+，M4）

```js
// 凭据库（scope: secrets）——值加密落盘，仅本插件可见
await kite.secrets.set("apiToken", "sk-...");
const token = await kite.secrets.get("apiToken");
const keys = await kite.secrets.list();      // [{key, createdAt, updatedAt}]
await kite.secrets.remove("apiToken");
// SSH/SFTP 连接可用 passwordRef / privateKeyRef: "secrets:apiToken" 或 "vault:apiToken"

// 文件系统（scope: filesystem）——必须先由用户通过系统对话框授权目录/文件
const grants = await kite.fs.pick({ mode: "directory", access: "write", title: "选择项目目录" });
const grantId = grants[0].grantId;
const entries = await kite.fs.list(grantId, ".", { recursive: true }); // [{name,path,size,mode,isDir}]
await kite.fs.writeText(grantId, "notes/todo.txt", "hello");            // 自动创建父目录
const text = await kite.fs.readText(grantId, "notes/todo.txt");
const bytes = await kite.fs.readBytes(grantId, "assets/logo.png");
await kite.fs.upload(grantId, "assets/logo.png", bytes);                // 大文件流式上传（≤512MB）
await kite.fs.download(grantId, "assets/logo.png");                     // Uint8Array
await kite.fs.mkdir(grantId, "src", { recursive: true });
await kite.fs.rename(grantId, "notes/todo.txt", "notes/done.txt");
await kite.fs.remove(grantId, "notes/done.txt", { permanent: false });  // 默认移入宿主回收目录
const watch = await kite.fs.watch(grantId, ".", { recursive: true, onEvent(ev) { ev.event; ev.path; } });
watch.close();
await kite.fs.revoke(grantId);                                           // 撤销授权并自动关闭 watcher
// 只接受 grantId + 相对路径；绝对路径、.. 与符号链接逃逸会被拒绝；read 授权不能写入

// 通用 OAuth 2.0 / OIDC（scope: oauth）——PKCE + 127.0.0.1 回环回调
const auth = await kite.oauth.authorize({
  provider: "github", authorizationUrl: "https://github.com/login/oauth/authorize",
  tokenUrl: "https://github.com/login/oauth/access_token", userinfoUrl: "https://api.github.com/user",
  clientId: "...", clientSecretRef: "settings:clientSecret",
  scopes: ["repo", "read:user"], allowedHosts: ["api.github.com", "github.com"], pkce: true,
}); // { provider, status, authorized, account, expiresAt, scopes } —— 不返回原始令牌
const st = await kite.oauth.status("github");   // { authorized, expired, account, expiresAt }
// 声明 oauth 权限后，HTTP 请求可直接注入令牌（不会发给未授权主机）：
const me = await kite.http.fetch("https://api.github.com/user", { auth: "oauth:github" });
await kite.oauth.refresh("github");             // 过期时 HTTP 请求也会自动刷新并重试 401 一次
await kite.oauth.logout("github");

// 原始 TCP / UDP / TLS（scope: socket）——仅出站，二进制帧为 Uint8Array
const tcp = await kite.socket.connect({ host: "10.0.0.5", port: 9000 });
tcp.onData((buf) => { /* Uint8Array */ });
tcp.write(new Uint8Array([1, 2, 3])); tcp.write("text");
tcp.end();
const udp = await kite.socket.udp({ host: "1.1.1.1", port: 53 });
udp.onMessage((buf) => {});
udp.send("ping");
```

- 说明：Kite **不提供** `process` 权限或任何子进程 API，插件不能启动本地命令；远程命令请走 `kite.ssh`。
- `kite.fs` 写入授权才能写/删/改名；`remove` 默认把文件移入宿主回收目录，`permanent: true` 才直接删除。
- 参考实现：官方 SSH Manager 插件（`ssh-manager` 0.1.0）使用 `kite.ssh` / `secrets` / `filesystem` / `commands` 实现了多标签终端、跳板机、SFTP 与传输队列，可从官网插件市场下载 zip 参考。
- `kite.oauth.authorize` 的 `clientSecret` 可内联或使用 `clientSecretRef: "settings:<key>"`；令牌保存在宿主凭据库，页面只能查询状态。
- `kite.socket` TCP 支持 `tls: true`、`serverName`、`insecureSkipVerify`、`caPem`；连接失败回调 `onError`。
