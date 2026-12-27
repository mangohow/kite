package main

import (
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/fsnotify/fsnotify"
)

// bundledPlugins 是出厂插件，只用于首次运行时复制到用户插件目录。
//
//go:embed plugins
var bundledPlugins embed.FS

// managerDist 是宿主自带的「插件管理」页面。
//
//go:embed manager
var managerDist embed.FS

// consentDist 是宿主自带的「插件权限授权」确认页。
//
//go:embed consent
var consentDist embed.FS

// PluginCommand 是插件在 plugin.json 里声明的一条启动器命令。
type PluginCommand struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Keywords string `json:"keywords"`
}

// PluginRegistryCommand 是插件在 plugin.json 的 registryCommands 里声明的一条 > 命令。
// 宿主在插件加载时自动注册到命令注册表（Source = plugin:<id>），由插件页面通过
// window.kite.onCommand(namespace, handler) 提供执行逻辑；需要 commands 权限。
type PluginRegistryCommand struct {
	Namespace   string     `json:"namespace"`
	Label       string     `json:"label"`
	Hint        string     `json:"hint"`
	Keywords    []string   `json:"keywords,omitempty"`
	AuthService string     `json:"authService,omitempty"`
	Match       *MatchRule `json:"match,omitempty"`
}

// AgentToolDef 是插件向 Kite Agent 声明的可调用工具（实际处理器由页面 kite.agent.onToolCall 绑定）。
type AgentToolDef struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}

// PluginManifest 是 plugin.json 的内容。
type PluginManifest struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description"`
	Author      string `json:"author"`
	// Icon 是插件目录内的图标文件（svg / png / jpg / webp，相对路径），用于启动器、管理页与授权页。
	Icon string `json:"icon,omitempty"`
	// Homepage 是插件主页或文档地址（管理页可一键在浏览器中打开）。
	Homepage string `json:"homepage,omitempty"`
	// MinAppVersion 是插件要求的最低 Kite 版本（x.y.z）；高于当前版本时不加载、不打开。
	MinAppVersion string          `json:"minAppVersion,omitempty"`
	Permissions   []string        `json:"permissions"`
	Commands      []PluginCommand `json:"commands"`
	// RegistryCommands 声明插件向 > 命令系统注册的命令（需要 commands 权限）。
	RegistryCommands []PluginRegistryCommand `json:"registryCommands,omitempty"`
	// Settings 声明插件自己的配置项，宿主会在插件管理页渲染设置表单。
	Settings []PluginSetting `json:"settings,omitempty"`
	// AgentTools 声明可被 Kite Agent 调用的工具（元数据）；需要 agent 权限。
	AgentTools []AgentToolDef `json:"agentTools,omitempty"`
}

var (
	pluginsDir   string
	headlessMode bool // --serve 无界面模式：不创建任何原生窗口 / 不依赖 mygo.App

	apiBase  string
	apiToken string

	pluginMu        sync.RWMutex
	pluginList      []PluginManifest
	pluginTokens    = map[string]string{} // 插件 id -> 该插件专用的 API token
	disabledPlugins = map[string]bool{}   // 被用户禁用的插件 id

	pluginsWatchMu sync.Mutex
	lastPluginSigs = map[string]string{}

	pluginWinsMu sync.Mutex
	pluginWins   = map[string]*mygo.Window{}

	managerWindow *mygo.Window
)

// configDirOverride 仅供测试覆盖数据目录。
var configDirOverride string

// configDir 返回用户数据目录（Windows 下为 %APPDATA%\kite）。
// 可用 KITE_DATA_DIR 覆盖，便于多实例、便携运行与自动化 e2e 隔离。
func configDir() string {
	if configDirOverride != "" {
		return configDirOverride
	}
	if d := strings.TrimSpace(os.Getenv("KITE_DATA_DIR")); d != "" {
		return d
	}
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		dir = "."
	}
	return filepath.Join(dir, "kite")
}

func initPluginDir() {
	pluginsDir = filepath.Join(configDir(), "plugins")
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		log.Printf("kite: mkdir plugins: %v", err)
	}
}

type seedMarker struct {
	SeededIDs []string `json:"seededIds"`
	UpdatedAt string   `json:"updatedAt,omitempty"`
}

// legacySeededIDs 是 0.3.0 及以前内置的插件。那些版本的 .seeded 只是时间戳文本，
// 升级后按此推断哪些插件是「用户可能主动卸载过的」，避免把用户卸载的旧插件装回。
var legacySeededIDs = []string{"mysql", "redis"}

// readSeedMarker 读取 .seeded：返回已播种过的插件 id 集合，以及标记是否为旧格式。
func readSeedMarker(path string) (map[string]bool, bool) {
	seeded := map[string]bool{}
	b, err := os.ReadFile(path)
	if err != nil {
		return seeded, false
	}
	var m seedMarker
	if json.Unmarshal(b, &m) == nil && len(m.SeededIDs) > 0 {
		for _, id := range m.SeededIDs {
			seeded[id] = true
		}
		return seeded, false
	}
	for _, id := range legacySeededIDs {
		seeded[id] = true
	}
	return seeded, true
}

