---
name: kite-dev
description: 在 Kite（Go + MyGo 桌面启动器，仓库 E:/go_projects/kite）中开发、调试、扩展或修复主程序时的项目开发指南。当任务涉及启动器前端、插件宿主、命令系统、设置页、出厂插件、打包界面、运行 Go 测试或前端 e2e 时使用。
agent_created: true
---

# Kite 主程序开发指南（交接给后续 AI）

仓库根：`E:/go_projects/kite`（Windows，纯 Go 无 cgo，MyGo 框架，前端 Vite + TypeScript，Bun 构建）。

## 先读这些

- `AGENTS.md`：一页纸命令与约束。
- `docs/API.md`：宿主 HTTP API、权限与官网后端 API。
- `docs/PLUGIN_DEV.md`：插件协议与 `window.kite` 桥。
- `docs/ROADMAP.md`：已完成 / 待办基线。
- 改代码前先 `git status --short` 与 `git log --oneline -5`，保留已有未提交改动。

## 常用命令

```sh
go vet ./...
go test ./...                       # CI 在 Linux 上跑；cmd/site 测试需要 MySQL（见下）
bun run typecheck && bun run build:web
./node_modules/.bin/mygo build      # 产出 build/windows-amd64/kite.exe + kite-setup-<ver>-amd64.exe
bun run generate                    # 改了 Launcher 导出方法后重生成 src/mygo.ts
KITE_BIN="E:/go_projects/kite/build/windows-amd64/kite.exe" node scripts/e2e-smoke.mjs   # 38+ 项 --serve e2e
KITE_BIN="E:/go_projects/kite/build/windows-amd64/kite.exe" node scripts/e2e-launcher.mjs # 原生窗口 e2e（Windows）
KITE_BIN="..." node scripts/perf-baseline.mjs    # 冷启动 / 空闲内存 CPU 基线
KITE_SITE_TEST_DSN='root:<pw>@tcp(<host>:3306)/' go test ./cmd/site -count=1
```

- `go test ./...` 在 Windows 上个别测试有平台差异：`launcher_focus_test.go` 仅 Windows 构建；`GOOS=linux go vet ./cmd/kite` 会因它报错，属已知现象。
- 生产启动：`WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS=--no-sandbox ./build/windows-amd64/kite.exe`；数据目录默认 `%APPDATA%\kite`，`KITE_DATA_DIR=<dir>` 可隔离。
- 测试时如需避免干扰用户剪贴板：`KITE_DISABLE_CLIPBOARD_HISTORY=1`；禁用内置 Everything：`KITE_EVERYTHING_BUNDLED=0`。

## 代码地图

