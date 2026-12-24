package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// marketPlugin 是插件市场 registry.json 里的一条插件记录。
type marketPlugin struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Description string   `json:"description"`
	Author      string   `json:"author"`
	Permissions []string `json:"permissions"`
	DownloadURL string   `json:"downloadUrl"`
	SHA256      string   `json:"sha256"`
	// Signature 是发布者用 Ed25519 私钥对 "${id}\n${version}\n${sha256}" 的签名（base64）。
	// 插件市场安装强制校验签名：公钥来自 config.json 的 trustedKeys。
	Signature string `json:"signature,omitempty"`
	// MinAppVersion 是要求的最低 Kite 版本（可选，仅用于列表提示不兼容）。
	MinAppVersion string `json:"minAppVersion,omitempty"`
}

var (
	pluginIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	marketClient    = &http.Client{Timeout: 20 * time.Second}
)

func pluginIDValid(id string) bool { return pluginIDPattern.MatchString(id) }

// registerPluginManageRoutes 注册插件管理接口（只允许宿主页面调用）。
func registerPluginManageRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/plugins", handlePluginsList)
	mux.HandleFunc("/api/plugins/reload", handlePluginsReload)
	mux.HandleFunc("/api/plugins/uninstall", handlePluginsUninstall)
	mux.HandleFunc("/api/plugins/disable", handlePluginsDisable)
	mux.HandleFunc("/api/plugins/reset-bundled", handlePluginsResetBundled)
	mux.HandleFunc("/api/plugins/open", handlePluginsOpen)
	mux.HandleFunc("/api/plugins/rollback", handlePluginsRollback)
}

// registerMarketRoutes 注册插件市场接口（只允许宿主页面调用）。
func registerMarketRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/market/config", handleMarketConfig)
	mux.HandleFunc("/api/market/list", handleMarketList)
	mux.HandleFunc("/api/market/install", handleMarketInstall)
	mux.HandleFunc("/api/market/install-upload", handleMarketInstallUpload)
}

func handlePluginsList(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"plugins":   pluginSnapshot(),
		"dir":       pluginsDir,
		"marketUrl": loadConfig().MarketURL,
	})
}

func handlePluginsReload(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	changed := reloadPlugins()
	syncPluginWindows(changed)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "changed": len(changed)})
}

func handlePluginsUninstall(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var in struct {
		ID string `json:"id"`
		// RemoveData 为 true 时同时清除该插件的私有数据目录（默认保留数据，仅移除插件代码）。
		RemoveData bool `json:"removeData"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if !pluginIDValid(in.ID) {
		writeErr(w, http.StatusBadRequest, errors.New("无效的插件 id"))
		return
	}
	cleanupData := func() {
		cleanupPluginRuntime(in.ID)
		destroyHiddenPluginWindows(in.ID)
		if in.RemoveData {
			_ = removePluginStorageDir(in.ID)
		} else {
			closePluginDB(in.ID)
		}
	}
	// 本地开发模式：卸载 = 解除绑定，不删除源码目录
	if devLinkDir(in.ID) != "" {
		if err := setDevLink(in.ID, ""); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		changed := reloadPlugins()
		if !changed[in.ID] {
			changed[in.ID] = true
		}
		syncPluginWindows(changed)
		closePluginOrigin(in.ID)
		cleanupData()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "unlinked": true, "dataRemoved": in.RemoveData})
		return
	}
	if err := os.RemoveAll(filepath.Join(pluginsDir, in.ID)); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	changed := reloadPlugins()
	if !changed[in.ID] {
		changed[in.ID] = true
	}
	syncPluginWindows(changed)
	closePluginOrigin(in.ID)
	cleanupData()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "dataRemoved": in.RemoveData})
}

// handlePluginsDisable 启用或禁用一个插件（禁用后从启动器隐藏，已打开窗口会被关闭）。
func handlePluginsDisable(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var in struct {
		ID       string `json:"id"`
		Disabled bool   `json:"disabled"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if !pluginIDValid(in.ID) {
		writeErr(w, http.StatusBadRequest, errors.New("无效的插件 id"))
		return
	}
	if err := setPluginDisabled(in.ID, in.Disabled); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	loadPlugins()
	syncPluginWindows(map[string]bool{in.ID: true})
	if in.Disabled {
		closePluginOrigin(in.ID)
		cleanupPluginRuntime(in.ID)
		destroyHiddenPluginWindows(in.ID)
		closePluginDB(in.ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "disabled": in.Disabled})
}

func handlePluginsResetBundled(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	if err := installBundledPlugins(); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	seeded := map[string]bool{}
	for _, id := range bundledDirNames() {
		seeded[id] = true
	}
	writeSeedMarker(filepath.Join(pluginsDir, ".seeded"), seeded)
	changed := reloadPlugins()
	syncPluginWindows(changed)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func handlePluginsOpen(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	p, consent, msg := openOrConsentPlugin(in.ID)
	if p == nil {
		writeErr(w, http.StatusBadRequest, errors.New(msg))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "consentRequired": consent})
}

func handleMarketConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg := loadConfig()
		writeJSON(w, http.StatusOK, map[string]any{"marketUrl": cfg.MarketURL, "trustedKeys": cfg.TrustedKeys})
	case http.MethodPost:
		var in struct {
			MarketURL   string   `json:"marketUrl"`
			TrustedKeys []string `json:"trustedKeys"`
		}
		if err := decodeBody(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		keys := make([]string, 0, len(in.TrustedKeys))
		for _, k := range in.TrustedKeys {
			k = strings.TrimSpace(k)
			if k == "" {
				continue
			}
			if _, err := decodeTrustedKey(k); err != nil {
				writeErr(w, http.StatusBadRequest, fmt.Errorf("公钥格式无效（需要 Ed25519 公钥的 base64）：%v", err))
				return
			}
			keys = append(keys, k)
		}
		saved, err := updateConfig(func(c *AppConfig) {
			c.MarketURL = strings.TrimSpace(in.MarketURL)
			c.TrustedKeys = keys
		})
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"marketUrl": saved.MarketURL, "trustedKeys": saved.TrustedKeys})
	default:
		writeErr(w, http.StatusMethodNotAllowed, errors.New("不支持的请求方法"))
	}
}

