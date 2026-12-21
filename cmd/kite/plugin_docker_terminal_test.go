package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

func TestDockerTerminalArgv(t *testing.T) {
	for _, in := range []string{"", "auto", "AUTO", " auto "} {
		cmd, label, err := dockerTerminalArgv(in)
		if err != nil {
			t.Fatalf("auto %q: %v", in, err)
		}
		if len(cmd) != 3 || cmd[0] != "/bin/sh" || cmd[1] != "-c" || !strings.Contains(cmd[2], "exec bash") || !strings.Contains(cmd[2], "exec sh") {
			t.Fatalf("auto %q cmd = %v", in, cmd)
		}
		if !strings.Contains(label, "自动") {
			t.Fatalf("auto label = %q", label)
		}
	}
	for _, sh := range []string{"/bin/sh", "/bin/bash", "/bin/ash", "/bin/zsh", "/usr/bin/bash"} {
		cmd, label, err := dockerTerminalArgv(sh)
		if err != nil || len(cmd) != 1 || cmd[0] != sh || label != sh {
			t.Fatalf("shell %q -> %v %q %v", sh, cmd, label, err)
		}
	}
	for _, bad := range []string{"/bin/evil", "bash; rm -rf /", "/bin/sh -c id", "/tmp/x"} {
		if _, _, err := dockerTerminalArgv(bad); err == nil || !strings.Contains(err.Error(), "不支持") {
			t.Errorf("shell %q should be rejected, got %v", bad, err)
		}
	}
}

// fakeDockerUpgradeServer 模拟 Docker /exec/{id}/start 的 HTTP Upgrade 响应。
func fakeDockerUpgradeServer(t *testing.T, handler func(conn net.Conn, req *http.Request)) (DockerConn, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				handler(c, req)
			}(c)
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	conn := DockerConn{Mode: "tcp", Host: "127.0.0.1", Port: addr.Port}
	return conn, func() { _ = ln.Close() }
}

func TestDockerExecStartRawUpgrade(t *testing.T) {
	gotReq := make(chan *http.Request, 1)
	conn, closeSrv := fakeDockerUpgradeServer(t, func(c net.Conn, req *http.Request) {
		gotReq <- req
		_, _ = io.WriteString(c, "HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\nhello-pty-data")
		// 保持连接，等待客户端关闭
		buf := make([]byte, 16)
		_, _ = c.Read(buf)
	})
	defer closeSrv()

	raw, cleanup, err := dockerExecStartRaw(conn, "e123")
	if err != nil {
		t.Fatalf("dockerExecStartRaw: %v", err)
	}
	defer cleanup()
	req := <-gotReq
	if req.Method != http.MethodPost || req.URL.Path != "/exec/e123/start" {
		t.Fatalf("unexpected raw request: %s %s", req.Method, req.URL.Path)
	}
	if !strings.EqualFold(req.Header.Get("Upgrade"), "tcp") || !strings.Contains(req.Header.Get("Connection"), "Upgrade") {
		t.Fatalf("missing upgrade headers: %v", req.Header)
	}
	if ct := req.Header.Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content-type = %q", ct)
	}
	body, _ := io.ReadAll(req.Body)
	if !strings.Contains(string(body), `"Tty":true`) || !strings.Contains(string(body), `"Detach":false`) {
		t.Fatalf("start body = %s", body)
	}
	// 握手头之后的预读数据也必须能读到
	got := make([]byte, len("hello-pty-data"))
	if _, err := io.ReadFull(raw, got); err != nil {
		t.Fatalf("read stream: %v", err)
	}
	if string(got) != "hello-pty-data" {
		t.Fatalf("stream data = %q", got)
	}
}

