package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"
)

// ---------- FileIndex：Everything HTTP → es.exe → 宿主最小索引 ----------
//
// design.md §3.10：file:/dir: 内置命令通过 FileIndex 搜索文件。Windows 优先
// 接入 Everything HTTP API（端口由配置 / 环境变量指定，未指定时探测常见端口）；
// 不可达时降级到 Everything CLI（es.exe）；仍不可用时降级到宿主自建最小索引
// （遍历用户配置的根目录 + fsnotify 增量失效）。

type FileKind int

const (
	FileKindAny FileKind = iota
	FileKindFile
	FileKindDir
)

type FileResult struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	IsDir   bool      `json:"isDir"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
}

type FileIndex interface {
	Search(ctx context.Context, query string, kind FileKind, limit int) ([]FileResult, error)
}

type fileSearchService struct{}

func searchFiles(ctx context.Context, query string, kind FileKind, limit int) ([]FileResult, error) {
	results, _, err := searchFilesWithSource(ctx, query, kind, limit)
	return results, err
}

// searchFilesWithSource 与 searchFiles 相同，另返回命中的通道来源：
// everything（外部 HTTP）/ bundled（内置 Everything）/ es / minimal（宿主最小索引）。
//
// 顺序：外部 Everything HTTP → 内置 Everything HTTP → es.exe → 最小索引。
// 内置 Everything 已索引全部本地固定磁盘且走本机回环 HTTP（通常 10ms 量级），
// 因此优先于 es.exe；es.exe 每次都要启动控制台进程并等待系统默认 Everything 实例响应，
// 默认实例未运行或忙时单次可达 2 秒以上，只在内部 HTTP 不可用时才回退到它。
func searchFilesWithSource(ctx context.Context, query string, kind FileKind, limit int) ([]FileResult, string, error) {
	s := &fileSearchService{}
	// 1. 外部 Everything HTTP（用户配置 / 常见端口）
	if results, available, err := s.searchEverything(ctx, query, kind, limit); available {
		return results, "everything", nil
	} else if ctx.Err() != nil {
		return nil, "", ctx.Err()
	} else if err != nil {
		_ = err
	}
	// 2. 内置 Everything（本机回环 HTTP，覆盖全部本地固定磁盘；不可用或尚未就绪时继续回退）
	if results, available, err := s.searchBundledEverything(ctx, query, kind, limit); available {
		return results, "bundled", nil
	} else if ctx.Err() != nil {
		return nil, "", ctx.Err()
	} else if err != nil {
		_ = err
	}
	// 3. es.exe：内置 Everything 不可用时回退；默认实例可能未运行 / 响应慢，加短超时兜底。
	if results, available, _ := searchEsWithTimeout(ctx, query, kind, limit, 1200*time.Millisecond); available && len(results) > 0 {
		return results, "es", nil
	}
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	}
	// 4. 宿主最小索引
	results, err := s.searchMinimal(ctx, query, kind, limit)
	if err != nil {
		return nil, "", err
	}
	return results, "minimal", nil
}

// searchEsWithTimeout 给 es.exe 回退设置单次超时，避免默认 Everything 无响应时拖慢搜索。
func searchEsWithTimeout(ctx context.Context, query string, kind FileKind, limit int, timeout time.Duration) ([]FileResult, bool, error) {
	esCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	s := &fileSearchService{}
	return s.searchEs(esCtx, query, kind, limit)
}

func (s *fileSearchService) everythingEndpointList() []string {
	host := "127.0.0.1"
	if cfg := loadConfig(); strings.TrimSpace(cfg.EverythingHost) != "" {
		host = strings.TrimSpace(cfg.EverythingHost)
	}
	if cfg := loadConfig(); cfg.EverythingPort > 0 {
		return []string{fmt.Sprintf("%s:%d", host, cfg.EverythingPort)}
	}
	if v := strings.TrimSpace(os.Getenv("KITE_EVERYTHING_PORT")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 65535 {
			return []string{fmt.Sprintf("%s:%d", host, n)}
		}
	}
	// 未配置端口：探测常见端口（端口不硬编码在请求里，仅作为首次探测候选）
	out := make([]string, 0, 2)
	for _, p := range []int{80, 8080} {
		out = append(out, fmt.Sprintf("%s:%d", host, p))
	}
	return out
}

func (s *fileSearchService) probeEndpoint(ctx context.Context, endpoint string) error {
	return probeEverythingHTTP(ctx, endpoint, 1500*time.Millisecond)
}

func (s *fileSearchService) probeEverything(ctx context.Context) (bool, error) {
	var lastErr error
	for _, ep := range s.everythingEndpointList() {
		if err := s.probeEndpoint(ctx, ep); err == nil {
			return true, nil
		} else {
			lastErr = err
		}
	}
	if ep := bundledEverythingEndpoint(ctx); ep != "" {
		if err := probeEverythingHTTP(ctx, ep, 900*time.Millisecond); err == nil {
			return true, nil
		} else {
			lastErr = err
		}
	}
	if lastErr == nil {
		lastErr = errors.New("没有可用的 Everything HTTP 端口")
	}
	return false, lastErr
}

type everythingEntry struct {
	Name         string          `json:"name"`
	Path         string          `json:"path"`
	Type         string          `json:"type"`
	Size         json.RawMessage `json:"size"`
	DateModified json.RawMessage `json:"date_modified"`
}

// everythingEntryFullPath 还原完整路径：Everything HTTP 的 path 是父目录，
// name 是文件/目录名；同时兼容直接返回完整路径（path 以 name 结尾）的旧式响应。
func everythingEntryFullPath(e everythingEntry) string {
	name := strings.TrimSpace(e.Name)
	p := strings.TrimSpace(e.Path)
	if name == "" {
		return ""
	}
	if p == "" || filepath.IsAbs(name) {
		return name
	}
	base := filepath.Base(p)
	if strings.EqualFold(base, name) && (strings.HasSuffix(p, "\\"+name) || strings.HasSuffix(p, "/"+name)) {
		return p
	}
	return filepath.Join(p, name)
}

func parseEverythingSize(raw json.RawMessage) int64 {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	if s == "" || s == "null" {
		return 0
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		return int64(f)
	}
	return 0
}

// parseEverythingModTime 解析 Everything HTTP 的 date_modified（Windows FILETIME，100ns 自 1601 UTC）。
func parseEverythingModTime(raw json.RawMessage) time.Time {
	s := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	if s == "" || s == "null" {
		return time.Time{}
	}
	ft, err := strconv.ParseInt(s, 10, 64)
	if err != nil || ft <= 0 {
		return time.Time{}
	}
	const windowsToUnixEpoch100ns = 116444736000000000
	return time.Unix(0, (ft-windowsToUnixEpoch100ns)*100).UTC()
}

func (s *fileSearchService) searchEverythingEndpoint(ctx context.Context, endpoint, query string, kind FileKind, limit int) ([]FileResult, error) {
	q := url.Values{}
	q.Set("search", query)
	q.Set("json", "1")
	q.Set("count", strconv.Itoa(max(limit*2, limit)))
	q.Set("path_column", "1")
	q.Set("size_column", "1")
	q.Set("date_modified_column", "1")
	q.Set("sort", "name")
	reqCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "http://"+endpoint+"/?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Everything HTTP %d", resp.StatusCode)
	}
	var raw struct {
		Results []everythingEntry `json:"results"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("解析 Everything 响应失败：%w", err)
	}
	out := make([]FileResult, 0, len(raw.Results))
	for _, e := range raw.Results {
		full := everythingEntryFullPath(e)
		if full == "" {
			continue
		}
		isDir := strings.EqualFold(e.Type, "folder") || strings.EqualFold(e.Type, "dir")
		if kind == FileKindFile && isDir {
			continue
		}
		if kind == FileKindDir && !isDir {
			continue
		}
		name := strings.TrimSpace(e.Name)
		if name == "" || filepath.IsAbs(name) {
			name = filepath.Base(full)
		}
		out = append(out, FileResult{
			Name: name, Path: full, IsDir: isDir,
			Size: parseEverythingSize(e.Size), ModTime: parseEverythingModTime(e.DateModified),
		})
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (s *fileSearchService) searchEverything(ctx context.Context, query string, kind FileKind, limit int) ([]FileResult, bool, error) {
	var lastErr error
	for _, ep := range s.everythingEndpointList() {
		results, err := s.searchEverythingEndpoint(ctx, ep, query, kind, limit)
		if err == nil {
			return results, true, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
	}
	return nil, false, lastErr
}

// searchBundledEverything 使用内置绿色版 Everything 的本机 HTTP 接口搜索。
func (s *fileSearchService) searchBundledEverything(ctx context.Context, query string, kind FileKind, limit int) ([]FileResult, bool, error) {
	ep := bundledEverythingEndpoint(ctx)
	if ep == "" {
		return nil, false, errors.New("内置 Everything 尚未就绪")
	}
	results, err := s.searchEverythingEndpoint(ctx, ep, query, kind, limit)
	if err != nil {
		return nil, false, err
	}
	return results, true, nil
}

func resolveEsPath(cfg AppConfig) string {
	p := strings.TrimSpace(cfg.EsPath)
	if p != "" {
		p = expandHome(p)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
		return ""
	}
	if found, err := exec.LookPath("es.exe"); err == nil {
		return found
	}
	return bundledEsPath()
}

func (s *fileSearchService) searchEs(ctx context.Context, query string, kind FileKind, limit int) ([]FileResult, bool, error) {
	esPath := resolveEsPath(loadConfig())
	if esPath == "" {
		return nil, false, errors.New("es.exe 不可用")
	}
	cmd := exec.CommandContext(ctx, esPath, "-n", strconv.Itoa(max(limit*2, limit)), "-p", query)
	// es.exe 是控制台程序：隐藏其窗口并在短暂保护窗口内忽略启动器失焦，避免查询时把启动器收起。
	hideChildWindow(cmd)
	guardLauncherFocus(1200 * time.Millisecond)
	out, err := cmd.Output()
	if err != nil {
		return nil, false, err
	}
	lines := strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n")
	results := make([]FileResult, 0, limit)
	for _, line := range lines {
		p := strings.TrimSpace(line)
		if p == "" {
			continue
		}
		st, serr := os.Stat(p)
		if serr != nil {
			continue
		}
		if kind == FileKindFile && st.IsDir() {
			continue
		}
		if kind == FileKindDir && !st.IsDir() {
			continue
		}
		results = append(results, FileResult{
			Name: filepath.Base(p), Path: p, IsDir: st.IsDir(), Size: st.Size(), ModTime: st.ModTime(),
		})
		if len(results) >= limit {
			break
		}
	}
	return results, true, nil
}

// ---------- 宿主最小索引（配置搜索根目录 + fsnotify 增量失效） ----------

type minimalFileIndex struct {
	mu       sync.Mutex
	rootsKey string
	entries  []FileResult
	builtAt  time.Time
}

var minimalIdx = &minimalFileIndex{}

var minimalWatchState struct {
	mu      sync.Mutex
	watcher *fsnotify.Watcher
	key     string
	dirty   atomic.Bool
}

func normalizeSearchRoots(roots []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(roots))
	for _, r := range roots {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		r = expandHome(r)
		if abs, err := filepath.Abs(r); err == nil {
			r = abs
		}
		r = filepath.Clean(r)
		key := strings.ToLower(r)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, r)
	}
	return out
}

