package main

import (
	"context"
	"crypto/sha1"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 内置绿色版 Everything：
//   - 将官方便携版（公开 MIT 许可，见 assets/everything/License.txt）嵌入可执行文件；
//   - 首次运行释放到 <数据目录>/everything/，以独立命名实例（避免影响用户已安装的
//     Everything）在后台启动，仅开启本机回环 HTTP 服务；
//   - 非管理员时索引用户常用目录（Desktop / Documents / Downloads 与配置的
//     fileSearchRoots，文件夹索引不需要管理员权限或 Everything 服务）；
//   - 退出 Kite 时结束该实例。Existing 外部 Everything HTTP / es.exe 仍优先兼容。

//go:embed assets/everything
var bundledEverythingFS embed.FS

const (
	bundledEverythingVersion = "1.4.1.1028"
	bundledEverythingPortMin = 37211
	bundledEverythingPortMax = 37230
)

type bundledEverythingState struct {
	mu       sync.Mutex
	started  bool
	disabled bool
	ready    bool
	instance string
	dir      string
	exePath  string
	port     int
	endpoint string
	cmd      *exec.Cmd
	waitDone chan struct{}
	readyCh  chan struct{}
}

var bundledEverything = &bundledEverythingState{}

func envDisabled(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "0", "false", "off", "no", "disable", "disabled":
		return true
	}
	return false
}

func bundledEverythingDir() string { return filepath.Join(configDir(), "everything") }

// bundledEverythingInstance 返回 Everything 命名实例名：默认数据目录用 "kite"，
// 自定义 KITE_DATA_DIR / 测试目录附加路径哈希，避免多实例调试互相抢占。
func bundledEverythingInstance() string {
	dir := configDir()
	if configDirOverride == "" && strings.TrimSpace(os.Getenv("KITE_DATA_DIR")) == "" {
		return "kite"
	}
	sum := sha1.Sum([]byte(strings.ToLower(filepath.Clean(dir))))
	suffix := hex.EncodeToString(sum[:])[:6]
	return "kite-" + suffix
}

// startBundledEverything 在桌面模式启动时调用：异步释放并启动内置 Everything。
// --serve 无界面模式与非 Windows 平台跳过；KITE_EVERYTHING_BUNDLED=0 可禁用。
func startBundledEverything() {
	if runtime.GOOS != "windows" || headlessMode || envDisabled("KITE_EVERYTHING_BUNDLED") {
		bundledEverything.mu.Lock()
		bundledEverything.disabled = true
		bundledEverything.mu.Unlock()
		return
	}
	st := bundledEverything
	st.mu.Lock()
	if st.started {
		st.mu.Unlock()
		return
	}
	st.started = true
	st.disabled = false
	st.ready = false
	st.instance = bundledEverythingInstance()
	st.dir = bundledEverythingDir()
	st.readyCh = make(chan struct{})
	st.mu.Unlock()
	go st.run()
}

// stopBundledEverything 在 Kite 退出时调用：先礼貌通知内置实例退出，超时再强制结束。
func stopBundledEverything() {
	st := bundledEverything
	st.mu.Lock()
	exe, instance, cmd, waitDone := st.exePath, st.instance, st.cmd, st.waitDone
	st.mu.Unlock()
	if exe == "" || instance == "" {
		return
	}
	stopEverythingInstance(exe, instance, 2*time.Second)
	if cmd != nil && cmd.Process != nil {
		select {
		case <-waitDone:
		case <-time.After(800 * time.Millisecond):
			_ = cmd.Process.Kill()
		}
	}
}

func stopEverythingInstance(exe, instance string, timeout time.Duration) {
	if exe == "" || instance == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	exitCmd := exec.CommandContext(ctx, exe, "-instance", instance, "-exit")
	hideChildWindow(exitCmd)
	_ = exitCmd.Run()
}

func (st *bundledEverythingState) setDisabled() {
	st.mu.Lock()
	st.disabled = true
	st.mu.Unlock()
}

