#!/usr/bin/env node
// Kite 前端 e2e 冒烟：`kite --serve` 无界面模式 + 无头 Chrome（CDP，原生 WebSocket，无第三方依赖）
//
// 用法：
//   node scripts/e2e-smoke.mjs
// 环境变量：
//   KITE_BIN     kite 可执行文件路径（默认在仓库根找 kite / kite.exe）
//   CHROME_PATH  Chrome / Chromium 路径（默认自动探测）
//
// 覆盖链路（全部在临时数据目录里，互不污染）：
//   1. kite plugin new 生成两个插件骨架并被 --serve 加载
//   2. 管理页正常渲染已安装插件（含脚手架插件）
//   3. 授权页走「允许」按钮 → 授权状态变为 approved
//   4. 宿主写入插件设置 → 插件页读到新值
//   5. 插件页保存 KV → 通过插件 token 回读一致
//   6. 两个插件的 localStorage 相互隔离（独立 origin）
//   7. 设置页正常渲染快捷键；外观页不透明度滑块填充与滑块对齐
//   8. 设置页「文件搜索」：保存索引目录 → 通道检测 → 测试搜索命中（最小索引来源）
//   9. 设置页「后台任务」：空状态与宿主接口 / 插件 token 403
//  10. 设置页「大模型」：添加模型（本地 mock 上游）→ 测试连接 → 保存进列表 → Key 不回显
//  11. 插件 token 不能访问大模型 / 文件设置 / 任务管理接口、未声明权限的插件不能调用 chat / storage / schedule / commands
import { spawn, spawnSync } from "node:child_process";
import fs from "node:fs";
import http from "node:http";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import process from "node:process";
import { setTimeout as sleep } from "node:timers/promises";
import { fileURLToPath } from "node:url";

const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

function fail(msg) {
  console.error("FAIL  " + msg);
}

function findKiteBin() {
  const cands = [
    process.env.KITE_BIN,
    path.join(ROOT, "kite"),
    path.join(ROOT, "kite.exe"),
    path.join(ROOT, "kite-e2e"),
  ].filter(Boolean);
  for (const c of cands) {
    if (fs.existsSync(c)) return c;
  }
  throw new Error("找不到 kite 可执行文件，请先构建（go build -o kite ./cmd/kite）或设置 KITE_BIN");
}

function findChrome() {
  if (process.env.CHROME_PATH && fs.existsSync(process.env.CHROME_PATH)) {
    return process.env.CHROME_PATH;
  }
  const cands = [];
  if (process.platform === "win32") {
    const pf = process.env.ProgramFiles || "C:\\Program Files";
    const pf86 = process.env["ProgramFiles(x86)"] || "C:\\Program Files (x86)";
    cands.push(
      path.join(pf, "Google", "Chrome", "Application", "chrome.exe"),
      path.join(pf86, "Google", "Chrome", "Application", "chrome.exe"),
      path.join(pf86, "Microsoft", "Edge", "Application", "msedge.exe"),
      path.join(pf, "Microsoft", "Edge", "Application", "msedge.exe"),
    );
  } else if (process.platform === "darwin") {
    cands.push(
      "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
      "/Applications/Chromium.app/Contents/MacOS/Chromium",
    );
  } else {
    cands.push(
      "/usr/bin/google-chrome",
      "/usr/bin/google-chrome-stable",
      "/usr/bin/chromium",
      "/usr/bin/chromium-browser",
      "/snap/bin/chromium",
    );
  }
  for (const c of cands) {
    if (fs.existsSync(c)) return c;
  }
  const names =
    process.platform === "win32"
      ? ["chrome.exe", "msedge.exe"]
      : ["google-chrome", "chromium", "chromium-browser"];
  for (const n of names) {
    const r = spawnSync(process.platform === "win32" ? "where" : "which", [n], { encoding: "utf8" });
    if (r.status === 0 && r.stdout.trim()) {
      return r.stdout.split(/\r?\n/)[0].trim();
    }
  }
  throw new Error("找不到 Chrome / Chromium，请设置 CHROME_PATH");
}

function freePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.once("error", reject);
    srv.listen(0, "127.0.0.1", () => {
      const port = srv.address().port;
      srv.close(() => resolve(port));
    });
  });
}

async function waitFor(getter, pred, timeout, label) {
  const start = Date.now();
  let last;
  let lastErr;
  while (Date.now() - start < timeout) {
    try {
      last = await getter();
      if (pred(last)) return last;
    } catch (e) {
      lastErr = e;
    }
    await sleep(80);
  }
  throw new Error(
    `等待超时：${label}${lastErr ? "（" + lastErr.message + "）" : ""}，最后值：${JSON.stringify(last)}`,
  );
}

async function httpJSON(url, { method = "GET", token, body } = {}) {
  const headers = {};
  if (token) headers["X-Kite-Token"] = token;
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const res = await fetch(url, {
    method,
    headers,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  });
  let data = null;
  try {
    data = await res.json();
  } catch {}
  return { status: res.status, data };
}

// ---------- 极简 CDP 客户端（基于 Node 内置 WebSocket + fetch） ----------
async function connectCDP(wsUrl) {
  const ws = new WebSocket(wsUrl);
  await new Promise((resolve, reject) => {
    ws.addEventListener("open", resolve, { once: true });
    ws.addEventListener("error", () => reject(new Error("CDP WebSocket 连接失败")), { once: true });
  });
  let seq = 0;
  const pending = new Map();
  const listeners = new Set();
  ws.addEventListener("message", (ev) => {
    let msg;
    try {
      msg = JSON.parse(ev.data);
    } catch {
      return;
    }
    if (msg.id && pending.has(msg.id)) {
      const { resolve, reject } = pending.get(msg.id);
      pending.delete(msg.id);
      if (msg.error) reject(new Error(msg.error.message || JSON.stringify(msg.error)));
      else resolve(msg.result);
    } else {
      for (const fn of listeners) fn(msg);
    }
  });
  return {
    send(method, params = {}, sessionId) {
      const id = ++seq;
      return new Promise((resolve, reject) => {
        pending.set(id, { resolve, reject });
        const payload = { id, method, params };
        if (sessionId) payload.sessionId = sessionId;
        ws.send(JSON.stringify(payload));
      });
    },
    on(fn) {
      listeners.add(fn);
    },
    close() {
      try {
        ws.close();
      } catch {}
    },
  };
}

async function attachPage(browser, pageErrors) {
  const { targetId } = await browser.send("Target.createTarget", { url: "about:blank" });
  const { sessionId } = await browser.send("Target.attachToTarget", { targetId, flatten: true });
  const send = (method, params) => browser.send(method, params, sessionId);
  await send("Page.enable", {});
  await send("Runtime.enable", {});
  browser.on((msg) => {
    if (msg.sessionId !== sessionId) return;
    if (msg.method === "Runtime.exceptionThrown") {
      const d = msg.params?.exceptionDetails;
      pageErrors.push(d?.exception?.description || d?.text || "未知异常");
    }
  });
  const page = {
    async eval(expr) {
      const r = await send("Runtime.evaluate", { expression: expr, awaitPromise: true, returnByValue: true });
      if (r.exceptionDetails) {
        throw new Error(
          "页面脚本异常: " + (r.exceptionDetails.exception?.description || r.exceptionDetails.text),
        );
      }
      return r.result?.value;
    },
    async goto(url) {
      await send("Page.navigate", { url });
      await waitFor(
        () => page.eval("document.readyState"),
        (v) => v === "complete",
        15000,
        "页面加载 " + url,
      );
    },
    async waitFor(expr, timeout = 8000, label = expr) {
      return waitFor(() => page.eval(expr), (v) => !!v, timeout, label);
    },
  };
  return page;
}

function tokenOf(urlWithHash) {
  const u = new URL(urlWithHash);
  return new URLSearchParams(u.hash.slice(1) || u.search.slice(1)).get("token") || "";
}

