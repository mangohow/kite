package main

import (
	"encoding/base64"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

// Command 是启动器里的一条可执行项。
type Command struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Keyword  string `json:"keyword"`
	Kind     string `json:"kind"`            // cmd | app | plugin
	Icon     string `json:"icon"`            // spark | clock | info | puzzle | app | db | zap
	Image    string `json:"image,omitempty"` // 应用的真实图标（PNG data URL）
}

// Launcher 的导出方法会被 mygo generate 变成前端的类型化函数。
type Launcher struct{}

var (
	launcherWindow    *mygo.Window
	registeredShortcut string

	appsMu sync.RWMutex
	apps   []mygo.InstalledApp

	iconCacheMu sync.Mutex
	iconCache   = map[string]string{} // 应用 id -> PNG data URL（空串表示取不到）
)

// appIconData 返回应用的真实图标（PNG data URL），按应用 id 缓存。
func appIconData(a mygo.InstalledApp) string {
	iconCacheMu.Lock()
	if v, ok := iconCache[a.ID]; ok {
		iconCacheMu.Unlock()
		return v
	}
	iconCacheMu.Unlock()

	url := ""
	if png, err := mygo.Shell.FileIcon(a.Path, 64); err == nil && len(png) > 0 {
		url = "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	}
	iconCacheMu.Lock()
	iconCache[a.ID] = url
	iconCacheMu.Unlock()
	return url
}

// Shown 在窗口被唤起时发给页面：清空输入并聚焦搜索框。
var Shown = mygo.NewEvent[bool]("shown")

var builtins = []Command{
	{ID: "hello", Title: "Hello Kite", Subtitle: "打个招呼，验证双向 IPC", Keyword: "hello", Kind: "cmd", Icon: "spark"},
	{ID: "time", Title: "当前时间", Subtitle: "显示系统时间", Keyword: "time 时间", Kind: "cmd", Icon: "clock"},
	{ID: "about", Title: "关于 Kite", Subtitle: "版本与运行环境信息", Keyword: "about 关于", Kind: "cmd", Icon: "info"},
	{ID: "plugins", Title: "插件管理", Subtitle: "安装 · 卸载 · 更新 · 插件市场", Keyword: "plugin plugins 插件 市场 market", Kind: "cmd", Icon: "puzzle"},
}

// loadApps 在后台列出本机已安装的应用，供搜索使用。
func loadApps() {
	list, err := mygo.Shell.InstalledApps()
	if err != nil {
		log.Printf("kite: list installed apps: %v", err)
		return
	}
	appsMu.Lock()
	apps = list
	appsMu.Unlock()
}

// Search 按关键字过滤命令，并从本机应用里找匹配项。
// 返回顺序：内置命令 → 插件命令 → 本机应用（便于前端分组展示）。
func (Launcher) Search(query string) []Command {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]Command, 0, len(builtins)+16)
	for _, c := range builtins {
		if q == "" || strings.Contains(strings.ToLower(c.Title), q) || strings.Contains(c.Keyword, q) {
			out = append(out, c)
		}
	}
	for _, c := range pluginCommands() {
		if q == "" || strings.Contains(strings.ToLower(c.Title), q) || strings.Contains(c.Keyword, q) {
			out = append(out, c)
		}
	}
	if q != "" {
		appsMu.RLock()
		matched := make([]mygo.InstalledApp, 0, 16)
		for _, a := range apps {
			if strings.Contains(strings.ToLower(a.Name), q) {
				matched = append(matched, a)
				if len(matched) >= 20 {
					break
				}
			}
		}
		appsMu.RUnlock()
		for _, a := range matched {
			out = append(out, Command{
				ID:       "app:" + a.ID,
				Title:    a.Name,
				Subtitle: "本机应用",
				Keyword:  "app",
				Kind:     "app",
				Icon:     "app",
				Image:    appIconData(a),
			})
		}
	}
	return out
}

