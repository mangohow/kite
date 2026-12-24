package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/bcrypt"
	"kite/internal/pluginpkg"
)

var testDBSeq atomic.Int64

// testMySQLDSN 为单个测试创建独立的 MySQL 测试库（测试结束自动 DROP）。
// 通过环境变量 KITE_SITE_TEST_DSN 提供有建库权限的 MySQL DSN（可带或不带库名）：
//
//	KITE_SITE_TEST_DSN='root:kite-test-pass@tcp(192.0.2.10:3306)/' go test ./cmd/site
//
// 未配置时跳过需要 MySQL 的集成测试（CI 的 test job 会配置 MySQL service 并设置该变量）。
func testMySQLDSN(t *testing.T) string {
	t.Helper()
	base := strings.TrimSpace(os.Getenv("KITE_SITE_TEST_DSN"))
	if base == "" {
		t.Skip("未设置 KITE_SITE_TEST_DSN，跳过官网后端 MySQL 集成测试（示例：root:pass@tcp(127.0.0.1:3306)/）")
	}
	cfg, err := mysql.ParseDSN(base)
	if err != nil {
		t.Fatalf("KITE_SITE_TEST_DSN 无效：%v", err)
	}
	adminCfg := *cfg
	adminCfg.DBName = ""
	adminCfg.ParseTime = false
	adminCfg.InterpolateParams = true
	admin, err := sql.Open("mysql", adminCfg.FormatDSN())
	if err != nil {
		t.Fatalf("打开 MySQL（管理连接）：%v", err)
	}
	dbName := fmt.Sprintf("kite_site_test_%d_%d_%d", os.Getpid(), time.Now().UnixNano()%1_000_000_000, testDBSeq.Add(1))
	if _, err := admin.Exec("CREATE DATABASE " + dbName + " CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci"); err != nil {
		admin.Close()
		t.Fatalf("创建测试库失败（请确认 KITE_SITE_TEST_DSN 有建库权限）：%v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec("DROP DATABASE IF EXISTS " + dbName)
		_ = admin.Close()
	})
	testCfg := *cfg
	testCfg.DBName = dbName
	if testCfg.Params == nil {
		testCfg.Params = map[string]string{}
	}
	if _, ok := testCfg.Params["charset"]; !ok {
		testCfg.Params["charset"] = "utf8mb4"
	}
	if _, ok := testCfg.Params["collation"]; !ok {
		testCfg.Params["collation"] = "utf8mb4_unicode_ci"
	}
	testCfg.ParseTime = false
	testCfg.InterpolateParams = true
	return testCfg.FormatDSN()
}

const testAdminPass = "admin-pass-123"

func newTestServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	dir := t.TempDir()
	siteDir := filepath.Join(dir, "site")
	if err := os.MkdirAll(siteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "index.html"), []byte("<!doctype html><title>Kite Test</title><h1>Kite</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(Config{
		Addr: "127.0.0.1:0", DataDir: filepath.Join(dir, "data"), SiteDir: siteDir,
		AdminUser: "admin", AdminPassword: testAdminPass, MySQLDSN: testMySQLDSN(t),
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	srv.bcryptCost = bcrypt.MinCost
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		srv.Close()
	})
	return srv, ts
}

type testClient struct {
	t    *testing.T
	base string
	http *http.Client
}

func newClient(t *testing.T, ts *httptest.Server) *testClient {
	jar, _ := cookiejar.New(nil)
	return &testClient{t: t, base: ts.URL, http: &http.Client{Jar: jar}}
}

type apiResp struct {
	status int
	body   map[string]any
	raw    []byte
	header http.Header
}

func (c *testClient) request(method, path string, body any) apiResp {
	c.t.Helper()
	var rdr io.Reader
	ct := ""
	switch v := body.(type) {
	case nil:
	case string:
		rdr = strings.NewReader(v)
		ct = "application/json"
	default:
		b, _ := json.Marshal(v)
		rdr = bytes.NewReader(b)
		ct = "application/json"
	}
	return c.do(method, path, rdr, ct, true)
}

