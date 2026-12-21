package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
)

func TestCalcExpr(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"1+2*3", "7", true},
		{"(1+2)*3", "9", true},
		{"10/4", "2.5", true},
		{"-3+5", "2", true},
		{"2* 3.5", "7", true},
		{"7%4", "3", true},
		{"1/0", "", false},
		{"abc", "", false},
		{"2+", "", false},
		{"(1+2", "", false},
		{"12", "", false},
	}
	for _, c := range cases {
		got, ok := calcExpr(c.in)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("calcExpr(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestSplitCommand(t *testing.T) {
	got := splitCommand(`SET user:1 "hello world" EX 60`)
	want := []string{"SET", "user:1", "hello world", "EX", "60"}
	if len(got) != len(want) {
		t.Fatalf("splitCommand = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("splitCommand[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	if g := splitCommand(`HSET k f 'a b' c`); len(g) != 5 || g[3] != "a b" {
		t.Fatalf("single quotes not handled: %q", g)
	}
	if g := splitCommand("   \t "); len(g) != 0 {
		t.Fatalf("blank command should be empty: %q", g)
	}
}

func TestAppMatchesPinyin(t *testing.T) {
	e := toAppEntry(mygo.InstalledApp{ID: "wx", Name: "微信"})
	if e.pinyin != "weixin" || e.initials != "wx" {
		t.Fatalf("got pinyin=%q initials=%q, want weixin/wx", e.pinyin, e.initials)
	}
	for _, q := range []string{"微", "weixin", "wx", "weix"} {
		if !appMatches(e, q) {
			t.Errorf("appMatches(%q) = false", q)
		}
	}
	if appMatches(e, "qq") {
		t.Error("qq should not match 微信")
	}

	c := toAppEntry(mygo.InstalledApp{ID: "vsc", Name: "Visual Studio Code"})
	if !appMatches(c, "vsc") || !appMatches(c, "visualstudio") || !appMatches(c, "code") {
		t.Errorf("latin app match failed: pinyin=%q initials=%q", c.pinyin, c.initials)
	}
}

func TestKVStoreAndAuth(t *testing.T) {
	oldDir, oldCfg := configDirOverride, cfgPath
	configDirOverride = t.TempDir()
	initConfig()
	defer func() { configDirOverride, cfgPath = oldDir, oldCfg }()

	// demo 声明了 demo 权限，需要用户授权后才放行；bad 未声明权限，视为已授权。
	if _, err := updateConfig(func(c *AppConfig) {
		c.ApprovedPlugins = map[string]string{"demo": permissionSig([]string{"demo"})}
	}); err != nil {
		t.Fatal(err)
	}

	oldToken, oldTokens, oldList := apiToken, pluginTokens, pluginList
	apiToken = "host-token"
	pluginTokens = map[string]string{"demo": "demo-token", "bad": "bad-token"}
	pluginList = []PluginManifest{
		{ID: "demo", Permissions: []string{"demo"}},
		{ID: "bad"},
	}
	defer func() {
		apiToken, pluginTokens, pluginList = oldToken, oldTokens, oldList
	}()

	authReq := func(path, tok string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("X-Kite-Token", tok)
		return r
	}
	if err := authorizeAPI(authReq("/api/kv/x", "demo-token")); err != nil {
		t.Fatalf("kv should be allowed: %v", err)
	}
	if err := authorizeAPI(authReq("/api/kv/x", "bad-token")); err != nil {
		t.Fatalf("kv should be allowed for any plugin: %v", err)
	}
	if err := authorizeAPI(authReq("/api/demo/list", "demo-token")); err != nil {
		t.Fatalf("declared scope should be allowed: %v", err)
	}
	if err := authorizeAPI(authReq("/api/redis/scan", "demo-token")); err == nil {
		t.Fatal("undeclared scope should be rejected")
	}
	if err := authorizeAPI(authReq("/api/plugins", "demo-token")); err == nil {
		t.Fatal("host-only scope should be rejected for plugin token")
	}
	if err := authorizeAPI(authReq("/api/plugins", "host-token")); err != nil {
		t.Fatalf("host token should pass: %v", err)
	}
	if err := authorizeAPI(authReq("/api/kv/x", "nope")); err == nil {
		t.Fatal("unknown token should be rejected")
	}

	do := func(method, path, tok, body string) *httptest.ResponseRecorder {
		var rd io.Reader
		if body != "" {
			rd = strings.NewReader(body)
		}
		r := httptest.NewRequest(method, path, rd)
		r.Header.Set("X-Kite-Token", tok)
		w := httptest.NewRecorder()
		if path == "/api/kv" {
			handleKVList(w, r)
		} else {
			handleKVItem(w, r)
		}
		return w
	}

	if w := do(http.MethodPost, "/api/kv/theme", "demo-token", `{"value":{"dark":true}}`); w.Code != http.StatusOK {
		t.Fatalf("set kv: %d %s", w.Code, w.Body.String())
	}
	w := do(http.MethodGet, "/api/kv/theme", "demo-token", "")
	var got struct {
		Exists bool           `json:"exists"`
		Value  map[string]any `json:"value"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Exists || got.Value["dark"] != true {
		t.Fatalf("unexpected kv get: %s", w.Body.String())
	}
	if w := do(http.MethodGet, "/api/kv/theme", "bad-token", ""); !strings.Contains(w.Body.String(), `"exists":false`) {
		t.Fatalf("plugin data should be isolated: %s", w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(configDirOverride, "plugin-data", "demo", "kv.json")); err != nil {
		t.Fatalf("kv file should live in plugin data dir: %v", err)
	}
	if w := do(http.MethodGet, "/api/kv", "demo-token", ""); !strings.Contains(w.Body.String(), `"theme"`) {
		t.Fatalf("list keys: %s", w.Body.String())
	}
	if w := do(http.MethodDelete, "/api/kv/theme", "demo-token", ""); w.Code != http.StatusOK {
		t.Fatalf("delete kv: %d", w.Code)
	}
	if w := do(http.MethodGet, "/api/kv/theme", "demo-token", ""); !strings.Contains(w.Body.String(), `"exists":false`) {
		t.Fatalf("after delete: %s", w.Body.String())
	}
}

func TestVersionNewer(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"0.2.0", "0.1.0", true},
		{"0.2.0", "0.2.0", false},
		{"0.1.0", "0.2.0", false},
		{"0.10.0", "0.9.9", true},
		{"1.0.0-beta.1", "0.9.0", true},
		{"v", "", false},
	}
	for _, c := range cases {
		if got := versionNewer(c.a, c.b); got != c.want {
			t.Errorf("versionNewer(%q,%q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestBundledPluginSeedAndUpgrade(t *testing.T) {
	oldDir, oldPlugins := configDirOverride, pluginsDir
	configDirOverride = t.TempDir()
	pluginsDir = filepath.Join(configDirOverride, "plugins")
	t.Cleanup(func() {
		configDirOverride, pluginsDir = oldDir, oldPlugins
	})
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 首次运行：复制出厂插件并写入 .seeded 标记
	bootstrapBundledPlugins()
	if _, err := os.Stat(filepath.Join(pluginsDir, ".seeded")); err != nil {
		t.Fatalf("seed marker missing: %v", err)
	}
	for _, id := range []string{"mysql", "redis"} {
		raw, err := os.ReadFile(filepath.Join(pluginsDir, id, "plugin.json"))
		if err != nil || !strings.Contains(string(raw), `"id": "`+id+`"`) {
			t.Fatalf("bundled plugin %s not seeded: %v", id, err)
		}
	}

	// 模拟旧版插件：把已安装版本改低，升级应把目录恢复成内置版本
	p := filepath.Join(pluginsDir, "mysql", "plugin.json")
	raw, _ := os.ReadFile(p)
	old := strings.Replace(string(raw), `"version": "0.3.0"`, `"version": "0.2.0"`, 1)
	if old == string(raw) {
		t.Fatalf("unexpected bundled mysql version: %s", raw)
	}
	if err := os.WriteFile(p, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginsDir, "mysql", "app.js"), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := upgradeBundledPlugins(); len(got) != 1 || !strings.Contains(got[0], "mysql 0.2.0 -> 0.3.0") {
		t.Fatalf("upgrade result = %v", got)
	}
	raw, _ = os.ReadFile(p)
	if !strings.Contains(string(raw), `"version": "0.3.0"`) {
		t.Fatalf("mysql version not upgraded: %s", raw)
	}
	if b, _ := os.ReadFile(filepath.Join(pluginsDir, "mysql", "app.js")); len(b) < 100 {
		t.Fatalf("mysql files not refreshed: %q", b)
	}
	// 再次调用不应重复升级
	if got := upgradeBundledPlugins(); len(got) != 0 {
		t.Fatalf("second upgrade should be no-op: %v", got)
	}

	// 用户卸载了 redis → 升级不会把它装回来
	if err := os.RemoveAll(filepath.Join(pluginsDir, "redis")); err != nil {
		t.Fatal(err)
	}
	if got := upgradeBundledPlugins(); len(got) != 0 {
		t.Fatalf("removed plugin should not be reinstalled: %v", got)
	}
	if _, err := os.Stat(filepath.Join(pluginsDir, "redis")); !os.IsNotExist(err) {
		t.Fatalf("redis was reinstalled unexpectedly")
	}
}
