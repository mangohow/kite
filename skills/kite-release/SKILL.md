---
name: kite-release
description: 构建、签名、发布并部署 Kite（桌面启动器、官网后端 cmd/site 与静态官网 site/）时使用：MyGo 打包与自动更新签名、官网 Docker 镜像构建、VM 部署与 MySQL 迁移、验收检查。适用于发版、更新官网、部署官网到虚拟机、排查自动更新或发布流程。
agent_created: true
---

# Kite 发布与官网部署

## 1. 桌面端构建

```sh
bun install
bun run typecheck && bun run build:web
./node_modules/.bin/mygo build                 # 普通本地构建（不启用更新，无需私钥）
KITE_BUILD_UPDATES=1 ./node_modules/.bin/mygo build   # 发布构建：读取 update-keys/mygo-update.key 签名更新
```

产物在 `build/windows-amd64/`：`kite.exe`、`kite-setup-<ver>-amd64.exe`、`kite-<ver>-windows-amd64.tar.gz`、`update-windows-amd64.json`、`install.ps1`；`build/SHA256SUMS`。

- 版本号出处：`mygo.config.ts`（version）、`cmd/kite/settings.go`（appVersion）、`index.html`（品牌栏 `KITE <em>x.y.z</em>`）。三处保持一致；`CHANGELOG.md` 增加对应 `## <version>` 小节。当前版本 **0.18.0**。
- `update-keys/mygo-update.key` 是发布私钥（已 gitignore，本地已生成）；公钥内置在 `mygo.config.ts`。丢失私钥无法再发布可更新版本——先备份。CI 用 Secret `MYGO_UPDATER_PRIVATE_KEY`。
- 自动更新机制：`mygo.Updater` 校验 Ed25519 签名；Kite 设置页「软件更新」调 `/api/update/check`、`/api/update/install`；若 `config.json` 配置 `updateFeed`（如 `http://192.0.2.10:8090/api/updates`），`cmd/kite/updater.go` 的 `updateFeedSource` 从官网读取 `update-windows-amd64.json` 与归档，忽略清单里原来的占位 URL 域名（按文件名从当前 feed 取）；未配置时用构建内置源（`KITE_UPDATE_URL`，默认占位）。
- 发布更新文件到官网：`scripts/publish-updates.sh`（需 `SITE_URL`、`ADMIN_USER`、`ADMIN_PASSWORD`）→ 调 `/api/admin/updates` 上传更新文件，再上传安装包到 `/api/admin/installers` 并设当前版本。发布构建建议 `KITE_BUILD_UPDATES=1 KITE_UPDATE_URL=$SITE/api/updates ./node_modules/.bin/mygo build`，再 `node scripts/sync-site-release.mjs` 同步 `site/download` 与页面版本 / 大小 / SHA-256。

### Windows 代码签名（可选）

- 方式 A：`KITE_WIN_CERTIFICATE=path\to\cert.pfx` + `MYGO_WINDOWS_CERTIFICATE_PASSWORD`，`mygo build` 内置签名（`mygo.config.ts` 会读取环境变量）。
- 方式 B：自定义 `KITE_WIN_SIGN_CMD`（如 `scripts\sign-windows.cmd %1`）；`scripts/sign-windows.ps1` 自动查找 Windows Kits `signtool.exe`，支持 `.pfx` 或证书指纹 `KITE_WIN_CERT_THUMBPRINT` 与时间戳 `KITE_SIGN_TIMESTAMP_URL`。
- 没有证书时构建不签名；不要伪造签名。

### GitHub 发布流程

- `.github/workflows/ci.yml`：test（含 MySQL service，`KITE_SITE_TEST_DSN`）、e2e（`--serve`）、e2e-launcher（windows-latest 原生窗口）。
- `.github/workflows/release.yml`：推 `v*` 标签或手动触发 → 写更新私钥 → 构建（`KITE_BUILD_UPDATES=1`，`KITE_UPDATE_URL` 取仓库变量）→ 上传 GitHub Release；若配置仓库变量 `KITE_SITE_URL` 与 Secret `KITE_SITE_ADMIN_PASSWORD`，再上传到官网。

