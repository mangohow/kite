# Kite

类似 uTools 的桌面启动器，用 Go + [MyGo](https://mygo.run/zh/docs) 编写（纯 Go、无 cgo），带可热加载的插件系统与插件市场。

## 运行

开发（热重载）：

```sh
bun install
bun run generate   # 改了 Go 的导出方法后重新生成 src/mygo.ts
bun run dev
```

打包（生成 `build/windows-amd64/kite.exe` 与 NSIS 安装包 `kite-setup-<version>-amd64.exe`）：

```sh
./node_modules/.bin/mygo build                    # 完整构建（含安装包）
./node_modules/.bin/mygo build -skip-installer    # 只出可执行文件
```

无界面插件服务（调插件页面 / 自动化截图用，不开窗口、不注册热键）：

```sh
kite.exe --serve
# 输出 KITE_DEV plugin mysql http://127.0.0.1:<port>/plugins/mysql/index.html?token=...
```

## 启动器

- 全局快捷键唤起 / 收起：按 `Alt+Shift+Space`、`Ctrl+Alt+Space`、`Alt+Space`、`Ctrl+Shift+Space` 顺序尝试注册，失败自动回退（本机实际生效的是 `Ctrl+Alt+Space`）
- 无边框、置顶、不占任务栏的 Panel，显示在光标所在显示器从上往下 1/3 处
- 失焦自动隐藏（开发调试可设 `KITE_KEEP_OPEN=1` 保持窗口）
- 输入即过滤：内置命令（含「插件管理」）+ 插件命令 + 本机已安装应用，结果按 **最近使用 / 命令 / 插件 / 应用 / 网页** 分组展示，命中文字高亮；应用项显示系统真实图标（`Shell.FileIcon`，按应用缓存 PNG data URL）；回车 / 点击执行
- 搜索增强：应用支持**拼音全拼 / 首字母**（`wx` → 微信、`vsc` → Visual Studio Code）并按**使用频率（frecency）**排序；空查询首屏显示**最近使用**；输入算式直接计算（如 `12*(3+4)`）；兜底提供「在浏览器中搜索」（Bing）
- Go ↔ TypeScript 类型安全 IPC（`mygo generate` 生成 `src/mygo.ts`）
- 单实例锁；关窗变隐藏，退出时才真正关闭

## 插件系统

**插件存放在用户插件目录，独立于主程序；改文件即生效。**

- 插件目录：`%APPDATA%\kite\plugins\<id>\`（即 `os.UserConfigDir()/kite/plugins`）
- 出厂插件（MySQL、Redis）放在仓库 `plugins/` 里，**首次启动**时复制到用户插件目录并写 `.seeded` 标记；此后删掉 = 卸载，不会自动装回。可在「插件管理 → 恢复出厂插件」重新覆盖。
- **出厂插件自动升级**：每次启动会比较 `plugins/<name>/plugin.json` 中的内置版本与用户目录里的已安装版本；内置版本更高时自动用新文件覆盖（已卸载的跳过），不会覆盖同版本下的本地修改。
- **热加载**：`fsnotify` 事件驱动（约 350ms 防抖；监听创建失败时退回 1.5s 轮询），再比对插件目录签名（路径 + 大小 + mtime）确认变化，重扫所有 `plugin.json`：
  - 新装 / 更新的插件立刻出现在启动器搜索里；
  - 已打开的插件窗口自动 `location.reload()` 拿到新页面；
  - 被删掉的插件：窗口自动关闭、命令从启动器消失；
  - 全程不需要重启主程序。
- **启用 / 禁用**：插件管理页可禁用插件（写入 config 的 `disabledPlugins`）；禁用后从启动器隐藏、已打开窗口被关闭，数据保留。
- **插件 KV 存储**：`/api/kv/<key>` 对任意插件 token 默认开放，数据按插件隔离在 `%APPDATA%\kite\plugin-data\<id>\kv.json`；详见 `docs/PLUGIN_DEV.md`。
- **权限隔离**：每个插件有独立的 API token。`plugin.json` 的 `permissions` 声明可访问的 API scope（如 `mysql`、`llm`、`redis`），访问 `/api/<scope>/*` 时校验所属插件是否声明了该 scope，越权返回 403；`/api/plugins/*` 与 `/api/market/*` 只允许宿主页面（插件管理页）的 token 调用。
- 插件页面由本地 HTTP 服务提供：`http://127.0.0.1:<随机端口>/plugins/<id>/index.html?token=<插件 token>`，页面用 `X-Kite-Token` 请求业务 API。
- 运行时新增能力：写一个 `/api/<scope>/...` 的 handler 并在插件 `plugin.json` 的 `permissions` 里声明同样名字即可。

### plugin.json

```json
{
  "id": "mysql",
  "name": "MySQL",
  "version": "0.1.0",
  "description": "管理 MySQL 连接，浏览库表、执行 SQL，支持用自然语言生成 SQL",
  "author": "Kite",
  "permissions": ["mysql", "llm"],
  "commands": [
    { "id": "open", "title": "MySQL", "subtitle": "连接 · 库表 · 执行 SQL · AI 生成 SQL", "keywords": "mysql sql" }
  ]
}
```

## 插件市场

- 管理入口：启动器搜 `plugin` 或 `插件` → 「插件管理」。
- 市场数据就是一份 `registry.json`（把地址填进「插件市场 → registry.json 地址」并保存）：

```json
{
  "plugins": [
    {
      "id": "mysql",
      "name": "MySQL",
      "version": "0.1.0",
      "description": "…",
      "author": "Kite",
      "permissions": ["mysql", "llm"],
      "downloadUrl": "https://example.com/kite-market/mysql-0.1.0.zip",
      "sha256": "<zip 的 sha256（可选，强烈建议）>"
    }
  ]
}
```

- 页面支持：刷新市场、安装（版本不同即视为更新）、卸载、重新扫描、恢复出厂插件、从本地 zip 安装。
- 安装流程：下载 zip（或 multipart 上传）→ 校验 `sha256`（若提供）→ 校验 `plugin.json` 的 `id` 与市场条目一致 → 拒绝 zip-slip 路径 → 解压到 `.install-*` 临时目录 → 原子替换 `plugins/<id>/` → 触发热加载。
- 相关 API（需宿主 token）：`GET/POST /api/market/config`、`GET /api/market/list`、`POST /api/market/install`、`POST /api/market/install-upload`、`GET /api/plugins`、`POST /api/plugins/{reload,uninstall,reset-bundled,open}`。

## 内置插件

### MySQL（`permissions: ["mysql", "llm"]`）

- 连接管理：新建 / 编辑 / 删除 / 测试连接（存到 `%APPDATA%\kite\config.json`）
- 浏览：数据库 → 表 → 列（类型、主键、注释），点击表自动 `SELECT * FROM <db>.<table> LIMIT 100`
- 执行 SQL：`Ctrl+Enter`；支持**执行选中片段**；`SELECT/SHOW/DESC/EXPLAIN/WITH/TABLE/VALUES/CALL` 返回结果表（行号、最多 500 行，超出标记截断、**点击表头排序、筛选框、点击单元格复制、导出 CSV**），其余返回影响行数 / 最后插入 ID
- 表结构：**双击左侧表名**查看建表语句与索引（`SHOW CREATE TABLE` / `SHOW INDEX`），可一键复制
- 连接：TLS 选项（跳过 / 校验证书）；连接池按 connId+db 复用，保存 / 删除连接时自动关闭旧池
- 查询历史：成功执行的语句存入 localStorage（最近 30 条，连续重复不记），可从编辑器工具栏「历史」回填
- 首屏引导：没有连接时显示欢迎页（新建连接 / 配置大模型 + 三项能力说明）
- AI 生成 SQL：右上角「模型设置」填 OpenAI 兼容接口（Base URL / API Key / Model，如 `https://api.deepseek.com/v1` + `deepseek-chat`）；按当前库的表结构拼上下文，只输出 SQL，可再手工修改后执行

### Redis（`permissions: ["redis"]`）

- 连接管理（host / port / password / 默认 DB；支持 ACL 用户名与 TLS）；首屏无连接时显示欢迎引导
- 命令台：执行原始 Redis 命令（支持引号参数，如 `HSET user:1 name Ada`），结果格式化展示并自动刷新 Key 列表
- 数据库列表：`INFO keyspace` 解析每个 db 的 key 数量
- Key 浏览：`SCAN` + pattern、分页「加载更多」/ 刷新、每行显示类型徽标与 TTL
- Key 详情：string / hash / list / set / zset / stream；String 值是 JSON 时自动格式化；支持复制 Key / 复制值、删除 key
- 新建 Key：`POST /api/redis/set` 写入 String（可带 TTL），保存后自动刷新列表

> 本机没有 MySQL / Redis 服务时，连接测试和查询会报错，这属正常；装上服务后即可使用。

## 目录结构

| 路径 | 说明 |
|---|---|
| `main.go` | 启动器窗口、全局热键、IPC 服务（`Launcher`） |
| `plugin_host.go` | 插件目录种子 / 热加载 watcher / 权限校验 / 本地 HTTP / 插件与管理窗口 |
| `plugin_market.go` | 插件管理 API、市场 registry、zip 安装（含 zip-slip 校验） |
| `plugin_mysql.go` / `plugin_redis.go` | MySQL、Redis 插件后端 API |
| `plugin_llm.go` | OpenAI 兼容 `/chat/completions` 调用与通用模型设置 |
| `plugin_store.go` | `%APPDATA%\kite\config.json` 读写（连接、LLM、市场地址） |
| `plugin_market_test.go` | zip 安装、id 校验、zip-slip 的单元测试 |
| `plugin_kv.go` | 插件 KV 存储（`/api/kv/*`，按插件隔离） |
| `extra_test.go` | 计算器、拼音匹配、Redis 命令解析、KV、权限、出厂插件升级的单元测试 |
| `e2e_live_test.go` | 真实 MySQL/Redis 端到端测试（默认跳过，`KITE_LIVE=1 go test -run TestLive -v .` 开启） |
| `devserver.go` | `kite --serve` 无界面插件服务模式（供浏览器调试 / 自动化走查） |
| `plugins/` | 出厂插件源码（第一次启动复制到用户目录） |
| `manager/` | 宿主自带的插件管理页面（内嵌） |
| `docs/PLUGIN_DEV.md` | 插件开发指南（manifest、权限、KV、市场打包） |
| `docs/ROADMAP.md` | 路线图与已完成项 |
| `.github/workflows/ci.yml` | GitHub Actions CI（vet / test / typecheck / build） |
| `index.html` / `src/` / `src/mygo.ts` | 启动器前端（`mygo.ts` 为生成文件） |

## 真实服务端到端测试

`e2e_live_test.go` 会在真实 MySQL 8 / Redis 上走完接口：连接测试、库表/列、聚合与 JOIN 查询、DDL + 索引、DML、错误 SQL；Redis 的 DB 概览、SCAN、string/hash/list/set/zset/stream 详情、命令台、新建与删除。

```sh
KITE_LIVE=1 KITE_MYSQL_HOST=192.0.2.10 KITE_MYSQL_PASS=*** \
KITE_REDIS_HOST=192.0.2.10 KITE_REDIS_PASS=*** \
go test -run TestLive -v .
```

不设 `KITE_LIVE=1` 时这两条测试自动跳过，CI 不依赖外部服务。

## 环境提示

- 需要 Go 1.27+、Bun；Windows 需要 WebView2 Runtime（`mygo doctor` 可检查）
- 在受限 / 沙箱终端里跑，WebView2 加载页面可能报 `COREWEBVIEW2_WEB_ERROR_STATUS 9`（ConnectionAborted）。
  此时给进程加 `--no-sandbox` 即可，普通桌面终端一般不用：

```sh
WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS="--no-sandbox" bun run dev
```
