package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// 启动器外观设置：窗口不透明度 + 壁纸（预设 / 自定义图片）。
// 设置页通过 /api/appearance（宿主 token）读写；启动器前端通过 Launcher.Appearance 读取，
// 变更时宿主直接调用 launcherWindow.SetOpacity 并用页面 Eval 实时刷新壁纸。

const (
	minLauncherOpacity      = 0.30
	maxWallpaperBytes       = 8 << 20
	maxWallpaperBlur        = 24.0
	maxWallpaperDim         = 0.80
	defaultWallpaperDim     = 0.44
	defaultLauncherLanguage = "zh-CN"
)

var launcherWallpapers = map[string]bool{
	"": true, "aurora": true, "dusk": true, "ocean": true,
	"mint": true, "ember": true, "night": true, "custom": true,
}

func registerAppearanceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/appearance", handleAppearance)
}

// normalizeLauncherOpacity 归一化不透明度：0 表示未设置（默认 1），限制在 30%–100%。
func normalizeLauncherOpacity(v float64) float64 {
	if v == 0 {
		return 1
	}
	if v < minLauncherOpacity {
		return minLauncherOpacity
	}
	if v > 1 {
		return 1
	}
	return math.Round(v*100) / 100
}

// normalizeLauncherTheme 归一化主题：light / dark，其余为 auto。
func normalizeLauncherTheme(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "light":
		return "light"
	case "dark":
		return "dark"
	default:
		return "auto"
	}
}

// normalizeWallpaperBlur 归一化壁纸模糊半径（0–24px）。
func normalizeWallpaperBlur(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > maxWallpaperBlur {
		return maxWallpaperBlur
	}
	return math.Round(v)
}

// normalizeWallpaperDim 归一化壁纸压暗强度（0–0.8，缺省 0.44）。
func normalizeWallpaperDim(v *float64) float64 {
	if v == nil || math.IsNaN(*v) {
		return defaultWallpaperDim
	}
	d := *v
	if d < 0 {
		return 0
	}
	if d > maxWallpaperDim {
		return maxWallpaperDim
	}
	return math.Round(d*100) / 100
}

// normalizeLauncherLanguage 归一化界面语言：en 或 zh-CN。
func normalizeLauncherLanguage(v string) string {
	if strings.EqualFold(strings.TrimSpace(v), "en") {
		return "en"
	}
	return defaultLauncherLanguage
}

func launcherWallpaperFile() string {
	return filepath.Join(configDir(), "launcher-wallpaper.bin")
}

func wallpapersMimeAllowed(mime string) bool {
	switch mime {
	case "image/png", "image/jpeg", "image/webp", "image/gif", "image/bmp":
		return true
	}
	return false
}

