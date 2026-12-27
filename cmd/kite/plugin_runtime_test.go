package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"kite/internal/pluginpkg"
)

type runtimeHarness struct {
	mux    *http.ServeMux
	server *httptest.Server
}

func setupRuntimeHarness(t *testing.T, plugins map[string]struct {
	manifest string
	approved bool
}) *runtimeHarness {
	t.Helper()
	setupPluginTestEnv(t)
	initStorageSubsystem()
	resetCommandSubsystemForTest()
	for id, p := range plugins {
		writePluginFile(t, id, "plugin.json", []byte(p.manifest))
	}
	loadPlugins()
	for id, p := range plugins {
		if !p.approved {
			continue
		}
		pl := findPlugin(id)
		if pl == nil {
			t.Fatalf("plugin %s not loaded", id)
		}
		updateConfig(func(c *AppConfig) {
			if c.ApprovedPlugins == nil {
				c.ApprovedPlugins = map[string]string{}
			}
			c.ApprovedPlugins[id] = permissionSig(pl.Permissions)
		})
	}
	mux := http.NewServeMux()
	registerRuntimeRoutes(mux)
	mux.HandleFunc("/api/llm/models", handleLLMModels)
	srv := httptest.NewServer(guardedHandler(mux))
	t.Cleanup(srv.Close)
	return &runtimeHarness{mux: mux, server: srv}
}

func postJSONToServer(t *testing.T, hc *http.Client, url, token string, body any) (*http.Response, []byte) {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("X-Kite-Token", token)
	}
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp, raw
}