## 2. 官网后端（`cmd/site`，MySQL）

- 存储：MySQL（`KITE_SITE_MYSQL_DSN` / `-mysql-dsn`），启动自动 `CREATE TABLE IF NOT EXISTS`（`internal/siteschema/schema.go`）；文件（安装包、插件 zip、图标、签名私钥、updates/）仍在 `-data` 目录。
- 从旧 SQLite 迁移数据：

  ```sh
  go run ./cmd/site-migrate -sqlite site-data/site.db -mysql-dsn 'user:pass@tcp(host:3306)/kite_site?charset=utf8mb4'
  ```

  迁移 users / installers / plugins / plugin_versions / audit_logs（不迁 sessions，用户重新登录）；目标库必须为空。`site-data/` 原目录的 `installers/ plugins/ icons/ market-signing.key` 继续作为 `-data` 挂载，无需搬动。
- 首次在 MySQL 建库建账号（VM 的 MySQL 容器 `kite-mysql`，root 密码在用户本地记忆）：

  ```sql
  CREATE DATABASE kite_site CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
  CREATE USER 'kite_site'@'%' IDENTIFIED BY '<app-password>';
  GRANT ALL PRIVILEGES ON kite_site.* TO 'kite_site'@'%';
  FLUSH PRIVILEGES;
  ```

- 服务参数：`-addr`、`-data`、`-site`、`-public-url`、`-mysql-dsn`、`-admin-user` / `-admin-password`（已存在不覆盖密码）。健康检查 `GET /api/health` 返回 `storage:"mysql"`。
- 测试：`KITE_SITE_TEST_DSN='root:<pw>@tcp(<host>:3306)/' go test ./cmd/site -count=1`（每个测试创建并删除独立库 `kite_site_test_*`）。

## 3. 官网 Docker 部署（虚拟机）

参考环境：CentOS 7 VM（`KITE_VM_HOST`，如 192.0.2.10，root 登录凭据见本地记忆/用户；不要写进仓库），Docker 26，端口 8090 映射到容器 8080，数据位于 `/opt/kite-site/data`。VM 上已有 `kite-mysql`（3306）与 `kite-redis`（6379）容器。

构建静态 Linux 二进制 + 打包镜像（Linux amd64，纯静态）：

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o build/site/kite-site ./cmd/site
# 把 app/kite-site（必须 chmod 755！Windows 打出的 tar 不带可执行位）与 app/site 打成 image-app.tar.gz
# 上传到 VM 后：
#   tar -xzf ... -C /tmp/kite-img && chmod 755 /tmp/kite-img/app/kite-site && tar -czf /tmp/kite-image-fixed.tar.gz -C /tmp/kite-img app
#   docker rm -f kite-site; docker rmi kite-site:<tag>
#   docker import --change 'WORKDIR /app' --change 'EXPOSE 8080' /tmp/kite-image-fixed.tar.gz kite-site:<tag>
```

容器启动（MySQL DSN 通过环境变量注入，不要把密码写进镜像）：

```sh
docker run -d --name kite-site --restart=always \
  -p 8090:8080 \
  -v /opt/kite-site/data:/app/data \
  -e KITE_SITE_MYSQL_DSN='kite_site:<pw>@tcp(192.0.2.10:3306)/kite_site?charset=utf8mb4&collation=utf8mb4_unicode_ci' \
  kite-site:<tag> \
  /app/kite-site -addr 0.0.0.0:8080 -data /app/data -site /app/site \
  -public-url http://192.0.2.10:8090
