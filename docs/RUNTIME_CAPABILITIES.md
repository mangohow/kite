# Kite Runtime 能力扩展设计

> 状态：M0–M4 已实现（HTTP/SSE、WebSocket、SSH/SFTP、Agent + 工具调用 + 上下文压缩 + 设置页全局配置，以及 filesystem 授权目录、oauth 通用 OAuth 2.0/OIDC、secrets 加密凭据库、socket TCP/UDP/TLS）；明确不提供 process（插件不能创建本地子进程）
> 目标版本：0.18+
>
> 实现差异说明：
> - WebSocket 与 SSH exec/shell 通过统一 `/api/stream` 复用通道；SFTP 小文件走 JSON base64、大文件走 HTTP 流式下载/上传；
> - Agent 工具执行复用隐藏页调度；Agent 全局配置存于 `kite` 设置页「Agent」页签（对应 AppConfig `agentContextWindow` / `agentCompressAt` / `agentMaxSteps` / `agentMaxToolResultChars`），对所有插件即时生效；
> - SSH 端口转发（流通道直连 + 127.0.0.1 本地回环监听）与跳板机（jump 配置 / jumpSessionId）已实现；Agent 支持逐 token 流式增量输出与内置工件读取工具 `runtime__read_artifact`（仅读取本会话被截断的工具结果工件）。
> 面向读者：Kite 维护者、插件开发者

## 1. 背景与目标

当前 Kite 的插件运行时提供存储、权限授权、命令、后台任务、OAuth（Go 侧注册服务）、大模型对话（单轮/消息数组）以及 MySQL / Redis / Docker / GitLab 领域接口。插件页面运行在独立 origin 的 WebView 沙箱里，CSP 只允许同源请求，所有能力通过 `window.kite` 桥与本地 `/api/<scope>/*` 暴露，由 Go 侧按 `plugin.json` 的 `permissions` 强制鉴权。

这带来一个结构性缺口：**除少量领域接口外，插件没有通用、可组合的“连接与执行”原语**。例如一个 SSH 管理插件需要：连接主机、认证、执行命令并流式读取输出、交互式终端、SFTP 文件管理、端口转发；一个 REST / 运维插件需要外部 HTTP、SSE、WebSocket；一个 AI 助手插件需要多轮会话、工具调用与上下文管理。这些能力不能靠现有 `shell` / `llm` / `docker` 等零散 scope 拼出来。

设计目标：

1. **通用原语优先**：提供连接、流、文件、凭据、Agent 等可组合原语，而不是继续为单个领域写死接口。
2. **零 Go 改动**：插件作者只用静态目录（`plugin.json` + HTML/JS/CSS）即可实现完整工具，运行时能力由 Kite 客户端统一提供。
3. **最小权限与显式同意**：每个新能力对应一个 `permission scope`，用户首次授权时能看懂“将要访问什么”，运行时执行时再次校验。
4. **可流式、可取消、可背压**：长连接/流式输出/大文件/多步 Agent 任务必须具备取消、超时、并发上限与背压，不能把 WebView 撑爆。
5. **安全默认（fail closed）**：不把宿主 token、保存的密钥、内网接口或任意文件系统悄悄暴露给插件；危险能力显式授权、可审计。

## 2. 能力全景

### 2.1 新增 scope 与桥接命名空间

| scope | 桥接对象 | 能力 | 优先级 | 风险 |
|---|---|---|---|---|
| `http` | `kite.http` / `kite.sse` | 外部 HTTP / HTTPS 请求、流式响应、SSE、下载到插件数据目录 | P0 | 中 |
| `websocket` | `kite.ws` | 外向 WebSocket / WSS 连接：文本、二进制、心跳、背压 | P0 | 中 |
| `ssh` | `kite.ssh` | SSH 会话、认证、exec、PTY shell、SFTP、隧道转发 | P0 | 高 |
| `agent` | `kite.agent` | 多轮 Agent 会话、流式事件、上下文压缩、插件工具注册与调用 | P0 | 中高 |
| `socket` | `kite.socket` | 原始 TCP / UDP / TLS 客户端连接 | P1 | 高 |
| `filesystem` | `kite.fs` | 用户授权目录/文件的读写、列目录、监听变更 | P1 | 高 |
| `oauth` | `kite.oauth` | 通配 OAuth 2.0 / OIDC PKCE 流程、令牌托管、请求自动注入 | P1 | 中 |
| `secrets` | `kite.secrets` | 插件专属加密凭据库、`secretRef` 引用凭据 | P2 | 中 |

> 现有 `shell` 只打开外部链接，`auth` 是 Go 侧注册的 OAuth 服务，`llm` 是直接对话接口，均保留兼容。`agent` 内部使用 Kite 已配置的 `LLMProfile`，但插件调用 `/api/llm/*` 仍按原规则需要 `llm` scope。
>
> **不提供 `process`**：插件不能启动本地子进程。需要执行远程命令请通过 `ssh`，本地操作通过 `filesystem`、`http`、`socket` 等受控原语完成。

### 2.2 后续可评估但暂不纳入首批

- 入站监听（本地 HTTP webhook / TCP server）：先不做，避免插件在用户机器开端口；OAuth 回调由 runtime 自己处理。
- 截屏、全局键鼠、剪贴板图片/文件：需要更细的隐私评审，放 P3。
- 浏览器自动化：依赖额外浏览器驱动，放 P3。
- 数据库通用 SQL 代理：已有 MySQL 等专用 scope；若未来有 PostgreSQL/SQLite 需求，再按同一模式扩展。

