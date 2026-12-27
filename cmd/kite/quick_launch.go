package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
)

// 快捷启动：把已安装程序（或可执行文件）添加到启动器首页 / 搜索，一键启动。
//
// 入口：
//   - 首页「快捷启动」分区的「添加快捷启动」磁贴 / 内置命令「快捷启动」→ 前端选择面板
//   - Launcher.InstalledApps / AddQuickLaunch / RemoveQuickLaunch / PickQuickLaunchProgram
//   - 运行 id：quick:<entryId>；条目持久化在 config.json 的 quickLaunches 字段

// QuickLaunchEntry 是快捷启动列表中的一项。
type QuickLaunchEntry struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"` // app（系统已安装应用）| exe（本机可执行文件）
	AppID   string `json:"appId,omitempty"`
	Path    string `json:"path,omitempty"`
	AddedAt int64  `json:"addedAt,omitempty"`
}

const maxQuickLaunchEntries = 64

// 可在测试中替换的系统调用。
var (
	shellInstalledAppsFunc   = func() ([]mygo.InstalledApp, error) { return mygo.Shell.InstalledApps() }
	shellFileIconFunc        = func(path string, size int) ([]byte, error) { return mygo.Shell.FileIcon(path, size) }
	quickLaunchLaunchAppFunc = func(a mygo.InstalledApp) error { return mygo.Shell.LaunchApp(a) }
	quickLaunchLaunchExeFunc = func(path string) error { return mygo.Shell.LaunchExecutable(path, mygo.LaunchOptions{}) }
	quickLaunchPickFileFunc  = func() (string, error) {
		opts := mygo.OpenDialogOptions{Title: "选择要添加到快捷启动的程序"}
		if runtime.GOOS == "windows" {
			opts.Filters = []mygo.FileFilter{{Name: "可执行程序", Extensions: []string{"exe"}}}
		}
		paths, err := mygo.Dialog.Open(opts)
		if err != nil {
			return "", err
		}
		if len(paths) == 0 {
			return "", nil
		}
		return paths[0], nil
	}
)

// cachedFileIconData 按缓存键取文件图标 PNG data URL（取不到返回空串）。
func cachedFileIconData(cacheKey, path string) string {
	iconCacheMu.Lock()
	if v, ok := iconCache[cacheKey]; ok {
		iconCacheMu.Unlock()
		return v
	}
	iconCacheMu.Unlock()
	u := ""
	if path != "" {
		if png, err := shellFileIconFunc(path, 64); err == nil && len(png) > 0 {
			u = "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
		}
	}
	iconCacheMu.Lock()
	iconCache[cacheKey] = u
	iconCacheMu.Unlock()
	return u
}

func quickLaunchIcon(e QuickLaunchEntry) string {
	key := "ql:" + e.ID
	if e.Path != "" {
		key += ":" + e.Path
	}
	return cachedFileIconData(key, e.Path)
}

func quickLaunchEntryName(raw, fallback string) string {
	name := strings.TrimSpace(raw)
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(fallback), filepath.Ext(fallback))
	}
	if name == "" {
		name = "未命名程序"
	}
	if utf8.RuneCountInString(name) > 80 {
		r := []rune(name)
		name = string(r[:80])
	}
	return name
}

func quickLaunchCommand(e QuickLaunchEntry) Command {
	return Command{
		ID:       "quick:" + e.ID,
		Title:    e.Name,
		Subtitle: "快捷启动",
		Keyword:  "quick 快捷启动 " + strings.ToLower(e.Name),
		Kind:     "quick",
		Icon:     "zap",
		Image:    quickLaunchIcon(e),
	}
}

// quickLaunchAddCommand 是首页「快捷启动」分区里的添加入口（前端点击时打开选择面板）。
func quickLaunchAddCommand() Command {
	return Command{
		ID:       "quick:add",
		Title:    "添加快捷启动",
		Subtitle: "选择已安装的程序添加到启动器",
		Keyword:  "quick add 快捷启动 添加 程序 应用 app 快捷方式",
		Kind:     "quickAdd",
		Icon:     "plus",
	}
}

func quickLaunchEntries() []QuickLaunchEntry {
	entries := loadConfig().QuickLaunches
	out := make([]QuickLaunchEntry, 0, len(entries))
	for _, e := range entries {
		if strings.TrimSpace(e.ID) == "" {
			continue
		}
		out = append(out, e)
	}
	return out
}

