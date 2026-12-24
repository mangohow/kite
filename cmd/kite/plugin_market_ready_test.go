package main

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// 出厂插件（除内置文件搜索 file / dir 外）都必须能作为独立 zip 发布到插件市场：
// 目录自包含、清单完整、不依赖任何“仅内置插件可用”的逻辑，从市场安装 / 更新 / 回滚后照常工作。

var bundledMarketIDs = []string{"docker", "gitlab", "json-editor", "mysql", "notes", "redis"}

// zipEmbeddedPlugin 把内嵌的出厂插件目录打成与 marketbuild 等价的 zip（不含目录自身）。
func zipEmbeddedPlugin(t *testing.T, name string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	root := "plugins/" + name
	err := fs.WalkDir(bundledPlugins, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel := strings.TrimPrefix(p, root+"/")
		w, err := zw.Create(filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		b, err := bundledPlugins.ReadFile(p)
		if err != nil {
			return err
		}
		_, err = w.Write(b)
		return err
	})
	if err != nil {
		t.Fatalf("zip %s: %v", name, err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestBundledPluginsMarketReady(t *testing.T) {
	entries, err := bundledPlugins.ReadDir("plugins")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() {
			got[e.Name()] = true
		}
	}
	refRe := regexp.MustCompile(`(?:src|href)="([^"]+)"`)
	for _, id := range bundledMarketIDs {
		if !got[id] {
			t.Fatalf("missing bundled plugin %q", id)
		}
		raw, err := bundledPlugins.ReadFile("plugins/" + id + "/plugin.json")
		if err != nil {
			t.Fatalf("%s: plugin.json: %v", id, err)
		}
		var m PluginManifest
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("%s: bad plugin.json: %v", id, err)
		}
		if m.ID != id || m.Name == "" || m.Version == "" || m.Description == "" || m.Author == "" {
			t.Errorf("%s: manifest identity fields incomplete: %+v", id, m)
		}
		if len(m.Permissions) == 0 {
			t.Errorf("%s: market plugins should declare permissions explicitly", id)
		}
		if m.MinAppVersion == "" {
			t.Errorf("%s: missing minAppVersion (market entry needs a host compatibility floor)", id)
		} else if versionNewer(m.MinAppVersion, appVersion) {
			t.Errorf("%s: minAppVersion %s is newer than app %s", id, m.MinAppVersion, appVersion)
		}
		if m.Icon != "" {
			if _, err := bundledPlugins.ReadFile("plugins/" + id + "/" + m.Icon); err != nil {
				t.Errorf("%s: icon %q missing: %v", id, m.Icon, err)
			}
		}
		indexRaw, err := bundledPlugins.ReadFile("plugins/" + id + "/index.html")
		if err != nil {
			t.Fatalf("%s: index.html: %v", id, err)
		}
		index := string(indexRaw)
		// 入口页引用的本地脚本 / 样式 / 图片都必须随插件目录一起打包（不能引用外网 CDN）。
		for _, mm := range refRe.FindAllStringSubmatch(index, -1) {
			ref := mm[1]
			if strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") || strings.HasPrefix(ref, "//") {
				t.Errorf("%s: index.html references external resource %q (must be bundled offline)", id, ref)
				continue
			}
			ref = strings.SplitN(ref, "#", 2)[0]
			ref = strings.SplitN(ref, "?", 2)[0]
			if ref == "" {
				continue
			}
			if _, err := bundledPlugins.ReadFile("plugins/" + id + "/" + strings.TrimPrefix(ref, "./")); err != nil {
				t.Errorf("%s: index.html references missing local asset %q", id, ref)
			}
		}
		if _, err := bundledPlugins.ReadFile("plugins/" + id + "/app.js"); err != nil {
			// 页面也可能把逻辑内联在 index.html 之外的单文件里；至少要有可执行脚本资源。
			t.Errorf("%s: missing app.js: %v", id, err)
		}
		if _, err := bundledPlugins.ReadFile("plugins/" + id + "/.install.json"); err == nil {
			t.Errorf("%s: bundled source must not embed .install.json", id)
		}
	}
}