## 3. 通用基础设计

### 3.1 权限、同意与策略

1. **scope 与路径约定**：沿用 `authorizeAPI` 的首段路径校验（`/api/<scope>/*`），新增 scope 全部小写（满足 `plugin.json` 现有 `permissions` 校验）。
2. **同意文案**：在 `plugin_consent.go` 的 `permissionInfo` 中为每个新 scope 写清楚“能做什么、对用户意味着什么”。示例：
   - `http`：向任意 http/https 地址发起请求并读取响应；若声明 `secretRef`/`oauth` 注入，凭据由 runtime 填充。
   - `ssh`：以你提供的用户名与凭据连接远程 SSH 主机，执行命令、读写 SFTP 文件、建立转发；可记录主机指纹。
   - `agent`：使用「设置 → 大模型」中配置的模型进行多轮推理，并调用本插件声明的工具；对话内容会发送给模型提供方。
3. **per-plugin 策略**（runtime 持有，插件不可修改）：
   - 并发上限：每个插件同时存在的 session/stream 数（如 SSH 8、WS 16、HTTP 32）。
   - 单次限制：HTTP 响应 ≤ 默认 50MB（可流式下载到 `data/` 绕过内存限制）、SSE/WS 单帧上限、SSH 输出节流、Agent 轮数与 token 上限。
   - 审计：敏感能力（SSH 连接/命令、文件写入、Agent 工具调用、OAuth 授权）记录到宿主审计存储（不含明文密码/令牌）。
4. **敏感值不落日志**：HTTP 头 `Authorization` / `Cookie`、SSH 密码/私钥、OAuth token 在日志与错误信息中统一脱敏。
5. **内网与 TLS**：
   - `http` 仅允许 `http://` / `https://`；拒绝 `file:`、`ftp:`、`data:` 等。
   - 默认使用系统 CA、校验 TLS；`insecureSkipVerify: true` 必须由插件显式传，并在错误/日志标注；后续可在设置提供「禁止不安全 TLS」开关。
   - 允许访问局域网地址（大量运维插件需要），但默认阻止 `169.254.169.254` 等云元数据地址；重定向逐跳校验协议与策略。
   - 请求头过滤：不转发 `X-Kite-Token`、`X-Kite-Site`、`Host` 等内部/逐跳头。

### 3.2 统一流通道（Stream Channel）

HTTP 的请求/响应只适合半双工。SSH shell、WebSocket、TCP、进程 stdio 需要**全双工 + 多路复用**，因此先建立统一通道抽象：

- 每个插件页面（以及按需的隐藏执行页）可建立一个到本地 runtime 的 WebSocket 多路复用连接：`ws://127.0.0.1:<port>/api/stream?token=<plugin-token>`（仅回环，token 在本地 URL 中但绝不发往外部；也可通过 `Sec-WebSocket-Protocol` 传递）。
- 一个连接上按 `channelId` 复用多个流，消息采用「JSON 控制帧 + 二进制数据帧」：
  - 控制帧：`open` / `opened` / `send` / `data` / `end` / `close` / `error` / `resize` / `ack` / `ping`。
  - 数据帧：文本帧承载 UTF-8，二进制帧承载 `ArrayBuffer`；大块数据由 runtime 分片，单帧上限 256KB。
  - 背压：JS 侧与 Go 侧均有高水位队列（如 8MB / 通道），超过时暂停读取上游 / 暂停发送；`bufferedAmount` 暴露给插件。
- **能力路由**：`/api/stream` 作为受控入口，鉴权时先校验插件已授权，再在 `open` 时按 `kind` 校验对应 scope（`ssh` / `websocket` / `socket` / `filesystem`）。不允许仅凭 `stream` 绕过具体权限。
- **生命周期**：通道绑定 token/页面，页面关闭或插件禁用时自动关闭关联流；每通道有 idle timeout、最大生命周期与取消信号。
- 半双工能力（普通 HTTP、SFTP 读写、Agent SSE 事件）直接用 HTTP/SSE 端点，不必经过流通道。

### 3.3 凭据引用（secretRef）与凭据安全

- 新连接 API 支持两类凭据来源：
  1. **内联**：插件从自身设置/用户输入拿到的密码、私钥、Token（兼容直接传参）。
  2. **引用（推荐）**：`credentialRef` 指向 runtime 托管凭据，例如：
     - `settings:<key>`：`plugin.json` 的 `settings[]` 中已声明为 `password` 的字段；
     - `oauth:<providerId>`：`kite.oauth` 托管的访问令牌；
     - `vault:<name>`：`kite.secrets` 中的条目。
- runtime 在发起 HTTP/SSH 连接时服务端解析引用，**原始值不回传页面**；插件代码只能用不能读，便于实现“用户保存凭据、插件不可导出”的安全模型。
- 现有 `settings[]` 的 `password` 字段已加密落盘，新增 `secretRef` 解析复用同一份存储。

### 3.4 插件侧桥接约定

- `window.kite` 增加对应子对象，方法全部返回 Promise / AsyncIterable / 事件对象；未声明对应 scope 时返回明确的“未声明 `<scope>` 权限”错误桩（与现有桥接层一致）。
- `kite.capabilities` 返回当前客户端支持的能力与版本，插件可做渐进增强。
- 所有错误统一为 `Error` 且带 `code`（如 `PERMISSION_DENIED`、`TIMEOUT`、`UPSTREAM_ERROR`、`CANCELLED`、`LIMIT_EXCEEDED`），页面可直接展示 `message`。
- JS 侧所有对象都支持 `AbortSignal` 或返回 `{ cancel() }` 句柄，便于 UI 取消。

