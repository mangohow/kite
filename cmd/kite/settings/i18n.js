/* 设置页界面多语言（zh-CN / en）：按文本与属性精确匹配翻译，未收录的动态文案保持中文。 */
(function () {
  "use strict";
  var EN = {
    // 导航与快捷键
    "设置": "Settings",
    "偏好设置": "Preferences",
    "快捷键": "Shortcut",
    "外观": "Appearance",
    "文件搜索": "File Search",
    "后台任务": "Background Tasks",
    "大模型": "LLM",
    "Agent": "Agent",
    "Agent 上下文与限制": "Agent Context & Limits",
    "全局生效：修改后所有插件的 Agent 会话都使用这里的配置": "Applies globally to Agent sessions of all plugins",
    "上下文窗口（tokens）": "Context window (tokens)",
    "模型可接收的总上下文预算，默认 32000；范围 1024–2000000。": "Total context budget the model can receive. Default 32000; range 1024–2000000.",
    "压缩触发比例（%）": "Compression trigger (%)",
    "估算上下文达到窗口的该比例时，自动把较早消息压缩为摘要，默认 70%。": "When estimated context reaches this percentage of the window, older messages are summarized automatically. Default 70%.",
    "单次运行最大步数": "Max steps per run",
    "一次用户消息内最多进行多少轮模型 / 工具调用，默认 8。": "Maximum model / tool steps per user message. Default 8.",
    "工具结果最大字符数": "Max tool result characters",
    "单次工具返回给模型的最大字符数，超出会截断并保存完整工件，默认 24000。": "Maximum characters of a single tool result sent to the model; longer results are truncated and saved as artifacts. Default 24000.",
    "恢复默认": "Reset to defaults",
    "保存设置": "Save settings",
    "设置 · Kite": "Settings · Kite",
    "修改会立即影响新的与正在进行的 Agent 运行；上下文压缩只影响发送给模型的视图，完整历史仍保留在会话记录中。": "Changes affect new and in-progress Agent runs immediately; compression only changes the model view and keeps full history.",
    "保存后对所有插件立即生效（包括进行中运行的下一步）；上下文压缩只影响发送给模型的视图，完整历史仍保留在会话记录中。": "Applies to all plugins immediately after saving (including the next step of in-progress runs); compression only affects the model view while full history is kept.",
    "全局快捷键": "Global Shortcut",
    "随时唤起启动器": "Open the launcher anytime",
    "当前生效": "Current",
    "录制": "Record",
    "点击录制后直接按组合键；留空保存为自动选择": "Click Record and press a key combination; leave empty to auto-select",
    "恢复自动": "Auto",
    "保存": "Save",
    "取消": "Cancel",
    // 外观
    "启动器外观": "Launcher Appearance",
    "窗口不透明度与壁纸": "Window opacity, theme, wallpaper and language",
    "恢复默认": "Reset",
    "搜索命令、插件和应用…": "Search commands, plugins and apps…",
    "插件": "Plugins",
    "实时预览": "Live preview",
    "不透明度": "Opacity",
    "整个启动器窗口": "Whole launcher window",
    "壁纸": "Wallpaper",
    "选择预设或自己的图片": "Pick a preset or your own image",
    "默认": "Default",
    "极光": "Aurora",
    "暮色": "Dusk",
    "深海": "Ocean",
    "薄荷": "Mint",
    "余烬": "Ember",
    "午夜": "Night",
    "自定义": "Custom",
    "主题": "Theme",
    "跟随系统": "System",
    "浅色": "Light",
    "深色": "Dark",
    "壁纸模糊度": "Wallpaper blur",
    "壁纸压暗": "Wallpaper dim",
    "界面语言": "Language",
    "简体中文": "简体中文",
    // 文件搜索
    "内置绿色版 Everything · 外部 Everything HTTP · es.exe · 最小索引": "Bundled Everything · External Everything HTTP · es.exe · Minimal index",
    "检测通道": "Test channels",
    "保存设置": "Save settings",
    "额外索引目录": "Extra index folders",
    "内置 Everything 默认索引所有本地磁盘（C:/、D:/ …）；这里可补充网络共享 / 移动硬盘等额外目录。最小索引（兜底）只扫描常用目录与这些目录": "Bundled Everything indexes all local fixed drives (C:/, D:/ …); add network shares or removable drives here. The fallback minimal index only scans common folders and these folders.",
    "添加": "Add",
    "浏览…": "Browse…",
    "高级：外部 Everything HTTP 与 es.exe": "Advanced: external Everything HTTP and es.exe",
    "Everything 主机": "Everything host",
    "Everything HTTP 端口": "Everything HTTP port",
    "es.exe 路径": "es.exe path",
    "本机已运行 Everything 时，内置 es.exe 可复用其完整索引（包括未加入上面索引目录的磁盘）。": "When Everything is already running on this PC, the bundled es.exe can reuse its full index (including drives not listed above).",
    "测试搜索": "Test search",
    "使用已保存的配置执行一次真实文件搜索，并显示命中的通道": "Run a real file search with saved settings and show which channel answered",
    "搜索测试": "Search",
    // 后台任务
    "插件声明的定时 / 间隔 / 一次性任务（宿主集中调度与记录）": "Scheduled / interval / one-shot tasks declared by plugins (host-scheduled and logged)",
    "刷新": "Refresh",
    "还没有后台任务": "No background tasks yet",
    "插件调用 kite.requestSchedule 注册任务后会显示在这里": "Tasks registered via kite.requestSchedule will appear here",
    "运行记录": "Run history",
    "最近 50 次执行": "Last 50 runs",
    "关闭": "Close",
    // 大模型
    "OpenAI 兼容接口 · API Key 仅保存在本机": "OpenAI-compatible API · API keys stay on this PC",
    "＋ 添加模型": "+ Add model",
    "还没有模型": "No models yet",
    "添加后可在这里设为默认、测试连通性或编辑": "Add one to make it default, test connectivity or edit it",
    "添加模型": "Add model",
    "兼容 OpenAI": "OpenAI-compatible",
    "快速填充": "Quick fill",
    "通义千问": "Qwen",
    "名称": "Name",
    "模型名": "Model",
    "接口地址": "Base URL",
    "清除已保存的 API Key": "Clear saved API key",
    "加密保存，保存后不再回显。": "Stored encrypted; never shown again after saving.",
    "测试连接": "Test connection",
    "设置 · Kite": "Settings · Kite",
    // 占位符
    "例如 Ctrl+Alt+Space": "e.g. Ctrl+Alt+Space",
    "例如 Ctrl+Space": "e.g. Ctrl+Space",
    "输入额外目录路径，例如 \\server\\share 或 E:/Projects": "Extra folder path, e.g. \\\\server\\share or E:/Projects",
    "127.0.0.1（留空探测本机 80 / 8080）": "127.0.0.1 (empty auto-detects local 80 / 8080)",
    "0 = 自动探测": "0 = auto-detect",
    "留空使用 PATH / 内置 es.exe": "Empty uses PATH / bundled es.exe",
    "输入文件名关键词，例如 report": "File name keyword, e.g. report",
    "例如：DeepSeek 对话": "e.g. DeepSeek Chat",
    "sk-…（本地模型可留空）": "sk-… (leave empty for local models)",
    // 常见动态
    "加载中…": "Loading…",
    "保存中…": "Saving…",
    "已保存": "Saved",
    "已应用": "Applied",
    "加载失败": "Failed to load",
    "保存失败": "Failed to save",
    "未注册（快捷键冲突）": "Not registered (shortcut conflict)",
    "跟随系统或强制浅色 / 深色": "Follow system or force light / dark",
    "启动器与设置页": "Launcher and settings",
    "0–24 像素": "0–24 px",
    "0–80%": "0–80%",
    "软件更新": "Software Update",
    "检查并安装经过 Ed25519 签名的官方新版本": "Check for and install new official builds signed with Ed25519",
    "当前版本": "Current version",
    "检查更新": "Check for updates",
    "下载并安装更新": "Download and install",
    "发布构建会从签名更新源检查新版本；普通开发构建未启用自动更新。": "Release builds check the signed update feed; regular development builds have updates disabled.",
    "正在检查更新…": "Checking for updates…",
    "已是最新版本": "Up to date",
    "发现新版本": "New version available",
    "正在下载并安装更新，请稍候，不要关闭 Kite…": "Downloading and installing the update. Please keep Kite open…",
  };
  var lang = "zh-CN";
  var origText = new WeakMap();
  var origAttr = new WeakMap();
  var ATTRS = ["placeholder", "title", "aria-label"];
  var SKIP = new Set(["SCRIPT", "STYLE", "CODE", "PRE", "TEXTAREA"]);
  var applying = false;

  function tr(s) {
    var k = String(s || "").trim();
    if (!k) return null;
    return Object.prototype.hasOwnProperty.call(EN, k) ? EN[k] : null;
  }

  function applyNode(node) {
    if (node.nodeType === 3) {
      var p = node.parentElement;
      if (p && SKIP.has(p.tagName)) return;
      if (!origText.has(node)) origText.set(node, node.nodeValue);
      var orig = origText.get(node);
      if (!orig || !/[\u4e00-\u9fff]/.test(orig)) return;
      var out = orig;
      if (lang === "en") {
        var m = orig.match(/^(\s*)([\s\S]*?)(\s*)$/);
        var t = m ? tr(m[2]) : null;
        if (t != null) out = m[1] + t + m[3];
      }
      if (node.nodeValue !== out) node.nodeValue = out;
    } else if (node.nodeType === 1) {
      var el = node;
      var map = origAttr.get(el);
      if (!map) { map = {}; origAttr.set(el, map); }
      ATTRS.forEach(function (a) {
        var v = el.getAttribute(a);
        if (v == null || !/[\u4e00-\u9fff]/.test(v)) return;
        if (!(a in map)) map[a] = v;
        var orig = map[a];
        var m = orig.match(/^(\s*)([\s\S]*?)(\s*)$/);
        var t = lang === "en" && m ? tr(m[2]) : null;
        var next = t != null ? m[1] + t + m[3] : orig;
        // 只在值变化时写回，避免 setAttribute 相同值不断触发 MutationObserver 形成死循环
        if (el.getAttribute(a) !== next) el.setAttribute(a, next);
      });
    }
  }

  function walk(root) {
    if (!root) return;
    var tw = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    var nodes = [];
    while (tw.nextNode()) nodes.push(tw.currentNode);
    nodes.forEach(applyNode);
    if (root.nodeType === 1) {
      var els = [root].concat(Array.prototype.slice.call(root.querySelectorAll("*")));
      els.forEach(applyNode);
    }
  }

  var pending = false;
  function scheduleApply(root) {
    if (pending || applying) return;
    pending = true;
    requestAnimationFrame(function () {
      pending = false;
      if (lang !== "en") return;
      applying = true;
      walk(root || document.body);
      applying = false;
    });
  }

  function setLang(next) {
    lang = next === "en" ? "en" : "zh-CN";
    document.documentElement.lang = lang;
    applying = true;
    walk(document.body);
    applying = false;
  }

  function initObserver() {
    if (!("MutationObserver" in window)) return;
    var mo = new MutationObserver(function (muts) {
      if (applying || lang !== "en") return;
      for (var i = 0; i < muts.length; i++) {
        var m = muts[i];
        if (m.type === "childList") {
          for (var j = 0; j < m.addedNodes.length; j++) {
            var n = m.addedNodes[j];
            if (n.nodeType === 3) { applying = true; applyNode(n); applying = false; }
            else if (n.nodeType === 1) scheduleApply(n);
          }
        }
      }
    });
    // 只观察 DOM 变化（不再观察属性变化），属性翻译在 walk 中处理
    mo.observe(document.body, { childList: true, subtree: true, characterData: true });
  }

  window.KiteI18n = {
    setLang: setLang,
    getLang: function () { return lang; },
    t: function (key, fallback) {
      if (lang === "en") {
        var v = tr(key);
        if (v != null) return v;
      }
      return fallback == null ? key : fallback;
    },
    apply: function () { walk(document.body); },
  };
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", initObserver);
  else initObserver();
})();
