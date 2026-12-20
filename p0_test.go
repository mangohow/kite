package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupP0Config(t *testing.T) {
	t.Helper()
	oldDir, oldCfg := configDirOverride, cfgPath
	configDirOverride = t.TempDir()
	initConfig()
	t.Cleanup(func() {
		configDirOverride, cfgPath = oldDir, oldCfg
	})
}

func TestSecretAtRest(t *testing.T) {
	setupP0Config(t)

	_, err := updateConfig(func(c *AppConfig) {
		c.LLM = LLMConfig{BaseURL: "https://llm.example/v1", APIKey: "sk-super-secret-key", Model: "m"}
		c.MySQLConns = []MySQLConn{{ID: "m1", Name: "m", Host: "127.0.0.1", Port: 3306, User: "root", Password: "mysql-pass-42"}}
		c.RedisConns = []RedisConn{{ID: "r1", Name: "r", Host: "127.0.0.1", Port: 6379, Password: "redis-pass-99"}}
	})
	if err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"sk-super-secret-key", "mysql-pass-42", "redis-pass-99"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("config.json contains plaintext secret %q:/n%s", secret, raw)
		}
	}
	if !strings.Contains(string(raw), secretPrefix) {
		t.Fatalf("config.json missing encrypted prefix: %s", raw)
	}

	// 读取时解密回明文供运行时使用
	cfg := loadConfig()
	if cfg.LLM.APIKey != "sk-super-secret-key" || cfg.MySQLConns[0].Password != "mysql-pass-42" || cfg.RedisConns[0].Password != "redis-pass-99" {
		t.Fatalf("decrypted values mismatch: %+v %+v %+v", cfg.LLM, cfg.MySQLConns, cfg.RedisConns)
	}

	// 修改其它字段不应破坏已加密的密钥
	if _, err := updateConfig(func(c *AppConfig) { c.MarketURL = "https://market.example/registry.json" }); err != nil {
		t.Fatal(err)
	}
	cfg = loadConfig()
	if cfg.LLM.APIKey != "sk-super-secret-key" || cfg.MarketURL != "https://market.example/registry.json" {
		t.Fatalf("secret lost after update: %+v", cfg.LLM)
	}
}