## 4. 网络与连接能力

### 4.1 `http`：外部 HTTP / HTTPS 与 SSE

**目标**：任何需要 REST / GraphQL / Webhook / SSE 的插件不再因 CSP 失效，也不需要 Go 后端。

**桥接 API 草案**

```js
// 与浏览器 fetch 同风格，返回真实 ReadableStream 响应（由 runtime 代理）
const res = await kite.http.fetch("https://api.example.com/items", {
  method: "POST",
  headers: { "Content-Type": "application/json" },
  body: JSON.stringify({ q: "kite" }),
  timeout: 30_000,
  auth: "oauth:github",        // 可选：runtime 注入 Authorization，插件看不到 token
  maxRedirects: 5,
  signal,
});
const data = await res.json();

// 下载到插件 data/ 目录（流式写盘，不占页面内存）
await kite.http.download(url, { dest: "downloads/report.pdf", signal });

// SSE：内建解析与可选自动重连
const sse = kite.sse.connect("https://api.example.com/events", {
  headers: { Accept: "text/event-stream" },
  lastEventId: "",
  onEvent(evt) { console.log(evt.event, evt.data, evt.id); },
  onError(err) {},
  autoReconnect: true,       // 尊重服务端 retry / Last-Event-ID
});
sse.close();
```

**HTTP 接口**

- `ANY /api/http/proxy?url=...`：同源代理，返回上游状态码/响应头/流式 body；供 `kite.http.fetch` 使用，也允许插件直接用原生 `fetch` 调同一路径处理流式响应（如 SSE）。
- `POST /api/http/request`：JSON 便捷接口（非流式场景），返回 `{ status, headers, bodyText?, bodyBase64?, finalUrl, truncated }`。
- `POST /api/http/download`：`{ url, dest, headers? }` 流式写入插件 `data/` 下相对路径（复用现有 `dataFs` 路径校验），返回大小与 SHA-256。

**细节**

- 支持方法、请求体（文本/二进制）、自定义请求头、超时、最大重定向次数、响应大小上限、取消。
- HTTP/2 由 Go `http.Client` 自动协商；保留 `Content-Type`、`Location` 等关键响应头，过滤 `Set-Cookie`（Cookie 可选用 per-plugin jar，默认不持久化第三方 Cookie）。
- 重定向每一跳校验 scheme 与敏感头（跨源时剥离 `Authorization` / `Cookie`）。
- SSE 使用流式 HTTP 代理 + Go/JS 侧解析 `id:`/`event:`/`data:`/`retry:`；支持 `Last-Event-ID`、自动重连（指数退避 + 服务端 retry）、取消；单事件/缓冲区上限防止脏流无限膨胀。

### 4.2 `websocket`：外向 WebSocket / WSS

**桥接 API 草案**

```js
const ws = await kite.ws.connect("wss://example.com/socket", {
  protocols: ["json.v1"],
  headers: { "X-Token": "..." },     // 或 auth: "oauth:..."
  timeout: 15_000,
});
ws.onOpen(() => {});
ws.onMessage(({ data, binary }) => { /* string | ArrayBuffer */ });
ws.onClose(({ code, reason }) => {});
ws.onError((err) => {});
ws.send(JSON.stringify({ type: "subscribe", channel: "logs" }));
ws.send(new Uint8Array([1, 2, 3]));        // 二进制帧
ws.close(1000, "bye");
```

**设计要点**

- runtime 侧用成熟纯 Go WebSocket 客户端拨号（可自定义 headers / subprotocol / TLS / 代理），不复用浏览器 `WebSocket`，从而绕过 CSP 且支持认证头。
- 通过统一 Stream Channel 与页面双向传输；文本与二进制帧区分保留；帧大小、发送队列、`bufferedAmount` 与背压。
- runtime 负责 ping/pong 与超时断线；断线通过 `onClose` 告知插件，重连策略由插件决定（或后续加 `autoReconnect` 选项）。
- 限制：单插件同时连接上限、连接超时、最大帧 16MB、空闲 ping 周期。

### 4.3 `ssh`：SSH 会话、SFTP 与隧道

**目标用例**：不写 Go 代码实现一个完整的 SSH 管理 / 运维工具：多主机连接、执行脚本并流式查看输出、交互式终端、SFTP 文件上传下载/浏览、端口转发。

**HTTP/桥接 API 草案**

