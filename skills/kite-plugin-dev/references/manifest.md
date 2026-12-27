# plugin.json 字段参考

`plugin.json` 必须在插件目录 / zip 的根目录，UTF-8 JSON 对象，不超过 1 MB。未知字段会被保留；官网市场只读取下列公开字段，其余交给 Kite 客户端。

## 顶层字段

| 字段 | 必填 | 说明 |
|---|---|---|
| `id` | 是 | 插件唯一 id：`^[a-z0-9][a-z0-9._-]{0,63}$`。同时是目录名、市场 id、数据隔离与授权键。首次通过官网审核后归上传账号所有。 |
| `name` | 是 | 展示名称，1–100 字符。 |
| `version` | 是 | 语义化版本 `x.y.z`（可带 `-beta.1` / `+build`）。同一插件下版本号唯一，发布后不能复用；改代码重新发布必须提升版本。 |
| `description` | 否 | 简介，≤ 2000 字符。市场卡片与审核队列展示。 |
| `author` | 否 | 作者名，≤ 100 字符；留空时市场显示上传者显示名。 |
| `homepage` | 否 | 主页 / 文档地址，必须是 `http://` 或 `https://` 完整 URL，≤ 500 字符。 |
| `icon` | 否 | 包内相对路径（如 `assets/icon.png`），只允许 `svg / png / jpg / jpeg / webp`；文件必须存在且 ≤ 128 KB。PNG/JPEG/WebP 会校验文件头并作为市场卡片图标；SVG 仅客户端使用。 |
| `category` | 否 | 官网市场分类：`dev` / `efficiency` / `integration` / `other`（小写字母数字 `_ -`，≤ 25）。 |
| `minAppVersion` | 强烈建议 | 最低 Kite 版本 `x.y.z`（新插件填当前版本如 `0.18.0`）。市场 registry 携带该字段，低版本客户端提示不兼容。 |
| `permissions` | 否 | 需要访问的 API scope 数组（≤ 32 项，自动去重）。见下方 scope 表。 |
| `commands` | 否 | 启动器普通搜索命中的命令：`{id,title,subtitle,keywords}`。 |
| `registryCommands` | 否 | `>` 命令：`{namespace,label,hint,keywords?,authService?,match?}`；需要 `commands` 权限。`namespace` 规则 `^[a-z0-9][a-z0-9._-]{0,31}$`。 |
| `agentTools` | 否 | Agent 工具声明（最多 32 项，需要 `agent` 权限）：`{name,description,inputSchema?}`；`name` 规则 `^[a-zA-Z0-9][a-zA-Z0-9_-]{0,47}$`，描述 1–500 字，`inputSchema` 最大 16KB；实际处理器在页面用 `kite.agent.onToolCall(name, fn)` 绑定。 |
| `settings` | 否 | 管理页「设置」弹窗表单字段，见下。 |

## permissions scope（Kite 能力）

| scope | 能做什么 |
|---|---|
| `storage` | 插件独立私有存储：`window.kite.storage` / `kite.db` / `kite.dataFs` 与 `/api/storage/*` |
| `kv` | `/api/kv/*`（默认授予，可不声明；新插件建议改用 `storage`） |
| `clipboard` | 读写系统剪贴板：`GET/POST /api/clipboard`、`kite.getClipboard()` |
| `notification` | 系统通知：`POST /api/notification`、`kite.showNotification` |
| `shell` | 用默认程序打开链接：`POST /api/shell/open-external {url}` |
| `dialog` | 选择文件 / 文件夹：`POST /api/dialog/open {title,directory,multiple,filters}` → `{paths}` |
| `schedule` | 后台定时任务：`kite.requestSchedule` / `removeSchedule` / `onScheduleTrigger` |
| `commands` | `>` 命令：`registryCommands`、`kite.registerCommand` / `onCommand` / `onCommandAction` |
| `auth` | 第三方 OAuth 状态与流程：`/api/auth/status`、`kite.auth.*` |
| `llm` | 调用 Kite 配置的大模型：`GET /api/llm/models`、`POST /api/llm/chat`（拿不到 Key / Base URL） |
| `files` | `/api/files/test` 文件搜索通道自检 |
| `http` | 外部 HTTP/HTTPS 请求、流式响应、SSE、下载到插件 `data/`（`kite.http` / `kite.sse`） |
| `websocket` | 外部 WebSocket/WSS 连接与文本/二进制收发（`kite.ws`） |
| `ssh` | SSH 会话、exec / 交互终端、SFTP 读写与列目录、known_hosts 主机校验、端口转发 / 127.0.0.1 本地转发与跳板机（`kite.ssh`） |
| `agent` | 多轮 Agent 会话、流式事件、工具调用；`plugin.json` 的 `agentTools` 声明可被模型调用的工具（`kite.agent`） |
| `filesystem` | 用户通过系统对话框选择的文件/目录授权（grantId）：列目录、读写、上传下载、监听变更（`kite.fs`） |
| `oauth` | 通用 OAuth 2.0 / OIDC（PKCE + 回环回调）：令牌由 Kite 保管，`kite.http` 用 `auth: "oauth:<provider>"` 自动注入（`kite.oauth`） |
| `secrets` | 插件专属加密凭据库：保存 / 读取 / 删除密钥令牌（`kite.secrets`），也可被 `secrets:<key>` / `vault:<key>` 引用 |
| `socket` | 原始 TCP / UDP / TLS 出站连接（`kite.socket`），每插件最多 16 个并发连接 |
| `mysql` / `redis` / `docker` / `gitlab` | 使用 Kite 客户端提供的对应协议 API（一般出厂插件才需要） |

> Kite **不提供本地子进程能力**：没有 `process` scope，插件不能启动任何本地进程或命令（需要远程执行命令请使用 `ssh`）。
>
> 仅 Kite 内置页面可用的接口 `/api/plugins/*`、`/api/market/*`、`/api/appearance`、`/api/update/*` 对插件 token 一律 403。`/api/plugin/open-self` 与 `/api/plugin/settings` 不需要额外 scope，只对插件自身 token 开放。

## settings[] 字段

```json
{
  "settings": [
    { "key": "greeting", "label": "问候语", "type": "string", "default": "你好" },
    { "key": "apiKey", "label": "API Key", "type": "password", "description": "加密保存，不回显" },
    { "key": "mode", "label": "模式", "type": "select", "default": "fast",
      "options": [{ "label": "快速", "value": "fast" }, { "label": "精确", "value": "exact" }] }
  ]
}
```

支持 `type`：`string`、`text`（多行）、`number`、`boolean`、`select`（`options: [{label, value}]`）、`password`。

- `key` 在插件内唯一；`default` 用于未保存时的有效值。
- `password` 值以密文保存；`GET /api/plugin/settings` 返回 `secretsSet` 而不回显；`POST` 时留空表示保持原值。
- 读取 / 保存：
  ```js
  const { settings } = await api("/api/plugin/settings");
  await api("/api/plugin/settings", { values: { greeting: "晚上好" } });
  ```

## 命名与保留项

- `id`、`namespace` 不要与内置 `file`、`dir`、`clip`、`win` 或其它插件冲突；冲突时注册会失败。
- 包内不能有 `.install.json`、以 `.` 开头的隐藏文件 / 目录、`node_modules`（打包时跳过）。
- 不允许符号链接、加密 zip 条目、`..`、绝对路径、反斜杠。
