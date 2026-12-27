#!/usr/bin/env node
// 把最新构建产物同步到静态官网（site/）：
//   - 复制 build/windows-amd64/kite-setup-<version>-amd64.exe → site/download/（移除旧版安装包副本）
//   - 更新各 HTML 里的应用版本号、安装包文件名、大小与 SHA-256
//   - 同步 AI 辅助插件开发页的下载资源（pluginpack / SKILL zip 由 scripts/build-site-assets.mjs 生成）
// 用法：node scripts/sync-site-release.mjs [--version 0.17.0] [--no-assets]
import fs from "node:fs";
import path from "node:path";
import crypto from "node:crypto";
import { spawnSync } from "node:child_process";

const root = path.resolve(path.dirname(new URL(import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, "$1")), "..");
const siteDir = path.join(root, "site");
const dlDir = path.join(siteDir, "download");
const buildDir = path.join(root, "build", "windows-amd64");
const argVerIdx = process.argv.indexOf("--version");
const version = argVerIdx >= 0 ? process.argv[argVerIdx + 1] : (() => {
  const cfg = fs.readFileSync(path.join(root, "mygo.config.ts"), "utf8");
  const m = cfg.match(/version:\s*"([^"]+)"/);
  return m ? m[1] : "";
})();
if (!/^\d+\.\d+\.\d+$/.test(version)) {
  console.error("无法确定版本号；请传 --version x.y.z");
  process.exit(1);
}

const installer = path.join(buildDir, `kite-setup-${version}-amd64.exe`);
if (!fs.existsSync(installer)) {
  console.error("找不到安装包：" + installer + "（先运行 ./node_modules/.bin/mygo build）");
  process.exit(1);
}
fs.mkdirSync(dlDir, { recursive: true });
const data = fs.readFileSync(installer);
const sha = crypto.createHash("sha256").update(data).digest("hex");
const size = data.length;
const sizeComma = size.toLocaleString("en-US");
const sizeMB = (size / 1048576).toFixed(1);

// 读取旧版本号（取站点首页当前值），用于全局替换
const idxPath = path.join(siteDir, "index.html");
let idx = fs.readFileSync(idxPath, "utf8").replace(/\r\n/g, "\n");
const verM = idx.match(/<strong>Kite ([\d.]+)<\/strong>/) || idx.match(/当前版本 v([\d.]+)/) || idx.match(/data-dl-version>v([\d.]+)/);
const oldVer = verM ? verM[1] : "";
const oldShaM = idx.match(/data-dl-sha[^>]*>([0-9a-f]{64})</);
const oldSha = oldShaM ? oldShaM[1] : "";
const oldSizeM = idx.match(/data-dl-size[^>]*>([\d,]+)\s*字节/);
const oldSize = oldSizeM ? oldSizeM[1] : "";

// 清理旧的安装包副本，复制新包
for (const f of fs.readdirSync(dlDir)) {
  if (/^kite-setup-.*\.exe$/i.test(f) && f !== path.basename(installer)) fs.rmSync(path.join(dlDir, f));
}
fs.copyFileSync(installer, path.join(dlDir, path.basename(installer)));

// 同步独立示例插件 SSH Manager 的 zip（若已用 pluginpack 构建到 dist/）
const distDir = path.join(root, "dist");
if (fs.existsSync(distDir)) {
  for (const f of fs.readdirSync(distDir)) {
    if (/^ssh-manager-.*\.zip$/i.test(f)) {
      fs.copyFileSync(path.join(distDir, f), path.join(dlDir, f));
    }
  }
}

// 生成下载资源（pluginpack + SKILL zip）
if (!process.argv.includes("--no-assets")) {
  const r = spawnSync(process.execPath, [path.join(root, "scripts", "build-site-assets.mjs")], { cwd: root, stdio: "inherit" });
  if (r.status !== 0) process.exit(r.status || 1);
}

const oldInstM = idx.match(/kite-setup-([\d.]+)-amd64\.exe/);
const oldInstName = oldInstM ? oldInstM[0] : "";
const newInstName = path.basename(installer);
let changed = 0;
for (const f of fs.readdirSync(siteDir)) {
  if (!f.endsWith(".html")) continue;
  const fp = path.join(siteDir, f);
  let t = fs.readFileSync(fp, "utf8").replace(/\r\n/g, "\n");
  const before = t;
  if (oldVer && oldVer !== version) t = t.split(oldVer).join(version);
  if (oldInstName && oldInstName !== newInstName) t = t.split(oldInstName).join(newInstName);
  // 安装包旧版本名（页面其它引用）
  t = t.replace(/kite-setup-[\d.]+-amd64\.exe/g, newInstName);
  if (oldSha && oldSha !== sha) t = t.split(oldSha).join(sha);
  if (oldSize && oldSize !== sizeComma) t = t.split(oldSize).join(sizeComma);
  // 体积：所有「字节（约 X MB）」与「安装包 X MB」统一为当前值
  t = t.replace(/字节（约\s*[\d.]+\s*MB）/g, `字节（约 ${sizeMB} MB）`);
  t = t.replace(/(安装包\s*)[\d.]+(\s*MB)/g, `$1${sizeMB}$2`);
  t = t.replace(/(约\s*)[\d.]+(\s*MB)/g, `$1${sizeMB}$2`);
  t = t.replace(/<b>[\d.]+<em>MB<\/em><\/b>/g, `<b>${sizeMB}<em>MB</em></b>`);
  // 兜底：任何 64 位十六进制旧安装包哈希（仅替换 data-dl-sha / SHA-256 展示处）
  t = t.replace(/(data-dl-sha[^>]*>)[0-9a-f]{64}(<)/g, `$1${sha}$2`);
  t = t.replace(/(SHA-256 · )([0-9a-f]{64})/g, `$1${sha}`);
  if (t !== before) { fs.writeFileSync(fp, t); changed++; }
}
console.log(`已同步版本 ${version}：${path.basename(installer)}（${sizeComma} 字节，约 ${sizeMB} MB）`);
console.log("SHA-256:", sha);
console.log(`更新 HTML 文件数：${changed}；旧版本 ${oldVer || "?"} → ${version}`);
console.log("请运行 node tools/check-links.mjs（或临时链接检查）确认站点资源与锚点完整。");