```js
const sess = await kite.ssh.connect({
  host: "10.0.0.8",
  port: 22,
  username: "ops",
  auth: { passwordRef: "settings:sshPassword" },   // 或 privateKeyRef / 内联 privateKey
  hostKeyPolicy: "strict",                          // strict | accept-new | ask
  timeout: 10_000,
});

// 非交互执行：流式 stdout/stderr 与 exitCode
const result = await kite.ssh.exec(sess.id, "uptime", {
  onStdout: (chunk) => {},
  onStderr: (chunk) => {},
  timeout: 60_000,
});
// result: { exitCode, stdout, stderr, truncated }

// 交互式 PTY（可在插件里接 xterm.js）
const term = await kite.ssh.openShell(sess.id, { term: "xterm-256color", cols: 120, rows: 32 });
term.onData((chunk) => {});
term.write("ls -la\r");
term.resize(140, 40);
term.close();

// SFTP
const list = await kite.ssh.sftp.list(sess.id, "/var/log");
const content = await kite.ssh.sftp.readText(sess.id, "/etc/hosts");
await kite.ssh.sftp.writeText(sess.id, "/tmp/app.conf", "port=8080\n");
await kite.ssh.sftp.rename(sess.id, "/tmp/a", "/tmp/b");
await kite.ssh.sftp.remove(sess.id, "/tmp/old.log");
await kite.ssh.sftp.mkdir(sess.id, "/tmp/dir", { recursive: true });
// 大文件走 HTTP 流式接口 /api/ssh/sftp/read|write?session=...&path=...
// 或 kite.http 风格辅助：kite.ssh.sftp.download(sess.id, remotePath, pluginDataPath)

// 端口转发通道（直连远端目标，通过流通道复用；也支持 (sess, host, port, opts) 参数）
const tunnel = await kite.ssh.forward(sess, { host: "127.0.0.1", port: 6379 });
tunnel.onData((buf) => {}); tunnel.write(new Uint8Array([...])); tunnel.end();
// 本地回环监听转发（仅绑定 127.0.0.1，返回 { id, listen, target, stop() }）
const local = await kite.ssh.localForward(sess, { host: "127.0.0.1", port: 6379, listenPort: 0 });
const ls = await kite.ssh.localForwards();
await local.stop();

await kite.ssh.close(sess.id);
```

**认证与主机校验**

- 认证方式：`password`、`privateKey`（OpenSSH / PEM，支持 `passphrase`）、多方法组合；`keyboard-interactive` 可先返回 challenge 给插件?（或首版仅支持 password + publickey + none，复杂交互后置）。
- 主机密钥：默认读取 `%APPDATA%\kite\known_hosts`（首次可初始化）并严格校验；`ask` 策略下连接返回 `hostKeyUnknown` + `fingerprint`（SHA256），插件向用户展示后带 `trustFingerprint` 重试，runtime 才写入 known_hosts。`insecure` 仅显式选项并记录审计。
- 支持跳板机（`jump: sessionConfig` 或 `jumpSessionId`，在跳板机上 `direct-tcpip` 到目标，最多 2 层嵌套跳板；嵌套跳板连接随目标会话一起关闭）。

**传输与资源**

- SSE/HTTP 接口用于 exec 流式结果：`POST /api/ssh/exec` 返回 `text/event-stream` / NDJSON 事件（`stdout`/`stderr`/`exit`/`error`），或经流通道的双工数据。
- SFTP 大文件：`GET /api/ssh/sftp/read?session=&path=` 流式响应；`PUT /api/ssh/sftp/write` 流式上传；小文件提供 JSON base64 便捷接口。所有路径在远端由 SFTP 处理，不做本机路径拼接；处理 `..` 与空路径。
- 会话保存在 runtime 内存（含空闲超时，如 10 分钟无活动关闭；页面卸载/插件禁用时关闭全部会话与通道）；支持 keepalive。
- 依赖：复用已引入的 `golang.org/x/crypto/ssh`；SFTP 引入纯 Go `github.com/pkg/sftp`（客户端）。

### 4.4 `socket`：原始 TCP / UDP / TLS

为需要自定义协议（Redis 兼容、数据库、私有二进制协议、MQTT 等）的插件提供低层原语：

```js
const tcp = await kite.socket.connect({ host: "10.0.0.5", port: 9000, tls: false });
tcp.onData((buf) => {});
tcp.write(new Uint8Array([...]));
await tcp.end();

const udp = await kite.socket.udp({ host: "1.1.1.1", port: 53 });
udp.onMessage((buf, addr) => {});
udp.send(new Uint8Array([...]));
```

- 连接返回双工 Stream Channel；支持 TCP、TLS（`ca` / `cert` / `key` / `insecureSkipVerify` / SNI）、UDP 数据报。
- 仅客户端连接，不提供监听端口；限制并发、连接超时、空闲超时；`host` 解析与 SSH/HTTP 类似允许内网但可配置阻止元数据地址。
- 与 `ssh` 的 SFTP/转发、Agent 工具等复用同一通道封装。

## 5. 文件系统能力（`filesystem`）

现有 `storage` 只允许插件私有目录，`dialog` 只能选路径但不能读内容。需要保存 SSH 私钥、处理用户项目文件、监看目录的插件缺少合法且安全的通道。

- **授权模型（grant）**：插件调用 `kite.fs.pick({ mode: "file" | "directory" | "save", access: "read" | "write", title })` 弹出系统对话框；用户选中后生成 `grantId`（持久化在宿主配置，可在插件管理页查看/撤销）。后续所有操作只用 `{ grantId, path }`，**不接受任意绝对路径**。
- 支持 `read` / `write` 两种授权级别；写操作要求 write grant。路径解析后做 `EvalSymlinks` + 根目录前缀校验，禁止逃逸；单文件默认上限 64MB（大文件可流式接口）；删除默认进系统回收站或明确接口。
- API：`list` / `stat` / `readText` / `readBytes` / `write` / `mkdir` / `rename` / `remove` / `copy` / `watch`（fsnotify，事件经流通道推送）/ `pick` / `revoke`。读取文本/二进制以 Blob/ArrayBuffer 形式返回给页面；写入同样支持字符串/ArrayBuffer。
- 用户撤销 grant、拔掉磁盘或插件卸载时，runtime 立即拒绝后续调用并关闭 watcher。
- 与 `storage` 的区别：`storage` 无授权直接可用（插件私有目录）；`filesystem` 必须经用户逐次选择目录产生的授权。

