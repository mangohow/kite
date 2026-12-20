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

## plugin.json

```json
{
  "id": "my-plugin",
  "name": "我的插件",
  "version": "0.1.0",
  "description": "一句话说明",
  "author": "you",
  "permissions": ["mysql", "llm"],
  "commands": [
    { "id": "open", "title": "我的插件", "subtitle": "在启动器里显示的一行", "keywords": "demo 示例" }
  ]
}
```

- `id`：小写字母 / 数字 / `.` `_` `-`，同时是目录名与数据隔离键。
- `permissions`：需要访问的 API scope（见下表）。没声明的 scope 会返回 403；`kv`（插件独立存储）无需声明即可用。
- `commands`：启动器命令，出现在「插件」分组。

## 页面如何调用 API

打开插件时 Kite 会用本地 URL 加载 `index.html`，并附带该插件专属的 `token`：

```
http://127.0.0.1:<随机端口>/plugins/<id>/index.html#token=<plugin-token>
```

token 放在 URL fragment（`#` 之后），不会发送到服务器，也不会出现在 Referer 里。
所有 `/api/*` 请求都必须带请求头 `X-Kite-Token: <token>`：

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
| `llm` | `/api/llm/config` | 大模型配置（OpenAI 兼容） |
| `kv` | `/api/kv/*` | **默认授予**，每插件独立 KV 存储 |
| — | `/api/plugins/*`、`/api/market/*` | 仅宿主（插件管理页）可调用，插件 token 一律 403 |

### KV 存储（`/api/kv`）

每个插件的数据保存在 `%APPDATA%\kite\plugin-data\<插件id>\kv.json`，按 token 归属自动隔离：

```js
await api("/api/kv/theme", { value: { dark: true } }); // POST 写入（value 可为任意 JSON）
const { exists, value } = await api("/api/kv/theme");   // GET 读取；不存在返回 { exists: false }
const { keys } = await api("/api/kv");                  // GET 列出所有 key
await api("/api/kv/theme", undefined, "DELETE");        // DELETE 删除
```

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

- 直接改 `%APPDATA%\kite\plugins\<id>\` 下的文件，保存即生效（窗口自动刷新）。
- 无界面调试：`kite --serve` 只启动插件 HTTP 服务，打印管理页 / 各插件页 / 授权页 / 设置页的完整地址（含 token），可在普通浏览器或自动化工具里直接打开；不会创建窗口、不注册热键。
- 如果改了插件的权限声明，需要把 `plugin.json` 的 `version` 调高：内置插件按版本升级，授权也会因权限签名变化而重新询问。
- 应用升级新增内置插件时不用手动处理 `.seeded`：新插件的 id 不在已播种集合里，启动时会自动安装；用户卸载后（id 已记录）不会再装回。
- 也可在仓库里写插件、复制到该目录；`plugins/` 下的 MySQL / Redis 是出厂种子（首次启动时才复制）。
- 调试输出可以在页面里用 `console.log`，或在 Kite 插件公共 API 返回 400 时看响应里的 `error` 字段。
- 想卸载重来：在「插件管理」里点卸载；或用「恢复出厂插件」把内置的两个覆盖回来。
