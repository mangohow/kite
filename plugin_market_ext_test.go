package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type marketFixture struct {
	id     string
	ports  []*httptest.Server
	regSrv *httptest.Server
}

func TestMarketListInstallUpdateRollback(t *testing.T) {
	setupPluginTestEnv(t)

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	if _, err := updateConfig(func(c *AppConfig) { c.TrustedKeys = []string{pubB64} }); err != nil {
		t.Fatal(err)
	}

	zipV1 := makeZip(t, map[string]string{
		"plugin.json": `{"id":"demo","name":"Demo","version":"1.0.0","description":"v1","permissions":["clipboard"],"commands":[{"id":"open","title":"Demo v1"}]}`,
		"index.html":  "<h1>demo v1</h1>",
	})
	zipV2 := makeZip(t, map[string]string{
		"plugin.json": `{"id":"demo","name":"Demo","version":"2.0.0","description":"v2","permissions":["clipboard"],"commands":[{"id":"open","title":"Demo v2"}]}`,
		"index.html":  "<h1>demo v2</h1>",
	})
	files := map[string][]byte{"demo-1.0.0.zip": zipV1, "demo-2.0.0.zip": zipV2}
	fileSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b, ok := files[filepath.Base(r.URL.Path)]; ok {
			_, _ = w.Write(b)
			return
		}
		w.WriteHeader(404)
	}))
	defer fileSrv.Close()

	sum := func(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
	entryFor := func(version string, zip []byte) map[string]any {
		sha := sum(zip)
		return map[string]any{
			"id": "demo", "name": "Demo", "version": version, "description": "v" + version,
			"author": "Tester", "permissions": []string{"clipboard"},
			"downloadUrl": fileSrv.URL + "/demo-" + version + ".zip",
			"sha256":      sha,
			"signature":   signMarketManifest(priv, "demo", version, sha),
		}
	}

	var currentRegistry []map[string]any
	regSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"plugins": currentRegistry})
	}))
	defer regSrv.Close()
	if _, err := updateConfig(func(c *AppConfig) { c.MarketURL = regSrv.URL + "/registry.json" }); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	registerMarketRoutes(mux)
	registerPluginManageRoutes(mux)
	registerDevLinkRoutes(mux)

	post := func(path string, body map[string]any) (int, map[string]any) {
		return doJSON(t, mux, http.MethodPost, path, "host-token", body)
	}
	get := func(path string) (int, map[string]any) {
		return doJSON(t, mux, http.MethodGet, path, "host-token", nil)
	}

	// 1) 市场列表：v1 未安装 → installed=false，hasUpdate=false
	currentRegistry = []map[string]any{entryFor("1.0.0", zipV1)}
	code, out := get("/api/market/list")
	if code != 200 {
		t.Fatalf("market list: %d %v", code, out)
	}
	list := out["plugins"].([]any)
	e0 := list[0].(map[string]any)
	if e0["installed"] != false || e0["hasUpdate"] != false {
		t.Fatalf("uninstalled entry flags: %v", e0)
	}

	// 2) 安装 v1
	code, out = post("/api/market/install", e0)
	if code != 200 || out["installed"] != "demo" || out["version"] != "1.0.0" {
		t.Fatalf("install v1: %d %v", code, out)
	}
	if got := pluginSource("demo"); got != "market" {
		t.Fatalf("source after market install = %q", got)
	}
	meta, ok := readInstallMeta(filepath.Join(pluginsDir, "demo"))
	if !ok || meta.Source != "market" || meta.Version != "1.0.0" || meta.SHA256 != sum(zipV1) || !strings.Contains(meta.URL, "demo-1.0.0.zip") {
		t.Fatalf("install meta = %+v ok=%v", meta, ok)
	}
	if pluginCanRollback(*findPlugin("demo")) {
		t.Fatal("first install should not be rollbackable")
	}

	// 3) 市场出现 v2 → hasUpdate=true, installedVersion=1.0.0
	currentRegistry = []map[string]any{entryFor("2.0.0", zipV2)}
	code, out = get("/api/market/list")
	if code != 200 {
		t.Fatalf("market list v2: %d %v", code, out)
	}
	e2 := out["plugins"].([]any)[0].(map[string]any)
	if e2["installed"] != true || e2["installedVersion"] != "1.0.0" || e2["hasUpdate"] != true {
		t.Fatalf("update flags wrong: %v", e2)
	}

	// 4) 更新到 v2：旧版本自动备份
	code, out = post("/api/market/install", e2)
	if code != 200 || out["version"] != "2.0.0" {
		t.Fatalf("update v2: %d %v", code, out)
	}
	if cur := findPlugin("demo"); cur == nil || cur.Version != "2.0.0" {
		t.Fatalf("plugin not upgraded: %+v", cur)
	}
	backupV1 := filepath.Join(pluginBackupsRoot(), "demo", "1.0.0", "plugin.json")
	if _, err := os.Stat(backupV1); err != nil {
		t.Fatalf("v1 backup missing: %v", err)
	}
	if !pluginCanRollback(*findPlugin("demo")) {
		t.Fatal("upgraded plugin should be rollbackable")
	}
	// 升级后再看市场：已是最新
	code, out = get("/api/market/list")
	e2 = out["plugins"].([]any)[0].(map[string]any)
	if code != 200 || e2["installedVersion"] != "2.0.0" || e2["hasUpdate"] != false {
		t.Fatalf("after update flags: %v", e2)
	}
	// 快照：来源 + 可回滚
	_, snap := get("/api/plugins")
	s := snap["plugins"].([]any)[0].(map[string]any)
	if s["source"] != "market" || s["canRollback"] != true || s["dev"] != false {
		t.Fatalf("snapshot fields: %v", s)
	}

	// 5) 回滚到 1.0.0
	code, out = post("/api/plugins/rollback", map[string]any{"id": "demo"})
	if code != 200 || out["version"] != "1.0.0" {
		t.Fatalf("rollback to v1: %d %v", code, out)
	}
	if b, _ := os.ReadFile(filepath.Join(pluginsDir, "demo", "index.html")); !strings.Contains(string(b), "v1") {
		t.Fatalf("rolled back files wrong: %q", b)
	}
	if _, err := os.Stat(filepath.Join(pluginBackupsRoot(), "demo", "2.0.0", "plugin.json")); err != nil {
		t.Fatalf("v2 should have been backed up before rollback: %v", err)
	}
	// 6) 再回滚 → 切回 2.0.0
	code, out = post("/api/plugins/rollback", map[string]any{"id": "demo"})
	if code != 200 || out["version"] != "2.0.0" {
		t.Fatalf("rollback back to v2: %d %v", code, out)
	}
	// 此时备份里只有 1.0.0，仍可回滚
	if !pluginCanRollback(*findPlugin("demo")) {
		t.Fatal("should still be able to rollback to v1")
	}

	// 7) 无历史版本时报错：删掉所有备份后回滚应 400
	_ = os.RemoveAll(filepath.Join(pluginBackupsRoot(), "demo"))
	code, out = post("/api/plugins/rollback", map[string]any{"id": "demo"})
	if code != 400 || !strings.Contains(out["error"].(string), "没有可回滚") {
		t.Fatalf("rollback without backups: %d %v", code, out)
	}

	// 8) 上传 zip 覆盖安装：来源 upload，旧版本再次备份
	zipV3 := makeZip(t, map[string]string{
		"plugin.json": `{"id":"demo","name":"Demo","version":"3.0.0","commands":[{"id":"open","title":"Demo v3"}]}`,
		"index.html":  "<h1>demo v3</h1>",
	})
	var formBuf bytes.Buffer
	mw := multipart.NewWriter(&formBuf)
	fw, err := mw.CreateFormFile("file", "demo-3.0.0.zip")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(zipV3); err != nil {
		t.Fatal(err)
	}
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "/api/market/install-upload", &formBuf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("upload install: %d %s", w.Code, w.Body.String())
	}
	if got := pluginSource("demo"); got != "upload" {
		t.Fatalf("source after upload = %q", got)
	}
	if _, err := os.Stat(filepath.Join(pluginBackupsRoot(), "demo", "2.0.0", "plugin.json")); err != nil {
		t.Fatalf("v2 not backed up before upload overwrite: %v", err)
	}
	// 保留最近 3 份：再做一次升级，最旧的一份被清理
	zipV4 := makeZip(t, map[string]string{
		"plugin.json": `{"id":"demo","name":"Demo","version":"4.0.0","commands":[{"id":"open","title":"Demo v4"}]}`,
		"index.html":  "<h1>demo v4</h1>",
	})
	files["demo-4.0.0.zip"] = zipV4
	currentRegistry = []map[string]any{entryFor("4.0.0", zipV4)}
	code, out = get("/api/market/list")
	if code != 200 {
		t.Fatalf("market list v4: %d %v", code, out)
	}
	code, out = post("/api/market/install", out["plugins"].([]any)[0].(map[string]any))
	if code != 200 || out["version"] != "4.0.0" {
		t.Fatalf("update v4: %d %v", code, out)
	}
	backups := listPluginBackups("demo")
	if len(backups) != 2 {
		t.Fatalf("backups len = %d (%v), want 2 (3.0.0 + 2.0.0)", len(backups), backups)
	}
	gotVers := map[string]bool{}
	for _, b := range backups {
		gotVers[b.Version] = true
	}
	if !gotVers["3.0.0"] || !gotVers["2.0.0"] {
		t.Fatalf("backup versions = %v", gotVers)
	}
}