## 6. `oauth` 与 `secrets`

### 6.1 通用 OAuth 2.0 / OIDC（`oauth`）

现状 `auth` scope 依赖 Go 侧 `registerOAuthService`，外部插件无法零 Go 代码接入任何第三方 OAuth。设计 runtime 提供通用 OAuth 引擎：

```js
const account = await kite.oauth.authorize({
  provider: "github",                   // 插件自定义 provider 标识（按插件隔离）
  authorizationUrl: "https://github.com/login/oauth/authorize",
  tokenUrl: "https://github.com/login/oauth/access_token",
  clientId: "...",
  clientSecretRef: "settings:clientSecret",  // 不暴露明文
  scopes: ["repo", "read:user"],
  pkce: true,
  useLoopback: true,                    // 由 runtime 起临时 127.0.0.1 回环接收 code
});
// 返回 { accountId, provider, status, expiresAt }，不返回原始 token

const res = await kite.http.fetch("https://api.github.com/user", {
  auth: "oauth:github",                 // runtime 自动加 Authorization；过期自动刷新
});
await kite.oauth.logout("github");
```

- runtime 负责 PKCE、state、回环回调、刷新令牌、加密存储（复用现有 DPAPI / AES-256-GCM 凭据机制）与/或 401 自动刷新重试一次。
- provider 配置按插件隔离存储；支持 `client_credentials` 或仅 bearer token 注入的场景；`auth` 注入仅允许用于同 provider 授权的目标站点，避免把 token 发到别处（插件可显式指定 `allowedHosts` 或由 runtime 按 provider 域名绑定）。
- 仍保留现有 `auth` scope/接口兼容（GitLab 插件等）。

### 6.2 插件加密凭据库（`secrets`）

为不想把凭据放在插件设置表单/本地存储的插件提供简单加密 KV：

- `kite.secrets.set(key, value)` / `get(key)` / `remove(key)` / `list()`（只返回 key 与元信息）；服务端以 `enc:v1:` 加密写入宿主数据目录，不落明文。
- 更推荐与 `secretRef` 组合：UI 表单写 `password` 设置，连接 API 用 `settings:<key>` 引用；或 `secrets` 保存长期 token 给 runtime 使用。
- 与 `storage` 的区别：禁止存入普通业务数据，仅凭据/密钥；可设 TTL 元信息（后续）。

## 7. Agent 子系统（`agent`）

### 7.1 目标与非目标

- **目标**：插件能用运行时提供的 Agent 能力实现自己的 AI 助手/自动化 Agent：多轮持久化会话、流式输出、模型工具调用、插件自定义工具、上下文压缩、取消与配额；实现者只需写页面 UI 与工具函数。
- **非目标**：不做内置通用 Chat 页面（那是插件 UI 的事）；不让模型绕过插件权限或直接访问未声明 scope；首版不实现多 Agent 编排/Agent 间对话（留给后续）。

### 7.2 会话模型与接口

**数据模型**

- `AgentSession`：`id`、`pluginId`、`modelProfileId`、`systemPrompt`、`temperature`、`maxTokens`、`maxSteps`、`contextBudget`、`tools`（允许的工具集合）、`toolApproval`（`auto` / `confirm`）、`createdAt`、`updatedAt`、`summaryState`。
- `AgentMessage`：`id`、`sessionId`、`seq`、`role`（`system` / `user` / `assistant` / `tool`）、`content`、`toolCalls[]`、`toolCallId`、`name`、`pinned`、`compressed`（是否已折叠进摘要）、`createdAt`、`usage`。
- `AgentToolCall`：`id`、`sessionId`、`runId`、`tool`、`arguments`、`result`、`isError`、`status`、`startedAt`、`endedAt`。
- 存储在宿主 SQLite（`kite.db` 新表 `agent_sessions` / `agent_messages` / `agent_runs` / `agent_tool_calls`），按 `pluginId` 隔离；插件卸载/用户清理会话时级联删除。完整原始消息始终保留，压缩只影响发送给模型的视图。

**HTTP API**

| 方法 / 路径 | 说明 |
|---|---|
| `POST /api/agent/sessions` | 创建会话（模型 profile、system、工具集、上下文预算等） |
| `GET /api/agent/sessions` / `GET /api/agent/sessions/{id}` | 列表 / 详情 |
| `DELETE /api/agent/sessions/{id}` | 删除会话与消息 |
| `GET /api/agent/sessions/{id}/messages` | 历史（含 tool 消息；`?view=model` 可看压缩后的模型视图） |
| `POST /api/agent/sessions/{id}/runs` | 发送用户消息并运行 Agent；`Accept: text/event-stream` 返回 SSE 事件流 |
| `POST /api/agent/runs/{id}/cancel` | 取消进行中的运行（中断模型流/工具等待） |
| `POST /api/agent/sessions/{id}/compress` | 手动触发上下文压缩 |
| `GET /api/agent/tools` | 当前插件可用的工具清单（含本插件声明工具与允许的 runtime 工具） |
| `POST /api/agent/tools/{name}/invoke` | 调试用直接调用工具（可选） |

**SSE 事件格式**（`data: {json}\n\n`）