| 关注点 | 位置 |
|---|---|
| 启动器 Go 方法 / 搜索 / 命中 / 首页分区 | `cmd/kite/main.go`（`Launcher.Search`、`frequentCommands`、`TogglePin`、`Run`） |
| 快捷启动 / Chrome 书签 | `cmd/kite/quick_launch.go`（`QuickLaunchEntry`、`config.quickLaunches`、`Launcher.InstalledApps/AddQuickLaunch/PickQuickLaunchProgram/RemoveQuickLaunch`）、`cmd/kite/chrome_bookmarks.go` |
| 启动器前端（单页） | `src/main.ts`、`src/style.css`、`index.html`、`src/i18n.ts` |
| 命令系统 / `>` 结果列表 | `cmd/kite/plugin_commands.go`、`cmd/kite/plugin_command_list.go`、`cmd/kite/launcher_builtins_test.go` |
| 剪贴板历史 / 窗口切换 / 管理员运行 | `cmd/kite/clipboard_history.go`、`window_switch*.go`、`run_as_admin_*.go` |
| 外观（不透明度 / 主题 / 壁纸模糊压暗 / 语言） | `cmd/kite/appearance.go`（GET/POST `/api/appearance`）、`cmd/kite/settings/`（设置页 + i18n） |
| 插件宿主 / 授权 / 热加载 / 桥接 | `cmd/kite/plugin_host.go`、`plugin_bridge.go`、`plugin_consent.go`、`plugin_generic.go` |
| 运行时能力（0.18） | `plugin_http.go`（HTTP/SSE）、`plugin_stream.go`（`/api/stream` 多路复用：ws/ssh/fs.watch/socket）、`plugin_ssh*.go`（SSH/SFTP/转发/跳板机）、`plugin_agent.go`（Agent 会话/工具/压缩）、`plugin_fs.go`、`plugin_oauth.go`、`plugin_secrets.go`、`plugin_socket.go`、`plugin_bridge_runtime.go`、`plugin_runtime.go`；**无 process 能力** |
| 插件存储 / 调度 / 市场 | `plugin_storage.go`、`plugin_schedule*.go`、`plugin_market.go`、`plugin_install.go` |
| MySQL/Redis/Docker/GitLab 后端 | `plugin_mysql*.go`、`plugin_redis*.go`、`plugin_docker*.go`、`plugin_gitlab.go`、`plugin_auth.go` |
| 文件搜索 / 内置 Everything | `plugin_filesearch.go`、`everything_*.go`、`file_settings.go` |
| 自动更新 | `cmd/kite/updater.go`、`mygo.config.ts`（`updates`）、`settings/app.js` 更新卡片 |
| 官网后端 `cmd/site` | `cmd/site/*.go`（MySQL，表结构见 `internal/siteschema/schema.go`） |
| 官网前端 | `site/*.html`、`site/assets/*.{css,js}`（无框架静态页） |
| 插件打包 | `internal/pluginpkg/pluginpkg.go`、`cmd/pluginpack/main.go` |
| 迁移工具 | `cmd/site-migrate/main.go`（SQLite → MySQL） |
| 出厂插件 | `cmd/kite/plugins/{mysql,redis,docker,gitlab,notes,json-editor}/` |
| 独立插件示例（纯静态） | `plugins/ssh-manager/`（SSH Manager，自研 Canvas 终端、SFTP、跳板机、传输队列、8 套主题，零 Go 改动） |
| 测试 / e2e | `cmd/kite/*_test.go`、`cmd/site/server_test.go`、`scripts/e2e-smoke.mjs`、`scripts/e2e-launcher.mjs` |

## 扩展约定

- **启动器导出方法**：在 `Launcher` 上加方法后运行 `bun run generate` 更新 `src/mygo.ts`；前端只通过类型化函数调用。
- **HTTP API**：新增路由在 `startPluginServer()` 注册；`authorizeAPI` 按路径第一段 scope 校验插件权限，宿主专属 scope 要加入禁止插件访问的分支；仅宿主页面使用的接口用现有 `apiToken`（`X-Kite-Token`）。
- **插件命令零 Go 改动**：新插件只要 `permissions` 含 `commands`、`registryCommands` 声明 namespace，并在 `app.js` 实现 `kite.onCommand` / `onCommandAction`。
- **新增内置 `>` 命令**：在 `registerBuiltinCommandsLocked()` 注册 `RegistryCommand`，handler 实现 `Execute`；若要结果列表则实现 `List(ctx, query) (CommandListResult, error)` 与 `Act(ctx, query, itemID, action) (CommandActionResult, error)`。动作 `KeepOpen` / `RefreshList` / `Copy` 语义见 `plugin_command_list.go`。
- **运行时 scope**：`http` / `websocket` / `ssh` / `agent` / `filesystem` / `oauth` / `secrets` / `socket` 在 `plugin_host.go` 的 `authorizeAPI` 校验；`/api/stream` 按 kind 映射 scope；`window.kite` 在 `plugin_bridge.go` 暴露 `http/sse/ws/ssh/agent/secrets/fs/oauth/socket`，未暴露的新对象要同步加在 `window.kite` 与 `runtimeBridgeJS` 返回处。**不要添加 process / 本地子进程能力**。
- **设置页**：`cmd/kite/settings/index.html`（静态结构）与 `app.js`（逻辑，IIFE 无模块）；`i18n.js` 用文本精确匹配做英文翻译——新增中文静态文案时务必把英文加到 `i18n.js` 的 `EN` 表，否则英文界面会退回中文。
- **配置字段**：`AppConfig` 在 `cmd/kite/plugin_store.go`；用 `loadConfig()` / `updateConfig(func(c *AppConfig){...})`，敏感字段走 `secret.go` 加密；API 响应要脱敏不回显密码。
- **出厂插件**：目录自包含（`plugin.json` + 页面 + 资源），清单加 `"minAppVersion"`；改版本号后启动自动升级已装旧版。
- **前端文案**：启动器 `src/i18n.ts` 用中文原文为 key；新增文案包 `t("...")` 并把英文加入 `EN`，静态属性用 `data-i18n` / `data-i18n-ph` / `data-i18n-title`。