// quickLaunchCommands 返回首页快捷启动列表（已添加的条目 + 添加入口）。
func quickLaunchCommands() []Command {
	entries := quickLaunchEntries()
	out := make([]Command, 0, len(entries)+1)
	for _, e := range entries {
		out = append(out, quickLaunchCommand(e))
	}
	out = append(out, quickLaunchAddCommand())
	return out
}

// quickLaunchAppIDs 返回已添加快捷启动的系统应用 ID，用于搜索时去重。
func quickLaunchAppIDs() map[string]bool {
	ids := map[string]bool{}
	for _, e := range quickLaunchEntries() {
		if e.Kind == "app" && e.AppID != "" {
			ids[e.AppID] = true
		}
	}
	return ids
}

func quickLaunchSearch(q string, limit int) []Command {
	if strings.TrimSpace(q) == "" {
		return nil
	}
	if limit <= 0 {
		limit = 8
	}
	var hit []QuickLaunchEntry
	for _, e := range quickLaunchEntries() {
		entry := toAppEntry(mygo.InstalledApp{Name: e.Name})
		if appMatches(entry, q) {
			hit = append(hit, e)
		}
	}
	if len(hit) > limit {
		hit = hit[:limit]
	}
	out := make([]Command, 0, len(hit))
	for _, e := range hit {
		out = append(out, quickLaunchCommand(e))
	}
	return out
}

func quickLaunchPayload(ok bool, errMsg string, extra map[string]any) string {
	payload := map[string]any{"ok": ok, "entries": quickLaunchEntries()}
	if errMsg != "" {
		payload["error"] = errMsg
	}
	for k, v := range extra {
		payload[k] = v
	}
	b, _ := json.Marshal(payload)
	return string(b)
}

func findQuickLaunchEntry(id string) (QuickLaunchEntry, bool) {
	for _, e := range quickLaunchEntries() {
		if e.ID == id {
			return e, true
		}
	}
	return QuickLaunchEntry{}, false
}

// launchQuickLaunch 启动快捷启动条目（由 runCommand 的 quick:<id> 路由到此处）。
func launchQuickLaunch(entryID string) string {
	e, ok := findQuickLaunchEntry(entryID)
	if !ok {
		return "找不到快捷启动项"
	}
	if launcherWindow != nil {
		launcherWindow.Hide()
	}
	var err error
	switch e.Kind {
	case "app":
		if strings.TrimSpace(e.AppID) == "" {
			return "快捷启动项缺少应用标识"
		}
		err = quickLaunchLaunchAppFunc(mygo.InstalledApp{Name: e.Name, ID: e.AppID, Path: e.Path})
	case "exe":
		if _, statErr := os.Stat(e.Path); statErr != nil {
			return "程序不存在：" + e.Path
		}
		err = quickLaunchLaunchExeFunc(e.Path)
	default:
		return "不支持的快捷启动类型：" + e.Kind
	}
	if err != nil {
		return "启动失败: " + err.Error()
	}
	recordAppUse("quick:" + e.ID)
	return "已启动 " + e.Name
}

// ---------- 前端面板使用的导出方法 ----------

type installedAppOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// InstalledApps 返回可添加到快捷启动的系统已安装应用（ID 与名称，不含图标以减小载荷）。
func (Launcher) InstalledApps() string {
	list, err := shellInstalledAppsFunc()
	if err != nil {
		b, _ := json.Marshal(map[string]any{"apps": []installedAppOption{}, "error": err.Error()})
		return string(b)
	}
	seen := map[string]bool{}
	apps := make([]installedAppOption, 0, len(list))
	for _, a := range list {
		id := strings.TrimSpace(a.ID)
		name := strings.TrimSpace(a.Name)
		if id == "" || seen[id] {
			continue
		}
		if name == "" {
			name = id
		}
		seen[id] = true
		apps = append(apps, installedAppOption{ID: id, Name: name})
	}
	sort.Slice(apps, func(i, j int) bool {
		a, b := strings.ToLower(apps[i].Name), strings.ToLower(apps[j].Name)
		if a != b {
			return a < b
		}
		return apps[i].ID < apps[j].ID
	})
	b, _ := json.Marshal(map[string]any{"apps": apps})
	return string(b)
}

// QuickLaunches 返回当前快捷启动条目列表。
func (Launcher) QuickLaunches() string {
	b, _ := json.Marshal(map[string]any{"entries": quickLaunchEntries()})
	return string(b)
}

