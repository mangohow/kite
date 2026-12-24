package main

import (
	"strings"
	"testing"
)

func findCommand(list []Command, id string) *Command {
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

// TestLauncherHomeSections 校验启动器首页数据：最近使用优先、已固定可切换、其余为工具与插件。
func TestLauncherHomeSections(t *testing.T) {
	setupPluginTestEnv(t)

	writePluginFile(t, "demo", "plugin.json", []byte(`{
		"id":"demo","name":"Demo","version":"0.1.0","description":"d","author":"t",
		"permissions":["kv"],"commands":[{"id":"open","title":"Demo 工具","subtitle":"打开演示"}]
	}`))
	loadPlugins()

	// 隔离并重置使用记录
	oldUsagePath := usagePath
	usageMu.Lock()
	oldUsage := usageData
	usageData = map[string]appUsage{}
	usageMu.Unlock()
	usagePath = configDirOverride + "/usage.json"
	t.Cleanup(func() {
		usageMu.Lock()
		usageData = oldUsage
		usageMu.Unlock()
		usagePath = oldUsagePath
	})

	// 初始：没有最近使用 / 已固定，只有工具（内置命令 + 插件命令）
	home := (Launcher{}).Search("")
	if len(home) == 0 {
		t.Fatal("home search returned nothing")
	}
	for _, c := range home {
		if c.Kind == "frequent" || c.Kind == "pinned" {
			t.Fatalf("fresh home should have no frequent/pinned: %+v", c)
		}
	}
	if findCommand(home, "plugin:demo:open") == nil {
		t.Fatalf("plugin command missing from home: %+v", home)
	}
	if findCommand(home, "llm") == nil {
		t.Fatalf("builtin 大模型 command missing from home")
	}

	// 记录使用：插件命令 + 内置「插件管理」
	recordAppUse("plugin:demo:open")
	recordAppUse("plugins")
	home = (Launcher{}).Search("")

	// 常用（frecency）排在最前，且保留原命令 id 与类型为 frequent
	var frequent []Command
	for _, c := range home {
		if c.Kind == "frequent" {
			frequent = append(frequent, c)
		}
	}
	if len(frequent) != 2 {
		t.Fatalf("frequent count = %d, want 2 (%+v)", len(frequent), home)
	}
	if home[0].Kind != "frequent" || home[1].Kind != "frequent" {
		t.Fatalf("frequent should lead the home list: %+v", home[:2])
	}
	rp := findCommand(home, "plugin:demo:open")
	if rp == nil || rp.Kind != "frequent" || rp.Subtitle != "打开演示" {
		t.Fatalf("frequent plugin command wrong: %+v", rp)
	}
	rb := findCommand(home, "plugins")
	if rb == nil || rb.Kind != "frequent" {
		t.Fatalf("frequent builtin wrong: %+v", rb)
	}

	// 固定插件命令：出现 kind=pinned 的项，且写入配置
	if !(Launcher{}).TogglePin("plugin:demo:open") {
		t.Fatal("TogglePin should return true when pinning")
	}
	if p := loadConfig().Pinned; len(p) != 1 || p[0] != "plugin:demo:open" {
		t.Fatalf("pinned config = %v", p)
	}
	home = (Launcher{}).Search("")
	pinned := findCommand(home, "plugin:demo:open")
	// 搜索列表里同一 id 可能同时出现在 frequent 与 pinned；取 pinned 的那条
	var pinItem *Command
	for i := range home {
		if home[i].ID == "plugin:demo:open" && home[i].Kind == "pinned" {
			pinItem = &home[i]
			break
		}
	}
	if pinItem == nil {
		t.Fatalf("pinned item missing: %+v", home)
	}
	if pinned == nil {
		t.Fatal("command disappeared after pin")
	}

	// 再点一次取消固定
	if (Launcher{}).TogglePin("plugin:demo:open") {
		t.Fatal("second TogglePin should return false (unpinned)")
	}
	if len(loadConfig().Pinned) != 0 {
		t.Fatalf("pinned not cleared: %v", loadConfig().Pinned)
	}
	home = (Launcher{}).Search("")
	for _, c := range home {
		if c.Kind == "pinned" {
			t.Fatalf("unexpected pinned item after unpin: %+v", c)
		}
	}

	// 未知 id 不能固定
	if (Launcher{}).TogglePin("plugin:ghost:open") {
		t.Error("unknown plugin should not be pinnable")
	}
	if (Launcher{}).TogglePin("no-such-command") {
		t.Error("unknown command should not be pinnable")
	}

	// 配置里的失效固定项在首页被跳过
	if _, err := updateConfig(func(c *AppConfig) { c.Pinned = []string{"plugin:ghost:open", "llm"} }); err != nil {
		t.Fatal(err)
	}
	home = (Launcher{}).Search("")
	var pinnedIDs []string
	for _, c := range home {
		if c.Kind == "pinned" {
			pinnedIDs = append(pinnedIDs, c.ID)
		}
	}
	if len(pinnedIDs) != 1 || pinnedIDs[0] != "llm" {
		t.Fatalf("pinned ids = %v, want [llm]", pinnedIDs)
	}

	// 非空查询仍返回普通搜索结果（插件命令 kind=plugin），不受首页分组影响
	res := (Launcher{}).Search("demo")
	c := findCommand(res, "plugin:demo:open")
	if c == nil || c.Kind != "plugin" {
		t.Fatalf("query search wrong: %+v", res)
	}
	if strings.TrimSpace(c.Title) == "" {
		t.Error("empty title")
	}
}
