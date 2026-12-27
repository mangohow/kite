// 启动器界面多语言（zh-CN / en）：以中文原文为 key，英文缺失时回退中文。
export type Lang = "zh-CN" | "en";

let current: Lang = "zh-CN";

const EN: Record<string, string> = {
  // 静态界面
  "搜索命令、插件和应用…（输入 > 进入命令补全）": "Search commands, plugins and apps… (type > for commands)",
  "常用": "Frequent",
  "已固定": "Pinned",
  "右键图标可取消固定": "Right-click to unpin",
  "工具与插件": "Tools & Plugins",
  "快捷启动": "Quick Launch",
  "添加常用程序，一键启动": "Pin your favorite programs for one-key launch",
  "添加快捷启动": "Add Quick Launch",
  "添加": "Add",
  "移除": "Remove",
  "已添加": "Added",
  "已安装应用": "Installed app",
  "已安装的程序": "Installed programs",
  "已添加快捷启动": "Added shortcuts",
  "搜索已安装的程序…": "Search installed programs…",
  "从可执行文件添加…": "Add from executable…",
  "还没有添加快捷启动": "No quick launch items yet",
  "没有匹配的已安装程序": "No matching installed programs",
  "没有读取到已安装的程序，可使用「从可执行文件添加…」": "No installed programs found; use “Add from executable…”",
  "读取已安装程序失败：{0}": "Failed to load installed programs: {0}",
  "添加失败：{0}": "Add failed: {0}",
  "移除失败：{0}": "Remove failed: {0}",
  "该程序已在快捷启动中": "This program is already in Quick Launch",
  "关闭": "Close",
  "Chrome 书签": "Chrome Bookmark",
  "右键图标可固定到首页": "Right-click to pin to home",
  "没有找到匹配的结果": "No matching results",
  "换个关键词试试，或搜索「插件」管理已安装的扩展": "Try another keyword, or search “plugins” to manage extensions",
  "选择": "Select",
  "执行 / 运行": "Run",
  "切换按钮": "Switch button",
  "固定": "Pin",
  "收起": "Hide",
  "未注册": "Unbound",
  // 动态：命令补全与结果列表
  "全部": "All",
  "授权": "Authorize",
  "重新授权": "Re-authorize",
  "正在准备…": "Preparing…",
  "正在搜索…": "Searching…",
  "正在搜索": "Searching",
  "命令执行失败": "Command failed",
  "需要授权": "Authorization required",
  "按回车打开浏览器授权": "Press Enter to authorize in browser",
  "没有匹配的结果": "No matching results",
  "还没有输入关键词": "Type a keyword to start",
  "输入关键词开始搜索": "Type a keyword to search",
  "检测到内容，按 ↵ 用命令处理 · {0}": "Content detected · press ↵ to run a command · {0}",
  "输入前缀、子序列或拼音首字母继续筛选": "Type a prefix or initials to filter",
  "（无输出）": "(no output)",
  // 动作 / 执行反馈
  "正在执行 {0}…": "Running {0}…",
  "正在执行「{1}」…": "Running “{1}”…",
  "正在执行命令…": "Running command…",
  "执行失败：{0}": "Failed: {0}",
  "未知错误": "Unknown error",
  "点击此处或按 Enter 打开浏览器重新授权 {0}": "Click here or press Enter to re-authorize {0} in browser",
  "已复制到剪贴板": "Copied to clipboard",
  "正在打开浏览器授权 {0}…": "Opening browser to authorize {0}…",
  "授权失败：{0}": "Authorization failed: {0}",
  "点击打开设置，自定义全局快捷键": "Click to open settings and customize the shortcut",
};

export function setLang(lang: string | null | undefined): Lang {
  const next: Lang = lang === "en" ? "en" : "zh-CN";
  current = next;
  document.documentElement.lang = next;
  return next;
}

export function getLang(): Lang {
  return current;
}

/** t 翻译文本；{0} {1} 会被后续参数替换。 */
export function t(key: string, ...args: Array<string | number>): string {
  let out = current === "en" ? EN[key] ?? key : key;
  args.forEach((v, i) => {
    out = out.split(`{${i}}`).join(String(v));
  });
  return out;
}

/** applyStaticI18n 刷新带 data-i18n / data-i18n-ph / data-i18n-title 的静态节点。 */
export function applyStaticI18n(root: ParentNode = document): void {
  root.querySelectorAll<HTMLElement>("[data-i18n]").forEach((el) => {
    el.textContent = t(el.dataset.i18n || "");
  });
  root.querySelectorAll<HTMLElement>("[data-i18n-ph]").forEach((el) => {
    el.setAttribute("placeholder", t(el.dataset.i18nPh || ""));
  });
  root.querySelectorAll<HTMLElement>("[data-i18n-title]").forEach((el) => {
    el.setAttribute("title", t(el.dataset.i18nTitle || ""));
  });
}
