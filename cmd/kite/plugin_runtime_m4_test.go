package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo"
)

func m4Do(t *testing.T, hc *http.Client, method, target, token string, body any) (int, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		switch v := body.(type) {
		case []byte:
			rdr = bytes.NewReader(v)
		default:
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
	}
	req, err := http.NewRequest(method, target, rdr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		if _, ok := body.([]byte); !ok {
			req.Header.Set("Content-Type", "application/json")
		}
	}
	if token != "" {
		req.Header.Set("X-Kite-Token", token)
	}
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, target, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func m4JSON(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("json: %v (%s)", err, raw)
	}
	return m
}

func m4Upload(t *testing.T, hc *http.Client, target, token string, payload []byte) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, target, bytes.NewReader(payload))
	req.Header.Set("X-Kite-Token", token)
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

// ---------- secrets ----------

func TestSecretsRuntimeVault(t *testing.T) {
	oldOS := hostSecretsOS
	hostSecretsOS = false
	t.Cleanup(func() { hostSecretsOS = oldOS })

	h := setupRuntimeHarness(t, map[string]struct {
		manifest string
		approved bool
	}{
		"secplug": {`{"id":"secplug","name":"Sec","version":"1.0.0","permissions":["secrets"]}`, true},
		"noscope": {`{"id":"noscope","name":"No","version":"1.0.0","permissions":["storage"]}`, true},
	})
	tok := pluginToken("secplug")
	hc := h.server.Client()

	code, raw := m4Do(t, hc, http.MethodPost, h.server.URL+"/api/secrets/set", tok, map[string]any{"key": "apiToken", "value": "plain-secret-xyz"})
	if code != 200 {
		t.Fatalf("set secret: %d %s", code, raw)
	}
	// 磁盘上不应出现明文
	disk, err := os.ReadFile(filepath.Join(configDir(), "plugin-data", "secplug", "secrets.json"))
	if err != nil {
		t.Fatalf("read secrets file: %v", err)
	}
	if bytes.Contains(disk, []byte("plain-secret-xyz")) || !bytes.Contains(disk, []byte("enc:v1:")) {
		t.Fatalf("secret file should be encrypted at rest: %s", disk)
	}

	code, raw = m4Do(t, hc, http.MethodGet, h.server.URL+"/api/secrets/list", tok, nil)
	if code != 200 {
		t.Fatalf("list secrets: %d %s", code, raw)
	}
	listRaw := string(raw)
	if !strings.Contains(listRaw, "apiToken") || strings.Contains(listRaw, "plain-secret-xyz") {
		t.Fatalf("list should include key metadata only: %s", listRaw)
	}

	code, raw = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/secrets/get", tok, map[string]any{"key": "apiToken"})
	if code != 200 {
		t.Fatalf("get secret: %d %s", code, raw)
	}
	if got := m4JSON(t, raw)["value"]; got != "plain-secret-xyz" {
		t.Fatalf("secret value mismatch: %v", got)
	}

	// secretRef 解析（secrets: / vault: 与 settings: 兼容）
	if v := resolveSecretRef("secplug", "secrets:apiToken", ""); v != "plain-secret-xyz" {
		t.Fatalf("secrets ref = %q", v)
	}
	if v := resolveSecretRef("secplug", "vault:apiToken", "fallback"); v != "plain-secret-xyz" {
		t.Fatalf("vault ref = %q", v)
	}
	if v := resolveSecretRef("secplug", "secrets:missing", "fallback"); v != "fallback" {
		t.Fatalf("missing ref fallback = %q", v)
	}

	// 无权限插件被拒绝
	code, _ = m4Do(t, hc, http.MethodGet, h.server.URL+"/api/secrets/list", pluginToken("noscope"), nil)
	if code != http.StatusForbidden {
		t.Fatalf("no-scope secrets list should be 403, got %d", code)
	}

	// 无效 key
	code, _ = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/secrets/set", tok, map[string]any{"key": "../bad key", "value": "x"})
	if code != http.StatusBadRequest {
		t.Fatalf("invalid secret key should be 400, got %d", code)
	}

	code, raw = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/secrets/remove", tok, map[string]any{"key": "apiToken"})
	if code != 200 || !strings.Contains(string(raw), `"removed":true`) {
		t.Fatalf("remove secret: %d %s", code, raw)
	}
	code, _ = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/secrets/get", tok, map[string]any{"key": "apiToken"})
	if code != http.StatusNotFound {
		t.Fatalf("removed secret should be 404, got %d", code)
	}
}

