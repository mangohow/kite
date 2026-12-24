# Kite 更新日志

发布流程从本文件的 `## <version>` 小节读取对应版本的更新说明（`mygo.config.ts` 的 `updates.changelog`）。

## 0.17.0

- 启动器体验：`>file:` 可执行文件新增「以管理员身份运行」；首页首屏改为按 frecency 展示「常用」；新增 `>clip:` 剪贴板历史与 `>win:` 窗口切换；外观支持浅色 / 深色 / 跟随系统主题、壁纸模糊度与压暗强度；支持简体中文 / English 界面语言。
- 工程化：Windows 代码签名脚本、MyGo 自动更新与签名发布流程、启动器原生窗口 e2e 冒烟、性能基线脚本、API 参考与贡献指南。
- 官网：后端数据存储从 SQLite 迁移到 MySQL（`cmd/site` + `cmd/site-migrate`）；官网新增「AI 辅助插件开发」文档、可下载的插件开发 SKILL 与 `pluginpack` 打包工具；项目内沉淀多份开发 SKILL。

## 0.16.2

- 六款出厂插件均可作为独立插件包上架插件市场（修复 Windows 市场安装 `rename Access is denied`、市场来源保护、GitLab 配置去插件 id 硬编码、补充 `minAppVersion`）。
- 官网后端 `cmd/site` v1.0.0：账号与角色、安装包上传下载、插件提交审核与 Ed25519 签名发布、官方签名 `registry.json`；插件打包规范与 `pluginpack` 工具。

## 0.16.1

- 备忘录 0.2.0 编辑区行号边栏；官网上线（首页、插件市场、使用文档、开发者文档）。
