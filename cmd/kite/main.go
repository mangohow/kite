package main

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/egoist/mygo"
	pinyin "github.com/mozillazg/go-pinyin"
)

// Command 是启动器里的一条可执行项。
type Command struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Keyword  string `json:"keyword"`
	Kind     string `json:"kind"`              // cmd | plugin | app | recent | pinned | web
	Icon     string `json:"icon"`              // spark | clock | info | puzzle | app | db | zap | calc | globe | settings | docker | llm
	Image    string `json:"image,omitempty"`   // 应用的真实图标（PNG data URL）
	IconURL  string `json:"iconUrl,omitempty"` // 插件自定义图标（SVG / PNG data URL）
}

// Launcher 的导出方法会被 mygo generate 变成前端的类型化函数。
type Launcher struct{}

var (
	launcherWindow     *mygo.Window
	registeredShortcut string

	appsMu sync.RWMutex
	apps   []appEntry

	iconCacheMu sync.Mutex
	iconCache   = map[string]string{} // 应用 id -> PNG data URL（空串表示取不到）

	usageMu   sync.Mutex
	usagePath string
	usageData = map[string]appUsage{} // 应用 id -> 使用记录
)

// appEntry 是带拼音检索键的本机应用。
type appEntry struct {
	app      mygo.InstalledApp
	lower    string
	pinyin   string
	initials string
}

// Shown 在窗口被唤起时发给页面：清空输入并聚焦搜索框。
var Shown = mygo.NewEvent[bool]("shown")

var builtins = []Command{
	{ID: "hello", Title: "Hello Kite", Subtitle: "打个招呼，验证双向 IPC", Keyword: "hello", Kind: "cmd", Icon: "spark"},
	{ID: "time", Title: "当前时间", Subtitle: "显示系统时间", Keyword: "time 时间", Kind: "cmd", Icon: "clock"},
	{ID: "about", Title: "关于 Kite", Subtitle: "版本与运行环境信息", Keyword: "about 关于", Kind: "cmd", Icon: "info"},
	{ID: "plugins", Title: "插件管理", Subtitle: "安装 · 卸载 · 更新 · 插件市场", Keyword: "plugin plugins 插件 市场 market", Kind: "cmd", Icon: "puzzle"},
	{ID: "settings", Title: "设置", Subtitle: "全局快捷键 · 启动器偏好", Keyword: "settings setting 设置 偏好 快捷键 shortcut hotkey", Kind: "cmd", Icon: "settings"},
	{ID: "llm", Title: "大模型", Subtitle: "管理多个大模型 · 供插件调用", Keyword: "llm ai 大模型 模型 model 智能 对话 设置", Kind: "cmd", Icon: "llm"},
	{ID: "quick", Title: "快捷启动", Subtitle: "把常用程序添加到启动器首页", Keyword: "quick 快捷启动 添加 程序 应用 app 快捷方式", Kind: "cmd", Icon: "plus"},
}

// appIconData 返回应用的真实图标（PNG data URL），按应用 id 缓存。
func appIconData(a mygo.InstalledApp) string {
	return cachedFileIconData(a.ID, a.Path)
}

var (
	pinyinOnce sync.Once
	pinyinArgs pinyin.Args
)

// toAppEntry 预计算拼音全拼与首字母，供搜索使用（wx → 微信；vsc → Visual Studio Code）。
func toAppEntry(a mygo.InstalledApp) appEntry {
	pinyinOnce.Do(func() {
		pinyinArgs = pinyin.NewArgs()
		pinyinArgs.Fallback = func(r rune, _ pinyin.Args) []string { return []string{string(r)} }
	})
	var full, initials strings.Builder
	prevASCII := false
	for _, r := range a.Name {
		if unicode.Is(unicode.Han, r) {
			prevASCII = false
			if syl := pinyin.Pinyin(string(r), pinyinArgs); len(syl) > 0 && len(syl[0]) > 0 && syl[0][0] != "" {
				s := syl[0][0]
				full.WriteString(s)
				if rs := []rune(s); len(rs) > 0 {
					initials.WriteString(strings.ToLower(string(rs[0])))
				}
			}
			continue
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			lower := strings.ToLower(string(r))
			full.WriteString(lower)
			if !prevASCII {
				initials.WriteString(lower)
			}
			prevASCII = true
			continue
		}
		prevASCII = false
	}
	return appEntry{
		app:      a,
		lower:    strings.ToLower(a.Name),
		pinyin:   strings.ToLower(full.String()),
		initials: strings.ToLower(initials.String()),
	}
}