func (c *testClient) do(method, path string, rdr io.Reader, contentType string, siteHeader bool) apiResp {
	c.t.Helper()
	req, err := http.NewRequest(method, c.base+path, rdr)
	if err != nil {
		c.t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if siteHeader {
		req.Header.Set("X-Kite-Site", "1")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var obj map[string]any
	_ = json.Unmarshal(raw, &obj)
	return apiResp{status: resp.StatusCode, body: obj, raw: raw, header: resp.Header}
}

func (c *testClient) upload(path, fileField, filename string, data []byte, fields map[string]string) apiResp {
	c.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		_ = mw.WriteField(k, v)
	}
	fw, err := mw.CreateFormFile(fileField, filename)
	if err != nil {
		c.t.Fatal(err)
	}
	if _, err := fw.Write(data); err != nil {
		c.t.Fatal(err)
	}
	_ = mw.Close()
	return c.do(http.MethodPost, path, &buf, mw.FormDataContentType(), true)
}

func (c *testClient) mustRegister(username, email, password string) {
	c.t.Helper()
	r := c.request("POST", "/api/auth/register", map[string]any{"username": username, "email": email, "password": password})
	if r.status != http.StatusCreated {
		c.t.Fatalf("register %s: %d %s", username, r.status, r.raw)
	}
}

func (c *testClient) mustLogin(login, password string) {
	c.t.Helper()
	r := c.request("POST", "/api/auth/login", map[string]any{"login": login, "password": password})
	if r.status != http.StatusOK {
		c.t.Fatalf("login %s: %d %s", login, r.status, r.raw)
	}
}

// makePluginZip 构建一个合法的测试插件 zip（可带图标与追加/覆盖文件）。
func makePluginZip(t *testing.T, id, version string, extra map[string]string, withIcon bool) []byte {
	t.Helper()
	dir := t.TempDir()
	pluginDir := filepath.Join(dir, "plugin")
	write := func(rel, content string) {
		p := filepath.Join(pluginDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	iconField := ""
	if withIcon {
		iconField = `,"icon":"assets/icon.png"`
		png := "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\nIDATx\x9cc\x00\x01\x00\x00\x05\x00\x01\r\n-\xb4\x00\x00\x00\x00IEND\xaeB`\x82"
		write("assets/icon.png", png)
	}
	write("plugin.json", `{"id":"`+id+`","name":"插件 `+id+`","version":"`+version+`","description":"测试插件","author":"Tester","homepage":"https://example.com/`+id+`","permissions":["storage","clipboard"],"minAppVersion":"0.16.0","category":"dev"`+iconField+`}`)
	write("index.html", "<!doctype html><title>"+id+"</title><h1>"+version+"</h1>")
	write("app.js", "console.log('"+id+" "+version+"')")
	for rel, content := range extra {
		write(rel, content)
	}
	out := filepath.Join(dir, "out")
	res, err := pluginpkg.WriteZip(pluginDir, out)
	if err != nil {
		t.Fatalf("makePluginZip: %v", err)
	}
	data, err := os.ReadFile(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestAuthAccountsAndAdminUsers(t *testing.T) {
	srv, ts := newTestServer(t)

	// 健康检查与静态站
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "Kite Test") {
		t.Fatalf("static index: %d %s", resp.StatusCode, body)
	}
	if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "default-src 'self'") {
		t.Fatalf("missing CSP on static page: %q", resp.Header.Get("Content-Security-Policy"))
	}
	anon := newClient(t, ts)
	if r := anon.request("GET", "/api/health", nil); r.status != 200 {
		t.Fatalf("health: %d %s", r.status, r.raw)
	}

	// 注册与校验
	alice := newClient(t, ts)
	if r := alice.request("POST", "/api/auth/register", map[string]any{"username": "alice", "email": "alice@example.com", "password": "password123"}); r.status != 201 {
		t.Fatalf("register alice: %d %s", r.status, r.raw)
	}
	if r := alice.request("GET", "/api/auth/me", nil); r.status != 200 || r.body["authenticated"] != true {
		t.Fatalf("me after register: %d %s", r.status, r.raw)
	}
	dup := newClient(t, ts)
	if r := dup.request("POST", "/api/auth/register", map[string]any{"username": "alice", "email": "x@example.com", "password": "password123"}); r.status != 409 {
		t.Fatalf("dup username: %d %s", r.status, r.raw)
	}
	if r := dup.request("POST", "/api/auth/register", map[string]any{"username": "alice2", "email": "alice@example.com", "password": "password123"}); r.status != 409 {
		t.Fatalf("dup email: %d %s", r.status, r.raw)
	}
	if r := dup.request("POST", "/api/auth/register", map[string]any{"username": "bob", "email": "bob@example.com", "password": "short"}); r.status != 400 {
		t.Fatalf("short password accepted: %d", r.status)
	}
	if r := dup.request("POST", "/api/auth/register", map[string]any{"username": "x", "email": "bad", "password": "password123"}); r.status != 400 {
		t.Fatalf("bad username/email accepted: %d", r.status)
	}

	// 未带自定义头的写请求被拒绝（CSRF 保护）
	noHeader := newClient(t, ts)
	if r := noHeader.do("POST", "/api/auth/login", strings.NewReader(`{"login":"alice","password":"password123"}`), "application/json", false); r.status != 403 {
		t.Fatalf("missing X-Kite-Site should be 403, got %d %s", r.status, r.raw)
	}
	// 未登录访问受保护接口
	if r := anon.request("GET", "/api/me/plugins", nil); r.status != 401 {
		t.Fatalf("me/plugins anon: %d", r.status)
	}
	if r := anon.request("GET", "/api/admin/users", nil); r.status != 401 {
		t.Fatalf("admin/users anon: %d", r.status)
	}

	// 登录
	bob := newClient(t, ts)
	if r := bob.request("POST", "/api/auth/login", map[string]any{"login": "alice@example.com", "password": "wrong-password"}); r.status != 401 {
		t.Fatalf("wrong password: %d %s", r.status, r.raw)
	}
	bob.mustRegister("bob", "bob@example.com", "bob-password-1")
	if r := bob.request("POST", "/api/auth/login", map[string]any{"login": "alice", "password": "password123"}); r.status != 200 {
		t.Fatalf("bob login as alice: %d %s", r.status, r.raw)
	}
	if r := bob.request("GET", "/api/auth/me", nil); r.status != 200 || r.body["user"].(map[string]any)["username"] != "alice" {
		t.Fatalf("me after login: %d %s", r.status, r.raw)
	}

	// 个人资料与密码修改（修改后其它会话失效，当前会话保留）
	if r := bob.request("PATCH", "/api/auth/me", map[string]any{"displayName": "Alice A", "email": "alice.new@example.com"}); r.status != 200 || r.body["user"].(map[string]any)["displayName"] != "Alice A" {
		t.Fatalf("patch me: %d %s", r.status, r.raw)
	}
	if r := bob.request("POST", "/api/auth/password", map[string]any{"currentPassword": "nope", "newPassword": "new-password-9"}); r.status != 400 {
		t.Fatalf("wrong current password: %d", r.status)
	}
	if r := bob.request("POST", "/api/auth/password", map[string]any{"currentPassword": "password123", "newPassword": "new-password-9"}); r.status != 200 {
		t.Fatalf("change password: %d %s", r.status, r.raw)
	}
	if r := alice.request("GET", "/api/auth/me", nil); r.body["authenticated"] != false {
		t.Fatalf("other session should be revoked: %s", r.raw)
	}
	if r := bob.request("GET", "/api/auth/me", nil); r.body["authenticated"] != true {
		t.Fatalf("current session should remain: %s", r.raw)
	}

	// 普通用户不能访问管理接口
	if r := bob.request("GET", "/api/admin/users", nil); r.status != 403 {
		t.Fatalf("non-admin admin/users: %d %s", r.status, r.raw)
	}
	if r := bob.request("POST", "/api/admin/installers", map[string]any{}); r.status != 403 {
		t.Fatalf("non-admin upload installer: %d", r.status)
	}

	// 管理员登录与用户管理
	admin := newClient(t, ts)
	admin.mustLogin("admin", testAdminPass)
	if r := admin.request("GET", "/api/admin/users", nil); r.status != 200 {
		t.Fatalf("admin users: %d %s", r.status, r.raw)
	}
	users, _ := admin.request("GET", "/api/admin/users", nil).body["users"].([]any)
	if len(users) != 2 {
		// admin + alice? bob 注册了，共 3 个
		if len(users) != 3 {
			t.Fatalf("expected 3 users, got %d: %v", len(users), users)
		}
	}
	// 找到 alice id
	findID := func(name string) float64 {
		for _, raw := range users {
			u := raw.(map[string]any)
			if u["username"] == name {
				return u["id"].(float64)
			}
		}
		t.Fatalf("user %s not found", name)
		return 0
	}
	aliceID := int64(findID("alice"))
	adminID := int64(findID("admin"))

	if r := admin.request("PATCH", "/api/admin/users/"+itoa(adminID), map[string]any{"role": "user"}); r.status != 400 {
		t.Fatalf("self demote should fail: %d %s", r.status, r.raw)
	}
	if r := admin.request("PATCH", "/api/admin/users/"+itoa(aliceID), map[string]any{"role": "admin"}); r.status != 200 {
		t.Fatalf("promote alice: %d %s", r.status, r.raw)
	}
	// 被提升后 alice 可访问管理接口（使用 alice 的新密码重新登录）
	alice2 := newClient(t, ts)
	alice2.mustLogin("alice", "new-password-9")
	if r := alice2.request("GET", "/api/admin/users", nil); r.status != 200 {
		t.Fatalf("promoted alice admin access: %d %s", r.status, r.raw)
	}
	// 停用 alice → 会话失效、不能登录
	if r := admin.request("PATCH", "/api/admin/users/"+itoa(aliceID), map[string]any{"disabled": true}); r.status != 200 {
		t.Fatalf("disable alice: %d %s", r.status, r.raw)
	}
	if r := alice2.request("GET", "/api/auth/me", nil); r.body["authenticated"] != false {
		t.Fatalf("disabled user session still valid: %s", r.raw)
	}
	if r := alice2.request("POST", "/api/auth/login", map[string]any{"login": "alice", "password": "new-password-9"}); r.status != 403 {
		t.Fatalf("disabled login: %d %s", r.status, r.raw)
	}
	// 恢复并降级
	if r := admin.request("PATCH", "/api/admin/users/"+itoa(aliceID), map[string]any{"disabled": false, "role": "user"}); r.status != 200 {
		t.Fatalf("restore alice: %d %s", r.status, r.raw)
	}
	// 管理员重置密码
	if r := admin.request("POST", "/api/admin/users/"+itoa(aliceID)+"/reset-password", map[string]any{"newPassword": "reset-password-1"}); r.status != 200 {
		t.Fatalf("reset password: %d %s", r.status, r.raw)
	}
	if r := alice2.request("POST", "/api/auth/login", map[string]any{"login": "alice", "password": "new-password-9"}); r.status != 401 {
		t.Fatalf("old password should fail after reset: %d", r.status)
	}
	if r := alice2.request("POST", "/api/auth/login", map[string]any{"login": "alice", "password": "reset-password-1"}); r.status != 200 {
		t.Fatalf("new password after reset: %d %s", r.status, r.raw)
	}
	// 退出
	if r := alice2.request("POST", "/api/auth/logout", map[string]any{}); r.status != 200 {
		t.Fatalf("logout: %d", r.status)
	}
	if r := alice2.request("GET", "/api/auth/me", nil); r.body["authenticated"] != false {
		t.Fatalf("me after logout: %s", r.raw)
	}
	_ = srv
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestInstallerUploadAndDownload(t *testing.T) {
	_, ts := newTestServer(t)
	admin := newClient(t, ts)
	admin.mustLogin("admin", testAdminPass)
	user := newClient(t, ts)
	user.mustRegister("carol", "carol@example.com", "carol-password-1")

	exe1 := []byte("MZ-fake-kite-installer-0.16.2-" + strings.Repeat("A", 128))
	exe2 := []byte("MZ-fake-kite-installer-0.16.3-" + strings.Repeat("B", 256))

	if r := user.upload("/api/admin/installers", "file", "kite-setup-0.16.2-amd64.exe", exe1, map[string]string{"version": "0.16.2"}); r.status != 403 {
		t.Fatalf("non-admin upload: %d %s", r.status, r.raw)
	}
	if r := admin.upload("/api/admin/installers", "file", "kite-setup-0.16.2-amd64.exe", exe1, map[string]string{"version": "0.16.2", "notes": "首个版本"}); r.status != 201 {
		t.Fatalf("upload installer 1: %d %s", r.status, r.raw)
	}
	if r := admin.upload("/api/admin/installers", "file", "dup.exe", exe1, map[string]string{"version": "0.16.2"}); r.status != 409 {
		t.Fatalf("duplicate version should 409: %d %s", r.status, r.raw)
	}
	if r := admin.upload("/api/admin/installers", "file", "bad.txt", exe1, map[string]string{"version": "0.16.4"}); r.status != 400 {
		t.Fatalf("bad extension should 400: %d", r.status)
	}
	if r := admin.upload("/api/admin/installers", "file", "x.exe", exe1, map[string]string{"version": "bad"}); r.status != 400 {
		t.Fatalf("bad version should 400: %d", r.status)
	}
	r2 := admin.upload("/api/admin/installers", "file", "kite-setup-0.16.3-amd64.exe", exe2, map[string]string{"version": "0.16.3", "notes": "第二个版本"})
	if r2.status != 201 {
		t.Fatalf("upload installer 2: %d %s", r2.status, r2.raw)
	}
	if r2.body["installer"].(map[string]any)["current"] != false {
		t.Fatalf("second installer should not auto-current: %s", r2.raw)
	}

	anon := newClient(t, ts)
	list := anon.request("GET", "/api/installers", nil)
	if list.status != 200 {
		t.Fatalf("installers list: %d", list.status)
	}
	insts := list.body["installers"].([]any)
	if len(insts) != 2 {
		t.Fatalf("expected 2 installers, got %d", len(insts))
	}
	latest := list.body["latest"].(map[string]any)
	if latest["version"] != "0.16.2" || latest["filename"] != "kite-setup-0.16.2-amd64.exe" {
		t.Fatalf("latest wrong: %v", latest)
	}
	same := sha256.Sum256(exe1)
	if latest["sha256"] != hex.EncodeToString(same[:]) || int(latest["size"].(float64)) != len(exe1) {
		t.Fatalf("installer hash/size wrong: %v", latest)
	}
	// 下载最新（带下载计数）
	dl := anon.do("GET", "/api/installers/latest/download", nil, "", false)
	if dl.status != 200 || !bytes.Equal(dl.raw, exe1) {
		t.Fatalf("download latest: %d len=%d", dl.status, len(dl.raw))
	}
	if !strings.Contains(dl.header.Get("Content-Disposition"), "kite-setup-0.16.2-amd64.exe") {
		t.Fatalf("content-disposition: %q", dl.header.Get("Content-Disposition"))
	}
	list = anon.request("GET", "/api/installers", nil)
	for _, raw := range list.body["installers"].([]any) {
		it := raw.(map[string]any)
		if it["version"] == "0.16.2" && it["downloads"].(float64) != 1 {
			t.Fatalf("download not counted: %v", it)
		}
	}
	// 切换当前版本
	inst2ID := int64(r2.body["installer"].(map[string]any)["id"].(float64))
	if r := admin.request("POST", "/api/admin/installers/"+itoa(inst2ID)+"/current", map[string]any{}); r.status != 200 {
		t.Fatalf("set current: %d %s", r.status, r.raw)
	}
	dl = anon.do("GET", "/api/installers/latest/download", nil, "", false)
	if !bytes.Equal(dl.raw, exe2) {
		t.Fatalf("latest should switch to exe2")
	}
	// 删除当前版本 → 自动切回剩余最新
	if r := admin.request("DELETE", "/api/admin/installers/"+itoa(inst2ID), nil); r.status != 200 {
		t.Fatalf("delete installer: %d %s", r.status, r.raw)
	}
	list = anon.request("GET", "/api/installers", nil)
	latest = list.body["latest"].(map[string]any)
	if latest["version"] != "0.16.2" {
		t.Fatalf("latest after delete = %v", latest)
	}
	if r := anon.request("DELETE", "/api/admin/installers/1", nil); r.status != 401 {
		t.Fatalf("anon delete should 401, got %d", r.status)
	}
}

func TestPluginSubmitReviewVersioningAndMarket(t *testing.T) {
	srv, ts := newTestServer(t)
	admin := newClient(t, ts)
	admin.mustLogin("admin", testAdminPass)
	alice := newClient(t, ts)
	alice.mustRegister("alice", "alice@example.com", "password123")
	bob := newClient(t, ts)
	bob.mustRegister("bob", "bob@example.com", "password123")

	// ---- 提交 1.0.0 ----
	zip1 := makePluginZip(t, "demo-plugin", "1.0.0", map[string]string{"vendor/lib.js": "export const x = 1"}, true)
	up := alice.upload("/api/plugins/upload", "file", "demo-plugin-1.0.0.zip", zip1, map[string]string{"changelog": "首个版本"})
	if up.status != 201 || up.body["status"] != "pending" {
		t.Fatalf("upload plugin: %d %s", up.status, up.raw)
	}
	if up.body["sha256"] != sha256Hex(zip1) {
		t.Fatalf("sha256 mismatch")
	}
	id1 := int64(up.body["id"].(float64))

	// 重复版本被拒绝
	if r := alice.upload("/api/plugins/upload", "file", "demo-plugin-1.0.0.zip", zip1, nil); r.status != 409 {
		t.Fatalf("duplicate version: %d %s", r.status, r.raw)
	}
	// 他人占用插件 id
	zipBob := makePluginZip(t, "demo-plugin", "1.0.1", nil, false)
	if r := bob.upload("/api/plugins/upload", "file", "demo-plugin-1.0.1.zip", zipBob, nil); r.status != 403 {
		t.Fatalf("other owner same id: %d %s", r.status, r.raw)
	}
	// 非法包：缺 index.html、路径穿越、非 zip
	bad := makeZipBytes(t, map[string]string{"plugin.json": `{"id":"bad-pkg","name":"Bad","version":"1.0.0"}`})
	if r := alice.upload("/api/plugins/upload", "file", "bad.zip", bad, nil); r.status != 400 || !strings.Contains(string(r.raw), "index.html") {
		t.Fatalf("missing index should 400: %d %s", r.status, r.raw)
	}
	evil := makeZipBytes(t, map[string]string{"plugin.json": `{"id":"evil","name":"Evil","version":"1.0.0"}`, "index.html": "x", "../evil.js": "x"})
	if r := alice.upload("/api/plugins/upload", "file", "evil.zip", evil, nil); r.status != 400 {
		t.Fatalf("zip slip should 400: %d %s", r.status, r.raw)
	}
	if r := alice.upload("/api/plugins/upload", "file", "x.txt", []byte("not zip"), nil); r.status != 400 {
		t.Fatalf("non-zip should 400: %d", r.status)
	}

	// 作者可见待审；管理员列表 / 下载
	my := alice.request("GET", "/api/me/plugins", nil)
	if my.status != 200 || !strings.Contains(string(my.raw), `"status":"pending"`) || !strings.Contains(string(my.raw), `"deletable":true`) {
		t.Fatalf("me/plugins pending: %s", my.raw)
	}
	adminList := admin.request("GET", "/api/admin/plugins", nil)
	if adminList.status != 200 || !strings.Contains(string(adminList.raw), "demo-plugin") {
		t.Fatalf("admin plugins: %d %s", adminList.status, adminList.raw)
	}
	adminDl := admin.do("GET", "/api/admin/versions/"+itoa(id1)+"/download", nil, "", false)
	if adminDl.status != 200 || !bytes.Equal(adminDl.raw, zip1) {
		t.Fatalf("admin download pending zip: %d len=%d", adminDl.status, len(adminDl.raw))
	}
	// 作者下载待审版本；他人不可
	if r := alice.do("GET", "/api/me/plugins/demo-plugin/versions/1.0.0/download", nil, "", false); r.status != 200 || !bytes.Equal(r.raw, zip1) {
		t.Fatalf("owner download pending: %d", r.status)
	}
	if r := bob.do("GET", "/api/me/plugins/demo-plugin/versions/1.0.0/download", nil, "", false); r.status != 403 {
		t.Fatalf("other owner download should 403: %d", r.status)
	}

	// 待审插件不进入公开市场
	if r := alice.request("GET", "/api/market/plugins", nil); len(r.body["plugins"].([]any)) != 0 {
		t.Fatalf("pending plugin leaked to market: %s", r.raw)
	}

	// 权限：普通用户不能审核
	if r := alice.request("POST", "/api/admin/versions/"+itoa(id1)+"/approve", map[string]any{}); r.status != 403 {
		t.Fatalf("non-admin approve: %d", r.status)
	}
	// 审核通过
	ap := admin.request("POST", "/api/admin/versions/"+itoa(id1)+"/approve", map[string]any{})
	if ap.status != 200 || ap.body["status"] != "approved" || ap.body["signature"] == "" {
		t.Fatalf("approve: %d %s", ap.status, ap.raw)
	}
	sig := ap.body["signature"].(string)
	// 校验签名（Ed25519 over id\nversion\nsha256）
	pubRaw, _ := base64.StdEncoding.DecodeString(base64.StdEncoding.EncodeToString(srv.pub))
	_ = pubRaw
	sum := sha256.Sum256(zip1)
	shaHex := hex.EncodeToString(sum[:])
	sigRaw, _ := base64.StdEncoding.DecodeString(sig)
	if !ed25519.Verify(srv.pub, []byte("demo-plugin\n1.0.0\n"+shaHex), sigRaw) {
		t.Fatalf("signature does not verify")
	}
	// 重复审核
	if r := admin.request("POST", "/api/admin/versions/"+itoa(id1)+"/approve", map[string]any{}); r.status != 409 {
		t.Fatalf("double approve: %d", r.status)
	}

	// 公开市场列表 + 图标 + 下载
	pub := alice.request("GET", "/api/market/plugins", nil)
	plist := pub.body["plugins"].([]any)
	if len(plist) != 1 {
		t.Fatalf("market plugins = %d: %s", len(plist), pub.raw)
	}
	pm := plist[0].(map[string]any)
	if pm["id"] != "demo-plugin" || pm["version"] != "1.0.0" || pm["author"] != "Tester" || pm["category"] != "dev" || pm["hasIcon"] != true || pm["iconUrl"] != "/api/market/plugins/demo-plugin/icon" {
		t.Fatalf("public plugin wrong: %v", pm)
	}
	iconResp, err := http.Get(ts.URL + "/api/market/plugins/demo-plugin/icon")
	if err != nil {
		t.Fatal(err)
	}
	iconData, _ := io.ReadAll(iconResp.Body)
	iconResp.Body.Close()
	if iconResp.StatusCode != 200 || iconResp.Header.Get("Content-Type") != "image/png" || !bytes.HasPrefix(iconData, []byte("\x89PNG")) {
		t.Fatalf("icon: %d %s", iconResp.StatusCode, iconResp.Header.Get("Content-Type"))
	}
	// registry.json 与公钥
	reg := alice.request("GET", "/api/market/registry.json", nil)
	entries := reg.body["plugins"].([]any)
	if len(entries) != 1 {
		t.Fatalf("registry entries: %s", reg.raw)
	}
	ent := entries[0].(map[string]any)
	if ent["id"] != "demo-plugin" || ent["version"] != "1.0.0" || ent["sha256"] != shaHex || ent["signature"] != sig || !strings.HasSuffix(ent["downloadUrl"].(string), "/api/market/plugins/demo-plugin/versions/1.0.0/download") || !strings.HasPrefix(ent["downloadUrl"].(string), ts.URL) {
		t.Fatalf("registry entry wrong: %v", ent)
	}
	if ent["minAppVersion"] != "0.16.0" {
		t.Fatalf("registry minAppVersion wrong: %v", ent["minAppVersion"])
	}
	urlPath := strings.TrimPrefix(ent["downloadUrl"].(string), ts.URL)
	dl := alice.do("GET", urlPath, nil, "", false)
	if dl.status != 200 || !bytes.Equal(dl.raw, zip1) || !strings.Contains(dl.header.Get("Content-Disposition"), "demo-plugin-1.0.0.zip") {
		t.Fatalf("market download: %d len=%d", dl.status, len(dl.raw))
	}
	// 下载后计数
	pub2 := alice.request("GET", "/api/market/plugins/demo-plugin", nil)
	if p2 := pub2.body["plugin"].(map[string]any); p2["downloads"].(float64) != 1 {
		t.Fatalf("downloads not counted: %v", p2["downloads"])
	}

	// ---- 1.1.0 被拒绝 → 作者看到原因，可删除；不进入市场 ----
	zip2 := makePluginZip(t, "demo-plugin", "1.1.0", map[string]string{"app.js": "console.log('1.1.0')"}, false)
	up2 := alice.upload("/api/plugins/upload", "file", "demo-plugin-1.1.0.zip", zip2, map[string]string{"changelog": "改进"})
	if up2.status != 201 {
		t.Fatalf("upload 1.1.0: %d %s", up2.status, up2.raw)
	}
	id2 := int64(up2.body["id"].(float64))
	if r := admin.request("POST", "/api/admin/versions/"+itoa(id2)+"/reject", map[string]any{"reason": "  "}); r.status != 400 {
		t.Fatalf("reject without reason: %d", r.status)
	}
	if r := admin.request("POST", "/api/admin/versions/"+itoa(id2)+"/reject", map[string]any{"reason": "缺少使用说明，请补充 README 后重新提交"}); r.status != 200 || r.body["status"] != "rejected" {
		t.Fatalf("reject: %d %s", r.status, r.raw)
	}
	my2 := alice.request("GET", "/api/me/plugins", nil)
	if !strings.Contains(string(my2.raw), `"status":"rejected"`) || !strings.Contains(string(my2.raw), "缺少使用说明") {
		t.Fatalf("me/plugins rejected missing note: %s", my2.raw)
	}
	if r := alice.request("GET", "/api/market/plugins", nil); len(r.body["plugins"].([]any)) != 1 {
		t.Fatalf("rejected leaked into market")
	}
	if r := alice.request("DELETE", "/api/me/plugins/demo-plugin/versions/1.1.0", nil); r.status != 200 {
		t.Fatalf("delete rejected: %d %s", r.status, r.raw)
	}
	// 已通过版本作者不能删
	if r := alice.request("DELETE", "/api/me/plugins/demo-plugin/versions/1.0.0", nil); r.status != 409 {
		t.Fatalf("delete approved should 409: %d", r.status)
	}

	// ---- 0.9.0 通过后不成为最新；1.2.0 通过成为最新；撤回 / 恢复 ----
	zip09 := makePluginZip(t, "demo-plugin", "0.9.0", nil, false)
	up09 := alice.upload("/api/plugins/upload", "file", "demo-plugin-0.9.0.zip", zip09, nil)
	id09 := int64(up09.body["id"].(float64))
	if r := admin.request("POST", "/api/admin/versions/"+itoa(id09)+"/approve", map[string]any{}); r.status != 200 {
		t.Fatalf("approve 0.9.0: %d %s", r.status, r.raw)
	}
	if r := alice.request("GET", "/api/market/plugins/demo-plugin", nil); r.body["plugin"].(map[string]any)["version"] != "1.0.0" {
		t.Fatalf("0.9.0 should not become latest: %s", r.raw)
	}
	zip12 := makePluginZip(t, "demo-plugin", "1.2.0", nil, false)
	up12 := alice.upload("/api/plugins/upload", "file", "demo-plugin-1.2.0.zip", zip12, nil)
	id12 := int64(up12.body["id"].(float64))
	if r := admin.request("POST", "/api/admin/versions/"+itoa(id12)+"/approve", map[string]any{}); r.status != 200 {
		t.Fatalf("approve 1.2.0: %d %s", r.status, r.raw)
	}
	detail := alice.request("GET", "/api/market/plugins/demo-plugin", nil).body["plugin"].(map[string]any)
	if detail["version"] != "1.2.0" || detail["versionCount"].(float64) != 3 {
		t.Fatalf("latest/versionCount wrong: %v", detail)
	}
	vs := detail["versions"].([]any)
	if vs[0].(map[string]any)["version"] != "1.2.0" || vs[2].(map[string]any)["version"] != "0.9.0" {
		t.Fatalf("versions order wrong: %v", vs)
	}
	// 撤回 1.2.0 → 最新回到 1.0.0；被撤回版本公开下载 404，管理员仍可下载
	if r := admin.request("POST", "/api/admin/versions/"+itoa(id12)+"/yank", map[string]any{}); r.status != 200 || r.body["status"] != "yanked" {
		t.Fatalf("yank 1.2.0: %d %s", r.status, r.raw)
	}
	if r := alice.request("GET", "/api/market/plugins/demo-plugin", nil); r.body["plugin"].(map[string]any)["version"] != "1.0.0" {
		t.Fatalf("latest after yank wrong: %s", r.raw)
	}
	if r := alice.do("GET", "/api/market/plugins/demo-plugin/versions/1.2.0/download", nil, "", false); r.status != 404 {
		t.Fatalf("yanked version download should 404: %d", r.status)
	}
	if r := admin.do("GET", "/api/admin/versions/"+itoa(id12)+"/download", nil, "", false); r.status != 200 || !bytes.Equal(r.raw, zip12) {
		t.Fatalf("admin download yanked: %d", r.status)
	}
	// 恢复 1.2.0 → 最新回到 1.2.0
	if r := admin.request("POST", "/api/admin/versions/"+itoa(id12)+"/restore", map[string]any{}); r.status != 200 || r.body["status"] != "approved" {
		t.Fatalf("restore 1.2.0: %d %s", r.status, r.raw)
	}
	if r := alice.request("GET", "/api/market/plugins/demo-plugin", nil); r.body["plugin"].(map[string]any)["version"] != "1.2.0" {
		t.Fatalf("latest after restore wrong: %s", r.raw)
	}
	// registry 跟随最新版本变化
	reg = alice.request("GET", "/api/market/registry.json", nil)
	ent = reg.body["plugins"].([]any)[0].(map[string]any)
	if ent["version"] != "1.2.0" || !strings.Contains(ent["downloadUrl"].(string), "/versions/1.2.0/download") {
		t.Fatalf("registry after restore: %v", ent)
	}
	// 新版本清空 / 校验签名可验证
	sigRaw2, _ := base64.StdEncoding.DecodeString(ent["signature"].(string))
	sum12 := sha256.Sum256(zip12)
	if !ed25519.Verify(srv.pub, []byte("demo-plugin\n1.2.0\n"+hex.EncodeToString(sum12[:])), sigRaw2) {
		t.Fatalf("registry signature does not verify")
	}
	// 公钥接口
	pk := alice.request("GET", "/api/market/public-key", nil)
	if pk.status != 200 || pk.body["algorithm"] != "ed25519" || pk.body["publicKey"] != base64.StdEncoding.EncodeToString(srv.pub) || !strings.HasSuffix(pk.body["registryUrl"].(string), "/api/market/registry.json") {
		t.Fatalf("public key: %s", pk.raw)
	}

	// 管理员统计与审计
	st := admin.request("GET", "/api/admin/stats", nil)
	stats := st.body["stats"].(map[string]any)
	if stats["plugins"].(float64) != 1 || stats["approvedPlugins"].(float64) != 1 || stats["pendingVersions"].(float64) != 0 {
		t.Fatalf("stats wrong: %s", st.raw)
	}
	audit := admin.request("GET", "/api/admin/audit", nil)
	if !strings.Contains(string(audit.raw), "plugin.approve") || !strings.Contains(string(audit.raw), "plugin.reject") {
		t.Fatalf("audit missing actions: %.300s", audit.raw)
	}
	// 管理员重启后签名密钥与数据保持一致
	pubBefore := srv.pub
	srv2, err := NewServer(srv.cfg)
	if err != nil {
		t.Fatalf("reopen server: %v", err)
	}
	if !bytes.Equal(srv2.pub, pubBefore) {
		t.Fatalf("signing key changed after restart")
	}
	srv2.Close()
}

// 存储文件路径在测试之间独立，以下辅助用于构造任意 zip 字节。
func makeZipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := newTestZip(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(content))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// 删除被拒 / 待审版本后，插件展示元数据应回退到剩余的最新版本（而不是保留被删版本的简介）。
func TestDeleteVersionRestoresPluginMetadata(t *testing.T) {
	_, ts := newTestServer(t)
	admin := newClient(t, ts)
	admin.mustLogin("admin", testAdminPass)
	alice := newClient(t, ts)
	alice.mustRegister("alice", "alice@example.com", "password123")

	build := func(version, desc string) []byte {
		dir := t.TempDir()
		pluginDir := filepath.Join(dir, "p")
		if err := os.MkdirAll(pluginDir, 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := `{"id":"meta-plugin","name":"Meta ` + version + `","version":"` + version + `","description":"` + desc + `","author":"a","permissions":["storage"]}`
		if err := os.WriteFile(filepath.Join(pluginDir, "plugin.json"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pluginDir, "index.html"), []byte("<h1>"+version+"</h1>"), 0o644); err != nil {
			t.Fatal(err)
		}
		res, err := pluginpkg.WriteZip(pluginDir, filepath.Join(dir, "out"))
		if err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(res.Path)
		return b
	}
	z1 := build("1.0.0", "第一版简介")
	up1 := alice.upload("/api/plugins/upload", "file", "meta-plugin-1.0.0.zip", z1, nil)
	if up1.status != 201 {
		t.Fatalf("upload 1.0.0: %d %s", up1.status, up1.raw)
	}
	if r := admin.request("POST", "/api/admin/versions/"+itoa(int64(up1.body["id"].(float64)))+"/approve", map[string]any{}); r.status != 200 {
		t.Fatalf("approve: %d %s", r.status, r.raw)
	}
	z2 := build("1.1.0", "第二版简介（未发布）")
	up2 := alice.upload("/api/plugins/upload", "file", "meta-plugin-1.1.0.zip", z2, nil)
	if up2.status != 201 {
		t.Fatalf("upload 1.1.0: %d %s", up2.status, up2.raw)
	}
	if r := alice.request("DELETE", "/api/me/plugins/meta-plugin/versions/1.1.0", nil); r.status != 200 {
		t.Fatalf("delete pending: %d %s", r.status, r.raw)
	}
	r := alice.request("GET", "/api/me/plugins", nil)
	if !strings.Contains(string(r.raw), "第一版简介") || strings.Contains(string(r.raw), "未发布") {
		t.Fatalf("metadata not restored after delete: %s", r.raw)
	}
}

// TestUpdateFileUploadAndServe 验证官网托管 MyGo 自动更新文件：管理员上传、公开读取与权限/文件名校验。
func TestUpdateFileUploadAndServe(t *testing.T) {
	_, ts := newTestServer(t)
	admin := newClient(t, ts)
	admin.mustLogin("admin", testAdminPass)
	user := newClient(t, ts)
	user.mustRegister("dave", "dave@example.com", "dave-password-1")

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for name, content := range map[string]string{
		"update-windows-amd64.json":        `{"version":"0.17.0","url":"https://kite.example.com/updates/kite-0.17.0-windows-amd64.tar.gz"}`,
		"kite-0.17.0-windows-amd64.tar.gz": "fake-update-archive-bytes",
	} {
		fw, err := mw.CreateFormFile("files", name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write([]byte(content))
	}
	_ = mw.Close()
	// 普通用户不能上传
	fd := buf.Bytes()
	req, _ := http.NewRequest("POST", ts.URL+"/api/admin/updates", bytes.NewReader(fd))
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Kite-Site", "1")
	// 无管理员 cookie → 401
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 401 {
		t.Fatalf("anon upload updates = %d, want 401", res.StatusCode)
	}
	// 管理员上传多个文件
	req, _ = http.NewRequest("POST", ts.URL+"/api/admin/updates", bytes.NewReader(fd))
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Kite-Site", "1")
	for _, c := range admin.http.Jar.Cookies(req.URL) {
		req.AddCookie(c)
	}
	res, err = admin.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusCreated || !strings.Contains(string(raw), "update-windows-amd64.json") || !strings.Contains(string(raw), "kite-0.17.0-windows-amd64.tar.gz") {
		t.Fatalf("upload updates = %d %s", res.StatusCode, raw)
	}

	// 公开读取
	got := user.do("GET", "/api/updates/update-windows-amd64.json", nil, "", false)
	if got.status != 200 || !strings.Contains(string(got.raw), `"version":"0.17.0"`) || !strings.Contains(got.header.Get("Content-Type"), "application/json") {
		t.Fatalf("get update manifest = %d %q %s", got.status, got.header.Get("Content-Type"), got.raw)
	}
	arc := user.do("GET", "/api/updates/kite-0.17.0-windows-amd64.tar.gz", nil, "", false)
	if arc.status != 200 || string(arc.raw) != "fake-update-archive-bytes" {
		t.Fatalf("get update archive = %d %q", arc.status, arc.raw)
	}
	// 不存在 / 非法名字
	if r := user.do("GET", "/api/updates/nope.json", nil, "", false); r.status != 404 {
		t.Fatalf("missing update = %d", r.status)
	}
	if r := user.do("GET", "/api/updates/evil.exe", nil, "", false); r.status != 400 {
		t.Fatalf("invalid update suffix = %d", r.status)
	}
	if r := user.do("GET", "/api/updates/..%2Fsecret.json", nil, "", false); r.status != 400 && r.status != 404 {
		t.Fatalf("traversal update = %d", r.status)
	}
	// 管理员列表
	list := admin.request("GET", "/api/admin/updates", nil)
	if list.status != 200 || !strings.Contains(string(list.raw), "update-windows-amd64.json") || !strings.Contains(string(list.raw), "isManifest\":true") {
		t.Fatalf("admin list updates = %d %s", list.status, list.raw)
	}
	// 普通用户不能访问管理列表
	if r := user.request("GET", "/api/admin/updates", nil); r.status != 403 {
		t.Fatalf("non-admin list updates = %d", r.status)
	}
	// 上传非法文件名被拒绝
	var bad bytes.Buffer
	bm := multipart.NewWriter(&bad)
	fw, _ := bm.CreateFormFile("files", "evil.exe")
	_, _ = fw.Write([]byte("x"))
	_ = bm.Close()
	req, _ = http.NewRequest("POST", ts.URL+"/api/admin/updates", &bad)
	req.Header.Set("Content-Type", bm.FormDataContentType())
	req.Header.Set("X-Kite-Site", "1")
	for _, c := range admin.http.Jar.Cookies(req.URL) {
		req.AddCookie(c)
	}
	res, err = admin.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 400 {
		t.Fatalf("bad update filename = %d, want 400", res.StatusCode)
	}
}