func (st *bundledEverythingState) run() {
	defer func() {
		st.mu.Lock()
		ch := st.readyCh
		st.ready = st.ready && st.endpoint != ""
		st.mu.Unlock()
		if ch != nil {
			close(ch)
		}
	}()
	dir := st.dir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("kite: 内置 Everything 数据目录创建失败：%v", err)
		return
	}
	exePath := filepath.Join(dir, "everything.exe")
	versionPath := filepath.Join(dir, "VERSION")
	oldVersion := strings.TrimSpace(readSmallFile(versionPath))
	if oldVersion != "" && oldVersion != bundledEverythingVersion {
		// 内置版本升级：先结束可能仍在运行的旧实例，避免 Windows 文件占用导致无法替换。
		stopEverythingInstance(exePath, st.instance, 2*time.Second)
	}
	if err := st.extractFiles(dir); err != nil {
		log.Printf("kite: 释放内置 Everything 失败：%v", err)
		return
	}
	_ = os.WriteFile(versionPath, []byte(bundledEverythingVersion+"\n"), 0o644)
	st.mu.Lock()
	st.exePath = exePath
	st.mu.Unlock()

	folders := bundledEverythingFolders()
	iniPath := filepath.Join(dir, "Everything.ini")
	portFile := filepath.Join(dir, "port.txt")
	prevPort := readSmallInt(portFile)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if prevPort > 0 {
		prevEndpoint := fmt.Sprintf("127.0.0.1:%d", prevPort)
		if probeEverythingHTTP(ctx, prevEndpoint, 900*time.Millisecond) == nil {
			desired := bundledEverythingIni(prevPort, st.instance, folders)
			if prevIni, err := os.ReadFile(iniPath); err == nil && string(prevIni) == desired {
				st.setReady(prevPort)
				log.Printf("kite: 复用运行中的内置 Everything（%s，实例 %s）", prevEndpoint, st.instance)
				return
			}
			// 配置（索引目录 / 端口 / 实例）变化：退出旧实例后按新配置重启。
			stopEverythingInstance(exePath, st.instance, 2*time.Second)
			waitHTTPDown(prevEndpoint, 2*time.Second)
		}
	}

	port := pickBundledEverythingPort(prevPort)
	if port == 0 {
		log.Printf("kite: 内置 Everything 找不到可用本机端口（%d-%d）", bundledEverythingPortMin, bundledEverythingPortMax)
		return
	}
	ini := bundledEverythingIni(port, st.instance, folders)
	if err := os.WriteFile(iniPath, []byte(ini), 0o644); err != nil {
		log.Printf("kite: 写入内置 Everything 配置失败：%v", err)
		return
	}
	_ = os.WriteFile(portFile, []byte(strconv.Itoa(port)+"\n"), 0o644)

	cmd := exec.Command(exePath, "-instance", st.instance, "-config", iniPath, "-startup")
	hideChildWindow(cmd)
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		log.Printf("kite: 启动内置 Everything 失败：%v", err)
		return
	}
	waitDone := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(waitDone)
	}()
	st.mu.Lock()
	st.cmd = cmd
	st.waitDone = waitDone
	st.mu.Unlock()

	endpoint := fmt.Sprintf("127.0.0.1:%d", port)
	deadline := time.Now().Add(9 * time.Second)
	for {
		if probeEverythingHTTP(ctx, endpoint, 700*time.Millisecond) == nil {
			st.setReady(port)
			log.Printf("kite: 内置 Everything 已就绪（%s，实例 %s，索引目录 %d 个）", endpoint, st.instance, len(folders))
			return
		}
		if time.Now().After(deadline) {
			log.Printf("kite: 内置 Everything 启动超时（%s）", endpoint)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(150 * time.Millisecond):
		}
	}
}

func (st *bundledEverythingState) setReady(port int) {
	endpoint := fmt.Sprintf("127.0.0.1:%d", port)
	st.mu.Lock()
	st.port = port
	st.endpoint = endpoint
	st.ready = true
	st.mu.Unlock()
}

// extractFiles 把内嵌的 Everything 文件写到数据目录（按大小比较避免每次重复写）。
func (st *bundledEverythingState) extractFiles(dir string) error {
	files := []struct {
		name string
		src  string
		perm os.FileMode
	}{
		{"everything.exe", "assets/everything/everything.exe", 0o755},
		{"Everything.lng", "assets/everything/Everything.lng", 0o644},
		{"es.exe", "assets/everything/es.exe", 0o755},
		{"License.txt", "assets/everything/License.txt", 0o644},
	}
	for _, f := range files {
		data, err := bundledEverythingFS.ReadFile(f.src)
		if err != nil {
			return fmt.Errorf("读取内嵌 %s 失败：%w", f.name, err)
		}
		dst := filepath.Join(dir, f.name)
		if info, err := os.Stat(dst); err == nil && info.Size() == int64(len(data)) {
			continue
		}
		tmp := dst + ".tmp-" + randomHex(3)
		if err := os.WriteFile(tmp, data, f.perm); err != nil {
			return fmt.Errorf("写入 %s 失败：%w", dst, err)
		}
		if err := os.Rename(tmp, dst); err != nil {
			_ = os.Remove(tmp)
			return fmt.Errorf("替换 %s 失败：%w", dst, err)
		}
	}
	return nil
}

