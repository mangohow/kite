# SSH Manager — Kite SSH 连接管理器插件

生产级、零 Go 改动的 Kite 插件：用纯静态 HTML / CSS / JavaScript 实现一个类 Tabby 风格的 SSH 连接管理器。终端模拟器、SFTP 文件管理、流式传输队列、远程文本编辑、跳板机与加密凭据全部封装在插件目录里，直接复用 Kite Runtime 已开放的 `ssh` 运行时。

## 功能亮点

- **多标签终端**：最多 8 个并发 SSH 会话，状态点（连接中 / 已连接 / 失败 / 已断开）、重连、主动断开、标签页切换（`Ctrl+Tab`）；标签页右键支持复制 Session、关闭左侧 / 右侧 / 所有 Session。
- **内置 VT100/xterm 终端模拟器**（`terminal.js`，无外部依赖）：
  - Canvas 渲染、DPR 适配、光标闪烁 / 方块 / 竖线 / 下划线样式
  - 16 / 256 / 真彩色 SGR、粗体 / 斜体 / 下划线 / 反显 / 删除线
  - 备用屏幕（`?1049` / `?1047` / `?47`）、滚动区域、插入 / 删除字符与行、擦除指令
  - 回滚缓冲（可选 1000–10000 行）、选区复制、右键菜单、括号粘贴模式（`?2004`）
  - 宽度变化时对历史输出**重排折行**（打开 / 关闭 SFTP 面板不丢字）
  - IME 组合输入与近光标预览、中文宽字符占 2 列、终端内查找（`Ctrl+Shift+F`）
- **连接库**：分组、搜索、标签颜色、最近连接、复制 / 删除连接、JSON 导入导出（不含明文凭据）。
- **认证与安全**：
  - 密码 / OpenSSH 私钥 / 私钥口令，均通过 Kite 加密凭据库保存；连接配置只存 `secrets:` 引用
  - known_hosts 主机指纹校验（首次询问 / 自动信任新主机 / 严格 / 跳过校验），首次连接弹窗核对 SHA-256 指纹，变更时强警告
  - **跳板机**：选择已保存连接作为跳板（嵌套最多 2 层，含循环检测）
- **SFTP 文件管理**：
  - 主页 / 路径面包屑 / 手动输入路径 / 前进后退 / 一键回主目录
  - 筛选、按名称 / 大小 / 时间排序、隐藏文件开关、属性弹窗
  - 拖拽上传、选择文件 / 文件夹上传、目录递归下载、多选操作
  - 双击文本文件打开**远程编辑器**（行号、未保存提示、`Ctrl+S` 保存、另存为、删除）
  - 图片预览弹窗（≤ 10 MB）
- **传输队列**：上传 / 下载任务进度条、实时速度、剩余时间、取消、失败重试、清除已完成；关闭仍有传输的标签页前会确认。
- **外观**：整个工作区支持暗色 / 亮色界面主题（设置 → 界面外观），另有 8 套终端主题（Kite Dark / Tabby Night / Dracula / Nord / Tokyo Night / Catppuccin Mocha / Gruvbox Dark / Solarized Light），字体、字号、光标样式、回滚行数可调并即时生效。
- **启动器联动**：`>ssh:` 命令按连接名 / 主机 / 用户搜索，回车直接在管理器中打开并连接；支持「复制 ssh 命令」。
- **快捷连接**：顶部输入 `user@host:port` 或直接粘贴 `ssh` 命令，匹配已保存连接则直接连接，否则打开预填的新建表单。

## 权限（6 项）

| scope | 用途 |
| --- | --- |
| `ssh` | SSH 会话、exec / PTY 终端、SFTP、跳板机 |
| `storage` | 连接配置、偏好设置、启动器命令待办 |
| `secrets` | 加密保存密码 / 私钥 / 口令 |
| `filesystem` | 用户通过系统对话框授权目录 / 文件用于上传下载 |
| `commands` | 注册 `>ssh:` 启动器命令 |
| `clipboard` | 终端复制 / 粘贴、指纹与路径复制 |

## 与 Kite Runtime 的对接方式（不需要改 Go 代码）

