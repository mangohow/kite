# 桥接与 HTTP API 参考

## 页面加载与 token

插件窗口由宿主以独立来源加载：

```
http://127.0.0.1:<随机端口>/plugins/<id>/index.html#token=<plugin-token>
```

- token 位于 `#` fragment，不发送给服务器、不出现在 Referer。
- 所有 `/api/*` 请求必须带 `X-Kite-Token: <token>`（或使用宿主注入的 `window.utools`）。
- 每个插件独占 `127.0.0.1:<端口>` 来源，`localStorage` / `sessionStorage` / `IndexedDB` 与其他插件隔离。
- 严格 CSP：脚本仅本地 `.js`（禁止内联脚本 / `onclick=` / `eval`）；禁止外链 CDN；不能直连外网，联网能力由宿主 API 提供。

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

## window.utools 桥接（真实插件窗口 / 隐藏调度窗口）

`--serve` 模式的普通浏览器里没有 `window.utools`，此时使用 `api()`；真实 Kite 窗口中两种方式都可用。桥接按 `plugin.json` 的 `permissions` 裁剪，Go 侧仍会强制鉴权。

```js
// 键值存储（JSON 值；单值 ≤ 1MB；key 不存在返回 null）
await utools.storage.setItem(key, value);
const value = await utools.storage.getItem(key);
await utools.storage.removeItem(key);

// 乐观并发文档（_rev CAS；冲突时 err.conflict = true）
await utools.db.put({ _id: "doc-1", text: "hello" });       // 新建（无 _rev）
await utools.db.put({ _id: "doc-1", _rev: "1", text: "hi" }); // 更新必须带当前 _rev
const doc = await utools.db.get("doc-1");
await utools.db.remove({ _id: "doc-1", _rev: "2" });

// 插件 data/ 目录内文件（相对路径，单文件 ≤ 8MB，data.db* 为保留名）
await utools.dataFs.writeFile("notes/a.txt", "content");
const text = await utools.dataFs.readFile("notes/a.txt");
utools.paths.getTmpPath("preview.png");   // 同步返回 tmp/ 下安全绝对路径（启动时清理）
utools.paths.getCachePath("cache.bin");   // 同步返回 cache/ 下安全绝对路径

// 后台任务（schedule）
const code = await utools.requestSchedule({ code: "refresh", interval: 60_000, payload: {}, mode: "both" });
utools.onScheduleTrigger(async ({ code, payload }) => { /* resolve=success, throw=failure */ });
await utools.removeSchedule("refresh");

// 命令（commands）
await utools.registerCommand("notes", "笔记搜索", "输入笔记关键词");
utools.onCommand("notes", async (query) => ({ items: [], message: "" }));
utools.onCommandAction("notes", async ({ namespace, query, itemId, action }) => ({ ok: true }));

// 其他（按权限）
utools.auth.getStatus("gitlab");   // / startOAuth / logout
utools.showNotification({ title: "完成", body: "…" }); // 需要 notification
utools.getClipboard();             // 需要 clipboard
```

后台任务 `code`：字母数字开头，可含 `_ . : -`，≤ 64；触发规则 `cron`（5/6 字段）或 `interval`（毫秒 ≥ 50）或 `oneShot`（Unix 毫秒）三选一；`mode`：`host`（仅活跃窗口）/ `launch`（无活跃窗口时拉起隐藏页）/ `both`（默认）。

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
// 流式：SSE；见 docs/PLUGIN_DEV.md「调用宿主大模型」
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
