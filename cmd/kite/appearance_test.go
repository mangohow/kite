package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

func TestAppearanceAPIAndPersistence(t *testing.T) {
	setupPluginTestEnv(t)
	oldWin := launcherWindow
	launcherWindow = nil
	t.Cleanup(func() { launcherWindow = oldWin })
	mux := http.NewServeMux()
	registerAppearanceRoutes(mux)

	// 默认值
	code, out := doJSON(t, mux, http.MethodGet, "/api/appearance", "", nil)
	if code != 200 || out["opacity"] != float64(1) || out["wallpaper"] != "" {
		t.Fatalf("default appearance = %d %v", code, out)
	}
	if _, has := out["customUrl"]; has {
		t.Fatalf("unexpected customUrl by default: %v", out)
	}

	// 设置不透明度 + 预设壁纸
	code, out = doJSON(t, mux, http.MethodPost, "/api/appearance", "", map[string]any{"opacity": 0.62, "wallpaper": "aurora"})
	if code != 200 || out["opacity"] != 0.62 || out["wallpaper"] != "aurora" {
		t.Fatalf("set appearance = %d %v", code, out)
	}
	cfg := loadConfig()
	if cfg.LauncherOpacity != 0.62 || cfg.LauncherWallpaper != "aurora" {
		t.Fatalf("config not persisted: %+v", cfg)
	}
	raw, _ := os.ReadFile(cfgPath)
	var rawMap map[string]any
	if err := json.Unmarshal(raw, &rawMap); err != nil || rawMap["launcherOpacity"] != 0.62 || rawMap["launcherWallpaper"] != "aurora" {
		t.Fatalf("config.json missing appearance fields: %s", raw)
	}
	// GET 回读
	code, out = doJSON(t, mux, http.MethodGet, "/api/appearance", "", nil)
	if code != 200 || out["opacity"] != 0.62 || out["wallpaper"] != "aurora" {
		t.Fatalf("reload appearance = %d %v", code, out)
	}
	// 只更新不透明度，不应改动壁纸
	code, out = doJSON(t, mux, http.MethodPost, "/api/appearance", "", map[string]any{"opacity": 0.85})
	if code != 200 || out["opacity"] != 0.85 || out["wallpaper"] != "aurora" {
		t.Fatalf("partial update = %d %v", code, out)
	}

	// 非法不透明度 / 壁纸
	for _, body := range []map[string]any{
		{"opacity": 0.2},
		{"opacity": 1.2},
		{"opacity": -1},
		{"wallpaper": "nope"},
		{"wallpaper": "custom"},
		{"wallpaperData": "data:text/plain;base64,aGVsbG8="},
		{"wallpaperData": "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("not a png"))},
		{"wallpaperData": "data:image/png;base64,@@@"},
	} {
		if code, _ := doJSON(t, mux, http.MethodPost, "/api/appearance", "", body); code != 400 {
			t.Errorf("body %v: code = %d, want 400", body, code)
		}
	}
	// 失败请求不应改变已保存的设置
	if cfg := loadConfig(); cfg.LauncherOpacity != 0.85 || cfg.LauncherWallpaper != "aurora" {
		t.Fatalf("invalid request mutated config: %+v", cfg)
	}

	// 自定义壁纸：上传 data URL，落盘到独立文件
	code, out = doJSON(t, mux, http.MethodPost, "/api/appearance", "", map[string]any{
		"wallpaper": "custom", "wallpaperData": "data:image/png;base64," + tinyPNG,
	})
	if code != 200 || out["wallpaper"] != "custom" {
		t.Fatalf("custom wallpaper = %d %v", code, out)
	}
	cu, _ := out["customUrl"].(string)
	if !strings.HasPrefix(cu, "data:image/png;base64,") || !strings.Contains(cu, tinyPNG[:20]) {
		t.Fatalf("customUrl unexpected: %q", cu)
	}
	if _, err := os.Stat(launcherWallpaperFile()); err != nil {
		t.Fatalf("wallpaper file missing: %v", err)
	}
	raw, _ = os.ReadFile(cfgPath)
	if strings.Contains(string(raw), tinyPNG) {
		t.Fatalf("wallpaper bytes should not be stored in config.json")
	}
	// GET 也返回 customUrl，且 wallpaper 为 custom
	code, out = doJSON(t, mux, http.MethodGet, "/api/appearance", "", nil)
	if code != 200 || out["wallpaper"] != "custom" || !strings.HasPrefix(out["customUrl"].(string), "data:image/png;base64,") {
		t.Fatalf("GET custom wallpaper = %d %v", code, out)
	}
	// 仅传 wallpaperData 自动切到 custom
	code, out = doJSON(t, mux, http.MethodPost, "/api/appearance", "", map[string]any{
		"wallpaperData": "data:image/png;base64," + tinyPNG,
	})
	if code != 200 || out["wallpaper"] != "custom" {
		t.Fatalf("upload only = %d %v", code, out)
	}
	// 重置为默认：opacity 1 / wallpaper ""，自定义文件仍保留但不再启用
	code, out = doJSON(t, mux, http.MethodPost, "/api/appearance", "", map[string]any{"opacity": 1, "wallpaper": ""})
	if code != 200 || out["opacity"] != float64(1) || out["wallpaper"] != "" {
		t.Fatalf("reset = %d %v", code, out)
	}
	if _, ok := out["customUrl"]; !ok {
		t.Fatalf("customUrl should still be returned for thumbnail while file exists: %v", out)
	}
	// 删除文件后请求 custom 应被拒绝
	if err := os.Remove(launcherWallpaperFile()); err != nil {
		t.Fatal(err)
	}
	if code, _ := doJSON(t, mux, http.MethodPost, "/api/appearance", "", map[string]any{"wallpaper": "custom"}); code != 400 {
		t.Fatalf("custom without file: code = %d, want 400", code)
	}

	// 初始化与 Launcher.Appearance 绑定
	if _, err := updateConfig(func(c *AppConfig) { c.LauncherOpacity = 0.7; c.LauncherWallpaper = "dusk" }); err != nil {
		t.Fatal(err)
	}
	op, bg := launcherAppearanceInit()
	if op != 0.7 || !strings.Contains(bg, "#0b1120") {
		t.Fatalf("launcherAppearanceInit = %v %q", op, bg)
	}
	var data map[string]any
	rawStr := (Launcher{}).Appearance()
	if err := json.Unmarshal([]byte(rawStr), &data); err != nil || data["opacity"] != 0.7 || data["wallpaper"] != "dusk" {
		t.Fatalf("Launcher.Appearance = %q (%v)", rawStr, err)
	}
	// 恢复默认时背景色也回到默认
	if _, err := updateConfig(func(c *AppConfig) { c.LauncherOpacity = 0; c.LauncherWallpaper = "" }); err != nil {
		t.Fatal(err)
	}
	op, bg = launcherAppearanceInit()
	if op != 1 || !strings.Contains(bg, "#101217") || strings.Contains(bg, "#0b1120") {
		t.Fatalf("default launcherAppearanceInit = %v %q", op, bg)
	}
	if code, _ := doJSON(t, mux, http.MethodPut, "/api/appearance", "", nil); code != 405 {
		t.Fatalf("unsupported method code = %d", code)
	}
	_ = httptest.NewRecorder()
}

func TestAppearanceThemeBlurDimLanguage(t *testing.T) {
	setupPluginTestEnv(t)
	oldWin := launcherWindow
	launcherWindow = nil
	t.Cleanup(func() { launcherWindow = oldWin })
	mux := http.NewServeMux()
	registerAppearanceRoutes(mux)

	code, out := doJSON(t, mux, http.MethodGet, "/api/appearance", "", nil)
	if code != 200 || out["theme"] != "auto" || out["blur"] != float64(0) || out["dim"] != 0.44 || out["language"] != "zh-CN" {
		t.Fatalf("defaults = %d %v", code, out)
	}

	// 设置主题 / 模糊 / 压暗（显式 0）/ 语言
	code, out = doJSON(t, mux, http.MethodPost, "/api/appearance", "", map[string]any{
		"theme": "dark", "blur": 14, "dim": 0.0, "language": "en",
	})
	if code != 200 || out["theme"] != "dark" || out["blur"] != float64(14) || out["dim"] != float64(0) || out["language"] != "en" {
		t.Fatalf("set extended appearance = %d %v", code, out)
	}
	cfg := loadConfig()
	if cfg.LauncherTheme != "dark" || cfg.LauncherWallpaperBlur != 14 || cfg.LauncherWallpaperDim == nil || *cfg.LauncherWallpaperDim != 0 || cfg.LauncherLanguage != "en" {
		t.Fatalf("extended appearance not persisted: %+v", cfg)
	}

	// 部分更新不影响其它字段；显式 0 能保存（不会被默认值覆盖）
	code, out = doJSON(t, mux, http.MethodPost, "/api/appearance", "", map[string]any{"theme": "light", "blur": 0})
	if code != 200 || out["theme"] != "light" || out["blur"] != float64(0) || out["dim"] != float64(0) || out["language"] != "en" {
		t.Fatalf("partial extended update = %d %v", code, out)
	}
	// 重新加载后仍保留
	code, out = doJSON(t, mux, http.MethodGet, "/api/appearance", "", nil)
	if code != 200 || out["theme"] != "light" || out["language"] != "en" || out["dim"] != float64(0) {
		t.Fatalf("reload extended = %d %v", code, out)
	}
	// auto 归一化
	code, out = doJSON(t, mux, http.MethodPost, "/api/appearance", "", map[string]any{"theme": "auto"})
	if code != 200 || out["theme"] != "auto" || loadConfig().LauncherTheme != "" {
		t.Fatalf("theme auto = %d %v cfg=%+v", code, out, loadConfig())
	}

	// 非法值：400 且不修改配置
	bad := []map[string]any{
		{"theme": "neon"},
		{"blur": -1},
		{"blur": 25},
		{"dim": -0.01},
		{"dim": 0.81},
		{"language": "fr-FR"},
		{"language": ""},
	}
	for _, body := range bad {
		if code, _ := doJSON(t, mux, http.MethodPost, "/api/appearance", "", body); code != 400 {
			t.Errorf("body %v: code=%d, want 400", body, code)
		}
	}
	if cfg := loadConfig(); cfg.LauncherTheme != "" || cfg.LauncherLanguage != "en" {
		t.Fatalf("invalid requests mutated config: %+v", cfg)
	}
}
