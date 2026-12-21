# Kite 插件市场（静态分发）

Kite 的插件市场是**纯静态**的：一份 `registry.json` 加上各个插件的 zip 包，放在任何能通过 HTTPS 访问的地方（GitHub Pages、对象存储、CDN、内网静态服务器）即可。

## registry.json 格式

```json
{
  "plugins": [
    {
      "id": "my-plugin",
      "name": "My Plugin",
      "version": "1.0.0",
      "description": "…",
      "author": "you",
      "permissions": ["clipboard"],
      "minAppVersion": "0.5.0",
      "downloadUrl": "https://example.com/kite-market/my-plugin-1.0.0.zip",
      "sha256": "<zip 的 sha256，64 位小写十六进制>",
      "signature": "<对 \"<id>\\n<version>\\n<sha256>\" 的 Ed25519 签名 base64>"
    }
  ]
}
```

- `sha256` 与 `signature` **必填**：Kite 安装市场包前先验签（用「插件管理 → 发布者签名公钥」里的公钥）再校验 zip 摘要。
- `minAppVersion` 可选：高于当前 Kite 版本时管理页提示不兼容并禁用安装。
- 下载地址可以是绝对 URL，也可以是相对 `registry.json` 的路径（Kite 按 `downloadUrl` 字面值请求，建议直接写完整 URL）。

## 发布流程（GitHub Actions）

1. 生成一对 Ed25519 密钥（只需一次）：

   ```sh
   go run ./cmd/kitesign keygen
   # 输出 PRIVATE_KEY（保密）与 PUBLIC_KEY（公开）
   ```

2. 在仓库 Settings → Secrets 添加 `KITESIGN_KEY`（值为 `PRIVATE_KEY`）；可选 Variables 添加 `MARKET_BASE_URL`（zip 下载地址前缀，例如 `https://your-name.github.io/kite-market`）。

3. 运行 workflow `.github/workflows/market.yml`（或推送 `market-v*` 标签）。产物 `kite-market` artifact 包含：
   - `registry.json`
   - `<id>-<version>.zip`（每个出厂插件的包）

4. 把产物上传到静态托管。用户侧：
   - 在「插件管理 → 插件市场」填入 `registry.json` 的地址并保存；
   - 在「发布者签名公钥」填入 `PUBLIC_KEY` 并保存；
   - 点「刷新市场」即可看到安装 / 更新提示，支持单插件更新与「全部更新」。

## 本地构建（不经 Actions）

```sh
# 生成未签名 registry（仅本地预览，Kite 会拒绝安装）
go run ./cmd/marketbuild -plugins cmd/kite/plugins -out dist-market -base-url http://127.0.0.1:8080

# 生成带签名 registry
go run ./cmd/marketbuild -plugins cmd/kite/plugins -out dist-market -base-url https://example.com/kite-market -key "$KITESIGN_KEY"
```

`market/registry.example.json` 是一份格式示例。

## 版本与回滚

- 管理页把市场版本与已安装版本按 semver 比较：市场更高 → 显示「更新到 vX」；相同或更低 → 显示「已安装」。
- 每次市场升级 / 上传 zip 覆盖安装 / 回滚前，旧版本会备份到 `%APPDATA%\kite\plugin-backups\<id>\<version>\`（每个插件保留最近 3 份）；管理页「回滚」可切换回上一版本，再次回滚可切回来。
- 插件目录内的 `.install.json` 记录安装来源（`market` / `upload` / `bundled` / `manual`），管理页会展示。