// AddQuickLaunch 把系统已安装应用添加到快捷启动（同一应用不会重复添加）。
func (Launcher) AddQuickLaunch(appID string) string {
	appID = strings.TrimSpace(appID)
	if appID == "" {
		return quickLaunchPayload(false, "缺少应用 ID", nil)
	}
	list, err := shellInstalledAppsFunc()
	if err != nil {
		return quickLaunchPayload(false, "读取已安装程序失败："+err.Error(), nil)
	}
	var found *mygo.InstalledApp
	for i := range list {
		if list[i].ID == appID {
			a := list[i]
			found = &a
			break
		}
	}
	if found == nil {
		return quickLaunchPayload(false, "未找到已安装的程序", nil)
	}
	for _, e := range quickLaunchEntries() {
		if e.Kind == "app" && e.AppID == appID {
			return quickLaunchPayload(true, "", map[string]any{"duplicate": true, "entry": e})
		}
	}
	if len(quickLaunchEntries()) >= maxQuickLaunchEntries {
		return quickLaunchPayload(false, fmt.Sprintf("快捷启动最多 %d 项，请先移除不用的条目", maxQuickLaunchEntries), nil)
	}
	entry := QuickLaunchEntry{
		ID:      "ql_" + randomHex(6),
		Name:    quickLaunchEntryName(found.Name, found.Path),
		Kind:    "app",
		AppID:   found.ID,
		Path:    found.Path,
		AddedAt: time.Now().Unix(),
	}
	if _, err := updateConfig(func(c *AppConfig) {
		c.QuickLaunches = append(c.QuickLaunches, entry)
	}); err != nil {
		return quickLaunchPayload(false, "保存快捷启动失败："+err.Error(), nil)
	}
	return quickLaunchPayload(true, "", map[string]any{"entry": entry})
}

// PickQuickLaunchProgram 通过系统文件对话框选择一个可执行文件并加入快捷启动。
func (Launcher) PickQuickLaunchProgram() string {
	// 原生文件对话框抢焦点时不要收起启动器窗口（与搜索时的焦点保护一致）。
	guardLauncherFocus(15 * time.Second)
	path, err := quickLaunchPickFileFunc()
	if err != nil {
		return quickLaunchPayload(false, "打开文件选择框失败："+err.Error(), nil)
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return quickLaunchPayload(false, "", map[string]any{"cancelled": true})
	}
	abs, aerr := filepath.Abs(path)
	if aerr == nil {
		path = abs
	}
	path = filepath.Clean(path)
	info, serr := os.Stat(path)
	if serr != nil {
		return quickLaunchPayload(false, "程序文件不存在", nil)
	}
	if info.IsDir() {
		return quickLaunchPayload(false, "请选择可执行程序文件而不是目录", nil)
	}
	entries := quickLaunchEntries()
	for _, e := range entries {
		if e.Kind == "exe" && (strings.EqualFold(e.Path, path) || e.Path == path) {
			return quickLaunchPayload(true, "", map[string]any{"duplicate": true, "entry": e})
		}
	}
	if len(entries) >= maxQuickLaunchEntries {
		return quickLaunchPayload(false, fmt.Sprintf("快捷启动最多 %d 项，请先移除不用的条目", maxQuickLaunchEntries), nil)
	}
	entry := QuickLaunchEntry{
		ID:      "ql_" + randomHex(6),
		Name:    quickLaunchEntryName(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), path),
		Kind:    "exe",
		Path:    path,
		AddedAt: time.Now().Unix(),
	}
	if _, err := updateConfig(func(c *AppConfig) {
		c.QuickLaunches = append(c.QuickLaunches, entry)
	}); err != nil {
		return quickLaunchPayload(false, "保存快捷启动失败："+err.Error(), nil)
	}
	return quickLaunchPayload(true, "", map[string]any{"entry": entry})
}

// RemoveQuickLaunch 移除一个快捷启动条目。
func (Launcher) RemoveQuickLaunch(id string) string {
	id = strings.TrimSpace(id)
	id = strings.TrimPrefix(id, "quick:")
	if id == "" {
		return quickLaunchPayload(false, "缺少快捷启动 ID", nil)
	}
	removed := false
	if _, err := updateConfig(func(c *AppConfig) {
		out := c.QuickLaunches[:0]
		for _, e := range c.QuickLaunches {
			if e.ID == id {
				removed = true
				continue
			}
			out = append(out, e)
		}
		c.QuickLaunches = out
	}); err != nil {
		return quickLaunchPayload(false, "保存快捷启动失败："+err.Error(), nil)
	}
	if !removed {
		return quickLaunchPayload(false, errors.New("快捷启动项不存在").Error(), nil)
	}
	return quickLaunchPayload(true, "", nil)
}