```json
{"type":"run.started","runId":"r_123","sessionId":"s_1"}
{"type":"message.delta","text":"..."}
{"type":"tool.call","callId":"c_1","name":"my_plugin.search_notes","arguments":{"q":"部署"}}
{"type":"tool.result","callId":"c_1","isError":false,"preview":"..."}
{"type":"context.compressed","summaryId":"sum_1","beforeTokens":28000,"afterTokens":9000,"covered":12}
{"type":"message.completed","content":"...","usage":{"prompt_tokens":...,"completion_tokens":...}}
{"type":"run.completed","finishReason":"stop"}
{"type":"run.error","code":"...","message":"..."}
```

**桥接草案**

```js
const session = await kite.agent.createSession({
  model: "default",                 // 或 LLMProfile id；null 用默认
  system: "你是运维助手，优先使用本插件工具。",
  tools: ["self"],                   // 默认仅本插件工具；见 7.3
  contextBudget: { contextWindow: 64_000, reserveOutput: 4_000 },
  maxSteps: 8,
});

const run = kite.agent.run(session.id, "帮我查看所有机器的磁盘使用率", {
  onEvent(ev) { /* message.delta / tool.call / ... */ },
  signal,
});
const final = await run.result;      // { content, messages?, usage, finishReason }
```

插件也可以不创建会话，用 `kite.agent.chat({ model, system, tools }, message, { onEvent })` 一次性运行（内部自动建/回收 ephemeral session）。

### 7.3 工具注册与调用

**工具声明（`plugin.json`，可被市场与授权页展示、被发现）**

```json
{
  "permissions": ["agent", "ssh", "storage"],
  "agentTools": [
    {
      "name": "list_servers",
      "description": "列出插件中已保存的 SSH 服务器（不含密码）",
      "inputSchema": {
        "type": "object",
        "properties": { "tag": { "type": "string" } },
        "additionalProperties": false
      }
    },
    {
      "name": "run_ssh_command",
      "description": "在指定服务器执行命令并返回输出",
      "inputSchema": {
        "type": "object",
        "properties": {
          "serverId": { "type": "string" },
          "command": { "type": "string" }
        },
        "required": ["serverId", "command"]
      }
    }
  ]
}
```

**处理器注册（插件页面 JS）**

```js
kite.agent.onToolCall("list_servers", async (args, ctx) => {
  // ctx: { callId, sessionId, signal, toolName }
  return { content: JSON.stringify(loadServers().filter(...)) };
});

kite.agent.onToolCall("run_ssh_command", async ({ serverId, command }, ctx) => {
  const r = await kite.ssh.exec(serverId, command, { timeout: 20_000 });
  return {
    content: r.stdout + (r.stderr ? "\n[stderr]\n" + r.stderr : ""),
    isError: r.exitCode !== 0,
  };
});
```

设计要点：

- **发现与执行分离**：`plugin.json.agentTools` 是权威元数据（名称、描述、JSON Schema），保证模型选择工具、审核者查看权限时无需打开页面；实际执行由 `kite.agent.onToolCall` 绑定。页面加载时同步注册；运行前 runtime 通过隐藏窗口（复用 `plugin_hidden.go`）拉起插件页等待 handler 就绪，再经统一 dispatcher 调用（类似 `onCommand` / `onScheduleTrigger` 的 `__kite_*` 入口）。
- 工具名全局唯一化：模型侧看到 `<pluginId>.<toolName>` 或 `pluginId__toolName`；调用时 runtime 反解归属。**默认 `tools: ["self"]` 只允许本插件工具**；跨插件工具需用户在会话/插件授权中显式允许（未来版本），首版不做跨插件工具以防权限混淆。
- 参数校验：runtime 用 JSON Schema 子集（`type` / `properties` / `required` / `enum` / `additionalProperties` / 基础数组约束）在调用前校验；不通过直接以 tool error 返回模型而不是抛异常。
- 结果限制：单次结果默认 ≤ 64KB（超限截断并注明）；返回 JSON 可序列化值；支持 `{ content, isError?, metadata? }` 或字符串简写。大输出保存为 session artifact（见 7.5），模型可后续分页读取。
- 执行控制：每插件并发 tool 调用默认 1–2（可配置上限），单次超时默认 30s，可被 `run.cancel` 取消（销毁等待中的隐藏页请求/停止发送）；工具抛错/超时以 `isError:true` 的 tool 消息回传模型，让模型自行决策重试或解释。
- 工具调用的安全性：工具运行在插件自己的 token 与权限之下，模型输出只是“请求”，不能绕过 runtime 对 scope 的鉴权；`toolApproval: "confirm"` 时 runtime 先发 `tool.confirmation` 事件并等待插件/用户确认（通过 HTTP 端点答复），首版可先实现 `auto` 并在 UI 显示 `tool.call` 事件。

### 7.4 模型适配与工具调用循环

- **适配器接口**（内部）：`Chat(ctx, profile, messages, tools, opts, onDelta) → (assistantMsg, usage, error)`；首版实现 OpenAI 兼容 `POST /chat/completions`：
  - 非流式与流式均支持 `tools` / `tool_calls`（含流式 `delta.tool_calls` 聚合）；
  - 解析 `assistant.content` 与 `assistant.tool_calls`（`id` / `function.name` / `function.arguments`），把 JSON 参数原样作为 `arguments` 传给插件（并展示在事件中）；
  - 模型不支持 tools（返回 400/字段不识别）时给出明确错误提示，或回退到受控的文本工具协议（P1 可选项，避免不同 provider 差异）。
