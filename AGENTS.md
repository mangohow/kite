# AGENTS.md — 给后续 AI / 贡献者的一页纸

Kite 是纯 Go（无 cgo）+ MyGo 的 Windows 桌面启动器与插件平台，仓库 `E:/go_projects/kite`。
当前版本 **0.17.0**；官网后端 `cmd/site`（`site/` 前端，MySQL 存储）可通过 Docker 部署在虚拟机（参考 `skills/kite-release/SKILL.md`）。

## 必读顺序

1. 本文件（命令与红线）
2. `skills/kite-dev/SKILL.md`（代码地图、约定、关键坑位）
3. `docs/API.md`（宿主 / 官网 API）
4. 按任务：`skills/kite-plugin-dev/SKILL.md`（写/打包/发布插件）、`skills/kite-release/SKILL.md`（构建/签名/更新/官网部署）
5. `docs/ROADMAP.md`、`docs/PLUGIN_DEV.md`

## 常用命令

```sh
git status --short && git log --oneline -5
go vet ./...
go test ./...                                   # 官网后端集成测试需 KITE_SITE_TEST_DSN 指向 MySQL（见下）
bun run typecheck && bun run build:web
bun run generate                                # 改了 Launcher 导出方法时
./node_modules/.bin/mygo build                  # build/windows-amd64/kite.exe + kite-setup-<ver>-amd64.exe
KITE_BIN="E:/go_projects/kite/build/windows-amd64/kite.exe" node scripts/e2e-smoke.mjs
KITE_BIN="E:/go_projects/kite/build/windows-amd64/kite.exe" node scripts/e2e-launcher.mjs   # Windows 原生窗口
KITE_BIN="E:/go_projects/kite/build/windows-amd64/kite.exe" node scripts/perf-baseline.mjs   # 性能基线
node scripts/build-site-assets.mjs              # 官网下载：pluginpack.exe + kite-plugin-dev-skill.zip
node scripts/sync-site-release.mjs              # 同步安装包/版本/SHA 到 site/ 并生成下载资源
KITE_SITE_TEST_DSN='root:<pw>@tcp(<host>:3306)/' go test ./cmd/site -count=1
```

- 生产运行：`WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS=--no-sandbox ./build/windows-amd64/kite.exe`
- 隔离数据目录：`KITE_DATA_DIR=<dir>`；禁用内置 Everything：`KITE_EVERYTHING_BUNDLED=0`；禁用剪贴板历史：`KITE_DISABLE_CLIPBOARD_HISTORY=1`。
- Git Bash 中调用 `ssh` 传 `/tmp/...` 远程路径需 `MSYS_NO_PATHCONV=1`；该环境 `ssh` 不支持非交互密码，历史做法是用 `golang.org/x/crypto/ssh` 写临时 `-cmd/-put` Go 助手（用完删除，不提交）。
- Windows 上 bash `cat` 中文可能显示乱码，读文件优先用 Read 工具；修改 Go 后 `gofmt -w`。

## 红线与约束

- **插件零 Go 改动**：新插件只靠 `plugin.json` + 页面 + `window.utools` / `/api/*` 通用能力；不要为单个插件在宿主硬编码插件 id 或设置逻辑。
- **不改可执行名**：`mygo.config.ts` 的 `name` 保持 `kite`（产出 `kite.exe`）；Windows 展示名用 `windows.displayName: "Kite"`；`windows.icon` 只能接受 `.ico`，默认由 `resources/icon.png` 自动生成，不要配置为非 ico。
- **三处版本号同步**：`mygo.config.ts`、`cmd/kite/settings.go`（`appVersion`）、`index.html`（品牌栏）；官网版本由 `scripts/sync-site-release.mjs` 同步。
- **更新私钥不入库**：`update-keys/` 已 gitignore；CI 使用 `MYGO_UPDATER_PRIVATE_KEY`。普通 `mygo build` 不启用更新（无私钥也能构建）；发布构建用 `KITE_BUILD_UPDATES=1`。
- **MySQL**：`cmd/site` 现在只使用 MySQL（`-mysql-dsn` / `KITE_SITE_MYSQL_DSN`）；表结构唯一来源 `internal/siteschema/schema.go`；`cmd/site-migrate` 用于 SQLite → MySQL 一次性迁移。测试必须带 `KITE_SITE_TEST_DSN` 实际跑 MySQL。
- **站点部署**：VM 上容器 `kite-site`（`-p 8090:8080`，数据卷 `/opt/kite-site/data`，`-public-url` 必须与对外地址一致）；镜像内二进制需在 VM 上 `chmod 755` 后重打 tar 再 `docker import`。
- **秘密**：不要把 VM 密码、数据库密码、更新私钥、管理员密码写入仓库或 SKILL；使用环境变量 / 本地工作记忆 / CI Secrets。
- **安全**：官网写请求需 `X-Kite-Site: 1`；插件接口按 scope 鉴权（`update` / `appearance` / `plugins` / `market` 仅宿主）；插件页面严格 CSP（脚本本地文件、无内联脚本、无 CDN）。
- 测试结束清理临时进程（kite / chrome / node）避免后台任务通知噪声；不要对真实用户的桌面做键鼠模拟（用无头 Chrome / CDP）。

## 当前基线与待办

- 已完成：0.17.0 启动器体验（管理员运行、首页常用 frecency、剪贴板历史 `>clip:`、窗口切换 `>win:`、主题/壁纸模糊压暗、zh-CN/en 界面语言、性能基线）、工程化（自动更新、签名脚本、发布流程、原生启动器 e2e、文档）、官网 MySQL 迁移 + AI 辅助插件开发页、3 份项目 SKILL。
- 待办：`docs/ROADMAP.md` 的 P2 项（自动更新后续/更多 OAuth 插件、Docker Compose / 多主机视图、MySQL 外键/ER 图/大表导出、Everything 排除目录、macOS Keychain 等）；以及官网后续（域名 HTTPS、邮箱验证/找回密码、限流、2FA、插件详情页与截图上传）。
