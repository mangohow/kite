package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// 宿主设置页「文件搜索」接口（仅宿主 token 可调用，插件 token 一律 403）：
//   - GET  /api/settings/files       当前配置（索引目录 / 外部 Everything / es.exe）与内置 Everything 状态
//   - POST /api/settings/files       保存配置（校验目录存在、端口范围、es.exe 文件）
//   - POST /api/settings/files/test  检测索引通道；带 query 时走一次真实搜索并返回来源通道

// hostOnlyRequest 只允许宿主页面 / 宿主 token 调用（插件 token 归属非空时拒绝）。
func hostOnlyRequest(r *http.Request) error {
	owner, err := pluginOwner(r)
	if err != nil {
		return err
	}
	if owner != "" {
		return errors.New("该接口仅限 Kite 宿主设置页调用")
	}
	return nil
}

func registerFileSettingsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/settings/files", handleFileSettings)
	mux.HandleFunc("/api/settings/files/test", handleFileSettingsTest)
}

func fileSettingsPayload() map[string]any {
	cfg := loadConfig()
	bundled := bundledEverythingInfo()
	return map[string]any{
		"platform":       runtime.GOOS,
		"headless":       headlessMode,
		"roots":          normalizeSearchRoots(cfg.FileSearchRoots),
		"everythingHost": cfg.EverythingHost,
		"everythingPort": cfg.EverythingPort,
		"esPath":         cfg.EsPath,
		"esEffective":    resolveEsPath(cfg),
		"bundled":        bundled,
		"folders":        bundledEverythingFolders(),
		"defaultFolders": defaultUserFolders(),
		"fixedDrives":    fixedDriveRoots(),
		"maxRoots":       32,
	}
}

func validateFileSearchRoots(in []string) ([]string, error) {
	if len(in) > 32 {
		return nil, errors.New("索引目录最多 32 个")
	}
	cleaned := make([]string, 0, len(in))
	for _, raw := range in {
		r := strings.TrimSpace(raw)
		if r == "" {
			continue
		}
		if len(r) > 1024 || strings.ContainsAny(r, "\x00\r\n") {
			return nil, errors.New("索引目录路径无效或过长")
		}
		r = expandHome(r)
		if abs, err := filepath.Abs(r); err == nil {
			r = abs
		}
		r = filepath.Clean(r)
		info, err := os.Stat(r)
		if err != nil || !info.IsDir() {
			return nil, fmt.Errorf("索引目录不存在或不是文件夹：%s", r)
		}
		cleaned = append(cleaned, r)
	}
	out := normalizeSearchRoots(cleaned)
	if len(out) > 32 {
		return nil, errors.New("索引目录最多 32 个")
	}
	return out, nil
}

func validateEverythingHost(host string) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", nil
	}
	if len(host) > 253 || strings.ContainsAny(host, " \t\r\n/\\:@") {
		return "", errors.New("Everything 主机地址格式无效（只填写主机名或 IP，不要带协议与端口）")
	}
	return host, nil
}

func validateEsPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", nil
	}
	if len(p) > 1024 || strings.ContainsAny(p, "\x00\r\n") {
		return "", errors.New("es.exe 路径无效或过长")
	}
	p = expandHome(p)
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	p = filepath.Clean(p)
	info, err := os.Stat(p)
	if err != nil || info.IsDir() {
		return "", fmt.Errorf("es.exe 路径不存在或不是文件：%s", p)
	}
	return p, nil
}

func handleFileSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if err := hostOnlyRequest(r); err != nil {
			writeErr(w, http.StatusForbidden, err)
			return
		}
		writeJSON(w, http.StatusOK, fileSettingsPayload())
	case http.MethodPost:
		if err := hostOnlyRequest(r); err != nil {
			writeErr(w, http.StatusForbidden, err)
			return
		}
		var in struct {
			Roots          *[]string `json:"roots"`
			EverythingHost *string   `json:"everythingHost"`
			EverythingPort *int      `json:"everythingPort"`
			EsPath         *string   `json:"esPath"`
		}
		if err := decodeBody(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		var roots []string
		if in.Roots != nil {
			var err error
			roots, err = validateFileSearchRoots(*in.Roots)
			if err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
		}
		host := ""
		if in.EverythingHost != nil {
			var err error
			host, err = validateEverythingHost(*in.EverythingHost)
			if err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
		}
		port := 0
		if in.EverythingPort != nil {
			port = *in.EverythingPort
			if port < 0 || port > 65535 {
				writeErr(w, http.StatusBadRequest, errors.New("Everything 端口必须在 0–65535 之间（0 表示自动探测 80 / 8080）"))
				return
			}
		}
		esPath := ""
		if in.EsPath != nil {
			var err error
			esPath, err = validateEsPath(*in.EsPath)
			if err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
		}
		if _, err := updateConfig(func(c *AppConfig) {
			if in.Roots != nil {
				c.FileSearchRoots = roots
			}
			if in.EverythingHost != nil {
				c.EverythingHost = host
			}
			if in.EverythingPort != nil {
				c.EverythingPort = port
			}
			if in.EsPath != nil {
				c.EsPath = esPath
			}
		}); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		out := fileSettingsPayload()
		out["ok"] = true
		writeJSON(w, http.StatusOK, out)
	default:
		writeErr(w, http.StatusMethodNotAllowed, errors.New("不支持的请求方法"))
	}
}

func fileSearchChannels(ctx context.Context) map[string]any {
	s := &fileSearchService{}
	evOK := false
	evEndpoint := ""
	evErr := ""
	for _, ep := range s.everythingEndpointList() {
		if err := probeEverythingHTTP(ctx, ep, 700*time.Millisecond); err == nil {
			evOK = true
			evEndpoint = ep
			evErr = ""
			break
		} else {
			evErr = err.Error()
		}
	}
	if evErr == "" && !evOK {
		evErr = "没有可用的 Everything HTTP 端口"
	}
	cfg := loadConfig()
	esPath := resolveEsPath(cfg)
	return map[string]any{
		"everything": map[string]any{"available": evOK, "endpoint": evEndpoint, "error": evErr},
		"bundled":    bundledEverythingInfo(),
		"es":         map[string]any{"available": esPath != "", "path": esPath},
		"roots":      normalizeSearchRoots(cfg.FileSearchRoots),
	}
}

func handleFileSettingsTest(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	if err := hostOnlyRequest(r); err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	var in struct {
		Query string `json:"query"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	channels := fileSearchChannels(ctx)
	payload := map[string]any{"ok": true, "channels": channels}
	q := strings.TrimSpace(in.Query)
	if len(q) > 512 || strings.ContainsAny(q, "\x00\r\n") {
		writeErr(w, http.StatusBadRequest, errors.New("搜索关键词过长或包含控制字符"))
		return
	}
	if q != "" {
		results, source, err := searchFilesWithSource(ctx, q, FileKindAny, 20)
		if err != nil {
			payload["ok"] = false
			payload["error"] = err.Error()
		} else {
			payload["source"] = source
			payload["results"] = results
		}
	}
	writeJSON(w, http.StatusOK, payload)
}
