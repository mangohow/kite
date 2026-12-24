#!/usr/bin/env node
// 启动器本体窗口 e2e 冒烟（真实 WebView2 + 远程调试端口）：
//   - 以临时 KITE_DATA_DIR 启动构建好的 kite 可执行文件，再启动第二个实例触发首实例显示启动器；
//   - 通过 CDP 驱动真实启动器页面：首页分区、搜索「hello」并回车执行、`>` 命令补全（含 clip / win 内置命令）、
//     `>clip:` / `>win:` 结果面板渲染、无页面 JS 异常。
//
// 用法：
//   KITE_BIN=E:/go_projects/kite/build/windows-amd64/kite.exe node scripts/e2e-launcher.mjs
// 未设置 KITE_BIN 时默认 build/windows-amd64/kite.exe（Windows）或 build/kite.exe。
// 仅支持 Windows 原生桌面会话（需要 WebView2 运行时；GitHub windows-latest 自带）。
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import net from "node:net";
import { spawn, spawnSync } from "node:child_process";

const isWin = process.platform === "win32";
if (!isWin && process.env.KITE_FORCE_LAUNCHER_E2E !== "1") {
  console.log("skip: 启动器本体窗口 e2e 需要 Windows + WebView2 桌面环境（设置 KITE_FORCE_LAUNCHER_E2E=1 可强制尝试）");
  process.exit(0);
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const bin = process.env.KITE_BIN || (isWin ? "build/windows-amd64/kite.exe" : "build/kite.exe");
if (!fs.existsSync(bin)) {
  console.error("FAIL: KITE_BIN 不存在：" + bin);
  process.exit(1);
}
// 复制到独立可执行路径，避免与正在运行的生产实例共用单实例锁 / 调试端口。
const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), "kite-launcher-e2e-"));
const exeCopy = path.join(dataDir, "kite-e2e-under-test.exe");
fs.copyFileSync(bin, exeCopy);
const userData = path.join(dataDir, "webview2");
const logPath = path.join(dataDir, "kite.log");

function freePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.on("error", reject);
    srv.listen(0, "127.0.0.1", () => {
      const port = srv.address().port;
      srv.close(() => resolve(port));
    });
  });
}

function killTree(pid) {
  if (!pid) return;
  try {
    if (isWin) spawnSync("taskkill", ["/F", "/T", "/PID", String(pid)], { stdio: "ignore" });
    else process.kill(pid, "SIGKILL");
  } catch {}
}

const envBase = {
  ...process.env,
  KITE_DATA_DIR: dataDir,
  KITE_EVERYTHING_BUNDLED: "0",
  KITE_DISABLE_CLIPBOARD_HISTORY: "1",
  WEBVIEW2_USER_DATA_FOLDER: userData,
};

let child = null;
let second = null;
const children = [];
const cdp = `http://127.0.0.1:${await freePort()}`;
let checks = 0;
function pass(msg) { checks++; console.log("PASS " + msg); }
function assert(cond, msg) { if (!cond) throw new Error("ASSERT: " + msg); }

async function connect(target) {
  const ws = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((res, rej) => { ws.onopen = res; ws.onerror = () => rej(new Error("CDP connect failed")); });
  let seq = 0; const pend = new Map(); const events = [];
  ws.onmessage = (ev) => {
    const m = JSON.parse(ev.data);
    if (m.id) { const r = pend.get(m.id); pend.delete(m.id); if (r) r(m); }
    else events.push(m);
  };
  const send = (method, params = {}) => new Promise((resolve, reject) => {
    const id = ++seq;
    pend.set(id, (m) => (m.error ? reject(new Error(m.error.message)) : resolve(m.result)));
    ws.send(JSON.stringify({ id, method, params }));
  });
  const ev = async (expression) => {
    const r = await send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) throw new Error("eval: " + (r.exceptionDetails.exception?.description || r.exceptionDetails.text));
    return r.result?.value;
  };
  await send("Runtime.enable");
  return { ws, send, ev, events, close: () => { try { ws.close(); } catch {} } };
}

async function waitFor(fn, ms, label) {
  const t0 = Date.now(); let last;
  while (Date.now() - t0 < ms) {
    try { last = await fn(); if (last) return last; } catch (e) { last = String(e); }
    await sleep(150);
  }
  throw new Error("timeout: " + label + " last=" + JSON.stringify(last));
}