func writeSeedMarker(path string, seeded map[string]bool) {
	ids := make([]string, 0, len(seeded))
	for id, ok := range seeded {
		if ok {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	b, err := json.MarshalIndent(seedMarker{SeededIDs: ids, UpdatedAt: time.Now().Format(time.RFC3339)}, "", "  ")
	if err != nil {
		return
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		log.Printf("kite: write seed marker: %v", err)
	}
}

// bundledDirNames 返回内嵌出厂插件的目录名列表。
func bundledDirNames() []string {
	entries, err := bundledPlugins.ReadDir("plugins")
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}

// bootstrapBundledPlugins 首次运行时把全部出厂插件复制到用户插件目录；
// 之后每次启动：
//   - 新版本新增的出厂插件（从未播种过）自动安装；
//   - 已安装的出厂插件若内置版本更高，自动用新版覆盖；
//   - 用户主动卸载过的插件（在 .seeded 里记录过但现在目录不存在）不会装回。
func bootstrapBundledPlugins() {
	marker := filepath.Join(pluginsDir, ".seeded")
	if _, err := os.Stat(marker); err != nil {
		if err := installBundledPlugins(); err != nil {
			log.Printf("kite: seed bundled plugins: %v", err)
			return
		}
		seeded := map[string]bool{}
		for _, id := range bundledDirNames() {
			seeded[id] = true
		}
		writeSeedMarker(marker, seeded)
		return
	}
	seeded, legacy := readSeedMarker(marker)
	added, upgraded, dirty := syncBundledPlugins(seeded, legacy)
	if len(added) > 0 {
		log.Printf("kite: new bundled plugins installed: %v", added)
	}
	if len(upgraded) > 0 {
		log.Printf("kite: bundled plugins upgraded: %v", upgraded)
	}
	if dirty {
		writeSeedMarker(marker, seeded)
	}
}

// syncBundledPlugins 对照内嵌插件与用户目录：
//   - 用户目录缺少且从未播种过 → 新增安装并记入 seeded；
//   - 用户目录存在但内置版本更高 → 覆盖升级；
//   - 用户目录缺少但已播种过 → 视为用户卸载，跳过。
//
// legacy 为 true 表示标记是旧版格式（仅含 legacySeededIDs），需要写回新格式。
func syncBundledPlugins(seeded map[string]bool, legacy bool) (added, upgraded []string, dirty bool) {
	entries, err := bundledPlugins.ReadDir("plugins")
	if err != nil {
		return nil, nil, legacy
	}
	dirty = legacy
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		raw, err := bundledPlugins.ReadFile("plugins/" + name + "/plugin.json")
		if err != nil {
			continue
		}
		var bundled PluginManifest
		if json.Unmarshal(raw, &bundled) != nil {
			continue
		}
		installedRaw, err := os.ReadFile(filepath.Join(pluginsDir, name, "plugin.json"))
		if err != nil {
			if seeded[name] {
				continue // 用户主动卸载过，不自动装回
			}
			if err := installBundledPlugin(name); err != nil {
				log.Printf("kite: install new bundled plugin %s: %v", name, err)
				continue
			}
			seeded[name] = true
			added = append(added, fmt.Sprintf("%s %s", name, bundled.Version))
			dirty = true
			continue
		}
		if !seeded[name] {
			seeded[name] = true
			dirty = true
		}
		var installed PluginManifest
		if json.Unmarshal(installedRaw, &installed) != nil {
			// 清单损坏：用内置版本修复
			installed.Version = "0.0.0"
		}
		// 市场安装 / 用户上传的版本归市场与用户管理（支持更新、回滚、固定版本）：
		// 即使内置版本更高也不要用出厂版本覆盖，否则会破坏插件市场来源与回滚结果。
		if src := pluginSource(name); src == "market" || src == "upload" {
			continue
		}
		if !versionNewer(bundled.Version, installed.Version) {
			continue
		}
		if err := installBundledPlugin(name); err != nil {
			log.Printf("kite: upgrade bundled plugin %s: %v", name, err)
			continue
		}
		upgraded = append(upgraded, fmt.Sprintf("%s %s -> %s", name, installed.Version, bundled.Version))
		dirty = true
	}
	return added, upgraded, dirty
}

// upgradeBundledPlugins 兼容旧调用：同步内置插件并返回变更描述（新增 / 升级）。
func upgradeBundledPlugins() []string {
	marker := filepath.Join(pluginsDir, ".seeded")
	seeded, legacy := readSeedMarker(marker)
	added, upgraded, dirty := syncBundledPlugins(seeded, legacy)
	if dirty {
		writeSeedMarker(marker, seeded)
	}
	out := make([]string, 0, len(added)+len(upgraded))
	for _, a := range added {
		out = append(out, "added "+a)
	}
	out = append(out, upgraded...)
	return out
}

// installBundledPlugins 用内嵌的出厂插件覆盖写入用户插件目录。
func installBundledPlugins() error {
	entries, err := bundledPlugins.ReadDir("plugins")
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if err := installBundledPlugin(e.Name()); err != nil {
			return err
		}
	}
	return nil
}

// installBundledPlugin 把单个出厂插件（内嵌资源 plugins/<name>）写入用户插件目录。
func installBundledPlugin(name string) error {
	dst := filepath.Join(pluginsDir, name)
	_ = os.RemoveAll(dst)
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	src := "plugins/" + name
	err := fs.WalkDir(bundledPlugins, src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p, src), "/")
		if rel == "" {
			return nil
		}
		out := filepath.Join(dst, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		b, err := bundledPlugins.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(out, b, 0o644)
	})
	if err != nil {
		return err
	}
	// 记录来源为内置（首次播种 / 覆盖升级 / 恢复出厂）
	version := ""
	if raw, err := bundledPlugins.ReadFile(src + "/plugin.json"); err == nil {
		var m PluginManifest
		if json.Unmarshal(raw, &m) == nil {
			version = m.Version
		}
	}
	writeInstallMeta(dst, installMeta{Source: "bundled", Version: version})
	return nil
}

