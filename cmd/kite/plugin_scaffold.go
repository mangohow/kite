package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// 插件脚手架：`kite plugin new <id>` 在当前目录生成一个可运行的插件骨架。
//
// 生成内容：
//   - plugin.json   清单（含启动器命令、> 命令 registryCommands、KV / 剪贴板 / commands 权限与示例设置）
//   - index.html    页面骨架
//   - style.css     与宿主一致的基础样式
//   - app.js        带 token 鉴权的 api() 助手、KV 读写、设置读取，以及 > 命令结果列表 / 按钮动作示例
//
// 新插件完全由 plugin.json + 页面脚本承载：注册 registryCommands、调用
// utools.onCommand / onCommandAction 即可使用启动器下拉列表与按钮动作，不需要修改任何 Go 代码。
//
// 约定：
//   - 插件 id 只能是小写字母、数字、点、下划线与连字符（与 pluginIDPattern 一致）；
//   - 目标目录已存在且非空时拒绝覆盖，避免误删用户文件；
//   - 生成的骨架可直接用「管理页 → 本地开发绑定」指向该目录调试，或 `marketbuild` 打包。

// scaffoldFile 是脚手架要写入的一个文件（相对插件目录）。
type scaffoldFile struct {
	name    string
	content string
}

// scaffoldPlugin 在 dir 目录下生成插件骨架。dir 已存在且非空时返回错误。
func scaffoldPlugin(dir, id string) error {
	if !pluginIDValid(id) {
		return errors.New("无效的插件 id（只能包含小写字母、数字、点、下划线和连字符）")
	}
	info, err := os.Stat(dir)
	switch {
	case err == nil:
		if !info.IsDir() {
			return fmt.Errorf("%s 已存在且不是目录", dir)
		}
		entries, rerr := os.ReadDir(dir)
		if rerr != nil {
			return rerr
		}
		if len(entries) > 0 {
			return fmt.Errorf("%s 已存在且非空，为避免覆盖请换一个目录或 id", dir)
		}
	case os.IsNotExist(err):
		if merr := os.MkdirAll(dir, 0o755); merr != nil {
			return merr
		}
	default:
		return err
	}

	name := humanizePluginName(id)
	for _, f := range scaffoldFiles(id, name) {
		p := filepath.Join(dir, f.name)
		if werr := os.WriteFile(p, []byte(f.content), 0o644); werr != nil {
			return werr
		}
	}
	return nil
}

// humanizePluginName 由 id 派生一个可读的插件名（首字母大写，连字符/下划线转空格）。
func humanizePluginName(id string) string {
	words := strings.FieldsFunc(id, func(r rune) bool { return r == '-' || r == '_' || r == '.' })
	if len(words) == 0 {
		return id
	}
	for i, w := range words {
		if w == "" {
			continue
		}
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

// scaffoldNamespace 由插件 id 派生 > 命令命名空间：与 id 基本一致，
// 保证满足 commandNamespaceRe（^[a-z0-9][a-z0-9._-]{0,31}$）且不与内置命令冲突。
func scaffoldNamespace(id string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(id) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('-')
		}
	}
	ns := strings.TrimLeft(sb.String(), "._-")
	if len(ns) > 28 {
		ns = ns[:28]
	}
	if ns == "" {
		ns = "demo"
	}
	return ns
}

// scaffoldFiles 返回插件骨架的完整文件清单。
func scaffoldFiles(id, name string) []scaffoldFile {
	ns := scaffoldNamespace(id)
	nsKeywords := []string{ns}
	if ns != id {
		nsKeywords = append(nsKeywords, id)
	}
	cmdKeywords := id
	if ns != id {
		cmdKeywords = id + " " + ns
	}
	manifest := PluginManifest{
		ID:          id,
		Name:        name,
		Version:     "0.1.0",
		Description: "一个 Kite 插件示例，演示 > 命令结果列表、KV 存储、插件设置与剪贴板能力。",
		Author:      "you",
		Permissions: []string{"kv", "clipboard", "commands"},
		Commands: []PluginCommand{
			{
				ID:       "open",
				Title:    name,
				Subtitle: "示例插件 · 点击打开",
				Keywords: cmdKeywords,
			},
		},
		RegistryCommands: []PluginRegistryCommand{
			{
				Namespace: ns,
				Label:     name + " 命令",
				Hint:      "输入关键词体验结果列表（如 >" + ns + ":hello）",
				Keywords:  nsKeywords,
			},
		},
		Settings: []PluginSetting{
			{
				Key:         "greeting",
				Label:       "问候语",
				Type:        "string",
				Description: "展示在页面顶部的问候文字",
				Default:     "你好，Kite",
			},
		},
	}
	// 不转义 HTML 字符（> / < / &），plugin.json 里的提示文案保持可读。
	var mb bytes.Buffer
	enc := json.NewEncoder(&mb)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(manifest)

	return []scaffoldFile{
		{name: "plugin.json", content: mb.String()},
		{name: "index.html", content: scaffoldIndexHTML(name, ns)},
		{name: "style.css", content: scaffoldStyleCSS},
		{name: "app.js", content: strings.ReplaceAll(scaffoldAppJS, "__NAMESPACE__", ns)},
	}
}

