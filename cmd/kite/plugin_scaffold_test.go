package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestScaffoldPluginFiles 校验 `kite plugin new` 生成的骨架文件齐全、清单可解析且内容符合约定。
func TestScaffoldPluginFiles(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo-notes")
	if err := scaffoldPlugin(dir, "demo-notes"); err != nil {
		t.Fatalf("scaffoldPlugin: %v", err)
	}
	for _, name := range []string{"plugin.json", "index.html", "style.css", "app.js"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Size() == 0 {
			t.Errorf("缺少或空的文件 %s (err=%v)", name, err)
		}
	}

	raw, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m PluginManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("plugin.json 无法解析: %v\n%s", err, raw)
	}
	if m.ID != "demo-notes" {
		t.Errorf("ID = %q, want demo-notes", m.ID)
	}
	if m.Name != "Demo Notes" {
		t.Errorf("Name = %q, want Demo Notes", m.Name)
	}
	if m.Version != "0.1.0" {
		t.Errorf("Version = %q, want 0.1.0", m.Version)
	}
	hasPerm := func(p string) bool {
		for _, x := range m.Permissions {
			if x == p {
				return true
			}
		}
		return false
	}
	if !hasPerm("kv") || !hasPerm("clipboard") || !hasPerm("commands") {
		t.Errorf("permissions = %v, want kv + clipboard + commands", m.Permissions)
	}
	if len(m.Commands) != 1 || m.Commands[0].ID != "open" {
		t.Errorf("commands = %+v, want 一条 open 命令", m.Commands)
	}
	// 新插件脚手架默认声明一条 > 命令，开箱即可接入启动器结果列表（无需改 Go 代码）。
	if len(m.RegistryCommands) != 1 {
		t.Fatalf("registryCommands = %+v, want 一条", m.RegistryCommands)
	}
	rc := m.RegistryCommands[0]
	if rc.Namespace != "demo-notes" || rc.Label != "Demo Notes 命令" || !strings.Contains(rc.Hint, ">demo-notes:hello") {
		t.Errorf("registryCommands[0] = %+v", rc)
	}
	if len(rc.Keywords) == 0 || rc.Keywords[0] != "demo-notes" {
		t.Errorf("registryCommands keywords = %v", rc.Keywords)
	}
	if len(m.Settings) != 1 || m.Settings[0].Key != "greeting" {
		t.Errorf("settings = %+v, want 一项 greeting 设置", m.Settings)
	}
	if m.Settings[0].Default != "你好，Kite" {
		t.Errorf("greeting default = %v", m.Settings[0].Default)
	}

	app, _ := os.ReadFile(filepath.Join(dir, "app.js"))
	if !strings.Contains(string(app), "X-Kite-Token") {
		t.Error("app.js 应包含 token 鉴权约定（X-Kite-Token）")
	}
	if !strings.Contains(string(app), "/api/kv/note") {
		t.Error("app.js 应演示 /api/kv/note 用法")
	}
	appStr := string(app)
	for _, want := range []string{
		`utools.onCommand("demo-notes"`, `utools.onCommandAction("demo-notes"`,
		`defaultAction`, `buttons`, `keepOpen`, `copy: itemId`,
	} {
		if !strings.Contains(appStr, want) {
			t.Errorf("app.js 缺少 > 命令结果列表示例片段 %q", want)
		}
	}
	if strings.Contains(appStr, "__NAMESPACE__") {
		t.Error("app.js 仍残留未替换的 __NAMESPACE__ 占位符")
	}
	html, _ := os.ReadFile(filepath.Join(dir, "index.html"))
	if !strings.Contains(string(html), "&gt;demo-notes:hello") {
		t.Errorf("index.html 应提示 >demo-notes:hello 演示（got %s）", string(html))
	}
}

// TestScaffoldNamespaceRules 校验由插件 id 派生 > 命令命名空间的边界。
func TestScaffoldNamespaceRules(t *testing.T) {
	cases := map[string]string{
		"demo-notes": "demo-notes",
		"a.b_c-d":    "a.b_c-d",
		".hidden":    "hidden",
		"":           "demo",
		"-_-":        "demo",
	}
	for in, want := range cases {
		if got := scaffoldNamespace(in); got != want {
			t.Errorf("scaffoldNamespace(%q) = %q, want %q", in, got, want)
		}
	}
	if got := scaffoldNamespace("abcdefghijklmnopqrstuvwxyz0123456789"); len(got) > 28 {
		t.Errorf("namespace length = %d, want <= 28", len(got))
	}
	for _, in := range []string{"demo-notes", ".hidden", "a.b_c-d"} {
		ns := scaffoldNamespace(in)
		if !commandNamespaceRe.MatchString(ns) {
			t.Errorf("scaffoldNamespace(%q) = %q violates commandNamespaceRe", in, ns)
		}
	}
}