// versionNewer 比较 x.y.z 形式的版本号，a 比 b 新返回 true。
func versionNewer(a, b string) bool {
	pa, pb := parseVersion(a), parseVersion(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func parseVersion(v string) [3]int {
	var out [3]int
	// 去掉可能存在的预发布后缀（如 1.0.0-beta.1）
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	for i, part := range strings.SplitN(v, ".", 3) {
		n, _ := strconv.Atoi(strings.TrimSpace(part))
		out[i] = n
	}
	return out
}

// loadPlugins 从用户插件目录读取所有插件清单；本地开发模式绑定的目录会覆盖同名插件或作为新插件加载。
func loadPlugins() {
	cfg := loadConfig()
	devLinks := cfg.DevPlugins

	var list []PluginManifest
	index := map[string]int{}

	readManifest := func(id, dir string) (PluginManifest, bool) {
		raw, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
		if err != nil {
			return PluginManifest{}, false
		}
		var m PluginManifest
		if err := json.Unmarshal(raw, &m); err != nil {
			log.Printf("kite: plugin %s: bad plugin.json: %v", id, err)
			return PluginManifest{}, false
		}
		if m.ID == "" {
			m.ID = id
		}
		m.AgentTools = normalizeAgentToolDefs(m.AgentTools)
		return m, true
	}

	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		log.Printf("kite: read plugins dir: %v", err)
	} else {
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			id := e.Name()
			if _, linked := devLinks[id]; linked {
				continue // 绑定本地开发目录时以开发目录为准
			}
			if m, ok := readManifest(id, filepath.Join(pluginsDir, id)); ok {
				index[id] = len(list)
				list = append(list, m)
			}
		}
	}

	// 本地开发目录（按 id 排序，保证加载顺序稳定）
	devIDs := make([]string, 0, len(devLinks))
	for id := range devLinks {
		devIDs = append(devIDs, id)
	}
	sort.Strings(devIDs)
	for _, id := range devIDs {
		dir := strings.TrimSpace(devLinks[id])
		if !pluginIDValid(id) || dir == "" {
			continue
		}
		m, ok := readManifest(id, dir)
		if !ok {
			log.Printf("kite: dev plugin %s: cannot read plugin.json from %s", id, dir)
			continue
		}
		m.ID = id
		if idx, exists := index[id]; exists {
			list[idx] = m
		} else {
			index[id] = len(list)
			list = append(list, m)
		}
	}

	disabled := make(map[string]bool, len(cfg.DisabledPlugins))
	for _, id := range cfg.DisabledPlugins {
		disabled[id] = true
	}

	pluginMu.Lock()
	pluginList = list
	disabledPlugins = disabled
	for i := range list {
		if _, ok := pluginTokens[list[i].ID]; !ok {
			pluginTokens[list[i].ID] = randomHex(16)
		}
	}
	pluginMu.Unlock()
	log.Printf("kite: plugins loaded from disk: %d", len(list))
	// 运行期热重载 / 启用禁用后同步插件在清单里声明的 > 命令；首次启动时
	// 命令子系统尚未初始化，由 initCommandSubsystem 负责首次同步。
	if commandRegistryInitialized() {
		syncPluginRegistryCommands()
	}
}

// computePluginSigs 计算每个插件目录的内容签名（文件路径+大小+修改时间），包含本地开发目录。
func computePluginSigs() map[string]string {
	sigs := map[string]string{}
	ids := map[string]bool{}
	if entries, err := os.ReadDir(pluginsDir); err == nil {
		for _, e := range entries {
			if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				ids[e.Name()] = true
			}
		}
	}
	for id := range loadConfig().DevPlugins {
		if pluginIDValid(id) {
			ids[id] = true
		}
	}
	for id := range ids {
		dir := pluginDir(id)
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			continue
		}
		var sb strings.Builder
		_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(dir, p)
			fmt.Fprintf(&sb, "%s:%d:%d;", filepath.ToSlash(rel), info.ModTime().UnixNano(), info.Size())
			return nil
		})
		sigs[id] = sb.String()
	}
	return sigs
}

// pluginSigsChanged 比较当前签名与上次记录，返回变化的插件 id 集合。
func pluginSigsChanged() map[string]bool {
	pluginsWatchMu.Lock()
	defer pluginsWatchMu.Unlock()
	cur := computePluginSigs()
	changed := map[string]bool{}
	for k, v := range cur {
		if lastPluginSigs[k] != v {
			changed[k] = true
		}
	}
	for k := range lastPluginSigs {
		if _, ok := cur[k]; !ok {
			changed[k] = true
		}
	}
	lastPluginSigs = cur
	return changed
}

// reloadPlugins 强制重新扫描插件目录，返回发生变化的插件 id 集合。
func reloadPlugins() map[string]bool {
	changed := pluginSigsChanged()
	loadPlugins()
	return changed
}

// pluginDisabled 返回插件是否被用户禁用。
func pluginDisabled(id string) bool {
	pluginMu.RLock()
	defer pluginMu.RUnlock()
	return disabledPlugins[id]
}

// setPluginDisabled 持久化启用/禁用状态。
func setPluginDisabled(id string, disabled bool) error {
	_, err := updateConfig(func(c *AppConfig) {
		kept := make([]string, 0, len(c.DisabledPlugins)+1)
		for _, x := range c.DisabledPlugins {
			if x != id {
				kept = append(kept, x)
			}
		}
		if disabled {
			kept = append(kept, id)
		}
		c.DisabledPlugins = kept
	})
	return err
}

var (
	watchMu     sync.Mutex
	fsWatcher   *fsnotify.Watcher
	watchedDirs = map[string]bool{}
)

