# Kite 插件开发指南

插件是一个**独立的目录**，放在 `%APPDATA%\kite\plugins\<id>\`（或通过插件管理页安装 zip）。
Kite 监听该目录（fsnotify，约 350ms 防抖）：新增 / 修改 / 删除插件目录或文件后**自动热加载**，无需重启；
已打开的插件窗口会刷新，被删除或被禁用的插件窗口会关闭。

## 目录结构

```
%APPDATA%\kite\plugins\my-plugin\
├── plugin.json      # 清单（必须，位于根目录）
├── index.html       # 入口页（任意前端技术栈的静态产物都可）
├── app.js
└── style.css
```

## 快速开始：脚手架

```sh
kite plugin new my-plugin
```

会在当前目录生成 `my-plugin/`（含 `plugin.json`、`index.html`、`style.css`、`app.js`），骨架已带：

- token 鉴权与 `api()` 调用助手；
- 一个示例设置项 `greeting` 与读取它的代码；
- KV 读写示例、独立 origin 说明；
- 一条可在启动器里搜索到的 `open` 命令；
- **开箱可用的 `>` 命令结果列表**：`permissions` 含 `commands`，`registryCommands` 声明命名空间 `<id>`，`app.js` 已写好 `utools.onCommand`（返回带图标 / 标题 / 小字 / 按钮的 items）与 `utools.onCommandAction`（处理默认动作与 `copy` / `keepOpen`）；调用快捷键唤出启动器输入 `><id>:hello` 即可看到效果——**新增插件全程不需要修改 Go 代码**。

id 只能是小写字母 / 数字 / `.` `_` `-`；目标目录已存在且非空时会拒绝覆盖。生成后在「插件管理 → 本地开发绑定」把它指向该目录即可边改边调（也可以用 `kite --serve` 直接在浏览器里打开）。

## plugin.json

```json
{
  "id": "my-plugin",
  "name": "我的插件",
  "version": "0.1.0",
  "description": "一句话说明",
  "author": "you",
  "icon": "icon.svg",
  "homepage": "https://github.com/you/my-plugin",
  "minAppVersion": "0.5.0",
  "permissions": ["mysql", "llm", "clipboard"],
  "commands": [
    { "id": "open", "title": "我的插件", "subtitle": "在启动器里显示的一行", "keywords": "demo 示例" }
  ],
  "registryCommands": [
    { "namespace": "notes", "label": "笔记搜索", "hint": "输入笔记关键词", "keywords": ["notes", "note"], "authService": "" }
  ],
  "settings": [
    { "key": "greeting", "label": "问候语", "type": "string", "default": "你好" },
    { "key": "apiKey", "label": "API Key", "type": "password", "description": "加密保存，不回显" }
  ]
}
```

- `id`：小写字母 / 数字 / `.` `_` `-`，同时是目录名与数据隔离键。
- `permissions`：需要访问的 API scope（见下表）。没声明的 scope 会返回 403；`kv`（插件独立存储）无需声明即可用。
- `commands`：启动器命令，出现在「插件」分组。
- `registryCommands`：向 `>` 命令系统声明的命令（需要 `commands` 权限）。`namespace` 需符合 `^[a-z0-9][a-z0-9._-]{0,31}$`；可选 `keywords`（关键词直达）、`hint`（参数提示）、`authService`（未授权时宿主自动把候选项装饰为「授权 X」并返回 `authRequired`）、`match`（`MatchRule` 内容感知）。宿主在启动 / 热重载 / 启用禁用时自动同步（持久化到 `plugin_commands`，`Source` 为 `plugin:<id>`），实际执行由插件页 `window.utools.onCommand(namespace, handler)` 提供（活跃页优先，无活跃页时拉起隐藏页）。
- `icon`：插件目录内图标文件路径（svg / png / jpg / webp），显示在启动器、管理页与授权页。
- `homepage`：插件主页 / 文档地址，管理页可一键在浏览器中打开。
- `minAppVersion`：要求的 Kite 最低版本（如 `0.5.0`）；当前版本低于它时插件不加载、不能打开。**通过插件市场发布的插件请务必声明**（六款出厂插件均为 `"0.16.0"`）：`marketbuild` 会把它写入 registry 条目，宿主版本过低时管理页会标记不兼容并禁止安装。
- `settings[]`：声明插件配置项，管理页自动渲染设置表单（详见下文「插件设置」）。

## 页面如何调用 API

打开插件时 Kite 会用本地 URL 加载 `index.html`，并附带该插件专属的 `token`：

```
http://127.0.0.1:<随机端口>/plugins/<id>/index.html#token=<plugin-token>
```

token 放在 URL fragment（`#` 之后），不会发送到服务器，也不会出现在 Referer 里。
所有 `/api/*` 请求都必须带请求头 `X-Kite-Token: <token>`：

> **独立 origin**：宿主给每个插件分配一个独立的 `127.0.0.1:<端口>` 来源。浏览器的同源策略因此天然隔离了 `localStorage` / `sessionStorage` / `IndexedDB`，插件之间互不可见，也不再和宿主页面共享存储。
>
> 业务代码对宿主 API 的 `fetch` 用相对路径（如 `/api/kv/note`）即可——插件页与 API 同源。

