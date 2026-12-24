package main

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestClipboardHistoryCommand 覆盖剪贴板历史记录、去重、搜索、复制与删除。
func TestClipboardHistoryCommand(t *testing.T) {
	setupPluginTestEnv(t)
	resetClipboardHistoryForTest()
	t.Cleanup(func() { resetClipboardHistoryForTest(); clearClipboardHistory() })

	oldClip := clipboardWriteFunc
	var copied string
	clipboardWriteFunc = func(s string) { copied = s }
	t.Cleanup(func() { clipboardWriteFunc = oldClip })

	// 空记录：给出提示，不报错
	res := commandList("clip", "")
	if !res.OK || len(res.Items) != 0 || !strings.Contains(res.Message, "还没有") {
		t.Fatalf("empty clip list = %+v", res)
	}

	// 记录与去重置顶：空白忽略
	if recordClipboardText("   ") {
		t.Fatal("blank text should be ignored")
	}
	for _, s := range []string{"第一条 会议纪要", "hello kite", "第一条 会议纪要", "其他内容"} {
		if !recordClipboardText(s) {
			t.Fatalf("record %q failed", s)
		}
	}
	entries := clipboardHistorySnapshot("")
	if len(entries) != 3 {
		t.Fatalf("entries = %d, want 3: %+v", len(entries), entries)
	}
	if entries[0].Text != "其他内容" || entries[1].Text != "第一条 会议纪要" || entries[2].Text != "hello kite" {
		t.Fatalf("order/dedupe wrong: %+v", entries)
	}
	if recordClipboardText("其他内容") {
		t.Fatal("same as most recent should be ignored")
	}

	// 搜索过滤
	res = commandList("clip", "会议")
	if !res.OK || len(res.Items) != 1 || !strings.Contains(res.Items[0].Title, "会议") || res.Items[0].DefaultAction != "copy" {
		t.Fatalf("clip search = %+v", res)
	}
	it := res.Items[0]
	if len(it.Buttons) != 2 || it.Buttons[0].ID != "copy" || it.Buttons[1].ID != "delete" || !it.Buttons[1].Danger {
		t.Fatalf("clip buttons = %+v", it.Buttons)
	}
	if !strings.Contains(it.Subtitle, "字符") || !strings.Contains(it.Subtitle, "字节") {
		t.Fatalf("clip subtitle = %q", it.Subtitle)
	}

	// 默认动作 / copy：宿主机写入剪贴板；不保留启动器（便于直接粘贴）
	act := commandAct("clip", "会议", it.ID, "default")
	if !act.OK || !act.Copied || copied != "第一条 会议纪要" || act.KeepOpen {
		t.Fatalf("clip copy act = %+v copied=%q", act, copied)
	}
	if act = commandAct("clip", "会议", it.ID, "copy"); !act.OK || copied != "第一条 会议纪要" {
		t.Fatalf("clip copy button = %+v", act)
	}
	raw := launcherRunCommandActionJSON("clip", "会议", it.ID, "copy")
	var parsed map[string]any
	if json.Unmarshal([]byte(raw), &parsed) != nil || parsed["ok"] != true || parsed["copied"] != true {
		t.Fatalf("clip action json = %s", raw)
	}

	// 删除：保持打开并刷新列表
	act = commandAct("clip", "会议", it.ID, "delete")
	if !act.OK || !act.KeepOpen || !act.RefreshList || act.Title == "" {
		t.Fatalf("clip delete act = %+v", act)
	}
	if res = commandList("clip", "会议"); len(res.Items) != 0 {
		t.Fatalf("deleted entry still listed: %+v", res)
	}
	if act = commandAct("clip", "会议", it.ID, "copy"); act.OK {
		t.Fatalf("copy deleted should fail: %+v", act)
	}

	// 长文本截断 + 上限 100 条 + 持久化重读
	long := strings.Repeat("长", clipboardHistoryMaxBytes/3+1000)
	if !recordClipboardText(long) {
		t.Fatal("record long failed")
	}
	if got := len(clipboardHistorySnapshot("")[0].Text); got > clipboardHistoryMaxBytes {
		t.Fatalf("long entry not truncated: %d bytes", got)
	}
	for i := 0; i < 105; i++ {
		recordClipboardText("批量记录 " + string(rune('a'+i%26)) + " " + time.Now().Format("150405.000000000"))
	}
	all := clipboardHistorySnapshot("")
	if len(all) != clipboardHistoryMaxItems {
		t.Fatalf("history cap = %d, want %d", len(all), clipboardHistoryMaxItems)
	}
	resetClipboardHistoryForTest()
	if reloaded := clipboardHistorySnapshot(""); len(reloaded) != clipboardHistoryMaxItems || reloaded[0].Text != all[0].Text {
		t.Fatalf("history not persisted: %d", len(reloaded))
	}

	// Execute 旧协议回退
	cr, err := (clipboardCommandHandler{}).Execute(context.Background(), "")
	if err != nil || !strings.Contains(cr.Text, "批量记录") {
		t.Fatalf("clip execute = %+v err=%v", cr, err)
	}
	// 不支持的动作
	if act = commandAct("clip", "", it.ID, "explode"); act.OK {
		t.Fatalf("unknown clip act should fail: %+v", act)
	}
	_ = runtime.GOOS
}

