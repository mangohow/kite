package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
)

// setupPluginTestEnv 隔离配置目录、插件目录与全局插件状态，测试结束后恢复。
func setupPluginTestEnv(t *testing.T) string {
	t.Helper()
	oldDir, oldCfg, oldPlugins := configDirOverride, cfgPath, pluginsDir
	oldToken, oldTokens, oldList, oldDisabled := apiToken, pluginTokens, pluginList, disabledPlugins
	oldHeadless := headlessMode
	configDirOverride = t.TempDir()
	initConfig()
	pluginsDir = filepath.Join(configDirOverride, "plugins")
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	apiToken = "host-token"
	pluginTokens = map[string]string{}
	pluginList = nil
	disabledPlugins = map[string]bool{}
	headlessMode = false
	pluginIconMu.Lock()
	pluginIconCache = map[string]pluginIconCacheEntry{}
	pluginIconMu.Unlock()
	t.Cleanup(func() {
		stopScheduler()
		closeAllPluginDBs()
		closeHostDB()
		resetCommandSubsystemForTest()
		configDirOverride, cfgPath, pluginsDir = oldDir, oldCfg, oldPlugins
		apiToken, pluginTokens, pluginList, disabledPlugins = oldToken, oldTokens, oldList, oldDisabled
		headlessMode = oldHeadless
	})
	return configDirOverride
}

// withToken 为请求加上 token 头。
func withToken(r *http.Request, tok string) *http.Request {
	r.Header.Set("X-Kite-Token", tok)
	return r
}