// Run 执行一条命令。
func (Launcher) Run(id string) string {
	if strings.HasPrefix(id, "plugin:") {
		parts := strings.SplitN(id, ":", 3)
		if len(parts) < 2 {
			return "无效的插件命令"
		}
		p := openPluginWindow(parts[1])
		if p == nil {
			return "打开插件失败"
		}
		if launcherWindow != nil {
			launcherWindow.Hide()
		}
		return "已打开 " + p.Name
	}
	if strings.HasPrefix(id, "app:") {
		return launchApp(strings.TrimPrefix(id, "app:"))
	}
	switch id {
	case "hello":
		return "Hello from Go — 双向 IPC 已经跑通。"
	case "plugins":
		openManagerWindow()
		if launcherWindow != nil {
			launcherWindow.Hide()
		}
		return "已打开插件管理"
	case "time":
		return time.Now().Format("2006-01-02 15:04:05")
	case "about":
		appsMu.RLock()
		n := len(apps)
		appsMu.RUnlock()
		return fmt.Sprintf("Kite 0.1.0 · Go + MyGo · 已索引 %d 个应用", n)
	}
	return "unknown command: " + id
}

func launchApp(id string) string {
	appsMu.RLock()
	var found *mygo.InstalledApp
	for i := range apps {
		if apps[i].ID == id {
			a := apps[i]
			found = &a
			break
		}
	}
	appsMu.RUnlock()
	if found == nil {
		return "找不到应用: " + id
	}
	if launcherWindow != nil {
		launcherWindow.Hide()
	}
	if err := mygo.Shell.LaunchApp(*found); err != nil {
		return "启动失败: " + err.Error()
	}
	return "已启动 " + found.Name
}

// Hide 让前端可以在按 Esc 时收起窗口。
func (Launcher) Hide() bool {
	if launcherWindow != nil {
		launcherWindow.Hide()
	}
	return true
}

// Shortcut 返回实际注册成功的全局快捷键，前端用它显示提示。
func (Launcher) Shortcut() string {
	return registeredShortcut
}

// showLauncher 把面板放到光标所在显示器从上往下三分之一处，像 Spotlight 那样。
func showLauncher() {
	if launcherWindow == nil {
		return
	}
	d := mygo.Screen.DisplayNearestPoint(mygo.Screen.CursorScreenPoint())
	w, h := launcherWindow.Size()
	launcherWindow.SetPosition(
		d.WorkArea.X+(d.WorkArea.Width-w)/2,
		d.WorkArea.Y+(d.WorkArea.Height-h)/3,
	)
	launcherWindow.Show()
	launcherWindow.Focus()
	log.Printf("kite: show on display %s", d.Label)
	_ = Shown.Emit(launcherWindow, true)
	go loadApps()
}

func toggleLauncher() {
	if launcherWindow == nil {
		return
	}
	if launcherWindow.IsVisible() {
		launcherWindow.Hide()
		return
	}
	showLauncher()
}

func main() {
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	initConfig()
	initPluginDir()
	bootstrapBundledPlugins()
	loadPlugins()
	startPluginServer()
	watchPlugins()
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnSecondInstance(func([]string, string) { showLauncher() })

	mygo.Bind(Launcher{})

	mygo.App.WhenReady(func() {
		launcherWindow = mygo.NewWindow(mygo.WindowOptions{
			Title:           "Kite",
			Width:           680,
			Height:          480,
			Frameless:       true,
			CornerRadius:    12,
			AlwaysOnTop:     true,
			SkipTaskbar:     true,
			Panel:           true,
			Hidden:          true,
			DisableResize:   true,
			BackgroundColor: "light-dark(#f7f8fb, #101217)",
			URL:             "/",
		})
		if p := launcherWindow.Page(); p != nil {
			p.OnDidFailLoad(func(err *mygo.LoadError) { log.Printf("kite: load failed: %+v", err) })
			p.OnDidFinishLoad(func() { log.Printf("kite: page loaded") })
		}
		launcherWindow.OnClose(func(e *mygo.CloseEvent) {
			if e.Quitting {
				return
			}
			e.PreventDefault()
			launcherWindow.Hide()
		})
		launcherWindow.OnBlur(func() {
			// KITE_KEEP_OPEN=1 时保持窗口，便于在开发中观察界面。
			if os.Getenv("KITE_KEEP_OPEN") == "1" {
				return
			}
			launcherWindow.Hide()
		})

		for _, acc := range []string{"Alt+Shift+Space", "Ctrl+Alt+Space", "Alt+Space", "Ctrl+Shift+Space"} {
			if err := mygo.GlobalShortcut.Register(acc, toggleLauncher); err != nil {
				log.Printf("kite: register %s failed: %v", acc, err)
				continue
			}
			registeredShortcut = acc
			log.Printf("kite: registered %s", acc)
			return
		}
		log.Printf("kite: no shortcut could be registered; showing the launcher")
		showLauncher()
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
