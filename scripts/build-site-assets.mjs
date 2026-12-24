#!/usr/bin/env node
// 生成官网下载资源：
//   - site/download/pluginpack-windows-amd64.exe（由 cmd/pluginpack 交叉编译）
//   - site/download/kite-plugin-dev-skill.zip（打包 skills/kite-plugin-dev/，解压得到 kite-plugin-dev/）
// 用法：node scripts/build-site-assets.mjs [--skip-pluginpack]
import fs from "node:fs";
import path from "node:path";
import zlib from "node:zlib";
import { spawnSync } from "node:child_process";

const root = path.resolve(path.dirname(new URL(import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, "$1")), "..");
const outDir = path.join(root, "site", "download");
fs.mkdirSync(outDir, { recursive: true });

// ---------- 最小 zip 写入器（Deflate，无第三方依赖） ----------
const crcTable = (() => {
  const t = new Uint32Array(256);
  for (let n = 0; n < 256; n++) {
    let c = n;
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    t[n] = c >>> 0;
  }
  return t;
})();
function crc32(buf) {
  let c = 0xffffffff;
  for (let i = 0; i < buf.length; i++) c = crcTable[(c ^ buf[i]) & 0xff] ^ (c >>> 8);
  return (c ^ 0xffffffff) >>> 0;
}
function listFiles(dir, base = "") {
  const out = [];
  for (const name of fs.readdirSync(dir).sort()) {
    if (name === ".DS_Store" || name.startsWith(".")) continue;
    const abs = path.join(dir, name);
    const rel = base ? base + "/" + name : name;
    const st = fs.statSync(abs);
    if (st.isDirectory()) out.push(...listFiles(abs, rel));
    else if (st.isFile()) out.push({ abs, rel });
  }
  return out;
}
function writeZip(zipPath, entries) {
  // entries: [{ name, data }]
  const localParts = [];
  const centralParts = [];
  let offset = 0;
  for (const e of entries) {
    const nameBuf = Buffer.from(e.name, "utf8");
    const data = Buffer.isBuffer(e.data) ? e.data : Buffer.from(e.data);
    const comp = zlib.deflateRawSync(data, { level: 9 });
    const crc = crc32(data);
    const useDeflate = comp.length < data.length;
    const body = useDeflate ? comp : data;
    const method = useDeflate ? 8 : 0;
    const local = Buffer.alloc(30);
    local.writeUInt32LE(0x04034b50, 0);
    local.writeUInt16LE(20, 4); // version needed
    local.writeUInt16LE(0x0800, 6); // UTF-8 names
    local.writeUInt16LE(method, 8);
    local.writeUInt16LE(0, 10); // time
    local.writeUInt16LE(0x21, 12); // date 1980-01-01
    local.writeUInt32LE(crc, 14);
    local.writeUInt32LE(body.length, 18);
    local.writeUInt32LE(data.length, 22);
    local.writeUInt16LE(nameBuf.length, 26);
    local.writeUInt16LE(0, 28);
    localParts.push(local, nameBuf, body);

    const central = Buffer.alloc(46);
    central.writeUInt32LE(0x02014b50, 0);
    central.writeUInt16LE(0x031e, 4); // made by UNIX, v3.0
    central.writeUInt16LE(20, 6);
    central.writeUInt16LE(0x0800, 8);
    central.writeUInt16LE(method, 10);
    central.writeUInt16LE(0, 12);
    central.writeUInt16LE(0x21, 14);
    central.writeUInt32LE(crc, 16);
    central.writeUInt32LE(body.length, 20);
    central.writeUInt32LE(data.length, 24);
    central.writeUInt16LE(nameBuf.length, 28);
    central.writeUInt16LE(0, 30);
    central.writeUInt16LE(0, 32);
    central.writeUInt16LE(0, 34);
    central.writeUInt16LE(0, 36);
    central.writeUInt32LE(((0o100644) << 16) >>> 0, 38); // regular file 0644
    central.writeUInt32LE(offset, 42);
    centralParts.push(central, nameBuf);
    offset += local.length + nameBuf.length + body.length;
  }
  const centralSize = centralParts.reduce((a, b) => a + b.length, 0);
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0);
  end.writeUInt16LE(0, 4);
  end.writeUInt16LE(0, 6);
  end.writeUInt16LE(entries.length, 8);
  end.writeUInt16LE(entries.length, 10);
  end.writeUInt32LE(centralSize, 12);
  end.writeUInt32LE(offset, 16);
  end.writeUInt16LE(0, 20);
  fs.writeFileSync(zipPath, Buffer.concat([...localParts, ...centralParts, end]));
}

// ---------- 1) pluginpack Windows x64 ----------
if (!process.argv.includes("--skip-pluginpack")) {
  const exeOut = path.join(outDir, "pluginpack-windows-amd64.exe");
  const r = spawnSync("go", ["build", "-trimpath", "-ldflags", "-s -w", "-o", exeOut, "./cmd/pluginpack"], {
    cwd: root,
    env: { ...process.env, CGO_ENABLED: "0", GOOS: "windows", GOARCH: "amd64" },
    stdio: "inherit",
  });
  if (r.status !== 0) {
    console.error("pluginpack 构建失败");
    process.exit(1);
  }
  console.log("pluginpack:", exeOut, (fs.statSync(exeOut).size / 1024).toFixed(0) + " KB");
}

// ---------- 2) kite-plugin-dev SKILL zip ----------
const skillDir = path.join(root, "skills", "kite-plugin-dev");
const entries = listFiles(skillDir, "kite-plugin-dev").map(({ abs, rel }) => ({ name: rel, data: fs.readFileSync(abs) }));
const zipPath = path.join(outDir, "kite-plugin-dev-skill.zip");
writeZip(zipPath, entries);
console.log("skill zip:", zipPath, entries.length + " files,", (fs.statSync(zipPath).size / 1024).toFixed(1) + " KB");

// 简单校验 zip 可被标准工具读取（Node 无内置 unzip；检查 local header 魔数）
const buf = fs.readFileSync(zipPath);
if (buf.readUInt32LE(0) !== 0x04034b50) {
  console.error("生成的 skill zip 无效");
  process.exit(1);
}
