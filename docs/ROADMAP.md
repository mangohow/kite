# Kite 路线图

> 状态基线：**0.18.0 + 官网服务 v1.0.0（MySQL 存储）** — 运行时能力扩展（HTTP/SSE、WebSocket、SSH/SFTP/端口转发/跳板机、Agent 多轮会话/工具调用/上下文压缩、filesystem / oauth / secrets / socket；不提供本地子进程）+ 设置页 Agent 全局配置 + 启动器快捷启动与 Chrome 书签搜索 + 零 Go 改动的生产级 SSH Manager 插件；以下为 0.17.0 基线：启动器体验（管理员运行、首页 frecency 常用、剪贴板历史 `>clip:`、窗口切换 `>win:`、主题 / 壁纸模糊压暗、zh-CN/en 多语言、性能基线）+ 工程化（MyGo 签名自动更新、Windows 签名脚本、GitHub Release 工作流、原生启动器 e2e、API 参考 / 贡献指南 / AGENTS.md）+ 官网（MySQL 存储与迁移工具、更新文件托管、AI 辅助插件开发文档与可下载 SKILL / pluginpack）+ 三份项目 SKILL；以下为 0.16.2 基线：**官网后端 `cmd/site`**（账号注册登录 / 管理员与普通用户、安装包上传下载与当前版本、插件上传 → 管理员审核 → Ed25519 签名发布、语义化版本管理 / 撤回 / 恢复、官方签名 `registry.json` 与公钥、操作审计；新增账号中心 / 管理后台 / 打包规范页面，首页与市场页接入后端）+ **插件市场独立发布**（除内置文件搜索外的六款出厂插件均可作为独立 zip 上架市场并按需安装 / 更新 / 回滚，无需修改 Go 代码；修复带 `vendor/` 目录的插件在 Windows 上市场安装 `rename Access is denied`；市场 / 上传来源不再被内置同步覆盖、回滚保留市场来源；GitLab OAuth 服务与启动器图标不再绑定插件 id；六款清单补充 `minAppVersion: "0.16.0"`）+ 0.16.1 **官网**（`site/`：首页特性与安装包下载 + 插件应用市场 / 使用文档 / 开发者文档，纯静态零依赖）+ **备忘录 0.2.0 行号边栏**（逻辑行号与自动换行逐行对齐、当前行高亮）+ 0.16.0 纯插件出厂插件**备忘录与 JSON 编辑器** + 启动器（首页图标网格 + `>` 命令补全 + **命令结果列表**（图标 / 标题 / 小字 / 右侧按钮，鼠标单击与 Enter 同一事件、按钮回调插件动作，内置 file 打开·运行·在文件夹中打开·复制路径 / dir 打开文件夹）+ 不透明度/壁纸）+ 五页签设置页（快捷键 / 外观 / 文件搜索 / 后台任务 / 大模型）+ 热加载插件系统 + 插件市场 + 宿主多模型管理 + **插件宿主核心子系统**（每插件独立 SQLite 存储、Preload `window.kite` 桥接、后台定时任务与隐藏页执行、`>` 命令 / FileIndex）+ **GitLab 出厂插件**（OAuth 授权、项目搜索、`glb` 列表命令）+ **内置绿色版 Everything + ES**（免安装文件搜索）+ MySQL 全面升级 + Docker（实时日志/事件、容器文件、镜像工作流、扩展运行参数、批量清理、连接安全）+ Redis 深度能力（0.4.0）；CI 含前端 e2e 冒烟（`--serve` + 无头 Chrome/CDP）。
> 下表按「不补就会挡路」到「锦上添花」排序。

## P0 — 正确性 / 安全 / 可交付

- [x] **敏感信息保护**：配置文件密码 / API Key 用 Windows DPAPI 加密（失败及非 Windows 回退本地 AES-256-GCM + `secret.key` 0600），旧明文启动时自动迁移；连接与模型接口只返回 `hasPassword` / `hasKey`，编辑留空保持不变。待做（P2）：macOS Keychain / Linux libsecret 原生存取。
- [x] **插件权限知情同意**：首次打开或权限清单变化时弹出独立授权窗口逐项说明；允许写入 `approvedPlugins`，拒绝记为 `deny`；未授权 / 被拒绝的插件 token 调用任何 `/api/*` 返回 403；管理页显示「待授权 / 已拒绝」并可重新授权。
- [x] **插件包签名**：市场条目强制 `sha256` + Ed25519 `signature`（对 `id\nversion\nsha256` 签名），用 `trustedKeys`（管理页可配多个公钥）校验，未配置公钥 / 未签名 / 签名或摘要不匹配一律拒绝；附 `cmd/kitesign`（keygen / sign / verify）。
- [x] **真实服务端到端验证**：`e2e_live_test.go`（Redis 改为自包含夹具）+ `kite --serve` + 无头 Chrome 对 MySQL 8.0 / Redis 完成接口与界面走查；`TestLiveMySQLGenerate` 用 mock OpenAI 服务验证真实表结构 → 带鉴权模型请求 → 去 markdown 围栏 → 返回 SQL → 真库执行成功。第三方模型真实 Key 冒烟已用 DeepSeek 验证（生成 / 解释 / 优化 / 修复，流式），MySQL 界面交互（含 CSV 导入 / 历史 / 行编辑）已用无头 Chrome 自动化走查。
- [x] **出厂插件升级**：启动时按内置 `plugin.json` 版本自动更新已安装的旧版插件（卸载的不装回）。
- [x] **退出与托盘**：托盘图标 + 菜单（打开启动器 / 插件管理 / 快捷键设置 / 退出 Kite）；启动器右上角快捷键提示可点击进入设置窗口（录制 / 手动输入 / 保存生效 / 恢复自动选择）；冲突回退时发静音通知 + 设置页提示；快捷键先注册新组合再注销旧组合，失败不丢原快捷键；启动器新增「设置」命令。
- [x] **出错兜底**：HTTP handler 统一 recover → 500 + 堆栈日志；插件渲染进程崩溃 / 加载失败显示带「重新加载」的兜底页；启动器命令 panic 转错误；页面严格 CSP + `nosniff` + `no-referrer`；插件 / 管理 / 授权 / 设置页 token 改放 URL fragment。

## P1 — 启动器体验