// TestScaffoldPluginCommandListWithoutGoChanges 证明：仅靠 kite plugin new 生成的新插件，
// 不改任何 Go 代码即可出现在 > 命令系统，并通过列表 / 动作协议驱动下拉结果与按钮。
func TestScaffoldPluginCommandListWithoutGoChanges(t *testing.T) {
	_ = setupSubsystemHarness(t)

	srcDir := filepath.Join(t.TempDir(), "fresh-cmd")
	if err := scaffoldPlugin(srcDir, "fresh-cmd"); err != nil {
		t.Fatalf("scaffoldPlugin: %v", err)
	}
	if err := setDevLink("fresh-cmd", srcDir); err != nil {
		t.Fatalf("setDevLink: %v", err)
	}
	loadPlugins()
	p := findPlugin("fresh-cmd")
	if p == nil || len(p.RegistryCommands) != 1 || p.RegistryCommands[0].Namespace != "fresh-cmd" {
		t.Fatalf("fresh plugin manifest = %+v", p)
	}
	// 未授权：命令不进入注册表（不会进入参数模式）；授权后自动出现
	if r := resolveCommandInput(">fresh-cmd:hello"); r.Mode == "args" && r.Namespace == "fresh-cmd" {
		t.Fatalf("unapproved plugin command should not resolve to args: %+v", r)
	}
	if _, err := updateConfig(func(c *AppConfig) {
		if c.ApprovedPlugins == nil {
			c.ApprovedPlugins = map[string]string{}
		}
		c.ApprovedPlugins["fresh-cmd"] = permissionSig(p.Permissions)
	}); err != nil {
		t.Fatal(err)
	}
	syncPluginRegistryCommands()

	// 补全列表包含新插件命令
	r := resolveCommandInput(">")
	found := false
	for _, c := range r.Candidates {
		if c.Namespace == "fresh-cmd" && c.Kind == "command" {
			found = true
		}
	}
	if !found {
		t.Fatalf("candidates missing fresh plugin command: %+v", r.Candidates)
	}
	r = resolveCommandInput(">fresh-cmd:hello")
	if r.Mode != "args" || r.Namespace != "fresh-cmd" || r.Query != "hello" {
		t.Fatalf("resolve args = %+v", r)
	}
	if r2 := resolveCommandInput("fresh-cmd hello"); r2.Mode != "args" || r2.Namespace != "fresh-cmd" || r2.Query != "hello" {
		t.Fatalf("resolve keyword form = %+v", r2)
	}

	// 用桩模拟隐藏页执行 app.js 的 onCommand / onCommandAction（真实执行已在无头 Chrome/WebView2 走查验证）
	oldEval := commandEvalInHidden
	t.Cleanup(func() { commandEvalInHidden = oldEval })
	commandEvalInHidden = func(ctx context.Context, pluginID, readyExpr, script string, d time.Duration) (any, error) {
		if pluginID != "fresh-cmd" {
			t.Fatalf("eval pluginID = %q", pluginID)
		}
		if strings.Contains(script, "__utools_dispatchCommandAction") {
			return map[string]any{"ok": true, "keepOpen": true, "text": "opened hello-1"}, nil
		}
		if !strings.Contains(script, `__utools_dispatchCommand("fresh-cmd", "hello")`) {
			t.Fatalf("unexpected list script: %s", script)
		}
		return map[string]any{
			"message": "共 1 条（示例结果）",
			"items": []any{map[string]any{
				"id": "hello-1", "icon": "spark", "title": "hello · 结果 1", "subtitle": "演示结果",
				"defaultAction": "open",
				"buttons": []any{
					map[string]any{"id": "open", "label": "打开", "icon": "external", "primary": true},
					map[string]any{"id": "copy", "label": "复制标题", "icon": "copy"},
				},
			}},
		}, nil
	}
	lst := commandList("fresh-cmd", "hello")
	if !lst.OK || len(lst.Items) != 1 || lst.Items[0].Title != "hello · 结果 1" || lst.Items[0].DefaultAction != "open" || len(lst.Items[0].Buttons) != 2 || lst.Message != "共 1 条（示例结果）" {
		t.Fatalf("fresh plugin list = %+v", lst)
	}
	act := commandAct("fresh-cmd", "hello", "hello-1", "open")
	if !act.OK || !act.KeepOpen || act.Text != "opened hello-1" {
		t.Fatalf("fresh plugin action = %+v", act)
	}
}