let page = null;
try {
  const logFd = fs.openSync(logPath, "w");
  const env = {
    ...envBase,
    WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS: `--no-sandbox --remote-debugging-port=${new URL(cdp).port} --remote-allow-origins=*`,
  };
  child = spawn(exeCopy, [], { env, stdio: ["ignore", logFd, logFd] });
  children.push(child);

  // 等 CDP 端口与启动器页面
  let target = null;
  for (let i = 0; i < 120; i++) {
    try {
      const list = await (await fetch(cdp + "/json")).json();
      target = list.find((t) => t.type === "page" && (String(t.url).includes("mygo.localhost") || String(t.title).includes("Kite")));
      if (target) break;
    } catch {}
    await sleep(200);
  }
  if (!target) {
    const log = fs.existsSync(logPath) ? fs.readFileSync(logPath, "utf8") : "";
    throw new Error("启动器窗口未就绪（无 CDP 目标）。日志：\n" + log.slice(-1200));
  }
  page = await connect(target);
  await waitFor(() => page.ev(`!!document.querySelector("#q") && !!document.querySelector("#home")`), 10000, "launcher page ready");
  pass("启动器本体页面加载完成（#q / #home 就绪）");

  // 第二个实例触发首实例显示启动器（OnSecondInstance → showLauncher）
  second = spawn(exeCopy, [], { env, stdio: "ignore" });
  children.push(second);
  await sleep(700);
  const shown = await page.ev(`(() => { const home = document.querySelector("#home"); const r = home.getBoundingClientRect(); return { hidden: home.hidden, w: Math.round(r.width), vis: document.visibilityState }; })()`);
  assert(shown.hidden === false && shown.w > 0, "home should be visible after second instance: " + JSON.stringify(shown));
  pass("第二个实例唤起首实例启动器窗口");

  // 首页工具与插件分区
  const homeInfo = await page.ev(`({
    tools: document.querySelectorAll("#tilesTools .tile").length,
    recent: !!document.querySelector("#secRecent"),
    frequentHidden: document.querySelector("#secFrequent").hidden,
    footer: document.querySelector(".brandline").textContent.trim(),
    titles: [...document.querySelectorAll("#tilesTools .tile-tx")].map(e => e.textContent),
  })`);
  assert(homeInfo.tools >= 5 && homeInfo.recent === false && homeInfo.frequentHidden === true, "home sections: " + JSON.stringify(homeInfo));
  assert(homeInfo.titles.some((t) => t.includes("设置")), "builtin settings tile missing: " + JSON.stringify(homeInfo.titles));
  assert(/KITE/i.test(homeInfo.footer), "brandline missing: " + homeInfo.footer);
  pass(`首页分区渲染（${homeInfo.tools} 个工具/插件图标，常用区空时隐藏，无旧「最近使用」区）`);

  // 搜索 hello 并回车执行
  const type = async (v) => page.ev(`(() => { const el = document.querySelector("#q"); el.focus(); Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set.call(el, ${JSON.stringify(v)}); el.dispatchEvent(new Event("input", { bubbles: true })); return true; })()`);
  const enter = async () => page.ev(`(() => { const el = document.querySelector("#q"); el.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true })); return true; })()`);
  await type("hello");
  await waitFor(() => page.ev(`document.querySelectorAll("#results .item").length >= 1 && document.querySelector("#results .item .title").textContent.includes("Hello Kite")`), 5000, "search hello");
  await enter();
  await waitFor(() => page.ev(`!document.querySelector("#result").hidden && document.querySelector("#result").textContent.includes("Hello from Go")`), 5000, "run hello");
  pass("搜索 hello → Enter 执行 → 结果显示 Hello from Go");

  // `>` 补全：内置 clip / win 命令出现
  await type(">");
  await waitFor(() => page.ev(`!document.querySelector("#cmdPanel").hidden && document.querySelectorAll("#cmdPanel .cmd-item").length >= 4`), 5000, "cmd complete");
  const cands = await page.ev(`[...document.querySelectorAll("#cmdPanel .cmd-item")].map(e => e.innerText.replace(/\\s+/g, " "))`);
  assert(cands.some((t) => t.includes("clip") && t.includes("剪贴板历史")), "clip command candidate missing: " + JSON.stringify(cands));
  assert(cands.some((t) => t.includes("win") && t.includes("切换窗口")), "win command candidate missing: " + JSON.stringify(cands));
  pass("`>` 命令补全包含内置 >clip: 剪贴板历史 与 >win: 切换窗口");

  // `>clip:` 结果面板
  await type(">clip:");
  await waitFor(() => page.ev(`!document.querySelector("#cmdPanel").hidden && document.querySelector("#cmdPanel").innerText.includes("剪贴板历史")`), 5000, "clip panel");
  const clipText = await page.ev(`document.querySelector("#cmdPanel").innerText.replace(/\\s+/g, " ")`);
  assert(clipText.includes(">clip:"), "clip panel missing namespace header: " + clipText);
  pass(">clip: 命令面板渲染（" + clipText.slice(0, 50) + "…）");

  // `>win:` 结果面板（Windows 上应列出可见顶层窗口或空态提示，不报错）
  await type(">win:");
  await waitFor(() => page.ev(`!document.querySelector("#cmdPanel").hidden && document.querySelector("#cmdPanel").innerText.includes("切换窗口")`), 5000, "win panel");
  await sleep(400);
  const winText = await page.ev(`document.querySelector("#cmdPanel").innerText.replace(/\\s+/g, " ")`);
  assert(winText.includes(">win:"), "win panel missing header: " + winText);
  pass(">win: 命令面板渲染（" + winText.slice(0, 60) + "…）");

  const exceptions = page.events.filter((e) => e.method === "Runtime.exceptionThrown");
  assert(exceptions.length === 0, "page exceptions: " + JSON.stringify(exceptions).slice(0, 400));
  pass("页面无 JS 未捕获异常");
  console.log(`LAUNCHER_E2E_OK (${checks} checks)`);
} catch (e) {
  console.error("FAIL:", e.message);
  try {
    if (page) {
      const log = fs.existsSync(logPath) ? fs.readFileSync(logPath, "utf8") : "";
      console.error("--- kite log tail ---\n" + log.slice(-1200));
    }
  } catch {}
  process.exitCode = 1;
} finally {
  try { if (page) page.close(); } catch {}
  for (const c of children) killTree(c.pid);
  await sleep(300);
  try { fs.rmSync(dataDir, { recursive: true, force: true }); } catch {}
}