func ensureMinimalIndexWatcher(roots []string, key string) {
	minimalWatchState.mu.Lock()
	defer minimalWatchState.mu.Unlock()
	if minimalWatchState.watcher != nil && minimalWatchState.key == key {
		return
	}
	if minimalWatchState.watcher != nil {
		_ = minimalWatchState.watcher.Close()
		minimalWatchState.watcher = nil
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return
	}
	added := 0
	for _, root := range roots {
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil || !d.IsDir() {
				return nil
			}
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			if added >= 300 {
				return filepath.SkipAll
			}
			if w.Add(p) == nil {
				added++
			}
			return nil
		})
	}
	minimalWatchState.watcher = w
	minimalWatchState.key = key
	minimalWatchState.dirty.Store(false)
	go func(w *fsnotify.Watcher) {
		for {
			select {
			case _, ok := <-w.Events:
				if !ok {
					return
				}
				minimalWatchState.dirty.Store(true)
			case _, ok := <-w.Errors:
				if !ok {
					return
				}
			}
		}
	}(w)
}

func (idx *minimalFileIndex) rebuildLocked(ctx context.Context, roots []string, key string) {
	const maxEntries = 50000
	entries := make([]FileResult, 0, 256)
	for _, root := range roots {
		if len(entries) >= maxEntries {
			break
		}
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if ctx.Err() != nil {
				return filepath.SkipAll
			}
			if p == root {
				return nil
			}
			if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules") {
				return filepath.SkipDir
			}
			if len(entries) >= maxEntries {
				return filepath.SkipAll
			}
			info, ierr := d.Info()
			if ierr != nil {
				return nil
			}
			entries = append(entries, FileResult{Name: d.Name(), Path: p, IsDir: d.IsDir(), Size: info.Size(), ModTime: info.ModTime()})
			return nil
		})
	}
	idx.rootsKey = key
	idx.entries = entries
	idx.builtAt = time.Now()
	minimalWatchState.dirty.Store(false)
}