- **运行循环**（Go 侧 `AgentRunner`）：
  1. 载入 session 原始消息 → 构造模型视图（注入摘要、保护最近轮次、压缩）→ 调用模型；
  2. 若 assistant 返回 `tool_calls`：按顺序/有界并发执行工具（经 7.3），把每个 tool 结果写为新 `tool` 消息；记录 `AgentToolCall`，重复调用步骤直到无工具调用或达到 `maxSteps`；
  3. 直到 assistant 返回最终文本或触发 stop/maxSteps/取消；
  4. 整个过程写入消息历史、usage 与审计记录；SSE 事件实时推送给插件 UI。
- **取消**：`cancel` 通过 `context.WithCancel` 终止模型流读取、取消工具调用并等待清理；已产生的部分输出保留并标记 `cancelled`。
- **模型配置**：复用现有 `LLMProfile` 与 `chatCompletionStream` 逻辑，新增可选 `contextWindow` 字段（缺省给保守值并在 UI 可配置）；Agent 使用默认 profile 或显式 `model`。

### 7.5 上下文压缩（Context Compression）

上下文增长来源：多轮对话、工具调用参数/结果（容易爆炸）、系统提示。采用**分层预算 + 增量摘要 + 工件外置**：

1. **Token 预算**：`contextWindow`（模型配置/会话覆盖）− `maxTokens` 输出预留 − 安全余量（如 5–10%）；无精确 tokenizer 时用保守估算（CJK 按 ~1.5–2 字符/token，ASCII 按 ~4 字符/token，附带 `usage.prompt_tokens` 校正）。
2. **工具输出截断/工件化**：单条工具结果超过 `maxToolResultChars`（如 24k 字符）时截断，保留开头/结尾 + 提示；完整内容写 `agent-data/<pluginId>/<sessionId>/artifacts/<callId>.txt`，并在 tool 消息中注明 `artifact` id；runtime 提供内置工具 `agent.read_artifact`（按字符范围分页读取）供模型需要时取回。
3. **触发条件**：每次模型调用前估算视图 token；超过阈值（默认预算的 70%）时执行压缩。也支持 `POST .../compress` 手动触发。压缩目标：降到预算的 40–50%。
4. **保留策略**：
   - 始终保留：system 提示、当前 pinned 消息、最近 N 轮（默认 6–8 条消息或最近 2 个完整 tool-call 组），不拆断 assistant tool_calls 与其 tool 结果配对；
   - 被压缩范围：较早的 user/assistant/tool 消息（连续区间）。
5. **摘要生成**：把旧摘要（若有）+ 待压缩消息送入模型（低 temperature，独立 `summary` prompt，输出固定结构：目标与约束 / 关键事实 / 已做决定 / 未决问题 / 重要标识符与路径 / 工具结果要点 / 时间线），生成新摘要 `summary_vN` 替代旧摘要，并标记被覆盖消息 `compressed=true`；原消息保留在 DB（可回看原始记录）。
6. **事件与统计**：发 `context.compressed` 事件（含前后 token 估算、覆盖消息数、摘要 id）；摘要持久化以便重启恢复；连续压缩失败时降级为硬截断最老消息并记录 warning。
7. **摘要可见性/可控**：插件可在 UI 展示“已压缩历史 N 条”，`GET messages?view=model` 查看模型将看到的内容；支持手动 `compress` 与关闭自动压缩（`contextBudget.autoCompress=false`）。

### 7.6 内置工具与隐私

- Agent 默认只提供内置工件读取工具 `runtime__read_artifact`（仅分页读取本会话被截断工具结果写入的工件，不能访问其他文件或网络）；其余工具只调用本插件声明的 `agentTools`。后续可评估提供 `runtime.now`、`runtime.http` 等内置工具，但必须按当前插件 scope 做二次鉴权并在会话配置中显式启用。
- UI 提示：Agent 会话会把消息、工具描述与工具结果发送给所选模型提供方；插件应在首次使用前告知用户，runtime 的 `permissionInfo` 也应明确这一点。
- 模型输出、工具参数、工具结果全部视为不可信数据：runtime 只做结构校验与权限裁决，不执行模型生成的任意代码；工具实现由插件自己负责。

## 8. 其他建议能力（评估顺序）

| 能力 | 设计摘要 | 优先级 |
|---|---|---|
| 剪贴板富媒体 | `clipboard` 扩展支持 `image/png`、文件列表、HTML；分别按类型授权/读取大小限制 | P2 |
| 系统 shell 扩展 | 现有 `shell` 增加 `openPath` / `revealInFolder` / `openWith`（受路径 grant 或已知路径限制） | P1 |
| `oauth` 多 provider 模板 | 常见 OAuth provider 预设（GitHub/Google/Notion/Slack 等）只是方便配置，不是权限边界 | P2 |
| 本地通知交互 | 通知按钮回调、通知中心历史 | P3 |
| 插件间工具总线 | 跨插件工具调用（经用户同意，按 provider 授权 + 逐次确认） | P2/P3 |
| 工作流/任务编排 | 在 `schedule` + `agent` 之上提供持久化的多步骤 job 队列 | P3 |

## 9. 安全边界与审计矩阵