- [x] 应用搜索支持拼音 / 首字母（`wx` → 微信），按使用频率排序（frecency）与「最近使用」。
- [x] 内置能力：计算器、网页搜索、文件搜索（`>file:` / `>dir:` + 内置绿色版 Everything，0.12.0）；剪贴板历史（`>clip:`）与窗口切换（`>win:`）0.17.0 完成。
- [x] **首页图标网格**：空查询显示 最近使用 / 已固定 / 工具与插件 三个分区的圆角大图标网格，鼠标悬停即选中、`↑↓↵` 键盘操作；右键图标固定 / 取消固定（`config.pinned`）；输入关键词后切回列表检索与分组结果。
- [x] **命令结果列表（0.15.0）**：输入 `>` 进入命令模式 → `>ns:query` / `ns query` 后 140ms 防抖调用 `Launcher.ListCommand`；下拉逐项渲染图标 / 标题 / 小字 / 右侧按钮，鼠标单击项与 Enter 同一事件触发默认动作、按钮触发各自动作（`Launcher.RunCommandAction`）；内置 `file`（打开 / 运行、在文件夹中打开、复制路径）与 `dir`（打开、在文件夹中打开、复制路径）；插件 `onCommand` 返回 items、`onCommandAction` 处理动作（`copy` 由宿主写剪贴板，`keepOpen` 保留启动器）；旧协议文本结果降级显示；GitLab `glb` 升级为项目列表 + 打开 / 复制地址。
- [x] 结果面板后续（0.17.0）：`>file:` 可执行文件新增「以管理员身份运行」（`runas`，UAC）；首页首屏改为按 frecency 展示「常用」而非固定命令。
- [x] **快捷键自定义界面**：设置页录制 / 手动输入 / 保存生效 / 恢复自动选择。
- [x] **启动器外观**：窗口不透明度（30%–100%，原生 `SetOpacity`）与壁纸（6 款预设渐变 + 自定义图片上传压缩保存；有壁纸自动切换玻璃拟态浅色主题）；设置页改为左侧「快捷键 / 外观 / 大模型」精简三栏与实时预览。
- [x] 主题细化（0.17.0）：跟随系统 / 浅 / 深、壁纸模糊度（0–24px）与压暗（0–80%）；多语言 `zh-CN` / `en`（启动器 + 设置页）。
- [x] 性能基线（0.17.0）：`scripts/perf-baseline.mjs` + `docs/PERF.md` / `docs/PERF_BASELINE.json`（冷启动 923ms、空闲内存 404.9MB、空闲 CPU 1.79%；后续优化目标见文档）。

## P1 — 官网后端与插件发布体系（官网服务 v1.0.0）

- [x] **后端服务 `cmd/site`**：纯 Go（标准库 + modernc SQLite + bcrypt），同时托管 `site/` 与 `/api/*`；SQLite 表 `users / sessions / installers / plugins / plugin_versions / audit_logs`；启动自动生成并持久化 Ed25519 市场签名私钥（`market-signing.key`，0600），支持 `-admin-user/-admin-password` 引导管理员（不覆盖已有密码）。
- [x] **账号与角色**：注册 / 登录（用户名或邮箱）/ 退出 / 资料修改 / 改密（吊销其它会话）；bcrypt 密码哈希；会话令牌只存 Cookie（HttpOnly + SameSite=Lax，数据库只存 SHA-256）；用户分普通用户 / 管理员；管理员可改角色、停用 / 启用（立即吊销会话）、重置密码，并保护自己与最后一个可用管理员；非 GET API 强制 `X-Kite-Site: 1` 请求头防 CSRF；静态页面带严格 CSP。
- [x] **安装包管理**：管理员上传（.exe / .msi / .zip，≤ 600 MB，版本号唯一，流式落盘 + SHA-256）；首个自动设为当前版本，支持切换当前、删除（自动回落到剩余最新版本）；公开列表与 `/api/installers/latest/download`、`/api/installers/{id}/download`（支持 Range/HEAD、下载计数、附件文件名）；首页 Hero 与下载区自动同步当前版本号 / 文件名 / 大小 / SHA-256 / 下载链接。
- [x] **插件提交与审核**：用户上传 zip（FormData，≤ 60 MB）→ 校验并落盘 → `pending`；同一插件 id 首次上传归上传者所有，版本号唯一；管理员审核队列可查看简介、权限、`plugin.json` 完整清单、更新说明并下载 zip 审查 → 通过（生成 Ed25519 签名并公开）/ 拒绝（必填原因，作者在账号中心可见）；已发布版本可撤回（`yanked`）与恢复；作者可删除待审 / 被拒绝版本（删除后插件元数据回退到剩余最新版本）；公开版本 = 已通过版本中语义化版本最高者。
- [x] **插件打包规范与工具**：新增 `internal/pluginpkg`（`ParseManifest`、`InspectZip`、`WriteZip`、`CompareVersions`）与 `cmd/pluginpack`（`-dir <插件目录> -out <输出目录> [-json]`，生成 `<id>-<version>.zip` 并输出大小 / SHA-256 / 包内文件）；规则：根目录必须有 plugin.json 与 index.html、禁止外层包裹 / 路径穿越 / 反斜杠 / 符号链接 / 加密条目 / 隐藏文件与 .install.json、plugin.json≤1MB / 图标≤128KB / 单文件≤64MB / 解压总量≤200MB / 文件≤5000 / zip≤60MB、校验 icon 存在与位图文件头；官网后端上传与插件本地打包共用同一套规则。
- [x] **官方插件市场**：`/api/market/registry.json` 输出与 Kite 客户端兼容的签名 registry（`sha256` / Ed25519 `signature` / `minAppVersion` / 绝对 `downloadUrl`），`/api/market/public-key` 返回公钥与地址；公开市场列表 / 详情 / 图标（仅位图，独立 CSP）/ 最新与指定已通过版本下载（累计下载量）；待审 / 被拒 / 撤回版本在所有公开接口不可见。
- [x] **前端页面**：`account.html`（登录注册、资料 / 改密、拖拽或点选上传 zip、我的插件版本表 / 状态 / 拒绝原因 / 下载 / 删除）、`admin.html`（统计、审核队列、插件与版本撤回恢复、安装包管理、用户管理、市场配置与公钥 / 审计日志）、`packaging.html`（包结构 / 清单字段 / 规则限制 / 打包命令 / 版本管理 / 审核流程 / 签名与 registry / Kite 接入 / 安全边界）；`market.html` 新增社区已发布插件区与统一筛选搜索；全站顶栏账号区、导航与页脚接入新页面。
- [x] **验证**：`internal/pluginpkg` 单测（清单校验、打包 / 检视往返、隐藏与危险条目拒绝、语义化版本比较）；`cmd/site/server_test.go` 覆盖注册登录 / 角色 / CSRF / 改密会话、安装包上传切换删除与下载、插件上传校验（zip-slip、缺 index、重复版本、他人占用 id）、审核拒绝原因撤回恢复、签名可验证、统计与审计、删除版本元数据回滚、重启密钥稳定；无头 Chrome 对真实服务走查首页动态安装包、打包规范页、市场社区卡片与筛选、账号中心（登录 / 改资料 / 选择文件上传 1.0.1 / 拒绝原因 / 删除 / 注册）、管理后台（权限守卫、拒绝 1.0.1、通过 1.0.0、撤回恢复、安装包 / 用户 / 审计）、市场出现 Hello Kite 与图标；真实 Kite `--serve` 客户端读取官方 `registry.json`、验签并安装 `hello-kite` 成功。
- [ ] 官网后端后续：邮箱验证与自助找回密码、登录 / 上传限流、插件详情页与评论、截图上传、对象存储 / CDN 与自动 HTTPS 部署、订阅通知审核结果、2FA。