// readCustomWallpaperDataURL 读取已保存的自定义壁纸，返回 data URL（不存在或损坏返回空串）。
func readCustomWallpaperDataURL() string {
	data, err := os.ReadFile(launcherWallpaperFile())
	if err != nil || len(data) == 0 || len(data) > maxWallpaperBytes {
		return ""
	}
	mime := http.DetectContentType(data)
	if !wallpapersMimeAllowed(mime) {
		return ""
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
}

// launcherAppearancePayload 返回外观设置（供设置页、启动器前端与 API 共用）。
func launcherAppearancePayload() map[string]any {
	cfg := loadConfig()
	wp := strings.TrimSpace(cfg.LauncherWallpaper)
	if !launcherWallpapers[wp] {
		wp = ""
	}
	customURL := readCustomWallpaperDataURL()
	if wp == "custom" && customURL == "" {
		wp = ""
	}
	out := map[string]any{
		"opacity":   normalizeLauncherOpacity(cfg.LauncherOpacity),
		"wallpaper": wp,
		"theme":     normalizeLauncherTheme(cfg.LauncherTheme),
		"blur":      normalizeWallpaperBlur(cfg.LauncherWallpaperBlur),
		"dim":       normalizeWallpaperDim(cfg.LauncherWallpaperDim),
		"language":  normalizeLauncherLanguage(cfg.LauncherLanguage),
	}
	if customURL != "" {
		out["customUrl"] = customURL
	}
	return out
}

// decodeWallpaperDataURL 解析并校验 data:image/...;base64 图片数据。
func decodeWallpaperDataURL(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "data:") {
		return nil, errors.New("壁纸数据格式无效")
	}
	comma := strings.IndexByte(raw, ',')
	if comma < 0 || !strings.HasSuffix(raw[:comma], ";base64") {
		return nil, errors.New("壁纸数据格式无效")
	}
	declared := strings.TrimSuffix(strings.TrimPrefix(raw[:comma], "data:"), ";base64")
	if !wallpapersMimeAllowed(declared) {
		return nil, errors.New("壁纸仅支持 PNG / JPEG / WebP / GIF / BMP 图片")
	}
	b64 := raw[comma+1:]
	if len(b64) > maxWallpaperBytes/3*4+4096 {
		return nil, fmt.Errorf("壁纸图片过大（上限 %d MB）", maxWallpaperBytes>>20)
	}
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, errors.New("壁纸图片数据损坏")
	}
	if len(data) == 0 {
		return nil, errors.New("壁纸图片为空")
	}
	if len(data) > maxWallpaperBytes {
		return nil, fmt.Errorf("壁纸图片过大（上限 %d MB）", maxWallpaperBytes>>20)
	}
	if !wallpapersMimeAllowed(http.DetectContentType(data)) {
		return nil, errors.New("文件内容不是有效的图片")
	}
	return data, nil
}

func writeLauncherWallpaper(data []byte) error {
	dir := configDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := launcherWallpaperFile() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, launcherWallpaperFile())
}