// TestBundledPluginsMarketInstallRoundTrip 模拟真实市场流程：
// 安装出厂插件 → 逐个卸载 → 刷新市场 → 从 zip 逐个安装（含 vendor 多级目录的 docker / json-editor）。
func TestBundledPluginsMarketInstallRoundTrip(t *testing.T) {
	setupPluginTestEnv(t)

	// 先按首次启动的方式播种全部出厂插件。
	if err := installBundledPlugins(); err != nil {
		t.Fatal(err)
	}
	loadPlugins()
	if n := len(pluginSnapshot()); n != len(bundledMarketIDs) {
		t.Fatalf("seeded plugins = %d, want %d", n, len(bundledMarketIDs))
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := updateConfig(func(c *AppConfig) {
		c.TrustedKeys = []string{base64.StdEncoding.EncodeToString(pub)}
	}); err != nil {
		t.Fatal(err)
	}

	files := map[string][]byte{}
	var registry []map[string]any
	for _, id := range bundledMarketIDs {
		raw, _ := bundledPlugins.ReadFile("plugins/" + id + "/plugin.json")
		var m PluginManifest
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		zipName := m.ID + "-" + m.Version + ".zip"
		data := zipEmbeddedPlugin(t, id)
		files[zipName] = data
		sum := sha256.Sum256(data)
		sha := hex.EncodeToString(sum[:])
		registry = append(registry, map[string]any{
			"id": m.ID, "name": m.Name, "version": m.Version, "description": m.Description,
			"author": m.Author, "permissions": m.Permissions, "minAppVersion": m.MinAppVersion,
			"downloadUrl": "http://market.test/" + zipName, "sha256": sha,
			"signature": signMarketManifest(priv, m.ID, m.Version, sha),
		})
	}
	fileSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b, ok := files[filepath.Base(r.URL.Path)]; ok {
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(b)
			return
		}
		http.NotFound(w, r)
	}))
	defer fileSrv.Close()
	for _, ent := range registry {
		// 文件服务器在 registry 构造之后才启动，这里回填真实地址。
		ent["downloadUrl"] = fileSrv.URL + "/" + ent["id"].(string) + "-" + ent["version"].(string) + ".zip"
	}
	regSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"plugins": registry})
	}))
	defer regSrv.Close()
	if _, err := updateConfig(func(c *AppConfig) { c.MarketURL = regSrv.URL + "/registry.json" }); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	registerMarketRoutes(mux)
	registerPluginManageRoutes(mux)

	// 1) 卸载全部出厂插件（模拟用户未安装，只剩市场可装）。
	for _, id := range bundledMarketIDs {
		code, out := doJSON(t, mux, http.MethodPost, "/api/plugins/uninstall", "host-token", map[string]any{"id": id})
		if code != 200 {
			t.Fatalf("uninstall %s = %d %v", id, code, out)
		}
	}
	if list := pluginSnapshot(); len(list) != 0 {
		t.Fatalf("plugins after uninstall = %d, want 0", len(list))
	}

	// 2) 市场列表：六个都未安装、兼容、带权限与 minAppVersion。
	code, out := doJSON(t, mux, http.MethodGet, "/api/market/list", "host-token", nil)
	if code != 200 {
		t.Fatalf("market list = %d %v", code, out)
	}
	items, _ := out["plugins"].([]any)
	if len(items) != len(bundledMarketIDs) {
		t.Fatalf("market plugins = %d, want %d", len(items), len(bundledMarketIDs))
	}
	for _, raw := range items {
		it := raw.(map[string]any)
		if it["installed"] != false || it["hasUpdate"] != false || it["incompatible"] == true {
			t.Fatalf("unexpected market state for %v: %v", it["id"], it)
		}
		if s, _ := it["minAppVersion"].(string); s == "" {
			t.Errorf("%v: market entry missing minAppVersion", it["id"])
		}
	}

	// 3) 逐个从市场安装（含 vendor 多级目录的插件）。
	for _, raw := range items {
		ent := raw.(map[string]any)
		code, out := doJSON(t, mux, http.MethodPost, "/api/market/install", "host-token", ent)
		if code != 200 {
			t.Fatalf("market install %v = %d %v", ent["id"], code, out)
		}
	}
	list := pluginSnapshot()
	if len(list) != len(bundledMarketIDs) {
		t.Fatalf("plugins after market install = %d, want %d", len(list), len(bundledMarketIDs))
	}
	seen := map[string]bool{}
	for _, p := range list {
		id := p["id"].(string)
		seen[id] = true
		if p["source"] != "market" {
			t.Errorf("%s: source = %v, want market", id, p["source"])
		}
		if p["disabled"] == true {
			t.Errorf("%s: disabled after market install", id)
		}
		if _, err := os.Stat(filepath.Join(pluginsDir, id, ".install.json")); err != nil {
			t.Errorf("%s: missing .install.json after market install", id)
		}
	}
	for _, id := range bundledMarketIDs {
		if !seen[id] {
			t.Errorf("plugin %s missing after market install", id)
		}
	}
	// 多级 vendor 资源确实解压到位（docker / json-editor 的离线依赖）。
	for _, f := range []string{
		"docker/vendor/xterm.js",
		"json-editor/vendor/codemirror.js",
	} {
		if _, err := os.Stat(filepath.Join(pluginsDir, filepath.FromSlash(f))); err != nil {
			t.Errorf("market-installed asset missing: %s (%v)", f, err)
		}
	}
	// 4) 市场安装完成后再次刷新市场：全部显示已安装，不应再提示更新。
	code, out = doJSON(t, mux, http.MethodGet, "/api/market/list", "host-token", nil)
	if code != 200 {
		t.Fatalf("market list after install = %d %v", code, out)
	}
	for _, raw := range out["plugins"].([]any) {
		it := raw.(map[string]any)
		if it["installed"] != true || it["hasUpdate"] != false {
			t.Errorf("%v: expected installed without update, got %v", it["id"], it)
		}
	}
}