## P1 — 插件市场独立发布（0.16.2）

- [x] **审计**：六款出厂插件均为目录自包含的静态包（`plugin.json` + 页面 / 资源，无 Go 文件）。备忘录 / JSON 编辑器只使用通用能力（storage、clipboard、commands、open-self）；MySQL / Redis / Docker / GitLab 依赖宿主以权限 scope 提供的协议客户端，但接口按 scope 通用鉴权、原先仅 GitLab 后端硬编码了插件 id `gitlab` 及其设置查找，启动器图标映射也按 id 硬编码。
- [x] **市场安装修复（Windows）**：`installZipBytes` 的临时解压目录从 `pluginsDir/.install-*` 移到 `filepath.Clean(configDir())` 下的 `plugin-install-*`（`os.MkdirTemp` 后再 `filepath.Clean(tmp)`，修复 `KITE_DATA_DIR` 混用 `/` 与 `\` 时前缀校验误报 `压缩包内路径不合法`），替换目录改用 `moveDirWithRetry`；回滚暂存目录（`plugin-rollback-*`）同样移到插件目录外；fsnotify 的 Create 事件不再对以 `.` 开头的目录调用 `watchTree`——根因是 watcher 把正在安装的 `.install-*`（含 `vendor/` 子目录）递归 watch 占用目录句柄，导致 `os.Rename` 报 `Access is denied`（docker 0.6.0 / json-editor 0.1.0 必现）。
- [x] **来源保护**：`syncBundledPlugins` 跳过 `market` / `upload` 来源的已安装插件（即使内置版本更高）；`rollbackPlugin` 对市场来源保留 `market` 标记并写入回滚后版本，使回滚到早先内置版本后也不会被启动同步升回去。
- [x] **去插件 id 硬编码**：`gitlabIntegrationPlugins()` 扫描已安装且声明 `auth + gitlab` 权限的插件（优先 id `gitlab`，否则按 id 排序），`gitlabOAuthService` 从中选取已启用 / 兼容 / 已授权的插件读取设置；错误信息带具体插件 id 与原因（未安装 / 已禁用 / 待授权 / 不兼容）；`pluginIcon(p)` 按权限 scope 选择 `db` / `zap` / `docker` / `globe` / `puzzle`；`plugin_auth.go` 注释与能力描述同步。
- [x] **清单**：六款 `plugin.json` 增加 `"minAppVersion": "0.16.0"`，市场 registry 自动携带；站点 `market.html` / `docs.html` / `dev.html` 补充「六款插件均可独立发布」「纯插件 vs 宿主能力 scope」「来源保护与回滚」说明。
- [x] **测试**：新增 `plugin_market_ready_test.go`（`TestBundledPluginsMarketReady`、`TestBundledPluginsMarketInstallRoundTrip`、`TestBundledSyncKeepsMarketManagedVersion`、`TestGitLabIntegrationNotHardcodedToPluginID`、`TestInstallZipAcceptsMixedSeparatorDataDir`、`TestPluginIconByPermission`、`TestZipEmbeddedPluginIsValidZip`）；真实往返（`--serve` + 本地静态 zip 服务 + 签名 registry）完成「卸载六款 → 市场列表 → 逐个安装 → 授权 → 重启 → 打开六页」；更新 notes 0.2.1 / redis 0.4.1、回滚、再回滚与重启后版本 / 来源保持；另验证 GitLab `projects` 未授权返回 401 `authRequired`。

## P1 — 官网与备忘录行号（0.16.1）

- [x] **备忘录 0.2.0 行号边栏（`cmd/kite/plugins/notes/`）**：编辑区左侧显示逻辑行号；隐藏镜像按正文同宽 / 同字体 / 同换行规则测量每条逻辑行的视觉高度，长文本自动换行只占一个行号且后续行号仍逐行对齐；滚动同步（`translateY = -scrollTop`，扣除滚动条宽度）；当前行高亮（`selectionchange` / 点击 / 聚焦 / 失焦，带左侧指示条）；编辑信息栏显示「更新于 时间 · N 字 · M 行」；`ResizeObserver` 在尺寸变化时重算；插件版本升至 0.2.0。
- [x] **官网静态站（`site/`）**：零外部依赖、无构建步骤，直接打开 `site/index.html` 或托管任意静态服务器。首页含 Hero、特性 Bento、六款出厂插件、备忘录行号 / JSON 编辑器 / Docker / Redis 真实截图、`>` 命令模式、安全机制与下载区；`market.html` 插件应用市场（出厂插件卡片、分类筛选 + 搜索、registry 格式与发布指引）；`docs.html` 使用文档（安装、启动器、命令、插件与权限、市场、六款插件、设置、文件搜索、数据与隐私、FAQ）；`dev.html` 开发者文档（架构、脚手架、清单、权限表、API、`window.kite` 桥接、命令结果列表协议、后台任务、市场发布、目录结构与测试）。共享 `assets/site.css` / `assets/site.js`（移动导航、滚动显现、代码复制、目录高亮、市场筛选）与截图；`download/` 内置 `kite-setup-0.16.1-amd64.exe`。
- [x] **验证**：`TestBundledNotesAndJSONEditor` 增加行号脚本断言；无头 Chrome 以 24 行（含自动换行、连续空行、超长行）验证行号数量与结尾行号、视觉高度映射、当前行高亮、失焦清除与滚动同步（gutter 总高 743.47px ≈ scrollHeight 743px）；站点链接 / 跨页锚点静态检查通过；无头 Chrome 验证无重复 id、无失效资源、桌面与 390px 移动端无横向溢出，移动导航展开 / 关闭、市场筛选与搜索（docker → 1 条、无结果空态、效率工具 → 2 条）、文档目录跳转（`#json` 定位与高亮）与代码块复制按钮均通过。
- [x] 官网部署与同步（0.17.0）：Docker 部署到虚拟机、`scripts/build-site-assets.mjs` 生成 `pluginpack` / SKILL 下载、`scripts/sync-site-release.mjs` 自动同步版本 / 大小 / SHA-256 与安装包副本；待做：自定义域名 HTTPS、对象存储 CDN、截图更新脚本。

