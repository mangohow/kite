package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func m5TCPEcho(t *testing.T) (string, string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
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
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	return host, port
}

func TestSSHForwardJumpAndLocalForward(t *testing.T) {
	echoHost, echoPort := m5TCPEcho(t)
	target := startTestSSHServer(t)
	jump := startTestSSHServer(t)
	jump.innerTarget = target.addr
	targetHost, targetPort, _ := net.SplitHostPort(target.addr)
	jumpHost, jumpPort, _ := net.SplitHostPort(jump.addr)

	h := setupRuntimeHarness(t, map[string]struct {
		manifest string
		approved bool
	}{
		"fwd": {`{"id":"fwd","name":"Forward","version":"1.0.0","permissions":["ssh"]}`, true},
	})
	tok := pluginToken("fwd")
	hc := h.server.Client()

	connect := func(body map[string]any) map[string]any {
		resp, raw := postJSONToServer(t, hc, h.server.URL+"/api/ssh/connect", tok, body)
		if resp.StatusCode != 200 {
			t.Fatalf("ssh connect: %d %s", resp.StatusCode, raw)
		}
		return m4JSON(t, raw)
	}
	direct := connect(map[string]any{
		"host": targetHost, "port": atoiSafe(targetPort), "username": "ops",
		"password": "secret-pass", "hostKeyPolicy": "insecure",
	})
	sessionID := direct["sessionId"].(string)

	// 1) 直连转发经 /api/stream kind ssh.forward
	ws := dialPluginStream(t, h.server.URL, tok)
	defer ws.CloseNow()
	openMsg := fmt.Sprintf(`{"op":"open","id":"sf1","kind":"ssh.forward","sessionId":%q,"host":%q,"port":%s}`, sessionID, echoHost, echoPort)
	if err := ws.Write(context.Background(), websocket.MessageText, []byte(openMsg)); err != nil {
		t.Fatal(err)
	}
	waitOpened := func(id string) {
		t.Helper()
		for i := 0; i < 5; i++ {
			msg := readStreamMsg(t, ws, 5*time.Second)
			if msg["op"] == "opened" && msg["id"] == id {
				return
			}
			if msg["op"] == "error" {
				t.Fatalf("stream open %s error: %v", id, msg)
			}
		}
		t.Fatalf("stream %s not opened", id)
	}
	waitOpened("sf1")
	_ = ws.Write(context.Background(), websocket.MessageText, []byte(`{"op":"send","id":"sf1","data":"`+base64.StdEncoding.EncodeToString([]byte("ping-fwd"))+`"}`))
	got := readUntilData(t, ws, "sf1", 5*time.Second)
	if got != "ping-fwd" {
		t.Fatalf("ssh.forward echo = %q", got)
	}
	_ = ws.Write(context.Background(), websocket.MessageText, []byte(`{"op":"close","id":"sf1"}`))

	// 2) 本地回环转发：127.0.0.1 监听 → SSH direct-tcpip → echo
	resp, raw := postJSONToServer(t, hc, h.server.URL+"/api/ssh/local-forward/start", tok, map[string]any{
		"sessionId": sessionID, "host": echoHost, "port": atoiSafe(echoPort),
	})
	if resp.StatusCode != 200 {
		t.Fatalf("local forward start: %d %s", resp.StatusCode, raw)
	}
	lf := m4JSON(t, raw)
	listen := lf["listen"].(string)
	lfID := lf["id"].(string)
	if !strings.HasPrefix(listen, "127.0.0.1:") {
		t.Fatalf("local forward must bind 127.0.0.1, got %q", listen)
	}
	lconn, err := net.DialTimeout("tcp", listen, 2*time.Second)
	if err != nil {
		t.Fatalf("dial local forward: %v", err)
	}
	_ = lconn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := lconn.Write([]byte("ping-local")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len("ping-local"))
	if _, err := io.ReadFull(lconn, buf); err != nil || string(buf) != "ping-local" {
		t.Fatalf("local forward echo = %q err=%v", buf, err)
	}
	_ = lconn.Close()
	// 列表与停止
	req, _ := http.NewRequest(http.MethodGet, h.server.URL+"/api/ssh/local-forward/list", nil)
	req.Header.Set("X-Kite-Token", tok)
	listResp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	listRaw, _ := io.ReadAll(listResp.Body)
	listResp.Body.Close()
	if listResp.StatusCode != 200 || !strings.Contains(string(listRaw), lfID) {
		t.Fatalf("local forward list unexpected: %d %s", listResp.StatusCode, listRaw)
	}
	resp, raw = postJSONToServer(t, hc, h.server.URL+"/api/ssh/local-forward/stop", tok, map[string]any{"id": lfID})
	if resp.StatusCode != 200 || !strings.Contains(string(raw), `"stopped":true`) {
		t.Fatalf("local forward stop: %d %s", resp.StatusCode, raw)
	}

	// 3) 嵌套 jump 配置：inner.test 只能经跳板机路由到目标 SSH 服务器
	jumped := connect(map[string]any{
		"host": "inner.test", "port": 22, "username": "ops",
		"password": "secret-pass", "hostKeyPolicy": "insecure",
		"jump": map[string]any{
			"host": jumpHost, "port": atoiSafe(jumpPort), "username": "ops",
			"password": "secret-pass", "hostKeyPolicy": "insecure",
		},
	})
	jumpedID := jumped["sessionId"].(string)
	jump.mu.Lock()
	var sawInner bool
	for _, tgt := range jump.directTargets {
		if tgt == "inner.test:22" {
			sawInner = true
		}
	}
	jump.mu.Unlock()
	if !sawInner {
		t.Fatalf("jump host did not observe direct-tcpip to inner.test:22; targets=%v", jump.directTargets)
	}

	// 经跳板机执行命令，确认目标会话真实可用
	_ = ws.Write(context.Background(), websocket.MessageText, []byte(fmt.Sprintf(`{"op":"open","id":"je1","kind":"ssh.exec","sessionId":%q,"command":"uptime"}`, jumpedID)))
	waitOpened("je1")
	var execOut strings.Builder
	var execExit = -999
	for {
		msg := readStreamMsg(t, ws, 5*time.Second)
		if msg["op"] == "data" {
			b, _ := base64.StdEncoding.DecodeString(fmt.Sprint(msg["data"]))
			execOut.Write(b)
		}
		if msg["op"] == "close" {
			if v, ok := msg["exitCode"].(float64); ok {
				execExit = int(v)
			}
			break
		}
		if msg["op"] == "error" {
			t.Fatalf("jump exec error: %v", msg)
		}
	}
	if !strings.Contains(execOut.String(), "ran:uptime") || execExit != 3 {
		t.Fatalf("jump exec output=%q exit=%d", execOut.String(), execExit)
	}

	// 4) jumpSessionId 复用已建立跳板机会话
	jumpSess := connect(map[string]any{
		"host": jumpHost, "port": atoiSafe(jumpPort), "username": "ops",
		"password": "secret-pass", "hostKeyPolicy": "insecure",
	})
	jumpSessID := jumpSess["sessionId"].(string)
	reused := connect(map[string]any{
		"host": "inner.test", "port": 22, "username": "ops",
		"password": "secret-pass", "hostKeyPolicy": "insecure", "jumpSessionId": jumpSessID,
	})
	if reused["sessionId"] == "" {
		t.Fatalf("jumpSessionId connect missing sessionId: %v", reused)
	}

	// 清理会话
	for _, sid := range []string{sessionID, jumpedID, jumpSessID, reused["sessionId"].(string)} {
		_, _ = postJSONToServer(t, hc, h.server.URL+"/api/ssh/close", tok, map[string]any{"sessionId": sid})
	}
}

