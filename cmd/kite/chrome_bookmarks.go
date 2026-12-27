package main

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

// Chrome 书签搜索：读取本机 Chrome 各用户配置的 Bookmarks 文件，按标题 / URL 搜索并打开。
// 支持环境变量 KITE_CHROME_USER_DATA 或测试变量覆盖用户数据目录；文件变更会在查询时按间隔刷新。

const (
	chromeBookmarkRefreshInterval = 3 * time.Second
	chromeBookmarkSearchLimit     = 10
	maxChromeBookmarkFileSize     = 32 << 20
	maxChromeBookmarksTotal       = 5000
)

type chromeBookmark struct {
	ID          string
	Title       string
	URL         string
	Profile     string
	Folder      string
	Host        string
	titleLower  string
	urlLower    string
	folderLower string
}

var (
	chromeUserDataOverride string // 仅测试使用
	openBookmarkFunc       = func(u string) error { return mygo.Shell.OpenExternal(u) }

	chromeBookmarksMu       sync.Mutex
	chromeBookmarksLoaded   bool
	chromeBookmarksLastScan time.Time
	chromeBookmarks         []chromeBookmark
	chromeBookmarksByID     = map[string]chromeBookmark{}
)

func chromeBookmarkSourceDirs() []string {
	if override := strings.TrimSpace(chromeUserDataOverride); override != "" {
		return []string{override}
	}
	if env := strings.TrimSpace(os.Getenv("KITE_CHROME_USER_DATA")); env != "" {
		return []string{env}
	}
	switch runtime.GOOS {
	case "windows":
		var dirs []string
		if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
			dirs = append(dirs, filepath.Join(local, "Google", "Chrome", "User Data"))
		}
		if home, err := os.UserHomeDir(); err == nil {
			alt := filepath.Join(home, "AppData", "Local", "Google", "Chrome", "User Data")
			if len(dirs) == 0 || !strings.EqualFold(dirs[0], alt) {
				dirs = append(dirs, alt)
			}
		}
		return dirs
	case "darwin":
		if home, err := os.UserHomeDir(); err == nil {
			return []string{filepath.Join(home, "Library", "Application Support", "Google", "Chrome", "User Data")}
		}
	default:
		if home, err := os.UserHomeDir(); err == nil {
			return []string{filepath.Join(home, ".config", "google-chrome")}
		}
	}
	return nil
}

func discoverChromeBookmarkFiles() []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if p == "" || seen[p] {
			return
		}
		st, err := os.Stat(p)
		if err != nil || st.IsDir() {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	for _, dir := range chromeBookmarkSourceDirs() {
		add(filepath.Join(dir, "Bookmarks"))
		add(filepath.Join(dir, "Default", "Bookmarks"))
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, de := range entries {
			if !de.IsDir() {
				continue
			}
			name := de.Name()
			if name == "Default" || strings.HasPrefix(name, "Profile ") {
				add(filepath.Join(dir, name, "Bookmarks"))
			}
		}
	}
	sort.Strings(out)
	return out
}

type chromeBookmarkNode struct {
	Type     string               `json:"type"`
	Name     string               `json:"name"`
	URL      string               `json:"url"`
	Children []chromeBookmarkNode `json:"children"`
}

type chromeBookmarkFile struct {
	Roots map[string]chromeBookmarkNode `json:"roots"`
}

func isWebBookmarkURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return u.Host != ""
}

func chromeBookmarkHost(raw string) string {
	if u, err := url.Parse(strings.TrimSpace(raw)); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return strings.TrimSpace(raw)
}

func newChromeBookmark(title, rawURL, profile, folder string) chromeBookmark {
	rawURL = strings.TrimSpace(rawURL)
	title = strings.TrimSpace(title)
	if title == "" {
		title = rawURL
	}
	return chromeBookmark{
		ID:          chromeBookmarkID(rawURL),
		Title:       title,
		URL:         rawURL,
		Profile:     profile,
		Folder:      folder,
		Host:        chromeBookmarkHost(rawURL),
		titleLower:  strings.ToLower(title),
		urlLower:    strings.ToLower(rawURL),
		folderLower: strings.ToLower(strings.TrimSpace(folder)),
	}
}

func chromeBookmarkID(rawURL string) string {
	return "bookmark:" + base64.RawURLEncoding.EncodeToString([]byte(rawURL))
}

func decodeChromeBookmarkID(id string) (string, bool) {
	if !strings.HasPrefix(id, "bookmark:") {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(id, "bookmark:"))
	if err != nil || len(raw) == 0 {
		return "", false
	}
	return string(raw), true
}