func (s *fileSearchService) searchMinimal(ctx context.Context, query string, kind FileKind, limit int) ([]FileResult, error) {
	roots := normalizeSearchRoots(loadConfig().FileSearchRoots)
	if len(roots) == 0 {
		return nil, errors.New("未找到可用的文件索引：内置 Everything 尚未就绪，也未检测到外部 Everything HTTP / es.exe，且未配置 fileSearchRoots 搜索目录")
	}
	key := strings.Join(roots, "|")
	ensureMinimalIndexWatcher(roots, key)
	minimalIdx.mu.Lock()
	defer minimalIdx.mu.Unlock()
	if minimalIdx.rootsKey != key || minimalIdx.builtAt.IsZero() || time.Since(minimalIdx.builtAt) > 10*time.Second || minimalWatchState.dirty.Load() {
		minimalIdx.rebuildLocked(ctx, roots, key)
	}
	q := strings.ToLower(strings.TrimSpace(query))
	matched := make([]FileResult, 0, 64)
	for _, e := range minimalIdx.entries {
		if kind == FileKindFile && e.IsDir {
			continue
		}
		if kind == FileKindDir && !e.IsDir {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(e.Name), q) && !strings.Contains(strings.ToLower(e.Path), q) {
			continue
		}
		matched = append(matched, e)
	}
	sort.SliceStable(matched, func(i, j int) bool {
		li, lj := strings.ToLower(matched[i].Name), strings.ToLower(matched[j].Name)
		if li != lj {
			return li < lj
		}
		return matched[i].Path < matched[j].Path
	})
	if len(matched) > limit {
		matched = matched[:limit]
	}
	return matched, nil
}

func formatFileSize(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB"}
	v := float64(n)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d %s", n, units[i])
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}
