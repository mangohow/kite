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
- 一条可在启动器里搜索到的 `open` 命令。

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
  "settings": [
    { "key": "greeting", "label": "问候语", "type": "string", "default": "你好" },
    { "key": "apiKey", "label": "API Key", "type": "password", "description": "加密保存，不回显" }
  ]
}
```

- `id`：小写字母 / 数字 / `.` `_` `-`，同时是目录名与数据隔离键。
- `permissions`：需要访问的 API scope（见下表）。没声明的 scope 会返回 403；`kv`（插件独立存储）无需声明即可用。
- `commands`：启动器命令，出现在「插件」分组。
- `icon`：插件目录内图标文件路径（svg / png / jpg / webp），显示在启动器、管理页与授权页。
- `homepage`：插件主页 / 文档地址，管理页可一键在浏览器中打开。
- `minAppVersion`：要求的 Kite 最低版本（如 `0.5.0`）；当前版本低于它时插件不加载、不能打开。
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
| `redis` | `/api/redis/*` | Redis 连接、DB、扫描、Key 详情、写入、命令台 |
| `docker` | `/api/docker/*` | Docker 连接（SSH / TCP·TLS）、概览、容器 / 镜像 / 数据卷 / 网络、日志 / 监控 / exec |
| `llm` | `GET /api/llm/models`、`POST /api/llm/chat` | 调用宿主「设置 → 大模型」里配置的模型；拿不到 API Key / Base URL，也不能改配置 |
| `kv` | `/api/kv/*` | **默认授予**，每插件独立 KV 存储 |
| `clipboard` | `GET /api/clipboard`、`POST /api/clipboard {text}` | 读 / 写系统剪贴板 |
| `notification` | `POST /api/notification {title, body, silent}` | 发系统通知 |
| `shell` | `POST /api/shell/open-external {url}` | 用系统默认程序打开 http(s) / mailto 链接 |
| `dialog` | `POST /api/dialog/open {title, directory, multiple, filters}` | 打开文件 / 目录选择框，返回 `{paths}` |
| — | `/api/plugins/*`、`/api/market/*` | 仅宿主（插件管理页）可调用，插件 token 一律 403 |

### KV 存储（`/api/kv`）

每个插件的数据保存在 `%APPDATA%\kite\plugin-data\<插件id>\kv.json`，按 token 归属自动隔离：

```js
await api("/api/kv/theme", { value: { dark: true } }); // POST 写入（value 可为任意 JSON）
const { exists, value } = await api("/api/kv/theme");   // GET 读取；不存在返回 { exists: false }
const { keys } = await api("/api/kv");                  // GET 列出所有 key
await api("/api/kv/theme", undefined, "DELETE");        // DELETE 删除
```

### 插件设置（`/api/plugin/settings`）

`plugin.json` 里声明 `settings[]`，管理页会为插件渲染「设置」弹窗；插件页读取有效值（默认值 + 用户保存值）：

```js
const { settings } = await api("/api/plugin/settings");  // 如 { greeting: "你好，Kite" }
```

- 支持类型：`string`、`text`（多行）、`number`、`boolean`、`select`（带 `options: [{label, value}]`）、`password`。
- `password` 类型加密落盘（DPAPI / AES-256-GCM），宿主接口只返回 `secretsSet`，更新时留空表示保持原值。
- 插件设置只有该插件自己的 token 与宿主页面能读写；插件 token 访问 `/api/plugins/*` 一律 403。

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
```

没在 `permissions` 里声明的 scope 会返回 403，所以记得在 `plugin.json` 里同时声明。这些系统能力在 `--serve` 无界面模式下返回 503。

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
5. 原子替换 `plugins/<id>/`，随后触发热加载；首次打开前需经用户权限授权。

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