func handleAppearance(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, launcherAppearancePayload())
	case http.MethodPost:
		var in struct {
			Opacity       *float64 `json:"opacity"`
			Wallpaper     *string  `json:"wallpaper"`
			WallpaperData string   `json:"wallpaperData"`
			Theme         *string  `json:"theme"`
			Blur          *float64 `json:"blur"`
			Dim           *float64 `json:"dim"`
			Language      *string  `json:"language"`
		}
		if err := decodeBody(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		// 1) 校验所有输入（校验通过后再写文件 / 配置，避免半更新）
		var pendingImage []byte
		if strings.TrimSpace(in.WallpaperData) != "" {
			data, err := decodeWallpaperDataURL(in.WallpaperData)
			if err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			pendingImage = data
		}
		var opacity *float64
		if in.Opacity != nil {
			v := *in.Opacity
			if math.IsNaN(v) || v < minLauncherOpacity || v > 1 {
				writeErr(w, http.StatusBadRequest, fmt.Errorf("不透明度需在 %d%% 到 100%% 之间", int(minLauncherOpacity*100)))
				return
			}
			norm := math.Round(v*100) / 100
			opacity = &norm
		}
		var wallpaper *string
		if in.Wallpaper != nil {
			wp := strings.TrimSpace(*in.Wallpaper)
			if !launcherWallpapers[wp] {
				writeErr(w, http.StatusBadRequest, errors.New("未知的壁纸选项"))
				return
			}
			if wp == "custom" && len(pendingImage) == 0 && readCustomWallpaperDataURL() == "" {
				writeErr(w, http.StatusBadRequest, errors.New("请先选择一张自定义壁纸图片"))
				return
			}
			wallpaper = &wp
		}
		if len(pendingImage) > 0 {
			if wallpaper == nil {
				custom := "custom"
				wallpaper = &custom
			}
		}

		var theme *string
		if in.Theme != nil {
			rawTheme := strings.ToLower(strings.TrimSpace(*in.Theme))
			if rawTheme != "" && rawTheme != "auto" && rawTheme != "light" && rawTheme != "dark" {
				writeErr(w, http.StatusBadRequest, errors.New("主题仅支持 auto / light / dark"))
				return
			}
			t := normalizeLauncherTheme(rawTheme)
			theme = &t
		}
		var blur *float64
		if in.Blur != nil {
			v := *in.Blur
			if math.IsNaN(v) || v < 0 || v > maxWallpaperBlur {
				writeErr(w, http.StatusBadRequest, fmt.Errorf("壁纸模糊度需在 0 到 %d 像素之间", int(maxWallpaperBlur)))
				return
			}
			n := normalizeWallpaperBlur(v)
			blur = &n
		}
		var dim *float64
		if in.Dim != nil {
			v := *in.Dim
			if math.IsNaN(v) || v < 0 || v > maxWallpaperDim {
				writeErr(w, http.StatusBadRequest, fmt.Errorf("壁纸压暗强度需在 0%% 到 %d%% 之间", int(maxWallpaperDim*100)))
				return
			}
			n := normalizeWallpaperDim(in.Dim)
			dim = &n
		}
		var language *string
		if in.Language != nil {
			raw := strings.TrimSpace(*in.Language)
			if raw != "zh-CN" && raw != "en" {
				writeErr(w, http.StatusBadRequest, errors.New("语言仅支持 zh-CN 或 en"))
				return
			}
			language = &raw
		}

		// 2) 落盘（自定义图片 + 配置）
		if len(pendingImage) > 0 {
			if err := writeLauncherWallpaper(pendingImage); err != nil {
				writeErr(w, http.StatusInternalServerError, fmt.Errorf("保存壁纸失败：%w", err))
				return
			}
		}
		if _, err := updateConfig(func(c *AppConfig) {
			if opacity != nil {
				c.LauncherOpacity = *opacity
			}
			if wallpaper != nil {
				c.LauncherWallpaper = *wallpaper
			}
			if theme != nil {
				if *theme == "auto" {
					c.LauncherTheme = ""
				} else {
					c.LauncherTheme = *theme
				}
			}
			if blur != nil {
				c.LauncherWallpaperBlur = *blur
			}
			if dim != nil {
				v := *dim
				c.LauncherWallpaperDim = &v
			}
			if language != nil {
				c.LauncherLanguage = *language
			}
		}); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		applyLauncherAppearance()
		writeJSON(w, http.StatusOK, launcherAppearancePayload())
	default:
		writeErr(w, http.StatusMethodNotAllowed, errors.New("不支持的请求方法"))
	}
}

// applyLauncherAppearance 把当前外观设置应用到运行中的启动器窗口（不透明度 + 页面壁纸）。
func applyLauncherAppearance() {
	if launcherWindow == nil || launcherWindow.IsDestroyed() {
		return
	}
	cfg := loadConfig()
	launcherWindow.SetOpacity(normalizeLauncherOpacity(cfg.LauncherOpacity))
	if pg := launcherWindow.Page(); pg != nil {
		if b, err := json.Marshal(launcherAppearancePayload()); err == nil {
			_, _ = pg.Eval("window.__kiteApplyAppearance && window.__kiteApplyAppearance(" + string(b) + ")")
		}
	}
}

// launcherAppearanceInit 返回创建启动器窗口时的初始外观（不透明度 + 背景色）。
func launcherAppearanceInit() (opacity float64, backgroundColor string) {
	cfg := loadConfig()
	opacity = normalizeLauncherOpacity(cfg.LauncherOpacity)
	backgroundColor = "light-dark(#f7f8fb, #101217)"
	if strings.TrimSpace(cfg.LauncherWallpaper) != "" {
		backgroundColor = "light-dark(#101217, #0b1120)"
	}
	switch normalizeLauncherTheme(cfg.LauncherTheme) {
	case "light":
		backgroundColor = "#f7f8fb"
	case "dark":
		backgroundColor = "#101217"
		if strings.TrimSpace(cfg.LauncherWallpaper) != "" {
			backgroundColor = "#0b1120"
		}
	}
	return opacity, backgroundColor
}