// scaffoldIndexHTML 生成插件页面骨架（带 topbar + 一个示例输入/按钮 + toast）。
func scaffoldIndexHTML(name, ns string) string {
	return `<!doctype html>
<html lang="zh-CN">
  <head>
    <meta charset="UTF-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1.0" />
    <title>` + name + `</title>
    <link rel="stylesheet" href="style.css" />
  </head>
  <body>
    <header class="topbar">
      <div class="brand">
        <span class="logo">
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
            <path d="M12 3l1.8 5.2L19 10l-5.2 1.8L12 17l-1.8-5.2L5 10l5.2-1.8z" />
          </svg>
        </span>
        <div class="brand-text"><b id="pluginName">` + name + `</b><span class="muted">示例插件</span></div>
      </div>
    </header>

    <main class="main">
      <section class="card">
        <h1 id="greeting">…</h1>
        <p class="muted">这是一个 Kite 插件骨架，演示了 <code>KV 存储</code>、<code>插件设置</code>、<code>剪贴板</code> 与启动器 <code>&gt; 命令结果列表</code>：按快捷键唤出启动器后输入 <code>&gt;` + ns + `:hello</code> 试试。</p>

        <div class="row">
          <input id="note" type="text" placeholder="记点什么…" />
          <button class="btn primary" id="btnSave">保存到 KV</button>
        </div>

        <div class="divider"></div>

        <div class="row">
          <input id="clip" type="text" placeholder="要复制到剪贴板的内容" />
          <button class="btn" id="btnCopy">复制</button>
        </div>

        <p class="muted" id="kvHint">上次保存的值：—</p>
      </section>
    </main>

    <div id="toast" class="toast" hidden></div>
    <script src="app.js"></script>
  </body>
</html>
`
}

