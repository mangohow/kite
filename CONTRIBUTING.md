# 贡献指南（CONTRIBUTING）

感谢参与 Kite！项目是纯 Go（无 cgo）+ MyGo 桌面应用，前端为 Vite + TypeScript，官网为静态页 + 纯 Go 后端（MySQL）。

## 环境要求

- Windows 10/11 x64（运行真实启动器 / 原生 e2e；Linux 可跑单元测试与 `--serve` e2e）
- Go（版本见 `go.mod`）、Bun、Node.js 22+、Chrome / Edge（`--serve` e2e 用）
- MySQL 8（仅 `cmd/site` 集成测试和运行官网后端需要）

## 快速开始

```sh
bun install
go vet ./...
go test ./...
bun run typecheck
bun run build:web
./node_modules/.bin/mygo build
```

需要 MySQL 的官网后端测试：

```sh
KITE_SITE_TEST_DSN='root:<password>@tcp(127.0.0.1:3306)/' go test ./cmd/site -count=1
```

每个测试会创建并删除独立的 `kite_site_test_*` 数据库，请使用有建库权限的测试账号。未配置该环境变量时 `cmd/site` 的集成测试会跳过（CI 的 `test` job 会启动 MySQL service 并设置该变量）。

## 目录速览

| 路径 | 内容 |
|---|---|
| `cmd/kite/` | 桌面主程序：启动器、插件宿主、设置页、出厂插件（`plugins/`） |
| `src/`、`index.html`、`vite.config.ts` | 启动器前端（Vite + TypeScript） |
| `internal/pluginpkg/` | 插件 zip 规范与校验（`pluginpack` 与官网共用） |
| `cmd/pluginpack/` | 插件打包 CLI |
| `cmd/site/` | 官网后端：账号、安装包、插件审核、签名市场、更新文件托管（MySQL） |
| `internal/siteschema/` | 官网 MySQL 表结构 |
| `cmd/site-migrate/` | SQLite → MySQL 数据迁移工具 |
| `site/` | 官网静态前端（首页、插件市场、文档、打包规范、AI 辅助插件开发、账号中心、管理后台） |
| `skills/` | 给后续 AI 的项目技能（插件开发 / 主程序开发 / 发布部署） |
| `scripts/` | e2e 冒烟、原生启动器 e2e、性能基线、官网资源构建与版本同步、发布上传、Windows 签名 |
| `docs/` | API 参考、插件开发指南、路线图、性能基线 |
| `market/` | 插件市场示例 `registry.example.json` 与说明 |

## 开发约定

- 代码格式化：Go 用 `gofmt -w`；提交前 `go vet ./...`、`go test ./...`、`bun run typecheck`。
- 提交信息风格：`feat(scope): ...` / `fix(scope): ...` / `docs(scope): ...`（中文描述可以）。
- 版本号三处同步：`mygo.config.ts`、`cmd/kite/settings.go`、`index.html`；发版前更新 `CHANGELOG.md`。
- 不改 `resources/icon.png` 以外的图标配置；`windows.icon` 只接受 `.ico`。
- 新增设置页静态中文文案时同步 `cmd/kite/settings/i18n.js` 的英文表；新增启动器文案同步 `src/i18n.ts`。
- 新插件开发遵循 `skills/kite-plugin-dev/SKILL.md`；不要为插件在宿主硬编码 id。

## 测试与验证

```sh
go vet ./...
go test ./...
bun run typecheck && bun run build:web
KITE_BIN="E:/go_projects/kite/build/windows-amd64/kite.exe" node scripts/e2e-smoke.mjs
KITE_BIN="E:/go_projects/kite/build/windows-amd64/kite.exe" node scripts/e2e-launcher.mjs   # Windows
KITE_BIN="E:/go_projects/kite/build/windows-amd64/kite.exe" node scripts/perf-baseline.mjs   # 可选基线
```

- 用无头 Chrome + CDP 做界面走查，不要用键鼠模拟干扰桌面（见 `scripts/e2e-smoke.mjs` 的做法）。
- 测试应使用临时 `KITE_DATA_DIR` 与随机端口，结束后清理进程。

## 官网本地运行

```sh
# 准备 MySQL 数据库（空库）并设置账号
go run ./cmd/site -addr 127.0.0.1:8090 -data site-data -site site \
  -mysql-dsn 'kite_site:<pw>@tcp(127.0.0.1:3306)/kite_site?charset=utf8mb4' \
  -public-url http://127.0.0.1:8090 \
  -admin-user admin -admin-password '<至少 8 位>'
```

旧版 `site-data/site.db` 可用 `go run ./cmd/site-migrate -sqlite site-data/site.db -mysql-dsn '...'` 迁移到 MySQL（文件类数据留在原 `-data` 目录）。`-data` 目录包含 `installers/`、`plugins/`、`icons/`、`market-signing.key`、`updates/`，请纳入备份。

## 发布

见 `skills/kite-release/SKILL.md` 与 `.github/workflows/release.yml`：`KITE_BUILD_UPDATES=1 ./node_modules/.bin/mygo build` 生成签名更新，`scripts/publish-updates.sh` 上传官网。

## 行为准则与安全

- 不要提交任何密钥、证书、私钥、数据库密码或 `.env`（`.gitignore` 已忽略 `update-keys/`、`site-data/`）。
- 插件 / 官网输入一律在服务端校验；不要绕过权限 scope 或 CSP。
- 发现安全问题时请不要公开细节，先通过仓库 issue 私下联系维护者。

## 文档与技能

- `AGENTS.md`：AI 协作一页纸
- `docs/API.md`：宿主与官网 API 参考
- `docs/PLUGIN_DEV.md`：插件协议详解
- `site/ai.html`：面向用户的「AI 辅助插件开发」文档（可下载 SKILL 与 pluginpack）
- `skills/kite-dev/`、`skills/kite-plugin-dev/`、`skills/kite-release/`