```js
const TOKEN =
  new URLSearchParams(location.hash.slice(1)).get("token") ||
  new URLSearchParams(location.search).get("token") ||
  "";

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

### 权限知情同意

`plugin.json` 里的 `permissions` 不只是声明，还会在**首次打开（或权限列表变化）时弹窗让用户逐项确认**；用户允许后才写入 `approvedPlugins`，之后插件 token 才能调用对应 scope 的接口。没声明权限的插件（只用自己的 KV）不需要授权。

- 未授权 / 被拒绝时，插件 token 调用任何 `/api/*` 都会得到 `403 {"error":"插件 X 尚未获得权限授权"}`（或「权限已被拒绝…」）。
- 因此页面启动时的 `loadConns()` 之类请求要处理错误并给出可读提示；用户从管理页重新授权后刷新即可。
- 新增 scope 时请同步在宿主 `permissionInfo()` 里补上中文说明（否则显示为通用描述）。

### 页面安全约束（CSP）

插件页面响应带严格 CSP：`default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'`。这表示：

- 脚本必须放在本地 `.js` 文件里，不能用内联 `<script>`、`onclick=`、`eval` 外链脚本或在页面里写 `javascript:`；
- 不能引用 CDN 上的字体 / 样式 / 图片；需要图标请内联 SVG 或 `data:` 图片；
- 只能向同源（宿主 API）发请求，不能直接 `fetch` 第三方接口（需要联网能力应由宿主新增 API 并声明权限）。

### 权限 scope 一览

| scope | 接口 | 说明 |
|---|---|---|
| `mysql` | `/api/mysql/*` | MySQL 连接、库表、查询、DDL、AI 生成 |
| `redis` | `/api/redis/*` | Redis 连接（单机 / 哨兵 / 集群）、DB 概览、SCAN、Key 详情（分页 / 分段 / 消费组）、结构化编辑、INFO / 慢查询、命令台 |
| `docker` | `/api/docker/*` | Docker 连接（SSH / TCP·TLS）、概览、容器 / 镜像 / 数据卷 / 网络、日志 / 监控 / exec |
| `llm` | `GET /api/llm/models`、`POST /api/llm/chat` | 调用宿主「设置 → 大模型」里配置的模型；拿不到 API Key / Base URL，也不能改配置 |
| `kv` | `/api/kv/*` | **默认授予**，每插件独立 KV 存储 |
| `clipboard` | `GET /api/clipboard`、`POST /api/clipboard {text}` | 读 / 写系统剪贴板 |
| `notification` | `POST /api/notification {title, body, silent}` | 发系统通知 |
| `shell` | `POST /api/shell/open-external {url}` | 用系统默认程序打开 http(s) / mailto 链接 |
| `dialog` | `POST /api/dialog/open {title, directory, multiple, filters}` | 打开文件 / 目录选择框，返回 `{paths}` |
| `storage` | `/api/storage/*` | 插件私有 SQLite（KV / 文档）/ dataFs / tmp·cache 路径 |
| `schedule` | `/api/schedule/*` | 后台定时任务注册与取消（宿主调度、可拉起隐藏页） |
| `commands` | `/api/commands/register` | 向启动器 `>` 命令系统注册插件命令 |
| `auth` | `/api/auth/*` | 第三方 OAuth 授权状态 / 发起 / 登出（令牌只在宿主） |
| `files` | `/api/files/test` | 文件搜索通道测试（file/dir 内置命令走宿主 FileIndex） |
| `gitlab` | `/api/gitlab/projects` | GitLab 项目搜索（经宿主 OAuth 令牌调用 GitLab API；未授权返回 401 + `authRequired`） |
| — | `/api/plugins/*`、`/api/market/*`、`/api/appearance` | 仅宿主（插件管理 / 设置页）可调用，插件 token 一律 403 |

### KV 存储（`/api/kv`）

每个插件的数据保存在 `%APPDATA%\kite\plugin-data\<插件id>\kv.json`，按 token 归属自动隔离：

```js
await api("/api/kv/theme", { value: { dark: true } }); // POST 写入（value 可为任意 JSON）
const { exists, value } = await api("/api/kv/theme");   // GET 读取；不存在返回 { exists: false }
const { keys } = await api("/api/kv");                  // GET 列出所有 key
await api("/api/kv/theme", undefined, "DELETE");        // DELETE 删除
```

### 插件设置（`/api/plugin/settings`）

`plugin.json` 里声明 `settings[]`，管理页会为插件渲染「设置」弹窗；插件页读取有效值（默认值 + 用户保存值），也可以通过同一接口修改自己的设置：

```js
const { settings } = await api("/api/plugin/settings");  // 如 { greeting: "你好，Kite" }
await api("/api/plugin/settings", { values: { greeting: "晚上好" } });  // POST：按 schema 校验后保存
```

- 支持类型：`string`、`text`（多行）、`number`、`boolean`、`select`（带 `options: [{label, value}]`）、`password`。
- `password` 类型加密落盘（DPAPI / AES-256-GCM），宿主接口只返回 `secretsSet`，更新时留空表示保持原值（插件页 `GET /api/plugin/settings` 返回自身生效值；`POST` 响应同样不回显 `password` 以外的脱敏信息由调用方按需处理）。
- 插件设置只有该插件自己的 token 与宿主页面能读写；插件 token 访问 `/api/plugins/*` 一律 403。

### 宿主设置页管理接口（仅宿主 token）

以下接口只供 Kite 设置页调用，插件 token 一律返回 403：

- `GET/POST /api/settings/files`：读取 / 保存文件搜索配置（`roots`、`everythingHost`、`everythingPort`、`esPath`），保存时校验目录存在、端口范围与 es 文件，并返回内置 Everything 状态 / 默认目录 / 生效索引目录。
- `POST /api/settings/files/test`：检测索引通道（`{channels:{everything,bundled,es,roots}}`）；带 `query` 时按已保存配置真实搜索并返回 `{ok, source:"everything"|"es"|"bundled"|"minimal", results}`。
- `GET /api/schedules`：插件后台任务列表（触发规则、payload 预览、启用状态、下次运行、上次运行、插件可用性、状态统计）。
- `POST /api/schedules/toggle` `{pluginId, code, enabled}`；`POST /api/schedules/run` `{pluginId, code}`（同步执行一次任务并记录，返回 `{status, error, durationMs}`，不改变下次计划时间）；`POST /api/schedules/delete` `{pluginId, code}`（删除任务定义与运行记录）；`GET /api/schedules/runs?pluginId=&code=&limit=`。

### Redis 接口（`redis` scope）

- `GET/POST/DELETE /api/redis/conns`：连接列表 / 保存（`mode`、`masterName`、`nodes`、`timeoutSec`、`tls`、`username`）/ 删除；密码加密保存且不回显。
- `POST /api/redis/test`、`/api/redis/databases`、`/api/redis/scan`（`pattern`、`cursor`、`count`、`type` → `keys / cursor / truncated`）、`/api/redis/cmd`（原始命令 + 引号参数）。
- `POST /api/redis/key`：Key 详情，统一分页参数 `offset` / `cursor` / `limit` / `start`；String 默认 64KB 分段并返回 `loaded / hasMore`；Stream 返回 `groups`（消费组与消费者）。
- `POST /api/redis/set`：写入 String（`ttl` 秒，`keepTTL: true` 保留原过期时间）。
- `POST /api/redis/edit`：结构化编辑 `{key, op, ...}`；`op` 支持 `hset`（field/value）、`hdel`（field）、`rpush`/`lpush`（value）、`lset`（index/value）、`lrem`（index）、`sadd`/`srem`（member）、`zadd`（member/score）、`zrem`（member）、`xadd`（fields 对象）、`xdel`（id）、`expire`（ttl 秒）、`persist`。
- `POST /api/redis/delete {keys:[...]}` 批量删除；`POST /api/redis/info` 返回 `sections / summary / slowlog`。
- 本地离线调试：`go run ./scripts/redisfixture -addr 127.0.0.1:6390` 启动进程内 Redis（miniredis）并写入演示数据。

### 通用能力 API（按 scope 授权）

```js
const { text } = await api("/api/clipboard");                      // 读剪贴板（需 clipboard）
await api("/api/clipboard", { text: "hello" });                    // 写剪贴板（需 clipboard）
await api("/api/notification", { title: "完成", body: "…" });      // 发通知（需 notification）
await api("/api/shell/open-external", { url: "https://kite.run" }); // 打开链接（需 shell）
const { paths } = await api("/api/dialog/open", {                  // 选文件（需 dialog）
  title: "选择文件",
  filters: [{ name: "文本", extensions: ["txt", "md"] }],
});
await api("/api/plugin/open-self", { method: "POST" });             // 打开 / 聚焦自己的插件窗口（scope plugin 隐式允许，无需额外权限；适合 > 命令动作里「打开」）
```

没在 `permissions` 里声明的 scope 会返回 403，所以记得在 `plugin.json` 里同时声明。这些系统能力在 `--serve` 无界面模式下返回 503。

`/api/plugin/open-self` 只允许插件 token 调用（宿主 token 会得到 400），且只能打开调用者自己的窗口；已打开的窗口会被聚焦，未打开则新建，未授权时自动拉起授权确认页。出厂插件 **备忘录**（`cmd/kite/plugins/notes/`）与 **JSON 编辑器**（`cmd/kite/plugins/json-editor/`）是纯插件实现（零 Go 业务代码）的完整示例：前者演示 `storage` + `clipboard` + `commands`（`>memo:` 结果列表 / 复制 / 打开窗口），后者演示离线第三方编辑器资源随插件打包与复杂交互页面。

### 调用宿主大模型（`/api/llm/*`）

在 `plugin.json` 的 `permissions` 里声明 `llm`（首次会弹授权窗口说明用途），即可通过宿主调用大模型。**API Key 与接口地址只在宿主持有并放进上游请求头，插件页面与接口响应都拿不到。**

```js
// 1) 列出可用模型（不包含 Key / BaseURL）
const { models, defaultId } = await api("/api/llm/models");
// models: [{ id: "llm-a1b2c3", name: "DeepSeek", model: "deepseek-chat", default: true }]

// 2) 最简调用：只传提示词（使用默认模型）
const r = await api("/api/llm/chat", {
  prompt: "把下面这句话翻成英文：你好",
  system: "你是翻译助手",          // 可选
});
console.log(r.content, r.model);

// 3) 多轮对话 / 指定模型 / 调参
const r2 = await api("/api/llm/chat", {
  model: models.find((m) => !m.default)?.id, // 可选，缺省用默认模型
  messages: [
    { role: "system", content: "你是助手" },
    { role: "user", content: "你好" },
    { role: "assistant", content: "你好！" },
    { role: "user", content: "讲个笑话" },
  ],
  temperature: 0.7,   // 0–2，默认 0.3
  maxTokens: 512,     // 0–8192，0 表示不传
});
```

返回：`{ content, model, profileId, profileName, usage? }`。

- 在宿主「设置 → 大模型」里添加 / 编辑 / 删除模型、设默认、测试连接；这些管理接口（`/api/llm/profiles`、`/api/llm/default`、`/api/llm/test`）**只允许设置页 token**，插件 token 调用返回 403。
- 模型为空、id 不存在、消息格式不合法、消息总量超过约 100K 字符都会返回 400 `{error}`；上游模型错误也会以 400 返回（`error` 为上游的错误说明）。
- 没配置任何模型时先引导用户在「设置 → 大模型」添加；图示可参考 MySQL 插件的模型选择弹窗（`plugins/mysql/app.js`）。

### 本地开发与热更新提示

- 在「插件管理」里点「本地开发绑定」，把插件 id 指向本机源码目录：静态文件直接从源码目录读，改动即时热加载（fsnotify 监听源码目录），不需要反复复制到 `%APPDATA%\kite\plugins\`。
- 已打开的插件窗口在文件变动后会**在顶部显示「插件已更新，点击刷新」提示条**，由用户自己决定何时刷新，不打断正在进行的输入。
- 调试插件时也可用 `KITE_DATA_DIR=<目录> kite --serve` 隔离一套临时数据目录，避免动到日常配置。

## 打包与发布（插件市场）

把插件目录压缩成 zip（`plugin.json` 在压缩包**根目录**），在 `registry.json` 里登记：

```json
{
  "plugins": [
    {
      "id": "my-plugin",
      "name": "我的插件",
      "version": "0.1.0",
      "description": "一句话说明",
      "author": "you",
      "permissions": ["mysql"],
      "downloadUrl": "https://example.com/kite-market/my-plugin-0.1.0.zip",
      "sha256": "<zip 的 sha256，必填>",
      "signature": "<Ed25519 签名 base64，必填>"
    }
  ]
}
```

签名内容是 `"<id>\n<version>\n<sha256小写>"`，用 Ed25519 私钥签名后 base64。仓库自带工具：

```sh
go run ./cmd/kitesign keygen
go run ./cmd/kitesign sign -key <PRIVATE_KEY> -id my-plugin -version 0.1.0 -sha256 <zip的sha256>
```

把 `PUBLIC_KEY` 填到「插件管理 → 插件市场 → 发布者签名公钥」（多个公钥用逗号分隔，保存在 `config.json` 的 `trustedKeys`）。在「插件管理 → 插件市场」里填入 `registry.json` 的 URL 后即可刷新、安装、更新；也可以把 zip 直接拖进管理页离线安装（本地 zip 视为用户主动选择，不强制签名）。

### 安装流程与安全约束

1. 市场条目必须提供 `sha256` 与 `signature`；未配置受信任公钥、未签名、签名不匹配都直接拒绝。
2. 配置了公钥的客户端下载 zip 后重新计算 `sha256` 并与清单比对，不一致直接拒绝。
3. 解压到临时目录，拒绝任何 `..` / 绝对路径（zip-slip）。
4. 校验 `plugin.json` 的 `id` 合法，且与市场条目的 `id` 一致。
5. 原子替换 `plugins/<id>/`（解压暂存目录位于配置目录下而非 `plugins/` 内，避免 fsnotify 占用目录句柄导致 Windows 上 rename 失败），随后触发热加载；首次打开前需经用户权限授权。

### 出厂插件同样可独立发布（0.16.2）

除内置文件搜索（`file` / `dir`）外，六款出厂插件（`notes` / `json-editor` / `mysql` / `redis` / `docker` / `gitlab`）都是自包含的插件目录，可单独打成 zip 发布到插件市场，安装 / 更新 / 回滚都不需要修改 Go 代码：

- **纯插件**（备忘录、JSON 编辑器）：只调用 `storage`、`clipboard`、`commands`、`/api/plugin/open-self` 等通用能力。
- **宿主能力 scope**（MySQL、Redis、Docker、GitLab）：协议客户端位于宿主，按权限 scope 通用鉴权、不绑定插件 id；GitLab OAuth 服务从已安装、已授权且声明 `auth + gitlab` 权限的插件读取设置（优先 id `gitlab`，否则按 id 排序），换 id 的社区 fork 同样可用；启动器插件图标也按权限 scope 选择。
- **来源保护**：从市场（`market`）或上传（`upload`）安装的版本即使比内置版本旧，启动时的内置插件同步也不会覆盖它；市场来源的插件回滚后继续保持 `market` 标记，便于后续从市场更新。

#### 发布到 Kite 官网官方市场（可选）

仓库自带官网后端 `cmd/site`（`site/account.html` 账号中心、`site/admin.html` 管理后台）。作者不需要自己托管 registry，也可以走审核发布流程：

1. 用 `go run ./cmd/pluginpack -dir ./my-plugin -out ./dist` 打包（与后端上传使用同一套 `internal/pluginpkg` 校验规则：zip 根目录必须有 `plugin.json` 与 `index.html`、禁止隐藏文件 / 路径穿越 / 符号链接、zip ≤ 60 MB 等；`plugin.json` 建议声明 `minAppVersion`，可选 `category`）。
2. 在官网注册普通账号，登录「账号中心」上传 zip 并填写更新说明 → 版本进入 `pending`。
3. 管理员在「管理后台 → 审核队列」通过（生成 Ed25519 签名并公开）或拒绝（附原因）→ 已发布版本还可撤回 / 恢复；作者可在账号中心查看状态、拒绝原因、下载或删除待审 / 被拒版本。
4. 通过后出现在官网 `/api/market/plugins` 与 `/api/market/registry.json`；把 `/api/market/registry.json` 与 `/api/market/public-key` 返回的 `publicKey` 填进 Kite「插件市场」即可安装 / 更新。完整规范见官网 `packaging.html` 与 `README.md` 的「官网后端」「插件打包」章节。

## 本地开发技巧

- 从零开始：`kite plugin new my-plugin` 生成骨架，再「插件管理 → 本地开发绑定」指向源码目录。
- 直接改 `%APPDATA%\kite\plugins\<id>\` 下的文件，保存即生效；已打开的插件窗口顶部会提示「插件已更新，点击刷新」，不会强行刷新打断输入。
- 无界面调试：`kite --serve` 只启动插件 HTTP 服务，打印管理页 / 各插件页（独立端口）/ 授权页 / 设置页的完整地址（含 token），可在普通浏览器或自动化工具里直接打开；不会创建窗口、不注册热键。用 `KITE_DATA_DIR=<目录>` 可隔离数据目录。
- 冒烟测试：`go build -o kite ./cmd/kite && node scripts/e2e-smoke.mjs`（需要 Node 22+ 与本机 Chrome / Chromium，可用 `CHROME_PATH` 指定）；它在临时数据目录里走完脚手架 → 加载 → 授权 → 设置 → KV → 存储隔离的整条链路。
- 打包：`go run ./cmd/marketbuild -plugins cmd/kite/plugins -out dist-market -base-url <zip 前缀>` 生成带签名的 `registry.json` 与各插件 zip（本地也可直接打包 zip 拖进管理页离线安装）。
- 如果改了插件的权限声明，需要把 `plugin.json` 的 `version` 调高：内置插件按版本升级，授权也会因权限签名变化而重新询问。
- 应用升级新增内置插件时不用手动处理 `.seeded`：新插件的 id 不在已播种集合里，启动时会自动安装；用户卸载后（id 已记录）不会再装回。
- 也可在仓库里写插件、复制到该目录；`cmd/kite/plugins/` 下的 MySQL / Redis / Docker 是出厂种子（首次启动时才复制）。
- 调试输出可以在页面里用 `console.log`，或在 Kite 插件公共 API 返回 400 时看响应里的 `error` 字段。
- 想卸载重来：在「插件管理」里点卸载；或用「恢复出厂插件」把内置的两个覆盖回来。


## 宿主核心子系统（`window.utools` 桥接）

插件窗口现在以 **`Untrusted: true`** 创建：页面不能调用 `mygo.Bind` 绑定的 Go 方法，也不能直接触碰文件路径、数据库或系统凭据。宿主通过 `PreloadScript` 在页面加载前注入 `window.utools` 桥接层（并注入统一调度入口 `window.__utools_dispatchSchedule` / `__utools_dispatchCommand`），所有能力经带插件 token 的 `fetch` 访问宿主 Go 侧接口；**权限在 Go 侧强制执行**（`manifest.permissions` 未声明时，桥接方法在 JS 侧给出 rejecting 桩，宿主接口直接 403）。

> 该桥接层只在 Kite 打开的插件窗口 / 隐藏调度窗口中存在；`kite --serve` 用普通浏览器调试时没有 `window.utools`，请继续用 `fetch` + token 或 `api()` 助手。

```js
// window.utools 能力总览（按 permissions 裁剪）
utools.requestSchedule({ code, cron | interval(ms) | oneShot(ms时间戳), payload, mode })
utools.removeSchedule(code)
utools.onScheduleTrigger(async ({ code, payload }) => { /* return 或 throw */ })