// loadApps 在后台列出本机已安装的应用，供搜索使用。
func loadApps() {
	list, err := shellInstalledAppsFunc()
	if err != nil {
		log.Printf("kite: list installed apps: %v", err)
		return
	}
	entries := make([]appEntry, 0, len(list))
	for _, a := range list {
		entries = append(entries, toAppEntry(a))
	}
	appsMu.Lock()
	apps = entries
	appsMu.Unlock()
}

// ---------- 使用频率（frecency） ----------

type appUsage struct {
	Count int   `json:"count"`
	Last  int64 `json:"last"`
}

func initUsage() {
	usagePath = filepath.Join(configDir(), "usage.json")
	usageData = map[string]appUsage{}
	if b, err := os.ReadFile(usagePath); err == nil {
		_ = json.Unmarshal(b, &usageData)
	}
}

func saveUsageLocked() {
	if b, err := json.MarshalIndent(usageData, "", "  "); err == nil {
		_ = os.WriteFile(usagePath, b, 0o600)
	}
}

func recordAppUse(id string) {
	usageMu.Lock()
	defer usageMu.Unlock()
	u := usageData[id]
	u.Count++
	u.Last = time.Now().Unix()
	usageData[id] = u
	saveUsageLocked()
}

// appScore 越近使用、越常使用分越高。
func appScore(id string) float64 {
	usageMu.Lock()
	u := usageData[id]
	usageMu.Unlock()
	if u.Count == 0 {
		return 0
	}
	age := time.Since(time.Unix(u.Last, 0))
	w := 1.0
	switch {
	case age < 24*time.Hour:
		w = 3
	case age < 7*24*time.Hour:
		w = 2
	}
	return float64(u.Count)*w + 1
}

