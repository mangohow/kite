---
name: kite-plugin-dev
description: 编写、调试、打包并发布 Kite 插件（纯静态 HTML/JS 插件包，无需改动 Kite 客户端）。当用户要求为 Kite 开发插件、创建插件、给启动器增加命令或工具、把插件打包成 zip、提交到 Kite 官网账号中心审核发布、或排查插件权限/API/命令结果列表问题时使用。
agent_created: true
---

# Kite 插件开发

Kite 插件就是一个目录：`plugin.json` + `index.html` + 静态 JS/CSS/资源。
Kite 客户端用独立来源的 WebView 加载页面，通过 `window.kite` 桥与本机 `/api/*` 提供通用能力。**新增插件不需要改动 Kite 客户端，也不需要重新安装**。

## 何时用哪个流程

- **从零创建插件**：按本文「创建」→「实现」→「本地调试」→「打包」→「发布」。
- **只要打包**：跳到「打包」；使用官网提供的 `pluginpack-windows-amd64.exe`。
- **发布 / 上传**：跳到「发布到官网插件市场」。
- **已有插件改功能**：直接看 `references/bridge-api.md` 与 `references/manifest.md`，改完重新打包并提升 `version`。

## 1. 创建插件目录

安装 Kite 后可用内置脚手架（会生成可运行骨架，含示例命令、KV、设置）：

```sh
kite.exe plugin new my-plugin
# 或 kite 已在 PATH 中：kite plugin new my-plugin
```

手写也可以，最小结构：

```
my-plugin/
├── plugin.json      # 必须在根目录
├── index.html       # 必须在根目录；入口页
├── app.js           # 脚本必须外置（CSP 禁止内联脚本）
├── style.css
└── assets/icon.png  # 可选；plugin.json 的 icon 必须真实存在
```

`plugin.json` 最小示例（完整字段见 `references/manifest.md`）：

```json
{
  "id": "my-plugin",
  "name": "我的插件",
  "version": "0.1.0",
  "description": "一句话说明这个插件能做什么",
  "author": "你的名字",
  "icon": "assets/icon.png",
  "category": "efficiency",
  "minAppVersion": "0.18.0",
  "permissions": ["storage", "clipboard", "commands"],
  "registryCommands": [
    { "namespace": "memo", "label": "我的插件命令", "hint": "输入关键词", "keywords": ["memo"] }
  ],
  "commands": [
    { "id": "open", "title": "我的插件", "subtitle": "打开插件窗口", "keywords": "my plugin 我的插件" }
  ]
}
```

规则要点：

- `id`：小写字母 / 数字 / `.` `_` `-`，以字母或数字开头，最长 64；首次发布后归上传账号所有，不能改。
- `version`：语义化版本 `x.y.z`（可带 `-beta.1`）；修改后重新上传才是新版本，同一版本不能重复提交。
- `permissions` 只写插件真正用到的 scope（见下表）；未声明就调用会 403，用户首次打开还会逐项授权。
- 不要包含隐藏文件（`.env`、`.git`、`.DS_Store`）或 `node_modules`；`vendor/` 可以随包携带离线依赖。
- 页面受严格 CSP：脚本外置、不引 CDN、不内联 `onclick`/`<script>`；只能请求同源 `/api/*` 或 `window.kite`。

## 2. 实现页面与 Kite 交互

`index.html` 中从 URL fragment 取 token，并封装 `api()`（完整模板见 `references/bridge-api.md`）：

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

优先用 Kite 注入的 `window.kite`（比手写 token 更简单）：

```js
// 键值存储（插件私有；建议优先于 localStorage）
await kite.storage.setItem("notes", [{ id: 1, text: "..." }]);
const notes = await kite.storage.getItem("notes"); // 无值返回 undefined/null，按实际返回处理

// 剪贴板 / 通知
await api("/api/clipboard", { text: "hello" });            // 需要 clipboard 权限
await api("/api/notification", { title: "完成", body: "…" }); // 需要 notification 权限

// 后台任务（需要 schedule 权限）
await kite.requestSchedule({ code: "refresh", interval: 60_000, payload: {}, mode: "host" });
kite.onScheduleTrigger(async ({ code, payload }) => { /* return / resolve 记为成功，throw 记为失败 */ });
```

### 给启动器 `>` 添加命令结果列表（推荐，无需改动客户端）

在 `plugin.json` 声明 `commands` 权限与 `registryCommands`，页面里注册回调：

