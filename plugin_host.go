package main

import (
	"crypto/rand"
	"embed"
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

// PluginManifest 是 plugin.json 的内容。
type PluginManifest struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Version     string          `json:"version"`
	Description string          `json:"description"`
	Author      string          `json:"author"`
	Permissions []string        `json:"permissions"`
	Commands    []PluginCommand `json:"commands"`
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
func configDir() string {
	if configDirOverride != "" {
		return configDirOverride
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
	return fs.WalkDir(bundledPlugins, src, func(p string, d fs.DirEntry, err error) error {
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

// loadPlugins 从用户插件目录读取所有插件清单。
func loadPlugins() {
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		log.Printf("kite: read plugins dir: %v", err)
		return
	}
	var list []PluginManifest
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(pluginsDir, e.Name(), "plugin.json"))
		if err != nil {
			continue
		}
		var m PluginManifest
		if err := json.Unmarshal(raw, &m); err != nil {
			log.Printf("kite: plugin %s: bad plugin.json: %v", e.Name(), err)
			continue
		}
		if m.ID == "" {
			m.ID = e.Name()
		}
		list = append(list, m)
	}

	cfg := loadConfig()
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
}

// computePluginSigs 计算每个插件目录的内容签名（文件路径+大小+修改时间）。
func computePluginSigs() map[string]string {
	sigs := map[string]string{}
	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		return sigs
	}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := filepath.Join(pluginsDir, e.Name())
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
		sigs[e.Name()] = sb.String()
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
		watchDir := func(p string) {
			_ = w.Add(p)
			entries, _ := os.ReadDir(p)
			for _, e := range entries {
				if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
					_ = w.Add(filepath.Join(p, e.Name()))
				}
			}
		}
		watchDir(pluginsDir)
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
						if info, err := os.Stat(ev.Name); err == nil && info.IsDir() {
							_ = w.Add(ev.Name)
						}
					}
					if timer == nil {
						timer = time.AfterFunc(350*time.Millisecond, func() {
							reloadIfChanged()
							watchDir(pluginsDir)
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
			continue
		}
		if p := w.Page(); p != nil {
			_, _ = p.Eval("location.reload()")
		}
	}
}

// pluginCommands 把插件声明的命令转成启动器命令。
func pluginCommands() []Command {
	pluginMu.RLock()
	defer pluginMu.RUnlock()
	out := make([]Command, 0, len(pluginList))
	for _, p := range pluginList {
		if disabledPlugins[p.ID] {
			continue
		}
		for _, c := range p.Commands {
			out = append(out, Command{
				ID:       "plugin:" + p.ID + ":" + c.ID,
				Title:    c.Title,
				Subtitle: c.Subtitle,
				Keyword:  strings.ToLower(c.Keywords + " " + p.Name + " " + p.ID),
				Kind:     "plugin",
				Icon:     pluginIcon(p.ID),
			})
		}
	}
	return out
}

func pluginIcon(id string) string {
	switch id {
	case "mysql":
		return "db"
	case "redis":
		return "zap"
	case "docker":
		return "docker"
	}
	return "puzzle"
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
			"id":          p.ID,
			"name":        p.Name,
			"version":     p.Version,
			"description": p.Description,
			"author":      p.Author,
			"permissions": p.Permissions,
			"commands":    p.Commands,
			"disabled":    disabledPlugins[p.ID],
			"consent":     pluginConsentState(p),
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
func pluginOwner(r *http.Request) (string, error) {
	tok := r.Header.Get("X-Kite-Token")
	if tok == "" {
		return "", errors.New("未授权的请求")
	}
	if tok == apiToken {
		return "", nil
	}
	pluginMu.RLock()
	defer pluginMu.RUnlock()
	for id, t := range pluginTokens {
		if t == tok {
			return id, nil
		}
	}
	return "", errors.New("未授权的请求")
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
	// 插件系统与市场相关的接口只允许宿主页面访问
	if scope == "plugins" || scope == "market" {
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
	// 每插件独立的 KV 存储，默认授予
	if scope == "kv" {
		return nil
	}
	for _, perm := range pl.Permissions {
		if perm == scope || perm == "*" {
			return nil
		}
	}
	return fmt.Errorf("插件 %s 未声明 %s 权限", owner, scope)
}

// startPluginServer 启动仅监听本机的 HTTP 服务：
// 静态资源直接读用户插件目录（热更新即时生效），/api/* 走 token + 权限校验。
func startPluginServer() {
	apiToken = randomHex(16)

	mux := http.NewServeMux()
	// 避免浏览器自动请求 favicon 产生 404 噪音
	mux.HandleFunc("/favicon.ico", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.Handle("/plugins/", http.StripPrefix("/plugins/", http.FileServerFS(os.DirFS(pluginsDir))))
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

	u := fmt.Sprintf("%s/plugins/%s/index.html#token=%s&v=%d", apiBase, id, pluginToken(id), time.Now().UnixMilli())
	w = mygo.NewWindow(mygo.WindowOptions{
		Title:           p.Name,
		Width:           1200,
		Height:          780,
		MinWidth:        900,
		MinHeight:       580,
		URL:             u,
		BackgroundColor: "light-dark(#f5f6f8, #14171c)",
	})
	applyWindowIcon(w)
	if pg := w.Page(); pg != nil {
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
