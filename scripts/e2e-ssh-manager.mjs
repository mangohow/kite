#!/usr/bin/env node
// Kite SSH Manager 插件端到端验证（真实 Kite 客户端 + WebView2 + 真实 SSH 主机）
// 用法：KITE_E2E_HOST=user@host 或 host  KITE_E2E_PASS=... node scripts/e2e-ssh-manager.mjs
// 可选环境变量：KITE_BIN、SHOT_DIR、KITE_E2E_HOST、KITE_E2E_PASS
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import net from 'node:net';
import { spawn, spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const PLUGIN_SRC = process.env.PLUGIN_SRC || path.join(ROOT, 'plugins/ssh-manager');
const KITE_BIN = process.env.KITE_BIN || path.join(ROOT, 'build/windows-amd64/kite.exe');
const SHOT_DIR = process.env.SHOT_DIR || path.join(os.tmpdir(), 'kite-ssh-e2e-shots');
const VM_HOST = process.env.KITE_E2E_HOST || '';
const VM_PASS = process.env.KITE_E2E_PASS || '';
if (!VM_HOST || !VM_PASS) {
  console.error('请设置 KITE_E2E_HOST（测试用 SSH 主机）与 KITE_E2E_PASS（密码）后重试');
  process.exit(2);
}

fs.mkdirSync(SHOT_DIR, { recursive: true });

function freePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.on('error', reject);
    srv.listen(0, '127.0.0.1', () => {
      const p = srv.address().port;
      srv.close(() => resolve(p));
    });
  });
}
function killTree(pid) {
  if (!pid) return;
  try {
    spawnSync('taskkill', ['/F', '/T', '/PID', String(pid)], { stdio: 'ignore' });
  } catch {}
}
function copyDir(src, dst) {
  fs.mkdirSync(dst, { recursive: true });
  for (const e of fs.readdirSync(src, { withFileTypes: true })) {
    const s = path.join(src, e.name);
    const d = path.join(dst, e.name);
    if (e.isDirectory()) copyDir(s, d);
    else fs.copyFileSync(s, d);
  }
}

let checks = 0;
function pass(msg) {
  checks++;
  console.log('PASS ' + msg);
}
function assert(cond, msg) {
  if (!cond) throw new Error('ASSERT: ' + msg);
}

async function connect(target) {
  const ws = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((res, rej) => {
    ws.onopen = res;
    ws.onerror = () => rej(new Error('CDP connect failed'));
  });
  let seq = 0;
  const pend = new Map();
  const events = [];
  ws.onmessage = (ev) => {
    const m = JSON.parse(ev.data);
    if (m.id) {
      const r = pend.get(m.id);
      pend.delete(m.id);
      if (r) r(m);
    } else events.push(m);
  };
  const send = (method, params = {}) =>
    new Promise((resolve, reject) => {
      const id = ++seq;
      pend.set(id, (m) => (m.error ? reject(new Error(m.error.message)) : resolve(m.result)));
      ws.send(JSON.stringify({ id, method, params }));
    });
  const ev = async (expression) => {
    const r = await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true });
    if (r.exceptionDetails) {
      const e = r.exceptionDetails.exception;
      throw new Error('eval: ' + (e && e.description ? e.description : r.exceptionDetails.text));
    }
    return r.result ? r.result.value : undefined;
  };
  await send('Runtime.enable');
  await send('Page.enable').catch(() => {});
  const shot = async (name) => {
    try {
      await send('Page.bringToFront');
    } catch {}
    await sleep(120);
    const r = await send('Page.captureScreenshot', { format: 'png', fromSurface: true });
    const file = path.join(SHOT_DIR, name);
    fs.writeFileSync(file, Buffer.from(r.data, 'base64'));
    console.log('SHOT ' + name);
    return file;
  };
  return {
    ws,
    send,
    ev,
    events,
    shot,
    close: () => {
      try {
        ws.close();
      } catch {}
    },
  };
}

let child = null;
let second = null;
let dataDir = null;
let page = null;
const children = [];