// TestBundledSyncKeepsMarketManagedVersion 校验启动时的出厂插件同步不会覆盖市场来源的版本：
// 用户从市场安装的插件（包括回滚到比内置更旧的版本）保持原样，只有内置来源才会自动升级。
func TestBundledSyncKeepsMarketManagedVersion(t *testing.T) {
	setupPluginTestEnv(t)

	write := func(id, version, source string) {
		dir := filepath.Join(pluginsDir, id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := `{"id":"` + id + `","name":"` + id + `","version":"` + version + `","description":"test","author":"t","permissions":["storage"],"minAppVersion":"0.16.0"}`
		if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<h1>"+version+"</h1>"), 0o644); err != nil {
			t.Fatal(err)
		}
		writeInstallMeta(dir, installMeta{Source: source, Version: version})
	}

	// 市场来源且比内置旧：不得被内置版本覆盖。
	write("notes", "0.0.9", "market")
	// 上传来源同理。
	write("redis", "0.0.9", "upload")
	// 内置来源的旧版本：应被内置同步升级到当前内置版本。
	write("mysql", "0.0.9", "bundled")

	seeded := map[string]bool{"docker": true, "gitlab": true, "json-editor": true, "notes": true, "redis": true, "mysql": true}
	added, upgraded, _ := syncBundledPlugins(seeded, false)
	if len(added) != 0 {
		t.Fatalf("unexpected added: %v", added)
	}
	for _, id := range []string{"notes", "redis"} {
		m, ok := readInstalledManifestDir(filepath.Join(pluginsDir, id))
		if !ok || m.Version != "0.0.9" {
			t.Errorf("%s: market/upload version overwritten: %+v", id, m)
		}
		if src := pluginSource(id); src != map[string]string{"notes": "market", "redis": "upload"}[id] {
			t.Errorf("%s: source changed to %q", id, src)
		}
	}
	m, _ := readInstalledManifestDir(filepath.Join(pluginsDir, "mysql"))
	bundledRaw, _ := bundledPlugins.ReadFile("plugins/mysql/plugin.json")
	var bundled PluginManifest
	_ = json.Unmarshal(bundledRaw, &bundled)
	if m.Version != bundled.Version {
		t.Errorf("bundled-source mysql not upgraded: got %s want %s", m.Version, bundled.Version)
	}
	if len(upgraded) == 0 {
		t.Error("expected mysql to be reported as upgraded")
	}
}