func TestDevLinkBinding(t *testing.T) {
	setupPluginTestEnv(t)

	srcDir := filepath.Join(t.TempDir(), "my-dev-plugin")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile := func(rel, content string) {
		full := filepath.Join(srcDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile("plugin.json", `{"id":"devdemo","name":"Dev Demo","version":"0.0.1","description":"local dev","permissions":["kv"],"commands":[{"id":"open","title":"Dev Demo","keywords":"devdemo"}]}`)
	writeFile("index.html", "<h1>dev index</h1>")
	writeFile("assets/app.js", "console.log('dev')")

	mux := http.NewServeMux()
	registerPluginManageRoutes(mux)
	registerDevLinkRoutes(mux)

	post := func(path string, body map[string]any) (int, map[string]any) {
		return doJSON(t, mux, http.MethodPost, path, "host-token", body)
	}

	// 校验错误路径
	if code, out := post("/api/plugins/dev-links", map[string]any{"id": "devdemo", "dir": filepath.Join(t.TempDir(), "nope")}); code != 400 || !strings.Contains(out["error"].(string), "目录不存在") {
		t.Fatalf("missing dir: %d %v", code, out)
	}
	emptyDir := t.TempDir()
	if code, out := post("/api/plugins/dev-links", map[string]any{"id": "devdemo", "dir": emptyDir}); code != 400 || !strings.Contains(out["error"].(string), "plugin.json") {
		t.Fatalf("no manifest: %d %v", code, out)
	}
	// id 必须匹配 plugin.json 的 id
	if code, out := post("/api/plugins/dev-links", map[string]any{"id": "other", "dir": srcDir}); code != 400 || !strings.Contains(out["error"].(string), "不一致") {
		t.Fatalf("id mismatch: %d %v", code, out)
	}

	// 绑定
	code, out := post("/api/plugins/dev-links", map[string]any{"id": "devdemo", "dir": srcDir})
	if code != 200 || out["ok"] != true {
		t.Fatalf("bind: %d %v", code, out)
	}
	links := loadConfig().DevPlugins
	if links["devdemo"] == "" {
		t.Fatalf("dev link not saved: %v", links)
	}
	if _, err := os.Stat(filepath.Join(pluginsDir, "devdemo")); !os.IsNotExist(err) {
		t.Fatal("dev plugin should not be copied into plugins dir")
	}
	p := findPlugin("devdemo")
	if p == nil || p.Name != "Dev Demo" {
		t.Fatalf("dev plugin not loaded: %+v", p)
	}
	if got := pluginSource("devdemo"); got != "dev" {
		t.Fatalf("source = %q, want dev", got)
	}
	cmds := pluginCommands()
	if len(cmds) != 1 || cmds[0].ID != "plugin:devdemo:open" {
		t.Fatalf("dev plugin commands = %+v", cmds)
	}
	// 快照显示 dev 与绝对路径
	_, snap := doJSON(t, mux, http.MethodGet, "/api/plugins", "host-token", nil)
	s := snap["plugins"].([]any)[0].(map[string]any)
	if s["dev"] != true || s["source"] != "dev" || !filepath.IsAbs(s["devDir"].(string)) {
		t.Fatalf("dev snapshot = %v", s)
	}

	// 静态文件从开发目录提供
	serve := func(path string) (int, string) {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		handlePluginStatic(w, r)
		return w.Code, w.Body.String()
	}
	if code, body := serve("/plugins/devdemo/index.html"); code != 200 || !strings.Contains(body, "dev index") {
		t.Fatalf("serve index: %d %q", code, body)
	}
	if code, body := serve("/plugins/devdemo/assets/app.js"); code != 200 || !strings.Contains(body, "console.log") {
		t.Fatalf("serve nested asset: %d %q", code, body)
	}
	for _, bad := range []string{
		"/plugins/devdemo/", "/plugins/devdemo", "/plugins/devdemo/assets",
		"/plugins/devdemo/missing.html",
		"/plugins/devdemo/../devdemo/plugin.json",
		"/plugins/devdemo/../../etc/passwd",
		"/plugins/..%2fdemdemo/index.html",
	} {
		if code, _ := serve(bad); code == 200 {
			t.Errorf("path %q should not be served", bad)
		}
	}

	// 绑定期间禁止市场/上传覆盖安装
	zipData := makeZip(t, map[string]string{
		"plugin.json": `{"id":"devdemo","name":"Dev Demo","version":"9.9.9"}`,
		"index.html":  "<h1>override</h1>",
	})
	if _, err := installZipBytes(zipData, "devdemo"); err == nil || !strings.Contains(err.Error(), "本地开发目录") {
		t.Fatalf("install over dev link should fail: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(srcDir, "index.html")); string(b) != "<h1>dev index</h1>" {
		t.Fatal("dev source dir was modified by install attempt")
	}

	// 卸载 = 解除绑定，不删除源码目录
	code, out = post("/api/plugins/uninstall", map[string]any{"id": "devdemo"})
	if code != 200 || out["unlinked"] != true {
		t.Fatalf("uninstall dev: %d %v", code, out)
	}
	if len(loadConfig().DevPlugins) != 0 {
		t.Fatalf("dev link not removed: %v", loadConfig().DevPlugins)
	}
	if b, err := os.ReadFile(filepath.Join(srcDir, "index.html")); err != nil || string(b) != "<h1>dev index</h1>" {
		t.Fatalf("dev source dir should be intact: %v %q", err, b)
	}
	if findPlugin("devdemo") != nil {
		t.Fatal("dev plugin should be gone after unbind")
	}

	// GET 列表
	code, out = doJSON(t, mux, http.MethodGet, "/api/plugins/dev-links", "host-token", nil)
	if code != 200 || out["links"] == nil {
		t.Fatalf("dev links get: %d %v", code, out)
	}
}