## P1 — 纯插件出厂插件：备忘录与 JSON 编辑器（0.16.0）

- [x] **备忘录（`cmd/kite/plugins/notes/`）**：单页三栏（列表 / 搜索 / 标题 + 正文）；自动保存（380ms 防抖写入插件 `storage`）、欢迎笔记、置顶 / 取消置顶、搜索高亮与空态、复制内容（`/api/clipboard`）、二次确认删除、`Ctrl+N` / `Ctrl+S`；`>memo:关键词` 注册命令返回带摘要列表，「打开」经新通用接口 `POST /api/plugin/open-self` 拉起并定位笔记，「复制内容」走宿主 `copy` + `keepOpen`。
- [x] **JSON 编辑器（`cmd/kite/plugins/json-editor/`）**：离线 CodeMirror 5（`vendor/`，MIT）JSON 模式 + 自动闭合括号 / 引号 + Enter 智能缩进；对象键 / 值自动补全弹窗（文档已有键优先 + 常用键，`Ctrl+Space` 手动）；实时语法检测（状态胶囊 + 错误行高亮 + 中文错误说明 + 行列定位）；折叠 / 展开（gutter 箭头 + 折叠全部 / 展开全部）；压缩并复制、压缩转义并复制（不含首尾引号）、转 XML 并复制（`@attr` / `#text` / 数组单数标签 / 单键根折叠）；格式化 / 粘贴 / 清空；`this` 表达式安全子集解析器（无 `eval` / `new Function`）与实时求值侧栏、类型摘要、路径建议芯片、复制结果；文档与表达式持久化恢复。
- [x] **通用宿主能力**：`POST /api/plugin/open-self`（scope `plugin` 隐式允许，仅插件 token，仅能打开自身；复用 `openOrConsentPlugin`，已开窗口聚焦、未开新建、未授权走授权页）。
- [x] **验证**：`TestBundledNotesAndJSONEditor`、`TestPluginOpenSelfAPI`；无头 Chrome 24 项页面走查（截图 `json-editor-home.png` / `json-editor-autocomplete.png` / `notes-home.png` / `notes-edit.png`）；原生 WebView2 远程调试验证 `>memo:` 结果列表、复制动作、`open-self` 与 `kite.storage`。

## P1 — 启动器命令结果列表（0.15.0）

- [x] **`>` 命令参数模式异步列表**：`>` 进入命令模式 → `>fi` 收窄 → `>file:` 进入参数模式后，启动器在 40ms 解析防抖之外再做 **140ms 列表防抖**，调用新绑定 `Launcher.ListCommand(namespace, query)`（`commandList`，超时 12s，按请求序号丢弃过期响应）；关键词 + 空格形态同样走列表；未授权 / 授权过期时不请求插件列表，沿用授权候选，授权成功后自动加载。
- [x] **结果列表项协议**：`CommandItem{id, icon, title, subtitle, defaultAction, buttons:[{id,label,icon,primary,danger}]}`；启动器逐项渲染图标（内置图标名白名单或 `data:image/` URL）、标题、标题下方小字、右侧按钮；空结果显示 `message` 提示，旧协议 `{title,text}` / 字符串降级为文本块（`legacy:true`）且 Enter 仍走 `ExecuteCommand`。
- [x] **单击与 Enter 同一事件 / 按钮动作**：鼠标单击列表项与按 Enter 都触发 `defaultAction`（缺省 `default`）；点击右侧按钮触发对应按钮 `id`；`Tab / Shift+Tab` 可在默认动作与按钮间切换焦点后回车；动作经 `Launcher.RunCommandAction(namespace, query, itemID, action)` → `commandAct` 分发（超时 30s，成功才累加使用频率）。
- [x] **内置 `file` / `dir` 动作**：`file` 列出匹配文件（图标按扩展名归类：doc / image / code / archive / app / file；小字为路径 · 大小；按钮「打开（可执行文件为运行）/ 在文件夹中打开 / 复制路径」，单击 / Enter 直接打开文件）；`dir` 单击 / Enter 打开文件夹，按钮「打开 / 在文件夹中打开 / 复制路径」；系统打开、文件管理器定位与复制路径均按 Windows / macOS / Linux 平台实现（系统调用封装为可替换桩便于测试）。
- [x] **插件命令列表与动作回调**：桥接层新增 `kite.onCommandAction(namespace, handler)` 与 `window.__kite_dispatchCommandAction`；`onCommand` 可返回 `{items, message}`（最多 200 项 / 8 按钮），`onCommandAction({namespace,query,itemId,action})` 返回 `{ok, error, title, text, copy, keepOpen}`；`copy` 由宿主写剪贴板并置 `copied`（不回传前端、插件无需 `clipboard` 权限），`keepOpen` 保持启动器打开并显示反馈，否则成功后自动收起；`authRequired` 转为授权提示；无 `onCommandAction` 时返回明确错误。
- [x] **GitLab 插件 0.2.0**：`glb` 返回项目列表（图标 `gitlab`、标题 `pathWithNamespace`、小字为简介 · ★ · 地址，按钮「打开 / 复制地址」，默认 `open`）；动作 `open` 调 `/api/shell/open-external`，`copy` 返回 `copy` 文本；隐藏页缓存为空时按 query 重新搜索匹配 `itemId`。
- [x] **0.15.4 新插件零 Go 改动接入命令结果列表**：`kite plugin new <id>` 脚手架默认生成 `commands` 权限、`registryCommands`（命名空间由 id 派生）与 `onCommand` / `onCommandAction` 示例；`commands` 授权说明更新；`TestScaffoldPluginCommandListWithoutGoChanges` + 真实 WebView2 调试端口实测外部新插件目录（仅 `plugin.json` + `app.js`）通过 `>` 列表 / Enter 默认动作 / 复制按钮全链路，无需改 Go 代码或重启。
- [x] **0.15.3 搜索通道重排提速**：`searchFilesWithSource` 改为 外部 HTTP → 内置 Everything → `es.exe`（限时 1.2 秒）→ 最小索引，消除 es 等待默认实例的 ~2 秒延迟（实测 `>file:kite` 13ms）；`dir:` 无结果提示只检索文件夹。
- [x] **0.15.2 文件搜索默认全盘索引**：内置 Everything 默认索引所有本地固定磁盘（`fixedDriveRoots` 枚举 DRIVE_FIXED；`mergeIndexFolders` 合并并跳过被磁盘覆盖的目录），解决 `>file:kite` 在项目目录中搜不到文件的问题；首次全盘索引约 20–40 秒，之后持久化即时可用；无结果消息附带当前索引位置提示；`TestFixedDriveRootsAndMergeFolders`。
- [x] **0.15.1 修复**：`>file:` 实时搜索启动控制台程序 `es.exe` 未隐藏窗口时，Windows 会闪现控制台并抢走前台焦点，触发启动器 `OnBlur` 自动收起（输入 `>file:k` 窗口消失）。`hideChildWindow` 在 Windows 同时设置 `HideWindow` 与 `CREATE_NO_WINDOW`（Everything 启停子进程同样处理），`guardLauncherFocus` 在 es.exe 运行期间（1.2s）忽略启动器失焦作为保险；新增 `TestLauncherFocusGuard` / `TestHideChildWindow`。
- [x] **测试与验证**：`plugin_command_list_test.go`（内置 file/dir 列表与动作、系统打开 / 定位 / 剪贴板桩、插件新协议 items / 旧协议文本 / 授权 / 非法 items / 失败归一化、copy 不回传前端、上限截断）；无头 Chrome + `mygo` stub 走查 16 项（`>` 补全、140ms 防抖只发一次请求、列表渲染、Enter 与单击等价、按钮动作、复制保持打开、Tab 聚焦按钮、方向键切换、GitLab 列表、旧协议降级、空结果、授权后自动加载、关键词形态、内容感知回归）；截图 `cmd-list-file.png` / `cmd-list-glb.png`。