func handleMarketList(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	url := strings.TrimSpace(loadConfig().MarketURL)
	if url == "" {
		writeErr(w, http.StatusBadRequest, errors.New("请先填写插件市场 registry.json 的地址"))
		return
	}
	resp, err := marketClient.Get(url)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("拉取市场失败: %w", err))
		return
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if resp.StatusCode != http.StatusOK {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("市场返回 %d", resp.StatusCode))
		return
	}
	var reg struct {
		Plugins []marketPlugin `json:"plugins"`
	}
	if err := json.Unmarshal(raw, &reg); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("registry.json 格式不对: %v", err))
		return
	}
	// 补充安装状态：是否已安装、已安装版本、是否有更新（按 semver 比较，降级不算更新）
	type marketEntry struct {
		marketPlugin
		Installed        bool   `json:"installed"`
		InstalledVersion string `json:"installedVersion,omitempty"`
		HasUpdate        bool   `json:"hasUpdate"`
		Incompatible     bool   `json:"incompatible,omitempty"`
	}
	entries := make([]marketEntry, 0, len(reg.Plugins))
	for _, m := range reg.Plugins {
		e := marketEntry{marketPlugin: m}
		if cur := findPlugin(m.ID); cur != nil {
			e.Installed = true
			e.InstalledVersion = cur.Version
			e.HasUpdate = versionNewer(m.Version, cur.Version)
		}
		e.Incompatible = strings.TrimSpace(m.MinAppVersion) != "" && versionNewer(m.MinAppVersion, appVersion)
		entries = append(entries, e)
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": entries, "source": url})
}

func handleMarketInstall(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var in marketPlugin
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if !pluginIDValid(in.ID) {
		writeErr(w, http.StatusBadRequest, errors.New("无效的插件 id"))
		return
	}
	if dev := devLinkDir(in.ID); dev != "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("插件 %s 当前绑定为本地开发目录（%s），请先解除绑定再安装", in.ID, dev))
		return
	}
	if strings.TrimSpace(in.DownloadURL) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少 downloadUrl"))
		return
	}
	// 先做清单级校验（公钥 / 签名 / sha256 格式），避免无谓下载。
	if err := verifyMarketManifest(in, loadConfig().TrustedKeys); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	resp, err := marketClient.Get(in.DownloadURL)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("下载插件失败: %w", err))
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("下载返回 %d", resp.StatusCode))
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 60<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	sum := sha256.Sum256(data)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), strings.TrimSpace(in.SHA256)) {
		writeErr(w, http.StatusBadRequest, errors.New("sha256 校验失败（文件内容与市场清单不一致），已拒绝安装"))
		return
	}
	m, err := installZipBytes(data, in.ID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeInstallMeta(filepath.Join(pluginsDir, m.ID), installMeta{
		Source:  "market",
		URL:     in.DownloadURL,
		SHA256:  strings.ToLower(strings.TrimSpace(in.SHA256)),
		Version: m.Version,
	})
	changed := reloadPlugins()
	syncPluginWindows(changed)
	writeJSON(w, http.StatusOK, map[string]any{"installed": m.ID, "version": m.Version})
}