// ---------- filesystem ----------

func TestFilesystemRuntimeGrantsWatchAndLimits(t *testing.T) {
	h := setupRuntimeHarness(t, map[string]struct {
		manifest string
		approved bool
	}{
		"fsplug": {`{"id":"fsplug","name":"FS","version":"1.0.0","permissions":["filesystem"]}`, true},
		"nofs":   {`{"id":"nofs","name":"NoFS","version":"1.0.0","permissions":["storage"]}`, true},
	})
	tok := pluginToken("fsplug")
	hc := h.server.Client()
	root := t.TempDir()
	oldPick := fsPickFunc
	fsPickFunc = func(opts mygo.OpenDialogOptions) ([]string, error) { return []string{root}, nil }
	t.Cleanup(func() { fsPickFunc = oldPick })

	// 无权限插件访问 /api/fs/*（路径映射到 filesystem scope）
	code, _ := m4Do(t, hc, http.MethodGet, h.server.URL+"/api/fs/grants", pluginToken("nofs"), nil)
	if code != http.StatusForbidden {
		t.Fatalf("no-scope fs should be 403, got %d", code)
	}

	code, raw := m4Do(t, hc, http.MethodPost, h.server.URL+"/api/fs/pick", tok, map[string]any{"mode": "directory", "access": "write", "title": "选择目录"})
	if code != 200 {
		t.Fatalf("pick dir: %d %s", code, raw)
	}
	grants := m4JSON(t, raw)["grants"].([]any)
	if len(grants) != 1 {
		t.Fatalf("expected 1 grant, got %v", grants)
	}
	gid := grants[0].(map[string]any)["grantId"].(string)

	// 写入 + 读取 + stat
	code, raw = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/fs/write", tok, map[string]any{"grantId": gid, "path": "sub/a.txt", "text": "hello-fs"})
	if code != 200 {
		t.Fatalf("write: %d %s", code, raw)
	}
	code, raw = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/fs/read", tok, map[string]any{"grantId": gid, "path": "sub/a.txt"})
	if code != 200 {
		t.Fatalf("read: %d %s", code, raw)
	}
	rd := m4JSON(t, raw)
	if rd["text"] != "hello-fs" || rd["encoding"] != "utf8" {
		t.Fatalf("read result: %v", rd)
	}
	code, raw = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/fs/stat", tok, map[string]any{"grantId": gid, "path": "sub/a.txt"})
	if code != 200 {
		t.Fatalf("stat: %d %s", code, raw)
	}
	if st := m4JSON(t, raw)["entry"].(map[string]any); st["size"].(float64) != 8 || st["isDir"].(bool) {
		t.Fatalf("stat entry: %v", st)
	}
	// 递归列表
	code, raw = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/fs/list", tok, map[string]any{"grantId": gid, "recursive": true})
	if code != 200 {
		t.Fatalf("list: %d %s", code, raw)
	}
	if !strings.Contains(string(raw), `"sub/a.txt"`) {
		t.Fatalf("recursive list missing file: %s", raw)
	}

	// 下载与上传
	code, raw = m4Do(t, hc, http.MethodGet, h.server.URL+"/api/fs/download?grantId="+url.QueryEscape(gid)+"&path=sub/a.txt", tok, nil)
	if code != 200 || string(raw) != "hello-fs" {
		t.Fatalf("download: %d %q", code, raw)
	}
	payload := []byte{0x00, 0x01, 0xff, 0xfe, 'b', 'i', 'n'}
	code, raw = m4Upload(t, hc, h.server.URL+"/api/fs/upload?grantId="+url.QueryEscape(gid)+"&path=sub/b.bin", tok, payload)
	if code != 200 {
		t.Fatalf("upload: %d %s", code, raw)
	}
	code, raw = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/fs/read", tok, map[string]any{"grantId": gid, "path": "sub/b.bin", "binary": true})
	if code != 200 {
		t.Fatalf("read bytes: %d %s", code, raw)
	}
	gotBin, _ := base64.StdEncoding.DecodeString(m4JSON(t, raw)["base64"].(string))
	if !bytes.Equal(gotBin, payload) {
		t.Fatalf("binary mismatch: %v", gotBin)
	}

	// mkdir / rename
	code, raw = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/fs/mkdir", tok, map[string]any{"grantId": gid, "path": "newdir", "recursive": true})
	if code != 200 {
		t.Fatalf("mkdir: %d %s", code, raw)
	}
	code, raw = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/fs/rename", tok, map[string]any{"grantId": gid, "from": "sub/a.txt", "to": "sub/c.txt"})
	if code != 200 {
		t.Fatalf("rename: %d %s", code, raw)
	}

	// 路径逃逸与绝对路径被拒绝
	for _, p := range []string{"../escape.txt", "..\\escape.txt", "sub/../../escape.txt", filepath.Join(root, "abs.txt"), "/etc/passwd"} {
		code, _ = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/fs/write", tok, map[string]any{"grantId": gid, "path": p, "text": "bad"})
		if code != http.StatusBadRequest {
			t.Fatalf("escape path %q should be 400, got %d", p, code)
		}
	}

	// 回收站删除（非永久）后原文件消失但宿主回收目录存在副本
	code, raw = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/fs/remove", tok, map[string]any{"grantId": gid, "path": "sub/c.txt"})
	if code != 200 || !strings.Contains(string(raw), `"trashed":true`) {
		t.Fatalf("remove to trash: %d %s", code, raw)
	}
	if _, err := os.Stat(filepath.Join(root, "sub", "c.txt")); !os.IsNotExist(err) {
		t.Fatalf("file should be removed from grant: %v", err)
	}
	trashFound := false
	_ = filepath.WalkDir(filepath.Join(configDir(), "trash"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(d.Name(), "c.txt") {
			trashFound = true
		}
		return nil
	})
	if !trashFound {
		t.Fatalf("trashed file not found under configDir/trash")
	}

	// 只读授权不能写入
	fsPickFunc = func(opts mygo.OpenDialogOptions) ([]string, error) { return []string{root}, nil }
	code, raw = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/fs/pick", tok, map[string]any{"mode": "directory", "access": "read"})
	if code != 200 {
		t.Fatalf("pick readonly: %d %s", code, raw)
	}
	roGID := m4JSON(t, raw)["grants"].([]any)[0].(map[string]any)["grantId"].(string)
	code, _ = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/fs/write", tok, map[string]any{"grantId": roGID, "path": "ro.txt", "text": "x"})
	if code != http.StatusForbidden {
		t.Fatalf("readonly write should be 403, got %d", code)
	}

	// watcher：经 /api/stream kind fs.watch
	ws := dialPluginStream(t, h.server.URL, tok)
	watchOpen := fmt.Sprintf(`{"op":"open","id":"fw1","kind":"fs.watch","grantId":%q,"path":"","recursive":true}`, gid)
	if err := ws.Write(context.Background(), websocket.MessageText, []byte(watchOpen)); err != nil {
		t.Fatalf("watch open write: %v", err)
	}
	opened := false
	for i := 0; i < 3 && !opened; i++ {
		msg := readStreamMsg(t, ws, 5*time.Second)
		if msg["op"] == "opened" {
			opened = true
		} else if msg["op"] == "error" {
			t.Fatalf("watch open error: %v", msg)
		}
	}
	if !opened {
		t.Fatalf("watch did not open")
	}
	time.Sleep(150 * time.Millisecond)
	if err := os.WriteFile(filepath.Join(root, "watched.txt"), []byte("change"), 0o644); err != nil {
		t.Fatalf("write watched file: %v", err)
	}
	seenWatch := false
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !seenWatch {
		ctx, cancel := context.WithTimeout(context.Background(), time.Until(deadline))
		_, rawMsg, err := ws.Read(ctx)
		cancel()
		if err != nil {
			break
		}
		var msg map[string]any
		if json.Unmarshal(rawMsg, &msg) != nil || msg["op"] != "data" || msg["stream"] != "fs" {
			continue
		}
		payloadBytes, _ := base64.StdEncoding.DecodeString(fmt.Sprint(msg["data"]))
		var ev map[string]any
		if json.Unmarshal(payloadBytes, &ev) == nil && ev["path"] == "watched.txt" {
			seenWatch = true
		}
	}
	if !seenWatch {
		t.Fatalf("did not receive fs watch event for watched.txt")
	}
	// 撤销授权后 watcher 关闭且后续操作失败
	_ = ws.Write(context.Background(), websocket.MessageText, []byte(fmt.Sprintf(`{"op":"close","id":"fw1"}`)))
	_ = ws.Close(websocket.StatusNormalClosure, "done")

	code, _ = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/fs/revoke", tok, map[string]any{"grantId": gid})
	if code != 200 {
		t.Fatalf("revoke: %d", code)
	}
	code, _ = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/fs/list", tok, map[string]any{"grantId": gid})
	if code != http.StatusBadRequest {
		t.Fatalf("revoked grant list should be 400, got %d", code)
	}
}