## 关键坑位（务必看）

1. **Windows 文件占用**：插件安装临时目录不要在 `plugins/` 内创建（会被 fsnotify watch 占用导致 rename `Access is denied`）；用 `configDir()` 下 `plugin-install-*`；watcher 忽略 `.` 开头目录。
2. **市场来源保护**：`syncBundledPlugins` 跳过 `market` / `upload` 来源；回滚保留 `market` 标记，否则重启被内置版本覆盖。
3. **GitLab / OAuth 不硬编码插件 id**：`gitlabIntegrationPlugins()` 按权限 `auth + gitlab` 扫描；图标 `pluginIcon(p)` 按 scope。
4. **`>file:` 搜索**：Windows 子进程需 `hideChildWindow`（`CREATE_NO_WINDOW` + `HideWindow`），避免抢焦点触发 `OnBlur` 收起启动器；`guardLauncherFocus` 兜底。
5. **命令 140ms 防抖**：`src/main.ts` 用 `cmdListSeq` 丢弃过期响应；回车时 `ensureCmdListReady()` 立即拉取未到点请求。鼠标单击项与 Enter 必须是同一默认动作。
6. **SQLite / MySQL**：官网后端现在是 MySQL（`openSiteDB(dsn)`，DSN 必填，`-mysql-dsn` / `KITE_SITE_MYSQL_DSN`）；`cmd/kite` 插件存储仍用 SQLite（`modernc.org/sqlite`）；迁移工具保留 SQLite 读取。
7. **部署的服务器站点**：官网已用 Docker 跑在 VM `192.0.2.10:8090`，数据卷 `/opt/kite-site/data`；MySQL 容器 `kite-mysql`。VM 凭据在用户本地记忆，不要写进仓库；详见 `kite-release` SKILL。
8. **测试用临时目录切换**：`setupPluginTestEnv(t)` 会重置 configDir / 内存状态；测试完恢复被替换的全局变量（`t.Cleanup`）。
9. **编码**：Windows 上 bash `cat` 中文常显示乱码，读文件用 Read 工具；写 Go 后 `gofmt -w`；`mygo.config.ts` 修改后先 `bun run typecheck`。
10. **构建配置**：`mygo.config.ts` 的 `name` 保持 `kite`（可执行文件名 `kite.exe`，脚本与文档都依赖）；`windows.displayName` 为 `Kite`；`windows.icon` 只接受 `.ico`，默认由 `resources/icon.png` 自动生成，不要写成 png。

## 验证清单（提交前）

```sh
gofmt -l cmd internal
go vet ./...
go test ./...                           # 带 KITE_SITE_TEST_DSN 时覆盖 cmd/site
bun run typecheck && bun run build:web
node --check scripts/e2e-launcher.mjs scripts/perf-baseline.mjs
```

改前端或启动器时另跑 `scripts/e2e-smoke.mjs`；改原生窗口行为跑 `scripts/e2e-launcher.mjs`（Windows）或 `scripts/perf-baseline.mjs`。改官网跑无头 Chrome 走查对应页面。改 `cmd/site` 时 `KITE_SITE_TEST_DSN=... go test ./cmd/site` 必须全绿。

## 文档与技能索引

- `skills/kite-plugin-dev/`：编写 / 打包 / 发布插件（面向用户与 AI，可打包到官网下载）。
- `skills/kite-dev/`（本文件）：主程序开发交接。
- `skills/kite-release/`：构建、签名、自动更新、发布与官网 Docker / MySQL 部署。
- `docs/API.md`、`docs/PLUGIN_DEV.md`、`docs/ROADMAP.md`、`CONTRIBUTING.md`、`site/ai.html`（官网 AI 辅助插件开发）。