## P1 — 插件平台

- [x] **插件数据存储 API**：每插件独立的 KV 存储（`/api/kv/*` → `plugin-data/<id>/kv.json`，按 token 归属隔离）。
- [x] **插件隔离与能力扩展**：每插件独立 `127.0.0.1:<端口>` origin（localStorage / IndexedDB 隔离）；通用 API（`/api/clipboard`、`/api/notification`、`/api/shell/open-external`、`/api/dialog/open`）；`settings[]` schema + 管理页设置弹窗 + password 加密保存；manifest `icon` / `homepage` / `minAppVersion`。
- [x] **插件市场**：`cmd/marketbuild` 生成带签名 `registry.json` + 插件 zip、`.github/workflows/market.yml`（`market-v*` 标签或手动触发）、示例 `market/registry.example.json`；semver 比较与「有更新」提示、单条 / 全部更新、回滚（最多 3 份备份）、来源标签；待做：分类。
- [x] **插件管理页**：禁用 / 启用、安装来源标签、版本回滚、本地开发绑定（指向源码目录、改动热加载）、设置弹窗、更新提示 / 全部更新。
- [x] **热加载**：`fsnotify` 事件驱动（约 350ms 防抖，失败回退轮询）；更新时在插件窗口顶部注入「插件已更新，点击刷新」提示条，不再强制刷新打断输入。
- [x] 插件开发文档 `docs/PLUGIN_DEV.md`；`kite plugin new` 脚手架（生成可运行骨架 + KV / 设置 / 剪贴板示例）；待做：SDK 模板。
- [x] **宿主大模型管理**：设置页「大模型」页签支持配置多个 OpenAI 兼容模型（DeepSeek / OpenAI / 通义千问 / Ollama 预设、默认模型、连通性测试、Key 加密且不回显）；插件通过 `GET /api/llm/models`、`POST /api/llm/chat` 调用模型，拿不到 Key 也不能改配置；旧单模型配置自动迁移。

## P1 — MySQL 插件

- [x] SQL 编辑器：行号、语法高亮、关键字 / 函数 / 表 / 列补全、格式化（Ctrl+Shift+F）、注释切换（Ctrl+/）、Tab 缩进、多查询标签、选中执行。
- [x] 结果集：列排序 / 筛选 / 单元格复制 / 行号 / CSV 导出；继续加载更多行（上限 5000）、`NULL` 与空串区分、单元格详情（文本 / JSON 美化 / 十六进制）、复制为 TSV / JSON / CSV / Markdown / INSERT、导出 CSV / JSON / SQL / Markdown。
- [x] 多语句 / 事务：多结果集分页签；整批复用同一连接（`START TRANSACTION; …; COMMIT/ROLLBACK`、会话变量、临时表有效）；查询超时可选与取消正在执行的查询；只读模式与危险语句二次确认。
- [x] 对象与管理：表 / 视图 / 存储过程 / 函数 / 触发器 / 事件树、表名搜索、刷新、右键菜单；按条件打开表（WHERE / ORDER BY / LIMIT）；结构弹窗（列 / 索引 / DDL）支持加删改列与加删索引；新建表、重命名、清空、删除表 / 视图、新建 / 删除数据库。
- [x] 数据操作：结果行编辑（新增 / 编辑 / 删除，主键定位）；SQL 导出（结构 + INSERT，可选 DROP）；SQL 脚本导入（多语句 / 注释 / DELIMITER）与 CSV / TSV 导入（批量写入）。
- [x] SSH 隧道：密码 / 本机私钥，MySQL 密码与 SSH 密码分别加密保存、接口不回显；`mysqlSSHConn` 兼容驱动超时设置。
- [x] 服务器面板：概览指标 / 权限 / 数据库体积；进程列表与终止会话；查询历史增强（耗时 / 行数 / 成功失败 / 搜索 / 筛选 / 收藏 / 删除）。
- [x] AI：生成 SQL、解释 SQL、优化建议（结合 EXPLAIN）、修复报错；SSE 流式输出与停止；按问题相关性裁剪 schema（最多 30 张表 / 约 2 万字符）；真实 DeepSeek 测试通过。
- [x] 测试：`plugin_mysql_ext_test.go`（语句拆分 / 只读判定 / 行 SQL / 列定义 / 导出值 / 加密 / AI 流式与 JSON 回退）、`mysql_ext_live_test.go`（真实 MySQL 全接口 + SSH 隧道 + 事务 + 导入导出 + AI 动作）与无头 Chrome 40 项界面交互走查（含真实建表 / 行编辑 / CSV / 加删列 / 删表）。

## P1 — Redis 插件

- [x] 原始命令台（可写所有类型，支持引号参数）。
- [x] 结构化编辑 hash / list / set / zset / stream 与 TTL 修改（0.14.0）。
- [x] 命令控制台；INFO 面板（内存、连接、慢查询）（0.14.0 主机信息：8 指标卡 + SLOWLOG + 分段 INFO）。
- [x] 连接：ACL 用户名、TLS；cluster / sentinel 与超时设置（0.14.0）。
- [x] 扫描增强：COUNT 可调、停止扫描、按类型过滤、批量删除、导出（0.14.0）。
- [x] Key 详情支持 stream 分组 / 消费组与超长值的分段加载（0.14.0）。

## P1 — Redis 插件 0.4.0 深度能力（0.14.0）