// watchTree 把目录及其一级子目录加入 fsnotify 监听（已加入的跳过；无 watcher 时无操作）。
func watchTree(dir string) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return
	}
	watchMu.Lock()
	defer watchMu.Unlock()
	if fsWatcher == nil {
		return
	}
	add := func(d string) {
		if d == "" || watchedDirs[d] {
			return
		}
		if err := fsWatcher.Add(d); err == nil {
			watchedDirs[d] = true
		}
	}
	add(dir)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			add(filepath.Join(dir, e.Name()))
		}
	}
}

// watchPlugins 监听插件目录变化：优先 fsnotify（事件驱动，~350ms 防抖），失败退回轮询。
func watchPlugins() {
	// 基线：记录启动时签名，避免自己触发一次热重载
	pluginSigsChanged()

	reloadIfChanged := func() {
		changed := pluginSigsChanged()
		if len(changed) == 0 {
			return
		}
		ids := make([]string, 0, len(changed))
		for id := range changed {
			ids = append(ids, id)
		}
		log.Printf("kite: plugins changed on disk, hot-reloading: %v", ids)
		loadPlugins()
		syncPluginWindows(changed)
	}

	w, err := fsnotify.NewWatcher()
	if err == nil {
		watchMu.Lock()
		fsWatcher = w
		watchedDirs = map[string]bool{}
		watchMu.Unlock()
		watchTree(pluginsDir)
		for _, dir := range loadConfig().DevPlugins {
			watchTree(strings.TrimSpace(dir))
		}
		go func() {
			defer w.Close()
			var timer *time.Timer
			for {
				select {
				case ev, ok := <-w.Events:
					if !ok {
						return
					}
					if ev.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Remove|fsnotify.Rename) == 0 {
						continue
					}
					if ev.Has(fsnotify.Create) {
						// 忽略以 "." 开头的临时 / 隐藏目录（.install-* / .rollback-* 等）：
						// 递归 watch 正在被安装流程 rename 的目录，在 Windows 上会占用句柄导致安装失败。
						base := filepath.Base(ev.Name)
						if !strings.HasPrefix(base, ".") {
							if info, err := os.Stat(ev.Name); err == nil && info.IsDir() {
								watchTree(ev.Name)
							}
						}
					}
					if timer == nil {
						timer = time.AfterFunc(350*time.Millisecond, func() {
							reloadIfChanged()
							watchTree(pluginsDir)
							for _, dir := range loadConfig().DevPlugins {
								watchTree(strings.TrimSpace(dir))
							}
						})
					} else {
						timer.Reset(350 * time.Millisecond)
					}
				case err, ok := <-w.Errors:
					if !ok {
						return
					}
					log.Printf("kite: watcher error: %v", err)
				}
			}
		}()
		return
	}

	log.Printf("kite: fsnotify unavailable (%v), falling back to polling", err)
	go func() {
		for {
			time.Sleep(1500 * time.Millisecond)
			reloadIfChanged()
		}
	}()
}

// syncPluginWindows 刷新受影响的插件窗口：插件没了就关闭，否则刷新页面。
func syncPluginWindows(changed map[string]bool) {
	pluginWinsMu.Lock()
	defer pluginWinsMu.Unlock()
	for id := range changed {
		w, ok := pluginWins[id]
		if !ok {
			continue
		}
		if w.IsDestroyed() {
			delete(pluginWins, id)
			continue
		}
		if findPlugin(id) == nil || pluginDisabled(id) {
			w.Close()
			delete(pluginWins, id)
			closePluginOrigin(id)
			cleanupPluginRuntime(id)
			destroyHiddenPluginWindows(id)
			closePluginDB(id)
			continue
		}
		// 热更新不强制刷新（避免打断用户输入），而是在插件页顶部显示「已更新，点击刷新」提示条。
		if p := w.Page(); p != nil {
			if _, err := p.Eval(pluginUpdateBannerJS()); err != nil {
				log.Printf("kite: plugin %s update banner failed (%v), fallback to reload", id, err)
				_, _ = p.Eval("location.reload()")
			}
		}
	}
}

// pluginUpdateBannerJS 返回注入插件页面的脚本：在页面顶部显示更新提示条与「刷新」按钮。
// 重复注入只会更新现有提示条；用户点击「刷新」后才真正 location.reload()。
func pluginUpdateBannerJS() string {
	return `(function () {
  var id = "__kite_update_banner";
  var old = document.getElementById(id);
  if (old) { old.style.display = "flex"; return; }
  var el = document.createElement("div");
  el.id = id;
  el.setAttribute("role", "status");
  el.style.cssText = "position:fixed;left:50%;top:12px;transform:translateX(-50%);z-index:2147483647;display:flex;align-items:center;gap:10px;padding:7px 8px 7px 14px;border-radius:999px;background:#171a21;color:#fff;font:12.5px/1.4 -apple-system,'Segoe UI','Microsoft YaHei',system-ui,sans-serif;box-shadow:0 10px 28px rgba(0,0,0,.3)";
  var text = document.createElement("span");
  text.textContent = "插件已更新，刷新页面后生效";
  var btn = document.createElement("button");
  btn.type = "button";
  btn.textContent = "立即刷新";
  btn.style.cssText = "border:0;border-radius:999px;padding:4px 12px;background:#5b5bf0;color:#fff;font:inherit;font-size:12px;font-weight:600;cursor:pointer";
  btn.addEventListener("click", function () { location.reload(); });
  el.appendChild(text);
  el.appendChild(btn);
  (document.body || document.documentElement).appendChild(el);
})()`
}

