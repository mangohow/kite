# Kite

插件驱动的桌面效率启动器，用 Go + [MyGo](https://mygo.run/zh/docs) 编写（纯 Go、无 cgo），带可热加载的插件系统与插件市场。当前 **0.18.0**：运行时能力扩展（HTTP/SSE、WebSocket、SSH/SFTP/端口转发/跳板机、Agent 多轮会话与工具调用、filesystem / oauth / secrets / socket，不提供本地子进程）、Agent 全局设置、启动器快捷启动与 Chrome 书签搜索，以及零 Go 改动的生产级 **SSH Manager 插件**；承接 0.17.0 的启动器体验与自动更新、官网 MySQL 后端与 AI 辅助插件开发文档。

## 0.18.0 亮点

- **运行时能力**：新增 `http`（HTTP/HTTPS、流式响应、SSE、下载到插件 `data/`）、`websocket`（`/api/stream` 多路复用流通道）、`ssh`（密码 / 私钥 / 凭据引用、known_hosts 指纹、exec 流式输出、PTY 终端、SFTP、端口转发与 127.0.0.1 本地转发、跳板机）、`agent`（多轮会话、SSE 逐段增量、OpenAI 兼容工具循环、自动 / 手动上下文压缩、工具结果工件与内置 `runtime__read_artifact` 分页读取）、`filesystem`、`oauth`、`secrets` 与 `socket`（TCP / UDP / TLS 出站）；**不提供 `process`**，插件不能创建本地进程。设计见 `docs/RUNTIME_CAPABILITIES.md`，文档见官网开发者文档「运行时扩展能力」。
- **Agent 设置**：设置页新增「Agent」页签，全局配置上下文窗口、压缩触发比例、最大步数与工具结果上限，保存后对所有插件即时生效。
- **启动器**：新增「快捷启动」分区与选择面板（已安装程序 / 可执行文件添加、搜索、去重、固定 / 移除）；新增 Chrome 书签搜索（多 Profile，标题 / URL / 文件夹匹配，回车打开）；`>ssh:` 启动器命令。
- **SSH Manager 插件**（`plugins/ssh-manager/`，纯静态、零 Go 改动）：自研 Canvas 终端模拟器（VT100/xterm、16/256/真彩色、备用屏幕、回滚、复制粘贴、IME、查找、宽度变化重排）、多标签、连接库与跳板机、指纹确认 / 变更警告、SFTP 面板与传输队列、远程编辑器、图片预览、8 套主题；凭据经加密凭据库保存，可独立打包上架。

## 0.17.0 亮点

- **启动器体验**：`>file:` 可执行文件新增「以管理员身份运行」（ShellExecuteW `runas` / UAC）；首页首屏按 frecency 展示「常用」而非固定顺序；`>clip:` 剪贴板历史（自动监听系统剪贴板，最多 100 条，回车复制 / 删除并刷新列表）；`>win:` 窗口切换（EnumWindows 列出可见窗口，回车还原置前 / 最小化）；外观新增主题（跟随系统 / 浅 / 深）、壁纸模糊度（0–24px）与压暗（0–80%）；界面语言支持简体中文 / English（启动器 + 设置页 + 设置页动态文案）。
- **工程化**：`mygo build` 配合 `KITE_BUILD_UPDATES=1` 产出 Ed25519 签名更新（`update-windows-amd64.json` + `kite-<ver>-windows-amd64.tar.gz`）；设置页「软件更新」检查 / 下载安装并重启；`scripts/publish-updates.sh` / `scripts/sign-windows.ps1` / `.github/workflows/release.yml`；`scripts/e2e-launcher.mjs`（真实 WebView2 启动器窗口 e2e，CI windows-latest）；`scripts/perf-baseline.mjs` 与 `docs/PERF.md`；`docs/API.md`、`CONTRIBUTING.md`、`AGENTS.md`。
- **官网**：`cmd/site` 数据层改为 MySQL（`-mysql-dsn` / `KITE_SITE_MYSQL_DSN`，表结构 `internal/siteschema`，`cmd/site-migrate` 从 SQLite 迁移）；新增官网更新文件托管 `/api/updates/{name}` 与管理员上传 `/api/admin/updates`；新增「AI 辅助插件开发」文档页 `site/ai.html`，并提供 `site/download/kite-plugin-dev-skill.zip` 与 `pluginpack-windows-amd64.exe`；`scripts/build-site-assets.mjs`、`scripts/sync-site-release.mjs` 自动生成 / 同步版本与 SHA-256。
- **项目 SKILL**：`skills/kite-plugin-dev/`（编写 / 打包 / 发布插件，可下载给用户）、`skills/kite-dev/`（主程序开发交接）、`skills/kite-release/`（构建 / 签名 / 更新 / 官网 Docker + MySQL 部署）；同时安装到 `~/.workbuddy/skills/`。
- **文档索引**：`AGENTS.md`、`CONTRIBUTING.md`、`docs/API.md`、`docs/PERF.md`、`docs/PLUGIN_DEV.md`、`docs/ROADMAP.md`、官网 `site/ai.html`。


## 运行

开发（热重载）：

```sh
bun install
bun run generate   # 改了 Go 的导出方法后重新生成 src/mygo.ts
bun run dev
```

打包（生成 `build/windows-amd64/kite.exe` 与 NSIS 安装包 `kite-setup-<version>-amd64.exe`）：

```sh
./node_modules/.bin/mygo build                    # 完整构建（含安装包；不启用自动更新）
KITE_BUILD_UPDATES=1 ./node_modules/.bin/mygo build   # 发布构建：用 update-keys/mygo-update.key 签名更新
./node_modules/.bin/mygo build -skip-installer    # 只出可执行文件
```

无界面插件服务（调插件页面 / 自动化截图用，不开窗口、不注册热键）：

```sh
kite.exe --serve
# 输出 KITE_DEV plugin mysql http://127.0.0.1:<独立端口>/plugins/mysql/index.html#token=...
# 每个插件分配独立 origin 端口；管理 / 授权 / 设置页共用宿主端口
```

- 数据目录默认 `%APPDATA%\kite`；设置环境变量 `KITE_DATA_DIR=<目录>` 可隔离运行（多实例、便携模式、e2e 测试）。

## 官网（`site/`）

`site/` 是零第三方依赖（无 CDN / 无构建步骤 / 无框架）的官网前端：既可以配合下面的官网后端（`cmd/site`）使用完整账号、上传下载与插件市场，也能直接双击 `site/index.html` 作为纯静态站打开或丢到任意静态托管（此时下载区使用包内安装包副本，账号 / 发布与社区市场自动隐藏）：

```text
site/
├── index.html                  # 首页：Hero、核心特性（Bento）、六款出厂插件 + SSH Manager 精选、> 命令、安全、下载
├── market.html                 # 插件应用市场：出厂插件 + SSH Manager 卡片、分类筛选 + 搜索、registry 格式与发布指引
├── docs.html                   # 使用文档：安装、启动器（快捷启动 / Chrome 书签）、> 命令、插件与权限、六款插件 + SSH Manager、设置、文件搜索、FAQ
├── dev.html                    # 开发者文档：架构、plugin new、清单、权限、API、`window.kite` 桥接、命令结果列表协议、市场发布
├── assets/
│   ├── site.css / site.js      # 共享样式与交互（移动导航、滚动显现、代码复制、目录高亮、市场筛选）
│   ├── icon.png                # 站点图标（来自 resources/icon.png）
│   └── screenshots/*.png       # 真实界面截图（启动器、备忘录行号、JSON 编辑器、Docker、Redis、设置等）
└── download/
    ├── kite-setup-0.18.0-amd64.exe   # 安装包副本（首页与下载区直接下载）
    ├── pluginpack-windows-amd64.exe  # 插件打包工具（AI 辅助插件开发页下载）
    └── kite-plugin-dev-skill.zip     # 给用户 / AI 的插件开发 SKILL（解压得到 kite-plugin-dev/）
```

- 发布新版本时：完成 `mygo build` 后运行 `node scripts/sync-site-release.mjs`，它会复制安装包到 `site/download/`、生成 `pluginpack` 与 SKILL zip、并自动更新所有页面里的版本号 / 文件名 / 大小 / SHA-256。
- 本地预览：直接打开 `site/index.html`；或在仓库根目录执行 `python -m http.server 8080 -d site` 后访问 `http://127.0.0.1:8080/`。
- 各页面之间的链接与锚点（如 `docs.html#notes`、`dev.html#command-list`、`market.html#plugin-notes`）均由静态检查验证。

## 官网后端（`cmd/site`，服务版本 1.0.0）

官网不再是纯静态页：`cmd/site` 是一个纯 Go 服务（标准库 + `github.com/go-sql-driver/mysql` + `golang.org/x/crypto/bcrypt`；数据存储使用 MySQL，`internal/siteschema` 维护表结构），同时托管 `site/` 并提供账号、安装包上传下载、插件提交审核、官方插件市场与自动更新文件托管。旧版 SQLite 数据可用 `cmd/site-migrate` 一次性迁入 MySQL（`files` 仍在 `-data` 目录）：

```sh
# 本地启动（首次启动自动生成市场签名私钥并创建管理员）
KITE_SITE_ADMIN_USER=admin KITE_SITE_ADMIN_PASSWORD='<至少 8 位密码>' \
  KITE_SITE_MYSQL_DSN='kite_site:<密码>@tcp(127.0.0.1:3306)/kite_site?charset=utf8mb4' \
  go run ./cmd/site -addr 127.0.0.1:8080 -data site-data -site site -public-url http://127.0.0.1:8080
# 或先构建：go build -o kite-site ./cmd/site
```

- **参数 / 环境变量**：`-addr`（`KITE_SITE_ADDR`，默认 `127.0.0.1:8080`）、`-data`（`KITE_SITE_DATA`，默认 `site-data`，已加入 `.gitignore`）、`-site`（`KITE_SITE_DIR`，默认 `site`）、`-public-url`（`KITE_SITE_PUBLIC_URL`，用于生成官方 registry 的绝对下载地址；生产置为 `https://域名`）、`-admin-user` / `-admin-password`（`KITE_SITE_ADMIN_USER` / `KITE_SITE_ADMIN_PASSWORD`，启动时创建管理员或把已有用户提为管理员，不覆盖已有密码）、`-mysql-dsn`（`KITE_SITE_MYSQL_DSN`，必填；启动时自动 `CREATE TABLE IF NOT EXISTS`，不自动建库建账号；例如 `kite_site:<密码>@tcp(127.0.0.1:3306)/kite_site?charset=utf8mb4&collation=utf8mb4_unicode_ci`）。
- **新增 / 增强的页面**：
  - `account.html`：登录 / 注册、个人资料与改密、拖拽或点选上传插件 zip、我的插件版本列表（状态、拒绝原因、下载次数）、删除待审 / 被拒版本，以及管理员入口与退出。
  - `admin.html`：仅管理员可访问；概览统计、审核队列（下载 zip、查看 `plugin.json` 清单、填写原因拒绝、通过并签名发布）、插件与版本（撤回 / 恢复）、安装包管理（上传、设为当前、删除）、用户管理（设为管理员 / 普通用户、停用 / 启用、重置密码）、市场配置与操作审计。
  - `packaging.html`：插件打包规范（zip 结构、`plugin.json` 字段、校验限制与阈值、`pluginpack` 命令、语义化版本与状态机、提交审核流程、签名与 registry.json、在 Kite 中接入官方市场、安全边界）。
  - `market.html`：新增「社区已发布插件」区，实时读取后端已审核插件（支持图标、版本历史、权限、下载量与搜索 / 分类筛选，与出厂内置卡片统一筛选计数）。
  - `index.html`：Hero 与下载区自动同步后端当前安装包（版本、文件名、大小、SHA-256 与 `/api/installers/latest/download` 链接），无后端时保留静态回退。
  - `ai.html`（0.17.0）：**AI 辅助插件开发**文档，提供 `kite-plugin-dev` SKILL 与 `pluginpack-windows-amd64.exe` 下载、五步工作流、提示词模板与待办清单插件示例。
  - 全部页面顶栏增加账号区（登录 / 注册、用户名、管理后台、退出）与导航「打包规范 / AI 辅助开发」入口。
- **角色与流程**：普通用户注册后上传插件 → 版本状态 `pending`（待审核）→ 管理员通过（生成 Ed25519 签名并立即公开）或拒绝（必填原因，作者可见）→ 已发布版本可被管理员「撤回」（`yanked`，公开接口不再可见）与「恢复」；`plugin id` 首次上传归上传者所有；同一插件 `(id, version)` 唯一，修改后需递增版本号；公开版本 = 已通过审核版本中语义化版本最高者；管理员不能停用 / 降级自己，且至少保留一个可用管理员。
- **安装包**：仅管理员可上传（`.exe` / `.msi` / `.zip`，≤ 600 MB，版本号唯一），首个自动成为当前版本；公开接口 `GET /api/installers`、`GET /api/installers/latest/download`、`GET /api/installers/{id}/download`；下载走 `http.ServeContent`（支持 Range / HEAD）并记录下载次数；删除当前版本自动切到剩余最新版本。
- **官方插件市场**：`GET /api/market/registry.json` 输出与 Kite 客户端「插件市场」完全兼容的签名 registry（`sha256`、Ed25519 `signature` 对 `id\nversion\nsha256` 签名、`minAppVersion`、绝对 `downloadUrl`）；`GET /api/market/public-key` 返回公钥与 registry 地址；公开接口还有 `/api/market/plugins`、`/api/market/plugins/{id}`、`/api/market/plugins/{id}/download`、`/api/market/plugins/{id}/versions/{version}/download`、`/api/market/plugins/{id}/icon`。把 registry 地址与公钥填进 Kite 管理页即可刷新、安装、更新与回滚官方市场插件。
- **数据与安全**：MySQL（`users` / `sessions` / `installers` / `plugins` / `plugin_versions` / `audit_logs`，表结构见 `internal/siteschema/schema.go`），文件在 `-data` 目录的 `installers/`、`plugins/<id>/<随机名>.zip`、`icons/`、`updates/`；Ed25519 私钥 `market-signing.key`（0600，首次自动生成，部署请备份）；迁移旧数据：`go run ./cmd/site-migrate -sqlite site-data/site.db -mysql-dsn '...'`。bcrypt 密码哈希；会话令牌仅存于 HttpOnly + SameSite=Lax Cookie，数据库只存令牌 SHA-256；非 GET `/api/*` 必须带 `X-Kite-Site: 1` 请求头（配合 SameSite 防 CSRF）；页面带严格 CSP，脚本全部外置，动态内容按文本转义；上传流式写入临时文件并计算摘要，校验通过后再原子移动；图标与 zip 使用随机文件名，不使用原始文件名作为磁盘路径。
- **API 一览**：`GET /api/health`；`POST /api/auth/register|login|logout|password`、`GET/PATCH /api/auth/me`；公开安装包与市场接口同上；`POST /api/plugins/upload`、`GET /api/me/plugins`、`GET /api/me/plugins/{id}/versions/{version}/download`、`DELETE /api/me/plugins/{id}/versions/{version}`；管理员 `/api/admin/stats`、`/api/admin/plugins`、`/api/admin/versions/{id}/approve|reject|yank|restore|download`、`/api/admin/installers`（`POST`）与 `/{id}/current`、`DELETE /{id}`、`/api/admin/users` 与 `/{id}`、`/{id}/reset-password`、`/api/admin/audit`；自动更新文件：`GET /api/updates/{name}`（公开）与 `GET/POST /api/admin/updates`（管理员上传 `update-*.json` / 更新归档，单文件 ≤ 300MB）。
- **测试**：`cmd/site/server_test.go`（需设置 `KITE_SITE_TEST_DSN` 指向可建库的 MySQL；每个测试创建并删除独立测试库，CI 已配置 MySQL service）覆盖注册登录与角色、CSRF 头、改密吊销其它会话、安装包上传 / 切换 / 删除 / 下载计数、插件上传校验（zip-slip、缺 index、非法清单、重复版本、他人占用 id）、审核 / 拒绝原因 / 撤回 / 恢复 / 语义化版本、Ed25519 签名验证、来源审计、删除版本后元数据回滚、重启后密钥与数据保持；另用无头 Chrome 对真实运行的服务走查首页下载同步、市场社区卡片筛选、账号中心登录 / 改资料 / 文件上传 1.0.1 / 拒绝原因 / 删除 / 注册、管理后台拒绝与通过、撤回恢复、安装包 / 用户 / 审计页签，并用真实 Kite `--serve` 客户端从官方 `registry.json` 校验签名并安装社区插件 `hello-kite`。

## 插件打包（`cmd/pluginpack` 与 `internal/pluginpkg`）

作者侧单插件打包工具与官网后端共用同一套校验规则（`internal/pluginpkg`）：

```sh
go run ./cmd/pluginpack -dir ./my-plugin -out ./dist        # 生成 dist/<id>-<version>.zip 并打印大小 / SHA-256 / 包内文件
go run ./cmd/pluginpack -dir ./my-plugin -out ./dist -json  # JSON 输出，便于脚本集成
```

- **包结构**：zip 根目录直接是插件目录内容（`plugin.json` 与 `index.html` 必须在根），不能多套一层目录；拒绝绝对路径 / `..` / 反斜杠 / 重复条目、符号链接与特殊文件、加密条目、隐藏文件与 `.install.json`；`icon` 声明必须存在；`plugin.json` ≤ 1 MB、图标 ≤ 128 KB、单文件 ≤ 64 MB、解压总量 ≤ 200 MB、文件 ≤ 5000、zip ≤ 60 MB；`version` 为语义化版本，`minAppVersion` 建议必填，`category` 可选（`dev` / `efficiency` / `integration` / `other`）。完整包结构、字段表与示例见 `site/packaging.html` 与 `internal/pluginpkg/pluginpkg_test.go`。

## 脚手架与 e2e

```sh
kite plugin new my-plugin        # 在当前目录生成插件骨架（plugin.json / index.html / style.css / app.js）
go build -o kite ./cmd/kite && node scripts/e2e-smoke.mjs   # 前端 e2e 冒烟：--serve + 无头 Chrome（CDP）
```

- 脚手架生成的骨架演示了 KV 存储、插件设置读取与剪贴板能力，可直接在「插件管理 → 本地开发绑定」指向该目录调试。
- e2e 冒烟（`scripts/e2e-smoke.mjs`，Node 22 内置 WebSocket，无第三方依赖）覆盖：脚手架生成插件 → `--serve` 加载 → 管理页渲染 → 授权页点击允许 → 设置写入与插件页回显 → KV 保存与 token 回读 → 两个插件 localStorage 隔离 → 设置页渲染。CI 的 `e2e` job 会执行它。

## 启动器

- 全局快捷键唤起 / 收起：优先使用设置里保存的自定义组合；未自定义时按 `Alt+Shift+Space`、`Ctrl+Alt+Space`、`Alt+Space`、`Ctrl+Shift+Space` 顺序尝试注册，失败自动回退（本机实际生效的是 `Ctrl+Alt+Space`）
- 快捷键冲突提示与设置：发生回退时启动后发一条静音系统通知；启动器右上角的按键提示可点击 → 打开「设置」窗口；也可在启动器输入 `设置` 或 `settings` 进入。设置页为左侧五项「快捷键 / 外观 / 文件搜索 / 后台任务 / 大模型」+ 右侧卡片（快捷键录制 / 外观不透明度与壁纸 / 文件索引目录与通道检测 / 插件后台任务管理 / 大模型列表与表单），窗口 860×650
- 托盘图标：打开启动器 / 插件管理 / 快捷键设置 / 退出 Kite（可正常退出，不再依赖任务管理器）
- 无边框、置顶、不占任务栏的 Panel，显示在光标所在显示器从上往下 1/3 处
- 失焦自动隐藏（开发调试可设 `KITE_KEEP_OPEN=1` 保持窗口）
- **外观**（设置 → 外观）：窗口**不透明度** 30%–100%（原生 `SetOpacity`，实时生效并持久化到 `config.json` 的 `launcherOpacity`）；**壁纸**支持默认、极光 / 暮色 / 深海 / 薄荷 / 余烬 / 午夜 6 款预设与**自定义图片**（上传后前端缩放到最长边 1920 并转 JPEG 保存到数据目录 `launcher-wallpaper.bin`，不写入 config；`launcherWallpaper` 记录预设 id 或 `custom`）。启用壁纸后启动器自动切换「玻璃拟态 + 浅色文字」主题：顶部搜索栏毛玻璃胶囊、图标标签/分区标题白字、结果卡片半透明，任何壁纸上都清晰；设置页提供实时缩略预览，修改立即应用到启动器窗口。
- **快捷启动**：首页「快捷启动」分区可把系统已安装程序（或通过文件对话框选择的可执行文件）加入启动器，一键启动；支持搜索、拼音首字母、去重、固定与移除，配置存 `quickLaunches`（`Launcher.InstalledApps / AddQuickLaunch / PickQuickLaunchProgram / RemoveQuickLaunch`）
- **首页图标网格**（空查询时）：按 **快捷启动 / 最近使用 / 已固定 / 工具与插件** 分区，大图标圆角色块 + 名称标签；右键图标固定 / 取消固定（写入 config 的 `pinned`）；`↑ ↓ ↵` 键盘操作、鼠标悬停即选中
- 输入即过滤：内置命令（含「插件管理」「大模型」）+ 插件命令 + 本机已安装应用，切换为列表结果并按 **最近使用 / 命令 / 插件 / 应用 / 网页** 分组展示，命中文字高亮；应用项显示系统真实图标（`Shell.FileIcon`，按应用缓存 PNG data URL）；回车 / 点击执行
- 搜索增强：应用支持**拼音全拼 / 首字母**（`wx` → 微信、`vsc` → Visual Studio Code）并按**使用频率（frecency）**排序；**Chrome 书签搜索**（读取本机 Chrome 各 Profile 的 `Bookmarks`，按标题 / URL / 文件夹搜索，点击在默认浏览器打开）；最近使用记录覆盖插件命令与内置工具；输入算式直接计算（如 `12*(3+4)`）；兜底提供「在浏览器中搜索」（Bing）
- Go ↔ TypeScript 类型安全 IPC（`mygo generate` 生成 `src/mygo.ts`）
- 单实例锁；关窗变隐藏，退出时才真正关闭

## 插件系统

**插件存放在用户插件目录，独立于主程序；改文件即生效。**

- 插件目录：`%APPDATA%\kite\plugins\<id>\`（即 `os.UserConfigDir()/kite/plugins`）
- 出厂插件（MySQL、Redis、Docker、GitLab）放在仓库 `cmd/kite/plugins/` 里，**首次启动**时复制到用户插件目录并写 `.seeded` 标记（JSON 记录已播种过的插件 id）；此后删掉 = 卸载，不会自动装回。可在「插件管理 → 恢复出厂插件」重新覆盖。
- **出厂插件自动升级 / 新增下发**：每次启动比较内置插件与用户目录：
  - 已安装但内置版本更高 → 自动用新版覆盖（已卸载的跳过），不会覆盖同版本下的本地修改；
  - 应用更新新增的内置插件（从未播种过，如旧版用户升级到 0.4.0 新增的 Docker）→ 自动安装；
  - 用户卸载过的插件（`.seeded` 里记录过但目录已删除）→ 不会装回；旧版时间戳格式的 `.seeded` 自动迁移。
- **热加载**：`fsnotify` 事件驱动（约 350ms 防抖；监听创建失败时退回 1.5s 轮询），再比对插件目录签名（路径 + 大小 + mtime）确认变化，重扫所有 `plugin.json`：
  - 新装 / 更新的插件立刻出现在启动器搜索里；
  - 已打开的插件窗口顶部出现「插件已更新，点击刷新」提示条（**不强制刷新**，避免打断用户输入），点击后才重新加载；
  - 被删掉的插件：窗口自动关闭、命令从启动器消失；
  - 全程不需要重启主程序。
- **启用 / 禁用**：插件管理页可禁用插件（写入 config 的 `disabledPlugins`）；禁用后从启动器隐藏、已打开窗口被关闭，数据保留。
- **插件 KV 存储**：`/api/kv/<key>` 对任意插件 token 默认开放，数据按插件隔离在 `%APPDATA%\kite\plugin-data\<id>\kv.json`；详见 `docs/PLUGIN_DEV.md`。
- **权限隔离**：每个插件有独立的 API token。`plugin.json` 的 `permissions` 声明可访问的 API scope（如 `mysql`、`llm`、`redis`），访问 `/api/<scope>/*` 时校验所属插件是否声明了该 scope，越权返回 403；`/api/plugins/*` 与 `/api/market/*` 只允许宿主页面（插件管理页）的 token 调用。
- **权限知情同意**：声明了 `permissions` 的插件首次打开（或权限清单变化）时，先弹出独立授权窗口，逐项说明用途；允许后才写入 `approvedPlugins`，拒绝记为 `deny`。未获允许（或已拒绝）的插件，其 token 调用任何 `/api/*` 都返回 403；管理页显示「待授权 / 已拒绝」标记，按钮变为「授权并打开 / 重新授权」。没有声明权限的插件不需要授权。
- 插件页面由本地 HTTP 服务提供：`http://127.0.0.1:<随机端口>/plugins/<id>/index.html#token=<插件 token>`（token 放在 URL fragment，不发送到服务器、不进 Referer），页面用 `X-Kite-Token` 请求业务 API。
- **独立 origin 存储隔离**：每个插件分配独立的 `127.0.0.1:<端口>` 来源，`localStorage` / `sessionStorage` / `IndexedDB` 天然按插件隔离，互不可见。
- **通用能力 API**（按 scope 授权）：`/api/clipboard`（GET 读 / POST 写剪贴板）、`/api/notification`（POST 系统通知）、`/api/shell/open-external`（POST 用系统默认程序打开 http(s) / mailto 链接）、`/api/dialog/open`（POST 打开文件 / 目录选择框），需在 `permissions` 声明 `clipboard` / `notification` / `shell` / `dialog`；`--serve` 无界面模式下返回 503。
- **插件设置**：`plugin.json` 的 `settings[]` 声明配置项（string / text / number / boolean / select / password），管理页自动渲染设置弹窗；插件页用 `GET /api/plugin/settings` 读取生效值（`{settings:{...}}`），也可用 `POST /api/plugin/settings {values:{...}}` 修改自己的设置（同样按 schema 校验，`password` 留空保持原值、加密落盘）。
- **页面安全**：所有插件页 / 管理页 / 授权页 / 设置页响应带严格 CSP（`default-src 'none'`、仅同源脚本与 API、`connect-src 'self'`、禁内联脚本）、`Referrer-Policy: no-referrer`、`X-Content-Type-Options: nosniff`；静态文件 `Cache-Control: no-cache`。
- **出错兜底**：HTTP handler 统一 `recover`（panic → 500 JSON + 堆栈日志）；插件渲染进程崩溃 / 页面加载失败时显示兜底页（可一键重新加载），不影响宿主与其他插件窗口；启动器命令执行 panic 转成错误提示。
- 运行时新增能力：写一个 `/api/<scope>/...` 的 handler 并在插件 `plugin.json` 的 `permissions` 里声明同样名字即可。

### plugin.json

```json
{
  "id": "mysql",
  "name": "MySQL",
  "version": "0.4.0",
  "description": "管理 MySQL 连接，浏览库表、执行 SQL，支持用自然语言生成 SQL",
  "author": "Kite",
  "permissions": ["mysql", "llm"],
  "commands": [
    { "id": "open", "title": "MySQL", "subtitle": "连接 · 编辑器 · 结构与数据管理 · 导入导出 · AI 助手", "keywords": "mysql sql" }
  ]
}
```

## 插件市场

- 管理入口：启动器搜 `plugin` 或 `插件` → 「插件管理」。
- 市场数据就是一份 `registry.json`（把地址填进「插件市场 → registry.json 地址」并保存；发布者公钥填在下面的「发布者签名公钥」里）：

```json
{
  "plugins": [
    {
      "id": "mysql",
      "name": "MySQL",
      "version": "0.4.0",
      "description": "…",
      "author": "Kite",
      "permissions": ["mysql", "llm"],
      "downloadUrl": "https://example.com/kite-market/mysql-0.4.0.zip",
      "sha256": "<zip 的 sha256，必填>",
      "signature": "<Ed25519 签名 base64，必填>"
    }
  ]
}
```

- **强制签名校验**：`signature` 是发布者用 Ed25519 私钥对 `"<id>\n<version>\n<sha256小写>"` 的签名（base64）。市场安装要求条目同时给出 `sha256` 与 `signature`，并用 `config.json` 的 `trustedKeys`（管理页「发布者签名公钥」，支持多个，逗号分隔）校验；未配置公钥、未签名、签名不匹配或文件摘要不符都会拒绝安装。只校验 sha256 无法防「把 zip 和 hash 一起换掉」，所以签名是强制的。
- **发布者工具 `kitesign`**：

```sh
go run ./cmd/kitesign keygen                       # 生成 PRIVATE_KEY / PUBLIC_KEY（public 填到管理页）
go run ./cmd/kitesign sign -key <PRIVATE_KEY> -id mysql -version 0.4.0 -sha256 <zip的sha256>
go run ./cmd/kitesign verify -pub <PUBLIC_KEY> -id mysql -version 0.4.0 -sha256 <...> -sig <...>
```

- 页面支持：刷新市场、安装（版本不同即视为更新）、一键 / 全部更新（有更新时显示版本对比）、回滚到上一历史版本（每次安装前自动备份，最多保留 3 份）、卸载、重新扫描、恢复出厂插件、从本地 zip 安装。管理页显示插件来源标签（出厂 / 市场 / 上传 / 本地开发），并可「本地开发绑定」把某个插件 id 指向本机源码目录（改动即时热加载，绑定期间不可被市场覆盖）。
- 市场发布工具：`go run ./cmd/marketbuild -plugins cmd/kite/plugins -out dist-market -base-url <zip 前缀>` 生成带签名的 `registry.json` 与各插件 zip；`.github/workflows/market.yml` 在打 `market-v*` 标签或手动触发时构建产物（需配置 Secret `KITESIGN_KEY`）。
- 本地 zip 由用户主动选择，不强制签名，但安装后同样需要权限授权。
- 安装流程：校验清单签名与摘要格式 → 下载 zip → 校验 `sha256` → 校验 `plugin.json` 的 `id` 与市场条目一致 → 拒绝 zip-slip 路径 → 解压到 `.install-*` 临时目录 → 原子替换 `plugins/<id>/` → 触发热加载。
- 相关 API（需宿主 token）：`GET/POST /api/market/config`、`GET /api/market/list`、`POST /api/market/install`、`POST /api/market/install-upload`、`GET /api/plugins`、`POST /api/plugins/{reload,uninstall,reset-bundled,open}`、`GET/POST /api/plugins/consent`。

## 插件市场独立发布（0.16.2）

除内置文件搜索（`file` / `dir` + 内置 Everything）外，六款出厂插件都作为**自包含的插件目录**（`plugin.json` + 静态页面 / 资源）发布，可单独打成 zip 进入插件市场，从市场安装 / 更新 / 回滚都不需要修改 Go 代码：

- **纯插件**：备忘录、JSON 编辑器只调用通用宿主能力（`storage` / `/api/storage`、`clipboard`、`commands`、`/api/plugin/open-self`），零 Go 业务代码。
- **宿主能力 scope**：MySQL / Redis / Docker / GitLab 的协议客户端在宿主内实现（浏览器沙箱无法直接开 SSH / TCP 套接字），按权限 scope（`mysql` / `redis` / `docker` / `gitlab`）通用鉴权，任何声明该权限并获用户授权的插件都能调用，接口不绑定插件 id。GitLab OAuth 服务从已安装、已授权且同时声明 `auth + gitlab` 的插件读取设置（优先 id 为 `gitlab`，否则按 id 排序取第一个），社区 fork 换个 id 也可用；启动器图标改为按权限 scope 选择（`pluginIcon(p)`）。
- **清单**：六款插件均补充 `minAppVersion: "0.16.0"`，`marketbuild` 会写入 registry 的 `minAppVersion`；清单完整（id / name / version / description / author / permissions / 本地图标与入口资源）。
- **市场安装修复**：
  - 临时解压目录从 `plugins/.install-*` 移到配置目录下的 `plugin-install-*`（`os.MkdirTemp(filepath.Clean(configDir()), ...)` 后再 `filepath.Clean(tmp)`，兼容 `KITE_DATA_DIR` 混用 `/` 与 `\`），并用 `moveDirWithRetry` 重试；fsnotify 不再把 `.install-*` / `.rollback-*` 当新插件递归 watch——修复 Windows 上 `rename … Access is denied`（docker / json-editor 等带 `vendor/` 多级目录的插件必现）；回滚暂存目录同样移到插件目录之外。
  - 启动时内置插件同步只自动升级来源为 `bundled`（或旧版无来源信息）的安装：`market` / `upload` 来源保持用户选择，支持回滚到比内置更旧的版本；市场来源的插件回滚后继续保持 `market` 来源标记。
- **验证**：`plugin_market_ready_test.go` 新增 `TestBundledPluginsMarketReady`（六款清单字段 / 权限 / minAppVersion / 本地资源完整性 / 无外链 CDN）、`TestBundledPluginsMarketInstallRoundTrip`（安装 → 全部卸载 → 市场列表 → 逐个从 zip 安装含 vendor 的 docker / json-editor → 来源与资源校验）、`TestBundledSyncKeepsMarketManagedVersion`、`TestGitLabIntegrationNotHardcodedToPluginID`（`gl-fork` 换 id 后 OAuth 配置生效，未授权 / 已禁用时错误明确）、`TestInstallZipAcceptsMixedSeparatorDataDir`、`TestPluginIconByPermission`；真实市场往返（`kite --serve` + 本地静态 zip 服务 + Ed25519 签名 registry）：卸载六款后用 API 逐个安装成功、来源均为 market，授权后重启仍为 6 款且未被内置覆盖；无头 Chrome 加载六个市场安装后的插件页面：备忘录欢迎笔记（行号 7 行）、JSON 编辑器「JSON 合法」、MySQL / Redis / Docker 的 `conns` API 200、GitLab `auth/status` 200 且 `projects` 返回 401 `authRequired:"gitlab"`；另验证市场更新 notes 0.2.0→0.2.1 / redis 0.4.0→0.4.1、回滚、再回滚与重启后版本 / 来源保持。

## 插件宿主核心子系统（0.11.0 · 参考 `design.md`）

插件窗口以 **`Untrusted: true`** 创建，不能调用 `mygo.Bind` 或直接接触文件/数据库/凭据；宿主通过 `PreloadScript` 注入 `window.kite` 桥接层（统一调度入口 `__kite_dispatchSchedule` / `__kite_dispatchCommand`），所有能力经带插件 token 的 HTTP 接口由 Go 侧按 `manifest.permissions` 强制鉴权。完整契约与示例见 `docs/PLUGIN_DEV.md`。

- **数据存储分层**：
  - 宿主 SQLite `%APPDATA%\kite\kite.db`：`plugin_schedules`、`plugin_schedule_runs`、`command_usage`、`plugin_commands`；
  - 每插件独立 SQLite `plugin-data/<id>/data/data.db`：`kv_store`（JSON KV）与 `documents`（`_rev` 乐观并发 CAS 文档）；`data/` 内 `dataFs` 相对路径读写、`tmp/` 启动清空、`cache/` 不自动清理；
  - 统一 `safeJoin` 防穿越（拒绝 `..`、绝对路径、盘符、NUL、保留的数据库文件名）；主库与插件库启用 WAL + `synchronous=NORMAL`；
  - 卸载默认**保留数据**，管理页可明确选择「同时清除私有数据」（`removeData: true`）；禁用/卸载会清理调度任务、运行记录与插件命令注册。
  - **插件清单 `registryCommands`（0.12.0）**：插件可在 `plugin.json` 里声明 `registryCommands: [{namespace,label,hint,keywords,authService,match}]`（需 `commands` 权限），宿主在启动 / 热重载时自动同步进 `>` 命令表（`Source: plugin:<id>`），执行仍由插件页面 `onCommand` / 隐藏页完成；插件禁用 / 卸载时自动移除。
- **后台任务调度**：`kite.requestSchedule({ code, cron | interval | oneShot, payload, mode })` + `onScheduleTrigger`；支持 5/6 字段 cron、毫秒间隔（最小 50ms）、一次性时间戳；`host` / `launch` / `both` 三种执行模式——无活跃插件窗口时创建 **隐藏窗口**（`Untrusted` + `BackgroundThrottling: ThrottlingOff` + PreloadScript），等待回调注册后 `Eval` 投递并销毁；单次 60s 超时、panic / reject 记 `failure`、每插件并发上限默认 1（`scheduleMaxConcurrent`）；执行记录写入 `plugin_schedule_runs`，重启恢复任务且错过的触发只记 `skipped` 不补跑。
- **`>` 命令与补全**：三种触发形态共享同一命令表——`>ns:query` 显式命名空间、`ns query` 关键词 + 空格、内容感知 `MatchRule`（已存在文件/目录路径等）；纯函数 `ParseInput`、分档排序（常用：`usage>=3` 或 7 天内使用，其余按 AlphaKey）、前缀 → 子序列 → 拼音 → Label 筛选；`command_usage` 只在执行成功后累加并跨重启保留；启动器前端 40ms 防抖、`常用/全部` 分组下拉、参数 Hint、授权候选项、结果面板与过期重授权；**0.15.0 起参数模式改为结果列表**：解析后再经 **140ms 防抖** 调用 `Launcher.ListCommand`（按请求序号丢弃过期响应），列表逐项渲染图标 / 标题 / 小字 / 右侧按钮，鼠标单击列表项与 Enter 为同一事件（触发 `defaultAction`），右侧按钮与 `Tab` 聚焦 + Enter 触发各自按钮动作，动作由 `Launcher.RunCommandAction` 分发（`commandAct`）；内置 `file` 列出文件（按钮：打开 / 运行、在文件夹中打开、复制路径；单击 / Enter 直接打开），`dir` 单击 / Enter 打开文件夹（另有在文件夹中打开 / 复制路径）；插件 handler 返回 `{items:[{id,icon,title,subtitle,defaultAction,buttons}], message}`，动作交给 `kite.onCommandAction`，返回 `{ok,error,text,copy,keepOpen}`（`copy` 由宿主写剪贴板，`keepOpen` 保持启动器打开）；旧协议 `{title,text}` / 字符串降级为文本块且 Enter 仍走 `ExecuteCommand`。内置 `file` / `dir` 走 FileIndex：外部 Everything HTTP → `es.exe`（配置 / PATH / 内置 ES）→ 内置绿色版 Everything → 配置根目录最小索引（fsnotify 失效）。**GitLab 命令不再是宿主内置**：`glb` 由内置 GitLab 插件在 `registryCommands` 中声明，插件页面 JS 调用 `/api/gitlab/projects` 并格式化结果；通用 `authService` 装饰在未授权时展示授权候选。插件可用 `registerCommand` / `onCommand` 注册命令，执行通过活跃页或隐藏页路由。
- **后台任务管理（0.13.0）**：设置页「后台任务」调用宿主独占接口 `GET /api/schedules`（任务 + 插件可用性 + 下次运行 + 上次结果 + 统计）、`POST /api/schedules/toggle`、`POST /api/schedules/run`（同步执行并返回状态 / 耗时，不改变下次计划时间）、`POST /api/schedules/delete`（定义 + 运行记录）、`GET /api/schedules/runs`（按任务过滤最近执行记录）；插件 token 一律 403。任务同步执行复用 `dispatchScheduleSync`，支持并发上限与超时，记录仍落宿主 SQLite。
- **凭据**：OAuth token 等只放宿主 secrets（`mygo.Secrets` 系统凭据库优先，无 GUI / 不可用时回退 `secrets.json` 加密文件，0600），插件只能通过业务接口获知授权状态，拿不到原始 token。OAuth 服务定义由插件后端注册（`registerOAuthService`），当前内置 GitLab 插件注册 `gitlab` / `glb`。

## 内置绿色版 Everything（文件搜索，0.12.0）

Kite 内嵌了官方便携版 Everything（`1.4.1.1028 x64`，MIT 许可，详见 `cmd/kite/assets/everything/License.txt`）与 Everything CLI `es.exe`，不需要用户安装 Everything 或管理员权限即可使用启动器的 `file` / `dir` 搜索：

- **自动释放与启动**：桌面模式首次可用时释放到 `%APPDATA%\kite\everything\`（`everything.exe` / `Everything.lng` / `es.exe` / `License.txt` / 生成的 `Everything.ini`），以命名实例（默认数据目录为 `kite`，自定义 `KITE_DATA_DIR` 自动附加路径哈希避免冲突）后台启动；`--serve` 无界面模式不启动；`KITE_EVERYTHING_BUNDLED=0` 可禁用。
- **安全**：只监听 `127.0.0.1` 回环地址（`http_server_bindings=127.0.0.1`，自动选 `37211–37230` 端口），关闭 HTTP 文件下载（`http_server_allow_file_download=0`），不显示托盘/窗口；退出 Kite 时向该实例发送 `-exit`。
- **索引范围**：默认索引所有本地固定磁盘（`C://`、`D://` … 由 `fixedDriveRoots()` 枚举，Everything 以非管理员「文件夹索引」方式扫描，自动覆盖桌面 / 文档 / 下载等用户目录），并补充未被磁盘覆盖的 `config.json` `fileSearchRoots`（网络共享 / 移动硬盘等额外目录）；首次全盘索引约需 20–40 秒（首次期间无结果，之后使用 `Everything-kite.db` 持久化，重启即时可用）；修改 `fileSearchRoots` 后下次启动自动重建配置并重启内置实例；无结果时启动器会提示当前索引位置与首次索引说明。
- **搜索优先级（0.15.3）**：外部 Everything HTTP（配置 / 环境变量 / 80·8080 自动探测）→ **内置绿色版 Everything HTTP**（本机回环通常 10ms 量级，已覆盖全部本地固定磁盘）→ `es.exe`（配置 `esPath` → PATH → **内置 `es.exe`**；仅在内置 HTTP 不可用时回退，单次限时 1.2 秒，避免系统默认 Everything 实例未响应拖慢搜索）→ 宿主最小索引（`fileSearchRoots`，fsnotify 失效 + 10 秒 TTL）。
- 解析 Everything HTTP JSON 时还原「`path` 为父目录 + `name` 为文件名」的完整路径（同时兼容旧式完整路径响应）、字符串尺寸与 FILETIME 修改时间。
- `GET /api/files/test`（宿主 token 或带 `files` 权限的插件）返回 `everything` / `bundled` / `es` / `roots` 各通道状态，便于排查。
- **设置页「文件搜索」（0.13.0）**：`GET/POST /api/settings/files`（仅宿主 token）读取 / 保存 `fileSearchRoots`、`everythingHost`/`everythingPort`、`esPath`（后端校验目录存在、端口 0–65535、es 为文件）；`POST /api/settings/files/test` 检测通道并可带 `query` 执行一次真实搜索，返回命中来源（`everything` / `es` / `bundled` / `minimal`）与结果；界面支持目录列表添加 / 移除、系统目录选择框（`/api/dialog/open`）、高级通道配置、通道状态卡片与测试搜索，修改索引目录后提示下次启动自动重启内置 Everything。

## 安全与隐私

- **敏感信息落盘加密**：`config.json` 里的 MySQL / Redis 密码、Docker 连接（SSH 密码、SSH 私钥口令、TLS 客户端私钥）与模型 API Key 不再明文保存。Windows 用 **DPAPI**（`CryptProtectData`，绑定当前 Windows 用户，带 `kite.config.v1` 熵）；DPAPI 不可用时以及 macOS / Linux 用 **AES-256-GCM**，密钥在 `%APPDATA%\kite\secret.key`（0600）。存储格式 `enc:v1:<base64>`。
- **旧配置自动迁移**：启动时若发现历史明文密码 / API Key，会就地重写为密文（日志 `plaintext secrets in config.json encrypted at rest`），无需重填。
- **接口不回显**：`GET /api/mysql/conns`、`/api/redis/conns`、`/api/docker/conns` 只返回 `hasPassword: true/false`，不返回密码；大模型配置只返回 `hasKey`，不返回 API Key。编辑连接 / 模型时留空表示保持不变（编辑连接测试也复用已保存密码 / Key）。
- **插件私有数据与凭据**：插件私有 SQLite / dataFs / tmp 均在 `plugin-data/<id>/` 下按 token 归属隔离；OAuth 等宿主秘密保留在系统凭据库或加密的 `secrets.json`；插件窗口 Untrusted + 严格 CSP，能力一律由 Go 侧权限闸门裁决。
- **清除 API Key**：`/api/llm/profiles` 传 `clearKey: true`（或在设置页勾选「清除已保存的 API Key」）可清除该模型的 Key。

## 大模型管理

- 入口：「设置 → 大模型」页签，或启动器搜 `大模型` / `llm` / `模型`；支持配置**多个** OpenAI 兼容模型，各自独立 Base URL / 模型名 / API Key。
- 预设一键填充：DeepSeek、OpenAI、通义千问（DashScope 兼容模式）、Ollama（本地免 Key）；可随时「测试连接」（真实请求一次 `/chat/completions`，返回耗时与回复）。
- 默认模型：列表里可「设为默认」，其余插件不指定模型时使用默认；删除默认后自动切换到剩余第一个。API Key 加密保存（DPAPI / AES-256-GCM）且永远不回显。
- 插件调用（需声明 `permissions: ["llm"]` 并经用户授权；拿不到 Key / Base URL，也不能修改配置）：
  - `GET /api/llm/models` → `{ models: [{ id, name, model, default }], defaultId }`
  - `POST /api/llm/chat` → `{ prompt, system?, model? }` 或 `{ messages: [{role, content}], model?, temperature?, maxTokens? }`，返回 `{ content, model, profileId, profileName, usage? }`
- 配置管理接口（`/api/llm/profiles`、`/api/llm/default`、`/api/llm/test`）只允许宿主设置页的 token；插件 token 一律 403。
- 旧版 `config.json` 里的单模型 `llm` 字段启动时自动迁移到 `llmProfiles`（默认模型 `default`）并加密。

## 内置插件

### GitLab（`permissions: ["auth", "commands", "gitlab", "shell"]`，插件版本 0.2.1）

GitLab 集成作为**独立出厂插件**接入（`cmd/kite/plugins/gitlab/`，管理页「必备插件」与侧栏可见），宿主不再内置 `glb` 命令处理或 GitLab 服务硬编码：

- **插件页面**：展示授权状态（未授权 / 已授权 / 过期、账号、GitLab 地址、OAuth 应用配置状态）、配置 OAuth 应用（GitLab 地址 / Client ID / Client Secret（加密不回显）/ 授权范围，可用环境变量 `KITE_GITLAB_BASE_URL` / `KITE_GITLAB_CLIENT_ID` / `KITE_GITLAB_CLIENT_SECRET` / `KITE_GITLAB_SCOPES` 覆盖；优先级：环境变量 > 插件设置 > 默认值）、发起 / 重新授权、退出登录、搜索项目与「我的最近项目」（按最近活动排序）、一键在浏览器打开项目。
- **`>` 命令（0.2.0）**：插件清单 `registryCommands` 声明 `glb`（关键词 `glb` / `gitlab`，`authService: "gitlab"`）；`glbCommand` 返回 `{ items, message }` 列表（图标 `gitlab`、标题 `pathWithNamespace`、小字为简介 · ★ 星标 · 地址，右侧按钮「打开」「复制地址」，默认动作 `open`），`onCommandAction` 处理 `open`（`/api/shell/open-external` 在浏览器打开）与 `copy`（返回 `copy` 由宿主写剪贴板并保持启动器打开）；隐藏页每次新开时若缓存为空会按 query 重新搜索匹配 `itemId`；插件返回 `{authRequired, authExpired}` 时宿主转换为授权失败且不累加使用频率。
- **后端**：`plugin_gitlab.go` 注册 OAuth 服务（`registerOAuthService("gitlab" | "glb")`，读取插件设置 / 环境变量），提供 `/api/gitlab/projects`（插件 token + `gitlab` 权限；`q` 为空时按 `membership=true` 列出最近项目，最多 30 条；401 时清空令牌并返回 `authRequired` / `authExpired`）。授权流程复用宿主通用 PKCE + loopback OAuth（`plugin_auth.go`），令牌只存宿主 secrets（`mygo.Secrets` 优先，回退加密 `secrets.json`），自动刷新、过期清理。
- **插件设置**：`plugin.json` 的 `settings[]` 声明 `baseUrl` / `clientId` / `clientSecret`（password）/ `scopes`，插件页通过 `GET/POST /api/plugin/settings` 读写自身配置；管理页也自动渲染同一份设置表单。
- 授权凭证作用域：`auth`（/api/auth）、`commands`（清单命令）、`gitlab`（/api/gitlab）、`shell`（在浏览器打开项目）。

### MySQL（`permissions: ["mysql", "llm"]`）

连接远程或本机 MySQL：直连、TLS（跳过 / 校验证书）、**SSH 隧道**（密码或本机私钥路径）；MySQL 密码与 SSH 密码分别加密保存、接口永不回显（只返回 `hasPassword` / `hasSshPassword`），编辑留空保持不变；连接池按 connId + db 复用。

- **SQL 编辑器**：行号、语法高亮（关键字 / 函数 / 字符串 / 数字 / 注释 / 反引号标识符）、自动补全（关键字 / 函数 / 当前库的表与列，`Ctrl+Space` 或输入触发）、格式化（`Ctrl+Shift+F`）、注释切换（`Ctrl+/`）、Tab 缩进、多查询标签（双击重命名）、选中片段执行；编辑内容自动保存。
- **执行与结果**：`Ctrl+Enter` 执行选中 / 全部；**多语句**一次执行（整批复用同一条连接，`START TRANSACTION; …; COMMIT/ROLLBACK`、会话变量、临时表、`USE` 都一致），多结果集分页签切换；**超时可选** 30s / 60s / 5min / 10min；**取消正在执行的查询**；**只读模式**（拒绝所有写语句，可在连接里设为默认）；`DROP / TRUNCATE`、无 `WHERE` 的 `UPDATE / DELETE` 执行前二次确认。
- **结果面板**：列排序 / 筛选、行号选中、**继续加载更多行**（每次 +200，最多 5000）、`NULL` 与空字符串区分展示；双击单元格查看详情（文本 / JSON 美化 / 十六进制）；复制 / 导出菜单支持 TSV / JSON / CSV / Markdown / INSERT 语句与文件导出。
- **对象树与管理**：库 → 表 / 视图 / 存储过程 / 函数 / 触发器 / 事件分组展示，支持表名搜索与刷新、右键菜单；按条件打开表（WHERE / ORDER BY / LIMIT 实时预览）；表结构弹窗分「列 / 索引 / 建表语句」页签，可**添加 / 修改 / 删除列、添加 / 删除索引**；新建表（列定义表单）、重命名、清空、删除表 / 视图、新建 / 删除数据库；查看对象定义（`SHOW CREATE ...`）。
- **行编辑**：点击表或按条件查询得到可编辑结果时，可直接**新增行 / 编辑行 / 删除行**（主键定位、NULL 勾选；无主键表按整行原值定位）。
- **导入导出**：导出当前库（或指定表）为 `.sql`（结构 + INSERT，可选 DROP，自动下载，单次上限 10 万行 / 16MB）；导入 `.sql` 脚本（多语句、注释、`DELIMITER` 存储过程脚本，逐条报告失败位置）；CSV / TSV 导入（首行表头、引号 / 转义 / 换行解析、分批写入）。
- **服务器面板**：版本、字符集、时区、只读、`sql_mode`、运行指标（连接数 / 查询数 / 慢查询 / 流量 / COM 统计）、权限（`SHOW GRANTS`）、数据库体积；**进程列表**（`SHOW FULL PROCESSLIST`）支持终止会话。
- **查询历史**：记录 SQL / 库 / 耗时 / 成功失败 / 行数，支持搜索、筛选（全部 / 收藏 / 成功 / 失败）、收藏、删除、回填编辑器（保留全部收藏 + 最近 100 条）。
- **AI 助手**（模型来自宿主「设置 → 大模型」，插件不接触 Key）：自然语言**生成 SQL**、**解释当前 SQL**、**优化当前 SQL**（自动 `EXPLAIN` 把执行计划交给模型）与**修复报错**（查询失败后一键修复）；输出**流式显示**、可停止、可应用到编辑器并执行；大库按问题相关性裁剪表结构（最多 30 张表 / 约 2 万字符）再发送给模型。

> 后端拆分为 `plugin_mysql.go`（连接 / 查询 / DDL）、`plugin_mysql_admin.go`（对象树 / 建表改表 / 行编辑 / 导入导出 / 状态进程）、`plugin_mysql_ai.go`（AI 动作 / 流式 / schema 裁剪）、`plugin_mysql_ssh.go`（SSH 隧道拨号）；`plugin_llm.go` 新增宿主侧流式模型调用 `chatCompletionStream`。

### Redis（`permissions: ["redis"]`）

- 连接管理：host / port / password / 默认 DB、ACL 用户名、TLS；**连接模式支持单机 / 哨兵（Master Name + 多个哨兵地址）/ 集群（多个种子节点）与连接超时（0–120 秒）**，地址自动补默认端口并去重；首屏无连接时显示欢迎引导
- 命令台：执行原始 Redis 命令（支持引号参数，如 `HSET user:1 name Ada`），结果格式化展示并自动刷新 Key 列表与当前详情
- 数据库列表：`INFO keyspace` 解析每个 db 的 key 数量（集群模式汇总各主节点 `DBSIZE` 记入 db0）
- Key 浏览：`SCAN` + pattern、**COUNT（1–1000 可调）与类型过滤**；支持「加载更多」、「**扫描全部 / 停止扫描**」、每行显示类型徽标与 TTL；**勾选 Key（含全选）→ 二次确认批量删除**；**导出当前已加载列表为 CSV / JSON**（CSV 带 BOM）
- Key 详情：string / hash / list / set / zset / stream，**统一分页加载（「加载更多」）**；超长 String 以 64KB 分段读取（未完整加载前只读、禁用保存，按 UTF-8 字符边界切片不产生乱码）；Stream 额外展示**消费组（XINFO GROUPS / CONSUMERS：消费者、Pending、最后投递 ID、Lag）**
- **结构化编辑**：Hash 字段增删改；List 头部 / 尾部插入、按索引修改与删除（唯一哨兵值 + LREM，精确删除指定位置、不误删前面重复值）；Set 成员增删；ZSet 成员增改分值（支持 0 分）与删除；Stream 追加（每行 `field=value`）与按消息 ID 删除；**TTL 修改**（快捷 1 分钟 / 10 分钟 / 1 小时 / 1 天 / 7 天、设为永久）；String 保存保留原 TTL
- 新建 Key：支持 String（`/api/redis/set`，可带 TTL）以及 Hash / List / Set / ZSet / Stream（`/api/redis/edit` 创建），保存后自动打开详情
- **主机信息**：8 张指标卡（版本 / 角色 / 运行时间 / 连接数 / 内存 / Key 总数与命中率 / OPS / 持久化）、`SLOWLOG GET 30` 慢查询表格（服务不支持时降级为提示）与按分段切换的 INFO 明细
- 后端：`plugin_redis.go`（连接 / DB / 扫描 / 详情 / 编辑 / 命令台）+ `plugin_redis_ext.go`（连接模式校验与地址归一化、结构化编辑、INFO / SLOWLOG 解析）；`/api/redis/edit` 统一承载 `hset/hdel`、`rpush/lpush/lset/lrem`、`sadd/srem`、`zadd/zrem`、`xadd/xdel`、`expire/persist`；`/api/redis/info` 返回 `sections / summary / slowlog`。离线测试与界面走查使用进程内夹具 `scripts/redisfixture`（miniredis，`go run ./scripts/redisfixture -addr 127.0.0.1:6390`）

### Docker（`permissions: ["docker"]`）

连接远程服务器上的 Docker 守护进程并做日常运维，支持两种连接方式：

- **SSH 隧道（推荐）**：SSH 登录（密码，或本机私钥文件路径 / `~/` 展开，支持**带口令的私钥**）后访问远端 Docker Socket（默认 `/var/run/docker.sock`）。优先用 OpenSSH `direct-streamlocal` 转发；服务器禁止转发（`AllowStreamLocalForwarding no`）时自动回退到 SSH exec `docker system dial-stdio` 通道，无需在服务器暴露 2375。**主机指纹 TOFU**：指纹留空时首次连接信任并记录 `SHA256:…` 指纹，之后服务器公钥变化会拒绝连接；也可在连接表单中手动固定 / 清空指纹。
- **Docker API（TCP / TLS）**：直连 `http://host:2375` 或 `https://host:2376`。TLS 可选填写 CA 证书 PEM（填写后按该 CA 校验服务端证书与主机名，仍可勾选跳过校验）、**客户端证书 + 私钥（mTLS）**；未填 CA 时保持跳过自签证书校验的兼容行为。
- 密码、私钥口令、TLS 客户端私钥均加密保存（DPAPI / AES-256-GCM）、接口不回显、编辑留空不变；连接池按 connId 缓存，SSH/TCP 断线自动重连一次。

功能：

- **概览**：运行中 / 已停止容器、镜像数、数据卷数、磁盘占用（`/system/df`）、Docker 版本；「主机信息」页展示引擎、主机、资源统计与磁盘占用明细。
- **容器**：列表（运行中优先，搜索 + 全部 / 运行中 / 已停止筛选，端口映射去重合并）、多选批量启动 / 停止 / 重启 / 删除（二次确认）、单行启停 / 重启 / 续运行 / 强制删除；详情弹窗含状态与配置（含主机名 / 运行用户 / 工作目录 / 内存·CPU 限制 / 只读根 / init 进程）、网络与端口、挂载、环境变量、标签。
- **运行容器**：镜像、名称、启动命令、端口映射（`8080:80`、`127.0.0.1:5353:53/udp`）、环境变量、数据卷挂载（`源:容器路径[:ro]`）、标签、网络（bridge / host / none / 自定义网络名）、重启策略（`no` / `always` / `unless-stopped` / `on-failure[:次数]`）、运行用户、工作目录、主机名、内存（MB）/ CPU（核）限制、特权模式、只读根文件系统、自动移除（`--rm`）、TTY、init 进程、创建后立即启动；所有参数后端校验，失败给出 Docker 原始错误。
- **日志**：尾部 100–2000 行快照（自动解复用多路复用流，TTY 容器按原文显示）、**实时跟随流**（NDJSON 流式传输，停止后保留已收日志）、关键字过滤、从 / 到时间范围、时间戳显示、复制、按关键字过滤下载为 `.txt`。
- **事件**：新增「事件」页签订阅 Docker events 实时流（容器 / 镜像 / 网络 / 数据卷类型筛选、暂停 / 继续、清空、去重），可观察启停、拉取、挂载等变更。
- **监控 / 命令**：每 2.5 秒自动刷新 CPU / 内存 / 网络 / 进程 / 磁盘 I/O，并绘制最近 40 次采样的 CPU / 内存趋势曲线（纵轴自适应刻度）；一次性命令（`redis-cli PING`、`ls -la /`，含管道 / 重定向 / 变量时经 `/bin/sh -c` 执行，否则直接 argv，兼容无 shell 镜像）。
- **交互式终端（exec TTY）**：容器列表运行中容器一键打开（详情「命令」页签亦可）；基于 xterm.js + WebSocket + Docker exec PTY，经 `/api/docker/exec/ws` 双向流（SSH 隧道 / TCP·TLS 原始连接劫持）。自动选择 shell（优先 bash，依次回退 sh / ash），也可手动选择 `/bin/sh`、`/bin/bash`、`/bin/ash`、`/bin/zsh` 并指定运行用户；支持窗口自适应 resize（`/exec/{id}/resize`）、重连、清屏、选中复制（`Ctrl+Shift+C`）与粘贴（`Ctrl+Shift+V` / `Ctrl+V` / 右键）、进程退出码提示。WebSocket 必须同源并携带有效 Kite token（通过 `Sec-WebSocket-Protocol` 子协议传递，不暴露在 URL），终端关闭即断开 exec 会话。
- **容器文件**：详情「文件」页签浏览 / 进入目录 / 直接跳转路径 / 上级目录，新建目录、上传文件（单次 ≤ 64 MB）、文本预览（≤ 512 KB，自动识别二进制 / 特殊文件 / 符号链接）、下载、递归删除（二次确认，禁止删除 `/`）；大目录归档读取限制 32 MB / 20000 条并提示截断。
- **镜像**：列表、搜索、拉取（逐条进度流，可取消）、**构建**（Dockerfile + 附加文件打包为构建上下文，支持构建参数 / `--no-cache` / `--pull`，实时输出与最终镜像 ID）、**打标签**、**推送**（用户名 / 密码或令牌仅用于本次 `X-Registry-Auth`，不落盘）、**历史**（层列表与创建指令）、**导出 tar** / **导入 tar**、删除、清理悬空镜像；镜像行可直接「运行」。
- **统一清理**：清理弹窗可组合清理已停止容器、悬空镜像 / 全部未使用镜像、未使用匿名卷 / 含具名卷、未使用网络、构建缓存，逐项返回删除数量与释放空间；危险操作统一使用二次确认弹窗。
- **数据卷 / 网络**：数据卷列表（驱动 / 占用 / 引用 / 挂载点）、新建、删除（被引用时后端拒绝并提示）；网络列表（内置标记、已连接容器）、新建（bridge / overlay / macvlan / ipvlan）、删除（内置或仍有容器连接时禁用按钮）。

对应后端：`plugin_docker.go`（连接 / 概览 / 容器 / 基础镜像 / 卷 / 网络接口）、`plugin_docker_stream.go`（日志跟随流与下载、events 流、镜像拉取/推送/构建进度流、标签/历史/导出/导入、统一清理）、`plugin_docker_files.go`（容器文件列表 / 下载 / 上传 / 新建目录 / 删除）、`plugin_docker_terminal.go`（`/api/docker/exec/ws` 交互终端 WebSocket 与 exec TTY 协议）与 `docker_client.go`（HTTP over TCP/TLS/SSH 传输、mTLS、主机指纹校验、原始连接劫持、流解复用、命令 argv 规则）。终端前端使用 vendored xterm.js 5.5.0 与 addon-fit 0.10.0（MIT，许可证在 `cmd/kite/plugins/docker/vendor/`）。

> 本机没有 MySQL / Redis 服务时，连接测试和查询会报错，这属正常；装上服务后即可使用。Docker 插件推荐用 SSH 连接；也可用 `--serve` 模式在浏览器中直接调试。

### 备忘录（`notes`，`permissions: ["storage", "clipboard", "commands"]`）

- 轻量三栏：左侧笔记列表（新建 / 搜索 / 置顶标记 / 摘要 / 时间）、右侧标题 + 正文编辑；首次打开自动创建欢迎笔记。
- **行号边栏（0.16.1）**：编辑区左侧显示逻辑行号；用隐藏镜像按与正文相同的宽度 / 字体 / 换行规则逐行测量视觉高度，因此一段长文字自动换行时只占用一个行号、后续行号仍与正文逐行对齐；滚动时行号随正文同步平移；光标所在行在行号栏高亮并显示左侧指示条（`selectionchange` / 点击 / 聚焦更新，失焦清除）；编辑信息栏显示「更新于 时间 · N 字 · M 行」。
- 自动保存（输入防抖 380ms 写入插件独立 SQLite `storage`）、`Ctrl+N` 新建、`Ctrl+S` 立即保存、搜索高亮、置顶 / 取消置顶、二次确认删除、复制内容到剪贴板（`/api/clipboard`）。
- 启动器 `>memo:关键词`（或 `memo 关键词`）：隐藏页读取笔记返回结果列表（图标 / 标题 / 更新时间 · 摘要 /「打开」「复制内容」按钮）；单击或 Enter 默认打开，`/api/plugin/open-self` 打开并聚焦备忘录窗口并定位到该条笔记（`notes.pendingOpen` 跨页面传递）；`复制内容` 由宿主写剪贴板并保持启动器打开。
- 实现文件：`cmd/kite/plugins/notes/{plugin.json,index.html,style.css,app.js,icon.svg}`。

### JSON 编辑器（`json-editor`，`permissions: ["storage", "clipboard"]`）

- 离线编辑器：随插件打包 CodeMirror 5（MIT，`vendor/`，含 javascript(JSON) 模式、`closebrackets`、`matchbrackets`、`active-line`、`foldcode` / `foldgutter` / `brace-fold`、`show-hint`），不依赖任何外网 CDN。
- **自动补全**：对象键位置输入 `"` 自动弹出候选（当前文档已有键优先 + 常用键，支持输入过滤 / 上下键 / 回车 / 点击接受），值位置补全 `true / false / null`，`Ctrl+Space` 手动触发；自动闭合括号 / 引号，Enter 在 `{}` / `[]` 中间自动展开缩进。
- **语法检测**：输入实时 `JSON.parse` 校验，顶部状态胶囊与行内高亮定位错误行，中文错误说明（如缺少逗号 / 属性名未加双引号 / 字符串未闭合 / JSON 不完整），同时给出原始报错提示。
- **折叠 / 展开**：gutter 箭头（点击逐块折叠）+ 「折叠」「展开」按钮（`foldAll` / `unfoldAll`），折叠处显示可点击展开的 `↔` 标记。
- **变换并复制**：`压缩并复制`（单行 JSON）、`压缩转义并复制`（压缩后转义引号 / 反斜杠，不含首尾引号，便于嵌入代码字符串）、`转 XML 并复制`（自动声明、属性映射 `@attr`、文本 `#text`、数组按单数标签展开如 `items → item`、单键根对象直接作为根标签，含 `<?xml version="1.0" encoding="UTF-8"?>`）；另有 `格式化`、`粘贴`（读剪贴板）、`清空`（可撤销）。
- **`this` 表达式侧栏**：底部输入表达式（默认 `this.address`），右侧实时以语法着色展示结果与类型摘要，支持路径建议芯片；表达式求值使用自研安全子集解析器（**不使用 `eval` / `new Function`**，兼容插件页 `script-src 'self'` CSP）：`this`、`.prop` / `?.prop`、`[expr]`、`.length`、`Object.keys/values/entries`、`JSON.stringify`、`Array.isArray`、字符串 / 数组只读方法、`+ - * / % == === != !== < <= > >= && || ?? !` 与括号字面量；屏蔽 `__proto__` / `constructor` 等危险属性。`复制结果` 复制原始值或格式化 JSON。
- 文档与表达式自动持久化到插件 `storage`（防抖 420ms，刷新恢复并重新求值）。
- 实现文件：`cmd/kite/plugins/json-editor/{plugin.json,index.html,style.css,app.js,icon.svg,vendor/*}`；插件内代码完全运行在页面侧，不需要任何 Go 业务代码。

## 目录结构

```text
kite/
├── cmd/
│   ├── kite/                  # 应用主程序（Go 主包，mygo.config.ts 的 main）
│   │   ├── main.go            #   启动器窗口、全局热键、IPC（Launcher）、托盘入口
│   │   ├── plugin_*.go        #   插件宿主 / 市场 / 授权 / 通用 API / 设置 / 脚手架
│   │   ├── plugin_storage.go / host_db.go / plugin_schedule.go / cron.go  # 私有 SQLite 存储、宿主 SQLite、后台调度与 cron
│   │   ├── plugin_bridge.go / plugin_hidden.go / plugin_commands.go / plugin_auth.go / plugin_filesearch.go  # Preload 桥接、隐藏页执行、命令补全、OAuth、FileIndex
│   │   ├── plugin_mysql*.go / plugin_redis.go / plugin_docker*.go / plugin_llm.go
│   │   ├── docker_client.go   #   Docker TCP/TLS/SSH 传输层
│   │   ├── secret*.go         #   敏感字段加密（DPAPI / AES-256-GCM 回退）
│   │   ├── settings.go / appearance.go / tray.go / devserver.go
│   │   ├── *_test.go          #   Go 单测 + KITE_LIVE=1 真实服务端到端
│   │   ├── manager/ consent/ settings/   # 内嵌宿主页面（管理 / 授权 / 设置）
│   │   ├── plugins/           #   出厂插件源码（MySQL / Redis / Docker / GitLab / 备忘录 / JSON 编辑器）
│   │   └── assets/            #   内嵌图标（icon.png / tray.png）+ 内置 Everything 便携版
│   ├── site/                  # 官网后端（账号 / 安装包 / 插件审核 / 官方市场 registry，纯 Go）
│   ├── pluginpack/            # 单插件打包 CLI（与官网后端共用 internal/pluginpkg 校验规则）
│   ├── kitesign/              # 市场签名工具（keygen / sign / verify）
│   └── marketbuild/           # 市场打包工具（生成签名 registry.json + zip）
├── src/ + index.html          # 启动器前端（Vite + TypeScript）
├── resources/icon.png         # 安装包 / 应用图标（mygo 打包用）
├── market/                    # 插件市场示例（registry.example.json + 说明）
├── site/                      # 官网前端（首页 / 插件市场 / 使用文档 / 开发者文档 / 打包规范 / 账号中心 / 管理后台 + 安装包副本）
├── internal/pluginpkg/        # 插件包规范与校验（pluginpack 与官网后台上传共用）
├── scripts/e2e-smoke.mjs      # 前端 e2e 冒烟（--serve + 无头 Chrome / CDP）
├── docs/                      # PLUGIN_DEV.md（插件开发与 window.kite 桥接）、ROADMAP.md（路线图）
├── design.md                  # 插件宿主核心子系统设计规格（调度 / 存储 / 命令补全）
├── .github/workflows/         # ci.yml（单测 + e2e）、market.yml（市场构建）
├── mygo.config.ts / package.json / vite.config.ts / tsconfig.json
├── go.mod / go.sum / bun.lock
└── README.md / LICENSE
```

常用命令（仓库根目录执行）：

```sh
go build -o kite ./cmd/kite        # 编译应用（纯 Go，无 cgo）
go test ./...                      # 全部单元测试
go run ./cmd/marketbuild -plugins cmd/kite/plugins -out dist-market -base-url <前缀>   # 市场打包
bun run build:web                  # 前端类型检查 + 构建到 dist/
```

`cmd/kite/` 内按主题拆文件，每个 `plugin_*.go` 对应一块能力：

| 文件 | 说明 |
|---|---|
| `main.go` | 启动器窗口、全局热键、IPC 服务（`Launcher`） |
| `plugin_host.go` | 插件目录种子 / 热加载 watcher / 权限校验 / 本地 HTTP / 独立 origin / 插件窗口 |
| `plugin_market.go` | 插件管理 API、市场 registry、zip 安装 |
| `plugin_install.go` | 市场安装（sha256 + 签名校验、备份 / 回滚、来源与更新检测） |
| `plugin_dev.go` | 本地开发绑定（`/api/plugins/dev-links`，指向源码目录热调试） |
| `plugin_generic.go` | 通用能力 API（剪贴板 / 通知 / 外链 / 对话框） |
| `plugin_settings.go` | 插件设置（schema、密码加密保存、宿主 / 插件读取接口） |
| `plugin_scaffold.go` | `kite plugin new` 脚手架（生成插件骨架模板） |
| `plugin_kv.go` | 插件 KV 存储（`/api/kv/*`，按插件隔离） |
| `plugin_consent.go` | 权限授权状态机、授权页接口、授权窗口 |
| `plugin_sign.go` | 市场条目 Ed25519 签名校验 |
| `plugin_mysql.go` / `plugin_mysql_admin.go` / `plugin_mysql_ai.go` / `plugin_mysql_ssh.go` | MySQL 插件后端：连接与查询（多语句单连接 / 取消 / 只读 / 超时 / DDL）、对象树与建表改表 / 行编辑 / 导入导出 / 状态进程、AI 动作与流式 / schema 裁剪、SSH 隧道 |
| `plugin_redis.go` / `plugin_redis_ext.go` | Redis 插件后端 API：连接（单机 / 哨兵 / 集群 / 超时）、DB 概览、SCAN（COUNT / 类型过滤 / 集群汇总）、Key 详情（分页 / 字符串分段 / Stream 消费组）、结构化编辑、命令台；INFO / SLOWLOG 解析 |
| `plugin_redis_test.go` / `scripts/redisfixture/` | Redis 离线测试（miniredis 进程内夹具：连接校验、SCAN、分页与中文边界分段、五类编辑、TTL、INFO 解析）与本地演示夹具 |
| `plugin_mysql_ext_test.go` / `mysql_ext_live_test.go` | MySQL 扩展单测（语句拆分 / 只读判定 / 行 SQL / 列定义 / 加密 / AI 流式）与真实库实时测试（含 SSH 隧道 / 事务 / 导入导出） |
| `plugin_llm_test.go` / `launcher_home_test.go` | 多模型 CRUD / 加密 / 迁移 / 插件调用权限、启动器首页分组与固定单测 |
| `host_db.go` / `plugin_storage.go` | 宿主 SQLite（`kite.db`：调度 / 运行记录 / 命令频率 / 插件命令）与每插件独立 SQLite 存储、`safeJoin`、KV / 文档 CAS、dataFs、tmp 清理、卸载数据处置 |
| `plugin_schedule.go` / `cron.go` | 后台任务：cron 5/6 字段解析、5 年范围下次触发、持久化任务与执行记录、调度循环、并发上限、超时 / panic、重启恢复跳过、`host/launch/both` 路由 |
| `plugin_schedule_admin.go` / `file_settings.go` | 宿主设置页管理接口（仅宿主 token）：后台任务列表 / 启停 / 立即运行（同步返回状态与耗时）/ 删除 / 运行记录；文件搜索配置保存校验、通道检测与测试搜索（返回来源） |
| `plugin_bridge.go` / `plugin_hidden.go` / `plugin_auth.go` / `plugin_filesearch.go` | Preload `window.kite` 桥接脚本、Untrusted 隐藏页执行器、宿主 secrets 与通用 PKCE OAuth 服务注册（服务由插件后端提供）、FileIndex（外部 Everything HTTP / es.exe / 内置 Everything / 最小索引） |
| `plugin_gitlab.go` | GitLab 插件后端：注册 `gitlab`/`glb` OAuth 服务（读取插件设置与环境变量）、`/api/gitlab/projects` 项目搜索（授权门控、401 清理、分页上限） |
| `everything_portable.go` | 内置绿色版 Everything + ES：嵌入资源释放到数据目录、实例与端口管理、生成 `Everything.ini`、文件夹索引范围、配置变更重启、回环 HTTP 探测、退出清理 |
| `plugin_commands.go` | 命令注册表与插件命令持久化、`ParseInput` 纯函数、AlphaKey 拼音、分档排序与分层筛选、插件清单 `registryCommands` 同步、插件命令授权结果转换、内置 `file/dir` 处理器、启动器 `Resolve` / `ExecuteCommand` / `StartAuth` 绑定 |
| `plugin_command_list.go` | `>` 命令结果列表与动作（0.15.0）：`Launcher.ListCommand` / `RunCommandAction` 绑定、`commandList` / `commandAct`、内置 file/dir 列表项（图标 / 标题 / 小字 / 按钮）与动作（系统打开、文件管理器定位、复制路径）、插件 `onCommand` 列表归一化与 `onCommandAction` 动作分发、`copy` / `keepOpen` 协议 |
| `plugin_command_list_test.go` | 命令结果列表与动作单测：内置 file/dir 列表项与动作（打开 / 定位 / 复制路径桩）、插件新协议 items / 旧协议文本 / 授权 / 失败归一化、`copy` 不回传前端、条数与按钮截断 |
| `plugin_bundled_assets_test.go` | 出厂插件资源测试：校验 `notes` / `json-editor` 清单、权限、`> memo` 命令声明、页面脚本关键协议与 CodeMirror 离线依赖齐全 |
| `plugin_scaffold.go` / `plugin_scaffold_test.go` | `kite plugin new <id>` 插件脚手架：清单含 `commands` 权限与 `registryCommands`（命名空间由 id 派生）、`app.js` 内置 `>` 命令结果列表与按钮动作示例；测试覆盖脚手架文件、命名空间规则与「新插件零 Go 改动接入列表 / 动作」|
| `everything_drives_windows.go` / `everything_drives_other.go` | 枚举本地固定磁盘根目录（`GetLogicalDriveStringsW` + `GetDriveTypeW`，仅 DRIVE_FIXED）供内置 Everything 默认索引 |
| `plugin_docker.go` / `docker_client.go` | Docker 连接（含私钥口令 / 主机指纹 TOFU / TLS CA + mTLS）、概览、容器列表与扩展运行参数、镜像 / 数据卷 / 网络接口、TCP/TLS/SSH 传输与流解复用 |
| `plugin_docker_stream.go` / `plugin_docker_files.go` | Docker 流式能力（日志跟随与下载、events、pull/push/build 进度）、镜像标签 / 历史 / 导出 / 导入、统一清理；容器文件列表 / 下载 / 上传 / 新建目录 / 删除 |
| `plugin_docker_terminal.go` | 交互式终端 WebSocket（exec TTY / resize / exit code，token 子协议鉴权） |
| `plugin_docker_terminal_test.go` / `plugin_docker_ext_test.go` / `plugin_docker_ext_mock_test.go` / `plugin_docker_ext_live_test.go` | 终端参数与 Upgrade 单测；重启策略 / TLS Config / 密钥加密 / 构建上下文 / 认证头 / 多路复用流单测；mock Engine API 的 pull / push / build / tag / history / export / import / prune 协议测试；真实 Docker 的扩展能力完整 live 测试（TOFU 指纹、扩展运行参数、跟随日志、事件流、文件管理、镜像构建/导出/导入） |
| `plugin_llm.go` | 宿主多模型管理（`/api/llm/profiles`、`default`、`test`）与插件调用接口（`/api/llm/models`、`/api/llm/chat`），OpenAI 兼容调用 |
| `plugin_store.go` | `%APPDATA%\kite\config.json` 读写（连接、LLM、市场、授权、快捷键） |
| `secret*.go` | 敏感字段加密：Windows DPAPI / AES-256-GCM 回退，历史明文迁移 |
| `settings.go` / `tray.go` | 设置接口与窗口、快捷键注册 / 切换、托盘图标与菜单、通知 |
| `appearance.go` | 启动器外观：不透明度 / 预设与自定义壁纸（`/api/appearance`、`Launcher.Appearance`、窗口实时应用）与 `appearance_test.go` |
| `devserver.go` | `kite --serve` 无界面插件服务模式（供浏览器调试 / 自动化走查） |
| `manager/` / `consent/` / `settings/` | 内嵌宿主页面（与插件共用 CSP 与 token 传入方式）；设置页含快捷键 / 外观 / 文件搜索 / 后台任务 / 大模型五个页签 |
| `plugins/` | 出厂插件源码（MySQL、Redis、Docker、GitLab；首次启动复制到用户目录） |
| `assets/` | 内嵌应用图标 `icon.png`、托盘图标 `tray.png` 与 `assets/everything/`（绿色版 `everything.exe` / `Everything.lng` / `es.exe` / `License.txt`） |
| `p0_test.go` | P0 单元测试：加密存储、接口脱敏、授权闸门、签名校验、签名安装 |
| `docker_test.go` | Docker 单元测试：连接脱敏、端口解析、镜像引用拆分、argv 规则、日志解复用、mock API 全流程 |
| `plugin_ext_test.go` / `plugin_market_test.go` / `plugin_market_ext_test.go` | 插件扩展 API、市场安装回滚、zip 安装与 zip-slip 单测 |
| `plugin_scaffold_test.go` / `plugin_isolation_test.go` | 脚手架、独立 origin、更新提示条、scope 闸门单测 |
| `extra_test.go` | 计算器、拼音匹配、Redis 命令解析、KV、权限、出厂插件升级单测 |
| `e2e_live_test.go` | 真实 MySQL/Redis/Docker 端到端 + mock 大模型生成 SQL（`KITE_LIVE=1 go test -run TestLive -v ./cmd/kite`） |
| `plugin_subsystems_test.go` | 新子系统单测：cron、存储 KV/文档 CAS/路径安全/卸载、调度验证/模式/并发/超时/panic/重启恢复、GitLab 插件 OAuth + `/api/gitlab/projects` + 清单 `glb` 命令 + 插件设置自更新/禁用清理、命令解析/排序/筛选/持久化、FileIndex（真实格式 Everything HTTP 解析、内置配置生成）/最小索引/内容匹配、桥接契约；0.13.0 设置页接口（文件搜索配置校验/通道检测/测试搜索来源、后台任务列表/启停/立即运行/删除/运行记录/插件 token 403） |
| `design.md` | 宿主核心子系统实现规格（后台任务 / 数据存储 / 命令补全）与其行为边界 |

根目录其它：

| 路径 | 说明 |
|---|---|
| `scripts/e2e-smoke.mjs` | 前端 e2e 冒烟（`--serve` + 无头 Chrome / CDP，CI `e2e` job 执行） |
| `cmd/kitesign/` | 插件市场发布者签名工具（keygen / sign / verify） |
| `cmd/marketbuild/` | 市场打包（`-plugins` 默认 `cmd/kite/plugins`） |
| `docs/PLUGIN_DEV.md` | 插件开发指南（manifest、权限、KV、市场打包） |
| `docs/ROADMAP.md` | 路线图与已完成项 |
| `.github/workflows/ci.yml` | GitHub Actions CI（vet / test / typecheck / build / e2e） |
| `index.html` / `src/` / `src/mygo.ts` | 启动器前端（`mygo.ts` 为生成文件） |

## 真实服务端到端测试

`e2e_live_test.go` 会在真实服务上走完接口：连接测试、库表/列、聚合与 JOIN 查询、DDL + 索引、DML、错误 SQL；Redis 自包含夹具覆盖 DB 概览、SCAN、string/hash/list/set/zset/stream 详情、命令台、新建与删除；`TestLiveMySQLGenerate` 用本地 mock 的 OpenAI 兼容服务验证「真实表结构 → 带鉴权请求 → 去除 markdown 围栏 → 返回 SQL → 在真实 MySQL 上执行成功」，不依赖外部模型服务和真实 Key。

```sh
KITE_LIVE=1 KITE_MYSQL_HOST=<host> KITE_MYSQL_PASS=*** \
KITE_REDIS_HOST=<host> KITE_REDIS_PASS=*** \
KITE_DOCKER_SSH_HOST=<host> KITE_DOCKER_SSH_PASS=*** \
go test -run TestLive -v .
```

`TestLiveDocker` 通过 SSH 连接真实服务器上的 Docker：测试连接、概览、容器列表/详情/日志/监控、镜像列表、数据卷与网络创建删除，并用本地镜像完整跑一遍「创建 → 运行 → exec → 停止 → 启动 → 强制删除」；`TestLiveDockerExt` 在同一主机验证 0.10 扩展能力：TOFU 指纹记录与篡改拒绝、扩展运行参数生效、日志快照/实时跟随流/关键字下载、events 事件流、容器目录浏览/上传/下载/新建目录/删除（含路径穿越与根目录保护）、镜像构建/历史/标签/导出/导入；`TestDockerExtMockServerTCP`（不需真实 Docker）用 mock Engine API 验证 pull / push（`X-Registry-Auth`）/ build（tar 上下文与 `aux.ID`）/ tag / history / export / import / prune（`filters` 与汇总）的流式协议细节。

0.13.0 设置页新增「文件搜索」「后台任务」页签，由 `TestFileSettingsAdminAPI` / `TestScheduleAdminAPI` 覆盖接口校验与权限；e2e 冒烟扩到 **34 项**（新增文件设置保存 / 测试搜索命中最小索引来源、任务空状态与宿主/插件接口权限）；无头 Chrome 走查覆盖索引目录增删、非法路径拦截、通道检测、测试搜索、任务启停 / 立即运行（`--serve` 记 skipped）/ 运行记录 / 二次确认删除。

0.16.1 备忘录行号与官网验证：`TestBundledNotesAndJSONEditor` 增加对行号脚本（`measureVisualLines` / `renderGutter` / `syncGutterScroll` / `lineGutterInner`）的断言；无头 Chrome 以 24 行（含多段自动换行长文本、连续空行、超长无空格行）验证行号数量与结尾行号、每条逻辑行号与隐藏镜像的视觉高度逐一对应、无重叠、当前行高亮随光标跳转（第 15 行）、失焦清除、滚动 `translateY = -scrollTop` 完全同步（gutter 总高 743.47px ≈ textarea scrollHeight 743px）；仓库 `site/` 四个页面通过无头 Chrome 检查：无重复 id、无失效图片与空链接、桌面与 390px 移动端无横向溢出，移动端导航展开 / 关闭、市场分类筛选与搜索（docker → 1 条、无结果空态、效率工具 → 2 条）、文档目录跳转（`#json` 定位与高亮）与代码块复制按钮均已验证；全部站内链接与跨页锚点由脚本检查通过。

0.16.0 两个纯插件出厂插件验证：`TestBundledNotesAndJSONEditor` 覆盖清单 / 权限 / `> memo` / 脚本关键协议 / 离线 vendor 资源；`TestPluginOpenSelfAPI` 覆盖 `/api/plugin/open-self` 方法限制、仅插件调用与放行路径；无头 Chrome 走查 24 项（JSON 编辑器：初始 `this.address → "杭州"`、语法错误定位、9 组 this 表达式与出错提示、键补全弹窗与接受候选、折叠 / 展开、压缩 / 压缩转义 / 转 XML 剪贴板内容、单键根 XML、格式化 / 清空 / 粘贴、刷新恢复；备忘录：首次欢迎笔记、新建自动保存、置顶、搜索高亮 / 空态、复制内容、二次确认删除、刷新恢复、Ctrl+N）；另在原生 WebView2 会话中经远程调试验证新插件的 `kite.storage` 桥接与 `>memo:` 打开窗口。

0.15.4 新插件接入命令结果列表验证：`kite plugin new demo-notes` 生成的插件不改 Go 代码即可在启动器 `>` 补全中出现，并渲染带图标 / 标题 / 小字 / 按钮的结果列表；`TestScaffoldPluginFiles` / `TestScaffoldPluginCommandListWithoutGoChanges` 覆盖脚手架清单、命名空间派生、未授权不可解析、授权后进入命令表、`commandList` / `commandAct` 协议；另用 WebView2 远程调试驱动真实启动器，验证一个独立目录放入 `plugins/` 的新插件（仅 `plugin.json` + `app.js`）完成 `>demo:hello` 列表、Enter 默认动作、右侧「复制文本」按钮与空查询提示，无需重启或改任何 Go 文件。

0.15.2 修复 `>file:kite` 搜不到文件：内置 Everything 索引范围从仅桌面 / 文档 / 下载扩展为**全部本地固定磁盘**（`fixedDriveRoots` 枚举 C:/、E:/、F:/、G:/ 等；`mergeIndexFolders` 去重并跳过已被磁盘覆盖的目录，额外 `fileSearchRoots` 只用于网络共享 / 移动硬盘）；`TestFixedDriveRootsAndMergeFolders` 覆盖磁盘枚举、`mergeIndexFolders` / `pathWithin`；无结果消息改为附带当前索引位置与「首次全盘索引可能需要几十秒」的提示；设置页文案与固定磁盘展示同步更新；同时修复 `es.exe` 回退链与搜索延迟：实测系统默认 Everything 实例不响应时 `es.exe -p ...` 每次耗时约 2 秒，而内置 Everything HTTP 仅约 10ms；`searchFilesWithSource` 调整为 外部 HTTP → 内置 Everything → es（限时 1.2 秒，仅内部不可用时）→ 最小索引，`>file:kite` 全链路从约 2 秒降到约 13ms（`TestFileSearchBundledPreferredOverEs` 用 `hostname.exe` 充当 es 桩并断言 <1s）；`dir:` 无结果时明确提示只检索文件夹、查找文件请用 `>file:`。实测冷启动首次全盘索引约 24 秒，之后 `>file:kite` 可命中 `E://go_projects//kite` 等项目文件（索引 343 条，持久化后重启立即可用）。

0.15.1 修复 `>file:` 实时搜索导致启动器消失：`searchEs` 启动控制台程序 `es.exe` 未隐藏窗口时，Windows 会闪现控制台并抢走前台焦点，触发启动器 `OnBlur` 自动收起；`hideChildWindow`（Windows 同时设置 `HideWindow` 与 `CREATE_NO_WINDOW`；Everything 启停子进程同样处理）彻底避免控制台窗口，`guardLauncherFocus` 在 `es.exe` 运行期间（1.2s）忽略启动器失焦作为保险；新增 `TestLauncherFocusGuard` / `TestHideChildWindow`。

0.15.0 启动器 `>` 命令结果列表由 `plugin_command_list_test.go` 覆盖：内置 `file` / `dir` 列表项（图标归类、可执行文件按钮文案、路径 + 大小小字、按钮 id / 主按钮）与动作（默认打开文件 / 文件夹、`reveal` 文件管理器定位、`copy` 写剪贴板并保持打开、缺失路径 / 未知动作 / 系统错误透传）、插件 `onCommand` 新协议 `{items, message}` 与旧协议 `{title,text}` / 字符串 / 授权提示的归一化、`onCommandAction` 结果（`ok:false` 不累加频率、`copy` 只写剪贴板不回传前端、空 action 走默认、无 `onCommandAction` 的报错）以及 200 项 / 8 按钮上限；桥接脚本断言新增 `onCommandAction`、`__kite_dispatchCommandAction`。启动器页面用无头 Chrome + `mygo` stub 走查 16 项（`>` 补全 → `>file:`、140ms 防抖只发 1 次列表请求、列表图标 / 标题 / 小字 / 按钮渲染、Enter 与鼠标单击等价、按钮动作、`keepOpen` 复制提示、Tab 聚焦按钮、方向键切换、GitLab 列表与复制地址、旧协议文本降级、空结果、授权后自动加载、`file 简历` 关键词形态、内容感知紧凑候选回归），页面无 JS 异常。

0.14.0 Redis 插件升级由 `plugin_redis_test.go` 使用进程内 miniredis 离线覆盖（无需真实 Redis）：连接模式校验与地址归一化、SCAN COUNT / 类型过滤、String 分段（含中文多字节边界不截断）、Hash / List / Set / ZSet / Stream 分页、Stream 消费组、全部结构化编辑（含 List 重复值按索引精确删除、ZSet 0 分）、TTL / PERSIST、INFO / SLOWLOG 解析；无头 Chrome 对插件页走查 19 项（类型过滤、扫描全部 / 停止、多类型新建、五类结构化编辑、列表分页、300KB String 分段拼装、TTL 弹窗、主机信息、连接模式表单、CSV / JSON 导出下载），页面无 JS 异常；e2e 冒烟新增 3 项（未声明 `redis` 权限的插件调用 `/api/redis/edit|info|key` 均 403）。

0.11.0 宿主核心子系统由 `plugin_subsystems_test.go` 离线覆盖（cron、SQLite 存储与乐观并发、调度模式/并发/超时/panic/恢复、GitLab 插件 OAuth / 项目接口 / 清单命令 / 设置自更新与禁用清理、命令解析筛选排序、FileIndex 真实格式 Everything HTTP 解析与内置配置、最小索引、桥接契约）；启动器 `>` 命令模式另用无头 Chrome + `mygo` stub 走查（分组补全、Hint、授权候选、过期重授权、内容感知并集、防抖）；真实 MyGo 窗口下验证了 Untrusted + PreloadScript + SQLite 写入 + 隐藏调度窗口执行；0.12.0 在原生 WebView2 中验证：启动器全局图标网格出现 GitLab、`>file:` 经内置绿色版 Everything 命中索引文件、GitLab 插件页完成真实 PKCE OAuth（Mock GitLab）并加载最近项目、`>glb:` 在插件窗口活跃与关闭后（隐藏页）两种路径均返回项目结果；内置 Everything 的配置变更自动重启、实例复用与仅回环监听均已实测。

不设 `KITE_LIVE=1` 时真实服务测试自动跳过，CI 不依赖外部服务。

## 环境提示

- 需要 Go 1.27+、Bun；Windows 需要 WebView2 Runtime（`mygo doctor` 可检查）
- 在受限 / 沙箱终端里跑，WebView2 加载页面可能报 `COREWEBVIEW2_WEB_ERROR_STATUS 9`（ConnectionAborted）。
  此时给进程加 `--no-sandbox` 即可，普通桌面终端一般不用：

```sh
WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS="--no-sandbox" bun run dev
```

## 许可证

本项目采用 [MIT License](./LICENSE) 开源，Copyright (c) 2026 Kite contributors。

内嵌或随附的第三方组件（如官方便携版 Everything）遵循各自的许可证，详见对应目录中的许可文件。