- [x] **连接模式**：`RedisConn` 新增 `mode`（standalone / sentinel / cluster）、`masterName`、`nodes`、`timeoutSec`；`openRedis` 返回 `redis.UniversalClient`（Failover / Cluster / 单机），超时 0–120 秒；保存校验（哨兵需主节点名与地址、集群需种子节点且 DB 归零）、地址归一化（补默认端口 / 去重 / 去协议前缀）；测试连接复用已保存密码与模式；集群 DB 概览汇总各主节点 DBSIZE，集群扫描逐主节点完整 SCAN（单次上限 2000 并标记截断）；连接表单模式切换联动字段。
- [x] **扫描增强**：`/api/redis/scan` 支持 `count`（1–1000）与 `type` 过滤（连续扫描最多 20 轮直到命中或扫完）、去重、`truncated`；界面支持类型下拉、COUNT 输入、「扫描全部 / 停止扫描」、行勾选与全选、`已选 n 个`、批量删除二次确认（4 秒自动复位）、导出当前列表为 CSV（BOM + 引号转义）或 JSON。
- [x] **Key 详情增强**：`/api/redis/key` 统一分页——hash / set 游标（HSCAN / SSCAN）、list / zset 偏移（LRANGE / ZRANGE）、stream 按消息 ID 翻页（`nextStart` 独占游标）；String 默认 64KB 分段（GETRANGE + STRLEN，`loaded / hasMore`，`trimIncompleteUTF8` 保证多字节字符不被截断）；Stream 返回 `groups`（XINFO GROUPS + CONSUMERS：消费者、Pending、最后投递 ID、Lag）；前端各类型「加载更多」、String 未完整加载时只读、加载完整后可编辑，JSON 格式化 / 保存保留原 TTL。
- [x] **结构化编辑**：`/api/redis/edit` 统一入口——`hset/hdel`、`rpush/lpush/lset/lrem`（哨兵 + LREM 按索引精确删除）、`sadd/srem`、`zadd/zrem`（score 指针字段支持 0 分）、`xadd/xdel`、`expire/persist`；`/api/redis/set` 支持 `keepTTL`；界面行内编辑 / 添加 / 删除、TTL 弹窗（快捷 5 档 + 设为永久）、新建 Key 支持 6 种类型。
- [x] **主机信息**：`/api/redis/info` 返回 `sections`（INFO 分段有序键值）、`summary`（版本 / 模式 / 角色 / 运行时间 / 连接数 / 内存 / Key 总数 / 命中率 / OPS / 持久化 / 碎片率）与 `slowlog`（SLOWLOG GET 30 + LEN，不支持时降级提示）；弹窗 8 张指标卡 + 慢查询表 + 分段切换 INFO 明细 + 刷新。
- [x] **测试与验证**：`plugin_redis_test.go` 用 miniredis 进程内夹具覆盖连接校验、SCAN、分页、字符串分段（ASCII 与中文边界）、消费组、全部编辑操作、TTL、INFO 解析与 API；`scripts/redisfixture` 本地演示夹具；无头 Chrome 19 项界面走查（截图 `redis-overview.png` / `redis-hash-edit.png` / `redis-stream.png` / `redis-info.png` / `redis-conn-modal.png` / `redis-ttl.png`）；e2e 新增 `/api/redis/edit|info|key` 权限拒绝断言。

## P1 — Docker 插件

- [x] 连接方式：SSH 隧道（密码 / 本机私钥路径；`direct-streamlocal` 优先，被禁止时回退 `docker system dial-stdio`）与 TCP / TLS 直连；密码加密、接口脱敏、连接复用与断线重连。
- [x] 概览与主机信息：容器 / 镜像 / 数据卷 / 磁盘占用（`/system/df`）、引擎 / 主机 / 资源明细。
- [x] 容器：列表（运行中优先、搜索、状态筛选、端口去重）、启停 / 重启 / 继续 / 强制删除、详情（状态、网络端口、挂载、环境变量、标签）。
- [x] 日志 / 监控 / 命令：日志尾部加载与解复用、2.5s 自动刷新 CPU / 内存 / 网络 / 进程 / 磁盘 I/O、容器内一次性执行命令（shell / 直接 argv 自适应）。
- [x] 运行容器：镜像、名称、命令、端口映射、环境变量、自动启动；镜像列表 / 搜索 / 拉取 / 删除 / 清理悬空镜像；数据卷与网络的列表 / 新建 / 删除。
- [x] 内置插件演进：新增出厂插件自动下发（`.seeded` 记录已播种 id），旧时间戳标记自动迁移；用户卸载过的插件不装回。
- [x] **交互式终端（exec TTY）**：容器列表 / 详情打开；xterm.js 5.5 + WebSocket + Docker exec TTY（SSH/TCP·TLS 原始连接 HTTP Upgrade 劫持）；自动 shell（bash → sh/ash）、可选 sh/bash/ash/zsh 与运行用户；窗口 resize、重连、清屏、复制/粘贴、退出码；WebSocket 同源校验 + token 子协议鉴权。
- [x] 测试：`docker_test.go`（mock Engine API 覆盖 TCP 全流程）+ `plugin_docker_terminal_test.go`（终端参数 / 原始 Upgrade / token 子协议）+ `plugin_docker_ext_test.go`（重启策略 / TLS / 密钥加密 / 构建上下文 / 认证头 / 流式解复用）+ `plugin_docker_ext_mock_test.go`（pull / push / build / tag / history / export / import / prune 协议）+ `TestLiveDocker`（真实 SSH Docker 全生命周期）+ `TestLiveDockerExt`（真实容器 0.10 扩展全流程）+ `TestLiveDockerTerminal`（真实容器终端输入输出 / resize / exit code）+ 无头 Chrome 界面走查（原有 12 项 + 0.10 扩展 12 步：批量启停、事件流、详情扩展参数、日志跟随/过滤/下载、监控曲线、文件浏览/新建/上传/预览/删除、镜像构建/历史/标签/导出/导入、清理弹窗与新连接表单，页面无 JS 异常）。
- [x] **日志与事件**：日志实时跟随（`/logs/stream` NDJSON 流式跟随，支持停止 / 保留已收日志）、关键字过滤、起止时间范围、时间戳显示、按关键字过滤下载 `.txt`；Docker events 实时流（`/events/stream`，事件页签支持容器 / 镜像 / 网络 / 数据卷筛选、暂停 / 继续、清空、去重）。
- [x] **镜像工作流**：Dockerfile 构建（Dockerfile + 附加文件打包 tar 上下文、构建参数、`--no-cache`、`--pull`、实时输出与 `aux.ID` 回传）、打标签（`docker tag`）、推送（私有仓库 `X-Registry-Auth`，凭据仅用于本次请求不落盘）、导出 / 导入 tar、镜像层历史、拉取进度流（可取消）。
- [x] **容器文件与运行参数**：容器详情「文件」页签浏览 / 进入 / 上级 / 跳转、新建目录、上传（≤64 MB）、文本预览（≤512 KB / 二进制识别）、下载、递归删除（二次确认、根目录保护；归档读取 32 MB / 20000 条截断提示）；运行表单补充数据卷挂载 / 标签 / 网络 / 重启策略 / 运行用户 / 工作目录 / 主机名 / 内存与 CPU 限制 / 特权模式 / 只读根 / `--rm` / TTY / `--init`，详情展示全部扩展配置。
- [x] **批量与清理（部分）**：多选批量启停 / 重启 / 删除；统一清理弹窗覆盖容器 / 镜像（悬空或全部未使用）/ 数据卷（匿名或含具名）/ 网络 / 构建缓存，逐项返回数量与释放空间；监控 40 次采样趋势曲线（CPU / 内存，自适应刻度）。待做：Compose 项目（up / down / ps / logs）、多主机视图。
- [x] **连接与安全（部分）**：SSH 带口令私钥、主机指纹 TOFU（首次连接自动记录、后续严格校验）、TLS CA 证书校验（可显式跳过）、客户端证书 + 私钥 mTLS（私钥与口令加密存储不回显）；危险操作统一二次确认弹窗。待做：Windows npipe / Docker Desktop / Docker Context、Swarm 服务视图、终端会话审计。