func TestHTTPRuntimeScopeStreamProxyAndDownload(t *testing.T) {
	var mu sync.Mutex
	lastHasToken := true
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/echo":
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			lastHasToken = r.Header.Get("X-Kite-Token") != ""
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"method": r.Method, "body": string(body), "xTest": r.Header.Get("X-Test"), "hasToken": r.Header.Get("X-Kite-Token") != "",
			})
		case "/sse":
			w.Header().Set("Content-Type", "text/event-stream")
			fl := w.(http.Flusher)
			fmt.Fprint(w, "data: hi\n\n")
			fl.Flush()
			fmt.Fprint(w, "event: done\ndata: bye\n\n")
			fl.Flush()
		case "/file":
			_, _ = io.WriteString(w, "download-body-123")
		case "/redirect":
			http.Redirect(w, r, "/echo", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	h := setupRuntimeHarness(t, map[string]struct {
		manifest string
		approved bool
	}{
		"netplug": {`{"id":"netplug","name":"Net","version":"1.0.0","permissions":["http"]}`, true},
		"noscope": {`{"id":"noscope","name":"No","version":"1.0.0","permissions":["storage"]}`, true},
	})
	tok := pluginToken("netplug")
	hc := h.server.Client()

	// /api/http/request：自定义头、方法、body；插件 token 不能被转发给上游
	resp, raw := postJSONToServer(t, hc, h.server.URL+"/api/http/request", tok, map[string]any{
		"url": upstream.URL + "/echo", "method": "POST", "bodyText": "hello", "headers": map[string]string{"X-Test": "yes"},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("request status=%d body=%s", resp.StatusCode, raw)
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	if out["status"].(float64) != 200 || !strings.Contains(out["bodyText"].(string), `"method":"POST"`) || !strings.Contains(out["bodyText"].(string), `"xTest":"yes"`) {
		t.Fatalf("unexpected request result: %s", raw)
	}
	if strings.Contains(out["bodyText"].(string), `"hasToken":true`) {
		t.Fatalf("plugin token leaked to upstream: %s", raw)
	}
	mu.Lock()
	_ = lastHasToken
	mu.Unlock()

	// 无权限插件被拒
	resp, _ = postJSONToServer(t, hc, h.server.URL+"/api/http/request", pluginToken("noscope"), map[string]any{"url": upstream.URL + "/echo"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for plugin without http scope, got %d", resp.StatusCode)
	}

	// 重定向跟随
	resp, raw = postJSONToServer(t, hc, h.server.URL+"/api/http/request", tok, map[string]any{"url": upstream.URL + "/redirect"})
	if resp.StatusCode != 200 || !strings.Contains(string(raw), `"status":200`) || !strings.Contains(string(raw), "finalUrl") {
		t.Fatalf("redirect failed: %d %s", resp.StatusCode, raw)
	}

	// 流式代理（SSE）
	meta, _ := json.Marshal(map[string]any{"url": upstream.URL + "/sse", "method": "GET"})
	req, _ := http.NewRequest(http.MethodPost, h.server.URL+"/api/http/proxy", nil)
	req.Header.Set("X-Kite-Token", tok)
	req.Header.Set("X-Kite-Fetch", base64.StdEncoding.EncodeToString(meta))
	pr, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	streamBody, _ := io.ReadAll(pr.Body)
	pr.Body.Close()
	if pr.StatusCode != 200 || !strings.Contains(string(streamBody), "data: hi") || !strings.Contains(string(streamBody), "event: done") {
		t.Fatalf("proxy stream unexpected: %d %q", pr.StatusCode, streamBody)
	}

	// 下载到插件 data 目录
	resp, raw = postJSONToServer(t, hc, h.server.URL+"/api/http/download", tok, map[string]any{
		"url": upstream.URL + "/file", "dest": "dl/test.txt",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("download failed: %d %s", resp.StatusCode, raw)
	}
	dataDir, _, _ := pluginStorageDirs("netplug")
	got, err := os.ReadFile(filepath.Join(dataDir, "dl", "test.txt"))
	if err != nil || string(got) != "download-body-123" {
		t.Fatalf("downloaded file mismatch: %v %q", err, got)
	}
	// 下载路径穿越被拒
	resp, _ = postJSONToServer(t, hc, h.server.URL+"/api/http/download", tok, map[string]any{
		"url": upstream.URL + "/file", "dest": "../escape.txt",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for path traversal, got %d", resp.StatusCode)
	}
}

// ---------- SSH 测试服务器 ----------

type testSSHServer struct {
	addr          string
	hostSigner    ssh.Signer
	mu            sync.Mutex
	commands      []string
	directTargets []string
	innerTarget   string // direct-tcpip 访问 inner.test:22 时实际拨号的目标地址（测试跳板机路由）
	ln            net.Listener
	baseDir       string
}

func startTestSSHServer(t *testing.T) *testSSHServer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if c.User() == "ops" && string(pass) == "secret-pass" {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("invalid credentials")
		},
	}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &testSSHServer{addr: ln.Addr().String(), hostSigner: signer, ln: ln, baseDir: t.TempDir()}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.handleConn(conn, cfg)
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return s
}

func (s *testSSHServer) handleConn(netConn net.Conn, cfg *ssh.ServerConfig) {
	sc, chans, reqs, err := ssh.NewServerConn(netConn, cfg)
	if err != nil {
		_ = netConn.Close()
		return
	}
	defer sc.Close()
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		switch nc.ChannelType() {
		case "direct-tcpip":
			var payload struct {
				Host       string
				Port       uint32
				OriginHost string
				OriginPort uint32
			}
			if err := ssh.Unmarshal(nc.ExtraData(), &payload); err != nil {
				_ = nc.Reject(ssh.ConnectionFailed, "bad payload")
				continue
			}
			requested := net.JoinHostPort(payload.Host, fmt.Sprintf("%d", payload.Port))
			s.mu.Lock()
			s.directTargets = append(s.directTargets, requested)
			inner := s.innerTarget
			s.mu.Unlock()
			target := requested
			if payload.Host == "inner.test" && payload.Port == 22 && inner != "" {
				target = inner
			}
			conn, derr := net.DialTimeout("tcp", target, 3*time.Second)
			if derr != nil {
				_ = nc.Reject(ssh.ConnectionFailed, "dial failed")
				continue
			}
			ch, chReqs, aerr := nc.Accept()
			if aerr != nil {
				_ = conn.Close()
				continue
			}
			go ssh.DiscardRequests(chReqs)
			go func() {
				done := make(chan struct{}, 2)
				go func() {
					_, _ = io.Copy(ch, conn)
					if cw, ok := ch.(interface{ CloseWrite() error }); ok {
						_ = cw.CloseWrite()
					}
					done <- struct{}{}
				}()
				go func() {
					_, _ = io.Copy(conn, ch)
					if cw, ok := conn.(interface{ CloseWrite() error }); ok {
						_ = cw.CloseWrite()
					}
					done <- struct{}{}
				}()
				<-done
				<-done
				_ = ch.Close()
				_ = conn.Close()
			}()
		case "session":
			ch, requests, aerr := nc.Accept()
			if aerr != nil {
				continue
			}
			go s.handleSession(ch, requests)
		default:
			_ = nc.Reject(ssh.UnknownChannelType, "unsupported channel")
		}
	}
}

func (s *testSSHServer) handleSession(ch ssh.Channel, requests <-chan *ssh.Request) {
	for req := range requests {
		switch req.Type {
		case "subsystem":
			var payload struct{ Name string }
			_ = ssh.Unmarshal(req.Payload, &payload)
			if payload.Name == "sftp" {
				_ = req.Reply(true, nil)
				srv, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(s.baseDir))
				if err == nil {
					_ = srv.Serve()
					_ = srv.Close()
				}
				_ = ch.Close()
				return
			}
			_ = req.Reply(false, nil)
		case "exec":
			var payload struct{ Command string }
			_ = ssh.Unmarshal(req.Payload, &payload)
			_ = req.Reply(true, nil)
			s.mu.Lock()
			s.commands = append(s.commands, payload.Command)
			s.mu.Unlock()
			_, _ = io.WriteString(ch, "ran:"+payload.Command+"\n")
			_, _ = ch.Stderr().Write([]byte("stderr:" + payload.Command + "\n"))
			_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{3}))
			_ = ch.Close()
			return
		case "pty-req":
			_ = req.Reply(true, nil)
		case "window-change":
			_ = req.Reply(true, nil)
		case "shell":
			_ = req.Reply(true, nil)
			_, _ = io.WriteString(ch, "shell-ready\n")
			_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
			_ = ch.Close()
			return
		default:
			_ = req.Reply(false, nil)
		}
	}
}