// bundledEsPath 返回已释放的内置 es.exe 路径（桌面模式启动并启用内置 Everything 时可用）。
// es.exe 用于连接用户本机已运行的 Everything（可复用其管理员/服务维护的完整 NTFS 索引）。
func bundledEsPath() string {
	st := bundledEverything
	st.mu.Lock()
	enabled := st.started && !st.disabled
	st.mu.Unlock()
	if !enabled {
		return ""
	}
	p := filepath.Join(bundledEverythingDir(), "es.exe")
	if info, err := os.Stat(p); err == nil && !info.IsDir() {
		return p
	}
	return ""
}

// defaultUserFolders 返回用户常用目录中实际存在的 Desktop / Documents / Downloads。
func defaultUserFolders() []string {
	var out []string
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return out
	}
	for _, name := range []string{"Desktop", "Documents", "Downloads"} {
		p := filepath.Join(home, name)
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			out = append(out, filepath.Clean(p))
		}
	}
	return out
}

// bundledEverythingFolders 返回内置 Everything 的文件夹索引列表：
// 默认包含所有本地固定磁盘根目录（C://、D:// …，Everything 以非管理员文件夹索引方式扫描），
// 再补充不被磁盘覆盖的额外目录（配置的 fileSearchRoots，如网络共享 / 移动硬盘）。
// 桌面 / 文档 / 下载等常用目录位于系统盘内，已被磁盘根目录覆盖，不重复列出。
func bundledEverythingFolders() []string {
	base := fixedDriveRoots()
	extra := defaultUserFolders()
	extra = append(extra, normalizeSearchRoots(loadConfig().FileSearchRoots)...)
	out := mergeIndexFolders(base, extra)
	if len(out) == 0 {
		if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
			if info, err := os.Stat(home); err == nil && info.IsDir() {
				return []string{filepath.Clean(home)}
			}
		}
	}
	return out
}

// mergeIndexFolders 合并索引目录列表：base 先入（保留顺序），extra 只有在未被 base
// 或已保留目录覆盖时才追加（例如 C:// 已覆盖 C://Users//me//Desktop，后者不再重复索引）；
// 路径会做 Abs / Clean、存在且为目录校验、大小写不敏感去重，最多保留 32 个。
func mergeIndexFolders(base, extra []string) []string {
	out := make([]string, 0, len(base)+len(extra))
	seen := map[string]bool{}
	add := func(raw string, skipCovered bool) {
		p := strings.TrimSpace(raw)
		if p == "" || len(out) >= 32 {
			return
		}
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		p = filepath.Clean(p)
		if info, err := os.Stat(p); err != nil || !info.IsDir() {
			return
		}
		key := strings.ToLower(p)
		if seen[key] {
			return
		}
		if skipCovered {
			for _, root := range out {
				if pathWithin(p, root) {
					return
				}
			}
		}
		seen[key] = true
		out = append(out, p)
	}
	for _, p := range base {
		add(p, false)
	}
	for _, p := range extra {
		add(p, true)
	}
	return out
}