// ---------- oauth ----------

func TestOAuthRuntimePKCEInjectionRefreshAndLogout(t *testing.T) {
	oldOS := hostSecretsOS
	hostSecretsOS = false
	oldOpen := oauthOpenBrowser
	t.Cleanup(func() {
		hostSecretsOS = oldOS
		oauthOpenBrowser = oldOpen
	})

	var mu sync.Mutex
	refreshCalls := 0
	lastAuthHeader := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			_ = r.ParseForm()
			mu.Lock()
			defer mu.Unlock()
			if r.Form.Get("grant_type") == "authorization_code" {
				if r.Form.Get("code") != "testcode" || r.Form.Get("redirect_uri") == "" || r.Form.Get("code_verifier") == "" {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = io.WriteString(w, `{"error":"invalid_request"}`)
					return
				}
				if r.Form.Get("client_secret") != "csecret" {
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = io.WriteString(w, `{"error":"invalid_client"}`)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"access_token":"tok-1","refresh_token":"ref-1","token_type":"Bearer","expires_in":3600}`)
				return
			}
			if r.Form.Get("grant_type") == "refresh_token" {
				refreshCalls++
				if r.Form.Get("refresh_token") != "ref-1" {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"access_token":"tok-2","refresh_token":"ref-2","token_type":"Bearer","expires_in":3600}`)
				return
			}
			w.WriteHeader(http.StatusBadRequest)
		case "/userinfo":
			if r.Header.Get("Authorization") != "Bearer tok-1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"login":"octo"}`)
		case "/api/data":
			mu.Lock()
			lastAuthHeader = r.Header.Get("Authorization")
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"ok":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	oauthOpenBrowser = func(authURL string) error {
		u, err := url.Parse(authURL)
		if err != nil {
			return err
		}
		q := u.Query()
		if q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256" || q.Get("state") == "" {
			return fmt.Errorf("missing pkce/state in auth url: %s", authURL)
		}
		redirect := q.Get("redirect_uri")
		state := q.Get("state")
		go func() {
			time.Sleep(50 * time.Millisecond)
			resp, err := http.Get(redirect + "?code=testcode&state=" + url.QueryEscape(state))
			if err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
			}
		}()
		return nil
	}

	h := setupRuntimeHarness(t, map[string]struct {
		manifest string
		approved bool
	}{
		"oauthplug": {`{"id":"oauthplug","name":"OAuth","version":"1.0.0","permissions":["oauth","http"]}`, true},
		"noauth":    {`{"id":"noauth","name":"No","version":"1.0.0","permissions":["http"]}`, true},
	})
	tok := pluginToken("oauthplug")
	hc := h.server.Client()

	// 无 oauth 权限 → 403
	code, _ := m4Do(t, hc, http.MethodPost, h.server.URL+"/api/oauth/authorize", pluginToken("noauth"), map[string]any{"provider": "test"})
	if code != http.StatusForbidden {
		t.Fatalf("no-scope oauth authorize should be 403, got %d", code)
	}

	code, raw := m4Do(t, hc, http.MethodPost, h.server.URL+"/api/oauth/authorize", tok, map[string]any{
		"provider":         "test",
		"authorizationUrl": srv.URL + "/authorize",
		"tokenUrl":         srv.URL + "/token",
		"userinfoUrl":      srv.URL + "/userinfo",
		"clientId":         "cid",
		"clientSecret":     "csecret",
		"scopes":           []string{"read", "write"},
		"pkce":             true,
	})
	if code != 200 {
		t.Fatalf("authorize: %d %s", code, raw)
	}
	if strings.Contains(string(raw), "tok-1") || strings.Contains(string(raw), "ref-1") {
		t.Fatalf("authorize response leaked token: %s", raw)
	}
	authRes := m4JSON(t, raw)
	if authRes["authorized"] != true || authRes["account"] != "octo" {
		t.Fatalf("authorize result: %v", authRes)
	}

	code, raw = m4Do(t, hc, http.MethodGet, h.server.URL+"/api/oauth/status?provider=test", tok, nil)
	if code != 200 {
		t.Fatalf("status: %d %s", code, raw)
	}
	st := m4JSON(t, raw)
	if st["authorized"] != true || st["expired"] != false || st["configured"] != true {
		t.Fatalf("status result: %v", st)
	}

	// auth: oauth:test 注入 Authorization，响应不含令牌
	code, raw = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/http/request", tok, map[string]any{
		"url": srv.URL + "/api/data", "auth": "oauth:test",
	})
	if code != 200 {
		t.Fatalf("http request with oauth: %d %s", code, raw)
	}
	mu.Lock()
	hdr := lastAuthHeader
	mu.Unlock()
	if hdr != "Bearer tok-1" {
		t.Fatalf("upstream Authorization = %q", hdr)
	}

	// 非白名单主机拒绝注入（不应发起请求）
	code, _ = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/http/request", tok, map[string]any{
		"url": "http://example.com/", "auth": "oauth:test",
	})
	if code != http.StatusForbidden {
		t.Fatalf("disallowed host should be 403, got %d", code)
	}

	// 令牌过期后自动刷新，并注入新令牌
	if err := hostSecretSet(pluginOAuthSecretKey("oauthplug", "test", "expires_at"), []byte("1")); err != nil {
		t.Fatalf("expire token: %v", err)
	}
	code, raw = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/http/request", tok, map[string]any{
		"url": srv.URL + "/api/data", "auth": "oauth:test",
	})
	if code != 200 {
		t.Fatalf("http request after expiry: %d %s", code, raw)
	}
	mu.Lock()
	hdr = lastAuthHeader
	refreshed := refreshCalls
	mu.Unlock()
	if refreshed < 1 || hdr != "Bearer tok-2" {
		t.Fatalf("expected refresh to tok-2: refreshCalls=%d hdr=%q", refreshed, hdr)
	}

	code, raw = m4Do(t, hc, http.MethodPost, h.server.URL+"/api/oauth/logout", tok, map[string]any{"provider": "test"})
	if code != 200 || !strings.Contains(string(raw), `"authorized":false`) {
		t.Fatalf("logout: %d %s", code, raw)
	}
	code, raw = m4Do(t, hc, http.MethodGet, h.server.URL+"/api/oauth/status?provider=test", tok, nil)
	if code != 200 || m4JSON(t, raw)["authorized"] != false {
		t.Fatalf("status after logout: %d %s", code, raw)
	}
}