// parseChromeBookmarkFile 解析单个 Chrome Bookmarks 文件，递归读取所有文件夹中的 http/https 书签。
func parseChromeBookmarkFile(path, profile string) []chromeBookmark {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() || st.Size() <= 0 || st.Size() > maxChromeBookmarkFileSize {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var f chromeBookmarkFile
	if json.Unmarshal(raw, &f) != nil || len(f.Roots) == 0 {
		return nil
	}
	out := make([]chromeBookmark, 0, 64)
	seenURL := map[string]bool{}
	var walk func(node chromeBookmarkNode, folder string, depth int)
	walk = func(node chromeBookmarkNode, folder string, depth int) {
		if depth > 64 || len(out) >= maxChromeBookmarksTotal {
			return
		}
		switch node.Type {
		case "url":
			u := strings.TrimSpace(node.URL)
			if !isWebBookmarkURL(u) || seenURL[u] {
				return
			}
			seenURL[u] = true
			out = append(out, newChromeBookmark(node.Name, u, profile, folder))
		case "folder":
			next := strings.TrimSpace(node.Name)
			if folder != "" && next != "" {
				next = folder + " / " + next
			} else if next == "" {
				next = folder
			}
			for _, child := range node.Children {
				walk(child, next, depth+1)
			}
		default:
			if len(node.Children) > 0 {
				next := folder
				if n := strings.TrimSpace(node.Name); n != "" {
					if folder != "" {
						next = folder + " / " + n
					} else {
						next = n
					}
				}
				for _, child := range node.Children {
					walk(child, next, depth+1)
				}
			}
		}
	}
	for _, key := range []string{"bookmark_bar", "other", "synced"} {
		if n, ok := f.Roots[key]; ok {
			walk(n, "", 0)
		}
	}
	var rest []string
	for k := range f.Roots {
		if k != "bookmark_bar" && k != "other" && k != "synced" {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		walk(f.Roots[k], "", 0)
	}
	return out
}

// loadChromeBookmarks 加载 / 刷新全部 Chrome 书签；非强制时按间隔节流。
func loadChromeBookmarks(force bool) {
	chromeBookmarksMu.Lock()
	defer chromeBookmarksMu.Unlock()
	now := time.Now()
	if !force && chromeBookmarksLoaded && now.Sub(chromeBookmarksLastScan) < chromeBookmarkRefreshInterval {
		return
	}
	chromeBookmarksLastScan = now
	chromeBookmarksLoaded = true
	files := discoverChromeBookmarkFiles()
	seenURL := map[string]bool{}
	all := make([]chromeBookmark, 0, 128)
	byID := map[string]chromeBookmark{}
	for _, path := range files {
		profile := filepath.Base(filepath.Dir(path))
		if strings.EqualFold(profile, "user data") || strings.EqualFold(profile, "chrome") {
			profile = "Default"
		}
		for _, b := range parseChromeBookmarkFile(path, profile) {
			if seenURL[b.URL] || len(all) >= maxChromeBookmarksTotal {
				continue
			}
			seenURL[b.URL] = true
			all = append(all, b)
			byID[b.ID] = b
		}
	}
	chromeBookmarks = all
	chromeBookmarksByID = byID
}

func resetChromeBookmarksForTest() {
	chromeBookmarksMu.Lock()
	chromeBookmarksLoaded = false
	chromeBookmarksLastScan = time.Time{}
	chromeBookmarks = nil
	chromeBookmarksByID = map[string]chromeBookmark{}
	chromeBookmarksMu.Unlock()
}

func chromeBookmarkCommand(b chromeBookmark) Command {
	return Command{
		ID:       b.ID,
		Title:    b.Title,
		Subtitle: "Chrome 书签 · " + b.Host,
		Keyword:  "bookmark 书签 chrome " + b.titleLower,
		Kind:     "bookmark",
		Icon:     "bookmark",
	}
}

// searchChromeBookmarks 按空格分词匹配标题 / URL（每个词都要命中）；标题前缀优先、标题次之、URL 最后。
func searchChromeBookmarks(query string, limit int) []Command {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	tokens := strings.Fields(q)
	if len(tokens) == 0 {
		return nil
	}
	loadChromeBookmarks(false)
	chromeBookmarksMu.Lock()
	snapshot := make([]chromeBookmark, len(chromeBookmarks))
	copy(snapshot, chromeBookmarks)
	chromeBookmarksMu.Unlock()
	if len(snapshot) == 0 {
		return nil
	}
	if limit <= 0 || limit > 20 {
		limit = chromeBookmarkSearchLimit
	}
	type hit struct {
		b     chromeBookmark
		score int
	}
	hits := make([]hit, 0, 16)
	for _, b := range snapshot {
		score := 0
		ok := true
		for _, tok := range tokens {
			switch {
			case strings.HasPrefix(b.titleLower, tok):
				// 标题前缀：最佳
			case strings.Contains(b.titleLower, tok):
				score += 1
			case strings.Contains(b.urlLower, tok):
				score += 2
			case b.folderLower != "" && strings.Contains(b.folderLower, tok):
				score += 2
			default:
				ok = false
			}
			if !ok {
				break
			}
		}
		if ok {
			hits = append(hits, hit{b: b, score: score})
		}
	}
	if len(hits) == 0 {
		return nil
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score < hits[j].score
		}
		li, lj := len(hits[i].b.Title), len(hits[j].b.Title)
		if li != lj {
			return li < lj
		}
		return hits[i].b.Title < hits[j].b.Title
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]Command, 0, len(hits))
	for _, h := range hits {
		out = append(out, chromeBookmarkCommand(h.b))
	}
	return out
}

func findChromeBookmarkByID(id string) (chromeBookmark, bool) {
	raw, ok := decodeChromeBookmarkID(id)
	if !ok || !isWebBookmarkURL(raw) {
		return chromeBookmark{}, false
	}
	loadChromeBookmarks(false)
	chromeBookmarksMu.Lock()
	b, found := chromeBookmarksByID[id]
	chromeBookmarksMu.Unlock()
	if found {
		return b, true
	}
	// 书签已被删除时仍允许按原 URL 打开（用于固定项 / 历史记录）。
	return newChromeBookmark("", raw, "", ""), true
}

// openChromeBookmark 打开一条书签命令（runCommand 的 bookmark: 分支）。
func openChromeBookmark(id string) string {
	raw, ok := decodeChromeBookmarkID(id)
	if !ok || !isWebBookmarkURL(raw) {
		return "无效的书签链接"
	}
	title := chromeBookmarkHost(raw)
	if b, found := findChromeBookmarkByID(id); found && strings.TrimSpace(b.Title) != "" {
		title = b.Title
	}
	if launcherWindow != nil {
		launcherWindow.Hide()
	}
	if err := openBookmarkFunc(raw); err != nil {
		return "打开书签失败: " + err.Error()
	}
	recordAppUse(id)
	return "已打开书签：" + title
}
