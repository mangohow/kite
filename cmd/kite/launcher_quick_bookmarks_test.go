package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
)

func isolateLauncherUsage(t *testing.T) {
	t.Helper()
	oldPath := usagePath
	usageMu.Lock()
	oldData := usageData
	usageData = map[string]appUsage{}
	usageMu.Unlock()
	usagePath = filepath.Join(t.TempDir(), "usage.json")
	t.Cleanup(func() {
		usageMu.Lock()
		usageData = oldData
		usageMu.Unlock()
		usagePath = oldPath
	})
}

type quickTestResp struct {
	OK        bool               `json:"ok"`
	Error     string             `json:"error"`
	Duplicate bool               `json:"duplicate"`
	Cancelled bool               `json:"cancelled"`
	Entry     QuickLaunchEntry   `json:"entry"`
	Entries   []QuickLaunchEntry `json:"entries"`
}

func TestQuickLaunchAddSearchRunAndRemove(t *testing.T) {
	setupPluginTestEnv(t)
	isolateLauncherUsage(t)

	oldInstalled := shellInstalledAppsFunc
	oldIcon := shellFileIconFunc
	oldLaunchApp := quickLaunchLaunchAppFunc
	oldLaunchExe := quickLaunchLaunchExeFunc
	oldPick := quickLaunchPickFileFunc
	oldAppsSlice := apps
	oldIconCache := iconCache
	oldChromeOverride := chromeUserDataOverride
	chromeUserDataOverride = t.TempDir()
	resetChromeBookmarksForTest()
	t.Cleanup(func() {
		chromeUserDataOverride = oldChromeOverride
		resetChromeBookmarksForTest()
		shellInstalledAppsFunc = oldInstalled
		shellFileIconFunc = oldIcon
		quickLaunchLaunchAppFunc = oldLaunchApp
		quickLaunchLaunchExeFunc = oldLaunchExe
		quickLaunchPickFileFunc = oldPick
		appsMu.Lock()
		apps = oldAppsSlice
		appsMu.Unlock()
		iconCacheMu.Lock()
		iconCache = oldIconCache
		iconCacheMu.Unlock()
	})

	installed := []mygo.InstalledApp{
		{Name: "微信", ID: "wx.app", Path: `C:\fake\WeChat.exe`},
		{Name: "Visual Studio Code", ID: "vscode.app", Path: `C:\fake\VSCode.exe`},
	}
	shellInstalledAppsFunc = func() ([]mygo.InstalledApp, error) { return installed, nil }
	shellFileIconFunc = func(path string, size int) ([]byte, error) {
		return []byte{0x89, 0x50, 0x4e, 0x47}, nil
	}
	var launchedApp mygo.InstalledApp
	quickLaunchLaunchAppFunc = func(a mygo.InstalledApp) error {
		launchedApp = a
		return nil
	}
	var launchedExe string
	quickLaunchLaunchExeFunc = func(path string) error {
		launchedExe = path
		return nil
	}
	exeDir := t.TempDir()
	exePath := filepath.Join(exeDir, "DemoTool.exe")
	if err := os.WriteFile(exePath, []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	quickLaunchPickFileFunc = func() (string, error) { return exePath, nil }
	// 已安装应用缓存（用于校验搜索去重）
	appsMu.Lock()
	apps = []appEntry{toAppEntry(installed[0]), toAppEntry(installed[1])}
	appsMu.Unlock()
	iconCacheMu.Lock()
	iconCache = map[string]string{}
	iconCacheMu.Unlock()

	// 已安装程序列表（选择面板数据）
	var appList struct {
		Apps []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"apps"`
	}
	if err := json.Unmarshal([]byte((Launcher{}).InstalledApps()), &appList); err != nil {
		t.Fatalf("installed apps json: %v", err)
	}
	if len(appList.Apps) != 2 || appList.Apps[0].ID == "" || appList.Apps[0].Name == "" {
		t.Fatalf("installed apps payload: %+v", appList)
	}

	// 添加系统已安装应用 + 去重 + 无效应用
	var resp quickTestResp
	if err := json.Unmarshal([]byte((Launcher{}).AddQuickLaunch("wx.app")), &resp); err != nil || !resp.OK || resp.Entry.ID == "" {
		t.Fatalf("add quick launch failed: %v %+v", err, resp)
	}
	wxEntryID := resp.Entry.ID
	if resp.Entry.Kind != "app" || resp.Entry.Name != "微信" || resp.Entry.AppID != "wx.app" || resp.Entry.Path != installed[0].Path {
		t.Fatalf("quick launch entry unexpected: %+v", resp.Entry)
	}
	resp = quickTestResp{}
	_ = json.Unmarshal([]byte((Launcher{}).AddQuickLaunch("wx.app")), &resp)
	if !resp.OK || !resp.Duplicate || len(resp.Entries) != 1 {
		t.Fatalf("duplicate add unexpected: %+v", resp)
	}
	resp = quickTestResp{}
	_ = json.Unmarshal([]byte((Launcher{}).AddQuickLaunch("missing.app")), &resp)
	if resp.OK || resp.Error == "" {
		t.Fatalf("missing app add should fail: %+v", resp)
	}
	if cfg := loadConfig(); len(cfg.QuickLaunches) != 1 || cfg.QuickLaunches[0].Name != "微信" {
		t.Fatalf("quick launch not persisted: %+v", cfg.QuickLaunches)
	}

	// 首页：快捷启动分区条目 + 添加入口；图标来自 FileIcon
	home := (Launcher{}).Search("")
	qcmd := findCommand(home, "quick:"+wxEntryID)
	if qcmd == nil || qcmd.Kind != "quick" || qcmd.Title != "微信" || !strings.HasPrefix(qcmd.Image, "data:image/png;base64,") {
		t.Fatalf("quick launch home command wrong: %+v", qcmd)
	}
	addCmd := findCommand(home, "quick:add")
	if addCmd == nil || addCmd.Kind != "quickAdd" {
		t.Fatalf("quick add tile missing: %+v", addCmd)
	}

	// 搜索：名称 / 中文 / 拼音首字母；已添加的应用不再重复显示 app 结果
	res := (Launcher{}).Search("微信")
	if findCommand(res, "quick:"+wxEntryID) == nil {
		t.Fatalf("search 微信 should include quick launch: %+v", res)
	}
	if findCommand(res, "app:wx.app") != nil {
		t.Fatalf("search should dedupe app already in quick launch: %+v", res)
	}
	if got := (Launcher{}).Search("wx"); findCommand(got, "quick:"+wxEntryID) == nil {
		t.Fatalf("search wx initials should include quick launch: %+v", got)
	}
	if got := (Launcher{}).Search("studio"); findCommand(got, "app:vscode.app") == nil {
		t.Fatalf("app not in quick launch should still be searchable: %+v", got)
	}

	// 运行快捷启动（系统应用）
	out := (Launcher{}).Run("quick:" + wxEntryID)
	if launchedApp.ID != "wx.app" || launchedApp.Name != "微信" || launchedApp.Path != installed[0].Path {
		t.Fatalf("launch app args wrong: %+v", launchedApp)
	}
	if !strings.Contains(out, "已启动") {
		t.Fatalf("launch app result = %q", out)
	}

	// 从可执行文件添加
	resp = quickTestResp{}
	if err := json.Unmarshal([]byte((Launcher{}).PickQuickLaunchProgram()), &resp); err != nil || !resp.OK {
		t.Fatalf("pick executable failed: %v %+v", err, resp)
	}
	exeEntryID := resp.Entry.ID
	if resp.Entry.Kind != "exe" || resp.Entry.Path != exePath || resp.Entry.Name != "DemoTool" {
		t.Fatalf("exe entry unexpected: %+v", resp.Entry)
	}
	if got := (Launcher{}).Search("demo"); findCommand(got, "quick:"+exeEntryID) == nil {
		t.Fatalf("exe quick launch not searchable: %+v", got)
	}
	out = (Launcher{}).Run("quick:" + exeEntryID)
	if launchedExe != exePath || !strings.Contains(out, "已启动") {
		t.Fatalf("launch exe = %q path=%q", out, launchedExe)
	}

	// 快捷启动项可被固定 / 取消固定
	if !(Launcher{}).TogglePin("quick:" + wxEntryID) {
		t.Fatal("quick launch item should be pinnable")
	}
	if (Launcher{}).TogglePin("quick:" + wxEntryID) {
		t.Fatal("second TogglePin should unpin quick launch item")
	}

	// 移除与失效处理
	resp = quickTestResp{}
	_ = json.Unmarshal([]byte((Launcher{}).RemoveQuickLaunch(exeEntryID)), &resp)
	if !resp.OK || len(resp.Entries) != 1 {
		t.Fatalf("remove quick launch failed: %+v", resp)
	}
	if out := (Launcher{}).Run("quick:" + exeEntryID); !strings.Contains(out, "找不到快捷启动项") {
		t.Fatalf("run removed quick launch = %q", out)
	}
	resp = quickTestResp{}
	_ = json.Unmarshal([]byte((Launcher{}).RemoveQuickLaunch("ql_missing")), &resp)
	if resp.OK || resp.Error == "" {
		t.Fatalf("remove missing quick launch should fail: %+v", resp)
	}
}

func TestChromeBookmarksSearchAndOpen(t *testing.T) {
	setupPluginTestEnv(t)
	isolateLauncherUsage(t)

	oldOverride := chromeUserDataOverride
	oldOpen := openBookmarkFunc
	t.Cleanup(func() {
		chromeUserDataOverride = oldOverride
		openBookmarkFunc = oldOpen
		resetChromeBookmarksForTest()
	})
	resetChromeBookmarksForTest()

	userData := t.TempDir()
	chromeUserDataOverride = userData
	writeFile := func(rel, content string) {
		full := filepath.Join(userData, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("Default/Bookmarks", `{
	  "roots": {
	    "bookmark_bar": {
	      "type": "folder", "name": "书签栏",
	      "children": [
	        {"type":"url","name":"GitHub","url":"https://github.com/mangohow/kite"},
	        {"type":"folder","name":"开发","children":[
	          {"type":"url","name":"MDN Web Docs","url":"https://developer.mozilla.org/zh-CN/"},
	          {"type":"url","name":"坏书签","url":"javascript:alert(1)"}
	        ]}
	      ]
	    },
	    "other": {
	      "type": "folder", "name": "其他书签",
	      "children": [
	        {"type":"url","name":"Hacker News","url":"https://news.ycombinator.com/"}
	      ]
	    },
	    "synced": {"type":"folder","name":"移动设备书签","children":[]}
	  }
	}`)
	writeFile("Profile 1/Bookmarks", `{
	  "roots": {
	    "bookmark_bar": {
	      "type": "folder", "name": "书签栏",
	      "children": [
	        {"type":"url","name":"Notion","url":"https://www.notion.so/"},
	        {"type":"url","name":"GitHub Duplicate","url":"https://github.com/mangohow/kite"}
	      ]
	    }
	  }
	}`)
	writeFile("Profile 2/Bookmarks", `{invalid json`)

	// 标题匹配 + 去重（重复 URL 只保留第一条）+ 副标题包含来源与主机
	res := (Launcher{}).Search("github")
	var github []Command
	for _, c := range res {
		if c.Kind == "bookmark" {
			github = append(github, c)
		}
	}
	if len(github) != 1 {
		t.Fatalf("expected 1 github bookmark hit, got %+v", github)
	}
	if github[0].Title != "GitHub" || !strings.Contains(github[0].Subtitle, "Chrome 书签") || !strings.Contains(github[0].Subtitle, "github.com") || !strings.HasPrefix(github[0].ID, "bookmark:") {
		t.Fatalf("github bookmark command wrong: %+v", github[0])
	}

	// URL 匹配
	if got := (Launcher{}).Search("mozilla"); len(got) == 0 || got[0].Kind != "bookmark" || got[0].Title != "MDN Web Docs" {
		t.Fatalf("search by url failed: %+v", got)
	}
	// 文件夹名匹配
	foundFolder := false
	for _, c := range (Launcher{}).Search("开发") {
		if c.Kind == "bookmark" && c.Title == "MDN Web Docs" {
			foundFolder = true
		}
	}
	if !foundFolder {
		t.Fatalf("search by folder name failed")
	}
	// 多词匹配
	if got := (Launcher{}).Search("mdn docs"); len(got) == 0 || got[0].Kind != "bookmark" || got[0].Title != "MDN Web Docs" {
		t.Fatalf("multi-token bookmark search failed: %+v", got)
	}
	// 多 Profile 书签都能搜到
	if got := (Launcher{}).Search("notion"); len(got) == 0 || got[0].Kind != "bookmark" || got[0].Title != "Notion" {
		t.Fatalf("profile bookmark search failed: %+v", got)
	}
	// 非 http/https 书签不进入结果
	for _, c := range (Launcher{}).Search("javascript") {
		if c.Kind == "bookmark" {
			t.Fatalf("javascript bookmark should be filtered: %+v", c)
		}
	}

	// 打开书签
	var opened string
	openBookmarkFunc = func(u string) error {
		opened = u
		return nil
	}
	bmID := chromeBookmarkID("https://github.com/mangohow/kite")
	out := (Launcher{}).Run(bmID)
	if opened != "https://github.com/mangohow/kite" || !strings.Contains(out, "已打开书签") || !strings.Contains(out, "GitHub") {
		t.Fatalf("open bookmark result=%q opened=%q", out, opened)
	}
	// 非法协议书签不能打开
	if out := (Launcher{}).Run(chromeBookmarkID("javascript:alert(1)")); !strings.Contains(out, "无效") {
		t.Fatalf("javascript bookmark should be rejected: %q", out)
	}
	// 可固定（resolve 支持 bookmark id）
	if !(Launcher{}).TogglePin(bmID) {
		t.Fatal("bookmark command should be resolvable and pinnable")
	}

	// 书签文件变化后强制刷新可见新书签
	writeFile("Default/Bookmarks", `{
	  "roots": {
	    "bookmark_bar": {
	      "type": "folder", "name": "书签栏",
	      "children": [
	        {"type":"url","name":"NewSite","url":"https://example.org/new"}
	      ]
	    }
	  }
	}`)
	resetChromeBookmarksForTest()
	if got := (Launcher{}).Search("newsite"); len(got) == 0 || got[0].Kind != "bookmark" || got[0].Title != "NewSite" {
		t.Fatalf("refreshed bookmark not found: %+v", got)
	}
}