// TestWindowSwitchCommand 通过桩函数验证窗口列表、筛选与切换 / 最小化动作。
func TestWindowSwitchCommand(t *testing.T) {
	setupPluginTestEnv(t)
	oldList, oldFocus, oldMin := windowListFunc, windowFocusFunc, windowMinimizeFunc
	t.Cleanup(func() { windowListFunc, windowFocusFunc, windowMinimizeFunc = oldList, oldFocus, oldMin })

	windowListFunc = func() []switchWindow {
		return []switchWindow{
			{ID: "101", Title: "Kite 文档 — Google Chrome", Process: "chrome.exe"},
			{ID: "202", Title: "记事本", Process: "notepad.exe", Minimized: true},
			{ID: "303", Title: "Kite 设置", Process: "kite.exe"},
		}
	}
	var focused, minimized string
	windowFocusFunc = func(id string) error { focused = id; return nil }
	windowMinimizeFunc = func(id string) error { minimized = id; return nil }

	res := commandList("win", "")
	if !res.OK || len(res.Items) != 3 {
		t.Fatalf("win list = %+v", res)
	}
	first := res.Items[0]
	if first.ID != "101" || first.Icon != "window" || first.DefaultAction != "focus" || len(first.Buttons) != 2 ||
		first.Buttons[0].ID != "focus" || first.Buttons[1].ID != "minimize" {
		t.Fatalf("win item = %+v", first)
	}
	if res := commandList("win", "chrome"); len(res.Items) != 1 || res.Items[0].ID != "101" {
		t.Fatalf("win filter chrome = %+v", res)
	}
	if res := commandList("win", "记事本"); len(res.Items) != 1 || !strings.Contains(res.Items[0].Subtitle, "已最小化") {
		t.Fatalf("win filter minimized = %+v", res)
	}
	if res := commandList("win", "不存在"); len(res.Items) != 0 || !strings.Contains(res.Message, "没有找到") {
		t.Fatalf("win empty = %+v", res)
	}

	act := commandAct("win", "", "101", "default")
	if !act.OK || focused != "101" || act.KeepOpen {
		t.Fatalf("win focus act = %+v focused=%q", act, focused)
	}
	if act = commandAct("win", "", "202", "minimize"); !act.OK || minimized != "202" {
		t.Fatalf("win minimize act = %+v minimized=%q", act, minimized)
	}
	windowFocusFunc = func(id string) error { return errors.New("已关闭") }
	if act = commandAct("win", "", "101", "focus"); act.OK || !strings.Contains(act.Error, "已关闭") {
		t.Fatalf("win focus error = %+v", act)
	}
	if act = commandAct("win", "", "101", "explode"); act.OK || !strings.Contains(act.Error, "不支持") {
		t.Fatalf("win unknown action = %+v", act)
	}
	cr, err := (windowCommandHandler{}).Execute(context.Background(), "kite")
	if err != nil || !strings.Contains(cr.Text, "Kite") {
		t.Fatalf("win execute = %+v err=%v", cr, err)
	}
	// 真实原生实现的最小验证：非 Windows 永远空列表；Windows 上至少不 panic。
	_ = listWindowsNative()
}

// TestFrequentHomeOrdering 验证首页「常用」按 frecency 排序，而不是单纯按最近使用。
func TestFrequentHomeOrdering(t *testing.T) {
	setupPluginTestEnv(t)
	oldUsagePath := usagePath
	usageMu.Lock()
	oldUsage := usageData
	now := time.Now().Unix()
	usageData = map[string]appUsage{
		"plugins":  {Count: 1, Last: now - 5},        // 最近但只用了 1 次：score = 3+1 = 4
		"settings": {Count: 6, Last: now - 2*86400},  // 昨天用了 6 次：score = 12+1 = 13
		"llm":      {Count: 2, Last: now - 10*86400}, // 很久前 2 次：score = 2+1 = 3
	}
	usageMu.Unlock()
	t.Cleanup(func() {
		usageMu.Lock()
		usageData = oldUsage
		usageMu.Unlock()
		usagePath = oldUsagePath
	})
	home := (Launcher{}).Search("")
	var ids []string
	for _, c := range home {
		if c.Kind == "frequent" {
			ids = append(ids, c.ID)
		}
	}
	want := []string{"settings", "plugins", "llm"}
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("frequent order = %v, want %v", ids, want)
	}
}