// scaffoldStyleCSS 是插件骨架样式（与宿主设计系统一致，支持明暗主题）。
const scaffoldStyleCSS = `:root {
  color-scheme: light dark;
  --bg: #f5f6f9; --panel: #ffffff; --panel-2: #f1f3f6;
  --text: #151821; --muted: #69707e; --faint: #98a0ad;
  --border: rgba(15, 23, 42, 0.08); --border-2: rgba(15, 23, 42, 0.14);
  --accent: #3b6cff; --accent-2: #7c5cff; --accent-soft: rgba(59, 108, 255, 0.1);
  --danger: #e5484d; --code: #f6f7fa;
  font-family: "Segoe UI Variable Text", "Segoe UI", system-ui, "PingFang SC", "Microsoft YaHei UI", sans-serif;
}
@media (prefers-color-scheme: dark) {
  :root {
    --bg: #101217; --panel: #171a21; --panel-2: #1e222b;
    --text: #eef1f6; --muted: #8f97a6; --faint: #666e7d;
    --border: rgba(255, 255, 255, 0.08); --border-2: rgba(255, 255, 255, 0.14);
    --accent: #6e86ff; --accent-2: #9b7dff; --accent-soft: rgba(110, 134, 255, 0.14);
    --danger: #ff6b6b; --code: #12151b;
  }
}
* { box-sizing: border-box; }
html, body { height: 100%; }
body {
  margin: 0; font: 13px/1.5 "Segoe UI Variable Text", "Segoe UI", system-ui, "PingFang SC", "Microsoft YaHei UI", sans-serif;
  background: var(--bg); color: var(--text); display: flex; flex-direction: column; overflow: hidden;
  -webkit-font-smoothing: antialiased;
}
button, input { font: inherit; color: inherit; }
.muted { color: var(--muted); }

.topbar { display: flex; align-items: center; height: 48px; padding: 0 16px; border-bottom: 1px solid var(--border); flex: none; }
.brand { display: flex; align-items: center; gap: 10px; }
.logo { width: 28px; height: 28px; border-radius: 8px; display: grid; place-items: center; color: #fff;
  background: linear-gradient(135deg, var(--accent), var(--accent-2)); }
.logo svg { width: 16px; height: 16px; }
.brand-text { display: flex; flex-direction: column; line-height: 1.2; }
.brand-text b { font-size: 13px; }
.brand-text span { font-size: 11px; color: var(--faint); }

.main { flex: 1; overflow: auto; padding: 20px; }
.card { max-width: 560px; margin: 0 auto; background: var(--panel); border: 1px solid var(--border);
  border-radius: 14px; padding: 24px; box-shadow: 0 1px 2px rgba(15, 23, 42, 0.05); }
.card h1 { margin: 0 0 6px; font-size: 18px; }
.card p { margin: 0 0 16px; }
.card code { background: var(--code); padding: 2px 6px; border-radius: 5px; font-size: 12px; }

.row { display: flex; gap: 8px; margin-bottom: 12px; }
.row input { flex: 1; height: 34px; padding: 0 12px; border: 1px solid var(--border-2); border-radius: 9px;
  background: var(--panel); outline: none; }
.row input:focus { border-color: var(--accent); box-shadow: 0 0 0 3px var(--accent-soft); }
.divider { height: 1px; background: var(--border); margin: 16px 0; }

.btn { height: 34px; padding: 0 16px; border: 1px solid var(--border-2); border-radius: 9px; background: var(--panel);
  cursor: pointer; font-weight: 500; }
.btn:hover { background: var(--panel-2); }
.btn.primary { border: 0; color: #fff; background: linear-gradient(135deg, var(--accent), var(--accent-2)); }
.btn.primary:hover { filter: brightness(1.06); }

.toast { position: fixed; left: 50%; bottom: 24px; transform: translateX(-50%); padding: 8px 16px; border-radius: 999px;
  background: #171a21; color: #fff; font-size: 12.5px; box-shadow: 0 8px 24px rgba(0,0,0,.25); z-index: 999; }
.toast.error { background: var(--danger); }
`

