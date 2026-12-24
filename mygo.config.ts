import { defineConfig } from "mygo-cli";

// 自动更新（mygo.Updater）：
// - 公钥随安装包内置，更新包必须用对应的 Ed25519 私钥签名（`mygo keygen` 生成）；
// - 私有密钥不入库（update-keys/ 已 gitignore）；发布构建时设置
//   KITE_BUILD_UPDATES=1（读取 update-keys/mygo-update.key）或 MYGO_UPDATER_PRIVATE_KEY；
// - 普通本地 `mygo build` 不配置 updates，避免没有私钥的贡献者无法构建；
// - 更新源地址用 KITE_UPDATE_URL 覆盖（默认占位 https://kite.example.com/updates）。
const updaterEnabled = process.env.KITE_BUILD_UPDATES === "1" || !!process.env.MYGO_UPDATER_PRIVATE_KEY;
const updateURL = process.env.KITE_UPDATE_URL || "https://kite.example.com/updates";

// Windows 代码签名（可选）：KITE_WIN_SIGN_CMD 传入签名命令（%1 为待签文件路径），
// 或 KITE_WIN_CERTIFICATE 指定 .pfx（密码走 MYGO_WINDOWS_CERTIFICATE_PASSWORD）。
const winSignCmd = process.env.KITE_WIN_SIGN_CMD || "";
const winCertificate = process.env.KITE_WIN_CERTIFICATE || "";

export default defineConfig({
  name: "kite",
  slug: "kite",
  identifier: "com.example.kite",
  version: "0.17.0",
  publisher: "Kite",
  copyright: "© 2026 Kite",
  license: "MIT",
  icon: "resources/icon.png",
  // Go 主包（启动器 + 插件宿主 + 内嵌页面 / 出厂插件）位于 cmd/kite。
  main: "./cmd/kite",
  // `mygo dev` runs devCommand and loads devUrl; `mygo build` runs
  // buildCommand and embeds frontendDist into the app.
  devUrl: "http://localhost:5173",
  devCommand: "bun run dev:web",
  buildCommand: "bun run build:web",
  frontendDist: "dist",
  bindings: "src/mygo.ts",
  out: "build",
  windows: {
    displayName: "Kite",
    ...(winSignCmd ? { signCommand: winSignCmd } : {}),
    ...(winCertificate ? { certificate: winCertificate } : {}),
  },
  ...(updaterEnabled
    ? {
        updates: {
          publicKey: "CPd/bUCb+Cl5ZrGkF76Ay9uSyqZ6IhJKdB7Askd7wdU=",
          privateKey: process.env.MYGO_UPDATER_PRIVATE_KEY ? undefined : "update-keys/mygo-update.key",
          url: updateURL,
          changelog: "CHANGELOG.md",
          deltas: 3,
        },
      }
    : {}),
});