```

- `-public-url` 必须是对外可访问地址，否则 registry 的绝对下载地址错误。曾出现脚本笔误写成 `.129`：部署后务必 `curl $SITE/api/market/public-key` 核对 `registryUrl`。
- SSH 自动化：Windows Git Bash 的 `ssh` 不能非交互传密码；可用 Go `golang.org/x/crypto/ssh` 写临时 `-cmd / -put` 助手（用完删除）。Git Bash 调用时加 `MSYS_NO_PATHCONV=1`，避免 `/tmp/...` 被转成 Windows 路径。
- 二进制必须是 `chmod 755`；容器用 scratch 根文件系统（无 shell），日志看 `docker logs kite-site`。
- 升级官网：重新构建 `kite-site` 二进制与 `site/` → 上传/重建镜像（tag 递增）→ 删除旧容器并用上面命令重启（数据卷保留）→ 验证。

### MySQL 迁移部署步骤（本次升级）

1. 在 VM MySQL 创建 `kite_site` 库与账号（见上）。
2. 本地把 `site-data/` 上传到 `/opt/kite-site/data`（保留 `installers/ plugins/ icons/ market-signing.key`）；`site.db` 也放同目录供迁移。
3. 在 VM 运行迁移工具（需 Linux 版 `site-migrate` 或临时复制 sqlite 到本地跑）：`site-migrate -sqlite /opt/kite-site/data/site.db -mysql-dsn '...'`。
4. 用新镜像启动容器（带 `KITE_SITE_MYSQL_DSN`）；旧 `site.db` 可留作备份。
5. 验证登录、市场列表、安装包下载、registry 公钥不变（`market-signing.key` 未变则公钥不变）。

## 4. 官网前端资源（`site/`）

- 纯静态：`index.html`、`market.html`、`docs.html`、`dev.html`、`account.html`、`admin.html`（`packaging.html`、`ai.html` 为锚点重定向页），共享 `assets/site.css`、`assets/site.js`、`assets/market.js` 等；导航为 首页 / 插件应用市场 / 使用文档 / 开发者文档，登录注册固定在页面最右侧。
- 下载资源在 `site/download/`：安装包 `kite-setup-<ver>-amd64.exe`、`pluginpack-windows-amd64.exe`、`kite-plugin-dev-skill.zip`（由 `scripts/build-site-assets.mjs` 生成）、`ssh-manager-0.1.0.zip`（独立示例插件，来自 `go run ./cmd/pluginpack -dir ./plugins/ssh-manager -out ./dist` 后复制）。
- 仅更新站点静态内容（不改后端）时：打包 `site/`（排除 download 中未变部分或整体）上传 VM，`docker cp ... kite-site:/app/site/` 后 `docker commit kite-site kite-site:<ver>`；随后 `curl` 验证首页版本、市场卡片、文档锚点与技能 zip SHA-256。
- 修改前端后检查：链接 / 锚点 / 截图存在（可用 node 脚本扫描）、无头 Chrome 在 1440 与 390 宽度走查无横向溢出、页面无 JS 异常。

## 5. 验收清单

```sh
curl -s $SITE/api/health                       # storage: mysql
curl -s $SITE/api/installers                   # 安装包 + 当前版本
curl -s $SITE/api/market/plugins               # 已审核插件
curl -s $SITE/api/market/public-key            # registryUrl 指向正确域名/IP
curl -s -I $SITE/api/updates/update-windows-amd64.json   # 自动更新清单 200
curl -s $SITE/api/updates/update-windows-amd64.json | head -c 300
docker ps --filter name=kite-site               # Up + 0.0.0.0:8090->8080/tcp
```

另用无头 Chrome 走查首页 / 市场 / 账号中心 / 管理后台 / 打包规范 / AI 辅助插件开发页；用现有管理员/作者账号登录验证 MySQL 数据完整；用真实 Kite `--serve` 读取官方 registry 验签并安装插件（见历史记录 / `scripts` 中做法）。

## 6. 常见故障

- 容器启动 `permission denied`：镜像内 `/app/kite-site` 没执行位 → VM 上解包 `chmod 755` 重打 tar 后 `docker import`。
- `rename Access is denied`（插件市场安装带 vendor 的插件）：见 `kite-dev` 关键坑位 1。
- `update` 检查返回 enabled=false：当前二进制是普通构建，没有内置更新公钥；需 `KITE_BUILD_UPDATES=1` 构建。
- 更新安装失败：确认 `updateFeed` 指向官网 `/api/updates`、清单与归档同名文件已上传、归档是签名时的版本、签名私钥与内置公钥匹配。
- 网页下载 exe 404：预览面板的静态服务会屏蔽 `.exe`；直接访问 `site/index.html` 或部署到 Nginx/Docker 时正常。