// pluginCommands 把插件声明的命令转成启动器命令。
func pluginCommands() []Command {
	pluginMu.RLock()
	defer pluginMu.RUnlock()
	out := make([]Command, 0, len(pluginList))
	for _, p := range pluginList {
		if disabledPlugins[p.ID] || pluginIncompatible(p) {
			continue
		}
		iconURL := pluginIconDataURL(p)
		for _, c := range p.Commands {
			out = append(out, Command{
				ID:       "plugin:" + p.ID + ":" + c.ID,
				Title:    c.Title,
				Subtitle: c.Subtitle,
				Keyword:  strings.ToLower(c.Keywords + " " + p.Name + " " + p.ID),
				Kind:     "plugin",
				Icon:     pluginIcon(p),
				IconURL:  iconURL,
			})
		}
	}
	return out
}

// pluginIcon 按插件声明的能力 scope 选择启动器里显示的图标名（不依赖插件 id）：
// 任何插件只要声明了 mysql / redis / docker / gitlab 权限就会得到对应图标，否则用通用 puzzle。
func pluginIcon(p PluginManifest) string {
	has := func(scope string) bool {
		for _, x := range p.Permissions {
			if x == scope || x == "*" {
				return true
			}
		}
		return false
	}
	switch {
	case has("mysql"):
		return "db"
	case has("redis"):
		return "zap"
	case has("docker"):
		return "docker"
	case has("gitlab"):
		return "globe"
	}
	return "puzzle"
}

// pluginIncompatible 判断插件声明的最低 Kite 版本是否高于当前版本。
func pluginIncompatible(p PluginManifest) bool {
	return strings.TrimSpace(p.MinAppVersion) != "" && versionNewer(p.MinAppVersion, appVersion)
}

type pluginIconCacheEntry struct {
	key string
	url string
}

var (
	pluginIconMu    sync.Mutex
	pluginIconCache = map[string]pluginIconCacheEntry{}
)

// pluginIconDataURL 读取插件目录里的自定义图标并转成 data URL（空串表示未配置或文件不可用）。
// 只接受 svg / png / jpg / jpeg / webp 且大小 ≤ 128KB；页面以 <img> 引用，SVG 内的脚本不会执行。
// 路径做严格清洗，不允许跳出插件目录。
func pluginIconDataURL(p PluginManifest) string {
	rel := strings.TrimSpace(strings.ReplaceAll(p.Icon, "\\", "/"))
	if rel == "" || p.ID == "" {
		return ""
	}
	clean := path.Clean(rel)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") || strings.Contains(clean, ":") {
		return ""
	}
	full := filepath.Join(pluginDir(p.ID), filepath.FromSlash(clean))
	mime := map[string]string{
		".svg":  "image/svg+xml",
		".png":  "image/png",
		".jpg":  "image/jpeg",
		".jpeg": "image/jpeg",
		".webp": "image/webp",
	}[strings.ToLower(filepath.Ext(full))]
	if mime == "" {
		return ""
	}
	info, err := os.Stat(full)
	if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > 128<<10 {
		return ""
	}
	key := fmt.Sprintf("%s|%s|%d|%d", p.ID, clean, info.ModTime().UnixNano(), info.Size())
	pluginIconMu.Lock()
	if e, ok := pluginIconCache[p.ID]; ok && e.key == key {
		pluginIconMu.Unlock()
		return e.url
	}
	pluginIconMu.Unlock()
	b, err := os.ReadFile(full)
	if err != nil {
		return ""
	}
	u := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b)
	pluginIconMu.Lock()
	pluginIconCache[p.ID] = pluginIconCacheEntry{key: key, url: u}
	pluginIconMu.Unlock()
	return u
}

func findPlugin(id string) *PluginManifest {
	pluginMu.RLock()
	defer pluginMu.RUnlock()
	for i := range pluginList {
		if pluginList[i].ID == id {
			m := pluginList[i]
			return &m
		}
	}
	return nil
}

func pluginSnapshot() []map[string]any {
	pluginMu.RLock()
	defer pluginMu.RUnlock()
	out := make([]map[string]any, 0, len(pluginList))
	for _, p := range pluginList {
		out = append(out, map[string]any{
			"id":            p.ID,
			"name":          p.Name,
			"version":       p.Version,
			"description":   p.Description,
			"author":        p.Author,
			"homepage":      p.Homepage,
			"minAppVersion": p.MinAppVersion,
			"incompatible":  pluginIncompatible(p),
			"icon":          pluginIconDataURL(p),
			"settings":      p.Settings,
			"permissions":   p.Permissions,
			"commands":      p.Commands,
			"disabled":      disabledPlugins[p.ID],
			"consent":       pluginConsentState(p),
			"source":        pluginSource(p.ID),
			"dev":           devLinkDir(p.ID) != "",
			"devDir":        devLinkDir(p.ID),
			"canRollback":   pluginCanRollback(p),
		})
	}
	return out
}

// pluginToken 返回某个插件专属的 API token（重载时保持不变）。
func pluginToken(id string) string {
	pluginMu.Lock()
	defer pluginMu.Unlock()
	t := pluginTokens[id]
	if t == "" {
		t = randomHex(16)
		pluginTokens[id] = t
	}
	return t
}

// pluginOwner 返回请求 token 的归属：宿主 token 返回空串，插件 token 返回插件 id。
// kiteTokenIdentity 把 token 解析为归属："" = 宿主 token，插件 id = 插件 token。
func kiteTokenIdentity(tok string) (string, bool) {
	if tok == "" {
		return "", false
	}
	if tok == apiToken {
		return "", true
	}
	pluginMu.RLock()
	defer pluginMu.RUnlock()
	for id, t := range pluginTokens {
		if t == tok {
			return id, true
		}
	}
	return "", false
}

