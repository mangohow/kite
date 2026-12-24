package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

// commandListFixture 准备最小索引目录与 file / dir 内置命令可用的搜索环境。
func commandListFixture(t *testing.T) (root, docs, report string) {
	t.Helper()
	setupSubsystemHarness(t)
	root = t.TempDir()
	docs = filepath.Join(root, "docs")
	if err := os.MkdirAll(docs, 0o755); err != nil {
		t.Fatal(err)
	}
	report = filepath.Join(root, "report.txt")
	if err := os.WriteFile(report, []byte("hello kite"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "resume.md"), []byte("# cv"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "run.bat"), []byte("@echo off"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := updateConfig(func(c *AppConfig) {
		c.EverythingHost = "127.0.0.1"
		c.EverythingPort = 1
		c.EsPath = filepath.Join(root, "no-such-es.exe")
		c.FileSearchRoots = []string{root}
	}); err != nil {
		t.Fatal(err)
	}
	return root, docs, report
}

func TestCommandListBuiltinFileAndDir(t *testing.T) {
	_, docs, report := commandListFixture(t)

	// 空查询：不搜索，给出输入提示
	res := commandList("file", "")
	if !res.OK || res.Legacy || len(res.Items) != 0 || !strings.Contains(res.Message, "输入关键词") || res.Hint == "" {
		t.Fatalf("empty query list = %+v", res)
	}

	// 文件：图标 / 标题 / 路径小字 / 默认动作 / 右侧按钮
	res = commandList("file", "report")
	if !res.OK || res.Legacy || len(res.Items) != 1 {
		t.Fatalf("file list = %+v", res)
	}
	it := res.Items[0]
	if it.ID != report || it.Title != "report.txt" || it.Icon != "doc" || it.DefaultAction != "run" {
		t.Fatalf("file item = %+v", it)
	}
	if !strings.Contains(it.Subtitle, report) || !strings.Contains(it.Subtitle, "10 B") {
		t.Fatalf("file subtitle = %q", it.Subtitle)
	}
	if len(it.Buttons) != 3 || it.Buttons[0].ID != "run" || it.Buttons[0].Label != "打开" || !it.Buttons[0].Primary ||
		it.Buttons[1].ID != "reveal" || it.Buttons[1].Label != "在文件夹中打开" ||
		it.Buttons[2].ID != "copy" || it.Buttons[2].Label != "复制路径" {
		t.Fatalf("file buttons = %+v", it.Buttons)
	}
	if res.Namespace != "file" || res.Query != "report" {
		t.Fatalf("file list meta = %+v", res)
	}

	// 可执行文件：按钮文案为「运行」，图标归类为 app
	res = commandList("file", "run.bat")
	if !res.OK || len(res.Items) != 1 {
		t.Fatalf("bat list = %+v", res)
	}
	if b := res.Items[0]; b.Icon != "app" || b.Buttons[0].Label != "运行" || b.Buttons[0].ID != "run" || b.DefaultAction != "run" {
		t.Fatalf("bat item = %+v", b)
	}

	// 文件夹：默认动作 open，按钮「打开 / 在文件夹中打开 / 复制路径」
	res = commandList("dir", "docs")
	if !res.OK || len(res.Items) != 1 {
		t.Fatalf("dir list = %+v", res)
	}
	d := res.Items[0]
	if d.ID != docs || d.Icon != "folder" || d.DefaultAction != "open" || len(d.Buttons) != 3 ||
		d.Buttons[0].ID != "open" || d.Buttons[0].Label != "打开" || !d.Buttons[0].Primary {
		t.Fatalf("dir item = %+v", d)
	}

	// 无结果
	res = commandList("file", "zzz-no-such-file")
	if !res.OK || len(res.Items) != 0 || !strings.Contains(res.Message, "没有找到") {
		t.Fatalf("no result list = %+v", res)
	}

	// 未知命令
	res = commandList("nope", "x")
	if res.OK || !strings.Contains(res.Error, "未知命令") || res.Items == nil {
		t.Fatalf("unknown command list = %+v", res)
	}
}

func TestCommandActBuiltinFile(t *testing.T) {
	_, docs, report := commandListFixture(t)
	oldOpen, oldReveal, oldClip, oldRunAs := systemOpenPathFunc, systemRevealPathFunc, clipboardWriteFunc, systemRunAsAdminFunc
	t.Cleanup(func() {
		systemOpenPathFunc, systemRevealPathFunc, clipboardWriteFunc, systemRunAsAdminFunc = oldOpen, oldReveal, oldClip, oldRunAs
	})

	var opened []string
	var openedDir []bool
	var revealed []string
	var copied []string
	systemOpenPathFunc = func(path string, isDir bool) error {
		opened = append(opened, path)
		openedDir = append(openedDir, isDir)
		return nil
	}
	systemRevealPathFunc = func(path string) error {
		revealed = append(revealed, path)
		return nil
	}
	clipboardWriteFunc = func(text string) { copied = append(copied, text) }

	usageBefore := loadCommandUsage()["file"].count

	// 鼠标单击 / Enter → 默认动作（action 为空或 default / run）打开文件
	for _, action := range []string{"", "default", "run"} {
		res := commandAct("file", "report", report, action)
		if !res.OK || res.Error != "" {
			t.Fatalf("open file action=%q → %+v", action, res)
		}
	}
	if len(opened) != 3 || opened[0] != report || openedDir[0] {
		t.Fatalf("opened = %v dirs=%v", opened, openedDir)
	}

	// 右侧按钮：在文件夹中打开
	res := commandAct("file", "report", report, "reveal")
	if !res.OK || len(revealed) != 1 || revealed[0] != report {
		t.Fatalf("reveal = %+v revealed=%v", res, revealed)
	}

	// 右侧按钮：复制路径（宿主写剪贴板，保持启动器打开）
	res = commandAct("file", "report", report, "copy")
	if !res.OK || !res.KeepOpen || !res.Copied || !strings.Contains(res.Text, report) || len(copied) != 1 || copied[0] != report {
		t.Fatalf("copy = %+v copied=%v", res, copied)
	}
	rawJSON := launcherRunCommandActionJSON("file", "report", report, "copy")
	if !strings.Contains(rawJSON, `"ok":true`) || !strings.Contains(rawJSON, `"copied":true`) {
		t.Fatalf("copy json = %s", rawJSON)
	}

	// 可执行文件（Windows 额外按钮）：以管理员身份运行
	var runAs []string
	systemRunAsAdminFunc = func(path string) error { runAs = append(runAs, path); return nil }
	bat := filepath.Join(filepath.Dir(report), "run.bat")
	if res := commandAct("file", "run.bat", bat, "runas"); !res.OK || len(runAs) != 1 || runAs[0] != bat {
		t.Fatalf("runas act = %+v runAs=%v", res, runAs)
	}
	if res := commandAct("file", "report", report, "runas"); res.OK || !strings.Contains(res.Error, "可执行文件") {
		t.Fatalf("runas on non-exe should fail: %+v", res)
	}
	systemRunAsAdminFunc = func(path string) error { return errors.New("uac denied") }
	if res := commandAct("file", "run.bat", bat, "runas"); res.OK || !strings.Contains(res.Error, "uac denied") {
		t.Fatalf("runas failure = %+v", res)
	}

	// 文件夹默认动作 → 以目录方式打开
	res = commandAct("dir", "docs", docs, "default")
	if !res.OK || opened[len(opened)-1] != docs || !openedDir[len(opened)-1] {
		t.Fatalf("open dir = %+v opened=%v dirs=%v", res, opened, openedDir)
	}

	// 失败路径
	if res = commandAct("file", "report", filepath.Join(docs, "missing.txt"), "run"); res.OK || !strings.Contains(res.Error, "不存在") {
		t.Fatalf("missing path act = %+v", res)
	}
	if res = commandAct("file", "report", report, "explode"); res.OK || !strings.Contains(res.Error, "不支持") {
		t.Fatalf("unknown action = %+v", res)
	}
	if res = commandAct("nope", "x", "y", "run"); res.OK || !strings.Contains(res.Error, "未知命令") {
		t.Fatalf("unknown command act = %+v", res)
	}
	// 打开失败要把系统错误带回来
	systemOpenPathFunc = func(path string, isDir bool) error { return errors.New("boom") }
	if res = commandAct("file", "report", report, "run"); res.OK || !strings.Contains(res.Error, "无法打开") || !strings.Contains(res.Error, "boom") {
		t.Fatalf("open failure = %+v", res)
	}

	// 成功动作累加使用频率（3 次打开 + 1 reveal + 1 copy + 1 runas + 1 dir = 7；失败动作不计数）
	if got := loadCommandUsage()["file"].count - usageBefore; got != 7 {
		t.Fatalf("file usage delta = %d, want 7", got)
	}
}

func TestCommandListPluginProtocol(t *testing.T) {
	h := setupSubsystemHarness(t)
	if code, out := h.do(t, "POST", "/api/commands/register", h.demoToken, map[string]any{"namespace": "notes", "label": "笔记搜索", "hint": "输入关键词"}); code != 200 {
		t.Fatalf("register notes = %d %v", code, out)
	}
	oldActive, oldHidden := scheduleActivePage, commandEvalInHidden
	t.Cleanup(func() { scheduleActivePage, commandEvalInHidden = oldActive, oldHidden })
	scheduleActivePage = func(string) *mygo.Page { return nil }

	var lastScript, lastReady string
	var evalResult any
	var evalErr error
	commandEvalInHidden = func(ctx context.Context, pluginID, readyExpr, script string, timeout time.Duration) (any, error) {
		lastReady, lastScript = readyExpr, script
		return evalResult, evalErr
	}

	// A. 新协议：items 归一化 + message
	evalResult = map[string]any{
		"message": "共 2 条笔记",
		"items": []any{
			map[string]any{
				"id": "n1", "icon": "doc", "title": "会议记录", "subtitle": "2026-12-20 · 工作", "defaultAction": "open",
				"buttons": []any{
					map[string]any{"id": "open", "label": "打开", "primary": true},
					map[string]any{"id": "copy", "label": "复制内容", "icon": "copy"},
					map[string]any{"label": "没有 id 的按钮"},
				},
			},
			map[string]any{"title": "缺少 id 的条目"},
		},
	}
	res := commandList("notes", "hello")
	if !res.OK || res.Legacy || len(res.Items) != 2 || res.Message != "共 2 条笔记" || res.Namespace != "notes" || res.Query != "hello" {
		t.Fatalf("plugin items list = %+v", res)
	}
	if !strings.Contains(lastScript, `__utools_dispatchCommand("notes", "hello")`) || !strings.Contains(lastReady, `__commandHandlerReady("notes")`) {
		t.Fatalf("list eval script=%s ready=%s", lastScript, lastReady)
	}
	it := res.Items[0]
	if it.ID != "n1" || it.Icon != "doc" || it.Title != "会议记录" || it.Subtitle != "2026-12-20 · 工作" || it.DefaultAction != "open" || len(it.Buttons) != 3 {
		t.Fatalf("plugin item = %+v", it)
	}
	if it.Buttons[0].ID != "open" || !it.Buttons[0].Primary || it.Buttons[1].ID != "copy" || it.Buttons[1].Icon != "copy" || it.Buttons[2].ID != "btn-2" || it.Buttons[2].Label != "没有 id 的按钮" {
		t.Fatalf("plugin buttons = %+v", it.Buttons)
	}
	if res.Items[1].ID != "item-1" || res.Items[1].Title != "缺少 id 的条目" {
		t.Fatalf("default id item = %+v", res.Items[1])
	}
	if u := loadCommandUsage()["notes"]; u.count != 0 {
		t.Fatalf("listing should not record usage: %+v", u)
	}

	// B. 旧协议 {title, text} → Legacy
	evalResult = map[string]any{"title": "找到 2 条笔记", "text": "笔记一\n笔记二"}
	res = commandList("notes", "old")
	if !res.OK || !res.Legacy || res.Title != "找到 2 条笔记" || !strings.Contains(res.Text, "笔记一") || len(res.Items) != 0 {
		t.Fatalf("legacy map list = %+v", res)
	}
	// C. 旧协议字符串
	evalResult = "plain result"
	if res = commandList("notes", "old2"); !res.OK || !res.Legacy || res.Text != "plain result" {
		t.Fatalf("legacy string list = %+v", res)
	}
	// D. 授权错误
	evalResult = map[string]any{"authRequired": "gitlab", "authExpired": true, "text": "授权已过期"}
	res = commandList("notes", "auth")
	if !res.OK || res.Legacy || res.AuthRequired != "gitlab" || !res.AuthExpired || res.Message != "授权已过期" || len(res.Items) != 0 {
		t.Fatalf("auth list = %+v", res)
	}
	// E. items 非法
	evalResult = map[string]any{"items": "oops"}
	if res = commandList("notes", "bad"); res.OK || !strings.Contains(res.Error, "items") {
		t.Fatalf("bad items list = %+v", res)
	}
	// F. 执行报错
	evalResult, evalErr = nil, errors.New("no handler for command: notes")
	if res = commandList("notes", "err"); res.OK || !strings.Contains(res.Error, "no handler") {
		t.Fatalf("error list = %+v", res)
	}
	evalErr = nil
	// G. 未知插件命令
	if res = commandList("ghost", "x"); res.OK || !strings.Contains(res.Error, "未知命令") {
		t.Fatalf("unknown command = %+v", res)
	}
	// H. 卸载插件后命令不可用
	if code, _ := h.do(t, "POST", "/api/plugins/uninstall", h.hostToken, map[string]any{"id": "demo"}); code != 200 {
		t.Fatalf("uninstall demo failed")
	}
	if res = commandList("notes", "gone"); res.OK || !strings.Contains(res.Error, "未知命令") {
		t.Fatalf("list after uninstall = %+v", res)
	}
}

func TestCommandActPluginProtocol(t *testing.T) {
	h := setupSubsystemHarness(t)
	if code, out := h.do(t, "POST", "/api/commands/register", h.demoToken, map[string]any{"namespace": "notes", "label": "笔记搜索", "hint": "输入关键词"}); code != 200 {
		t.Fatalf("register notes = %d %v", code, out)
	}
	oldActive, oldHidden := scheduleActivePage, commandEvalInHidden
	oldClip := clipboardWriteFunc
	t.Cleanup(func() {
		scheduleActivePage, commandEvalInHidden = oldActive, oldHidden
		clipboardWriteFunc = oldClip
	})
	scheduleActivePage = func(string) *mygo.Page { return nil }

	var lastScript string
	var evalResult any
	var evalErr error
	commandEvalInHidden = func(ctx context.Context, pluginID, readyExpr, script string, timeout time.Duration) (any, error) {
		lastScript = script
		return evalResult, evalErr
	}
	var copied []string
	clipboardWriteFunc = func(text string) { copied = append(copied, text) }

	// 默认动作（鼠标单击 / Enter）
	evalResult = map[string]any{"ok": true, "text": "已打开笔记", "keepOpen": true}
	res := commandAct("notes", "hello", "n1", "open")
	if !res.OK || res.Text != "已打开笔记" || !res.KeepOpen || res.Copied {
		t.Fatalf("act open = %+v", res)
	}
	if !strings.Contains(lastScript, `__utools_dispatchCommandAction("notes", "hello", "n1", "open")`) {
		t.Fatalf("act script = %s", lastScript)
	}
	if u := loadCommandUsage()["notes"]; u.count != 1 {
		t.Fatalf("successful action usage = %+v", u)
	}

	// copy 字段由宿主写入剪贴板，不回传前端
	evalResult = map[string]any{"ok": true, "copy": "note body secret", "keepOpen": true}
	res = commandAct("notes", "hello", "n1", "copy")
	if !res.OK || !res.Copied || !res.KeepOpen || len(copied) != 1 || copied[0] != "note body secret" {
		t.Fatalf("act copy = %+v copied=%v", res, copied)
	}
	rawJSON := launcherRunCommandActionJSON("notes", "hello", "n1", "copy")
	if strings.Contains(rawJSON, "note body secret") {
		t.Fatalf("copy payload leaked to frontend: %s", rawJSON)
	}

	// 空 action（默认事件）与字符串返回值
	evalResult = "完成"
	res = commandAct("notes", "hello", "n1", "")
	if !res.OK || res.Text != "完成" || !res.KeepOpen || !strings.Contains(lastScript, `, "")`) {
		t.Fatalf("act default string = %+v script=%s", res, lastScript)
	}

	// 插件返回失败：不累加 usage
	evalResult = map[string]any{"ok": false, "error": "笔记不存在"}
	res = commandAct("notes", "hello", "missing", "open")
	if res.OK || res.Error != "笔记不存在" {
		t.Fatalf("act failure = %+v", res)
	}
	// 成功动作累计：open + copy + 重新执行 copy 的 JSON 包装 + 默认字符串动作 = 4；失败动作不计入。
	if u := loadCommandUsage()["notes"]; u.count != 4 {
		t.Fatalf("failed action should not record usage: %+v", u)
	}

	// Eval 报错（如插件只注册了 onCommand 没有 onCommandAction）
	evalResult, evalErr = nil, errors.New("no action handler for command: notes")
	res = commandAct("notes", "hello", "n1", "open")
	if res.OK || !strings.Contains(res.Error, "no action handler") {
		t.Fatalf("act eval error = %+v", res)
	}
	evalErr = nil

	// 不支持列表动作的命令（只有旧 Execute 能力）
	cmdSys.mu.Lock()
	cmdSys.byNS["textonly"] = &RegistryCommand{
		Namespace: "textonly", Label: "仅文本", Hint: "h", AlphaKey: "jwb", Source: "builtin",
		handler: funcCommandHandler(func(ctx context.Context, query string) (CommandResult, error) {
			return CommandResult{Title: "T", Text: "text:" + query}, nil
		}),
	}
	cmdSys.mu.Unlock()
	t.Cleanup(func() {
		cmdSys.mu.Lock()
		delete(cmdSys.byNS, "textonly")
		cmdSys.mu.Unlock()
	})
	if res = commandAct("textonly", "q", "x", "default"); res.OK || !strings.Contains(res.Error, "不支持列表动作") {
		t.Fatalf("act without actor = %+v", res)
	}
	lres := commandList("textonly", "q")
	if !lres.OK || !lres.Legacy || lres.Title != "T" || lres.Text != "text:q" {
		t.Fatalf("list without lister = %+v", lres)
	}
	if raw := launcherListCommandJSON("textonly", "q"); !strings.Contains(raw, `"legacy":true`) || !strings.Contains(raw, `"items":[]`) {
		t.Fatalf("legacy list json = %s", raw)
	}
}

func TestCommandListNormalizationEdgeCases(t *testing.T) {
	// 非数组 items 报错；空 items 正常
	if _, err := parseCommandItems("nope"); err == nil {
		t.Fatalf("non-array items should error")
	}
	items, err := parseCommandItems(nil)
	if err != nil || len(items) != 0 {
		t.Fatalf("nil items = %v %v", items, err)
	}
	// 超过上限截断（条目 / 按钮）
	many := make([]any, 0, commandListMaxItems+10)
	for i := 0; i < commandListMaxItems+10; i++ {
		many = append(many, map[string]any{"id": fmt.Sprintf("i-%d", i), "title": "t"})
	}
	items, err = parseCommandItems(many)
	if err != nil || len(items) != commandListMaxItems {
		t.Fatalf("cap items = %d %v", len(items), err)
	}
	btns := make([]any, 0, commandListMaxBtns+3)
	for i := 0; i < commandListMaxBtns+3; i++ {
		btns = append(btns, map[string]any{"id": fmt.Sprintf("b%d", i), "label": "L"})
	}
	items, _ = parseCommandItems([]any{map[string]any{"title": "t", "buttons": btns}})
	if len(items) != 1 || len(items[0].Buttons) != commandListMaxBtns {
		t.Fatalf("cap buttons = %+v", items)
	}
	// 空 title 用 id 兜底
	items, _ = parseCommandItems([]any{map[string]any{"id": "only-id"}})
	if items[0].Title != "only-id" {
		t.Fatalf("fallback title = %+v", items[0])
	}
	// 插件返回值 JSON 字段名保持稳定（前端按这些键解析）
	b, _ := json.Marshal(CommandListResult{OK: true, Items: []CommandItem{{ID: "a", Title: "A", DefaultAction: "run", Buttons: []CommandItemButton{{ID: "run", Label: "运行", Primary: true}}}}})
	for _, want := range []string{`"items":[`, `"defaultAction":"run"`, `"buttons":[`, `"primary":true`, `"id":"run"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("json %s missing %s", b, want)
		}
	}
}
