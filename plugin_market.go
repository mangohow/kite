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
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if !pluginIDValid(in.ID) {
		writeErr(w, http.StatusBadRequest, errors.New("无效的插件 id"))
		return
	}
	if err := os.RemoveAll(filepath.Join(pluginsDir, in.ID)); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	changed := reloadPlugins()
	syncPluginWindows(changed)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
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
	writeJSON(w, http.StatusOK, map[string]any{"plugins": reg.Plugins, "source": url})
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
	m, err := installZipBytes(data, "")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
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
	tmp := filepath.Join(pluginsDir, ".install-"+randomHex(4))
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return m, err
	}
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
	dst := filepath.Join(pluginsDir, m.ID)
	_ = os.RemoveAll(dst)
	if err := os.Rename(tmp, dst); err != nil {
		return m, err
	}
	return m, nil
}
