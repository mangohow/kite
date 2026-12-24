# 打包、上传与审核发布

## 打包（本地自检）

```sh
go run ./cmd/pluginpack -dir ./my-plugin -out ./dist
# 或使用官网下载的独立工具：pluginpack-windows-amd64.exe -dir .\my-plugin -out .\dist
```

输出 `<id>-<version>.zip`、大小、SHA-256 与包内文件列表。`pluginpack` 与官网后台上传调用同一套 `internal/pluginpkg` 规则；通过本地打包一般不会因格式被拒。

### 必须满足的规则

- zip 根目录直接包含 `plugin.json` 与 `index.html`，不能多套一层文件夹。
- zip ≤ 60 MB；单文件 ≤ 64 MB；解压总量 ≤ 200 MB；文件数 ≤ 5000；`plugin.json` ≤ 1 MB；图标 ≤ 128 KB。
- 只允许相对路径（`/` 分隔），拒绝 `..`、绝对路径、盘符、反斜杠、重复条目、符号链接、加密条目。
- 不允许以 `.` 开头的隐藏文件 / 目录（`.env`、`.git`、`.DS_Store`、`.install.json` 等）。
- `plugin.json` 声明的 `icon` 必须存在；PNG / JPEG / WebP 校验文件头。
- 打包自动跳过 `node_modules` 与隐藏文件；`vendor/` 会正常打入。

## 上传到官网（普通用户 → 管理员审核）

1. 打开官网（仓库内 `site/`；演示环境 `http://192.0.2.10:8090`）。
2. 注册 / 登录 → 顶栏「账号中心」`account.html`。
3. 在「发布插件 / 上传新版本」区域选择或拖入插件 zip，填写更新说明，点击「上传并提交审核」。
4. 后端校验并保存，版本进入 `pending`。同一 `id` 首次上传归当前账号所有；同一 `(id, version)` 只能提交一次。
5. 管理员在「管理后台」`admin.html` → 审核队列查看简介、权限、`plugin.json` 与更新说明，下载 zip 审查：
   - **通过**：后端生成 Ed25519 签名并立即公开到官网插件市场与 `registry.json`。
   - **拒绝**：必须填写原因，作者在「我的插件」中可见。
6. 作者在「我的插件」可查看每个版本状态、审核人、时间、下载次数与拒绝原因；`pending` / `rejected` 版本可自行删除（已通过 / 已撤回版本只能由管理员处理）。
7. 新版本：提升 `plugin.json` 的 `version`，重新打包上传即可；公开版本 = 已通过审核版本中语义化版本最高者。

接口等价操作（自动化 / 脚本，需要登录 Cookie 与 `X-Kite-Site: 1` 请求头）：

```sh
# 登录（保存 cookie）
curl -c cookie.txt -H "X-Kite-Site: 1" -H "Content-Type: application/json" \
  -d '{"login":"<用户名或邮箱>","password":"<密码>"}' "$SITE/api/auth/login"
# 上传插件 zip
curl -b cookie.txt -H "X-Kite-Site: 1" -F "file=@dist/my-plugin-0.1.0.zip" \
  -F "changelog=首个版本" "$SITE/api/plugins/upload"
# 我的插件
curl -b cookie.txt "$SITE/api/me/plugins"
```

管理员审核接口：`POST /api/admin/versions/{id}/approve|reject|yank|restore`（`reject` 需 `{reason}`）。

## 让用户安装插件

- 客户端「插件管理 → 插件市场」填写官网 `registry.json` 地址与公钥（管理后台「市场配置与审计」可复制，或 `GET /api/market/public-key`）→ 刷新市场 → 安装 / 更新 / 回滚。
- 离线 / 自托管：把 `<id>-<version>.zip` 拖入插件管理页安装，或把目录放入 `%APPDATA%\kite\plugins\<id>\` 并触发重载。

## 常见问题

| 现象 | 原因 / 处理 |
|---|---|
| `压缩包内路径不合法` | zip 多套了一层目录，或文件名含反斜杠 / 隐藏文件；用 `pluginpack` 重新打包 |
| `plugin.json 声明的 icon 文件不存在` | 图标路径写错或未打入 zip；路径需相对插件根目录 |
| 版本已被提交过（409） | 同一 `(id, version)` 不能重复；提升 `version` 重新打包 |
| 插件 id 被其他账号占用（403） | id 首次上传归上传者所有；更换唯一 id |
| 首次打开提示需要授权 | 在独立授权页逐项允许；改 `permissions` 会重新询问 |
| 插件内 API 返回 403 未声明权限 | 在 `plugin.json` 的 `permissions` 补对应 scope；或请求了宿主专属接口 |
| `>ns:` 列表为空但代码有数据 | 检查是否已授权、是否在 `onCommand` 同步注册、隐藏页首次执行是否读取到 storage |
| 页面无样式 / 字体缺失 | CSP 禁止外链 CDN；资源全部本地或内联 data URL |