## P1 — 插件宿主核心子系统（design.md，0.11.0）

- [x] **Preload 桥接与 Untrusted 插件窗口**：插件窗口 / 隐藏执行窗口统一 `Untrusted: true`；`PreloadScript` 注入 `window.kite`（storage/db/dataFs/paths/schedule/commands/auth/notification/clipboard）与统一调度入口；权限在 Go 侧按 manifest scope 强制校验（`storage` / `schedule` / `commands` / `auth` / `files`），未声明为 rejecting 桩 + 403。WebView2 首个页面（启动器）同样启用 `ThrottlingOff`，保证隐藏页不被节流。
- [x] **数据存储分层**：宿主 SQLite `kite.db`（调度 / 运行记录 / 命令频率 / 插件命令）与每插件独立 SQLite `plugin-data/<id>/data/data.db`（`kv_store` / `documents` 乐观并发 `_rev` CAS）；目录 `data/`、`tmp/`（启动清空）、`cache/`；`safeJoin` 防穿越与保留文件名；WAL + NORMAL 同步；卸载默认保留数据、管理页可选择清除私有数据。
- [x] **后台任务调度**：`plugin_schedules` / `plugin_schedule_runs` 持久化；5/6 字段 cron（含名称 / 范围 / 步长 / 列表）、毫秒间隔（≥50ms）、一次性时间戳；`host` / `launch` / `both` 执行模式；隐藏窗口（`Untrusted` + `ThrottlingOff` + PreloadScript）等待回调注册后 `Eval` 投递并销毁；60s 超时、panic/reject → failure、每插件并发上限（默认 1，`scheduleMaxConcurrent`）、重启恢复且错过仅记 skipped 不补跑；禁用/卸载清理任务与记录。
- [x] **`>` 命令与补全系统**：`RegistryCommand` 模型与 `command_usage` / `plugin_commands` 持久化；`ParseInput` 纯函数；显式命名空间、关键词 + 空格、内容感知（`MatchRule` regex/over/img/files/window）三形态；分档排序（常用 `usage>=3` 或 7 天内，其余 AlphaKey，阈值可配）；前缀 → 子序列 → 拼音（首字母 / 全拼前缀）→ Label 分层筛选；`AlphaKey` 拼音首字母；执行成功才累加频率；插件 `registerCommand` / `onCommand` 与活跃页 / 隐藏页执行；启动器前端 40ms 防抖、分组下拉、Hint、授权候选、过期重授权、结果面板。
- [x] **FileIndex 与远程命令**：内置 `file` / `dir` 走 Everything HTTP（可配端口/进程内探测）→ `es.exe` → 配置根目录最小索引（fsnotify 失效 + 10s TTL + 5 万条上限）；`/api/files/test` 通道自检；`glb`（GitLab 项目搜索）由 OAuth 门控（0.12.0 起 `glb` 命令迁移为 GitLab 插件的 `registryCommands`，宿主保留通用 OAuth 服务与 `authService` 候选机制）：PKCE + loopback 回调、PKCE verifier / state 校验、token 刷新、401 清 token 并提示重新授权；授权 token 存宿主 secrets（`mygo.Secrets` 优先，回退加密 `secrets.json`）。
- [x] **测试**：`plugin_subsystems_test.go` 覆盖 cron / 存储 CAS / 路径安全 / 调度各模式与异常 / OAuth+glb / 命令解析排序筛选 / Everything 与最小索引 / 桥接契约；启动器命令前端无头 Chrome + `mygo` stub 10 项走查；真实 MyGo WebView 两阶段验证（可见插件注册任务 → 无窗口启动后隐藏页自动执行并写入 SQLite）；e2e 冒烟加入新 scope 权限拒绝断言；全量 `go test ./...` / `go vet` / `go build` / `bun run build:web`。
- [x] **设置页管理入口（0.13.0）**：插件后台任务管理 UI（列表 / 启停 / 立即运行 / 记录 / 删除）与文件搜索设置界面（索引目录增删校验、通道检测、测试搜索来源、外部 Everything / es 高级配置），见下方 0.13.0 节。
- [ ] 后续可选：Compose / 多主机视图、Windows npipe / Docker Context / Swarm。

## P1 — GitLab 插件化 + 内置绿色版 Everything（0.12.0）