- SSH 能力：`window.kite.ssh`（`connect / exec / openShell / close / sftp.*`）。
- 凭据库与文件系统：插件直接使用插件 token 访问同源 HTTP API（兼容未暴露桥接对象的旧客户端；0.18 起 `window.kite.secrets` / `window.kite.fs` 也已可用）：
  - `/api/secrets/{list,get,set,remove}`
  - `/api/fs/{pick,grants,list,stat,read,write,download,upload}`
- 说明：WebView2 隔离源的代理不支持 `ReadableStream` 请求体（`duplex: "half"`），因此上传下载采用「带进度读取 → 缓冲上传」的实现；单文件受运行时 `/api/fs/upload` 512 MB 上限约束。
- 插件不创建本地进程（运行时未开放 `process` 能力），远程命令全部通过 `ssh` 执行。

## 快捷键

| 快捷键 | 功能 |
| --- | --- |
| `Ctrl+Shift+T` | 新建连接 |
| `Ctrl+Shift+W` | 关闭当前标签页 |
| `Ctrl+Tab` / `Ctrl+Shift+Tab` | 切换标签页 |
| `Ctrl+Shift+K` | 聚焦快速连接 |
| `Ctrl+Shift+E` | 显示 / 收起 SFTP 面板 |
| `Ctrl+Shift+F` | 终端内查找（`Enter` 下一个、`Shift+Enter` 上一个） |
| `Ctrl+Shift+C` / `Ctrl+Shift+V` | 复制选区 / 粘贴（终端未选中时 `Ctrl+C` 发送中断信号） |
| `Ctrl+Shift+A` | 终端全选 |
| `Ctrl+Shift+=` / `-` / `0` | 放大 / 缩小 / 重置字号 |
| `F5` | 刷新 SFTP 目录（SFTP 面板打开时） |

## 目录结构

```
plugins/ssh-manager/
├── plugin.json      # 插件清单（id/version/权限/命令/registryCommands）
├── icon.svg         # 插件图标
├── index.html       # 页面骨架（严格 CSP，无内联脚本）
├── style.css        # 设计系统与全部界面样式
├── themes.js        # 8 套终端主题
├── core.js          # 图标、Toast、模态框、右键菜单、格式化
├── store.js         # API 封装、连接库、凭据与文件系统 HTTP 接口、>ssh: 命令
├── terminal.js      # 自研 Canvas 终端模拟器
├── sftp.js          # SFTP 面板、传输队列、远程编辑器、图片预览
└── app.js           # 连接编辑、标签页 / 终端生命周期、设置、快捷键
```

## 安装与打包

- **本地使用**：把整个目录复制到 Kite 配置目录的 `plugins/ssh-manager/`（Windows 为 `%APPDATA%\kite\plugins\ssh-manager`），刷新插件管理或重启 Kite，首次打开时授权 6 项权限。
- **打成市场 zip**（使用仓库自带工具，校验规则与官网上传一致）：

  ```sh
  go run ./cmd/pluginpack -dir ./plugins/ssh-manager -out ./dist
  # 输出 dist/ssh-manager-0.1.0.zip 与 SHA-256
  ```

## 端到端验证

`scripts/e2e-ssh-manager.mjs` 会用临时数据目录启动真实 Kite 客户端（WebView2 + CDP），走完启动器搜索 → 权限授权 → 新建连接 → 主机指纹确认 → 真实 SSH 终端 → 颜色 / 中文 / 备用屏幕 → 剪贴板 → SFTP 上传下载 → 远程编辑 → 新建 / 重命名 / 删除 → 跳板机 → 主题 / 字号 / 查找 → 导入导出 → `>ssh:` 命令 全链路：

```sh
KITE_E2E_HOST=<测试机地址> KITE_E2E_PASS=<测试密码> node scripts/e2e-ssh-manager.mjs
# 可选：KITE_BIN、SHOT_DIR、PLUGIN_SRC
```

## 已知边界

- 每个插件最多同时保持 8 个 SSH 会话（Kite 运行时限制），关闭标签页会主动关闭会话；插件窗口关闭时也会尽力以 `keepalive` 请求释放会话。
- 远程文件在线编辑限制 2 MB 以内文本；更大的文件或二进制文件请下载后使用本地工具处理。
- SFTP 批量下载到本地需要先在系统对话框选择保存目录（授权会记住并复用；失效时重新选择）。