func dialPluginStream(t *testing.T, baseURL, token string) *websocket.Conn {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(baseURL, "http") + "/api/stream"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		Subprotocols: []string{token},
		HTTPHeader:   http.Header{"Origin": []string{"http://127.0.0.1:43210"}},
		HTTPClient:   &http.Client{Timeout: 5 * time.Second},
	})
	if err != nil {
		t.Fatalf("dial stream: %v", err)
	}
	return conn
}

func readStreamMsg(t *testing.T, c *websocket.Conn, timeout time.Duration) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	_, raw, err := c.Read(ctx)
	if err != nil {
		t.Fatalf("read stream: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("stream msg json: %v (%s)", err, raw)
	}
	return out
}

func TestSSHRuntimeKnownHostsExecAndSFTP(t *testing.T) {
	srv := startTestSSHServer(t)
	host, portStr, _ := net.SplitHostPort(srv.addr)
	port := 0
	_, _ = fmt.Sscanf(portStr, "%d", &port)

	h := setupRuntimeHarness(t, map[string]struct {
		manifest string
		approved bool
	}{
		"sshplug": {`{"id":"sshplug","name":"SSH","version":"1.0.0","permissions":["ssh"],"settings":[{"key":"pw","label":"密码","type":"password"}]}`, true},
		"noscope": {`{"id":"noscope","name":"No","version":"1.0.0","permissions":["storage"]}`, true},
	})
	// 保存 password 设置（密文）供 secretRef 解析
	if err := applyPluginSettings(*findPlugin("sshplug"), map[string]any{"pw": "secret-pass"}); err != nil {
		t.Fatal(err)
	}
	tok := pluginToken("sshplug")
	hc := h.server.Client()

	// 首次 ask 策略：返回 409 + 指纹
	resp, raw := postJSONToServer(t, hc, h.server.URL+"/api/ssh/connect", tok, map[string]any{
		"host": host, "port": port, "username": "ops", "passwordRef": "settings:pw", "hostKeyPolicy": "ask",
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 host_key_unknown, got %d %s", resp.StatusCode, raw)
	}
	var hk map[string]any
	_ = json.Unmarshal(raw, &hk)
	fp, _ := hk["fingerprint"].(string)
	if hk["code"] != "host_key_unknown" || !strings.HasPrefix(fp, "SHA256:") {
		t.Fatalf("unexpected host key response: %s", raw)
	}
	// 用错误指纹重试仍拒绝
	resp, _ = postJSONToServer(t, hc, h.server.URL+"/api/ssh/connect", tok, map[string]any{
		"host": host, "port": port, "username": "ops", "passwordRef": "settings:pw", "hostKeyPolicy": "ask", "trustFingerprint": "SHA256:bad",
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("wrong fingerprint should be rejected, got %d", resp.StatusCode)
	}
	// 正确指纹 -> 信任并写入 known_hosts
	resp, raw = postJSONToServer(t, hc, h.server.URL+"/api/ssh/connect", tok, map[string]any{
		"host": host, "port": port, "username": "ops", "passwordRef": "settings:pw", "hostKeyPolicy": "ask", "trustFingerprint": fp,
	})
	if resp.StatusCode != 200 {
		t.Fatalf("connect with trusted fingerprint failed: %d %s", resp.StatusCode, raw)
	}
	var connOut map[string]any
	_ = json.Unmarshal(raw, &connOut)
	sessionID, _ := connOut["sessionId"].(string)
	if sessionID == "" {
		t.Fatalf("missing sessionId: %s", raw)
	}
	// 无 ssh 权限被拒
	resp, _ = postJSONToServer(t, hc, h.server.URL+"/api/ssh/connect", pluginToken("noscope"), map[string]any{"host": host, "port": port, "username": "ops", "password": "secret-pass"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 without ssh scope, got %d", resp.StatusCode)
	}

	// SFTP 写/读/列/改名/删除
	content := []byte("hello sftp\nline2")
	resp, raw = postJSONToServer(t, hc, h.server.URL+"/api/ssh/sftp/write", tok, map[string]any{
		"sessionId": sessionID, "path": "notes/a.txt", "contentBase64": base64.StdEncoding.EncodeToString(content),
	})
	// mkdir first (parent may not exist)
	if resp.StatusCode != 200 {
		// 自动建目录再写
		resp2, raw2 := postJSONToServer(t, hc, h.server.URL+"/api/ssh/sftp/mkdir", tok, map[string]any{"sessionId": sessionID, "path": "notes", "recursive": true})
		if resp2.StatusCode != 200 {
			t.Fatalf("mkdir failed: %d %s", resp2.StatusCode, raw2)
		}
		resp, raw = postJSONToServer(t, hc, h.server.URL+"/api/ssh/sftp/write", tok, map[string]any{
			"sessionId": sessionID, "path": "notes/a.txt", "contentBase64": base64.StdEncoding.EncodeToString(content),
		})
		if resp.StatusCode != 200 {
			t.Fatalf("sftp write failed: %d %s", resp.StatusCode, raw)
		}
	}
	resp, raw = postJSONToServer(t, hc, h.server.URL+"/api/ssh/sftp/read", tok, map[string]any{"sessionId": sessionID, "path": "notes/a.txt"})
	if resp.StatusCode != 200 {
		t.Fatalf("sftp read failed: %d %s", resp.StatusCode, raw)
	}
	var readOut map[string]any
	_ = json.Unmarshal(raw, &readOut)
	got, _ := base64.StdEncoding.DecodeString(readOut["contentBase64"].(string))
	if string(got) != string(content) {
		t.Fatalf("sftp content mismatch: %q", got)
	}
	resp, raw = postJSONToServer(t, hc, h.server.URL+"/api/ssh/sftp/list", tok, map[string]any{"sessionId": sessionID, "path": "notes"})
	if resp.StatusCode != 200 || !strings.Contains(string(raw), `"name":"a.txt"`) {
		t.Fatalf("sftp list failed: %d %s", resp.StatusCode, raw)
	}
	resp, raw = postJSONToServer(t, hc, h.server.URL+"/api/ssh/sftp/rename", tok, map[string]any{"sessionId": sessionID, "oldPath": "notes/a.txt", "newPath": "notes/b.txt"})
	if resp.StatusCode != 200 {
		t.Fatalf("sftp rename failed: %d %s", resp.StatusCode, raw)
	}
	resp, raw = postJSONToServer(t, hc, h.server.URL+"/api/ssh/sftp/remove", tok, map[string]any{"sessionId": sessionID, "path": "notes/b.txt"})
	if resp.StatusCode != 200 {
		t.Fatalf("sftp remove failed: %d %s", resp.StatusCode, raw)
	}

	// /api/stream 通道：ssh.exec 流式输出与退出码
	wsConn := dialPluginStream(t, h.server.URL, tok)
	defer wsConn.CloseNow()
	_ = wsConn.Write(context.Background(), websocket.MessageText, []byte(fmt.Sprintf(`{"op":"open","id":"e1","kind":"ssh.exec","sessionId":%q,"command":"df -h"}`, sessionID)))
	var stdout, stderr strings.Builder
	var exitCode float64 = -1
	for {
		msg := readStreamMsg(t, wsConn, 5*time.Second)
		if msg["op"] == "opened" {
			continue
		}
		if msg["op"] == "data" {
			b, _ := base64.StdEncoding.DecodeString(fmt.Sprint(msg["data"]))
			if msg["stream"] == "stderr" {
				stderr.Write(b)
			} else {
				stdout.Write(b)
			}
			continue
		}
		if msg["op"] == "close" {
			if v, ok := msg["exitCode"].(float64); ok {
				exitCode = v
			}
			break
		}
		if msg["op"] == "error" {
			t.Fatalf("exec stream error: %v", msg)
		}
	}
	if !strings.Contains(stdout.String(), "ran:df -h") || !strings.Contains(stderr.String(), "stderr:df -h") || exitCode != 3 {
		t.Fatalf("exec stream mismatch: stdout=%q stderr=%q exit=%v", stdout.String(), stderr.String(), exitCode)
	}

	// 关闭会话后接口返回 404
	resp, _ = postJSONToServer(t, hc, h.server.URL+"/api/ssh/close", tok, map[string]any{"sessionId": sessionID})
	if resp.StatusCode != 200 {
		t.Fatalf("close failed: %d", resp.StatusCode)
	}
	resp, _ = postJSONToServer(t, hc, h.server.URL+"/api/ssh/sftp/list", tok, map[string]any{"sessionId": sessionID, "path": "/"})
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("closed session should 404, got %d", resp.StatusCode)
	}
}

func TestWebSocketStreamRuntime(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		for {
			typ, data, err := c.Read(context.Background())
			if err != nil {
				return
			}
			if err := c.Write(context.Background(), typ, data); err != nil {
				return
			}
		}
	}))
	defer upstream.Close()

	h := setupRuntimeHarness(t, map[string]struct {
		manifest string
		approved bool
	}{
		"wsplug":  {`{"id":"wsplug","name":"WS","version":"1.0.0","permissions":["websocket"]}`, true},
		"noscope": {`{"id":"noscope","name":"No","version":"1.0.0","permissions":["storage"]}`, true},
	})
	tok := pluginToken("wsplug")
	wsURL := "ws" + strings.TrimPrefix(upstream.URL, "http")
	wsConn := dialPluginStream(t, h.server.URL, tok)
	defer wsConn.CloseNow()
	_ = wsConn.Write(context.Background(), websocket.MessageText, []byte(fmt.Sprintf(`{"op":"open","id":"w1","kind":"ws","url":%q}`, wsURL)))
	opened := false
	for !opened {
		msg := readStreamMsg(t, wsConn, 5*time.Second)
		if msg["op"] == "opened" {
			opened = true
		} else if msg["op"] == "error" {
			t.Fatalf("ws open error: %v", msg)
		}
	}
	// 文本帧
	_ = wsConn.Write(context.Background(), websocket.MessageText, []byte(`{"op":"send","id":"w1","data":"`+base64.StdEncoding.EncodeToString([]byte("hello-ws"))+`"}`))
	msg := readStreamMsg(t, wsConn, 5*time.Second)
	if msg["op"] != "data" || fmt.Sprint(msg["data"]) != base64.StdEncoding.EncodeToString([]byte("hello-ws")) || msg["binary"] == true {
		t.Fatalf("text echo mismatch: %v", msg)
	}
	// 二进制帧
	bin := []byte{0x01, 0x02, 0xff}
	_ = wsConn.Write(context.Background(), websocket.MessageText, []byte(`{"op":"send","id":"w1","binary":true,"data":"`+base64.StdEncoding.EncodeToString(bin)+`"}`))
	msg = readStreamMsg(t, wsConn, 5*time.Second)
	got, _ := base64.StdEncoding.DecodeString(fmt.Sprint(msg["data"]))
	if msg["op"] != "data" || msg["binary"] != true || !bytes.Equal(got, bin) {
		t.Fatalf("binary echo mismatch: %v", msg)
	}
	// 无 websocket 权限插件：走无权限 scope 也应被 authorizeAPI 拦截（403），即使带 stream 资格也不存在
	_ = wsConn.Write(context.Background(), websocket.MessageText, []byte(`{"op":"close","id":"w1"}`))
	_ = wsConn.Close(websocket.StatusNormalClosure, "done")

	// 未授权插件无法建立 /api/stream
	if _, _, err := websocket.Dial(context.Background(), "ws"+strings.TrimPrefix(h.server.URL, "http")+"/api/stream", &websocket.DialOptions{
		Subprotocols: []string{pluginToken("noscope")},
		HTTPClient:   &http.Client{Timeout: 5 * time.Second},
	}); err == nil {
		t.Fatalf("plugin without streaming scope should not open /api/stream")
	}
}