```js
kite.onCommand("memo", async (query) => {
  const list = (await kite.storage.getItem("notes")) || [];
  const items = list
    .filter((n) => !query || n.text.includes(query))
    .map((n) => ({
      id: n.id,
      icon: "doc",
      title: n.title || "未命名",
      subtitle: n.text.slice(0, 60),
      defaultAction: "open",
      buttons: [
        { id: "open", label: "打开", icon: "external", primary: true },
        { id: "copy", label: "复制内容", icon: "copy" },
      ],
    }));
  return { items, message: `共 ${items.length} 条` };
});

kite.onCommandAction("memo", async ({ itemId, action }) => {
  if (action === "copy") {
    return { ok: true, copy: "要写入剪贴板的内容", title: "已复制", keepOpen: true };
  }
  await api("/api/plugin/open-self", { method: "POST" }); // 打开 / 聚焦自己的窗口
  return { ok: true, keepOpen: false };
});
```

协议细节（`items` 上限 200、按钮上限 8、`keepOpen`/`copy`/`refreshList` 等字段、旧协议兼容）见 `references/command-list.md`。

### 常用 Kite API（按需声明权限）

| 目的 | 调用 | 所需权限 |
|---|---|---|
| 插件私有 KV | `kite.storage.*` 或 `/api/kv/{key}` | 无需声明（`kv` 默认授予） |
| 插件设置表单 | `plugin.json` 的 `settings[]` + `GET/POST /api/plugin/settings` | 无需声明 |
| 剪贴板读写 | `GET/POST /api/clipboard` | `clipboard` |
| 系统通知 | `POST /api/notification` | `notification` |
| 打开链接 | `POST /api/shell/open-external {url}` | `shell` |
| 选择文件/目录 | `POST /api/dialog/open` | `dialog` |
| 定时后台任务 | `kite.requestSchedule` / `onScheduleTrigger` | `schedule` |
| 打开自己的窗口 | `POST /api/plugin/open-self` | 无需额外权限 |
| 调用 Kite 配置的大模型 | `GET /api/llm/models`、`POST /api/llm/chat` | `llm` |
| 文件搜索通道 | `/api/files/test` | `files` |
| 加密凭据库 | `kite.secrets.set/get/list/remove` | `secrets` |
| 授权目录读写与监听 | `kite.fs.pick/list/readText/writeText/upload/download/watch` | `filesystem` |
| 通用 OAuth 2.0 / OIDC | `kite.oauth.authorize/status/logout`，HTTP 请求 `auth: "oauth:<provider>"` | `oauth` |
| 原始 TCP / UDP / TLS | `kite.socket.connect/udp` | `socket` |

完整字段、返回结构、错误语义见 `references/bridge-api.md`。需要外部 HTTP/SSE、WebSocket、SSH/SFTP 或 Agent 工具调用时，按需声明 `http` / `websocket` / `ssh` / `agent` 权限并使用 `kite.http` / `kite.sse` / `kite.ws` / `kite.ssh` / `kite.agent`（见 `references/bridge-api.md` 末尾与 `references/manifest.md`）。需要外部文件授权、OAuth、加密凭据或 TCP/UDP 时，按需声明 `filesystem` / `oauth` / `secrets` / `socket` 并使用对应 `kite.fs` / `kite.oauth` / `kite.secrets` / `kite.socket`。**Kite 不提供本地子进程能力**：插件不能启动任何本地命令或进程（远程命令请使用 `ssh`）。不要请求插件用不到的权限；如果确实需要 Kite 尚未提供的新能力，请向 Kite 团队反馈需求，由客户端提供对应的 API 与权限 scope，而不是让插件绕过 CSP 访问外网。

**完整参考实现：SSH Manager。** 官方 SSH Manager 插件（`ssh-manager` 0.1.0）完全基于上述运行时能力实现了一个类 Tabby 的生产级 SSH 客户端：自研 Canvas 终端模拟器、多标签、跳板机、SFTP 文件面板、传输队列、远程编辑、主题与加密凭据管理。可从官网插件市场下载 `ssh-manager-0.1.0.zip`，解压后参考其 `plugin.json` 权限声明、`terminal.js` 终端状态机、`sftp.js` 传输实现与页面布局；它不需要任何客户端改动，是重应用型插件的对照样例。

## 3. 本地调试