func handleMarketInstallUpload(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("没有收到文件"))
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 60<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	sum := sha256.Sum256(data)
	m, err := installZipBytes(data, "")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeInstallMeta(filepath.Join(pluginsDir, m.ID), installMeta{
		Source:  "upload",
		SHA256:  hex.EncodeToString(sum[:]),
		Version: m.Version,
	})
	changed := reloadPlugins()
	syncPluginWindows(changed)
	writeJSON(w, http.StatusOK, map[string]any{"installed": m.ID, "version": m.Version})
}

// installZipBytes 把插件 zip 解压到临时目录，校验 plugin.json 后再原子替换插件目录。
func installZipBytes(data []byte, expectID string) (PluginManifest, error) {
	var m PluginManifest
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return m, errors.New("不是有效的 zip 文件")
	}
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		return m, err
	}
	// 临时解压目录放在插件目录之外（配置目录下，同卷）：如果放在 pluginsDir 里，
	// fsnotify 会把新建的 .install-* 目录当成新插件目录递归 watch，目录句柄被占用后
	// Windows 上 os.Rename 会报 Access is denied（含 vendor/ 等子目录的插件尤其明显）。
	if err := os.MkdirAll(configDir(), 0o700); err != nil {
		return m, err
	}
	tmp, err := os.MkdirTemp(filepath.Clean(configDir()), "plugin-install-")
	if err != nil {
		return m, err
	}
	// os.MkdirTemp 只是把 dir 与随机名拼接（不清洗分隔符）：若 configDir() / KITE_DATA_DIR
	// 混用了 / 与 \，这里的路径与 filepath.Join 清洗后的路径前缀对不上，路径校验会误报。
	tmp = filepath.Clean(tmp)
	defer os.RemoveAll(tmp)

	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, "\\", "/")
		name = strings.TrimPrefix(name, "./")
		if name == "" || f.FileInfo().IsDir() {
			continue
		}
		clean := path.Clean(name)
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
			return m, fmt.Errorf("压缩包内路径不合法: %s", f.Name)
		}
		target := filepath.Join(tmp, filepath.FromSlash(clean))
		if !strings.HasPrefix(target, tmp+string(os.PathSeparator)) {
			return m, fmt.Errorf("压缩包内路径不合法: %s", f.Name)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return m, err
		}
		rc, err := f.Open()
		if err != nil {
			return m, err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			_ = rc.Close()
			return m, err
		}
		if _, err := io.Copy(out, io.LimitReader(rc, 64<<20)); err != nil {
			_ = out.Close()
			_ = rc.Close()
			return m, err
		}
		_ = out.Close()
		_ = rc.Close()
	}

	raw, err := os.ReadFile(filepath.Join(tmp, "plugin.json"))
	if err != nil {
		return m, errors.New("插件包根目录缺少 plugin.json")
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, fmt.Errorf("plugin.json 解析失败: %v", err)
	}
	if !pluginIDValid(m.ID) {
		return m, errors.New("plugin.json 里的 id 无效（只能是小写字母、数字、点、下划线、连字符）")
	}
	if expectID != "" && m.ID != expectID {
		return m, fmt.Errorf("插件包 id（%s）与市场条目的 id（%s）不一致", m.ID, expectID)
	}
	// 本地开发模式绑定的插件不允许被 zip 覆盖安装
	if dev := devLinkDir(m.ID); dev != "" {
		return m, fmt.Errorf("插件 %s 当前绑定为本地开发目录（%s），请先解除绑定再安装", m.ID, dev)
	}
	dst := filepath.Join(pluginsDir, m.ID)
	// 覆盖安装前把旧版本备份一份（版本相同则跳过），供回滚使用
	if oldDirExists(dst) {
		if old, ok := readInstalledManifestDir(dst); ok && old.Version != m.Version && old.Version != "" {
			if err := backupPluginVersion(m.ID, old.Version); err != nil {
				return m, fmt.Errorf("备份旧版本失败：%v", err)
			}
		}
	}
	_ = os.RemoveAll(dst)
	if err := moveDirWithRetry(tmp, dst); err != nil {
		return m, err
	}
	return m, nil
}

// moveDirWithRetry 重命名目录，遇到 Windows 上杀毒 / 索引器短暂占用源或目标时重试几次。
func moveDirWithRetry(src, dst string) error {
	var err error
	for i := 0; i < 6; i++ {
		if err = os.Rename(src, dst); err == nil {
			return nil
		}
		time.Sleep(time.Duration(40+i*30) * time.Millisecond)
	}
	return err
}

// oldDirExists 报告插件目录是否存在且是目录。
func oldDirExists(dir string) bool {
	st, err := os.Stat(dir)
	return err == nil && st.IsDir()
}