utools.registerCommand(namespace, label, hint)   // 向 > 命令系统注册，需要 commands 权限
utools.onCommand(namespace, async (query) => { /* return {items,message} | {title,text} | string */ })
utools.onCommandAction(namespace, async ({ query, itemId, action }) => { /* return {ok,error?,text?,title?,copy?,keepOpen?} */ })

utools.storage.setItem(key, value) / getItem(key) / removeItem(key)   // JSON 值
utools.db.put(doc) / get(docId) / remove({ _id, _rev })               // 乐观并发文档
utools.dataFs.readFile(relPath) / writeFile(relPath, content)          // 仅 data/ 内相对路径
utools.paths.getTmpPath(rel) / getCachePath(rel)                      // 同步返回安全绝对路径
utools.auth.getStatus(service) / startOAuth(service) / logout(service)
utools.showNotification(msg | {title, body, silent})                  // 需要 notification
utools.getClipboard()                                                 // 需要 clipboard
```

### 1. 插件私有数据存储（`storage` 权限）

目录与分层（在 Kite 数据根 `%APPDATA%\kite` 下沿用 `plugin-data/<id>/`，与旧 `kv.json` / `settings.json` 并列）：

```
plugin-data/<id>/
├── data/
│   ├── data.db      # 每插件独立 SQLite：kv_store / documents
│   └── ...          # dataFs 读写的用户文件（相对此目录）
├── tmp/             # 临时文件，宿主启动时清空
└── cache/           # 可重建缓存，不自动清空
```

- **KV**：`storage.setItem(key, value)` 存任意可 JSON 序列化值（单值 ≤ 1MB）；`getItem` 不存在返回 `null`。SQLite 表 `kv_store(key PRIMARY KEY, value TEXT, updated_at INTEGER)`。
- **文档**：`db.put(doc)` 新建文档必须带 `_id`（无 `_rev`）；更新已存在文档必须带当前 `_rev`，否则抛错 `err.conflict = true`（HTTP 409）。成功后返回 `{ ok, id, rev }`。`db.get(id)` 返回 `{ _id, _rev, ...正文 }`，不存在返回 `null`。`db.remove({ _id, _rev })` 必须带匹配 `_rev`。宿主用事务 + `UPDATE ... WHERE id=? AND rev=?` 实现 CAS。
- **文件**：`dataFs.readFile/writeFile` 只接受 `data/` 内相对路径（`safeJoin` 拒绝绝对路径、盘符、`..`、NUL；`data.db` / `data.db-wal` / `data.db-shm` / `data.db-journal` 为保留文件名）；单文件上限 8MB，写入为临时文件 + rename 原子替换。
- **临时 / 缓存路径**：`paths.getTmpPath("preview.png")` 同步返回 `tmp/` 下安全路径；宿主启动时递归清空所有插件的 `tmp/`，保留 `cache/` 与 `data/`。
- **卸载处置**：卸载接口 `POST /api/plugins/uninstall` 默认保留数据（只删插件代码）；管理页卸载时会再询问一次是否「同时清除私有数据」，选择清除时传 `{ id, removeData: true }`，宿主递归删除 `plugin-data/<id>/`（含 SQLite）。禁用插件或卸载时都会取消其调度任务、删除 `plugin_schedules` / `plugin_schedule_runs` 与插件命令记录。

> 旧的 `/api/kv` + `kv.json` 仍保留兼容；需要结构化文档 / 更多容量 / 更可靠的跨重启存储时请用 `utools.storage` / `utools.db` / `utools.dataFs`。

### 2. 后台定时任务（`schedule` 权限）

任务由宿主 Go 侧集中调度并持久化到宿主 SQLite `%APPDATA%\kite\kite.db`（`plugin_schedules` / `plugin_schedule_runs`），插件只负责声明和响应回调。

| 字段 | 说明 |
|---|---|
| `code` | 插件内唯一任务标识（字母数字开头，可含 `_ . : -`，最长 64） |
| `cron` | 5 或 6 字段 cron（秒 分 时 日 月 周 / 分 时 日 月 周；支持 `*`、`*/n`、`a-b`、列表、月/周英文缩写），与 `interval` / `oneShot` 三选一 |
| `interval` | 固定间隔（毫秒，最小 50） |
| `oneShot` | 一次性触发时间（Unix 毫秒时间戳） |
| `payload` | 可选任意 JSON（≤ 64KB），原样传给回调 |
| `mode` | `host`（只在插件窗口活跃时投递）/ `launch`（无活跃窗口时创建隐藏窗口）/ `both`（默认） |

- 注册：`await utools.requestSchedule({...})` 返回 `code`；同插件同 `code` 再次注册表示更新定义（保留运行记录）。`removeSchedule(code)` 取消并删除定义。
- 回调：`utools.onScheduleTrigger(async ({ code, payload }) => { ... })`；**返回 / resolve 记为 `success`，throw / reject 记为 `failure`**（不要把错误吞掉后正常返回）。
- 执行：宿主通过 `Page.EvalContext("window.__utools_dispatchSchedule(code, payload)")` 投递，单次超时 60 秒（超时记 `timeout`）；`panic` 或页面导航/关闭导致 Eval 失败记 `failure`。`host` 模式无活跃页面记 `skipped`（`host 模式无活跃插件页面`）。
- 隐藏页面：`launch` / `both` 无活跃页时创建隐藏窗口，使用 `Untrusted: true` + `BackgroundThrottling: mygo.ThrottlingOff` + 同一份 PreloadScript；等待页面加载并检测到 `onScheduleTrigger` 已注册后投递，完成后立即销毁。`--serve` 无界面模式下无法创建隐藏窗口，记为 `skipped`。
- 并发：每插件同时执行上限默认 **1**（`config.json` 的 `scheduleMaxConcurrent` 可调 1–32）；超过上限的新触发记 `skipped` 并写明并发原因。
- 重启：宿主启动时从数据库恢复全部 `enabled` 任务；`(last_run_at, now]` 期间错过的触发**默认不补跑**，只写一条 `skipped`（`进程未运行，错过触发（默认不补跑）`），一次性任务错过后自动禁用。
- 禁用 / 卸载插件：取消并删除该插件全部任务定义与运行记录（管理页禁用或卸载时自动处理）。

### 3. `>` 命令与补全（`commands` 权限）

插件可向启动器注册命令（与内置 `file` / `dir`、以及内置 GitLab 插件的 `glb` 共用同一张命令表）。推荐在 `plugin.json` 的 `registryCommands` 静态声明（启动即可用，不依赖先打开插件页），页面只需注册处理器；也可以运行时调用 `utools.registerCommand`：

```json
{
  "permissions": ["commands"],
  "registryCommands": [
    { "namespace": "notes", "label": "笔记搜索", "hint": "输入笔记关键词", "keywords": ["notes", "note"], "authService": "gitlab" }
  ]
}
```

```js
// 页面内只需提供列表处理器与动作处理器（静态声明见上；运行时注册还可传 namespace/label/hint）
await utools.registerCommand("notes", "笔记搜索", "输入笔记关键词");