// ---------- socket ----------

func TestSocketRuntimeTCPAndUDP(t *testing.T) {
	// TCP echo
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()
	// UDP echo
	udpConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer udpConn.Close()
	go func() {
		buf := make([]byte, 2048)
		for {
			n, addr, err := udpConn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			_, _ = udpConn.WriteToUDP(buf[:n], addr)
		}
	}()

	h := setupRuntimeHarness(t, map[string]struct {
		manifest string
		approved bool
	}{
		"sockplug":  {`{"id":"sockplug","name":"Socket","version":"1.0.0","permissions":["socket"]}`, true},
		"agentonly": {`{"id":"agentonly","name":"AgentOnly","version":"1.0.0","permissions":["agent"]}`, true},
	})
	tok := pluginToken("sockplug")
	ws := dialPluginStream(t, h.server.URL, tok)
	defer ws.CloseNow()

	tcpAddr := ln.Addr().(*net.TCPAddr)
	openMsg := fmt.Sprintf(`{"op":"open","id":"t1","kind":"socket.tcp","host":"127.0.0.1","port":%d}`, tcpAddr.Port)
	_ = ws.Write(context.Background(), websocket.MessageText, []byte(openMsg))
	opened := false
	for i := 0; i < 3 && !opened; i++ {
		msg := readStreamMsg(t, ws, 5*time.Second)
		if msg["op"] == "opened" {
			opened = true
		} else if msg["op"] == "error" {
			t.Fatalf("socket open error: %v", msg)
		}
	}
	if !opened {
		t.Fatalf("socket channel did not open")
	}
	_ = ws.Write(context.Background(), websocket.MessageText, []byte(`{"op":"send","id":"t1","data":"`+base64.StdEncoding.EncodeToString([]byte("ping-tcp"))+`"}`))
	msg := readStreamMsg(t, ws, 5*time.Second)
	if msg["op"] != "data" {
		t.Fatalf("socket echo expected data, got %v", msg)
	}
	got, _ := base64.StdEncoding.DecodeString(fmt.Sprint(msg["data"]))
	if string(got) != "ping-tcp" {
		t.Fatalf("tcp echo mismatch: %q", got)
	}
	_ = ws.Write(context.Background(), websocket.MessageText, []byte(`{"op":"close","id":"t1"}`))

	// UDP
	udpAddr := udpConn.LocalAddr().(*net.UDPAddr)
	openUDP := fmt.Sprintf(`{"op":"open","id":"u1","kind":"socket.udp","host":"127.0.0.1","port":%d}`, udpAddr.Port)
	_ = ws.Write(context.Background(), websocket.MessageText, []byte(openUDP))
	opened = false
	for i := 0; i < 3 && !opened; i++ {
		msg := readStreamMsg(t, ws, 5*time.Second)
		if msg["op"] == "opened" {
			opened = true
		} else if msg["op"] == "error" {
			t.Fatalf("udp open error: %v", msg)
		}
	}
	if !opened {
		t.Fatalf("udp channel did not open")
	}
	_ = ws.Write(context.Background(), websocket.MessageText, []byte(`{"op":"send","id":"u1","data":"`+base64.StdEncoding.EncodeToString([]byte("ping-udp"))+`"}`))
	msg = readStreamMsg(t, ws, 5*time.Second)
	if msg["op"] != "data" {
		t.Fatalf("udp echo expected data, got %v", msg)
	}
	got, _ = base64.StdEncoding.DecodeString(fmt.Sprint(msg["data"]))
	if string(got) != "ping-udp" {
		t.Fatalf("udp echo mismatch: %q", got)
	}
	_ = ws.Write(context.Background(), websocket.MessageText, []byte(`{"op":"close","id":"u1"}`))

	// 无 socket 权限的插件（有 agent 流资格）打开 socket 通道被拒绝
	ws2 := dialPluginStream(t, h.server.URL, pluginToken("agentonly"))
	defer ws2.CloseNow()
	_ = ws2.Write(context.Background(), websocket.MessageText, []byte(openMsg))
	msg = readStreamMsg(t, ws2, 5*time.Second)
	if msg["op"] != "error" || !strings.Contains(fmt.Sprint(msg["message"]), "socket") {
		t.Fatalf("no-scope socket open should error, got %v", msg)
	}
}
