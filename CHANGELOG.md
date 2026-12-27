# Kite 更新日志

发布流程从本文件的 `## <version>` 小节读取对应版本的更新说明（`mygo.config.ts` 的 `updates.changelog`）。

## 0.18.0

- **运行时能力扩展**：新增 `http`（HTTP/HTTPS、流式响应、SSE、下载到插件 `data/`）、`websocket`（`/api/stream` 多路复用流通道）、`ssh`（密码 / 私钥 / 凭据引用、known_hosts 主机指纹、exec 流式输出、PTY 交互终端、SFTP、端口转发与 127.0.0.1 本地转发、跳板机）、`agent`（多轮会话、SSE 逐段增量、OpenAI 兼容工具循环、自动 / 手动上下文压缩、工具结果工件与内置 `runtime__read_artifact` 分页读取）、`filesystem`（系统对话框授权目录、相对路径与符号链接逃逸校验、上传下载、`fs.watch`）、`oauth`（通用 OAuth 2.0 / OIDC PKCE + 回环回调、令牌加密托管、HTTP 自动注入与 401 重试）、`secrets`（插件专属加密凭据库）与 `socket`（TCP / UDP / TLS 出站）；**不提供 `process`**，插件不能创建本地进程。
- **Agent 设置**：设置页新增「Agent」页签，可配置全局上下文窗口、压缩触发比例、单次运行最大步数与工具结果上限，保存后对所有插件即时生效。
- **启动器**：新增「快捷启动」分区与选择面板（从已安装程序或可执行文件添加、搜索、去重、固定 / 移除）；新增 Chrome 书签搜索（多 Profile、标题 / URL / 文件夹匹配，回车在浏览器打开）；首页常用排序与 `>ssh:` 等新命令联动。
- **SSH Manager 插件**：新增零 Go 改动的纯静态生产级 SSH 连接管理器（`plugins/ssh-manager/`，可独立打包上架）：自研 Canvas 终端模拟器（VT100/xterm、16/256/真彩色、备用屏幕、回滚缓冲、选区复制粘贴、IME、查找、宽度变化重排）、多标签、连接库与跳板机、主机指纹确认 / 变更警告、SFTP 文件面板与传输队列、远程编辑器、图片预览、8 套主题、`>ssh:` 启动器命令；凭据通过加密凭据库保存，文件通过授权目录读写。
- **官网与文档**：官网更新首页、插件市场、使用文档与开发者文档（运行时扩展能力、SSH Manager 专题、快捷启动与 Chrome 书签），`kite-plugin-dev` SKILL 同步运行时与参考实现说明；`window.kite` 补齐 `secrets` / `fs` / `oauth` / `socket` 桥接暴露。

## 0.17.0

- 启动器体验：`>file:` 可执行文件新增「以管理员身份运行」；首页首屏改为按 frecency 展示「常用」；新增 `>clip:` 剪贴板历史与 `>win:` 窗口切换；外观支持浅色 / 深色 / 跟随系统主题、壁纸模糊度与压暗强度；支持简体中文 / English 界面语言。
- 工程化：Windows 代码签名脚本、MyGo 自动更新与签名发布流程、启动器原生窗口 e2e 冒烟、性能基线脚本、API 参考与贡献指南。
- 官网：后端数据存储从 SQLite 迁移到 MySQL（`cmd/site` + `cmd/site-migrate`）；官网新增「AI 辅助插件开发」文档、可下载的插件开发 SKILL 与 `pluginpack` 打包工具；项目内沉淀多份开发 SKILL。

## 0.16.2

- 六款出厂插件均可作为独立插件包上架插件市场（修复 Windows 市场安装 `rename Access is denied`、市场来源保护、GitLab 配置去插件 id 硬编码、补充 `minAppVersion`）。
- 官网后端 `cmd/site` v1.0.0：账号与角色、安装包上传下载、插件提交审核与 Ed25519 签名发布、官方签名 `registry.json`；插件打包规范与 `pluginpack` 工具。

## 0.16.1

- 备忘录 0.2.0 编辑区行号边栏；官网上线（首页、插件市场、使用文档、开发者文档）。
