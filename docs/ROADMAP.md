# Kite 路线图

> 状态基线：**0.6.0** — 启动器（首页图标网格：最近使用 / 已固定 / 工具）+ 热加载插件系统 + 插件市场 + 宿主多模型管理（插件免 Key 调用）+ MySQL / Redis / Docker 插件；CI 含前端 e2e 冒烟（`--serve` + 无头 Chrome/CDP）。
> 下表按「不补就会挡路」到「锦上添花」排序。

## P0 — 正确性 / 安全 / 可交付

- [x] **敏感信息保护**：配置文件密码 / API Key 用 Windows DPAPI 加密（失败及非 Windows 回退本地 AES-256-GCM + `secret.key` 0600），旧明文启动时自动迁移；连接与模型接口只返回 `hasPassword` / `hasKey`，编辑留空保持不变。待做（P2）：macOS Keychain / Linux libsecret 原生存取。
- [x] **插件权限知情同意**：首次打开或权限清单变化时弹出独立授权窗口逐项说明；允许写入 `approvedPlugins`，拒绝记为 `deny`；未授权 / 被拒绝的插件 token 调用任何 `/api/*` 返回 403；管理页显示「待授权 / 已拒绝」并可重新授权。
- [x] **插件包签名**：市场条目强制 `sha256` + Ed25519 `signature`（对 `id\nversion\nsha256` 签名），用 `trustedKeys`（管理页可配多个公钥）校验，未配置公钥 / 未签名 / 签名或摘要不匹配一律拒绝；附 `cmd/kitesign`（keygen / sign / verify）。
- [x] **真实服务端到端验证**：`e2e_live_test.go`（Redis 改为自包含夹具）+ `kite --serve` + 无头 Chrome 对 MySQL 8.0 / Redis 完成接口与界面走查；`TestLiveMySQLGenerate` 用 mock OpenAI 服务验证真实表结构 → 带鉴权模型请求 → 去 markdown 围栏 → 返回 SQL → 真库执行成功。待做：第三方模型真实 Key 冒烟（可选）、CSV/历史回填的界面自动化断言。
- [x] **出厂插件升级**：启动时按内置 `plugin.json` 版本自动更新已安装的旧版插件（卸载的不装回）。
- [x] **退出与托盘**：托盘图标 + 菜单（打开启动器 / 插件管理 / 快捷键设置 / 退出 Kite）；启动器右上角快捷键提示可点击进入设置窗口（录制 / 手动输入 / 保存生效 / 恢复自动选择）；冲突回退时发静音通知 + 设置页提示；快捷键先注册新组合再注销旧组合，失败不丢原快捷键；启动器新增「设置」命令。
- [x] **出错兜底**：HTTP handler 统一 recover → 500 + 堆栈日志；插件渲染进程崩溃 / 加载失败显示带「重新加载」的兜底页；启动器命令 panic 转错误；页面严格 CSP + `nosniff` + `no-referrer`；插件 / 管理 / 授权 / 设置页 token 改放 URL fragment。

## P1 — 启动器体验（向 uTools 靠拢）

- [x] 应用搜索支持拼音 / 首字母（`wx` → 微信），按使用频率排序（frecency）与「最近使用」。
- [x] 内置能力（部分）：计算器、网页搜索；待做：剪贴板历史、文件搜索、窗口切换。
- [x] **首页图标网格**：空查询显示 最近使用 / 已固定 / 工具与插件 三个分区的圆角大图标网格，鼠标悬停即选中、`↑↓↵` 键盘操作；右键图标固定 / 取消固定（`config.pinned`）；输入关键词后切回列表检索与分组结果。
- [ ] 结果面板：右侧详情/快捷动作（打开所在目录、管理员运行）；首屏展示常用而非固定命令。
- [ ] 快捷键自定义界面；主题（跟随系统 / 浅 / 深）；多语言（`zh-CN` / `en`）。
- [ ] 内存占用与启动速度基线测试（首屏 < 100ms、空闲 CPU 0%）。

## P1 — 插件平台

- [x] **插件数据存储 API**：每插件独立的 KV 存储（`/api/kv/*` → `plugin-data/<id>/kv.json`，按 token 归属隔离）。
- [x] **插件隔离与能力扩展**：每插件独立 `127.0.0.1:<端口>` origin（localStorage / IndexedDB 隔离）；通用 API（`/api/clipboard`、`/api/notification`、`/api/shell/open-external`、`/api/dialog/open`）；`settings[]` schema + 管理页设置弹窗 + password 加密保存；manifest `icon` / `homepage` / `minAppVersion`。
- [x] **插件市场**：`cmd/marketbuild` 生成带签名 `registry.json` + 插件 zip、`.github/workflows/market.yml`（`market-v*` 标签或手动触发）、示例 `market/registry.example.json`；semver 比较与「有更新」提示、单条 / 全部更新、回滚（最多 3 份备份）、来源标签；待做：分类。
- [x] **插件管理页**：禁用 / 启用、安装来源标签、版本回滚、本地开发绑定（指向源码目录、改动热加载）、设置弹窗、更新提示 / 全部更新。
- [x] **热加载**：`fsnotify` 事件驱动（约 350ms 防抖，失败回退轮询）；更新时在插件窗口顶部注入「插件已更新，点击刷新」提示条，不再强制刷新打断输入。
- [x] 插件开发文档 `docs/PLUGIN_DEV.md`；`kite plugin new` 脚手架（生成可运行骨架 + KV / 设置 / 剪贴板示例）；待做：SDK 模板。
- [x] **宿主大模型管理**：设置页「大模型」页签支持配置多个 OpenAI 兼容模型（DeepSeek / OpenAI / 通义千问 / Ollama 预设、默认模型、连通性测试、Key 加密且不回显）；插件通过 `GET /api/llm/models`、`POST /api/llm/chat` 调用模型，拿不到 Key 也不能改配置；旧单模型配置自动迁移。