func pluginOwner(r *http.Request) (string, error) {
	tok := r.Header.Get("X-Kite-Token")
	if tok == "" && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		// 浏览器 WebSocket API 不能自定义请求头：允许用 Sec-WebSocket-Protocol 子协议携带 token
		//（只在本请求是 WebSocket 升级时生效，其他接口仍只认 X-Kite-Token 请求头）。
		for _, hv := range r.Header.Values("Sec-WebSocket-Protocol") {
			for _, p := range strings.Split(hv, ",") {
				p = strings.TrimSpace(p)
				if p == "" {
					continue
				}
				if _, ok := kiteTokenIdentity(p); ok {
					tok = p
					break
				}
			}
			if tok != "" {
				break
			}
		}
	}
	owner, ok := kiteTokenIdentity(tok)
	if !ok {
		return "", errors.New("未授权的请求")
	}
	return owner, nil
}

// authorizeAPI 校验请求的 token 与权限：
//   - 宿主 token → 全部权限（仅管理页面持有）
//   - 插件 token → /api/kv/* 隐式可用（数据按插件隔离）；其余只能访问 manifest.permissions 声明的 /api/<scope>/*
func authorizeAPI(r *http.Request) error {
	owner, err := pluginOwner(r)
	if err != nil {
		return err
	}
	if owner == "" {
		return nil
	}

	scope := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/"), "/")[0]
	// 插件系统、市场与启动器外观（窗口不透明度/壁纸）只允许宿主页面访问
	if scope == "plugins" || scope == "market" || scope == "appearance" || scope == "update" {
		return fmt.Errorf("插件 %s 没有权限访问 /api/%s", owner, scope)
	}
	pluginMu.RLock()
	defer pluginMu.RUnlock()
	var pl *PluginManifest
	for i := range pluginList {
		if pluginList[i].ID == owner {
			pl = &pluginList[i]
			break
		}
	}
	if pl == nil {
		return errors.New("未授权的请求")
	}
	// 权限授权闸门：用户未允许（或曾拒绝）的插件不授予任何 API 访问
	switch pluginConsentState(*pl) {
	case "denied":
		return fmt.Errorf("插件 %s 的权限已被拒绝，请在插件管理中重新授权", owner)
	case "pending":
		return fmt.Errorf("插件 %s 尚未获得权限授权", owner)
	}
	// 统一流通道 /api/stream：只允许声明了流式能力 scope 的插件建立；具体 kind 在 open 时再次鉴权。
	if scope == "stream" && owner != "" {
		for _, perm := range pl.Permissions {
			if perm == "*" || perm == "websocket" || perm == "ssh" || perm == "socket" || perm == "agent" || perm == "filesystem" {
				return nil
			}
		}
		return fmt.Errorf("插件 %s 未声明可用的流式能力权限", owner)
	}
	// 每插件独立的 KV 存储与自己的设置读取，默认授予
	if scope == "kv" || scope == "plugin" {
		return nil
	}
	// 大模型：配置管理（profiles / default / test）只允许宿主设置页；
	// 插件只能用 models 列表与 chat 调用，且仍需声明 llm 权限（由下面的权限循环校验）。
	if scope == "llm" && owner != "" {
		modelsOK := r.URL.Path == "/api/llm/models" && r.Method == http.MethodGet
		chatOK := r.URL.Path == "/api/llm/chat" && r.Method == http.MethodPost
		if !modelsOK && !chatOK {
			return fmt.Errorf("插件 %s 只能调用 /api/llm/models 与 /api/llm/chat；大模型配置仅限 Kite 设置页", owner)
		}
	}
	permScope := scope
	if permScope == "fs" {
		permScope = "filesystem"
	}
	for _, perm := range pl.Permissions {
		if perm == permScope || perm == "*" {
			return nil
		}
	}
	return fmt.Errorf("插件 %s 未声明 %s 权限", owner, permScope)
}

// startPluginServer 启动仅监听本机的 HTTP 服务：
// 静态资源直接读用户插件目录（热更新即时生效），/api/* 走 token + 权限校验。
func startPluginServer() {
	apiToken = randomHex(16)

	mux := http.NewServeMux()
	// 避免浏览器自动请求 favicon 产生 404 噪音
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("/plugins/", handlePluginStatic)
	if sub, err := fs.Sub(managerDist, "manager"); err == nil {
		mux.Handle("/manager/", http.StripPrefix("/manager/", http.FileServerFS(sub)))
	}
	if sub, err := fs.Sub(consentDist, "consent"); err == nil {
		mux.Handle("/consent/", http.StripPrefix("/consent/", http.FileServerFS(sub)))
	}
	if sub, err := fs.Sub(settingsDist, "settings"); err == nil {
		mux.Handle("/settings/", http.StripPrefix("/settings/", http.FileServerFS(sub)))
	}
	registerMySQLRoutes(mux)
	registerRedisRoutes(mux)
	registerDockerRoutes(mux)
	registerLLMRoutes(mux)
	registerPluginManageRoutes(mux)
	registerMarketRoutes(mux)
	registerKVRoutes(mux)
	registerConsentRoutes(mux)
	registerSettingsRoutes(mux)
	registerFileSettingsRoutes(mux)
	registerScheduleAdminRoutes(mux)
	registerAppearanceRoutes(mux)
	registerUpdaterRoutes(mux)
	registerPluginSettingsRoutes(mux)
	registerGenericRoutes(mux)
	registerDevLinkRoutes(mux)
	registerStorageRoutes(mux)
	registerScheduleRoutes(mux)
	registerAuthRoutes(mux)
	registerGitLabRoutes(mux)
	registerCommandRoutes(mux)
	registerRuntimeRoutes(mux)

	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 出错兜底：任何 handler panic 都转成 500，记录堆栈但不带出敏感数据、不拖垮主进程。
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("kite: panic in %s %s: %v\n%s", r.Method, r.URL.Path, rec, debug.Stack())
				writeErr(w, http.StatusInternalServerError, errors.New("服务内部错误，请查看日志"))
			}
		}()
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		isPluginAsset := strings.HasPrefix(r.URL.Path, "/plugins/")
		isHostPage := strings.HasPrefix(r.URL.Path, "/manager/") || strings.HasPrefix(r.URL.Path, "/consent/") || strings.HasPrefix(r.URL.Path, "/settings/")
		if isPluginAsset || isHostPage {
			// 页面只允许加载本地脚本/样式/图片，并只与宿主 API 通信；禁止外链与内联脚本。
			w.Header().Set("Content-Security-Policy", pageCSP)
			w.Header().Set("Cache-Control", "no-cache")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if err := authorizeAPI(r); err != nil {
				writeErr(w, http.StatusForbidden, err)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})

	pluginServerHandler = h
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Printf("kite: plugin server listen: %v", err)
		return
	}
	apiBase = "http://" + ln.Addr().String()
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("kite: plugin server: %v", err)
		}
	}()
	log.Printf("kite: plugin server on %s", apiBase)
}