func doJSON(t *testing.T, mux *http.ServeMux, method, path, token string, body any) (int, map[string]any) {
	t.Helper()
	var r *http.Request
	if body != nil {
		b, _ := json.Marshal(body)
		r = httptest.NewRequest(method, path, strings.NewReader(string(b)))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, path, nil)
	}
	if token != "" {
		r.Header.Set("X-Kite-Token", token)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func writePluginFile(t *testing.T, id, rel string, data []byte) {
	t.Helper()
	full := filepath.Join(pluginsDir, id, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPluginIconDataURL(t *testing.T) {
	setupPluginTestEnv(t)
	writePluginFile(t, "demo", "icon.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="10"/></svg>`))
	writePluginFile(t, "demo", "pic.png", []byte{0x89, 'P', 'N', 'G', 1, 2, 3})
	writePluginFile(t, "demo", "notes.txt", []byte("not an image"))
	writePluginFile(t, "demo", "huge.svg", []byte(strings.Repeat("a", 129<<10)))
	writePluginFile(t, "other", "secret.svg", []byte("<svg/>"))

	get := func(icon string) string { return pluginIconDataURL(PluginManifest{ID: "demo", Icon: icon}) }

	if got := get("icon.svg"); !strings.HasPrefix(got, "data:image/svg+xml;base64,") {
		t.Fatalf("svg icon = %q", got)
	}
	if got := get("pic.png"); !strings.HasPrefix(got, "data:image/png;base64,") {
		t.Fatalf("png icon = %q", got)
	}
	for _, bad := range []string{
		"", "notes.txt", "huge.svg", "missing.svg",
		"../other/secret.svg", "sub/../../other/secret.svg",
		"/etc/icon.svg", `C:\Windows\icon.svg`, "icon",
	} {
		if got := get(bad); got != "" {
			t.Errorf("icon %q should be rejected, got %q", bad, got[:min(len(got), 40)])
		}
	}
	// 子目录里的图标允许
	writePluginFile(t, "demo", "assets/logo.svg", []byte("<svg/>"))
	if got := get("assets/logo.svg"); !strings.HasPrefix(got, "data:image/svg+xml;base64,") {
		t.Errorf("nested icon rejected: %q", got)
	}
}

func TestPluginSettingsFlow(t *testing.T) {
	dir := setupPluginTestEnv(t)
	demo := PluginManifest{
		ID: "demo", Name: "Demo", Version: "1.0.0",
		Permissions: []string{"mysql", "clipboard", "plugin"},
		Settings: []PluginSetting{
			{Key: "region", Label: "区域", Type: "string", Default: "cn"},
			{Key: "limit", Label: "上限", Type: "number", Default: float64(50)},
			{Key: "autoRun", Label: "自动执行", Type: "boolean", Default: false},
			{Key: "mode", Label: "模式", Type: "select", Default: "fast", Options: []SettingOption{{Label: "快速", Value: "fast"}, {Label: "完整", Value: "full"}}},
			{Key: "notes", Label: "备注", Type: "text"},
			{Key: "token", Label: "密钥", Type: "password"},
		},
	}
	pluginList = []PluginManifest{demo}
	pluginTokens = map[string]string{"demo": "demo-token"}

	mux := http.NewServeMux()
	registerPluginSettingsRoutes(mux)

	// 宿主读取：返回默认值与 schema，不泄露任何密钥
	code, out := doJSON(t, mux, http.MethodGet, "/api/plugins/settings?id=demo", "host-token", nil)
	if code != 200 {
		t.Fatalf("GET host settings: %d %v", code, out)
	}
	vals, _ := out["values"].(map[string]any)
	if vals["region"] != "cn" || vals["limit"] != float64(50) || vals["autoRun"] != false || vals["mode"] != "fast" {
		t.Fatalf("defaults wrong: %v", vals)
	}
	if _, ok := vals["token"]; !ok || vals["token"] != "" {
		t.Fatalf("password field should be masked: %v", vals)
	}
	if schema, _ := out["schema"].([]any); len(schema) != 6 {
		t.Fatalf("schema len = %d", len(schema))
	}
	if ss, _ := out["secretsSet"].([]any); len(ss) != 0 {
		t.Fatalf("secretsSet should be empty: %v", ss)
	}

	// 保存：包括密码
	code, out = doJSON(t, mux, http.MethodPost, "/api/plugins/settings", "host-token", map[string]any{
		"id": "demo",
		"values": map[string]any{
			"region": "us", "limit": float64(80), "autoRun": true, "mode": "full", "notes": "hello", "token": "super-secret-token",
		},
	})
	if code != 200 || out["ok"] != true {
		t.Fatalf("save: %d %v", code, out)
	}
	vals, _ = out["values"].(map[string]any)
	if vals["token"] != "" {
		t.Fatalf("save response leaks password: %v", vals)
	}
	if ss, _ := out["secretsSet"].([]any); len(ss) != 1 || ss[0] != "token" {
		t.Fatalf("secretsSet after save = %v", ss)
	}

	// 磁盘上不能出现明文密码
	raw, err := os.ReadFile(filepath.Join(dir, "plugin-data", "demo", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "super-secret-token") {
		t.Fatalf("password saved in plaintext: %s", raw)
	}
	if !strings.Contains(string(raw), secretPrefix) {
		t.Fatalf("password not encrypted with prefix: %s", raw)
	}

	// 插件侧读取自己的设置：拿到解密后的完整值
	code, out = doJSON(t, mux, http.MethodGet, "/api/plugin/settings", "demo-token", nil)
	if code != 200 {
		t.Fatalf("plugin self settings: %d %v", code, out)
	}
	self, _ := out["settings"].(map[string]any)
	if self["token"] != "super-secret-token" || self["region"] != "us" || self["limit"] != float64(80) || self["autoRun"] != true || self["mode"] != "full" {
		t.Fatalf("plugin settings mismatch: %v", self)
	}
	// 宿主 token 调用插件自接口应被拒绝（明确提示）
	code, out = doJSON(t, mux, http.MethodGet, "/api/plugin/settings", "host-token", nil)
	if code != 400 || !strings.Contains(out["error"].(string), "/api/plugins/settings") {
		t.Fatalf("host token on self endpoint: %d %v", code, out)
	}

	// 留空保存密码 → 保持原密码；其他字段更新
	code, out = doJSON(t, mux, http.MethodPost, "/api/plugins/settings", "host-token", map[string]any{
		"id": "demo", "values": map[string]any{"token": "", "region": "eu"},
	})
	if code != 200 {
		t.Fatalf("update with blank password: %d %v", code, out)
	}
	_, out = doJSON(t, mux, http.MethodGet, "/api/plugin/settings", "demo-token", nil)
	self, _ = out["settings"].(map[string]any)
	if self["token"] != "super-secret-token" || self["region"] != "eu" {
		t.Fatalf("blank password should keep old secret: %v", self)
	}

	// 校验失败路径
	cases := []struct {
		values map[string]any
		want   string
	}{
		{map[string]any{"unknown": "x"}, "未知的设置项"},
		{map[string]any{"limit": "not-a-number"}, "需要数字"},
		{map[string]any{"autoRun": "yes"}, "true / false"},
		{map[string]any{"mode": "turbo"}, "不在可选项"},
		{map[string]any{"region": float64(1)}, "需要字符串"},
	}
	for _, c := range cases {
		code, out = doJSON(t, mux, http.MethodPost, "/api/plugins/settings", "host-token", map[string]any{"id": "demo", "values": c.values})
		if code != 400 || !strings.Contains(out["error"].(string), c.want) {
			t.Errorf("values %v: code=%d out=%v, want error %q", c.values, code, out, c.want)
		}
	}

	// 权限说明：新增的通用 scope 都有中文标题与说明
	for _, scope := range []string{"clipboard", "notification", "shell", "dialog"} {
		info := permissionInfo(scope)
		if info.Title == "" || info.Title == "接口 "+scope || info.Desc == "" {
			t.Errorf("scope %s missing Chinese permission info: %+v", scope, info)
		}
	}

	// 权限闸门：未授权的插件不能读自己的设置
	if err := authorizeAPI(withToken(httptest.NewRequest(http.MethodGet, "/api/plugin/settings", nil), "demo-token")); err == nil {
		t.Fatal("pending consent should block plugin settings")
	}
	if _, err := updateConfig(func(c *AppConfig) {
		c.ApprovedPlugins = map[string]string{"demo": permissionSig(demo.Permissions)}
	}); err != nil {
		t.Fatal(err)
	}
	// 已授权：/api/plugin/settings 隐式允许；声明的 clipboard 允许；未声明的 notification 拒绝
	if err := authorizeAPI(withToken(httptest.NewRequest(http.MethodGet, "/api/plugin/settings", nil), "demo-token")); err != nil {
		t.Fatalf("approved plugin should read own settings: %v", err)
	}
	if err := authorizeAPI(withToken(httptest.NewRequest(http.MethodGet, "/api/clipboard", nil), "demo-token")); err != nil {
		t.Fatalf("declared clipboard scope should pass: %v", err)
	}
	if err := authorizeAPI(withToken(httptest.NewRequest(http.MethodPost, "/api/notification", nil), "demo-token")); err == nil || !strings.Contains(err.Error(), "notification") {
		t.Fatalf("undeclared notification scope should fail, got %v", err)
	}
}

func TestPluginGenericAPIs(t *testing.T) {
	setupPluginTestEnv(t)

	orgRead, orgWrite, orgNotify, orgOpen, orgDialog := clipboardReadFunc, clipboardWriteFunc, notifyShowFunc, openExternalFunc, dialogOpenFunc
	t.Cleanup(func() {
		clipboardReadFunc, clipboardWriteFunc, notifyShowFunc, openExternalFunc, dialogOpenFunc = orgRead, orgWrite, orgNotify, orgOpen, orgDialog
	})

	var clip string
	clipboardReadFunc = func() string { return clip }
	clipboardWriteFunc = func(s string) { clip = s }
	var notified mygo.NotificationOptions
	notifyShowFunc = func(o mygo.NotificationOptions) error {
		notified = o
		return nil
	}
	var opened string
	openExternalFunc = func(u string) error {
		opened = u
		return nil
	}
	var dialogOpts mygo.OpenDialogOptions
	dialogOpenFunc = func(o mygo.OpenDialogOptions) ([]string, error) {
		dialogOpts = o
		return []string{"/tmp/a.txt", "/tmp/b.txt"}, nil
	}

	mux := http.NewServeMux()
	registerGenericRoutes(mux)

	// 剪贴板写 → 读
	code, out := doJSON(t, mux, http.MethodPost, "/api/clipboard", "", map[string]any{"text": "hello 剪贴板"})
	if code != 200 || out["ok"] != true || clip != "hello 剪贴板" {
		t.Fatalf("clipboard write: %d %v clip=%q", code, out, clip)
	}
	code, out = doJSON(t, mux, http.MethodGet, "/api/clipboard", "", nil)
	if code != 200 || out["text"] != "hello 剪贴板" {
		t.Fatalf("clipboard read: %d %v", code, out)
	}
	code, _ = doJSON(t, mux, http.MethodPost, "/api/clipboard", "", map[string]any{"text": strings.Repeat("x", 1<<20+1)})
	if code != 400 {
		t.Errorf("oversized clipboard write should fail: %d", code)
	}

	// 通知
	code, out = doJSON(t, mux, http.MethodPost, "/api/notification", "", map[string]any{"title": "  任务完成  ", "body": "notify body", "silent": true})
	if code != 200 || out["ok"] != true {
		t.Fatalf("notification: %d %v", code, out)
	}
	if notified.Title != "任务完成" || notified.Body != "notify body" || !notified.Silent {
		t.Fatalf("notification opts = %+v", notified)
	}
	code, out = doJSON(t, mux, http.MethodPost, "/api/notification", "", map[string]any{"title": "   "})
	if code != 400 || !strings.Contains(out["error"].(string), "标题") {
		t.Fatalf("blank title should fail: %d %v", code, out)
	}
	// 超长正文截断到 2000 字
	code, _ = doJSON(t, mux, http.MethodPost, "/api/notification", "", map[string]any{"title": "t", "body": strings.Repeat("字", 2500)})
	if n := len([]rune(notified.Body)); code != 200 || n != 2001 || !strings.HasSuffix(notified.Body, "…") {
		t.Errorf("long body should be truncated to 2000 + ellipsis: code=%d runes=%d", code, n)
	}

	// 打开外部链接：合法协议 + 拒绝危险协议
	for _, good := range []string{"https://kite.run/docs?x=1", "http://127.0.0.1:8080", "mailto:a@b.com"} {
		opened = ""
		code, out = doJSON(t, mux, http.MethodPost, "/api/shell/open-external", "", map[string]any{"url": good})
		if code != 200 || opened != good {
			t.Errorf("open %q: code=%d out=%v opened=%q", good, code, out, opened)
		}
	}
	for _, bad := range []string{"", "javascript:alert(1)", "file:///C:/Windows/System32/cmd.exe", "ftp://x", "not a url", "https://ok\r\ncalc"} {
		opened = ""
		code, out = doJSON(t, mux, http.MethodPost, "/api/shell/open-external", "", map[string]any{"url": bad})
		if code != 400 || opened != "" {
			t.Errorf("open %q should fail: code=%d out=%v opened=%q", bad, code, out, opened)
		}
	}

	// 文件选择框
	code, out = doJSON(t, mux, http.MethodPost, "/api/dialog/open", "", map[string]any{
		"title": "选择 SQL 文件", "multiple": true,
		"filters": []map[string]any{{"name": "SQL", "extensions": []string{".sql", "txt"}}},
	})
	if code != 200 {
		t.Fatalf("dialog open: %d %v", code, out)
	}
	paths, _ := out["paths"].([]any)
	if len(paths) != 2 || paths[0] != "/tmp/a.txt" {
		t.Fatalf("dialog paths = %v", paths)
	}
	if dialogOpts.Title != "选择 SQL 文件" || !dialogOpts.Multiple || len(dialogOpts.Filters) != 1 || len(dialogOpts.Filters[0].Extensions) != 2 {
		t.Fatalf("dialog opts = %+v", dialogOpts)
	}
	code, _ = doJSON(t, mux, http.MethodPost, "/api/dialog/open", "", map[string]any{
		"filters": []map[string]any{{"name": "bad", "extensions": []string{"a/b"}}},
	})
	if code != 400 {
		t.Errorf("bad extension should fail: %d", code)
	}

	// 无界面模式（--serve）下明确返回 503，而不是阻塞或 panic
	headlessMode = true
	for _, path := range []string{"/api/clipboard", "/api/notification", "/api/shell/open-external", "/api/dialog/open"} {
		method := http.MethodPost
		if path == "/api/clipboard" {
			method = http.MethodGet
		}
		code, out = doJSON(t, mux, method, path, "", map[string]any{"title": "t", "url": "https://x"})
		if code != 503 || !strings.Contains(out["error"].(string), "--serve") {
			t.Errorf("headless %s: code=%d out=%v", path, code, out)
		}
	}
}

func TestManifestVersionAndIconInCommands(t *testing.T) {
	setupPluginTestEnv(t)
	writePluginFile(t, "good", "icon.svg", []byte("<svg/>"))
	pluginList = []PluginManifest{
		{
			ID: "good", Name: "Good", Version: "1.0.0", Icon: "icon.svg", Homepage: "https://example.com/good",
			MinAppVersion: "0.1.0",
			Commands:      []PluginCommand{{ID: "open", Title: "Good", Keywords: "good"}},
		},
		{
			ID: "future", Name: "Future", Version: "2.0.0", MinAppVersion: "99.0.0",
			Permissions: []string{"clipboard"},
			Commands:    []PluginCommand{{ID: "open", Title: "Future", Keywords: "future"}},
		},
	}
	pluginTokens = map[string]string{"good": "good-token", "future": "future-token"}

	cmds := pluginCommands()
	if len(cmds) != 1 || cmds[0].ID != "plugin:good:open" {
		t.Fatalf("commands = %+v", cmds)
	}
	if !strings.HasPrefix(cmds[0].IconURL, "data:image/svg+xml;base64,") {
		t.Fatalf("command iconUrl = %q", cmds[0].IconURL)
	}

	// 不兼容插件：打开时给出明确原因
	p, consent, msg := openOrConsentPlugin("future")
	if p != nil || consent || !strings.Contains(msg, "99.0.0") {
		t.Fatalf("incompatible plugin should be refused: p=%v consent=%v msg=%q", p, consent, msg)
	}

	// 快照字段
	snap := pluginSnapshot()
	if len(snap) != 2 {
		t.Fatalf("snapshot len = %d", len(snap))
	}
	byID := map[string]map[string]any{}
	for _, s := range snap {
		byID[s["id"].(string)] = s
	}
	if byID["future"]["incompatible"] != true || byID["future"]["minAppVersion"] != "99.0.0" {
		t.Fatalf("future snapshot = %v", byID["future"])
	}
	if byID["good"]["incompatible"] != false || byID["good"]["homepage"] != "https://example.com/good" {
		t.Fatalf("good snapshot = %v", byID["good"])
	}
	if icon, _ := byID["good"]["icon"].(string); !strings.HasPrefix(icon, "data:image/svg+xml;base64,") {
		t.Fatalf("good snapshot icon = %q", icon)
	}
	if byID["good"]["icon"] == byID["future"]["icon"] {
		t.Fatal("icon values should not match")
	}
	if _, ok := byID["good"]["settings"]; !ok {
		t.Fatal("snapshot missing settings key")
	}
}