## P1 — MySQL 插件

- [ ] SQL 编辑器：语法高亮、括号匹配、表/字段补全、格式化（Ctrl+Shift+F）。
- [x] 结果集：列排序 / 筛选 / 单元格复制 / 行号 / CSV 导出；待做：分页、大字段预览、JSON 美化。
- [ ] 多语句 / 事务：一次执行多条、手动 commit/rollback、取消正在执行的查询。
- [x] 表结构：表行「结构」按钮 / 双击查看建表语句与索引；待做：外键页签、表数据条件过滤、按主键编辑行。
- [x] 连接：TLS（跳过/校验证书）与连接池复用；待做：SSH 隧道。
- [ ] AI：解释 SQL / 优化建议 / 修复报错、流式输出、按相关表裁剪 schema；已完成：按宿主多模型列表选择生成 SQL 所用模型（插件不接触 Key）。

## P1 — Redis 插件

- [x] 原始命令台（可写所有类型，支持引号参数）；待做：结构化编辑 hash/list/set/zset 与 TTL 修改。
- [x] 命令控制台；待做：INFO 面板（内存、连接、慢查询）。
- [x] 连接：ACL 用户名、TLS；待做：cluster / sentinel、超时设置。
- [ ] 扫描增强：COUNT 可调、停止扫描、按类型过滤、批量删除、导出。
- [ ] Key 详情支持 stream 分组 / 消费组与超长值的分段加载。

## P1 — Docker 插件

- [x] 连接方式：SSH 隧道（密码 / 本机私钥路径；`direct-streamlocal` 优先，被禁止时回退 `docker system dial-stdio`）与 TCP / TLS 直连；密码加密、接口脱敏、连接复用与断线重连。
- [x] 概览与主机信息：容器 / 镜像 / 数据卷 / 磁盘占用（`/system/df`）、引擎 / 主机 / 资源明细。
- [x] 容器：列表（运行中优先、搜索、状态筛选、端口去重）、启停 / 重启 / 继续 / 强制删除、详情（状态、网络端口、挂载、环境变量、标签）。
- [x] 日志 / 监控 / 命令：日志尾部加载与解复用、2.5s 自动刷新 CPU / 内存 / 网络 / 进程 / 磁盘 I/O、容器内一次性执行命令（shell / 直接 argv 自适应）。
- [x] 运行容器：镜像、名称、命令、端口映射、环境变量、自动启动；镜像列表 / 搜索 / 拉取 / 删除 / 清理悬空镜像；数据卷与网络的列表 / 新建 / 删除。
- [x] 内置插件演进：新增出厂插件自动下发（`.seeded` 记录已播种 id），旧时间戳标记自动迁移；用户卸载过的插件不装回。
- [x] 测试：`docker_test.go`（mock Engine API 覆盖 TCP 全流程）+ `TestLiveDocker`（真实 SSH Docker 全生命周期）+ 无头浏览器界面走查。
- [ ] 深度能力：交互式终端（exec TTY + WebSocket 流）、日志实时跟随（logs follow）、镜像拉取进度流、容器重命名 / 更新资源限制、Compose 项目视图、多主机并发操作。
- [ ] 连接增强：SSH 带口令私钥 / 证书、主机指纹 TOFU、TLS 客户端证书（mTLS）、Windows npipe / 本机 Docker Desktop、Docker Context 导入、集群（Swarm）概览。

## P2 — 工程化

- [x] CI（GitHub Actions）：`go vet`、`go test`、`go build`、`tsc --noEmit`、`vite build`。
- [x] 前端 e2e 冒烟：`scripts/e2e-smoke.mjs`（`--serve` + 无头 Chrome/CDP，Node 22 原生 WebSocket 无三方依赖）覆盖脚手架生成插件 → 管理页渲染 → 授权页点击允许 → 设置写入与插件页回显 → KV 保存与 token 回读 → 两插件 localStorage 隔离 → 设置页渲染；已接入 CI `e2e` job。待做：启动器本体窗口冒烟（需要原生窗口环境）。
- [x] 打包：已开启 NSIS 安装包（`mygo build` 产出 `kite-setup-<ver>-amd64.exe`）、应用版本信息；待做：应用图标、代码签名。
- [ ] 自动更新（mygo updater）与发布流程。
- [x] 单元测试扩充：计算器 / 拼音匹配 / Redis 命令解析 / KV 与权限（`extra_test.go`）。
- [x] 文档：`docs/PLUGIN_DEV.md`、`LICENSE`（MIT）；待做：API 参考、贡献指南。

## 建议的下一步（顺序）

1. Docker 深度能力：日志跟随 / 拉取进度流 / 交互式终端；MySQL 编辑器（高亮 / 补全 / 格式化）、多语句与事务、AI 流式；Redis 全类型编辑与 INFO。
2. 启动器：剪贴板历史、文件搜索、窗口切换、首屏常用项、主题与多语言。
3. 插件生态：市场分类、SDK 模板、启动器本体窗口 e2e 冒烟。
4. 工程化：应用图标 / 代码签名、自动更新（mygo updater）与发布流程。
