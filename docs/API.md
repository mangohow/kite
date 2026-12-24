# Kite API 参考

本文档分三部分：

1. 宿主本地 API（插件页面 / 宿主设置页调用的 `http://127.0.0.1:<port>/api/*`）
2. 官网后端 API（`cmd/site`，`/api/*`，MySQL 存储）
3. 错误与鉴权约定

更偏开发流程的说明见 `docs/PLUGIN_DEV.md`、`site/ai.html`、`skills/kite-plugin-dev/SKILL.md`。

---

## 1. 宿主本地 API

服务只监听 `127.0.0.1:<随机端口>`（每个插件还有自己的独立 origin 端口）。所有请求带 `X-Kite-Token: <token>`；token 来自页面 URL `#token=...`（插件页）或宿主窗口启动参数（管理 / 设置 / 授权页）。

### 1.1 鉴权模型

- 宿主页面 token：`apiToken`，可访问全部接口（含 `/api/plugins/*`、`/api/market/*`、`/api/appearance`、`/api/update/*`、`/api/settings*`、`/api/schedules*` 等）。
- 插件 token：只能访问该插件 `plugin.json` 的 `permissions` 声明的 scope；`kv` 默认授予；`/api/plugin/open-self` 与 `/api/plugin/settings` 对自身 token 默认开放；`/api/plugins/*`、`/api/market/*`、`/api/appearance`、`/api/update/*` 对插件 token 一律 403。
- 插件权限需用户授权（首次打开或权限变化时弹窗）；未授权 / 被拒绝 / 权限列表变化后旧授权失效 → 403。

### 1.2 通用 / 宿主基础能力

| 方法与路径 | 请求 / 说明 | 权限 |
|---|---|---|
| `GET /api/clipboard` | 返回 `{text}` | `clipboard` |
| `POST /api/clipboard` | `{text}` 写入剪贴板 | `clipboard` |
| `POST /api/notification` | `{title, body, silent?}` 发送系统通知 | `notification` |
| `POST /api/shell/open-external` | `{url}` 用默认程序打开 http(s) / mailto | `shell` |
| `POST /api/dialog/open` | `{title?, directory?, multiple?, filters?}` → `{paths}` | `dialog` |
| `POST /api/plugin/open-self` | 打开 / 聚焦当前插件自己的窗口（仅插件 token） | 无 |
| `GET /api/plugin/settings` | 返回 `{settings, secretsSet}`（生效值；password 不回显） | 无 |
| `POST /api/plugin/settings` | `{values: {...}}` 按 `settings[]` schema 校验并保存 | 无 |
| `GET /api/kv/{key}` | 返回 `{exists, value}`；`GET /api/kv` → `{keys}` | `kv`（默认） |
| `POST /api/kv/{key}` | `{value}` 任意 JSON（≤1MB） | `kv` |
| `DELETE /api/kv/{key}` | 删除 key | `kv` |
| `GET /api/settings` | 宿主快捷键 / 提示 / 版本 / 语言等 | 宿主 |
| `POST /api/settings` | `{shortcut}` 更新全局快捷键 | 宿主 |
| `GET/POST /api/appearance` | 不透明度、壁纸、主题（auto/light/dark）、模糊、压暗、语言（zh-CN/en） | 宿主 |
| `GET/POST /api/update/check`、`POST /api/update/install` | 自动更新检查 / 安装（签名验证由 MyGo updater 完成） | 宿主 |

### 1.3 插件私有存储（`storage` scope）

| 方法与路径 | 说明 |
|---|---|
| `GET /api/storage/kv?key=`、`POST /api/storage/kv {key,value}`、`DELETE /api/storage/kv?key=` | 插件私有 SQLite KV（单值 ≤ 1MB） |
| `GET /api/storage/doc?id=`、`POST /api/storage/doc/put`、`POST /api/storage/doc/remove` | 乐观并发文档（`_rev` CAS，冲突 409） |
| `GET /api/storage/fs/list?path=`、`GET /api/storage/fs/read?path=`、`POST /api/storage/fs/write {path,content}`、`POST /api/storage/fs/remove {path}` | `data/` 内相对路径文件（≤ 8MB；保留 `data.db*`） |
| `GET /api/storage/path?kind=tmp|cache&name=` | 返回安全绝对路径（tmp / cache） |