// pathWithin 判断 child 是否等于 parent 或位于 parent 目录树内（大小写不敏感）。
func pathWithin(child, parent string) bool {
	if strings.EqualFold(strings.TrimRight(child, `\/`), strings.TrimRight(parent, `\/`)) {
		return true
	}
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

func bundledEverythingFoldersLine(folders []string) string {
	parts := make([]string, 0, len(folders))
	for _, f := range folders {
		// Everything 的 INI 会把反斜杠当转义字符：统一写为正斜杠（Everything 也以该形式保存）
		f = strings.ReplaceAll(f, `"`, "")
		f = strings.ReplaceAll(f, `\`, "/")
		parts = append(parts, `"`+f+`"`)
	}
	return strings.Join(parts, ",")
}

func bundledEverythingIni(port int, instance string, folders []string) string {
	flags := make([]string, len(folders))
	for i := range folders {
		flags[i] = "1"
	}
	var sb strings.Builder
	sb.WriteString("[Everything]\r\n")
	fmt.Fprintf(&sb, "app_data=0\r\n")
	fmt.Fprintf(&sb, "instance_name=%s\r\n", instance)
	sb.WriteString("run_in_background=1\r\n")
	sb.WriteString("show_tray_icon=0\r\n")
	sb.WriteString("show_in_taskbar=0\r\n")
	sb.WriteString("allow_multiple_instances=0\r\n")
	sb.WriteString("language=0\r\n")
	sb.WriteString("run_as_admin=0\r\n")
	sb.WriteString("allow_http_server=1\r\n")
	sb.WriteString("http_server_enabled=1\r\n")
	fmt.Fprintf(&sb, "http_server_port=%d\r\n", port)
	sb.WriteString("http_server_bindings=127.0.0.1\r\n")
	sb.WriteString("http_server_username=\r\n")
	sb.WriteString("http_server_password=\r\n")
	sb.WriteString("http_server_allow_file_download=0\r\n")
	sb.WriteString("auto_include_fixed_volumes=1\r\n")
	sb.WriteString("folder_update_rescan_asap=1\r\n")
	if len(folders) > 0 {
		fmt.Fprintf(&sb, "folders=%s\r\n", bundledEverythingFoldersLine(folders))
		fmt.Fprintf(&sb, "folder_monitor_changes=%s\r\n", strings.Join(flags, ","))
		fmt.Fprintf(&sb, "folder_update_types=%s\r\n", strings.Join(flags, ","))
		intervals := make([]string, len(folders))
		for i := range intervals {
			intervals[i] = "60"
		}
		fmt.Fprintf(&sb, "folder_update_intervals=%s\r\n", strings.Join(intervals, ","))
	}
	return sb.String()
}

func pickBundledEverythingPort(prev int) int {
	try := func(p int) bool {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
		if err != nil {
			return false
		}
		_ = ln.Close()
		return true
	}
	if prev >= bundledEverythingPortMin && prev <= bundledEverythingPortMax && try(prev) {
		return prev
	}
	for p := bundledEverythingPortMin; p <= bundledEverythingPortMax; p++ {
		if try(p) {
			return p
		}
	}
	return 0
}

func waitHTTPDown(endpoint string, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", endpoint, 150*time.Millisecond)
		if err != nil {
			return
		}
		_ = conn.Close()
		time.Sleep(100 * time.Millisecond)
	}
}

// bundledEverythingEndpoint 返回内置 Everything 的 HTTP 端点（未启动或不可用时返回空串）。
// 正在启动时最多等待约 1.2 秒（受 ctx 约束），避免首次搜索落在启动窗口内误降级。
func bundledEverythingEndpoint(ctx context.Context) string {
	st := bundledEverything
	st.mu.Lock()
	running := st.started && !st.disabled
	ready := st.ready
	endpoint := st.endpoint
	ch := st.readyCh
	st.mu.Unlock()
	if !running {
		return ""
	}
	if ready && endpoint != "" {
		return endpoint
	}
	if ch == nil {
		return ""
	}
	wait := time.NewTimer(1200 * time.Millisecond)
	defer wait.Stop()
	select {
	case <-ch:
	case <-wait.C:
	case <-ctx.Done():
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.ready {
		return st.endpoint
	}
	return ""
}

func bundledEverythingInfo() map[string]any {
	st := bundledEverything
	st.mu.Lock()
	defer st.mu.Unlock()
	return map[string]any{
		"enabled":  st.started && !st.disabled,
		"ready":    st.ready,
		"endpoint": st.endpoint,
		"instance": st.instance,
		"dir":      st.dir,
	}
}

// probeEverythingHTTP 探测端点是否为 Everything HTTP JSON 接口。
func probeEverythingHTTP(ctx context.Context, endpoint string, timeout time.Duration) error {
	u := "http://" + endpoint + "/?json=1&count=1"
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: timeout + 500*time.Millisecond}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	var probe struct {
		Results []json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal(body, &probe); err != nil || probe.Results == nil {
		return errors.New("响应不像 Everything HTTP JSON")
	}
	return nil
}

func readSmallFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if len(b) > 4096 {
		b = b[:4096]
	}
	return string(b)
}

func readSmallInt(path string) int {
	s := strings.TrimSpace(readSmallFile(path))
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 || n > 65535 {
		return 0
	}
	return n
}