// ---------- Agent 测试 ----------

type mockLLMServer struct {
	srv           *httptest.Server
	mu            sync.Mutex
	summaryCalls  int
	toolCalls     int
	requestCount  int
	lastToolNames []string
}

func startMockLLM(t *testing.T) *mockLLMServer {
	t.Helper()
	m := &mockLLMServer{}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		var in struct {
			Messages []map[string]any `json:"messages"`
			Tools    []map[string]any `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		isSummary := false
		for _, msg := range in.Messages {
			if c, _ := msg["content"].(string); strings.Contains(c, "对话上下文压缩器") || strings.Contains(c, "请把以下新增对话压缩") {
				isSummary = true
			}
		}
		m.mu.Lock()
		m.requestCount++
		if isSummary {
			m.summaryCalls++
		}
		for _, tl := range in.Tools {
			if fn, ok := tl["function"].(map[string]any); ok {
				if name, _ := fn["name"].(string); name != "" {
					m.lastToolNames = append(m.lastToolNames, name)
				}
			}
		}
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if isSummary {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]any{"role": "assistant", "content": "SUMMARY_OK"}}},
				"usage":   map[string]any{"prompt_tokens": 5, "completion_tokens": 2},
			})
			return
		}
		// 工具调用测试：最后一条是 user 且包含 usetool，且历史中还没有 tool 结果
		last := ""
		if len(in.Messages) > 0 {
			last, _ = in.Messages[len(in.Messages)-1]["content"].(string)
		}
		hasToolMsg := false
		for _, msg := range in.Messages {
			if msg["role"] == "tool" {
				hasToolMsg = true
			}
		}
		if strings.Contains(last, "usetool") && !hasToolMsg {
			m.mu.Lock()
			m.toolCalls++
			m.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{
					"finish_reason": "tool_calls",
					"message": map[string]any{
						"role": "assistant", "content": "",
						"tool_calls": []any{map[string]any{
							"id": "call_1", "type": "function",
							"function": map[string]any{"name": "aiplug__missing_tool", "arguments": "{}"},
						}},
					},
				}},
				"usage": map[string]any{"prompt_tokens": 10, "completion_tokens": 5},
			})
			return
		}
		reply := "ECHO:" + last
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"finish_reason": "stop", "message": map[string]any{"role": "assistant", "content": reply}}},
			"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 5},
		})
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func parseSSEBody(body string) []map[string]any {
	var out []map[string]any
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

func TestAgentSettingsSessionsCompressionAndToolLoop(t *testing.T) {
	mock := startMockLLM(t)
	h := setupRuntimeHarness(t, map[string]struct {
		manifest string
		approved bool
	}{
		"aiplug": {`{
          "id":"aiplug","name":"AI","version":"1.0.0","permissions":["agent"],
          "agentTools":[{"name":"lookup","description":"查询资料","inputSchema":{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}}]
        }`, true},
		"noscope": {`{"id":"noscope","name":"No","version":"1.0.0","permissions":["storage"]}`, true},
	})
	updateConfig(func(c *AppConfig) {
		c.LLMProfiles = []LLMProfile{{ID: "mock", Name: "Mock", BaseURL: mock.srv.URL, Model: "mock-model", APIKey: "sk-test-1"}}
		c.DefaultLLMID = "mock"
	})
	tok := pluginToken("aiplug")
	host := apiToken
	hc := h.server.Client()

	// 全局 Agent 设置：默认值、更新、越界归一化
	req, _ := http.NewRequest(http.MethodGet, h.server.URL+"/api/agent/settings", nil)
	req.Header.Set("X-Kite-Token", host)
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(raw), `"contextWindow":32000`) || !strings.Contains(string(raw), `"compressAt":70`) {
		t.Fatalf("default agent settings unexpected: %d %s", resp.StatusCode, raw)
	}
	resp, raw = postJSONToServer(t, hc, h.server.URL+"/api/agent/settings", host, map[string]any{
		"contextWindow": 999999999, "compressAt": 1, "maxSteps": 99, "maxToolResultChars": 10,
	})
	if resp.StatusCode != 200 {
		t.Fatalf("update agent settings failed: %d %s", resp.StatusCode, raw)
	}
	var st map[string]any
	_ = json.Unmarshal(raw, &st)
	if st["contextWindow"].(float64) != 2000000 || st["compressAt"].(float64) != 30 || st["maxSteps"].(float64) != 32 || st["maxToolResultChars"].(float64) != 512 {
		t.Fatalf("agent settings not clamped: %s", raw)
	}
	// 插件 token 不能改全局 Agent 设置
	if resp, _ := postJSONToServer(t, hc, h.server.URL+"/api/agent/settings", tok, map[string]any{"contextWindow": 4096}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("plugin should not modify global agent settings: %d", resp.StatusCode)
	}
	// 设置回测试用的小窗口
	resp, raw = postJSONToServer(t, hc, h.server.URL+"/api/agent/settings", host, map[string]any{
		"contextWindow": 1024, "compressAt": 30, "maxSteps": 6, "maxToolResultChars": 2000,
	})
	if resp.StatusCode != 200 || !strings.Contains(string(raw), `"contextWindow":1024`) {
		t.Fatalf("set agent settings failed: %d %s", resp.StatusCode, raw)
	}

	// tools 列表
	req, _ = http.NewRequest(http.MethodGet, h.server.URL+"/api/agent/tools", nil)
	req.Header.Set("X-Kite-Token", tok)
	resp, _ = hc.Do(req)
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(raw), `"name":"lookup"`) || !strings.Contains(string(raw), `"aiplug__lookup"`) {
		t.Fatalf("tools listing unexpected: %d %s", resp.StatusCode, raw)
	}
	// 无 agent 权限被拒
	req, _ = http.NewRequest(http.MethodGet, h.server.URL+"/api/agent/tools", nil)
	req.Header.Set("X-Kite-Token", pluginToken("noscope"))
	resp, _ = hc.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for plugin without agent scope, got %d", resp.StatusCode)
	}

	// 创建会话
	resp, raw = postJSONToServer(t, hc, h.server.URL+"/api/agent/sessions", tok, map[string]any{"model": "mock", "system": "你是测试助手"})
	if resp.StatusCode != 200 {
		t.Fatalf("create session failed: %d %s", resp.StatusCode, raw)
	}
	var cs map[string]any
	_ = json.Unmarshal(raw, &cs)
	sessionObj := cs["session"].(map[string]any)
	sid := sessionObj["id"].(string)
	if sid == "" {
		t.Fatalf("missing session id: %s", raw)
	}

	// 多轮消息 + 自动上下文压缩（内容较长触发 1024*30% 阈值）
	long := strings.Repeat("运维日志分析。", 120)
	for i := 0; i < 4; i++ {
		resp, raw = postJSONToServer(t, hc, h.server.URL+"/api/agent/sessions/"+sid+"/runs", tok, map[string]any{"message": fmt.Sprintf("%s #%d", long, i)})
		if resp.StatusCode != 200 {
			t.Fatalf("agent run %d failed: %d %s", i, resp.StatusCode, raw)
		}
		events := parseSSEBody(string(raw))
		var completed bool
		var hasCompressed bool
		for _, ev := range events {
			if ev["type"] == "run.completed" {
				completed = true
			}
			if ev["type"] == "context.compressed" {
				hasCompressed = true
			}
		}
		if !completed {
			t.Fatalf("run %d missing run.completed: %s", i, raw)
		}
		if i >= 2 && !hasCompressed {
			// 至少后几轮应触发自动压缩
			mock.mu.Lock()
			summaryCalls := mock.summaryCalls
			mock.mu.Unlock()
			if summaryCalls == 0 {
				t.Fatalf("run %d expected context compression, events=%v", i, events)
			}
		}
	}
	mock.mu.Lock()
	summaryCalls := mock.summaryCalls
	mock.mu.Unlock()
	if summaryCalls == 0 {
		t.Fatalf("expected summary LLM call for context compression")
	}
	// 会话摘要落库，原始消息仍保留
	req, _ = http.NewRequest(http.MethodGet, h.server.URL+"/api/agent/sessions/"+sid+"/messages", nil)
	req.Header.Set("X-Kite-Token", tok)
	resp, _ = hc.Do(req)
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(raw), `"role":"user"`) || !strings.Contains(string(raw), `"role":"assistant"`) {
		t.Fatalf("messages lost after compression: %d %s", resp.StatusCode, raw)
	}
	req, _ = http.NewRequest(http.MethodGet, h.server.URL+"/api/agent/sessions/"+sid, nil)
	req.Header.Set("X-Kite-Token", tok)
	resp, _ = hc.Do(req)
	raw, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(raw), `"summary":"SUMMARY_OK"`) {
		t.Fatalf("session summary not saved: %s", raw)
	}

	// 工具调用循环：模型请求未知工具 → tool.result isError → 下一轮完成
	resp, raw = postJSONToServer(t, hc, h.server.URL+"/api/agent/sessions/"+sid+"/runs", tok, map[string]any{"message": "please usetool"})
	if resp.StatusCode != 200 {
		t.Fatalf("tool loop run failed: %d %s", resp.StatusCode, raw)
	}
	events := parseSSEBody(string(raw))
	var sawToolCall, sawToolResult, sawCompleted bool
	for _, ev := range events {
		switch ev["type"] {
		case "tool.call":
			sawToolCall = true
		case "tool.result":
			sawToolResult = true
			if ev["isError"] != true {
				t.Fatalf("unknown tool should be isError: %v", ev)
			}
		case "run.completed":
			sawCompleted = true
		}
	}
	if !sawToolCall || !sawToolResult || !sawCompleted {
		t.Fatalf("tool loop events missing: %s", raw)
	}
	// 删除会话
	req, _ = http.NewRequest(http.MethodDelete, h.server.URL+"/api/agent/sessions/"+sid, nil)
	req.Header.Set("X-Kite-Token", tok)
	resp, _ = hc.Do(req)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("delete session failed: %d", resp.StatusCode)
	}
}

func TestPluginManifestAgentToolsValidation(t *testing.T) {
	base := `{"id":"demo","name":"Demo","version":"1.0.0","description":"d","permissions":["agent"],"agentTools":%s}`
	good := `[{"name":"lookup","description":"查询","inputSchema":{"type":"object","properties":{"q":{"type":"string"}},"required":["q"]}}]`
	if _, err := pluginpkg.ParseManifest([]byte(fmt.Sprintf(base, good))); err != nil {
		t.Fatalf("valid agentTools rejected: %v", err)
	}
	for _, bad := range []string{
		`[{"name":"bad name!","description":"x"}]`,
		`[{"name":"dup","description":"x"},{"name":"dup","description":"y"}]`,
		`[{"name":"ok","description":""}]`,
		`[{"name":"ok","description":"x","inputSchema":[1,2]}]`,
	} {
		if _, err := pluginpkg.ParseManifest([]byte(fmt.Sprintf(base, bad))); err == nil {
			t.Fatalf("invalid agentTools accepted: %s", bad)
		}
	}
}