- [x] **GitLab 改造成出厂插件**：`cmd/kite/plugins/gitlab/`（清单 + 页面 + 图标 + 设置 schema），`permissions: ["auth","commands","gitlab","shell"]`；插件页展示授权状态 / 账号 / GitLab 地址，编辑 OAuth 应用（baseUrl / clientId / clientSecret 加密不回显 / scopes，env 优先），授权 / 重新授权 / 退出，项目搜索与最近项目列表，在浏览器打开项目。
- [x] **命令清单声明 `registryCommands`**：`PluginManifest.RegistryCommands` + 宿主同步（启动 / 热重载 / 禁用卸载清理，来源 `plugin:<id>`，需 `commands` 权限），`glb` 由 GitLab 插件声明并带 `authService: "gitlab"`；插件禁用 / 未授权时命令在解析中自动隐藏；插件命令返回 `{authRequired, authExpired}` 转为授权错误且不累加频率。
- [x] **GitLab 后端插件化**：`plugin_gitlab.go` 注册 OAuth 服务提供者（`plugin_auth.go` 通用化，不再硬编码 GitLab）；`/api/gitlab/projects` 项目搜索（`gitlab` 权限、401 清理与 `authRequired`）；`/api/plugin/settings` 支持插件 `POST` 修改自身设置（schema 校验、password 留空保持）；`gitlab` 权限说明与管理页必备插件卡片。
- [x] **内置绿色版 Everything + ES**：嵌入 `everything.exe`（1.4.1.1028 x64，MIT）+ `Everything.lng` + `es.exe` + `License.txt`，释放到 `<数据目录>/everything` 并以命名实例后台启动；仅监听 `127.0.0.1`（端口 37211–37230），关闭 HTTP 文件下载；文件夹索引 `Desktop` / `Documents` / `Downloads` + `fileSearchRoots`（非管理员可用）；配置变更自动重启、运行中实例复用、退出 `-exit`；`--serve` / `KITE_EVERYTHING_BUNDLED=0` 禁用。
- [x] **文件搜索回退链**：外部 Everything HTTP → `es.exe`（配置 / PATH / 内置 es.exe，复用本机已运行 Everything 的完整索引）→ 内置绿色版 Everything HTTP → 最小索引；修正 Everything HTTP JSON 解析（父目录 + 名称还原完整路径、字符串 size、FILETIME date_modified，兼容旧式响应）。
- [x] **测试与验证**：`plugin_subsystems_test.go` 覆盖 GitLab 插件 OAuth / `/api/gitlab/projects` / 清单 `glb` / 设置自更新 / 禁用清理、Everything 真实格式解析与内置 ini 生成；e2e 冒烟 28 项通过；无头 Chrome 验证 GitLab 插件页（未授权态 / 保设置 / 未授权搜索）；原生 WebView2 实测 GitLab OAuth 授权 → 项目列表 → `>glb` 活跃页与隐藏页执行、启动器 `>file` 经内置 Everything 命中、内置实例复用与 `fileSearchRoots` 变更重启、仅回环监听。

## P1 — 设置页文件搜索与后台任务管理（0.13.0）

- [x] **文件搜索设置后端**：`file_settings.go` 提供仅宿主 token 可用的 `/api/settings/files`（GET 配置 + 内置 Everything 状态 / 默认目录；POST 保存 `fileSearchRoots`、`everythingHost`/`everythingPort`、`esPath`，校验目录存在与去重、最多 32 个、端口 0–65535、es 必须为文件）与 `/api/settings/files/test`（通道探测；带 `query` 执行真实搜索并返回来源 `everything`/`es`/`bundled`/`minimal`）；`searchFilesWithSource` 拆分来源返回。
- [x] **后台任务管理后端**：`plugin_schedule_admin.go` 提供 `/api/schedules`（任务 + 插件可用性 + 下次运行 + 上次结果 + 状态统计 + 并发上限/超时）、`/api/schedules/toggle`、`/api/schedules/run`（`dispatchScheduleSync` 同步执行并记录，返回状态 / 错误 / 耗时，不改下次计划时间）、`/api/schedules/delete`（任务定义 + 运行记录）、`/api/schedules/runs`（插件 + code 过滤）；`scheduleRunsFilter` / `scheduleSetEnabled`；插件 token 一律 403。
- [x] **设置页 UI**：左侧五项导航新增「文件搜索」「后台任务」。文件搜索页：4 张通道状态卡（内置 Everything / 外部 HTTP / es.exe / 最小索引）、索引目录列表（输入添加、移除、系统目录选择框）、高级折叠区（Everything 主机 / 端口 / es 路径）、测试搜索（命中来源 + 结果列表）。后台任务页：统计条、任务卡（触发规则 / payload、启用/暂停/运行中/插件不可用标签、下次运行、上次结果与错误）、立即运行 / 启停 / 运行记录（最多 260px 滚动表格）/ 二次确认删除。
- [x] **测试与验证**：`TestFileSettingsAdminAPI` / `TestScheduleAdminAPI` 覆盖校验、持久化、搜索来源、权限与记录清理；e2e 冒烟 34 项；无头 Chrome 走查（文件搜索初始化 / 非法目录拦截 / 增删保存 / 测试搜索 / 通道检测；任务统计 / 启停 / 立即运行（--serve 记 skipped）/ 运行记录 / 二次确认删除），截图 `settings-files.png` / `settings-schedules.png`。

## P2 — 工程化

- [x] CI（GitHub Actions）：`go vet`、`go test`、`go build`、`tsc --noEmit`、`vite build`。
- [x] 前端 e2e：`scripts/e2e-smoke.mjs`（`--serve` + 无头 Chrome/CDP）与 **启动器本体窗口冒烟** `scripts/e2e-launcher.mjs`（真实 WebView2 + CDP，Windows；覆盖首页、搜索执行、`>` 补全、`>clip:` / `>win:` 面板）均已接入 CI。
- [x] 打包与签名（0.17.0）：NSIS 安装包、应用图标（1024px，默认渲染 exe / 安装包图标）、`scripts/sign-windows.ps1` + `KITE_WIN_SIGN_CMD` / `KITE_WIN_CERTIFICATE` 签名支持、CI Release 工作流（实际证书签名需配置仓库 Secrets）。
- [x] 自动更新（0.17.0）：`updates` 配置 + `update-keys/` 本地私钥（已忽略）、`cmd/kite/updater.go`（官网 `updateFeed` 自定义源 / 设置页「软件更新」）、官网 `/api/updates/*` 托管、`scripts/publish-updates.sh`、`.github/workflows/release.yml`。
- [x] 单元测试扩充：计算器 / 拼音匹配 / Redis 命令解析 / KV 与权限（`extra_test.go`）。
- [x] 文档（0.17.0）：`docs/PLUGIN_DEV.md`、`docs/API.md`、`CONTRIBUTING.md`、`AGENTS.md`、`docs/PERF.md`、官网 `site/ai.html`（AI 辅助插件开发）；`skills/` 三份 AI 协作 SKILL。

## 建议的下一步（顺序）

1. 宿主核心子系统后续：更多 OAuth 服务插件、后台任务编辑 / 新建入口；Docker Compose / 多主机视图 / Windows npipe / Docker Context / Swarm / 终端审计；MySQL 外键页签、ER 图、手动事务按钮、大表后台导出。
2. 启动器：剪贴板历史、窗口切换、管理员运行 / 常用优先展示、主题细化（浅 / 深 / 壁纸模糊度）与多语言。
3. 插件生态：市场分类、SDK 模板、启动器本体窗口 e2e 冒烟。
4. 工程化后续：真实证书签名 / 商店发布、性能基线持续优化（见 docs/PERF.md）。