// ---------- 每插件独立来源（存储隔离） ----------
//
// 浏览器按「协议 + 主机 + 端口」划分源：所有插件如果共享同一个宿主端口，
// 它们的 localStorage / sessionStorage / IndexedDB 就是同一份，可以互相读取。
// 这里为每个插件在 127.0.0.1 上分配独立端口并复用同一个 handler，
// 让每个插件页面拥有独立来源，本地存储互不可见；接口鉴权仍由 token + 权限闸门保证。
// 宿主页面（管理 / 授权 / 设置）继续使用 apiBase。

type pluginOriginServer struct {
	base string
	ln   net.Listener
	srv  *http.Server
}

var (
	pluginServerHandler http.Handler // 插件服务的主 handler（startPluginServer 里赋值）
	pluginOriginMu      sync.Mutex
	pluginOrigins       = map[string]*pluginOriginServer{}
)

// pluginOriginBase 返回某个插件的独立来源地址（首次调用时分配端口并开始监听）。
// 插件服务未启动时返回空串；分配失败时回退到 apiBase，保证插件仍能打开。
func pluginOriginBase(id string) string {
	if apiBase == "" || pluginServerHandler == nil || !pluginIDValid(id) {
		return ""
	}
	pluginOriginMu.Lock()
	if o, ok := pluginOrigins[id]; ok {
		pluginOriginMu.Unlock()
		return o.base
	}
	pluginOriginMu.Unlock()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Printf("kite: plugin %s origin listen failed: %v (fallback to shared origin)", id, err)
		return apiBase
	}
	srv := &http.Server{Handler: pluginServerHandler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	o := &pluginOriginServer{base: "http://" + ln.Addr().String(), ln: ln, srv: srv}
	pluginOriginMu.Lock()
	if existing, ok := pluginOrigins[id]; ok {
		pluginOriginMu.Unlock()
		_ = ln.Close()
		return existing.base
	}
	pluginOrigins[id] = o
	pluginOriginMu.Unlock()
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("kite: plugin %s origin server: %v", id, err)
		}
	}()
	log.Printf("kite: plugin %s isolated origin %s", id, o.base)
	return o.base
}

// closePluginOrigin 关闭并移除某个插件的独立来源（卸载 / 禁用 / 删除时调用）。
func closePluginOrigin(id string) {
	pluginOriginMu.Lock()
	o, ok := pluginOrigins[id]
	if ok {
		delete(pluginOrigins, id)
	}
	pluginOriginMu.Unlock()
	if ok && o != nil {
		_ = o.srv.Close()
	}
}

// handlePluginStatic 从插件所在目录（插件目录或本地开发目录）读取静态文件。
// 只允许 /plugins/<id>/<相对路径>；拒绝目录浏览、.. 路径穿越、盘符 / 协议与指向目录的请求。
func handlePluginStatic(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/plugins/")
	slash := strings.IndexByte(rest, '/')
	if slash <= 0 {
		http.NotFound(w, r)
		return
	}
	id, sub := rest[:slash], rest[slash+1:]
	if !pluginIDValid(id) || sub == "" || strings.HasSuffix(sub, "/") || strings.Contains(sub, "\\") {
		http.NotFound(w, r)
		return
	}
	clean := path.Clean(sub)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") || strings.Contains(clean, ":") {
		http.NotFound(w, r)
		return
	}
	base := filepath.Clean(pluginDir(id))
	full := filepath.Join(base, filepath.FromSlash(clean))
	if rel, err := filepath.Rel(base, filepath.Clean(full)); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		http.NotFound(w, r)
		return
	}
	info, err := os.Stat(full)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	// 注意不能用 http.ServeFile：它会把以 index.html 结尾的请求 301 到目录路径，
	// 而插件页地址固定是 /plugins/<id>/index.html。这里直接 ServeContent。
	f, err := os.Open(full)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