目录：`%APPDATA%\kite\plugin-data\<id>/{data,tmp,cache}`；卸载默认保留数据，`{removeData:true}` 才清除。

### 1.4 后台任务（`schedule` scope）

| 方法与路径 | 说明 |
|---|---|
| `POST /api/schedule/register` | `{code, cron? | interval? | oneShot?, payload?, mode?}` 注册 / 更新；返回 `{code}` |
| `POST /api/schedule/remove` | `{code}` 取消并删除定义 |
| `GET /api/schedules` | 宿主设置页：任务列表 + 统计（仅宿主 token） |
| `POST /api/schedules/toggle` | `{pluginId, code, enabled}`（仅宿主） |
| `POST /api/schedules/run` | `{pluginId, code}` 同步执行一次并记录（仅宿主） |
| `POST /api/schedules/delete` | `{pluginId, code}` 删除任务与运行记录（仅宿主） |
| `GET /api/schedules/runs?pluginId=&code=&limit=` | 运行记录（仅宿主） |

### 1.5 命令系统（`commands` scope）

| 方法与路径 | 说明 |
|---|---|
| `POST /api/commands/register` | `{namespace,label,hint,keywords?,match?,authService?}` 注册 / 更新插件命令；或静态 `plugin.json` 的 `registryCommands` |
| `POST /api/commands/unregister` | `{namespace}` 取消注册（可选） |

插件命令由宿主通过 `untusted` 页面 `window.utools.onCommand` / `onCommandAction` 执行；返回结构见 `skills/kite-plugin-dev/references/command-list.md`。

### 1.6 文件搜索（`files` scope / 宿主设置页）

| 方法与路径 | 说明 |
|---|---|
| `POST /api/files/test` | 检测搜索通道；带 `query` 时真实搜索并返回 `{ok, source, results}`；`source ∈ everything / es / bundled / minimal` |
| `GET/POST /api/settings/files` | 仅宿主：读取 / 保存 `roots`、`everythingHost`、`everythingPort`、`esPath`（校验目录存在、端口 0–65535、es 文件） |
| `POST /api/settings/files/test` | 仅宿主：通道探测 + 测试搜索 |

### 1.7 大模型（`llm` scope）

| 方法与路径 | 说明 |
|---|---|
| `GET /api/llm/models` | 插件 / 宿主：`{models:[{id,name,model}], defaultId}`（不含 Key / Base URL） |
| `POST /api/llm/chat` | `{modelId?, messages:[{role,content}], stream?}`；流式为 SSE；插件调用会按问题裁剪 MySQL schema（见 `plugin_mysql_ai.go`） |
| `GET/POST/DELETE /api/llm/profiles`、`POST /api/llm/default`、`POST /api/llm/test` | 仅宿主：模型配置管理（密码加密，不回显） |

### 1.8 数据库 / Docker / GitLab 能力（出厂插件使用）

- **MySQL**（`mysql`）：`/api/mysql/conns`（GET/POST/DELETE，密码/SSH 密码加密不回显）、`/api/mysql/test`、`/api/mysql/databases`、`/api/mysql/tables`、`/api/mysql/columns`、`/api/mysql/query`、`/api/mysql/ddl`、`/api/mysql/schema`、`/api/mysql/objects`、`/api/mysql/status`、`/api/mysql/processlist`、`/api/mysql/kill`、`/api/mysql/cancel`、`/api/mysql/row`、`/api/mysql/create-table`、`/api/mysql/alter-table`、`/api/mysql/export`、`/api/mysql/import`、`/api/mysql/import-rows`、`/api/mysql/generate`、`/api/mysql/database`。
- **Redis**（`redis`）：`/api/redis/conns`、`/api/redis/test`、`/api/redis/databases`、`/api/redis/scan`（`pattern/cursor/count/type`）、`/api/redis/key`（`offset/cursor/limit/start` 分页）、`/api/redis/set`、`/api/redis/edit`（`hset/hdel/rpush/lpush/lset/lrem/sadd/srem/zadd/zrem/xadd/xdel/expire/persist`）、`/api/redis/delete`、`/api/redis/cmd`、`/api/redis/info`。
- **Docker**（`docker`）：`/api/docker/conns`、`/api/docker/test`、`/api/docker/overview`、`/api/docker/containers`、`/api/docker/container`（详情/动作/logs/stats/exec/files/run/remove）、`/api/docker/images`（pull/push/tag/build/history/export/import/prune/remove）、`/api/docker/volumes|networks`（create/remove/prune）、`/api/docker/events/stream`、`/api/docker/exec/ws`（WebSocket TTY）、`/api/docker/prune`。
- **GitLab**（`gitlab`）：`GET /api/gitlab/projects?q=`（经宿主 OAuth 令牌；未授权返回 401 `{authRequired:"gitlab"}`）；`/api/auth/status|oauth/start|logout` 与 `auth` scope。

