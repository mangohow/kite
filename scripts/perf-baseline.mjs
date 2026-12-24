#!/usr/bin/env node
// 启动器性能基线：冷启动到页面可交互耗时 + 空闲 3 秒的进程树内存 / CPU。
// 用法：KITE_BIN=build/windows-amd64/kite.exe node scripts/perf-baseline.mjs [--json out.json]
// 会在临时 KITE_DATA_DIR 中启动真实构建（WebView2），测量完成后关闭并清理。
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import net from "node:net";
import { spawn, spawnSync } from "node:child_process";

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const isWin = process.platform === "win32";
const bin = process.env.KITE_BIN || (isWin ? "build/windows-amd64/kite.exe" : "build/kite.exe");
const jsonIdx = process.argv.indexOf("--json");
const jsonOut = jsonIdx >= 0 ? process.argv[jsonIdx + 1] : "";
if (!fs.existsSync(bin)) {
  console.error("FAIL: KITE_BIN 不存在：" + bin);
  process.exit(1);
}
if (!isWin) {
  console.log("skip: 性能基线脚本目前面向 Windows（WebView2 + 进程树统计）");
  process.exit(0);
}

const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), "kite-perf-"));
const exeCopy = path.join(dataDir, "kite-perf-under-test.exe");
fs.copyFileSync(bin, exeCopy);
const userData = path.join(dataDir, "webview2");
const logPath = path.join(dataDir, "kite.log");
const port = await new Promise((resolve, reject) => {
  const srv = net.createServer();
  srv.on("error", reject);
  srv.listen(0, "127.0.0.1", () => { const p = srv.address().port; srv.close(() => resolve(p)); });
});
const cdp = `http://127.0.0.1:${port}`;
const env = {
  ...process.env,
  KITE_DATA_DIR: dataDir,
  KITE_EVERYTHING_BUNDLED: "0",
  KITE_DISABLE_CLIPBOARD_HISTORY: "1",
  WEBVIEW2_USER_DATA_FOLDER: userData,
  WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS: `--no-sandbox --remote-debugging-port=${port} --remote-allow-origins=*`,
};
let child = null, second = null;
function killTree(pid) {
  try { if (pid) spawnSync("taskkill", ["/F", "/T", "/PID", String(pid)], { stdio: "ignore" }); } catch {}
}
function treeStats(rootPid) {
  const ps = [
    "$ErrorActionPreference='SilentlyContinue'",
    "$root = [int]$env:KITE_PERF_PID",
    "$procs = @(Get-CimInstance Win32_Process)",
    "$ids = @($root)",
    "$changed = $true",
    "while ($changed) {",
    "  $changed = $false",
    "  foreach ($p in $procs) {",
    "    if (($ids -contains $p.ParentProcessId) -and -not ($ids -contains $p.ProcessId)) { $ids += $p.ProcessId; $changed = $true }",
    "  }",
    "}",
    "$rows = @($procs | Where-Object { $ids -contains $_.ProcessId } | ForEach-Object {",
    "  [pscustomobject]@{ pid = [int]$_.ProcessId; name = $_.Name; ws = [int64]$_.WorkingSetSize; cpu = ([int64]$_.UserModeTime + [int64]$_.KernelModeTime) }",
    "})",
    "$rows | ConvertTo-Json -Compress",
  ].join("\n");
  const r = spawnSync("powershell.exe", ["-NoProfile", "-NonInteractive", "-Command", ps], {
    env: { ...process.env, KITE_PERF_PID: String(rootPid) }, encoding: "utf8", timeout: 15000,
  });
  try {
    const parsed = JSON.parse((r.stdout || "").trim() || "[]");
    const rows = Array.isArray(parsed) ? parsed : [parsed];
    return {
      rows,
      wsMB: rows.reduce((a, x) => a + x.ws, 0) / 1048576,
      cpuSec: rows.reduce((a, x) => a + x.cpu, 0) / 1e7,
      count: rows.length,
    };
  } catch {
    return { rows: [], wsMB: 0, cpuSec: 0, count: 0 };
  }
}

try {
  const logFd = fs.openSync(logPath, "w");
  const t0 = performance.now();
  child = spawn(exeCopy, [], { env, stdio: ["ignore", logFd, logFd] });
  let target = null;
  for (let i = 0; i < 300; i++) {
    try {
      const list = await (await fetch(cdp + "/json")).json();
      target = list.find((t) => t.type === "page" && (String(t.url).includes("mygo.localhost") || String(t.title).includes("Kite")));
      if (target) break;
    } catch {}
    await sleep(25);
  }
  if (!target) throw new Error("CDP target timeout");
  const ws = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((res, rej) => { ws.onopen = res; ws.onerror = () => rej(new Error("ws fail")); });
  let seq = 0; const pend = new Map();
  ws.onmessage = (ev) => { const m = JSON.parse(ev.data); if (m.id) { const r = pend.get(m.id); pend.delete(m.id); if (r) r(m); } };
  const send = (method, params = {}) => new Promise((resolve) => { const id = ++seq; pend.set(id, resolve); ws.send(JSON.stringify({ id, method, params })); });
  const ev = async (expression) => (await send("Runtime.evaluate", { expression, returnByValue: true })).result?.result?.value;
  await send("Runtime.enable");
  let interactiveMs = 0;
  while (performance.now() - t0 < 30000) {
    if (await ev(`!!document.querySelector("#q") && document.readyState === "complete"`)) { interactiveMs = Math.round(performance.now() - t0); break; }
    await sleep(20);
  }
  ws.close();
  if (!interactiveMs) throw new Error("page not interactive in 30s");

  second = spawn(exeCopy, [], { env, stdio: "ignore" });
  await sleep(4500);
  const s1 = treeStats(child.pid);
  const tA = performance.now();
  await sleep(3000);
  const s2 = treeStats(child.pid);
  const wall = (performance.now() - tA) / 1000;
  const idleCpuPct = ((s2.cpuSec - s1.cpuSec) / wall) * 100;
  const nav = {
    coldStartMs: interactiveMs,
    idleMemoryMB: Math.round(s2.wsMB * 10) / 10,
    idleCpuPct: Math.round(idleCpuPct * 100) / 100,
    processCount: s2.count,
    processes: s2.rows,
    wallSec: Math.round(wall * 10) / 10,
  };
  console.log(`冷启动到可交互: ${nav.coldStartMs} ms（目标 < 100 ms 为页面壳层参考，WebView2 冷启动另计）`);
  console.log(`空闲内存（进程树 ${nav.processCount} 个进程）: ${nav.idleMemoryMB} MB`);
  console.log(`空闲 CPU（${nav.wallSec}s 窗口）: ${nav.idleCpuPct}%`);
  if (jsonOut) { fs.writeFileSync(jsonOut, JSON.stringify(nav, null, 2) + "\n"); console.log("已写入 " + jsonOut); }
} catch (e) {
  console.error("FAIL:", e.message);
  try { console.error(fs.readFileSync(logPath, "utf8").slice(-1000)); } catch {}
  process.exitCode = 1;
} finally {
  killTree(child && child.pid);
  killTree(second && second.pid);
  await sleep(300);
  try { fs.rmSync(dataDir, { recursive: true, force: true }); } catch {}
}