func TestDockerExecStartRawErrors(t *testing.T) {
	conn, closeSrv := fakeDockerUpgradeServer(t, func(c net.Conn, req *http.Request) {
		body := `{"message":"Container is not running"}`
		_, _ = fmt.Fprintf(c, "HTTP/1.1 409 Conflict\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
	})
	defer closeSrv()
	_, _, err := dockerExecStartRaw(conn, "e1")
	if err == nil || !strings.Contains(err.Error(), "Container is not running") || !strings.Contains(err.Error(), "409") {
		t.Fatalf("expected 409 error with message, got %v", err)
	}
}

func TestPluginOwnerWebSocketProtocolToken(t *testing.T) {
	setupPluginTestEnv(t)
	oldTokens := pluginTokens
	pluginTokens = map[string]string{"docker": "tok-docker"}
	t.Cleanup(func() { pluginTokens = oldTokens })

	// 普通请求不能用 Sec-WebSocket-Protocol 绕过 X-Kite-Token
	r := httptest.NewRequest(http.MethodGet, "/api/docker/exec/ws", nil)
	r.Header.Set("Sec-WebSocket-Protocol", "tok-docker")
	if _, err := pluginOwner(r); err == nil {
		t.Fatal("non-websocket request with protocol token should be rejected")
	}
	// WebSocket 升级请求允许子协议携带 token
	r.Header.Set("Upgrade", "websocket")
	if owner, err := pluginOwner(r); err != nil || owner != "docker" {
		t.Fatalf("websocket protocol token owner = %q, %v", owner, err)
	}
	// host token 也可作为子协议
	r.Header.Set("Sec-WebSocket-Protocol", apiToken)
	if owner, err := pluginOwner(r); err != nil || owner != "" {
		t.Fatalf("websocket host token owner = %q, %v", owner, err)
	}
	// 无效 token 拒绝
	r.Header.Set("Sec-WebSocket-Protocol", "tok-wrong")
	if _, err := pluginOwner(r); err == nil {
		t.Fatal("invalid protocol token should be rejected")
	}
	// 常规请求头方式不受影响
	r2 := httptest.NewRequest(http.MethodGet, "/api/docker/exec/ws", nil)
	r2.Header.Set("X-Kite-Token", "tok-docker")
	if owner, err := pluginOwner(r2); err != nil || owner != "docker" {
		t.Fatalf("header token owner = %q, %v", owner, err)
	}
}

// TestLiveDockerTerminal 通过 SSH 连接真实 Docker 守护进程，验证交互式终端协议：
// 建 exec(TTY) → HTTP Upgrade 劫持 → 输入命令/输出 → resize → exit 退出码；以及不存在的容器/非法 shell 报错。
func TestLiveDockerTerminal(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode")
	}
	liveEnv(t)
	setupPluginTestEnv(t)
	apiToken = "host-token-ws"
	host := liveHost("KITE_DOCKER_SSH_HOST", "192.0.2.10")
	pass := liveHost("KITE_DOCKER_SSH_PASS", "mgh99999")
	conn := DockerConn{ID: "live-docker-term", Name: "term", Mode: "ssh", Host: host, Port: 22, User: "root", Password: pass, Socket: "/var/run/docker.sock"}
	if _, err := updateConfig(func(c *AppConfig) { c.DockerConns = []DockerConn{conn} }); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeDockerClients)

	mux := http.NewServeMux()
	registerDockerRoutes(mux)
	srv := httptest.NewServer(guardedHandler(mux))
	defer srv.Close()
	base, _ := url.Parse(srv.URL)

	dial := func(query string) *websocket.Conn {
		t.Helper()
		cfg, err := websocket.NewConfig("ws://"+base.Host+"/api/docker/exec/ws?"+query, srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Protocol = []string{apiToken}
		ws, err := websocket.DialConfig(cfg)
		if err != nil {
			t.Fatalf("dial ws: %v", err)
		}
		_ = ws.SetDeadline(time.Now().Add(15 * time.Second))
		return ws
	}
	readEvent := func(ws *websocket.Conn) map[string]any {
		t.Helper()
		var raw string
		if err := websocket.Message.Receive(ws, &raw); err != nil {
			t.Fatalf("ws receive: %v", err)
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(raw), &ev); err != nil {
			t.Fatalf("ws json %q: %v", raw, err)
		}
		return ev
	}
	sendIn := func(ws *websocket.Conn, v any) {
		t.Helper()
		b, _ := json.Marshal(v)
		if err := websocket.Message.Send(ws, string(b)); err != nil {
			t.Fatalf("ws send: %v", err)
		}
	}

	// 1. 自动 shell：kite-redis 容器（Alpine /bin/sh）
	ws := dial("connId=live-docker-term&container=kite-redis&shell=auto")
	ready := readEvent(ws)
	if ready["type"] != "ready" || !strings.Contains(fmt.Sprint(ready["shell"]), "自动") {
		t.Fatalf("ready = %v", ready)
	}
	sendIn(ws, map[string]any{"type": "resize", "cols": 100, "rows": 30})
	// 用 printf 拼接输出，避免命令行回显本身包含完成标记
	sendIn(ws, map[string]any{"type": "input", "data": "printf 'KITE_%s\\n' TERM_OK\r"})
	gotOut := ""
	for i := 0; i < 100 && !strings.Contains(gotOut, "KITE_TERM_OK"); i++ {
		ev := readEvent(ws)
		if ev["type"] == "output" {
			b, _ := base64.StdEncoding.DecodeString(fmt.Sprint(ev["data"]))
			gotOut += string(b)
		} else if ev["type"] == "error" || ev["type"] == "exit" {
			t.Fatalf("unexpected event before command output: %v (out=%q)", ev, gotOut)
		}
	}
	if !strings.Contains(gotOut, "KITE_TERM_OK") {
		t.Fatalf("terminal output = %q", gotOut)
	}
	sendIn(ws, map[string]any{"type": "input", "data": "exit 3\r"})
	var exitEv map[string]any
	for i := 0; i < 60; i++ {
		ev := readEvent(ws)
		if ev["type"] == "exit" {
			exitEv = ev
			break
		}
		if ev["type"] == "error" {
			t.Fatalf("terminal error: %v", ev)
		}
	}
	if exitEv == nil || fmt.Sprint(exitEv["code"]) != "3" {
		t.Fatalf("exit event = %v", exitEv)
	}
	_ = ws.Close()

	// 2. 指定 /bin/sh
	ws2 := dial("connId=live-docker-term&container=kite-redis&shell=" + url.QueryEscape("/bin/sh"))
	ready2 := readEvent(ws2)
	if ready2["type"] != "ready" || ready2["shell"] != "/bin/sh" {
		t.Fatalf("sh ready = %v", ready2)
	}
	sendIn(ws2, map[string]any{"type": "input", "data": "exit\r"})
	for i := 0; i < 50; i++ {
		ev := readEvent(ws2)
		if ev["type"] == "exit" {
			break
		}
	}
	_ = ws2.Close()

	// 3. 非法 shell 被拒绝
	ws3 := dial("connId=live-docker-term&container=kite-redis&shell=" + url.QueryEscape("/bin/evil"))
	if ev := readEvent(ws3); ev["type"] != "error" || !strings.Contains(fmt.Sprint(ev["message"]), "不支持") {
		t.Fatalf("bad shell event = %v", ev)
	}
	_ = ws3.Close()

	// 4. 不存在的容器报错（Docker 404 message）
	ws4 := dial("connId=live-docker-term&container=no_such_container_kite&shell=auto")
	ev4 := readEvent(ws4)
	if ev4["type"] != "error" || !strings.Contains(strings.ToLower(fmt.Sprint(ev4["message"])), "no such container") {
		t.Fatalf("missing container event = %v", ev4)
	}
	_ = ws4.Close()
}