// 列表：输入 >notes:关键词 后防抖 140ms 调用，返回下拉列表（旧协议 {title,text} / 字符串仍兼容）
utools.onCommand("notes", async (query) => {
  const items = await searchNotes(query);
  return {
    message: items.length ? `共 ${items.length} 条` : "没有找到匹配的笔记",
    items: items.map((n) => ({
      id: n.id,
      icon: "doc",             // 内置图标名（见下）或 data:image/... URL
      title: n.title,
      subtitle: n.snippet,     // 标题下方一行小字
      defaultAction: "open",   // 鼠标单击列表项与 Enter 触发的动作（缺省 "default"）
      buttons: [
        { id: "open", label: "打开", icon: "external", primary: true },
        { id: "copy", label: "复制内容", icon: "copy" },
      ],
    })),
  };
});

// 动作：鼠标单击项 / Enter → defaultAction；右侧按钮 → 各自按钮 id（Tab 可聚焦按钮后 Enter）
utools.onCommandAction("notes", async ({ query, itemId, action }) => {
  if (action === "copy") return { ok: true, copy: "要写入剪贴板的内容", keepOpen: true, text: "已复制" };
  if (action === "open" || action === "default") {
    await openNote(itemId);
    return { ok: true };
  }
  return { ok: false, error: "不支持的操作：" + action };
});
```

- **结果列表协议（0.15.0）**：`onCommand(namespace, handler)` 在参数模式下（`>ns:关键词` 或 `ns 关键词`）被宿主调用，`query` 为 `:` 之后（或关键词之后）的文本。handler 可返回 `{ items, message?, title?, text? }`；每项字段：`id`（动作回调里回传，缺省 `item-N`）、`icon`（内置图标名或 `data:image/...` URL）、`title`、`subtitle`（标题下方小字）、`defaultAction`（默认动作 id）、`buttons: [{id,label,icon?,primary?,danger?}]`（最多 8 个；`id` 缺省 `btn-N`）。最多渲染 200 项；`items` 为空时 `message` 作为空状态提示。可用图标名：`file` `folder` `doc` `image` `code` `archive` `app` `run` `copy` `external` `gitlab` `terminal` `spark` `clock` `info` `puzzle` `db` `zap` `calc` `globe` `settings` `docker` `llm`；未知名称回退为 `spark`。
- **动作回调**：`onCommandAction(namespace, ({ namespace, query, itemId, action }) => result)`。鼠标单击列表项与按 Enter 是**同一个事件**：`action = item.defaultAction || "default"`；点击右侧按钮时 `action = 按钮 id`。`result` 可返回 `{ ok:true, text?, title?, copy?, keepOpen? }`：`copy` 由宿主写入系统剪贴板并置 `copied:true`（插件无需 `clipboard` 权限）；`keepOpen:true` 时启动器保持打开并把 `text` 显示在结果区（适合「复制路径 / 复制地址」），否则成功动作后自动收起启动器；失败返回 `{ ok:false, error }`，启动器保持打开并显示错误。动作成功（`ok:true`）才累加命令使用频率。
- **旧协议兼容**：`onCommand` 返回字符串或 `{ title, text }` 时，启动器以下拉文本块展示（`legacy:true`），回车仍调用 `ExecuteCommand`；未注册 `onCommandAction` 时点击动作会得到 `no action handler for command: <ns>` 错误。隐藏页每次调用都是新页面，动作回调需要按 `query + itemId` 自行还原数据（参考 GitLab 插件在缓存为空时重新搜索）。
- **内置 `file` / `dir`**：`>file:关键词` 列表项默认动作 `run`（打开文件，可执行文件按钮文案为「运行」），右侧按钮 `reveal`（在文件夹中打开）/ `copy`（复制路径，`keepOpen`）；`>dir:关键词` 默认动作 `open`（打开文件夹），按钮 `open` / `reveal` / `copy`。
- `authService`：命令依赖宿主已注册的 OAuth 服务（如 `gitlab`，由 GitLab 插件后端注册）时，未授权 / 授权过期状态下解析结果会把候选项标记为 `kind: "auth"` 并返回 `authRequired` / `authExpired`，启动器展示「授权 XX」候选；执行后若需重新授权，插件处理器返回 `{ authRequired: "gitlab", authExpired: true, text: "授权已过期…" }`，宿主转换为 `ok:false` 授权失败且**不累加**使用频率。

- `namespace` 与 `label` / `hint` 注册后持久化；`namespace` 与内置命令及其他插件的命名标识（namespace / keywords）共享命名空间，冲突会被拒绝（`已被 plugin:<id> 占用` / `标识符与 … 冲突`）。同插件重复注册表示更新（省略的 `label` / `hint` 保留旧值）。
- 启动器输入解析（纯函数）：
  - 显式命名空间：`>` 展示全部命令 → `>fi` 收窄 → `>file:` 或 `>file ` 进入参数模式，下拉显示参数 Hint，回车执行。
  - 关键词 + 空格：`file 简历`、`notes hello world` 首词命中命令 Keywords 即进入参数模式并保留剩余 query。
  - 内容感知：`MatchRule`（`regex` / `over` / `img` / `files` / `window`）命中当前输入时把命令作为候选推出（内置 `file` / `dir` 对已存在的文件/目录路径生效），与普通搜索结果并集展示。
- 补全排序：常用档（`usage_count >= 3` 或最近 7 天内使用过）在前，档内按 `usage_count` 降序再按 `AlphaKey`；其余为全部档按 `AlphaKey` 升序。阈值可在 `config.json` 用 `commandCommonThreshold` / `commandCommonDays` 配置。筛选层级：前缀 → 子序列 → 拼音（AlphaKey / 拼音全拼前缀）→ Label 匹配。中文 `AlphaKey` 取拼音首字母（如「搜索文件」→ `sswj`）。
- 频率：`command_usage` 表只在**命令执行成功后**累加 `usage_count` 并写 `last_used_at`；插件卸载 / 禁用时清理该插件命令与其使用记录。
- 执行路由：插件命令由宿主优先投递到活跃插件页；无活跃页时拉起隐藏窗口（同样 `Untrusted` + `ThrottlingOff` + PreloadScript，等待 `onCommand` 注册）执行后销毁。handler 返回 `{ items, message }` 时渲染结果列表并按 `onCommandAction` 回调执行动作；返回字符串或 `{ title, text }` 时按旧协议显示文本块；插件命令失败 / 超时不累加频率。

#### 新增插件接入命令结果列表：零 Go 改动清单

宿主对插件命令完全通用：只读取插件目录里的 `plugin.json` 与页面脚本，**不需要修改 `cmd/kite/` 下的任何 Go 代码，也不需要重新编译 Kite**。新插件（第三方 zip / 手工放进 `%APPDATA%\kite\plugins\<id>\` / 本地开发绑定）按这四步即可：

1. **清单声明**（`plugin.json`）：`permissions` 含 `"commands"`；`registryCommands` 声明命令。`namespace` 只能用小写字母 / 数字 / `.` `_` `-`（首字符为字母或数字，最长 32），不要与内置 `file` / `dir` 或其它插件冲突；`keywords` 可选（支持关键词 + 空格直达，如 `notes hello`）。
   ```json
   {
     "id": "notes",
     "permissions": ["commands"],
     "registryCommands": [
       { "namespace": "notes", "label": "笔记搜索", "hint": "输入笔记关键词（如 >notes:会议）", "keywords": ["notes"] }
     ]
   }
   ```
2. **页面脚本注册处理器**（必须由 `index.html` 在加载时就执行，例如直接 `<script src="app.js"></script>`；隐藏页会等待 `onCommand` 注册完成）：
   ```js
   utools.onCommand("notes", async (query) => ({ items: [...], message: "共 N 条" }));
   utools.onCommandAction("notes", async ({ namespace, query, itemId, action }) => ({ ok: true, /* text/copy/keepOpen/error */ }));
   ```
   每项字段：`id`、`icon`（内置图标名或 `data:image/...` URL）、`title`、`subtitle`（标题下一行小字）、`defaultAction`、`buttons:[{id,label,icon?,primary?,danger?}]`。单次最多 200 项、每项最多 8 个按钮。可用图标名：`file` `folder` `doc` `image` `code` `archive` `app` `run` `copy` `external` `gitlab` `terminal` `spark` `clock` `info` `puzzle` `db` `zap` `calc` `globe` `settings` `docker` `llm`。items 为空时 `message` 作为空状态提示。
3. **授权**：首次加载或权限变更后，在授权确认页允许 `commands`（及插件声明的其它 scope）；未授权时命令不会进入注册表。本地开发时可在管理页「本地开发绑定」指向插件源码目录，保存即热加载。
4. **交互语义**：鼠标单击列表项与按 Enter 是同一个事件，触发 `defaultAction`（缺省 `default`）；点击右侧按钮触发对应按钮 `id`；`Tab` / `Shift+Tab` 可在默认动作与右侧按钮间切换焦点后回车。`onCommandAction` 返回 `{ ok:true, title?, text?, copy?, keepOpen? }`：`copy` 由宿主写入系统剪贴板（插件无需 `clipboard` 权限）；`keepOpen` 为 true 时保持启动器打开并在结果区显示文案，否则成功后自动收起；失败返回 `{ ok:false, error }` 并保持打开。隐藏页每次调用都是新页面，动作回调需按 `query + itemId` 自行还原数据（可参考 `cmd/kite/plugins/gitlab/app.js` 或脚手架生成物）。

### 4. 文件搜索与 GitLab 插件

- 内置 `file` / `dir`：`FileIndex` 依次尝试
  1. **外部 Everything HTTP**：`config.json` 的 `everythingHost` / `everythingPort`（端口为 0 时探测 80 / 8080，也可用 `KITE_EVERYTHING_PORT`），请求 `/?search=…&json=1&count=…&path_column=1&size_column=1&date_modified_column=1&sort=name`；结果 `path` 为父目录、`name` 为名称，还原为完整路径（兼容旧式完整路径响应）；
  2. **内置绿色版 Everything（0.15.3 起优先于 es）**：宿主将内嵌的便携版 Everything（`1.4.1.1028 x64`，MIT；见 `cmd/kite/assets/everything/`）释放到 `%APPDATA%\kite\everything\` 并以命名实例后台启动，仅监听 `127.0.0.1:37211–37230` 回环 HTTP（关闭文件下载），默认索引所有本地固定磁盘（`fixedDriveRoots` 枚举 `C:/`、`D:/` …，自动覆盖 `Desktop` / `Documents` / `Downloads`）并补充未被磁盘覆盖的 `fileSearchRoots` 配置目录（文件夹索引无需管理员权限；修改 `fileSearchRoots` 后下次启动自动重启内置实例）；`--serve` 不启动，`KITE_EVERYTHING_BUNDLED=0` 可禁用；
  3. **es.exe（内置 HTTP 不可用时回退，单次限时 1.2 秒）**：`esPath` → PATH 中的 `es.exe` → **内置 `es.exe`**（连接本机正在运行的 Everything；若用户已安装 Everything 服务，可直接复用其完整 NTFS 索引；只有命中结果才采信）；
  4. **宿主最小索引**：遍历 `fileSearchRoots` 配置的目录（fsnotify 监听失效 + 10 秒 TTL，最多 50,000 条），未配置时返回引导错误。
  - `GET /api/files/test`（宿主 token 或带 `files` 权限的插件）返回 `everything` / `bundled` / `es` / `roots` 各通道状态，便于排查配置。
- **GitLab 是内置插件（`cmd/kite/plugins/gitlab/`）而非宿主内置命令**：
  - 清单声明 `permissions: ["auth","commands","gitlab","shell"]`，`commands`（启动器入口）与 `registryCommands` 里的 `glb`（`keywords: ["glb","gitlab"]`、`authService: "gitlab"`），以及 `settings[]`（`baseUrl` / `clientId` / `clientSecret` / `scopes`）。
  - 授权：插件页调用 `/api/auth/*`（或 `window.utools.auth`）走宿主 **PKCE + loopback 回调**；OAuth 服务由 `plugin_gitlab.go` 注册（`registerOAuthService("gitlab"|"glb")`），配置优先级：环境变量 `KITE_GITLAB_BASE_URL` / `KITE_GITLAB_CLIENT_ID` / `KITE_GITLAB_CLIENT_SECRET` / `KITE_GITLAB_SCOPES` > 插件设置 > 默认值（`https://gitlab.com`、`api read_user`）。授权回调页显示「授权完成」后可关闭浏览器标签。
  - 令牌只存宿主（`mygo.Secrets` 系统凭据库优先；无 GUI / 不可用时回退到数据目录 `secrets.json`，值用 DPAPI / AES-256-GCM 加密，0600）；插件拿不到原始 token。过期前 30 秒自动用 `refresh_token` 刷新；接口 401 时清理令牌并提示重新授权。
  - 搜索：插件页 JS 调用 `GET /api/gitlab/projects?q=关键词&limit=10`（`q` 为空时按 `membership=true` 列出最近项目）；后端调用 `GET <base>/api/v4/projects`，返回 `{ ok, projects: [{id,pathWithNamespace,description,webUrl,starCount,lastActivityAt,defaultBranch}] }`；未授权 / 401 返回 `401 {error, authRequired:"gitlab", authExpired}`。
  - 执行 `>glb:`：启动器解析 → 若未授权展示「授权 GitLab」候选，回车走 `Launcher.StartAuth("gitlab")`；已授权后回车投递到 GitLab 插件页的 `glbCommand`（活跃窗口或自动隐藏页），格式化结果并记录使用频率；过期时结果提示重新授权。
- 权限：`storage` / `schedule` / `commands` / `auth` / `files` / `gitlab` 都必须在 `plugin.json` 的 `permissions` 里声明并在授权窗口同意；修改权限列表后需要重新授权。