func atoiSafe(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return n
		}
		n = n*10 + int(r-'0')
	}
	return n
}

func readUntilData(t *testing.T, ws *websocket.Conn, id string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Until(deadline))
		_, raw, err := ws.Read(ctx)
		cancel()
		if err != nil {
			t.Fatalf("read stream: %v", err)
		}
		var msg map[string]any
		if json.Unmarshal(raw, &msg) != nil {
			continue
		}
		if msg["op"] == "error" {
			t.Fatalf("stream error: %v", msg)
		}
		if msg["op"] == "data" && (id == "" || msg["id"] == id) {
			b, _ := base64.StdEncoding.DecodeString(fmt.Sprint(msg["data"]))
			return string(b)
		}
	}
	t.Fatalf("timeout waiting for data on %s", id)
	return ""
}

// ---------- Agent 流式输出 + 工件读取工具 ----------

func TestAgentStreamingDeltaArtifactsAndBuiltinTool(t *testing.T) {
	var mu sync.Mutex
	lastToolByPrompt := map[string]string{}
	streamFlags := []bool{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") {
			http.NotFound(w, r)
			return
		}
		var in struct {
			Messages []map[string]any `json:"messages"`
			Stream   bool             `json:"stream"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		mu.Lock()
		streamFlags = append(streamFlags, in.Stream)
		mu.Unlock()
		// 找到最后一条 user 消息与末尾 tool 消息
		lastUser := ""
		for i := len(in.Messages) - 1; i >= 0; i-- {
			if role, _ := in.Messages[i]["role"].(string); role == "user" {
				lastUser, _ = in.Messages[i]["content"].(string)
				break
			}
		}
		hasTool := false
		if len(in.Messages) > 0 {
			if role, _ := in.Messages[len(in.Messages)-1]["role"].(string); role == "tool" {
				hasTool = true
				tc, _ := in.Messages[len(in.Messages)-1]["content"].(string)
				mu.Lock()
				lastToolByPrompt[lastUser] = tc
				mu.Unlock()
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fl, _ := w.(http.Flusher)
		send := func(payload string) {
			fmt.Fprintf(w, "data: %s\n\n", payload)
			if fl != nil {
				fl.Flush()
			}
		}
		switch lastUser {
		case "sse-hello":
			send(`{"choices":[{"delta":{"content":"Hello "}}]}`)
			send(`{"choices":[{"delta":{"content":"world"}}]}`)
			send(`{"choices":[{"delta":{},"finish_reason":"stop"}]}`)
			send(`[DONE]`)
		case "sse-tool":
			if !hasTool {
				send(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_s1","type":"function","function":{"name":"runtime__read_artifact","arguments":"{\"artifactId\":\"missing_art\","}}]}}]}`)
				send(`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"offset\":0,\"limit\":10}"}}]}}]}`)
				send(`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`)
				send(`[DONE]`)
			} else {
				send(`{"choices":[{"delta":{"content":"tool-done"}}]}`)
				send(`{"choices":[{"delta":{},"finish_reason":"stop"}]}`)
				send(`[DONE]`)
			}
		case "sse-artifact":
			if !hasTool {
				send(`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_s2","type":"function","function":{"name":"runtime__read_artifact","arguments":"{\"artifactId\":\"art1\",\"offset\":5,\"limit\":10}"}}]}}]}`)
				send(`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`)
				send(`[DONE]`)
			} else {
				send(`{"choices":[{"delta":{"content":"artifact-done"}}]}`)
				send(`{"choices":[{"delta":{},"finish_reason":"stop"}]}`)
				send(`[DONE]`)
			}
		default:
			send(`{"choices":[{"delta":{"content":"ECHO:"}}]}`)
			send(`{"choices":[{"delta":{"content":` + jsQuote(lastUser) + `}}]}`)
			send(`{"choices":[{"delta":{},"finish_reason":"stop"}]}`)
			send(`[DONE]`)
		}
	}))
	defer srv.Close()

	h := setupRuntimeHarness(t, map[string]struct {
		manifest string
		approved bool
	}{
		"streamplug": {`{"id":"streamplug","name":"Stream","version":"1.0.0","permissions":["agent"],"agentTools":[{"name":"lookup","description":"查询"}]}`, true},
	})
	updateConfig(func(c *AppConfig) {
		c.LLMProfiles = []LLMProfile{{ID: "mock2", Name: "Mock2", BaseURL: srv.URL, Model: "mock-stream", APIKey: "sk-test-2"}}
		c.DefaultLLMID = "mock2"
	})
	tok := pluginToken("streamplug")
	hc := h.server.Client()

	// 内置工件工具出现在工具清单
	req, _ := http.NewRequest(http.MethodGet, h.server.URL+"/api/agent/tools", nil)
	req.Header.Set("X-Kite-Token", tok)
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	toolsRaw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(toolsRaw), `"modelName":"runtime__read_artifact"`) || !strings.Contains(string(toolsRaw), `"builtin":true`) {
		t.Fatalf("agent tools should include builtin artifact reader: %d %s", resp.StatusCode, toolsRaw)
	}

	resp, raw := postJSONToServer(t, hc, h.server.URL+"/api/agent/sessions", tok, map[string]any{"model": "mock2", "system": "sys"})
	if resp.StatusCode != 200 {
		t.Fatalf("create session: %d %s", resp.StatusCode, raw)
	}
	sid := m4JSON(t, raw)["session"].(map[string]any)["id"].(string)

	runPrompt := func(msg string) []map[string]any {
		resp, raw := postJSONToServer(t, hc, h.server.URL+"/api/agent/sessions/"+sid+"/runs", tok, map[string]any{"message": msg})
		if resp.StatusCode != 200 {
			t.Fatalf("run %q: %d %s", msg, resp.StatusCode, raw)
		}
		return parseSSEBody(string(raw))
	}

	// 1) 流式文本增量
	events := runPrompt("sse-hello")
	var deltas []string
	var completedContent string
	for _, ev := range events {
		switch ev["type"] {
		case "message.delta":
			if s, ok := ev["text"].(string); ok {
				deltas = append(deltas, s)
			}
		case "message.completed":
			completedContent, _ = ev["content"].(string)
		}
	}
	if len(deltas) < 2 || strings.Join(deltas, "") != "Hello world" {
		t.Fatalf("expected incremental deltas [Hello , world], got %q", deltas)
	}
	if completedContent != "Hello world" {
		t.Fatalf("message.completed content = %q", completedContent)
	}

	// 2) 流式 tool_calls 分片聚合 + 内置工具错误回传
	events = runPrompt("sse-tool")
	var sawCall, sawResult, sawDone bool
	for _, ev := range events {
		switch ev["type"] {
		case "tool.call":
			sawCall = true
			if ev["name"] != agentReadArtifactToolName {
				t.Fatalf("tool.call name = %v", ev["name"])
			}
			if ev["arguments"] != `{"artifactId":"missing_art","offset":0,"limit":10}` {
				t.Fatalf("aggregated tool arguments = %q", ev["arguments"])
			}
		case "tool.result":
			sawResult = true
			if ev["isError"] != true || !strings.Contains(fmt.Sprint(ev["preview"]), "工件不存在") {
				t.Fatalf("missing artifact tool.result = %v", ev)
			}
		case "run.completed":
			sawDone = true
			if ev["content"] != "tool-done" {
				t.Fatalf("final content = %v", ev["content"])
			}
		}
	}
	if !sawCall || !sawResult || !sawDone {
		t.Fatalf("tool loop events incomplete: %v", events)
	}

	// 3) 工件分页读取（经内置工具 + 模型回传）
	artifactContent := strings.Repeat("0123456789", 4) + "TAIL"
	if err := agentWriteArtifact("streamplug", sid, "art1", artifactContent); err != nil {
		t.Fatalf("write artifact: %v", err)
	}
	events = runPrompt("sse-artifact")
	var artDone bool
	for _, ev := range events {
		if ev["type"] == "run.completed" && ev["content"] == "artifact-done" {
			artDone = true
		}
	}
	if !artDone {
		t.Fatalf("artifact run not completed: %v", events)
	}
	mu.Lock()
	toolMsg := lastToolByPrompt["sse-artifact"]
	flags := append([]bool{}, streamFlags...)
	mu.Unlock()
	if toolMsg == "" || !strings.Contains(toolMsg, `"content":"5678901234"`) || !strings.Contains(toolMsg, `"eof":false`) {
		t.Fatalf("artifact tool result passed to model = %q", toolMsg)
	}
	for i, sf := range flags {
		if !sf {
			t.Fatalf("request %d did not enable stream:true", i)
		}
	}

	// 4) 单元校验：分页边界、EOF、非法/不存在工件
	out, isErr := agentInvokeReadArtifact("streamplug", sid, `{"artifactId":"art1","offset":40,"limit":100}`)
	if isErr {
		t.Fatalf("artifact tail read error: %s", out)
	}
	var page map[string]any
	if err := json.Unmarshal([]byte(out), &page); err != nil {
		t.Fatalf("artifact page not JSON: %v (%s)", err, out)
	}
	if page["eof"] != true || page["content"] != "TAIL" || page["total"].(float64) != float64(len([]rune(artifactContent))) {
		t.Fatalf("artifact tail page unexpected: %v", page)
	}
	for _, bad := range []string{`{"artifactId":"../evil"}`, `{"artifactId":"a/b"}`, `{"artifactId":"nope"}`, `{"artifactId":""}`} {
		if _, errFlag := agentInvokeReadArtifact("streamplug", sid, bad); !errFlag {
			t.Fatalf("invalid artifact request should error: %s", bad)
		}
	}
}