### 1.9 插件管理 / 市场（仅宿主）

| 方法与路径 | 说明 |
|---|---|
| `GET /api/plugins` | 插件列表（版本、来源、授权状态、兼容性等） |
| `POST /api/plugins/open|disable|enable|reload|rollback|uninstall|reset-bundled` | 打开 / 禁用 / 启用 / 重载 / 版本回滚（最多 3 份备份）/ 卸载（可选 `removeData`）/ 恢复出厂 |
| `GET/POST /api/plugins/consent` | 查询 / 记录权限授权（`approvedPlugins`） |
| `GET/POST /api/plugins/settings` | 插件设置（宿主页） |
| `/api/plugins/dev-links` | 本地开发绑定（插件 id → 源码目录，热加载） |
| `GET/POST /api/market/config`、`/api/market/list`、`/api/market/install`、`/api/market/install-upload` | 市场配置（registryUrl + trustedKeys）/ 列表（有更新提示）/ 安装更新（强制 Ed25519 验签 + sha256）/ 本地上传 zip 安装 |
| `GET /api/settings/files`、`/api/schedules*` | 见 1.4 / 1.6 |

---

## 2. 官网后端 API（`cmd/site`）

基础地址：`SITE_URL`（演示环境 `http://192.0.2.10:8090`）。数据存于 MySQL（`-mysql-dsn` / `KITE_SITE_MYSQL_DSN`）；文件存 `-data` 目录。会话 Cookie：`kite_sid`（HttpOnly、SameSite=Lax；HTTPS 自动 Secure）。**所有非 GET/HEAD/OPTIONS 请求必须带 `X-Kite-Site: 1`**，防 CSRF。

### 2.1 公开接口

| 方法与路径 | 说明 |
|---|---|
| `GET /api/health` | `{ok,service,version,storage:"mysql"}` |
| `GET /api/auth/me` | `{authenticated, user?}` |
| `POST /api/auth/register` | `{username,email,password,displayName?}`（用户名 3–32 位 `[A-Za-z0-9_.-]`；密码 ≥ 8）→ 201，自动登录 |
| `POST /api/auth/login` | `{login,password}`（login 可用户名或邮箱） |
| `POST /api/auth/logout` | 退出并清 Cookie |
| `PATCH /api/auth/me` | `{displayName?,email?}`（需登录） |
| `POST /api/auth/password` | `{currentPassword,newPassword}`，吊销该账号其它会话 |
| `GET /api/installers` | 安装包版本列表 + `latest` 当前版本 |
| `GET /api/installers/latest/download` | 下载当前版本（支持 Range/HEAD；附件名；累计下载量） |
| `GET /api/installers/{id}/download` | 下载指定版本 |
| `GET /api/market/plugins?q=` | 已审核发布的插件（最新已通过版本、版本历史、下载量、图标 URL） |
| `GET /api/market/plugins/{id}` | 插件详情 + 版本列表 |
| `GET /api/market/plugins/{id}/icon` | 最新版位图图标（独立 CSP；无图标 404） |
| `GET /api/market/plugins/{id}/download`、`/versions/{version}/download` | 下载最新 / 指定**已通过**版本 zip |
| `GET /api/market/registry.json` | 兼容 Kite 客户端的签名 registry（`sha256`、Ed25519 `signature` 对 `id\nversion\nsha256`、`minAppVersion`、绝对 `downloadUrl`） |
| `GET /api/market/public-key` | `{algorithm:"ed25519", publicKey, registryUrl}` |
| `GET /api/updates/{name}` | 自动更新文件（`update-windows-amd64.json`、归档等；仅允许白名单后缀与安全文件名） |