| 能力 | 默认策略 | 明示选项 | 审计事件 |
|---|---|---|---|
| `http` | 仅 http/https；TLS 校验；阻止元数据地址；头部过滤 | `insecureSkipVerify`、自定义 CA/代理、Cookie jar | 域名/状态码（脱敏） |
| `websocket` | wss 推荐；头部过滤；帧上限 | 自定义 headers、子协议、insecure | 目标 host/close code |
| `ssh` | 主机密钥严格；空闲超时；会话上限 | `ask` 指纹确认、`insecure` | 主机/端口/用户名/命令摘要（不记录密码） |
| `socket` | 仅出站；并发/超时限制 | TLS 证书/跳过校验 | 目标地址 |
| `filesystem` | 只能访问用户对话框选中的 grant；根目录受限；读/写分离 | 是否允许写、是否递归删除 | 操作类型/grant/路径（可脱敏） |
| `oauth` | 强制 PKCE + state；令牌加密存储且不回传 | provider 配置、scoped token 注入 | 授权/刷新/登出 |
| `secrets` | 仅本插件可见；密文落盘；日志脱敏 | key 列表元信息 | 读写 key 名 |
| `agent` | 仅自有工具；工具参数校验；步数/输出上限；取消 | 手动压缩、审批模式 | 会话/run/工具名/错误（内容按需） |

通用限制：每个 scope 的并发与内存/字节额度、单请求超时、错误统一不透传内部路径；所有监听仅在 `127.0.0.1`；插件 token 绝不进入上游请求。

## 10. 实施路线图

### M0 基础设施（约 1 个迭代）
- 新增权限 `http` / `websocket` / `ssh` / `agent` / `socket` / `filesystem` / `oauth` / `secrets` 的 `permissionInfo` 文案与 `authorizeAPI` 路由白名单；
- 统一 Stream Channel：Go 侧 WebSocket 多路复用服务端 + `plugin_bridge.go` JS 客户端（`kite.capabilities`、握手、背压、取消、限流）；
- 审计与通用 HTTP/流限额中间件；测试：权限拒绝矩阵、通道多路复用回显、取消/背压。

### M1 网络包（P0 核心）
- `http`（含 `proxy`、`request`、`download`、`sse`）与 `websocket`；
- 测试：`httptest` 上游（重定向/头部过滤/超时/大响应/SSE）、本地 WebSocket echo server（文本/二进制/关闭码/取消）；
- 文档与 SKILL/官网更新（待实现后同步）。

### M2 SSH 包（P0 核心）
- `ssh`：`connect` / `exec` / `openShell` / `sftp.*` / `forward`、known_hosts、跳板机；
- 测试：进程内 SSH+SFTP 服务器（`x/crypto/ssh` 自建测试 server + `pkg/sftp` server），覆盖认证失败、主机指纹询问、流式 stdout/stderr、退出码、PTY resize、SFTP 读写/列表/路径。
- 示例：在示例或文档中给出 SSH 管理插件骨架（多主机配置、终端、文件树）。

### M3 Agent 核心（P0/P1）
- `agent` scope + 会话/消息/运行表 + SSE API；
- 工具发现（manifest `agentTools`）与隐藏页 dispatch（`onToolCall`）；tools 字段校验；
- OpenAI-compatible tool-calling 适配（流式聚合）；
- 上下文压缩（摘要 + 工具结果工件化 + 手动压缩）；配额/取消/测试（假 LLM server 返回 tool_calls 多轮脚本）。

### M4 扩展包（P1/P2）
- `filesystem`（grant + watcher）、`oauth` 通用 PKCE + 请求鉴权注入、`secrets` 凭据库；
- `socket`（TCP / UDP / TLS 出站）；
- **不提供 `process`**：插件不能启动本地子进程（安全边界，不允许任何 scope 绕过）。

**依赖变更**（纯 Go，无 cgo）：
- WebSocket：`github.com/coder/websocket`（或等价纯 Go 库）；
- SFTP：`github.com/pkg/sftp`；
- 其余复用已有 `golang.org/x/crypto/ssh`、标准库 `net/http`、`fsnotify`。

## 11. 兼容性与验收

- 所有新 scope 均为可选；旧插件不声明则完全不受影响，`plugin.json` 校验规则兼容历史清单。
- 每个新能力必须提供：权限拒绝测试、正常路径测试、取消/超时测试、限额测试、错误语义测试；跨平台（至少 Windows + 单元测试可在 Linux CI）。
- 官网文档与 `kite-plugin-dev` SKILL 需同步更新（新增 scope 表、API 契约、示例与 FAQ）；发布前检查清单补充新 scope 的声明建议。
- 首个落地验收：示例插件能通过 `kite.ssh` 实现连接主机 → 执行命令 → 交互终端 → 上传下载文件；通过 `kite.http`/`kite.sse`/`kite.ws` 调用外部服务；通过 `kite.agent` 完成带自定义工具的多轮任务且触发一次自动上下文压缩。

## 12. 落地决策（默认值）

1. 桥接统一挂在 `window.kite.<domain>`，与现有 `window.kite` 命名空间一致；不新增第二套全局对象。
2. 全双工统一走本地 WebSocket 多路复用 `/api/stream`；半双工走 HTTP/SSE，减少通道复杂度。
3. SSH 默认严格校验主机指纹（known_hosts），首次未知主机由插件展示指纹后用户确认；`insecure` 仅显式选项。
4. Agent 工具默认只允许本插件声明的工具；跨插件工具留待后续带用户确认的实现。
5. 上下文压缩仅改变“发给模型的视图”，原始消息始终保留；摘要与工件可审计可回看。
6. 不提供本地子进程能力：插件不能创建进程；`process` 不在权限体系与流通道中注册。