// scaffoldAppJS 是插件骨架脚本：token 鉴权、KV 读写、设置读取、剪贴板示例。
const scaffoldAppJS = `const TOKEN = new URLSearchParams(location.hash.slice(1) || location.search.slice(1)).get("token") || "";
const $ = (sel) => document.querySelector(sel);

async function api(path, body, method) {
  const opts = {
    method: method || (body !== undefined ? "POST" : "GET"),
    headers: { "X-Kite-Token": TOKEN },
  };
  if (body !== undefined) {
    opts.headers["Content-Type"] = "application/json";
    opts.body = JSON.stringify(body);
  }
  const res = await fetch(path, opts);
  let data = null;
  try { data = await res.json(); } catch {}
  if (!res.ok) throw new Error((data && data.error) || "请求失败：" + res.status);
  return data;
}

let toastTimer;
function toast(msg, isError) {
  const el = $("#toast");
  el.textContent = msg;
  el.className = "toast" + (isError ? " error" : "");
  el.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => (el.hidden = true), 2600);
}

// 读取插件设置（管理页里配置的值），接口返回 { settings: { key: value } }
async function loadGreeting() {
  try {
    const r = await api("/api/plugin/settings");
    const v = r && r.settings && r.settings.greeting;
    $("#greeting").textContent = v || "你好，Kite";
  } catch (e) {
    $("#greeting").textContent = "你好，Kite";
  }
}

// KV 存储示例：读回上次保存的值
async function loadKV() {
  try {
    const r = await api("/api/kv/note");
    if (r && r.value !== undefined && r.value !== null) {
      $("#kvHint").textContent = "上次保存的值：" + String(r.value);
    }
  } catch {}
}

$("#btnSave").addEventListener("click", async () => {
  const v = $("#note").value.trim();
  if (!v) return toast("先输入点内容", true);
  try {
    await api("/api/kv/note", { value: v });
    $("#note").value = "";
    $("#kvHint").textContent = "上次保存的值：" + v;
    toast("已保存到 KV");
  } catch (e) { toast(e.message, true); }
});

$("#btnCopy").addEventListener("click", async () => {
  const v = $("#clip").value;
  if (!v) return toast("先输入要复制的内容", true);
  try {
    await api("/api/clipboard", { text: v });
    toast("已复制到剪贴板");
  } catch (e) { toast(e.message, true); }
});

// ---------- > 命令结果列表（宿主提供下拉列表与按钮，插件只需注册处理器） ----------
// plugin.json 的 registryCommands 已声明命名空间 "__NAMESPACE__"（需要 commands 权限）。
// 启动器输入 >__NAMESPACE__:hello（或 "__NAMESPACE__ hello"）后，宿主防抖调用这里返回列表：
// 每项支持 icon（内置图标名或 data:image/... URL）、title、subtitle（标题下小字）、
// defaultAction（单击列表项与按 Enter 触发的默认动作）与 buttons（右侧按钮）。
if (window.utools && typeof window.utools.onCommand === "function") {
  window.utools.onCommand("__NAMESPACE__", async (query) => {
    const q = String(query == null ? "" : query).trim();
    if (!q) return { items: [], message: "输入关键词开始演示（例如 >__NAMESPACE__:hello）" };
    const items = [1, 2, 3].map((i) => ({
      id: q + "-" + i,
      icon: "spark",
      title: q + " · 结果 " + i,
      subtitle: "演示结果：单击或回车触发默认动作，右侧按钮触发各自动作",
      defaultAction: "open",
      buttons: [
        { id: "open", label: "打开", icon: "external", primary: true },
        { id: "copy", label: "复制标题", icon: "copy" },
      ],
    }));
    return { items, message: "共 " + items.length + " 条（示例结果）" };
  });

  // 动作回调：鼠标单击列表项与 Enter 是同一个事件（action = defaultAction）；
  // 右侧按钮点击时 action = 按钮 id。返回 { ok, error?, title?, text?, copy?, keepOpen? }：
  //   copy     宿主写入系统剪贴板（插件无需 clipboard 权限），copied 为 true；
  //   keepOpen 为 true 时启动器保持打开并在结果区显示 title / text，否则成功后自动收起。
  window.utools.onCommandAction("__NAMESPACE__", async ({ query, itemId, action }) => {
    if (action === "copy") {
      return { ok: true, copy: itemId, keepOpen: true, text: "已复制：" + itemId };
    }
    if (action === "open" || action === "default") {
      return { ok: true, keepOpen: true, title: "已打开", text: "打开 " + itemId + "（query=" + query + "）" };
    }
    return { ok: false, error: "不支持的操作：" + action };
  });
}

loadGreeting();
loadKV();
`

// runPluginNew 处理 `kite plugin new <id>` 子命令（args 为 "plugin" 之后的参数），返回进程退出码。
// 支持 `kite plugin new <id>` 与 `kite plugin create <id>` 两种写法。
func runPluginNew(args []string) int {
	// args[0] 应为 "new" 或 "create"（子子命令），其后是插件 id。
	sub := ""
	var idArg string
	if len(args) > 0 {
		sub = args[0]
	}
	if sub == "new" || sub == "create" {
		if len(args) > 1 {
			idArg = args[1]
		}
	} else if len(args) > 0 {
		// 允许省略 new：kite plugin <id>
		idArg = args[0]
	}
	if idArg == "" {
		fmt.Fprintln(os.Stderr, "用法：kite plugin new <id>")
		fmt.Fprintln(os.Stderr, "  在当前目录创建 <id> 插件骨架（plugin.json / index.html / style.css / app.js）")
		return 2
	}
	id := strings.TrimSpace(idArg)
	dir := filepath.Join(".", id)
	if err := scaffoldPlugin(dir, id); err != nil {
		fmt.Fprintf(os.Stderr, "kite: 创建插件失败：%v\n", err)
		return 1
	}
	fmt.Printf("已创建插件 %s 于 %s\n", id, dir)
	fmt.Printf("下一步：\n  1) 编辑 %s/plugin.json 与 app.js\n", id)
	fmt.Printf("  2) 在插件管理页「本地开发绑定」指向 %s 即可热调试\n", dir)
	fmt.Printf("  3) 打包发布用 cmd/marketbuild\n")
	return 0
}