### 2.2 登录用户接口

| 方法与路径 | 说明 |
|---|---|
| `POST /api/plugins/upload` | multipart：`file`（zip ≤ 60MB，`pluginpkg` 校验）、`changelog`；创建 / 更新自有插件版本 → `pending`；首次占 id，版本唯一 |
| `GET /api/me/plugins` | 当前用户插件列表 + 各版本状态 / 拒绝原因 / 下载地址 / `deletable` |
| `GET /api/me/plugins/{id}/versions/{version}/download` | 作者 / 管理员下载自身任一版本（含待审 / 被拒） |
| `DELETE /api/me/plugins/{id}/versions/{version}` | 删除 `pending` / `rejected` 版本（删除后插件元数据回退到剩余最新版本） |

### 2.3 管理员接口（非管理员 403）

| 方法与路径 | 说明 |
|---|---|
| `GET /api/admin/stats` | 用户 / 插件 / 待审 / 已发布 / 安装包 / 下载统计 |
| `GET /api/admin/plugins` | 全部插件与版本（含各状态与 manifest） |
| `GET /api/admin/versions/{id}/download` | 下载任意状态版本 zip 审查 |
| `POST /api/admin/versions/{id}/approve` | 待审核 → 通过，生成 Ed25519 签名并公开 |
| `POST /api/admin/versions/{id}/reject` | `{reason}` 必填；待审核 → 拒绝（原因给作者可见） |
| `POST /api/admin/versions/{id}/yank` | 已通过 → 撤回（市场 / registry / 公开下载不可见） |
| `POST /api/admin/versions/{id}/restore` | 已撤回 → 恢复并重新签名 |
| `POST /api/admin/installers` | multipart：`version`（x.y.z 唯一）、`notes`、`file`（.exe/.msi/.zip ≤ 600MB）、`current=1` 可选；首个自动当前 |
| `POST /api/admin/installers/{id}/current` | 设为当前下载版本 |
| `DELETE /api/admin/installers/{id}` | 删除版本与磁盘文件（删除当前版本自动回落到剩余最新 semver） |
| `GET /api/admin/users`、`PATCH /api/admin/users/{id}` | 用户列表；`{role?, disabled?}`（不能停用 / 降级自己；至少保留一个可用管理员；停用会吊销所有会话） |
| `POST /api/admin/users/{id}/reset-password` | `{newPassword}` 并吊销该用户全部会话 |
| `GET /api/admin/audit?limit=50` | 最近操作审计（≤ 200） |
| `GET /api/admin/updates` | 已上传的更新文件列表（大小、修改时间、`isManifest`） |
| `POST /api/admin/updates` | multipart `files`（多个）/ `file`；白名单后缀 `.json/.tar.gz/.zip/.gz/.zst/.bin/.sig/.ps1`，单文件 ≤ 300MB；覆盖同名文件；记录 `update.upload` 审计 |

### 2.4 版本与状态机

- 版本状态：`pending` → `approved` / `rejected`；`approved` → `yanked`；`yanked` → `approved`。
- 公开版本 = 所有 `approved` 版本中语义化版本最高者；`yanked` / `pending` / `rejected` 在公开列表、详情、图标、下载、registry 中均不可见。
- 同一 `(plugin_id, version)` 唯一；`owner` 首次上传确定，后续版本仅所有者可上传（管理员可下载 / 审核）。
- 审计动作示例：`auth.register/login/password`、`plugin.submit/approve/reject/yank/restore/delete_version`、`installer.upload/current/delete`、`user.update/reset_password`、`update.upload`。

---

## 3. 错误与约定

- 宿主 / 官网错误统一 `{"error":"中文说明"}`（官网 409 用于重复 / 冲突，403 权限，401 未登录，400 校验失败，404 不存在）。
- 插件命令鉴权失败：`{ok:false, error, authRequired?, authExpired?}`。
- 官网写接口缺少 `X-Kite-Site: 1` 返回 403；跨站请求无法带自定义头，配合 SameSite Cookie 防 CSRF。
- 上传限制：插件 zip ≤ 60MB；安装包 ≤ 600MB；更新文件 ≤ 300MB；`plugin.json` ≤ 1MB；图标 ≤ 128KB。
- 所有接口响应 `Cache-Control: no-store`（下载接口与图标除外）。