// recentCommands 返回最近使用过的插件命令 / 内置命令 / 本机应用（最多 limit 个），供启动器首页「最近使用」。
func recentCommands(limit int) []Command {
	usageMu.Lock()
	type entry struct {
		id   string
		last int64
	}
	var list []entry
	for id, u := range usageData {
		if u.Count > 0 {
			list = append(list, entry{id, u.Last})
		}
	}
	usageMu.Unlock()
	if len(list) == 0 {
		return nil
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].last != list[j].last {
			return list[i].last > list[j].last
		}
		return list[i].id < list[j].id
	})
	out := make([]Command, 0, limit)
	for _, k := range list {
		c, ok := resolveCommandByID(k.id)
		if !ok {
			continue
		}
		c.Kind = "recent"
		out = append(out, c)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// frequentCommands 按 frecency 得分（使用次数 × 最近使用权重）返回启动器首页「常用」命令。
// 与「最近使用」不同，频繁使用的命令会排在前面，而不仅看最后一次使用时间。
func frequentCommands(limit int) []Command {
	usageMu.Lock()
	type entry struct {
		id    string
		last  int64
		count int
	}
	var list []entry
	for id, u := range usageData {
		if u.Count > 0 {
			list = append(list, entry{id, u.Last, u.Count})
		}
	}
	usageMu.Unlock()
	if len(list) == 0 {
		return nil
	}
	now := time.Now()
	score := func(e entry) float64 {
		age := now.Sub(time.Unix(e.last, 0))
		w := 1.0
		switch {
		case age < 24*time.Hour:
			w = 3
		case age < 7*24*time.Hour:
			w = 2
		}
		return float64(e.count)*w + 1
	}
	sort.Slice(list, func(i, j int) bool {
		si, sj := score(list[i]), score(list[j])
		if si != sj {
			return si > sj
		}
		if list[i].last != list[j].last {
			return list[i].last > list[j].last
		}
		return list[i].id < list[j].id
	})
	out := make([]Command, 0, limit)
	for _, k := range list {
		c, ok := resolveCommandByID(k.id)
		if !ok {
			continue
		}
		c.Kind = "frequent"
		out = append(out, c)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// pinnedCommands 按固定顺序返回启动器首页「已固定」的命令；已卸载 / 已删除的插件命令自动跳过。
func pinnedCommands() []Command {
	pinned := loadConfig().Pinned
	if len(pinned) == 0 {
		return nil
	}
	out := make([]Command, 0, len(pinned))
	seen := map[string]bool{}
	for _, id := range pinned {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		c, ok := resolveCommandByID(id)
		if !ok {
			continue
		}
		c.Kind = "pinned"
		out = append(out, c)
	}
	return out
}

// resolveCommandByID 把命令 id 还原成可执行的 Command：
// plugin:<插件id>:<命令id> / app:<应用id> / 内置命令 id（兼容旧版直接存应用 id 的使用记录）。
func resolveCommandByID(id string) (Command, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Command{}, false
	}
	if strings.HasPrefix(id, "quick:") {
		eid := strings.TrimPrefix(id, "quick:")
		if eid == "add" {
			return Command{}, false
		}
		if e, ok := findQuickLaunchEntry(eid); ok {
			return quickLaunchCommand(e), true
		}
		return Command{}, false
	}
	if strings.HasPrefix(id, "bookmark:") {
		raw, ok := decodeChromeBookmarkID(id)
		if !ok || !isWebBookmarkURL(raw) {
			return Command{}, false
		}
		b, _ := findChromeBookmarkByID(id)
		return chromeBookmarkCommand(b), true
	}
	if strings.HasPrefix(id, "plugin:") {
		for _, c := range pluginCommands() {
			if c.ID == id {
				return c, true
			}
		}
		return Command{}, false
	}
	for _, c := range builtins {
		if c.ID == id {
			return c, true
		}
	}
	appID := strings.TrimPrefix(id, "app:")
	appsMu.RLock()
	defer appsMu.RUnlock()
	for _, e := range apps {
		if e.app.ID == appID {
			return Command{
				ID:       "app:" + e.app.ID,
				Title:    e.app.Name,
				Subtitle: "本机应用",
				Keyword:  "app",
				Kind:     "app",
				Icon:     "app",
				Image:    appIconData(e.app),
			}, true
		}
	}
	return Command{}, false
}

// TogglePin 固定 / 取消固定启动器首页的一条命令，返回操作后是否处于固定状态。
func (Launcher) TogglePin(id string) bool {
	id = strings.TrimSpace(id)
	if _, ok := resolveCommandByID(id); !ok {
		return false
	}
	pinned := false
	_, err := updateConfig(func(c *AppConfig) {
		idx := -1
		for i, v := range c.Pinned {
			if v == id {
				idx = i
				break
			}
		}
		if idx >= 0 {
			c.Pinned = append(c.Pinned[:idx], c.Pinned[idx+1:]...)
			pinned = false
			return
		}
		c.Pinned = append(c.Pinned, id)
		pinned = true
	})
	if err != nil {
		return false
	}
	return pinned
}

func isASCIIAlphaNum(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

// appMatches 依次匹配 名称 / 拼音全拼 / 首字母。
func appMatches(e appEntry, q string) bool {
	if strings.Contains(e.lower, q) {
		return true
	}
	compact := strings.ReplaceAll(q, " ", "")
	if compact == "" {
		return false
	}
	if isASCIIAlphaNum(compact) {
		return strings.Contains(e.pinyin, compact) || strings.Contains(e.initials, compact)
	}
	return false
}

// Search 按关键字过滤命令、插件、本机应用，并给出计算 / 网页搜索候选。
func (Launcher) Search(query string) []Command {
	raw := strings.TrimSpace(query)
	q := strings.ToLower(raw)
	out := make([]Command, 0, 24)

	// 空查询：常用（frecency）→ 已固定 → 内置命令 → 插件（前端按 kind 渲染为首页网格分区）
	if q == "" {
		out = append(out, frequentCommands(8)...)
		out = append(out, pinnedCommands()...)
		out = append(out, builtins...)
		out = append(out, pluginCommands()...)
		out = append(out, quickLaunchCommands()...)
		return out
	}

	// 计算器
	if value, ok := calcExpr(q); ok {
		out = append(out, Command{
			ID:       "calc:" + value,
			Title:    value,
			Subtitle: "计算 · " + q + " =",
			Kind:     "cmd",
			Icon:     "calc",
		})
	}

	for _, c := range builtins {
		if strings.Contains(strings.ToLower(c.Title), q) || strings.Contains(c.Keyword, q) {
			out = append(out, c)
		}
	}
	for _, c := range pluginCommands() {
		if strings.Contains(strings.ToLower(c.Title), q) || strings.Contains(c.Keyword, q) {
			out = append(out, c)
		}
	}
	// 快捷启动条目优先于普通已安装应用；同名应用结果在下面去重。
	out = append(out, quickLaunchSearch(q, 8)...)
	quickApps := quickLaunchAppIDs()

	type matched struct {
		e     appEntry
		score float64
	}
	appsMu.RLock()
	var ms []matched
	for _, e := range apps {
		if quickApps[e.app.ID] {
			continue
		}
		if appMatches(e, q) {
			ms = append(ms, matched{e, appScore(e.app.ID)})
		}
	}
	appsMu.RUnlock()
	sort.SliceStable(ms, func(i, j int) bool {
		if ms[i].score != ms[j].score {
			return ms[i].score > ms[j].score
		}
		return ms[i].e.app.Name < ms[j].e.app.Name
	})
	if len(ms) > 20 {
		ms = ms[:20]
	}
	for _, m := range ms {
		out = append(out, Command{
			ID:       "app:" + m.e.app.ID,
			Title:    m.e.app.Name,
			Subtitle: "本机应用",
			Keyword:  "app",
			Kind:     "app",
			Icon:     "app",
			Image:    appIconData(m.e.app),
		})
	}

	// Chrome 书签搜索（按标题 / URL 匹配）
	out = append(out, searchChromeBookmarks(q, chromeBookmarkSearchLimit)...)

	// 网页搜索兜底
	out = append(out, Command{
		ID:       "web:" + raw,
		Title:    "在浏览器中搜索 “" + raw + "”",
		Subtitle: "网页搜索 · Bing",
		Kind:     "web",
		Icon:     "globe",
	})
	return out
}

// Run 执行一条命令。任何意外 panic 都转成错误结果返回给界面，避免拖垮主进程。
func (Launcher) Run(id string) (out string) {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("kite: panic in Run(%q): %v\n%s", id, rec, debug.Stack())
			out = "执行失败：内部错误"
		}
	}()
	return runCommand(id)
}

func runCommand(id string) string {
	if strings.HasPrefix(id, "quick:") {
		eid := strings.TrimPrefix(id, "quick:")
		if eid == "add" {
			return "请在启动器页面点击「添加快捷启动」打开选择面板"
		}
		return launchQuickLaunch(eid)
	}
	if strings.HasPrefix(id, "bookmark:") {
		return openChromeBookmark(id)
	}
	if strings.HasPrefix(id, "web:") {
		q := strings.TrimPrefix(id, "web:")
		if launcherWindow != nil {
			launcherWindow.Hide()
		}
		if err := mygo.Shell.OpenExternal("https://www.bing.com/search?q=" + url.QueryEscape(q)); err != nil {
			return "打开浏览器失败: " + err.Error()
		}
		return "已在浏览器中搜索: " + q
	}
	if strings.HasPrefix(id, "calc:") {
		return "结果: " + strings.TrimPrefix(id, "calc:")
	}
	if strings.HasPrefix(id, "plugin:") {
		parts := strings.SplitN(id, ":", 3)
		if len(parts) < 2 {
			return "无效的插件命令"
		}
		p, needConsent, msg := openOrConsentPlugin(parts[1])
		if p == nil {
			if msg != "" {
				return msg
			}
			return "打开插件失败"
		}
		if launcherWindow != nil {
			launcherWindow.Hide()
		}
		if needConsent {
			return "请先确认 " + p.Name + " 的权限申请"
		}
		recordAppUse(id)
		return "已打开 " + p.Name
	}
	if strings.HasPrefix(id, "app:") {
		return launchApp(strings.TrimPrefix(id, "app:"))
	}
	switch id {
	case "hello":
		return "Hello from Go — 双向 IPC 已经跑通。"
	case "plugins":
		recordAppUse("plugins")
		openManagerWindow()
		if launcherWindow != nil {
			launcherWindow.Hide()
		}
		return "已打开插件管理"
	case "settings":
		recordAppUse("settings")
		openSettingsWindow("")
		if launcherWindow != nil {
			launcherWindow.Hide()
		}
		return "已打开设置"
	case "llm":
		recordAppUse("llm")
		openSettingsWindow("llm")
		if launcherWindow != nil {
			launcherWindow.Hide()
		}
		return "已打开大模型设置"
	case "quick":
		return "请在启动器首页点击「添加快捷启动」选择程序"
	case "time":
		return time.Now().Format("2006-01-02 15:04:05")
	case "about":
		appsMu.RLock()
		n := len(apps)
		appsMu.RUnlock()
		return fmt.Sprintf("Kite %s · Go + MyGo · 已索引 %d 个应用", appVersion, n)
	}
	return "unknown command: " + id
}

func launchApp(id string) string {
	appsMu.RLock()
	var found *appEntry
	for i := range apps {
		if apps[i].app.ID == id {
			e := apps[i]
			found = &e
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
	if err := quickLaunchLaunchAppFunc(found.app); err != nil {
		return "启动失败: " + err.Error()
	}
	recordAppUse(id)
	return "已启动 " + found.app.Name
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
	reg, _ := shortcutState()
	return reg
}

// Settings 打开设置窗口（全局快捷键等），由启动器右上角的快捷键提示点击触发。
func (Launcher) Settings() bool {
	w := openSettingsWindow("")
	if launcherWindow != nil {
		launcherWindow.Hide()
	}
	return w != nil
}

// Appearance 返回启动器外观设置（不透明度、壁纸与自定义壁纸 data URL），供前端初始化时读取。
func (Launcher) Appearance() string {
	b, err := json.Marshal(launcherAppearancePayload())
	if err != nil {
		return "{}"
	}
	return string(b)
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
	go loadChromeBookmarks(false)
}

// openLauncherFromTray 是托盘图标左键单击 / 双击的入口：
// 打开启动器；如果它已经可见（例如双击在第一次点击后已经弹出），只聚焦不重置输入。
func openLauncherFromTray() {
	if launcherWindow == nil {
		return
	}
	if launcherWindow.IsVisible() {
		launcherWindow.Focus()
		return
	}
	showLauncher()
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
	// 脚手架子命令：kite plugin new <id>（不启动宿主，直接生成插件骨架后退出）。
	if len(os.Args) >= 2 && os.Args[1] == "plugin" {
		os.Exit(runPluginNew(os.Args[2:]))
	}
	if len(os.Args) > 1 && os.Args[1] == "--serve" {
		runDevServer()
		return
	}
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	initConfig()
	migrateConfigSecrets()
	initUsage()
	initPluginDir()
	bootstrapBundledPlugins()
	initStorageSubsystem()
	startBundledEverything()
	loadPlugins()
	startPluginServer()
	initCommandSubsystem()
	startScheduler()
	watchPlugins()
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnSecondInstance(func([]string, string) { showLauncher() })

	mygo.Bind(Launcher{})

	mygo.App.WhenReady(func() {
		opacity, bgColor := launcherAppearanceInit()
		launcherWindow = mygo.NewWindow(mygo.WindowOptions{
			Title:           "Kite",
			Width:           760,
			Height:          520,
			Frameless:       true,
			CornerRadius:    12,
			AlwaysOnTop:     true,
			SkipTaskbar:     true,
			Panel:           true,
			Hidden:          true,
			DisableResize:   true,
			Opacity:         opacity,
			BackgroundColor: bgColor,
			URL:             "/",
			// WebView2 的浏览器进程只能启动一次：把关闭后台节流的开关放在首个页面窗口上，
			// 后续插件窗口 / 隐藏调度窗口（ThrottlingOff）才能共享同一个不节流的浏览器环境。
			Page: mygo.PageOptions{BackgroundThrottling: mygo.ThrottlingOff},
		})
		applyWindowIcon(launcherWindow)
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
			// 子进程（如 es.exe）启动瞬间可能抢占前台焦点：焦点保护窗口内忽略这次失焦，
			// 避免边输入 `>file:` 边搜索时启动器被误收起。
			if launcherFocusGuarded() {
				log.Printf("kite: ignore launcher blur during focus guard")
				return
			}
			launcherWindow.Hide()
		})

		if !registerInitialShortcut() {
			showLauncher()
		}
		setupTray()
		startClipboardWatcher()
		time.AfterFunc(1200*time.Millisecond, notifyShortcutConflict)
		// 开发辅助：KITE_AUTO_OPEN=<插件 id> 启动后自动打开该插件窗口（不弹启动器），便于插件调试与热更新验证。
		if id := strings.TrimSpace(os.Getenv("KITE_AUTO_OPEN")); id != "" {
			time.AfterFunc(700*time.Millisecond, func() {
				if p, needConsent, _ := openOrConsentPlugin(id); p != nil && !needConsent {
					log.Printf("kite: auto-opened plugin %s (KITE_AUTO_OPEN)", id)
				}
			})
		}
	})

	if err := mygo.App.Run(); err != nil {
		stopBundledEverything()
		log.Fatal(err)
	}
	stopBundledEverything()
}

// ---------- 计算器 ----------

type calcParser struct {
	s   []rune
	pos int
}

func (p *calcParser) skipSpace() {
	for p.pos < len(p.s) && p.s[p.pos] == ' ' {
		p.pos++
	}
}

func (p *calcParser) peek() rune {
	p.skipSpace()
	if p.pos < len(p.s) {
		return p.s[p.pos]
	}
	return 0
}

func (p *calcParser) expr() (float64, bool) {
	v, ok := p.term()
	if !ok {
		return 0, false
	}
	for {
		switch p.peek() {
		case '+':
			p.pos++
			r, ok := p.term()
			if !ok {
				return 0, false
			}
			v += r
		case '-':
			p.pos++
			r, ok := p.term()
			if !ok {
				return 0, false
			}
			v -= r
		default:
			return v, true
		}
	}
}

func (p *calcParser) term() (float64, bool) {
	v, ok := p.factor()
	if !ok {
		return 0, false
	}
	for {
		switch p.peek() {
		case '*':
			p.pos++
			r, ok := p.factor()
			if !ok {
				return 0, false
			}
			v *= r
		case '/':
			p.pos++
			r, ok := p.factor()
			if !ok || r == 0 {
				return 0, false
			}
			v /= r
		case '%':
			p.pos++
			r, ok := p.factor()
			if !ok || r == 0 {
				return 0, false
			}
			v = math.Mod(v, r)
		default:
			return v, true
		}
	}
}

func (p *calcParser) factor() (float64, bool) {
	p.skipSpace()
	if p.pos >= len(p.s) {
		return 0, false
	}
	switch p.s[p.pos] {
	case '+':
		p.pos++
		return p.factor()
	case '-':
		p.pos++
		v, ok := p.factor()
		return -v, ok
	case '(':
		p.pos++
		v, ok := p.expr()
		if !ok {
			return 0, false
		}
		if p.peek() != ')' {
			return 0, false
		}
		p.pos++
		return v, true
	default:
		start := p.pos
		dot := false
		for p.pos < len(p.s) {
			r := p.s[p.pos]
			if r >= '0' && r <= '9' {
				p.pos++
				continue
			}
			if r == '.' && !dot {
				dot = true
				p.pos++
				continue
			}
			break
		}
		if p.pos == start {
			return 0, false
		}
		v, err := strconv.ParseFloat(string(p.s[start:p.pos]), 64)
		if err != nil {
			return 0, false
		}
		return v, true
	}
}

// calcExpr 计算只含数字、四则运算、括号与空格的表达式。
func calcExpr(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 64 {
		return "", false
	}
	hasDigit, hasOp := false, false
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			hasDigit = true
		case r == '+' || r == '-' || r == '*' || r == '/' || r == '%':
			hasOp = true
		case r == ' ' || r == '.' || r == '(' || r == ')':
		default:
			return "", false
		}
	}
	if !hasDigit || !hasOp {
		return "", false
	}
	p := &calcParser{s: []rune(s)}
	v, ok := p.expr()
	p.skipSpace()
	if !ok || p.pos != len(p.s) || math.IsNaN(v) || math.IsInf(v, 0) {
		return "", false
	}
	if v == math.Trunc(v) && math.Abs(v) < 1e15 {
		return strconv.FormatInt(int64(v), 10), true
	}
	return strconv.FormatFloat(v, 'f', -1, 64), true
}