// TestGitLabIntegrationNotHardcodedToPluginID 校验 GitLab 能力不依赖固定插件 id：
// 任何声明 auth + gitlab 权限并获授权的市场插件都可以提供 OAuth 配置。
func TestGitLabIntegrationNotHardcodedToPluginID(t *testing.T) {
	setupPluginTestEnv(t)
	t.Setenv("KITE_GITLAB_BASE_URL", "")
	t.Setenv("KITE_GITLAB_CLIENT_ID", "")
	t.Setenv("KITE_GITLAB_CLIENT_SECRET", "")
	t.Setenv("KITE_GITLAB_SCOPES", "")

	dir := filepath.Join(pluginsDir, "gl-fork")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `{"id":"gl-fork","name":"GitLab Fork","version":"0.3.0","description":"fork","author":"community","minAppVersion":"0.16.0",` +
		`"permissions":["auth","gitlab"],"settings":[{"key":"baseUrl","label":"地址","type":"string"},{"key":"clientId","label":"Client ID","type":"string"}]}`
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<h1>fork</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	loadPlugins()

	// 未授权：给出带插件 id 的明确错误，而不是笼统的“未安装”。
	if _, err := gitlabOAuthService(); err == nil || !strings.Contains(err.Error(), "gl-fork") || !strings.Contains(err.Error(), "尚未获得权限授权") {
		t.Fatalf("unauthorized fork error = %v", err)
	}

	// 授权后：服务定义读取 fork 插件自己的设置。
	if _, err := updateConfig(func(c *AppConfig) {
		c.ApprovedPlugins = map[string]string{"gl-fork": permissionSig([]string{"auth", "gitlab"})}
	}); err != nil {
		t.Fatal(err)
	}
	if err := writeStoredPluginSettings("gl-fork", map[string]any{
		"baseUrl": "https://gitlab.fork.example", "clientId": "fork-client",
	}); err != nil {
		t.Fatal(err)
	}
	svc, err := gitlabOAuthService()
	if err != nil {
		t.Fatalf("fork oauth service: %v", err)
	}
	if svc.Service != "gitlab" || svc.BaseURL != "https://gitlab.fork.example" || svc.ClientID != "fork-client" {
		t.Fatalf("fork oauth service = %+v", svc)
	}

	// 禁用后不再可用。
	if _, err := updateConfig(func(c *AppConfig) { c.DisabledPlugins = []string{"gl-fork"} }); err != nil {
		t.Fatal(err)
	}
	loadPlugins()
	if _, err := gitlabOAuthService(); err == nil || !strings.Contains(err.Error(), "已禁用") {
		t.Fatalf("disabled fork error = %v", err)
	}
}

// TestInstallZipAcceptsMixedSeparatorDataDir 回归：KITE_DATA_DIR 混用 / 与 \ 时，
// os.MkdirTemp 返回的路径若未清理，安装包的路径前缀校验会误报「压缩包内路径不合法」。
func TestInstallZipAcceptsMixedSeparatorDataDir(t *testing.T) {
	setupPluginTestEnv(t)
	configDirOverride = filepath.ToSlash(configDirOverride) // 模拟 C:/Users/.../data 这样的 KITE_DATA_DIR
	pluginsDir = filepath.Join(configDirOverride, "plugins")
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	data := makeZip(t, map[string]string{
		"plugin.json":                  `{"id":"demo","name":"Demo","version":"1.0.0"}`,
		"app.js":                       "console.log('ok')",
		"vendor/nested/asset/file.css": "body{}",
	})
	m, err := installZipBytes(data, "demo")
	if err != nil {
		t.Fatalf("install with mixed-separator data dir failed: %v", err)
	}
	if m.ID != "demo" {
		t.Fatalf("manifest id = %q", m.ID)
	}
	if _, err := os.Stat(filepath.Join(pluginsDir, "demo", "vendor", "nested", "asset", "file.css")); err != nil {
		t.Fatalf("nested asset missing: %v", err)
	}
}

// TestPluginIconByPermission 校验启动器图标按权限 scope 选择，而不是按插件 id 硬编码。
func TestPluginIconByPermission(t *testing.T) {
	cases := []struct {
		perms []string
		want  string
	}{
		{[]string{"mysql", "llm"}, "db"},
		{[]string{"redis"}, "zap"},
		{[]string{"docker"}, "docker"},
		{[]string{"auth", "gitlab"}, "globe"},
		{[]string{"storage", "clipboard"}, "puzzle"},
		{nil, "puzzle"},
	}
	for _, c := range cases {
		if got := pluginIcon(PluginManifest{ID: "some-random-market-id", Permissions: c.perms}); got != c.want {
			t.Errorf("pluginIcon(%v) = %q, want %q", c.perms, got, c.want)
		}
	}
}

// 确保测试中生成的 zip 能被标准库识别为 zip（避免空归档等低级错误）。
func TestZipEmbeddedPluginIsValidZip(t *testing.T) {
	for _, id := range bundledMarketIDs {
		data := zipEmbeddedPlugin(t, id)
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		hasManifest := false
		for _, f := range zr.File {
			if f.Name == "plugin.json" {
				hasManifest = true
			}
			if strings.Contains(f.Name, "\\") {
				t.Errorf("%s: zip entry uses backslash: %s", id, f.Name)
			}
		}
		if !hasManifest {
			t.Errorf("%s: zip missing root plugin.json", id)
		}
	}
}