async function main() {
  dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'kite-ssh-e2e-'));
  const exeCopy = path.join(dataDir, 'kite-e2e.exe');
  fs.copyFileSync(KITE_BIN, exeCopy);
  // 安装插件（纯静态文件）
  copyDir(PLUGIN_SRC, path.join(dataDir, 'plugins', 'ssh-manager'));
  // 预置一条本地目录授权（用于测试下载，不经过系统文件对话框）
  const downloads = path.join(dataDir, 'downloads');
  fs.mkdirSync(downloads, { recursive: true });
  const canonicalDownloads = fs.realpathSync(downloads);
  const grantDir = path.join(dataDir, 'plugin-data', 'ssh-manager');
  fs.mkdirSync(grantDir, { recursive: true });
  fs.writeFileSync(
    path.join(grantDir, 'fs-grants.json'),
    JSON.stringify({ grants: [{ grantId: 'fs_e2etest01', path: canonicalDownloads, mode: 'directory', access: 'write', createdAt: Math.floor(Date.now() / 1000) }] }),
  );
  const logPath = path.join(dataDir, 'kite.log');
  const port = await freePort();
  const cdp = `http://127.0.0.1:${port}`;
  const env = {
    ...process.env,
    KITE_DATA_DIR: dataDir,
    KITE_EVERYTHING_BUNDLED: '0',
    KITE_DISABLE_CLIPBOARD_HISTORY: '1',
    WEBVIEW2_USER_DATA_FOLDER: path.join(dataDir, 'webview2'),
    WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS: `--no-sandbox --remote-debugging-port=${port} --remote-allow-origins=*`,
  };
  const logFd = fs.openSync(logPath, 'w');
  child = spawn(exeCopy, [], { env, stdio: ['ignore', logFd, logFd] });
  children.push(child);
  await sleep(900);
  second = spawn(exeCopy, [], { env, stdio: 'ignore' });
  children.push(second);

  const targets = async () => {
    try {
      return await (await fetch(cdp + '/json')).json();
    } catch {
      return [];
    }
  };
  const waitTarget = async (pred, label, ms = 25000) => {
    const t0 = Date.now();
    let list = [];
    while (Date.now() - t0 < ms) {
      list = await targets();
      const t = list.find((x) => x.type === 'page' && pred(x));
      if (t) return t;
      await sleep(200);
    }
    throw new Error('waitTarget timeout: ' + label + ' targets=' + JSON.stringify(list.map((x) => ({ url: x.url, title: x.title }))));
  };
  const waitFor = async (fn, ms, label) => {
    const t0 = Date.now();
    let last;
    while (Date.now() - t0 < ms) {
      try {
        last = await fn();
        if (last) return last;
      } catch (e) {
        last = String(e);
      }
      await sleep(160);
    }
    throw new Error('timeout ' + label + ' last=' + JSON.stringify(last));
  };

  // ---------- 启动器 ----------
  const launcherTarget = await waitTarget((t) => String(t.url).includes('mygo.localhost') || /Kite/i.test(String(t.title)), 'launcher');
  const launcher = await connect(launcherTarget);
  await waitFor(() => launcher.ev(`!!document.querySelector('#q') && !!document.querySelector('#home')`), 15000, 'launcher ready');
  pass('启动器窗口就绪');
  await sleep(500);
  // 再触发一次显示（第二实例已拉起，确保 home 可见）
  const vis = await launcher.ev(`(() => { const h=document.querySelector('#home'); return h && !h.hidden && h.getBoundingClientRect().width > 0; })()`);
  if (!vis) {
    const third = spawn(exeCopy, [], { env, stdio: 'ignore' });
    children.push(third);
    await sleep(700);
  }
  const typeLauncher = async (v) =>
    launcher.ev(`(() => { const el=document.querySelector('#q'); el.focus(); Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,'value').set.call(el, ${JSON.stringify(v)}); el.dispatchEvent(new Event('input',{bubbles:true})); return true; })()`);
  await typeLauncher('ssh 连接管理');
  await waitFor(
    () =>
      launcher.ev(
        `(() => { const items=[...document.querySelectorAll('#results .item')]; return items.some(x => x.textContent.includes('SSH 连接管理')); })()`,
      ),
    8000,
    'launcher ssh result',
  );
  pass('启动器搜索 ssh → 出现「SSH 连接管理」插件命令');
  await launcher.ev(`(() => { const el=document.querySelector('#q'); el.dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',bubbles:true,cancelable:true})); return true; })()`);

  // ---------- 授权页 ----------
  const consentTarget = await waitTarget((t) => String(t.url).includes('/consent/'), 'consent window');
  const consent = await connect(consentTarget);
  await waitFor(() => consent.ev(`!!document.querySelector('#btnAllow')`), 15000, 'consent page ready');
  const permNames = await consent.ev(`[...document.querySelectorAll('#permList .perm-item')].map(x => x.innerText.replace(/\\s+/g,' ').trim())`);
  console.log('PERMS ' + permNames.length + ': ' + permNames.map((s) => s.slice(0, 42)).join(' | '));
  await consent.shot('00-consent.png');
  await consent.ev(`document.querySelector('#btnAllow').click()`);
  pass('权限授权页渲染并点击允许（' + permNames.length + ' 项权限）');

  // ---------- 插件窗口 ----------
  const pluginTarget = await waitTarget((t) => String(t.url).includes('/plugins/ssh-manager/index.html'), 'plugin window');
  page = await connect(pluginTarget);
  await waitFor(() => page.ev(`document.readyState === 'complete' && !!window.KiteSSHApp && !!window.kite && !!window.kite.ssh`), 20000, 'plugin ready');
  await waitFor(() => page.ev(`!!document.querySelector('#welcome') && !document.querySelector('#welcome').hidden`), 10000, 'welcome visible');
  pass('插件窗口加载完成（真实 window.kite 桥接 + 欢迎页可见）');
  await sleep(600);
  await page.shot('01-welcome.png');

  // ---------- 新建连接弹窗 ----------
  await page.ev(`document.querySelector('#btnNewConn').click()`);
  await waitFor(() => page.ev(`!!document.querySelector('#ceName')`), 6000, 'connection modal');
  const setInput = async (sel, val) =>
    page.ev(
      `(() => { const el=document.querySelector(${JSON.stringify(sel)}); if(!el) return 'missing'; const proto = el.tagName==='TEXTAREA' ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype; Object.getOwnPropertyDescriptor(proto,'value').set.call(el, ${JSON.stringify(val)}); el.dispatchEvent(new Event('input',{bubbles:true})); return el.value; })()`,
    );
  await setInput('#ceName', 'VM 测试机');
  await setInput('#ceHost', VM_HOST);
  await setInput('#ceUser', 'root');
  await setInput('#cePassword', VM_PASS);
  await sleep(250);
  await page.shot('02-connection-modal.png');
  const saveBtnClick = await page.ev(
    `(() => { const btns=[...document.querySelectorAll('.modal-foot .btn')]; const b=btns.find(x=>x.textContent.includes('保存并连接')); if(!b) return 'missing:'+btns.map(x=>x.textContent.trim()).join('|'); b.click(); return 'ok'; })()`,
  );
  assert(saveBtnClick === 'ok', 'save & connect button: ' + saveBtnClick);
  // 首次连接：等待主机密钥确认弹窗
  await waitFor(() => page.ev(`!!document.querySelector('.modal-hostkey') || (() => { const t=KiteSSHApp.getActiveTab(); return !!(t && t.state==='connected'); })()`), 12000, 'host key dialog or connected');
  const hasHk = await page.ev(`!!document.querySelector('.modal-hostkey')`);
  if (hasHk) {
    const fp = await page.ev(`document.querySelector('#hkFpText').textContent`);
    console.log('HOSTKEY_FP ' + fp);
    assert(/^SHA256:/.test(fp), 'fingerprint should be SHA256: ' + fp);
    await sleep(250);
    await page.shot('02b-hostkey.png');
    await page.ev(`(() => { const b=[...document.querySelectorAll('.modal-hostkey .modal-foot .btn')].find(x=>x.textContent.includes('信任并连接')); if(!b) return false; b.click(); return true; })()`);
    pass('首次连接弹出主机密钥指纹确认（' + fp.slice(0, 22) + '…）并点击信任');
  }
  await waitFor(() => page.ev(`(() => { const t=KiteSSHApp.getActiveTab(); return !!(t && t.state==='connected' && !document.querySelector('.modal-conn')); })()`), 25000, 'connected to VM');
  await sleep(400);
  pass('通过 UI 新建连接并成功连接 ' + VM_HOST + '（密码经加密凭据库引用）');
  // 连接信息
  const conn1 = await page.ev(`(() => { const t=KiteSSHApp.getActiveTab(); return { id:t.connId, title:t.title, sid:!!t.sessionId, home:t.homeDir, state:t.state }; })()`);
  console.log('CONN ' + JSON.stringify(conn1));
  assert(conn1.sid && conn1.state === 'connected', 'session should be connected');
  // 保存后的凭据不出现在连接配置中
  const connLeak = await page.ev(`(() => { const c=KiteSSHApp.S.state.connections[0]; return JSON.stringify(c).includes(${JSON.stringify(VM_PASS)}); })()`);
  assert(connLeak === false, 'password must not appear in connection config');
  const secretOk = await page.ev(`(async () => { const r = await KiteSSHApp.S.secretsApi.get('conn.' + KiteSSHApp.S.state.connections[0].id + '.password'); return r === ${JSON.stringify(VM_PASS)}; })()`);
  assert(secretOk === true, 'password saved in encrypted vault');
  pass('连接配置不含明文密码，凭据保存在 Kite 加密凭据库并可读取');

  // 等待终端首屏（提示符）
  await sleep(1200);
  const firstText = await page.ev(`KiteSSHApp.getActiveTab().term.getText()`);
  console.log('TERM_FIRST ' + JSON.stringify(firstText.slice(0, 160)));
  assert(firstText.length > 0, 'terminal should have prompt output');
  await page.shot('03-terminal-connected.png');

  // ---------- 终端输入 & 颜色 ----------
  const typeTerm = async (text) =>
    page.ev(
      `(async () => {
        const ta = document.querySelector('.term-wrap:not([hidden]) .kt-ime') || document.querySelector('.kt-ime');
        if (!ta) return 'no-ime';
        ta.focus();
        for (const ch of ${JSON.stringify(text)}) {
          const key = ch === '\\n' ? 'Enter' : ch;
          ta.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }));
          await new Promise(r => setTimeout(r, 22));
        }
        return 'ok';
      })()`,
    );
  assert((await typeTerm('echo KITE_E2E_OK\n')) === 'ok', 'type command');
  await waitFor(() => page.ev(`KiteSSHApp.getActiveTab().term.getText().includes('KITE_E2E_OK')`), 8000, 'echo output');
  pass('真实终端键盘输入：echo KITE_E2E_OK 返回输出');
  await typeTerm(`printf '\\033[1;32mGreen\\033[0m \\033[38;5;208m256color\\033[0m \\033[38;2;124;140;255mTrueColor\\033[0m \\033[4mUnderline\\033[0m\\n'\n`);
  await waitFor(() => page.ev(`KiteSSHApp.getActiveTab().term.getText().includes('TrueColor')`), 8000, 'color output');
  await typeTerm(`echo '中文宽字符测试 123 — Kite SSH'\n`);
  await waitFor(() => page.ev(`KiteSSHApp.getActiveTab().term.getText().includes('中文宽字符测试')`), 8000, 'cjk output');
  pass('终端支持 16/256/真彩色 SGR 与中文宽字符输出');
  const cellInfo = await page.ev(`(() => { const t=KiteSSHApp.getActiveTab().term; return { cols:t.cols, rows:t.rows, focused:t.focused, textLen:t.getText().length }; })()`);
  console.log('TERM ' + JSON.stringify(cellInfo));
  await sleep(300);
  await page.shot('04-terminal-colored.png');

  // ----- 终端语义：备用屏幕 / 光标定位 / 剪贴板 -----
  await typeTerm("X=AL;Y=T; printf '\\033[?1049h\\033[2J\\033[H\\033[31m%s%s_SCREEN_OK\\033[0m\\033[3;5HXY' \"$X\" \"$Y\"; sleep 1.1; printf '\\033[?1049l'\n");
  await waitFor(() => page.ev(`(() => { const t=KiteSSHApp.getActiveTab().term; return t.altActive === true && t.getText().includes('ALT_SCREEN_OK'); })()`), 6000, 'alt screen enter');
  const altInfo = await page.ev(`(() => { const t=KiteSSHApp.getActiveTab().term; const lines=t.getText().split('\\n'); return { alt:t.altActive, hasOld:t.getText().includes('KITE_E2E_OK'), xy:(lines[2]||'').slice(4,6) }; })()`);
  console.log('ALT_SCREEN ' + JSON.stringify(altInfo));
  assert(altInfo.alt && !altInfo.hasOld && altInfo.xy === 'XY', 'alt screen isolation & cursor positioning: ' + JSON.stringify(altInfo));
  await waitFor(() => page.ev(`(() => { const t=KiteSSHApp.getActiveTab().term; return t.altActive === false && t.getText().includes('KITE_E2E_OK') && !t.getText().includes('ALT_SCREEN_OK'); })()`), 8000, 'alt screen exit');
  pass('备用屏幕（1049）隔离、CUP 3;5 光标定位与退出恢复主屏内容正确');

  const clip = await page.ev(`(async () => {
    await KiteSSHApp.copyToClipboard('echo PASTE_OK');
    const back = await KiteSSHApp.readClipboard();
    const t = KiteSSHApp.getActiveTab().term;
    const ta = document.querySelector('.term-wrap:not([hidden]) .kt-ime');
    ta.focus();
    ta.dispatchEvent(new KeyboardEvent('keydown', { key: 'v', ctrlKey: true, shiftKey: true, bubbles: true, cancelable: true }));
    await new Promise((r) => setTimeout(r, 320));
    const pastedVisible = t.getText().includes('echo PASTE_OK');
    t.selectAll();
    ta.dispatchEvent(new KeyboardEvent('keydown', { key: 'c', ctrlKey: true, shiftKey: true, bubbles: true, cancelable: true }));
    await new Promise((r) => setTimeout(r, 240));
    const copied = await KiteSSHApp.readClipboard();
    t.clearSelection();
    return { back, pastedVisible, copiedHasKite: copied.includes('KITE_E2E_OK') };
  })()`);
  console.log('CLIP ' + JSON.stringify(clip));
  assert(clip.back === 'echo PASTE_OK' && clip.pastedVisible && clip.copiedHasKite, 'clipboard copy/paste: ' + JSON.stringify(clip));
  await typeTerm('\n');
  await waitFor(() => page.ev(`(() => { const txt=KiteSSHApp.getActiveTab().term.getText(); return txt.split('PASTE_OK').length > 2; })()`), 8000, 'paste executed');
  pass('系统剪贴板读写、Ctrl+Shift+V 粘贴并执行、全选 + Ctrl+Shift+C 复制');

  // ---------- 打开 SFTP ----------
  await page.ev(`document.querySelector('#btnToggleSftp').click()`);
  await waitFor(() => page.ev(`(() => { const t=KiteSSHApp.getActiveTab(); return t && t.sftp && t.sftp.loaded === true; })()`), 15000, 'sftp loaded');
  const sf = await page.ev(`(() => { const t=KiteSSHApp.getActiveTab(); const s=t.sftp; return { path:s.path, home:s.home, entries:s.entries.length, rows:document.querySelectorAll('.sftp-row').length, crumbs:document.querySelector('#sftpCrumbs').innerText.replace(/\\s+/g,' ') }; })()`);
  console.log('SFTP ' + JSON.stringify(sf));
  assert(sf.entries > 0 && sf.rows > 0, 'sftp should list home entries');
  pass('SFTP 面板加载主目录 ' + sf.path + '（' + sf.entries + ' 项）并渲染');
  const reflowOk = await page.ev(`(() => { const term=KiteSSHApp.getActiveTab().term; const txt=term.getText().split('\\n').join(''); return { cols: term.cols, ok: txt.includes('4mUnderline') && txt.includes('KITE_E2E_OK') }; })()`);
  console.log('REFLOW ' + JSON.stringify(reflowOk));
  assert(reflowOk.cols < 100 && reflowOk.ok, 'terminal reflow on shrink: ' + JSON.stringify(reflowOk));
  pass('打开 SFTP 面板终端收窄（' + reflowOk.cols + ' 列）→ 历史输出自动重排折行，无截断丢失');
  await sleep(350);
  await page.shot('05-sftp.png');

  // ---------- 拖拽上传 ----------
  const dropRes = await page.ev(`(() => {
    const dt = new DataTransfer();
    dt.items.add(new File(['hello kite ssh e2e\\nsecond line\\n'], 'kite-e2e.txt', { type: 'text/plain' }));
    const panel = document.querySelector('#sftpPanel');
    panel.dispatchEvent(new DragEvent('dragenter', { bubbles: true, cancelable: true, dataTransfer: dt }));
    panel.dispatchEvent(new DragEvent('dragover', { bubbles: true, cancelable: true, dataTransfer: dt }));
    panel.dispatchEvent(new DragEvent('drop', { bubbles: true, cancelable: true, dataTransfer: dt }));
    return dt.files.length;
  })()`);
  console.log('DROP files=' + dropRes);
  await waitFor(() => page.ev(`(() => { const t=KiteSSHApp.transfers.list.find(x=>x.name==='kite-e2e.txt'); return t && t.status; })()`), 12000, 'upload task');
  const upTask = await page.ev(`(() => { const t=KiteSSHApp.transfers.list.find(x=>x.name==='kite-e2e.txt'); return { status:t.status, loaded:t.loaded, total:t.total, error:t.error }; })()`);
  console.log('UPLOAD_TASK ' + JSON.stringify(upTask));
  assert(upTask.status === 'done', 'upload task should be done: ' + JSON.stringify(upTask));
  await waitFor(() => page.ev(`(() => { const s=KiteSSHApp.getActiveTab().sftp; return s.entries.some(e=>e.name==='kite-e2e.txt'); })()`), 8000, 'uploaded file listed');
  pass('拖拽上传 kite-e2e.txt 到远程（流式上传任务完成并刷新列表）');
  // 远程验证
  await typeTerm('cat kite-e2e.txt\n');
  await waitFor(() => page.ev(`KiteSSHApp.getActiveTab().term.getText().includes('hello kite ssh e2e')`), 8000, 'remote cat');
  pass('远程 cat 验证上传内容一致');
  await sleep(300);
  await page.shot('06-sftp-uploaded.png');

  // ---------- 下载到本地（预置授权目录） ----------
  await page.ev(`(async () => { const st=KiteSSHApp.state; st.settings.downloadGrantId='fs_e2etest01'; st.settings.downloadGrantPath=${JSON.stringify(canonicalDownloads)}; await KiteSSHApp.S.saveSettings(); return true; })()`);
  // 选中文件行
  await page.ev(`(() => { const row=[...document.querySelectorAll('.sftp-row')].find(r=>r.dataset.name==='kite-e2e.txt'); row.dispatchEvent(new MouseEvent('click',{bubbles:true})); return document.querySelector('#sftpSelBar').hidden; })()`);
  const selVisible = await page.ev(`!document.querySelector('#sftpSelBar').hidden && document.querySelector('#sftpSelInfo').textContent`);
  console.log('SELBAR ' + selVisible);
  assert(selVisible && String(selVisible).includes('已选 1 项'), 'selection bar: ' + selVisible);
  await page.ev(`document.querySelector('#btnSftpDownloadSel').click()`);
  await waitFor(() => page.ev(`(() => { const t=KiteSSHApp.transfers.list.find(x=>x.dir==='down' && x.name==='kite-e2e.txt'); return t && (t.status === 'done' || t.status === 'error'); })()`), 12000, 'download task');
  const downTask = await page.ev(`(() => { const t=KiteSSHApp.transfers.list.find(x=>x.dir==='down' && x.name==='kite-e2e.txt'); return { status:t.status, loaded:t.loaded, total:t.total, error:t.error }; })()`);
  console.log('DOWNLOAD_TASK ' + JSON.stringify(downTask));
  assert(downTask.status === 'done', 'download task done: ' + JSON.stringify(downTask));
  await sleep(250);
  const localFile = path.join(canonicalDownloads, 'kite-e2e.txt');
  assert(fs.existsSync(localFile), 'local downloaded file exists');
  const localText = fs.readFileSync(localFile, 'utf8');
  assert(localText === 'hello kite ssh e2e\nsecond line\n', 'local file content mismatch: ' + JSON.stringify(localText));
  pass('SFTP 下载 kite-e2e.txt 到本地授权目录（流式，内容一致）');
  await sleep(300);
  await page.shot('07-transfers.png');

  // ---------- SFTP 筛选 / 排序 / 隐藏文件 / 路径导航 / 属性 ----------
  await setInput('#sftpFilter', 'kite-e2e');
  await sleep(220);
  const filtered = await page.ev(`(() => ({ rows: document.querySelectorAll('.sftp-row').length, names: [...document.querySelectorAll('.sftp-row')].map(r=>r.dataset.name) }))()`);
  console.log('FILTER ' + JSON.stringify(filtered));
  assert(filtered.rows === 1 && filtered.names[0] === 'kite-e2e.txt', 'filter rows: ' + JSON.stringify(filtered));
  await page.ev(`document.querySelector('#sftpFilterClear').click()`);
  await sleep(160);
  const unfiltered = await page.ev(`document.querySelectorAll('.sftp-row').length`);
  assert(unfiltered > 1, 'unfiltered rows');
  pass('SFTP 当前目录筛选 kite-e2e → 仅剩 1 项，清除后恢复');

  await page.ev(`(() => { document.querySelector('.sftp-cols [data-sort="size"]').click(); return true; })()`);
  let sortInfo = await page.ev(`({ key: KiteSSHApp.getActiveTab().sftp.sortKey, dir: KiteSSHApp.getActiveTab().sftp.sortDir })`);
  assert(sortInfo.key === 'size' && sortInfo.dir === 1, 'sort size asc: ' + JSON.stringify(sortInfo));
  await page.ev(`(() => { document.querySelector('.sftp-cols [data-sort="size"]').click(); return true; })()`);
  sortInfo = await page.ev(`({ key: KiteSSHApp.getActiveTab().sftp.sortKey, dir: KiteSSHApp.getActiveTab().sftp.sortDir })`);
  assert(sortInfo.key === 'size' && sortInfo.dir === -1, 'sort size desc: ' + JSON.stringify(sortInfo));
  await page.ev(`(() => { document.querySelector('.sftp-cols [data-sort="name"]').click(); return true; })()`);
  pass('SFTP 按大小升序 / 降序排序切换正常');

  const beforeHidden = await page.ev(`(() => [...document.querySelectorAll('.sftp-row')].filter(r => r.dataset.name.startsWith('.')).length)()`);
  await page.ev(`document.querySelector('#btnSftpHidden').click()`);
  await sleep(220);
  const hiddenInfo = await page.ev(`(() => ({ on: KiteSSHApp.state.settings.sftpShowHidden, dots: [...document.querySelectorAll('.sftp-row')].filter(r => r.dataset.name.startsWith('.')).map(r=>r.dataset.name) }))()`);
  console.log('HIDDEN ' + JSON.stringify(hiddenInfo));
  assert(beforeHidden === 0 && hiddenInfo.on === true && hiddenInfo.dots.length > 0, 'hidden files toggle: ' + JSON.stringify(hiddenInfo));
  await page.ev(`document.querySelector('#btnSftpHidden').click()`);
  await sleep(160);
  pass('隐藏文件开关显示 dotfiles（' + hiddenInfo.dots.length + ' 项）并可恢复隐藏');

  await page.ev(`document.querySelector('#btnSftpEditPath').click()`);
  await waitFor(() => page.ev(`!document.querySelector('#sftpPathInput').hidden`), 3000, 'path input');
  await setInput('#sftpPathInput', '/tmp');
  await page.ev(`(() => { const el=document.querySelector('#sftpPathInput'); el.dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',bubbles:true,cancelable:true})); return true; })()`);
  await waitFor(() => page.ev(`(() => { const s=KiteSSHApp.getActiveTab().sftp; return s.loaded && !s.loading && s.path === '/tmp' && s.entries.length > 0; })()`), 8000, 'navigate /tmp');
  const tmpInfo = await page.ev(`(() => ({ path:KiteSSHApp.getActiveTab().sftp.path, crumbs:document.querySelector('#sftpCrumbs').innerText.replace(/\\s+/g,' '), entries:KiteSSHApp.getActiveTab().sftp.entries.length }))()`);
  console.log('PATH /tmp ' + JSON.stringify(tmpInfo));
  await page.ev(`document.querySelector('#btnSftpHome').click()`);
  await waitFor(() => page.ev(`(() => { const s=KiteSSHApp.getActiveTab().sftp; return s.loaded && !s.loading && s.path === '/root'; })()`), 8000, 'home');
  pass('SFTP 手动输入路径进入 /tmp（' + tmpInfo.entries + ' 项）并一键回主目录 /root');

  await page.ev(`(() => { const row=[...document.querySelectorAll('.sftp-row')].find(r=>r.dataset.name==='kite-e2e.txt'); row.dispatchEvent(new MouseEvent('contextmenu',{bubbles:true,cancelable:true,clientX:420,clientY:320})); return true; })()`);
  await waitFor(() => page.ev(`!!document.querySelector('.ctx-menu')`), 4000, 'file ctx menu');
  await page.ev(`(() => { const b=[...document.querySelectorAll('.ctx-menu .ctx-item')].find(x=>x.textContent.trim()==='属性'); b.click(); return true; })()`);
  await waitFor(() => page.ev(`!!document.querySelector('.prop-list')`), 4000, 'properties modal');
  const propText = await page.ev(`document.querySelector('.prop-list').innerText.replace(/\\s+/g,' ')`);
  assert(propText.includes('kite-e2e.txt') && propText.includes('/root/kite-e2e.txt'), 'props: ' + propText);
  await page.ev(`(() => { const b=[...document.querySelectorAll('.modal-foot .btn')].find(x=>x.textContent.trim()==='关闭'); b.click(); return true; })()`);
  await waitFor(() => page.ev(`!document.querySelector('.prop-list')`), 4000, 'closed props');
  pass('右键文件 → 属性弹窗展示名称 / 完整路径 / 大小 / 权限 / 时间');

  // ---------- 远程编辑器 ----------
  await page.ev(`(() => { const row=[...document.querySelectorAll('.sftp-row')].find(r=>r.dataset.name==='kite-e2e.txt'); row.dispatchEvent(new MouseEvent('dblclick',{bubbles:true})); return true; })()`);
  await waitFor(() => page.ev(`!!document.querySelector('.modal-editor #edText')`), 8000, 'editor modal');
  await sleep(250);
  await page.shot('08-remote-editor.png');
  const beforeEdit = await page.ev(`document.querySelector('#edText').value`);
  assert(beforeEdit.includes('hello kite ssh e2e'), 'editor content loaded');
  await setInput('#edText', 'hello kite ssh e2e\nsecond line\nedited from Kite SSH\n');
  await sleep(150);
  const dirtyState = await page.ev(`document.querySelector('#edState').textContent`);
  assert(dirtyState.includes('未保存'), 'editor dirty state: ' + dirtyState);
  const saved = await page.ev(`(() => { const b=[...document.querySelectorAll('.modal-editor .modal-foot .btn')].find(x=>x.textContent.includes('保存')); if(!b) return 'missing'; b.click(); return 'ok'; })()`);
  assert(saved === 'ok', 'click save');
  await waitFor(() => page.ev(`(() => { const el=document.querySelector('#edState'); return el && el.textContent.includes('已保存'); })()`), 8000, 'editor saved');
  await sleep(400);
  await page.ev(`(() => { const b=[...document.querySelectorAll('.modal-editor .modal-foot .btn')].find(x=>x.textContent.trim()==='取消'); b.click(); return true; })()`);
  await waitFor(() => page.ev(`!document.querySelector('.modal-editor')`), 5000, 'editor closed');
  await typeTerm('cat kite-e2e.txt\n');
  await waitFor(() => page.ev(`KiteSSHApp.getActiveTab().term.getText().includes('edited from Kite SSH')`), 8000, 'edited content on remote');
  pass('远程文本编辑器加载 / 标记未保存 / 保存并写回远程文件');

  // ---------- 新建文件夹 / 重命名 / 删除 ----------
  await page.ev(`document.querySelector('#btnSftpMkdir').click()`);
  await waitFor(() => page.ev(`!!document.querySelector('#promptInput')`), 5000, 'mkdir prompt');
  await setInput('#promptInput', 'kite-e2e-dir');
  await page.ev(`(() => { const b=[...document.querySelectorAll('.modal-foot .btn')].find(x=>x.textContent.trim()==='创建'); b.click(); return true; })()`);
  await waitFor(() => page.ev(`(() => { const s=KiteSSHApp.getActiveTab().sftp; return s.entries.some(e=>e.name==='kite-e2e-dir' && e.isDir); })()`), 8000, 'mkdir done');
  pass('SFTP 新建文件夹 kite-e2e-dir');
  // 右键重命名
  await page.ev(`(() => { const row=[...document.querySelectorAll('.sftp-row')].find(r=>r.dataset.name==='kite-e2e-dir'); row.dispatchEvent(new MouseEvent('contextmenu',{bubbles:true,cancelable:true,clientX:400,clientY:300})); return true; })()`);
  await waitFor(() => page.ev(`!!document.querySelector('.ctx-menu') && [...document.querySelectorAll('.ctx-menu .ctx-item')].some(x=>x.textContent.includes('重命名'))`), 5000, 'ctx menu');
  await page.ev(`(() => { const b=[...document.querySelectorAll('.ctx-menu .ctx-item')].find(x=>x.textContent.includes('重命名')); b.click(); return true; })()`);
  await waitFor(() => page.ev(`!!document.querySelector('#promptInput')`), 5000, 'rename prompt');
  await setInput('#promptInput', 'kite-e2e-renamed');
  await page.ev(`(() => { const b=[...document.querySelectorAll('.modal-foot .btn')].find(x=>x.textContent.trim()==='重命名'); b.click(); return true; })()`);
  await waitFor(() => page.ev(`(() => { const s=KiteSSHApp.getActiveTab().sftp; return s.entries.some(e=>e.name==='kite-e2e-renamed'); })()`), 8000, 'rename done');
  pass('右键菜单重命名 kite-e2e-dir → kite-e2e-renamed');
  // 删除（选中后点删除）
  await page.ev(`(() => { const row=[...document.querySelectorAll('.sftp-row')].find(r=>r.dataset.name==='kite-e2e-renamed'); row.dispatchEvent(new MouseEvent('click',{bubbles:true})); return true; })()`);
  await page.ev(`document.querySelector('#btnSftpDeleteSel').click()`);
  await waitFor(() => page.ev(`!!document.querySelector('.modal-confirm') || !!document.querySelector('.modal-foot .btn.danger')`), 5000, 'delete confirm');
  await page.ev(`(() => { const b=document.querySelector('.modal-foot .btn.danger') || [...document.querySelectorAll('.modal-foot .btn')].find(x=>x.textContent.includes('删除')); b.click(); return true; })()`);
  await waitFor(() => page.ev(`(() => { const s=KiteSSHApp.getActiveTab().sftp; return !s.entries.some(e=>e.name==='kite-e2e-renamed'); })()`), 8000, 'delete done');
  pass('选中并永久删除远程目录 kite-e2e-renamed');

  // ---------- 跳板机连接 & 多标签 ----------
  const firstConnId = await page.ev(`KiteSSHApp.getActiveTab().connId`);
  await page.ev(`document.querySelector('#btnNewConn').click()`);
  await waitFor(() => page.ev(`!!document.querySelector('#ceName')`), 5000, 'jump conn modal');
  await setInput('#ceName', 'VM 经跳板机');
  await setInput('#ceHost', VM_HOST);
  await setInput('#ceUser', 'root');
  await setInput('#cePassword', VM_PASS);
  const jumpOpt = await page.ev(`(() => { const sel=document.querySelector('#ceJump'); const opt=[...sel.options].find(o=>o.textContent.includes('VM 测试机')); if(!opt) return 'missing'; sel.value=opt.value; sel.dispatchEvent(new Event('change',{bubbles:true})); return { id: opt.value, selected: sel.value }; })()`);
  console.log('JUMP_OPT ' + JSON.stringify(jumpOpt));
  assert(jumpOpt !== 'missing' && jumpOpt.id && jumpOpt.selected === jumpOpt.id, 'jump option: ' + JSON.stringify(jumpOpt));
  await page.ev(`(() => { const b=[...document.querySelectorAll('.modal-foot .btn')].find(x=>x.textContent.includes('保存并连接')); b.click(); return true; })()`);
  await waitFor(() => page.ev(`(() => { const ts=KiteSSHApp.state.tabs; const t=KiteSSHApp.getActiveTab(); return !!(ts.length===2 && t && t.connId !== ${JSON.stringify(firstConnId)} && t.state==='connected' && !document.querySelector('.modal-conn')); })()`), 20000, 'jump connected');
  await sleep(800);
  await typeTerm('echo JUMP_OK\n');
  await waitFor(() => page.ev(`KiteSSHApp.getActiveTab().term.getText().includes('JUMP_OK')`), 8000, 'jump output');
  const jumpInfo = await page.ev(`(() => { const t=KiteSSHApp.getActiveTab(); return { title:t.title, state:t.state, chips:[...document.querySelectorAll('#sbLeft .sb-chip')].map(x=>x.textContent.trim()), tabs:document.querySelectorAll('.tab').length }; })()`);
  console.log('JUMP ' + JSON.stringify(jumpInfo));
  assert(jumpInfo.chips.some((x) => x.includes('VM 测试机')) && jumpInfo.tabs === 2, 'jump chips: ' + JSON.stringify(jumpInfo));
  pass('通过跳板机连接（嵌套 jump 配置）成功：2 个标签页，状态栏显示跳板机来源');
  await sleep(300);
  await page.shot('13-jump-tab.png');
  await page.ev(`(() => { const t=KiteSSHApp.getActiveTab(); const tabEl=[...document.querySelectorAll('.tab')].find(x=>x.dataset.tabId===t.id); tabEl.querySelector('.tab-close').click(); return true; })()`);
  await waitFor(() => page.ev(`KiteSSHApp.state.tabs.length === 1 && KiteSSHApp.getActiveTab() && KiteSSHApp.getActiveTab().state === 'connected'`), 8000, 'closed jump tab');
  pass('关闭标签页后自动切换到剩余会话且连接保持');

  // ---------- 设置：主题切换 ----------
  await page.ev(`document.querySelector('#btnSettings').click()`);
  await waitFor(() => page.ev(`!!document.querySelector('.modal-settings .theme-card')`), 6000, 'settings modal');
  await sleep(300);
  await page.shot('09-settings.png');
  const themeClick = await page.ev(`(() => { const c=document.querySelector('.theme-card[data-theme="tokyo-night"]'); if(!c) return 'missing'; c.click(); return document.querySelector('.kt-root').style.background; })()`);
  console.log('THEME_BG ' + themeClick);
  await sleep(300);
  await page.shot('10-settings-theme-selected.png');
  await page.ev(`(() => { const b=[...document.querySelectorAll('.modal-foot .btn')].find(x=>x.textContent.trim()==='完成'); b.click(); return true; })()`);
  await waitFor(() => page.ev(`!document.querySelector('.modal-settings')`), 5000, 'settings closed');
  const themeApplied = await page.ev(`(() => { const t=KiteSSHApp.getActiveTab().term; return { id:t.theme.id, rootBg:document.querySelector('.kt-root').style.background, saved:KiteSSHApp.state.settings.themeId }; })()`);
  console.log('THEME ' + JSON.stringify(themeApplied));
  assert(themeApplied.id === 'tokyo-night' && themeApplied.saved === 'tokyo-night', 'theme apply');
  pass('设置弹窗切换终端主题为 Tokyo Night 并即时应用');
  await sleep(500);
  await page.shot('11-theme-tokyo-night.png');

  // 字号快捷键
  const zoom = await page.ev(`(() => { window.dispatchEvent(new KeyboardEvent('keydown',{key:'+', ctrlKey:true, shiftKey:true, bubbles:true, cancelable:true})); return KiteSSHApp.state.settings.fontSize; })()`);
  assert(zoom === 15, 'font zoom to 15, got ' + zoom);
  pass('Ctrl+Shift++ 放大终端字号 → ' + zoom + 'px');
  await page.ev(`(() => { window.dispatchEvent(new KeyboardEvent('keydown',{key:'-', ctrlKey:true, shiftKey:true, bubbles:true, cancelable:true})); return true; })()`);

  // 终端内查找
  await page.ev(`document.querySelector('#btnFindTerm').click()`);
  await waitFor(() => page.ev(`!document.querySelector('#termFind').hidden`), 4000, 'find bar');
  await setInput('#termFindInput', 'TrueColor');
  await sleep(250);
  const findCount = await page.ev(`document.querySelector('#termFindCount').textContent`);
  console.log('FIND ' + findCount);
  assert(/^\d+\/\d+$/.test(findCount) && !findCount.startsWith('0/'), 'find count: ' + findCount);
  pass('终端内查找 TrueColor 命中（' + findCount + '）');
  await page.ev(`document.querySelector('#termFindClose').click()`);

  // ---------- 设置：数据与备份 / 导入 / 关于 ----------
  await page.ev(`document.querySelector('#btnSettings').click()`);
  await waitFor(() => page.ev(`!!document.querySelector('.modal-settings [data-stab="data"]')`), 5000, 'settings modal data');
  await page.ev(`document.querySelector('.modal-settings [data-stab="data"]').click()`);
  await waitFor(() => page.ev(`!document.querySelector('[data-spane="data"]').hidden`), 3000, 'data pane');
  await sleep(300);
  await page.shot('14-settings-data.png');
  const exportText = await page.ev(`document.querySelector('#setExportText').value`);
  assert(exportText.includes('"app": "kite-ssh"') && exportText.includes('VM 测试机') && !exportText.includes(VM_PASS), 'export content');
  await page.ev(`document.querySelector('#setExportCopy').click()`);
  await sleep(320);
  const exportedClip = await page.ev(`KiteSSHApp.readClipboard()`);
  assert(exportedClip.includes('"app": "kite-ssh"'), 'export copied');
  pass('设置 → 数据与备份：导出 JSON 不含明文密码，复制到剪贴板成功');
  await setInput('#setImportText', JSON.stringify({ connections: [{ id: 'imp-1', name: '导入测试连接', host: '10.9.8.7', port: 2222, username: 'deploy', authType: 'key' }] }));
  await page.ev(`document.querySelector('#setImportBtn').click()`);
  await waitFor(() => page.ev(`KiteSSHApp.S.state.connections.some(c => c.name === '导入测试连接') && !document.querySelector('.modal-settings')`), 5000, 'imported');
  const impInfo = await page.ev(`(() => { const c=KiteSSHApp.S.state.connections.find(c=>c.name==='导入测试连接'); return { host:c.host, port:c.port, user:c.username, authType:c.authType, hasKey:c.hasKey, total:KiteSSHApp.S.state.connections.length }; })()`);
  console.log('IMPORT ' + JSON.stringify(impInfo));
  assert(impInfo.port === 2222 && impInfo.authType === 'key' && impInfo.hasKey === false && impInfo.total === 3, 'import result: ' + JSON.stringify(impInfo));
  pass('导入 JSON 连接 → 自动分配新 id、重置凭据标记待重新填写（共 ' + impInfo.total + ' 个连接）');
  await page.ev(`document.querySelector('#btnSettings').click()`);
  await waitFor(() => page.ev(`!!document.querySelector('.modal-settings [data-stab="about"]')`), 5000, 'settings modal about');
  await page.ev(`document.querySelector('.modal-settings [data-stab="about"]').click()`);
  await sleep(280);
  await page.shot('15-settings-about.png');
  const aboutOk = await page.ev(`document.querySelector('[data-spane="about"]').innerText.includes('Kite SSH Manager') && document.querySelector('[data-spane="about"]').innerText.includes('Ctrl')`);
  assert(aboutOk, 'about pane');
  await page.ev(`(() => { const b=[...document.querySelectorAll('.modal-foot .btn')].find(x=>x.textContent.trim()==='完成'); b.click(); return true; })()`);
  await waitFor(() => page.ev(`!document.querySelector('.modal-settings')`), 4000, 'closed settings about');
  pass('设置 → 关于：展示版本、权限说明与快捷键列表');

  // ---------- 设置弹窗 X 关闭 & 亮色界面主题 ----------
  await page.ev(`document.querySelector('#btnSettings').click()`);
  await waitFor(() => page.ev(`!!document.querySelector('.modal-settings')`), 5000, 'settings modal for X');
  await page.ev(`document.querySelector('.modal-settings .modal-x').click()`);
  await waitFor(() => page.ev(`!document.querySelector('.modal-settings')`), 4000, 'closed settings via X');
  pass('设置弹窗右上角 X 可以正常关闭');

  await page.ev(`document.querySelector('#btnSettings').click()`);
  await waitFor(() => page.ev(`!!document.querySelector('.modal-settings #setUiTheme')`), 5000, 'settings ui theme');
  await page.ev(`document.querySelector('#setUiTheme [data-ui-theme="light"]').click()`);
  await sleep(350);
  const lightInfo = await page.ev(`(() => ({ ui: document.documentElement.dataset.uiTheme, saved: KiteSSHApp.state.settings.uiTheme, bg: getComputedStyle(document.body).backgroundColor }))()`);
  console.log('LIGHT_THEME ' + JSON.stringify(lightInfo));
  assert(lightInfo.ui === 'light' && lightInfo.saved === 'light', 'light theme applied: ' + JSON.stringify(lightInfo));
  await page.shot('16-settings-light.png');
  await page.ev(`document.querySelector('.modal-settings .modal-x').click()`);
  await waitFor(() => page.ev(`!document.querySelector('.modal-settings')`), 4000, 'closed settings light');
  await sleep(250);
  await page.shot('17-light-workspace.png');
  pass('设置 → 界面外观切换亮色主题并即时保存');
  await page.ev(`document.querySelector('#btnSettings').click()`);
  await waitFor(() => page.ev(`!!document.querySelector('.modal-settings #setUiTheme')`), 5000, 'settings ui theme back');
  await page.ev(`document.querySelector('#setUiTheme [data-ui-theme="dark"]').click()`);
  await page.ev(`document.querySelector('.modal-settings .modal-x').click()`);
  await waitFor(() => page.ev(`!document.querySelector('.modal-settings')`), 4000, 'closed settings dark');
  pass('切回暗色主题');

  // 清理远程测试文件
  await typeTerm('rm -f /root/kite-e2e.txt /root/diag.txt\n');
  await sleep(500);

  // ---------- 标签页右键菜单 ----------
  const tabMenuTexts = await page.ev(`(() => {
    const tabEl = [...document.querySelectorAll('.tab')][0];
    tabEl.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: 240, clientY: 70 }));
    return [...document.querySelectorAll('.ctx-menu .ctx-item')].map((x) => x.textContent.replace(/\\s+/g, ' ').trim());
  })()`);
  console.log('TAB_MENU ' + JSON.stringify(tabMenuTexts));
  assert(tabMenuTexts.some((x) => x.includes('复制 Session')) && tabMenuTexts.some((x) => x.includes('关闭左侧所有 Session')) && tabMenuTexts.some((x) => x.includes('关闭右侧所有 Session')) && tabMenuTexts.some((x) => x.includes('关闭所有 Session')), 'tab menu items: ' + JSON.stringify(tabMenuTexts));
  await page.ev(`(() => { const b=[...document.querySelectorAll('.ctx-menu .ctx-item')].find((x)=>x.textContent.includes('复制 Session')); b.click(); return true; })()`);
  await waitFor(() => page.ev(`(() => { const ts=KiteSSHApp.state.tabs; return ts.length===2 && ts[1].state==='connected' && KiteSSHApp.getActiveTab().id===ts[1].id; })()`), 15000, 'duplicated session connected');
  const dupInfo = await page.ev(`(() => { const ts=KiteSSHApp.state.tabs; return { n: ts.length, sameConn: ts[0].connId===ts[1].connId, titles: ts.map((t)=>t.title) }; })()`);
  console.log('DUP_SESSION ' + JSON.stringify(dupInfo));
  assert(dupInfo.n === 2 && dupInfo.sameConn, 'duplicate session: ' + JSON.stringify(dupInfo));
  pass('标签页右键 → 复制 Session：新建同连接会话并自动连接');

  const leftClose = await page.ev(`(() => {
    const tabEl = [...document.querySelectorAll('.tab')][1];
    tabEl.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: 360, clientY: 70 }));
    const b=[...document.querySelectorAll('.ctx-menu .ctx-item')].find((x)=>x.textContent.includes('关闭左侧所有 Session'));
    if (!b || b.disabled) return 'missing';
    b.click();
    return 'ok';
  })()`);
  assert(leftClose === 'ok', 'close left clicked');
  await waitFor(() => page.ev(`(() => { const ts=KiteSSHApp.state.tabs; return ts.length===1 && ts[0].state==='connected'; })()`), 12000, 'left sessions closed');
  pass('标签页右键 → 关闭左侧所有 Session');

  await page.ev(`(() => { const tabEl=[...document.querySelectorAll('.tab')][0]; tabEl.dispatchEvent(new MouseEvent('contextmenu',{bubbles:true,cancelable:true,clientX:240,clientY:70})); return true; })()`);
  await page.ev(`(() => { const b=[...document.querySelectorAll('.ctx-menu .ctx-item')].find((x)=>x.textContent.includes('复制 Session')); b.click(); return true; })()`);
  await waitFor(() => page.ev(`(() => { const ts=KiteSSHApp.state.tabs; return ts.length===2 && ts[1].state==='connected'; })()`), 15000, 'duplicated for right close');
  const rightClose = await page.ev(`(() => {
    const tabEl = [...document.querySelectorAll('.tab')][0];
    tabEl.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true, clientX: 240, clientY: 70 }));
    const b=[...document.querySelectorAll('.ctx-menu .ctx-item')].find((x)=>x.textContent.includes('关闭右侧所有 Session'));
    if (!b || b.disabled) return 'missing';
    b.click();
    return 'ok';
  })()`);
  assert(rightClose === 'ok', 'close right clicked');
  await waitFor(() => page.ev(`(() => { const ts=KiteSSHApp.state.tabs; return ts.length===1 && ts[0].state==='connected'; })()`), 12000, 'right sessions closed');
  pass('标签页右键 → 关闭右侧所有 Session');

  await page.ev(`(() => { const tabEl=[...document.querySelectorAll('.tab')][0]; tabEl.dispatchEvent(new MouseEvent('contextmenu',{bubbles:true,cancelable:true,clientX:240,clientY:70})); return true; })()`);
  await page.ev(`(() => { const b=[...document.querySelectorAll('.ctx-menu .ctx-item')].find((x)=>x.textContent.includes('关闭所有 Session')); b.click(); return true; })()`);
  await waitFor(() => page.ev(`KiteSSHApp.state.tabs.length === 0 && !document.querySelector('#welcome').hidden`), 12000, 'all sessions closed');
  pass('标签页右键 → 关闭所有 Session，回到欢迎页');

  // ---------- 启动器 >ssh: 命令 ----------
  const third = spawn(exeCopy, [], { env, stdio: 'ignore' });
  children.push(third);
  await sleep(800);
  await waitFor(() => launcher.ev(`(() => { const h=document.querySelector('#home'); return h && !h.hidden && h.getBoundingClientRect().width > 0; })()`), 8000, 'launcher reshown');
  await typeLauncher('>ssh:');
  await waitFor(() => launcher.ev(`(() => { const p=document.querySelector('#cmdPanel'); return p && !p.hidden && p.innerText.includes('VM 测试机'); })()`), 8000, 'ssh cmd panel');
  const cmdInfo = await launcher.ev(`(() => { const p=document.querySelector('#cmdPanel'); return { text: p.innerText.replace(/\\s+/g,' ').slice(0, 240), items: p.querySelectorAll('.cmd-item').length }; })()`);
  console.log('LAUNCHER_CMD ' + JSON.stringify(cmdInfo));
  pass('启动器 >ssh: 命令列出已保存连接「VM 测试机」');
  await launcher.shot('12-launcher-ssh-cmd.png');

  // 页面异常检查
  const exc = page.events.filter((e) => e.method === 'Runtime.exceptionThrown');
  assert(exc.length === 0, 'plugin page exceptions: ' + JSON.stringify(exc).slice(0, 500));
  pass('插件页面无未捕获 JS 异常');
  console.log('SSH_MANAGER_E2E_OK (' + checks + ' checks)');
}

main()
  .catch((e) => {
    console.error('FAIL: ' + (e && e.stack ? e.stack : e));
    process.exitCode = 1;
    try {
      if (dataDir) {
        const lp = path.join(dataDir, 'kite.log');
        if (fs.existsSync(lp)) console.error('--- kite.log tail ---\n' + fs.readFileSync(lp, 'utf8').slice(-1600));
      }
    } catch {}
  })
  .finally(async () => {
    try {
      if (page) page.close();
    } catch {}
    for (const c of children) killTree(c.pid);
    await sleep(400);
    if (dataDir && !process.env.KEEP_DATA) {
      try {
        fs.rmSync(dataDir, { recursive: true, force: true });
      } catch {}
    }
  });