- **绑定本机插件目录**：启动器输入 `插件` → 插件管理 → 本地开发绑定，把插件 id 指向本机插件目录；保存文件后约 350ms 自动热加载（已开窗口顶部提示刷新）。
- **无界面 + 浏览器**：`kite.exe --serve` 会打印每个插件的带 token URL（`http://127.0.0.1:<port>/plugins/<id>/index.html#token=...`）与 Kite API 地址，可直接用 Chrome 打开调试；`--serve` 下系统剪贴板等 GUI 能力为桩，可接受。
- **检查清单**：
  - 首次打开出现权限授权页，逐项允许后页面才拿到数据；
  - 改 `plugin.json` 的权限列表会重新触发授权；
  - 控制台无 CSP 报错（所有脚本都在本地 `.js` 文件）；
  - `>ns:关键词` 结果列表、Enter 默认动作、右侧按钮动作都按 `references/command-list.md` 返回。

## 4. 打包

使用官方打包工具 `pluginpack`（Windows 版可从 Kite 官网「AI 辅助插件开发」页下载，文件名为 `pluginpack-windows-amd64.exe`）：

```sh
pluginpack-windows-amd64.exe -dir .\my-plugin -out .\dist
# 生成 .\dist\<id>-<version>.zip，并打印大小、SHA-256、包内文件列表
pluginpack-windows-amd64.exe -dir .\my-plugin -out .\dist -json   # 机器可读输出
```

打包约束（违反会被工具 / 官网拒绝）：

- zip 根目录**直接**是插件目录内容（`plugin.json`、`index.html` 在根），不能多套一层文件夹；
- zip ≤ 60 MB、单文件 ≤ 64 MB、解压总量 ≤ 200 MB、文件数 ≤ 5000、`plugin.json` ≤ 1 MB、图标 ≤ 128 KB；
- 禁止隐藏文件 / 目录、`.install.json`、`..` 路径穿越、绝对路径、反斜杠、符号链接、加密条目；
- `plugin.json` 声明的 `icon` 必须存在；位图（png / jpg / webp）会校验文件头，并作为官网市场卡片图标。

手动 zip 时也要满足以上要求；推荐始终用 `pluginpack`，它生成后会立即自检。

## 5. 发布到官网插件市场（引导用户上传）

**普通用户上传后不会直接上线，必须由管理员审核通过并签名后才公开**。把下面步骤交给用户：

1. 打开 Kite 官网（默认演示环境 `http://192.0.2.10:8090`，生产替换为实际域名）。
2. 登录 / 注册账号：首页顶栏「登录 / 注册」→ `account.html`，或直接进入「账号中心」。
3. 在「发布插件 / 上传新版本」区域选择或拖入打包好的 `<id>-<version>.zip`，填写简短更新说明，点击「上传并提交审核」。
4. 提交后版本状态为「待审核」；在「我的插件」中可查看每个版本的状态、拒绝原因与下载量。
   - 通过：管理员在「管理后台 → 审核队列」点击通过，官网生成 Ed25519 签名并立即公开到插件市场与官方 `registry.json`。
   - 拒绝：必须填写原因，作者在账号中心可见；修正代码、**提升 `version`** 后重新打包上传（同一版本号不能复用）。
   - 待审核 / 被拒绝的版本作者可以自行删除。
5. 发布后，管理员可在管理后台「市场配置与审计」复制官网的 `registry.json` 地址与公钥；在 Kite「插件管理 → 插件市场」填入后即可安装 / 更新你的插件。

**上传前检查**：

- 已用 `pluginpack` 打包，输出里有 `SHA-256`；
- `plugin.json` 的 `id` 未被别人占用（首次上传归当前账号所有）、`version` 高于已发布版本；
- `minAppVersion` 已声明（如 `0.18.0`），`category` 选 `dev` / `efficiency` / `integration` / `other`；
- 不含密钥 / 测试数据 / 隐藏文件；`icon` 是真实存在的图片。

常见错误与处理见 `references/publish.md`。

## 参考文件（按需读取）

- `references/manifest.md`：`plugin.json` 全部字段、默认值、校验规则、`settings[]` 类型。
- `references/bridge-api.md`：`window.kite` 桥、HTTP API、权限表、`api()` 模板。
- `references/command-list.md`：`>` 命令结果列表协议、动作回调、图标名、示例。
- `references/publish.md`：打包限制、官网账号中心上传、审核状态机、registry 与常见问题。