func TestLegacyPlaintextMigration(t *testing.T) {
	setupP0Config(t)
	legacy := `{
  "llm": {"baseUrl": "https://x/v1", "apiKey": "legacy-key-123", "model": "m"},
  "mysqlConns": [{"id":"a","name":"a","host":"127.0.0.1","port":3306,"user":"root","password":"legacy-pass-123"}],
  "redisConns": []
}`
	if err := os.WriteFile(cfgPath, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	// 旧版明文仍可读取
	if got := loadConfig().MySQLConns[0].Password; got != "legacy-pass-123" {
		t.Fatalf("legacy plaintext should decode as-is, got %q", got)
	}
	migrateConfigSecrets()
	raw, _ := os.ReadFile(cfgPath)
	if strings.Contains(string(raw), "legacy-key-123") || strings.Contains(string(raw), "legacy-pass-123") {
		t.Fatalf("legacy secrets not encrypted after migration: %s", raw)
	}
	if loadConfig().LLM.APIKey != "legacy-key-123" || loadConfig().MySQLConns[0].Password != "legacy-pass-123" {
		t.Fatal("secrets changed after migration")
	}
	// 再次迁移应是无操作（不重复加密）
	before := string(raw)
	migrateConfigSecrets()
	after, _ := os.ReadFile(cfgPath)
	if string(after) != before {
		t.Fatal("migration should be idempotent")
	}
}

func TestConnAPIHidesPasswordsAndKeepsBlank(t *testing.T) {
	setupP0Config(t)
	mux := http.NewServeMux()
	registerMySQLRoutes(mux)
	registerRedisRoutes(mux)

	// 新建 MySQL 连接
	code, out := livePOST(t, mux, "/api/mysql/conns", map[string]any{
		"name": "prod", "host": "10.0.0.1", "port": 3306, "user": "root", "password": "secret-pw", "database": "db",
	})
	if code != 200 {
		t.Fatalf("create mysql: %d %v", code, out)
	}
	conn, _ := out["conn"].(map[string]any)
	if conn["password"] != nil || conn["hasPassword"] != true {
		t.Fatalf("create response leaks password or missing flag: %v", conn)
	}
	id, _ := conn["id"].(string)

	// GET 列表不回显密码
	r := httptest.NewRequest(http.MethodGet, "/api/mysql/conns", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 200 || strings.Contains(w.Body.String(), "secret-pw") {
		t.Fatalf("GET conns leaks password: %s", w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"hasPassword":true`) {
		t.Fatalf("GET conns missing hasPassword: %s", w.Body.String())
	}

	// 编辑时密码留空 → 保留已保存的密码
	code, out = livePOST(t, mux, "/api/mysql/conns", map[string]any{
		"id": id, "name": "prod-renamed", "host": "10.0.0.2", "port": 3307, "user": "root", "password": "", "database": "db",
	})
	if code != 200 {
		t.Fatalf("update mysql: %d %v", code, out)
	}
	saved := loadConfig().MySQLConns[0]
	if saved.Password != "secret-pw" || saved.Name != "prod-renamed" || saved.Port != 3307 {
		t.Fatalf("blank password should keep old secret: %+v", saved)
	}
	if c2, _ := out["conn"].(map[string]any); c2["password"] != nil || c2["hasPassword"] != true {
		t.Fatalf("update response leaks password: %v", c2)
	}

	// 测试连接使用已保存密码：resolveTestConn 在密码留空时回填
	got, err := (mysqlReq{ConnID: id, Host: "10.0.0.2", Port: 3307, User: "root", Database: "db"}).resolveTestConn()
	if err != nil || got.Password != "secret-pw" {
		t.Fatalf("resolveTestConn = %+v err=%v", got, err)
	}
	got2, _ := (mysqlReq{ConnID: id, Host: "h", Port: 1, User: "u", Password: "new-pw"}).resolveTestConn()
	if got2.Password != "new-pw" {
		t.Fatalf("explicit password should win: %+v", got2)
	}

	// Redis 同样处理
	code, out = livePOST(t, mux, "/api/redis/conns", map[string]any{"name": "cache", "host": "10.0.0.3", "port": 6379, "password": "redis-secret"})
	if code != 200 {
		t.Fatalf("create redis: %d %v", code, out)
	}
	rc, _ := out["conn"].(map[string]any)
	if rc["password"] != nil || rc["hasPassword"] != true {
		t.Fatalf("redis response leaks password: %v", rc)
	}
	rid, _ := rc["id"].(string)
	livePOST(t, mux, "/api/redis/conns", map[string]any{"id": rid, "name": "cache2", "host": "10.0.0.3", "port": 6379, "password": ""})
	if got := loadConfig().RedisConns[0]; got.Password != "redis-secret" || got.Name != "cache2" {
		t.Fatalf("redis blank password should keep old: %+v", got)
	}
	rgot, _ := (redisReq{ConnID: rid, Host: "x", Port: 6379}).resolveTestConn()
	if rgot.Password != "redis-secret" {
		t.Fatalf("redis resolveTestConn password=%q", rgot.Password)
	}
}

func TestLLMConfigHidesKey(t *testing.T) {
	setupP0Config(t)
	mux := http.NewServeMux()
	registerLLMRoutes(mux)

	code, out := livePOST(t, mux, "/api/llm/config", map[string]any{"baseUrl": "https://api.deepseek.com/v1", "apiKey": "sk-abc", "model": "deepseek-chat"})
	if code != 200 || out["hasKey"] != true || out["apiKey"] != nil {
		t.Fatalf("save: %d %v", code, out)
	}
	if loadConfig().LLM.APIKey != "sk-abc" {
		t.Fatal("api key not saved")
	}
	r := httptest.NewRequest(http.MethodGet, "/api/llm/config", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if strings.Contains(w.Body.String(), "sk-abc") || !strings.Contains(w.Body.String(), `"hasKey":true`) {
		t.Fatalf("GET leaks key: %s", w.Body.String())
	}
	// 留空保持不变
	code, out = livePOST(t, mux, "/api/llm/config", map[string]any{"baseUrl": "https://api.deepseek.com/v1", "apiKey": "", "model": "deepseek-reasoner"})
	if code != 200 || loadConfig().LLM.APIKey != "sk-abc" || loadConfig().LLM.Model != "deepseek-reasoner" {
		t.Fatalf("blank key should keep existing: %d %v cfg=%+v", code, out, loadConfig().LLM)
	}
	// clearKey 清除
	code, out = livePOST(t, mux, "/api/llm/config", map[string]any{"baseUrl": "https://api.deepseek.com/v1", "apiKey": "", "model": "deepseek-reasoner", "clearKey": true})
	if code != 200 || out["hasKey"] != false || loadConfig().LLM.APIKey != "" {
		t.Fatalf("clearKey failed: %d %v", code, out)
	}
}

func TestConsentGate(t *testing.T) {
	setupP0Config(t)
	oldToken, oldTokens, oldList := apiToken, pluginTokens, pluginList
	apiToken = "host-token"
	pluginTokens = map[string]string{"demo": "demo-token"}
	pluginList = []PluginManifest{{ID: "demo", Name: "Demo", Permissions: []string{"mysql", "llm"}}}
	t.Cleanup(func() { apiToken, pluginTokens, pluginList = oldToken, oldTokens, oldList })

	auth := func(path string) error {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("X-Kite-Token", "demo-token")
		return authorizeAPI(r)
	}

	// 未授权：任何 API 都拒绝
	if err := auth("/api/mysql/databases"); err == nil || !strings.Contains(err.Error(), "尚未获得权限授权") {
		t.Fatalf("pending plugin should be blocked, got %v", err)
	}
	if st := pluginConsentState(pluginList[0]); st != "pending" {
		t.Fatalf("state = %s, want pending", st)
	}

	// 用户允许 → 声明的 scope 放行，未声明的仍拒绝，宿主接口仍拒绝
	if _, err := updateConfig(func(c *AppConfig) {
		c.ApprovedPlugins = map[string]string{"demo": permissionSig([]string{"llm", "mysql"})}
	}); err != nil {
		t.Fatal(err)
	}
	if pluginConsentState(pluginList[0]) != "approved" {
		t.Fatal("expected approved after matching signature")
	}
	if err := auth("/api/mysql/databases"); err != nil {
		t.Fatalf("mysql scope should pass: %v", err)
	}
	if err := auth("/api/redis/scan"); err == nil || !strings.Contains(err.Error(), "未声明 redis") {
		t.Fatalf("undeclared scope should fail, got %v", err)
	}
	if err := auth("/api/plugins"); err == nil {
		t.Fatal("plugins scope must stay host-only")
	}

	// 权限清单变化 → 重新回到 pending
	changed := pluginList[0]
	changed.Permissions = []string{"mysql", "llm", "redis"}
	if st := pluginConsentState(changed); st != "pending" {
		t.Fatalf("changed permissions should require re-consent, got %s", st)
	}

	// 用户拒绝
	if _, err := updateConfig(func(c *AppConfig) {
		c.ApprovedPlugins["demo"] = consentDeny
	}); err != nil {
		t.Fatal(err)
	}
	if err := auth("/api/mysql/databases"); err == nil || !strings.Contains(err.Error(), "已被拒绝") {
		t.Fatalf("denied plugin should be blocked with message, got %v", err)
	}
	if infos := permissionInfos([]string{"redis", "mysql", "mysql"}); len(infos) != 2 || infos[0].Scope != "mysql" || infos[1].Scope != "redis" || infos[0].Title == "" {
		t.Fatalf("permissionInfos unexpected: %+v", infos)
	}
}

func TestMarketSignature(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	sum := sha256.Sum256([]byte("zip-bytes"))
	sumHex := hex.EncodeToString(sum[:])
	sig := signMarketManifest(priv, "demo", "1.0.0", sumHex)

	if err := verifyMarketSignature("demo", "1.0.0", sumHex, sig, []string{pubB64}); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	if err := verifyMarketSignature("demo", "1.0.1", sumHex, sig, []string{pubB64}); err == nil {
		t.Fatal("tampered version should fail")
	}
	if err := verifyMarketSignature("other", "1.0.0", sumHex, sig, []string{pubB64}); err == nil {
		t.Fatal("tampered id should fail")
	}
	otherSum := sha256.Sum256([]byte("other-zip"))
	if err := verifyMarketSignature("demo", "1.0.0", hex.EncodeToString(otherSum[:]), sig, []string{pubB64}); err == nil {
		t.Fatal("tampered sha256 should fail")
	}
	// 非受信任公钥
	pub2, _, _ := ed25519.GenerateKey(rand.Reader)
	if err := verifyMarketSignature("demo", "1.0.0", sumHex, sig, []string{base64.StdEncoding.EncodeToString(pub2)}); err == nil {
		t.Fatal("untrusted key should fail")
	}
	// 未配置公钥 / 缺签名
	if err := verifyMarketSignature("demo", "1.0.0", sumHex, sig, nil); err == nil {
		t.Fatal("no trusted keys should fail")
	}
	if err := verifyMarketSignature("demo", "1.0.0", sumHex, "", []string{pubB64}); err == nil {
		t.Fatal("missing signature should fail")
	}
	if _, err := decodeTrustedKey("not-base64!!"); err == nil {
		t.Fatal("bad key should fail")
	}
}

func TestMarketInstallRequiresSignature(t *testing.T) {
	setupP0Config(t)
	oldPlugins := pluginsDir
	pluginsDir = filepath.Join(configDirOverride, "plugins")
	_ = os.MkdirAll(pluginsDir, 0o755)
	t.Cleanup(func() { pluginsDir = oldPlugins })

	// 提供一个可下载的 zip
	zipData := makeZip(t, map[string]string{
		"plugin.json": `{"id":"demo","name":"Demo","version":"1.0.0","permissions":["kv"],"commands":[{"id":"open","title":"Demo"}]}`,
		"index.html":  "<h1>demo</h1>",
	})
	zipSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(zipData) }))
	defer zipSrv.Close()

	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	sum := sha256.Sum256(zipData)
	sumHex := hex.EncodeToString(sum[:])

	callInstall := func(entry marketPlugin) (int, map[string]any) {
		b, _ := json.Marshal(entry)
		r := httptest.NewRequest(http.MethodPost, "/api/market/install", bytes.NewReader(b))
		w := httptest.NewRecorder()
		handleMarketInstall(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	entry := marketPlugin{ID: "demo", Name: "Demo", Version: "1.0.0", DownloadURL: zipSrv.URL, SHA256: sumHex}

	// 未配置公钥 → 拒绝
	if code, out := callInstall(entry); code != 400 || !strings.Contains(out["error"].(string), "公钥") {
		t.Fatalf("no trusted key should reject: %d %v", code, out)
	}

	if _, err := updateConfig(func(c *AppConfig) { c.TrustedKeys = []string{pubB64} }); err != nil {
		t.Fatal(err)
	}
	// 配置了公钥但没有签名 → 拒绝
	code, out := callInstall(entry)
	if code != 400 || !strings.Contains(out["error"].(string), "签名") {
		t.Fatalf("unsigned should reject: %d %v", code, out)
	}
	// 正确签名 → 安装成功
	entry.Signature = signMarketManifest(priv, entry.ID, entry.Version, entry.SHA256)
	if code, out := callInstall(entry); code != 200 || out["installed"] != "demo" {
		t.Fatalf("signed install failed: %d %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(pluginsDir, "demo", "index.html")); err != nil {
		t.Fatalf("installed files missing: %v", err)
	}
	// 签名后篡改下载文件 → sha256 不匹配拒绝（重新覆盖安装）
	zipSrv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("tampered")) }))
	defer zipSrv2.Close()
	entry.DownloadURL = zipSrv2.URL
	code, out = callInstall(entry)
	if code != 400 || !strings.Contains(out["error"].(string), "sha256") {
		t.Fatalf("tampered download should reject: %d %v", code, out)
	}
}

func TestPluginFallbackHTMLEscapes(t *testing.T) {
	html := pluginFallbackHTML(`<script>alert(1)</script>`, `bad "quotes" & <b>`, "http://127.0.0.1:1/plugins/x/index.html#token=abc")
	if strings.Contains(html, "<script>alert(1)</script>") {
		t.Fatal("title not escaped")
	}
	if !strings.Contains(html, "&lt;script&gt;alert(1)&lt;/script&gt;") || !strings.Contains(html, "&amp;") {
		t.Fatalf("missing escaped content: %s", html)
	}
	if !strings.Contains(html, `location.replace("http://127.0.0.1:1/plugins/x/index.html#token=abc")`) {
		t.Fatalf("reload target missing: %s", html)
	}
}