// pageCSP 是插件页面与管理/授权/设置页面的内容安全策略：
// 只允许同源脚本、样式（含内联 style 属性）与同源 API 请求，阻断外链加载与内联脚本注入。
const pageCSP = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// pluginFallbackHTML 生成插件页面加载失败或渲染进程崩溃时的兜底页。
func pluginFallbackHTML(title, detail, targetURL string) string {
	jsURL, _ := json.Marshal(targetURL)
	return `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><title>` + html.EscapeString(title) + `</title>
<style>
:root{color-scheme:light dark}
body{margin:0;height:100vh;display:flex;align-items:center;justify-content:center;background:#f4f5f9;color:#171a21;font:14px/1.6 -apple-system,"Segoe UI","Microsoft YaHei",system-ui,sans-serif}
@media (prefers-color-scheme:dark){body{background:#101217;color:#e8eaf1}.card{background:#181b22!important;border-color:#262a35!important}}
.card{max-width:420px;margin:24px;padding:24px;border:1px solid #e5e7ef;border-radius:14px;background:#fff;box-shadow:0 8px 24px rgba(16,24,40,.08);text-align:center}
h1{margin:0 0 6px;font-size:16px}p{margin:0 0 14px;color:#6b7280;font-size:12.5px;word-break:break-word}
button{height:34px;padding:0 16px;border:0;border-radius:9px;background:linear-gradient(135deg,#5b5bf0,#8b5cf6);color:#fff;font:inherit;font-size:13px;font-weight:500;cursor:pointer}
button:hover{filter:brightness(1.06)}
code{font-family:ui-monospace,Consolas,monospace;font-size:11px;color:#9aa1ad}
</style></head><body><div class="card"><h1>` + html.EscapeString(title) + `</h1><p>` + html.EscapeString(detail) + `</p>
<button onclick='location.replace(` + string(jsURL) + `)'>重新加载</button><p style="margin:12px 0 0"><code>Kite · 插件页面</code></p></div></body></html>`
}

// openPluginWindow 打开（或聚焦）一个插件窗口。
func openPluginWindow(id string) *PluginManifest {
	p := findPlugin(id)
	if p == nil {
		log.Printf("kite: unknown plugin %q", id)
		return nil
	}
	if pluginDisabled(id) {
		log.Printf("kite: plugin %q is disabled", id)
		return nil
	}
	if pluginIncompatible(*p) {
		log.Printf("kite: plugin %q needs Kite >= %s (current %s)", id, p.MinAppVersion, appVersion)
		return nil
	}
	if apiBase == "" {
		log.Printf("kite: plugin server is not running")
		return nil
	}
	if headlessMode {
		return p // 无界面模式：仅验证授权与接口，不创建窗口
	}

	pluginWinsMu.Lock()
	w := pluginWins[id]
	pluginWinsMu.Unlock()
	if w != nil && !w.IsDestroyed() {
		w.Show()
		w.Focus()
		return p
	}

	origin := pluginOriginBase(id)
	if origin == "" {
		origin = apiBase
	}
	u := fmt.Sprintf("%s/plugins/%s/index.html#token=%s&v=%d", origin, id, pluginToken(id), time.Now().UnixMilli())
	w = mygo.NewWindow(mygo.WindowOptions{
		Title:           p.Name,
		Width:           1200,
		Height:          780,
		MinWidth:        900,
		MinHeight:       580,
		URL:             u,
		BackgroundColor: "light-dark(#f5f6f8, #14171c)",
		Page: mygo.PageOptions{
			Untrusted:            true,
			BackgroundThrottling: mygo.ThrottlingOff,
			PreloadScript:        hostBridgeScript(id),
		},
	})
	applyWindowIcon(w)
	if pg := w.Page(); pg != nil {
		// Untrusted 页面默认取消下载；注册监听后保留既有下载体验（仍保存到系统下载目录）
		pg.OnWillDownload(func(e *mygo.DownloadEvent) {})
		// 渲染进程崩溃 / 页面加载失败时显示兜底页，可一键重新加载；不影响宿主与其他插件窗口。
		pg.OnRenderProcessGone(func(reason string) {
			log.Printf("kite: plugin %s renderer gone: %s", id, reason)
			if w.IsDestroyed() {
				return
			}
			pg.LoadHTML(pluginFallbackHTML(p.Name+" 的页面崩溃了", "渲染进程已退出（"+reason+"），这通常不影响你的数据。", u), u)
		})
		pg.OnDidFailLoad(func(err *mygo.LoadError) {
			log.Printf("kite: plugin %s load failed: %+v", id, err)
			if w.IsDestroyed() {
				return
			}
			pg.LoadHTML(pluginFallbackHTML(p.Name+" 加载失败", "页面无法加载："+fmt.Sprint(err), u), u)
		})
	}
	pluginWinsMu.Lock()
	pluginWins[id] = w
	pluginWinsMu.Unlock()
	w.OnClosed(func() {
		pluginWinsMu.Lock()
		delete(pluginWins, id)
		pluginWinsMu.Unlock()
	})
	return p
}

// openManagerWindow 打开宿主自带的插件管理页面。
func openManagerWindow() *mygo.Window {
	if managerWindow != nil && !managerWindow.IsDestroyed() {
		managerWindow.Show()
		managerWindow.Focus()
		return managerWindow
	}
	if apiBase == "" || headlessMode {
		return nil
	}
	u := fmt.Sprintf("%s/manager/index.html#token=%s&v=%d", apiBase, apiToken, time.Now().UnixMilli())
	managerWindow = mygo.NewWindow(mygo.WindowOptions{
		Title:           "插件管理 · Kite",
		Width:           900,
		Height:          720,
		MinWidth:        720,
		MinHeight:       480,
		URL:             u,
		BackgroundColor: "light-dark(#f5f6f8, #14171c)",
	})
	applyWindowIcon(managerWindow)
	return managerWindow
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func decodeBody(r *http.Request, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(v)
}

func methodOnly(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method != method {
		writeErr(w, http.StatusMethodNotAllowed, fmt.Errorf("不支持的请求方法 %s", r.Method))
		return false
	}
	return true
}

func defaultStr(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return strings.TrimSpace(s)
}

func defaultInt(n, fallback int) int {
	if n <= 0 {
		return fallback
	}
	return n
}

func truncateStr(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func newID() string {
	return randomHex(5)
}