// TestScaffoldPluginGuards 校验非法 id 与已存在目录都被拒绝，不覆盖用户文件。
func TestScaffoldPluginGuards(t *testing.T) {
	base := t.TempDir()

	for _, bad := range []string{"", "Bad ID", "a/b", "..", "UPPER", "x y"} {
		if err := scaffoldPlugin(filepath.Join(base, "x"), bad); err == nil {
			t.Errorf("非法 id %q 应被拒绝", bad)
		}
	}

	// 已存在且非空目录：拒绝覆盖
	existing := filepath.Join(base, "taken")
	if err := os.MkdirAll(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(existing, "keep.txt")
	if err := os.WriteFile(sentinel, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := scaffoldPlugin(existing, "taken"); err == nil {
		t.Error("已存在非空目录应被拒绝")
	}
	if b, err := os.ReadFile(sentinel); err != nil || string(b) != "keep" {
		t.Errorf("已存在文件被覆盖或丢失: %q, %v", b, err)
	}

	// 已存在的空目录：允许写入
	empty := filepath.Join(base, "empty")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := scaffoldPlugin(empty, "empty"); err != nil {
		t.Errorf("空目录应允许创建: %v", err)
	}

	// 目标是普通文件：拒绝
	fileTarget := filepath.Join(base, "plainfile")
	if err := os.WriteFile(fileTarget, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := scaffoldPlugin(fileTarget, "plainfile"); err == nil {
		t.Error("目标是普通文件时应被拒绝")
	}
}

// TestHumanizePluginName 校验 id 到可读名的派生规则。
func TestHumanizePluginName(t *testing.T) {
	cases := map[string]string{
		"demo-notes": "Demo Notes",
		"my_tool":    "My Tool",
		"kitedemo":   "Kitedemo",
		"a.b.c":      "A B C",
		"-x-":        "X",
	}
	for in, want := range cases {
		if got := humanizePluginName(in); got != want {
			t.Errorf("humanizePluginName(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestScaffoldPluginLoadsInHost 校验生成的骨架能被宿主按本地开发目录加载并出现在插件列表中。
func TestScaffoldPluginLoadsInHost(t *testing.T) {
	setupPluginTestEnv(t)

	srcDir := filepath.Join(t.TempDir(), "demo-notes")
	if err := scaffoldPlugin(srcDir, "demo-notes"); err != nil {
		t.Fatalf("scaffoldPlugin: %v", err)
	}
	if err := setDevLink("demo-notes", srcDir); err != nil {
		t.Fatalf("setDevLink: %v", err)
	}
	loadPlugins()

	p := findPlugin("demo-notes")
	if p == nil {
		t.Fatal("脚手架生成的插件未被宿主加载")
	}
	if p.Name != "Demo Notes" || len(p.Commands) != 1 {
		t.Errorf("加载出的清单不符合预期: %+v", *p)
	}
	// 新插件默认处于待授权状态，KV/剪贴板权限需用户确认后才放行。
	if st := pluginConsentState(*p); st != "pending" {
		t.Errorf("未授权插件状态 = %q, want pending（应经过授权闸门）", st)
	}
	// 插件 token 已分配，且独立于宿主 token。
	if tok := pluginTokens["demo-notes"]; tok == "" || tok == apiToken {
		t.Errorf("插件 token 未分配或与宿主相同: %q", tok)
	}
	// 本地开发绑定目录指向源码目录。
	if got := pluginDir("demo-notes"); filepath.Clean(got) != filepath.Clean(srcDir) {
		t.Errorf("pluginDir = %q, want %q", got, srcDir)
	}
}

// TestRunPluginNewCLI 校验 `kite plugin new <id>` 的退出码与目录生成。
func TestRunPluginNewCLI(t *testing.T) {
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir() // 先创建，其清理注册在前（LIFO 下最后执行，此时已切回原目录）
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWD) })

	if code := runPluginNew([]string{"new", "demo-cli"}); code != 0 {
		t.Fatalf("首次创建退出码 = %d, want 0", code)
	}
	if _, err := os.Stat(filepath.Join("demo-cli", "plugin.json")); err != nil {
		t.Fatalf("未生成 demo-cli/plugin.json: %v", err)
	}
	if code := runPluginNew([]string{"new", "demo-cli"}); code != 1 {
		t.Errorf("重复创建退出码 = %d, want 1", code)
	}
	if code := runPluginNew([]string{"create", "demo-alias"}); code != 0 {
		t.Errorf("create 别名退出码 = %d, want 0", code)
	}
	if code := runPluginNew(nil); code != 2 {
		t.Errorf("缺参数退出码 = %d, want 2", code)
	}
	if code := runPluginNew([]string{"new", "Bad ID"}); code != 1 {
		t.Errorf("非法 id 退出码 = %d, want 1", code)
	}
}