async function main() {
  const bin = findKiteBin();
  const chromePath = findChrome();
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "kite-e2e-"));
  const dataDir = path.join(tmp, "data");
  const pluginsDir = path.join(dataDir, "plugins");
  fs.mkdirSync(pluginsDir, { recursive: true });
  const childEnv = { ...process.env, KITE_DATA_DIR: dataDir };

  let kite = null;
  let chrome = null;
  let browser = null;
  let mockLLM = null;
  const pageErrors = [];
  let passed = 0;
  const check = (cond, name, detail = "") => {
    if (!cond) throw new Error(name + (detail ? " — " + detail : ""));
    passed++;
    console.log("PASS  " + name + (detail ? " — " + detail : ""));
  };

  try {
    // ---- 1. 两个脚手架插件 ----
    for (const id of ["demo-a", "demo-b"]) {
      const r = spawnSync(bin, ["plugin", "new", id], { cwd: pluginsDir, env: childEnv, encoding: "utf8" });
      if (r.status !== 0) {
        throw new Error(`kite plugin new ${id} 失败（exit ${r.status}）：${r.stderr || r.stdout}`);
      }
    }
    check(fs.existsSync(path.join(pluginsDir, "demo-a", "plugin.json")), "脚手架生成 demo-a / demo-b");

    // ---- 2. 启动 --serve 并解析打印的地址 ----
    let kiteOut = "";
    let kiteErr = "";
    kite = spawn(bin, ["--serve"], { cwd: tmp, env: childEnv, stdio: ["ignore", "pipe", "pipe"] });
    kite.stdout.setEncoding("utf8");
    kite.stderr.setEncoding("utf8");
    kite.stdout.on("data", (d) => (kiteOut += d));
    kite.stderr.on("data", (d) => (kiteErr += d));

    const parse = () => {
      const out = { manager: "", plugins: {}, consents: {}, settings: "" };
      for (const line of kiteOut.split(/\r?\n/)) {
        let m;
        if ((m = line.match(/^KITE_DEV manager (\S+)/))) out.manager = m[1];
        else if ((m = line.match(/^KITE_DEV plugin (\S+) (\S+)/))) out.plugins[m[1]] = m[2];
        else if ((m = line.match(/^KITE_DEV consent (\S+) (\S+)/))) out.consents[m[1]] = m[2];
        else if ((m = line.match(/^KITE_DEV settings (\S+)/))) out.settings = m[1];
      }
      return out;
    };
    await waitFor(
      () => parse(),
      (d) => d.settings && d.plugins["demo-a"] && d.plugins["demo-b"],
      15000,
      "--serve 启动并打印各页面地址",
    );
    // 地址里包含每个插件的端口；给解析留一点时间把后续行也读进来
    await sleep(150);
    const dev = parse();
    const hostBase = new URL(dev.manager).origin;
    const hostToken = tokenOf(dev.manager);
    check(hostToken.length > 0, "--serve 打印管理页地址（带宿主 token）", hostBase);

    // ---- 3. 启动无头 Chrome 并连上 CDP ----
    const cdpPort = await freePort();
    const chromeUserDir = path.join(tmp, "chrome-profile");
    const chromeArgs = [
      "--headless=new",
      "--disable-gpu",
      "--no-sandbox",
      "--disable-dev-shm-usage",
      "--no-first-run",
      "--no-default-browser-check",
      "--disable-extensions",
      "--disable-background-networking",
      "--disable-sync",
      "--mute-audio",
      "--window-size=1280,900",
      "--remote-debugging-port=" + cdpPort,
      "--remote-allow-origins=*",
      "--user-data-dir=" + chromeUserDir,
      "about:blank",
    ];
    chrome = spawn(chromePath, chromeArgs, { stdio: ["ignore", "ignore", "pipe"] });
    chrome.stderr.setEncoding("utf8");
    let chromeErr = "";
    chrome.stderr.on("data", (d) => {
      if (chromeErr.length < 4000) chromeErr += d;
    });
    const version = await waitFor(
      async () => {
        const res = await fetch(`http://127.0.0.1:${cdpPort}/json/version`);
        return res.json();
      },
      (v) => v && v.webSocketDebuggerUrl,
      15000,
      "Chrome CDP 就绪",
    ).catch((e) => {
      throw new Error(`${e.message}\nChrome 输出：${chromeErr.slice(0, 1500)}`);
    });
    browser = await connectCDP(version.webSocketDebuggerUrl);
    check(true, "无头 Chrome 已连接", version.Browser || "");

    // ---- 4. 管理页：渲染已安装插件（3 个出厂：mysql / redis / docker + 2 个脚手架） ----
    const managerPage = await attachPage(browser, pageErrors);
    await managerPage.goto(dev.manager);
    await managerPage.waitFor(
      'document.querySelectorAll("#installedList .side-item").length >= 5',
      10000,
      "管理页侧栏已安装列表渲染",
    );
    const managerInfo = await managerPage.eval(`(() => {
      const rows = [...document.querySelectorAll("#installedList .side-item")];
      return {
        count: rows.length,
        ids: rows.map(r => r.dataset.detail || ""),
        names: rows.map(r => (r.querySelector(".side-item-tx b") || {}).textContent || ""),
        countText: (document.querySelector("#installedCount") || {}).textContent || "",
      };
    })()`);
    check(
      managerInfo.ids.includes("demo-a") && managerInfo.ids.includes("demo-b"),
      "管理页侧栏列出脚手架插件 demo-a / demo-b",
      managerInfo.countText,
    );
    check(
      managerInfo.names.includes("Demo A") && managerInfo.names.includes("MySQL") && managerInfo.names.includes("Docker") && managerInfo.names.includes("GitLab"),
      "管理页侧栏展示插件名称与出厂插件",
      managerInfo.names.join(" / "),
    );
    const marketShell = await managerPage.eval(`(() => ({
      hero: !!document.querySelector("#viewMarket .hero"),
      bundle: document.querySelectorAll("#bundleList .mk-card").length,
      dropzone: !!document.querySelector("#dropzone"),
      marketConfig: !!document.querySelector("#marketConfig"),
    }))()`);
    check(
      marketShell.hero && marketShell.bundle === 4 && marketShell.dropzone && marketShell.marketConfig,
      "市场首页渲染横幅 / 必备插件 / 本地安装 / 市场设置",
      `必备插件 ${marketShell.bundle} 个`,
    );
    // 点击左侧已安装插件进入详情，返回市场
    await managerPage.eval('document.querySelector(\'#installedList [data-detail="mysql"]\').click(), true');
    await managerPage.waitFor(
      '!document.querySelector("#viewDetail").hidden && !!document.querySelector("#detailBody .detail-card")',
      6000,
      "点击已安装插件进入详情",
    );
    const detailText = await managerPage.eval('document.querySelector("#detailBody").innerText');
    check(
      detailText.includes("MySQL") && detailText.includes("本地开发绑定") && detailText.includes("卸载"),
      "插件详情展示管理操作与本地开发绑定",
    );
    await managerPage.eval('document.querySelector("#btnBackMarket").click(), true');
    await managerPage.waitFor('!document.querySelector("#viewMarket").hidden', 5000, "返回市场首页");

    // ---- 5. 授权页：点击「允许并打开」→ 状态 approved ----
    const consentPage = await attachPage(browser, pageErrors);
    await consentPage.goto(dev.consents["demo-a"]);
    await consentPage.waitFor(
      'document.querySelector("#plugName").textContent === "Demo A" && !document.querySelector("#content").hidden',
      8000,
      "授权页展示 Demo A 信息",
    );
    const permItems = await consentPage.eval('document.querySelectorAll("#permList .perm-item").length');
    check(permItems >= 2, "授权页逐项说明权限", `${permItems} 项`);
    await consentPage.eval('document.querySelector("#btnAllow").click(), true');
    const consentState = await waitFor(
      async () => (await httpJSON(`${hostBase}/api/plugins/consent?id=demo-a`, { token: hostToken })).data,
      (d) => d && d.state === "approved",
      8000,
      "授权状态变为 approved",
    );
    check(consentState.state === "approved", "授权页点击允许后写入 approved");

    // 第二个插件用接口直接授权（同时验证管理接口）
    const approveB = await httpJSON(`${hostBase}/api/plugins/consent`, {
      method: "POST",
      token: hostToken,
      body: { id: "demo-b", approve: true },
    });
    check(approveB.status === 200, "接口授权 demo-b", `HTTP ${approveB.status}`);

    // ---- 6. 插件设置：宿主写入 → 插件页读取 ----
    const setRes = await httpJSON(`${hostBase}/api/plugins/settings`, {
      method: "POST",
      token: hostToken,
      body: { id: "demo-a", values: { greeting: "你好，端到端" } },
    });
    check(setRes.status === 200, "宿主写入插件设置 greeting", `HTTP ${setRes.status}`);

    // ---- 7. 插件页 demo-a：设置回显、独立 origin、localStorage、KV 读写 ----
    const pageA = await attachPage(browser, pageErrors);
    await pageA.goto(dev.plugins["demo-a"]);
    await pageA.waitFor(
      'document.querySelector("#greeting").textContent === "你好，端到端"',
      8000,
      "插件页读到宿主写入的设置值",
    );
    const infoA = await pageA.eval(`(() => ({
      origin: location.origin,
      port: location.port,
    }))()`);
    check(
      infoA.origin === new URL(dev.plugins["demo-a"]).origin && infoA.origin !== hostBase,
      "插件页运行在独立 origin",
      infoA.origin + " vs " + hostBase,
    );
    await pageA.eval('localStorage.setItem("kite-e2e-probe", "from-a"), true');

    // KV 保存：模拟用户输入 + 点击按钮
    await pageA.eval(`(() => {
      const input = document.querySelector("#note");
      input.value = "hello from e2e";
      document.querySelector("#btnSave").click();
      return true;
    })()`);
    await pageA.waitFor(
      'document.querySelector("#kvHint").textContent.includes("hello from e2e")',
      8000,
      "插件页 KV 保存后回显",
    );
    const pluginTokenA = tokenOf(dev.plugins["demo-a"]);
    const kvRead = await httpJSON(`${hostBase}/api/kv/note`, { token: pluginTokenA });
    check(
      kvRead.status === 200 && kvRead.data && kvRead.data.value === "hello from e2e",
      "通过插件 token 回读 KV 一致",
      JSON.stringify(kvRead.data),
    );
    // 越权兜底：插件 token 不能访问宿主管理接口
    const forbidden = await httpJSON(`${hostBase}/api/plugins/settings?id=demo-a`, { token: pluginTokenA });
    check(forbidden.status === 403, "插件 token 访问管理接口被拒绝", `HTTP ${forbidden.status}`);
    // 新子系统权限裁剪：脚手架插件未声明 storage / schedule → 403
    const newScopeDenied = [];
    for (const path of ["/api/storage/kv?key=x", "/api/schedule/register"]) {
      const r = await httpJSON(`${hostBase}${path}`, { token: pluginTokenA });
      newScopeDenied.push({ path, status: r.status });
    }
    check(
      newScopeDenied.every((x) => x.status === 403),
      "未声明 storage / schedule 权限的插件被拒绝",
      JSON.stringify(newScopeDenied),
    );
    // 脚手架默认声明 commands：新插件无需改 Go 代码即可运行时注册 > 命令
    const regCmd = await httpJSON(`${hostBase}/api/commands/register`, {
      method: "POST",
      token: pluginTokenA,
      body: { namespace: "e2e-demo", label: "E2E 演示", hint: "输入关键词" },
    });
    check(
      regCmd.status === 200 && regCmd.data && regCmd.data.namespace === "e2e-demo",
      "脚手架插件声明 commands 后可运行时注册 > 命令",
      `HTTP ${regCmd.status} ${JSON.stringify(regCmd.data)}`,
    );

    // ---- 8. 两个插件 localStorage 隔离 ----
    const pageB = await attachPage(browser, pageErrors);
    await pageB.goto(dev.plugins["demo-b"]);
    await pageB.waitFor(
      'document.querySelector("#greeting").textContent === "你好，Kite"',
      8000,
      "demo-b 使用自己的默认设置",
    );
    const infoB = await pageB.eval(`(() => ({
      origin: location.origin,
      probe: localStorage.getItem("kite-e2e-probe"),
    }))()`);
    check(infoB.origin !== infoA.origin, "两个插件 origin 不同", `${infoA.origin} vs ${infoB.origin}`);
    check(infoB.probe === null, "demo-b 读不到 demo-a 的 localStorage", JSON.stringify(infoB.probe));
    await pageB.eval('localStorage.setItem("kite-e2e-probe", "from-b"), true');
    await pageA.goto(dev.plugins["demo-a"]);
    const probeA = await pageA.eval('localStorage.getItem("kite-e2e-probe")');
    check(probeA === "from-a", "demo-a 的 localStorage 未被 demo-b 覆盖", JSON.stringify(probeA));

    // ---- 9. 设置页 ----
    const settingsPage = await attachPage(browser, pageErrors);
    await settingsPage.goto(dev.settings);
    await settingsPage.waitFor(
      'document.querySelector("#currentShortcut").textContent.trim().length > 0',
      8000,
      "设置页渲染当前快捷键",
    );
    const settingsTitle = await settingsPage.eval("document.title");
    check(settingsTitle.includes("设置"), "设置页正常渲染", settingsTitle);

    // 外观页：不透明度滑块的轨道填充必须与滑块（按 min..max 归一化）对齐
    await settingsPage.eval('document.querySelector(\'.tab[data-tab="appearance"]\').click(), true');
    await settingsPage.waitFor(
      '!document.querySelector("#panel-appearance").hidden && document.querySelector("#opacityRange").value === "100"',
      6000,
      "设置页外观页签展开",
    );
    const opacityCheck = await settingsPage.eval(`(() => {
      const r = document.querySelector("#opacityRange");
      r.value = "56";
      r.dispatchEvent(new Event("input", { bubbles: true }));
      const pct = getComputedStyle(r).getPropertyValue("--pct").trim();
      const text = document.querySelector("#opacityValue").textContent.trim();
      r.value = "100";
      r.dispatchEvent(new Event("input", { bubbles: true }));
      r.dispatchEvent(new Event("change", { bubbles: true }));
      return { pct, text };
    })()`);
    const wantPct = ((56 - 30) / (100 - 30)) * 100;
    check(
      opacityCheck.text === "56%" && Math.abs(parseFloat(opacityCheck.pct) - wantPct) < 0.01,
      "外观不透明度滑块填充按 min..max 归一化（56% → 37.14% 轨道宽度）",
      JSON.stringify(opacityCheck),
    );

    // ---- 10. 设置页「大模型」：添加模型 → 测试连接 → 保存进列表 ----
    let mockLLMAuth = "";
    mockLLM = http.createServer((req, res) => {
      mockLLMAuth = req.headers.authorization || "";
      let raw = "";
      req.on("data", (c) => (raw += c));
      req.on("end", () => {
        res.writeHead(200, { "Content-Type": "application/json" });
        res.end(JSON.stringify({ choices: [{ message: { content: "pong" } }], usage: { total_tokens: 3 } }));
      });
    });
    await new Promise((resolve) => mockLLM.listen(0, "127.0.0.1", resolve));
    const mockPort = mockLLM.address().port;

    await settingsPage.eval('document.querySelector(\'.tab[data-tab="llm"]\').click(), true');
    await settingsPage.waitFor(
      '!document.querySelector("#panel-llm").hidden && !document.querySelector("#llmEmpty").hidden',
      6000,
      "设置页大模型页签空状态",
    );
    await settingsPage.eval('document.querySelector("#btnAddModel").click(), true');
    await settingsPage.waitFor('!document.querySelector("#llmForm").hidden', 4000, "大模型编辑表单展开");
    await settingsPage.eval(`(() => {
      const set = (sel, v) => { document.querySelector(sel).value = v; };
      set("#fName", "E2E Mock");
      set("#fBase", "http://127.0.0.1:${mockPort}/v1");
      set("#fModel", "mock-chat");
      set("#fKey", "sk-e2e-secret");
      document.querySelector("#btnTestModel").click();
      return true;
    })()`);
    await settingsPage.waitFor(
      'document.querySelector("#llmFormMsg").textContent.includes("连接成功")',
      8000,
      "表单内测试连接成功",
    );
    check(mockLLMAuth === "Bearer sk-e2e-secret", "测试连接时 Key 仅由宿主发往上游", mockLLMAuth);
    await settingsPage.eval('document.querySelector("#btnSaveModel").click(), true');
    await settingsPage.waitFor(
      'document.querySelectorAll("#llmList .llm-item").length === 1 && document.querySelector("#llmForm").hidden === true',
      6000,
      "模型保存后出现在列表",
    );
    const llmUI = await settingsPage.eval(`(() => ({
      text: document.querySelector("#llmList").textContent,
      html: document.querySelector("#panel-llm").innerHTML,
    }))()`);
    check(
      llmUI.text.includes("E2E Mock") && llmUI.text.includes("Key 已保存") && llmUI.text.includes("默认"),
      "模型列表展示名称 / Key 标记 / 默认标记",
    );
    check(!llmUI.html.includes("sk-e2e-secret"), "页面 DOM 不包含 API Key");

    mockLLMAuth = "";
    await settingsPage.eval('document.querySelector("#llmList [data-test]").click(), true');
    await settingsPage.waitFor(
      'document.querySelector("#llmMsg").textContent.includes("连接成功")',
      8000,
      "列表行内测试连接成功",
    );
    check(mockLLMAuth === "Bearer sk-e2e-secret", "列表测试复用已保存的 Key");

    const profs = await httpJSON(`${hostBase}/api/llm/profiles`, { token: hostToken });
    check(
      profs.status === 200 &&
        profs.data.profiles.length === 1 &&
        profs.data.profiles[0].hasKey === true &&
        profs.data.profiles[0].baseUrl.includes("127.0.0.1:" + mockPort) &&
        !JSON.stringify(profs.data).includes("sk-e2e-secret"),
      "GET /api/llm/profiles 返回宿主配置但不回显 Key",
    );
    const demoAToken = tokenOf(dev.plugins["demo-a"]);
    const llmDeny = await httpJSON(`${hostBase}/api/llm/profiles`, { token: demoAToken });
    check(llmDeny.status === 403, "插件 token 访问大模型管理接口被拒绝", `HTTP ${llmDeny.status}`);
    const llmChatDeny = await httpJSON(`${hostBase}/api/llm/chat`, {
      method: "POST",
      token: demoAToken,
      body: { prompt: "hi" },
    });
    check(llmChatDeny.status === 403, "未声明 llm 权限的插件调用 chat 被拒绝", `HTTP ${llmChatDeny.status}`);
    for (const redisPath of ["/api/redis/edit", "/api/redis/info", "/api/redis/key"]) {
      const redisDeny = await httpJSON(`${hostBase}${redisPath}`, {
        method: "POST",
        token: demoAToken,
        body: { connId: "x" },
      });
      check(redisDeny.status === 403, `未声明 redis 权限的插件调用 ${redisPath} 被拒绝`, `HTTP ${redisDeny.status}`);
    }

    // ---- 11. 设置页「文件搜索」与「后台任务」 ----
    const searchRoot = path.join(tmp, "search-root-e2e");
    fs.mkdirSync(searchRoot, { recursive: true });
    fs.writeFileSync(path.join(searchRoot, "e2e-report.txt"), "kite e2e file", "utf8");
    const saveFiles = await httpJSON(`${hostBase}/api/settings/files`, {
      method: "POST",
      token: hostToken,
      body: { roots: [searchRoot], everythingHost: "127.0.0.1", everythingPort: 1, esPath: "" },
    });
    check(
      saveFiles.status === 200 && saveFiles.data.ok === true && saveFiles.data.roots.length === 1,
      "POST /api/settings/files 保存索引目录与通道配置",
      `HTTP ${saveFiles.status}`,
    );
    const filesDeny = await httpJSON(`${hostBase}/api/settings/files`, { token: demoAToken });
    check(filesDeny.status === 403, "插件 token 访问文件搜索设置被拒绝", `HTTP ${filesDeny.status}`);

    await settingsPage.eval('document.querySelector(\'.tab[data-tab="files"]\').click(), true');
    await settingsPage.waitFor(
      '!document.querySelector("#panel-files").hidden && document.querySelectorAll("#filesChannels .chan-card").length === 4 && document.querySelector("#filesRootList").innerText.includes("search-root-e2e")',
      8000,
      "设置页文件搜索页签加载",
    );
    await settingsPage.waitFor(
      '!document.querySelector("#filesChannels").innerText.includes("未检测")',
      8000,
      "文件搜索通道自动检测完成",
    );
    const filesText = await settingsPage.eval('document.querySelector("#filesChannels").innerText');
    check(
      filesText.includes("内置绿色版 Everything") && filesText.includes("未启用") && filesText.includes("外部 Everything HTTP"),
      "文件搜索页展示内置 Everything / 外部 HTTP / es.exe / 最小索引通道",
    );
    await settingsPage.eval(`(() => {
      const el = document.querySelector("#fileTestQuery");
      const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value").set;
      set.call(el, "e2e-report");
      el.dispatchEvent(new Event("input", { bubbles: true }));
      document.querySelector("#btnFileSearchTest").click();
      return true;
    })()`);
    await settingsPage.waitFor(
      'document.querySelector("#fileTestResult").innerText.includes("e2e-report.txt") && document.querySelector("#fileTestResult").innerText.includes("宿主最小索引")',
      10000,
      "文件搜索测试命中并显示来源",
    );
    check(true, "设置页测试搜索命中 e2e-report.txt（来源：宿主最小索引）");

    await settingsPage.eval('document.querySelector(\'.tab[data-tab="schedules"]\').click(), true');
    await settingsPage.waitFor(
      '!document.querySelector("#panel-schedules").hidden && !document.querySelector("#schedEmpty").hidden && document.querySelector("#schedSummary").innerText.includes("任务")',
      8000,
      "设置页后台任务页签空状态",
    );
    const schedHost = await httpJSON(`${hostBase}/api/schedules`, { token: hostToken });
    check(
      schedHost.status === 200 && schedHost.data.ok === true && Array.isArray(schedHost.data.tasks) && schedHost.data.tasks.length === 0,
      "GET /api/schedules 宿主返回任务列表",
      `HTTP ${schedHost.status}`,
    );
    const schedDeny = await httpJSON(`${hostBase}/api/schedules`, { token: demoAToken });
    check(schedDeny.status === 403, "插件 token 访问后台任务管理被拒绝", `HTTP ${schedDeny.status}`);

    // ---- 12. 页面异常兜底 ----
    check(pageErrors.length === 0, "页面无未捕获异常", pageErrors.join(" | "));
  } finally {
    try {
      if (mockLLM) mockLLM.close();
    } catch {}
    try {
      browser?.close();
    } catch {}
    try {
      chrome?.kill();
    } catch {}
    try {
      if (kite && kite.exitCode === null) kite.kill("SIGTERM");
    } catch {}
    await sleep(300);
    try {
      fs.rmSync(tmp, { recursive: true, force: true });
    } catch {}
  }
  console.log(`\ne2e 冒烟完成：${passed} 项全部通过 ✅`);
}

main().catch((err) => {
  fail(err && err.stack ? err.stack : String(err));
  process.exitCode = 1;
});
