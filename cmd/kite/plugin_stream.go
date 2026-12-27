package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"
)

// 统一流通道：/api/stream（WebSocket 升级，多路复用）。
//
// 客户端发送 JSON 控制帧（文本帧）：
//   {"op":"open","id":"c1","kind":"ws|ssh.exec|ssh.shell", ...参数}
//   {"op":"send","id":"c1","data":"<base64>","binary":true}
//   {"op":"resize","id":"c1","cols":120,"rows":32}
//   {"op":"close","id":"c1"}
//
// 服务端发送：
//   {"op":"opened","id":"c1"}
//   {"op":"data","id":"c1","data":"<base64>","binary":true,"stream":"stdout|stderr"}
//   {"op":"close","id":"c1","code":0,"reason":"","exitCode":0}
//   {"op":"error","id":"c1","message":"..."}
//
// 权限：token 通过 WebSocket 子协议携带（pluginOwner 已支持）；open 时按 kind 二次校验具体 scope。

type streamIn struct {
	Op        string            `json:"op"`
	ID        string            `json:"id"`
	Kind      string            `json:"kind,omitempty"`
	URL       string            `json:"url,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
	Protocols []string          `json:"protocols,omitempty"`
	SessionID string            `json:"sessionId,omitempty"`
	Command   string            `json:"command,omitempty"`
	Term      string            `json:"term,omitempty"`
	Cols      int               `json:"cols,omitempty"`
	Rows      int               `json:"rows,omitempty"`
	TimeoutMs int               `json:"timeoutMs,omitempty"`
	Data      string            `json:"data,omitempty"`
	Binary    bool              `json:"binary,omitempty"`
	// 运行时扩展通道参数（fs.watch / socket.*）
	GrantID            string `json:"grantId,omitempty"`
	Path               string `json:"path,omitempty"`
	Recursive          bool   `json:"recursive,omitempty"`
	Host               string `json:"host,omitempty"`
	Port               int    `json:"port,omitempty"`
	TLS                bool   `json:"tls,omitempty"`
	InsecureSkipVerify bool   `json:"insecureSkipVerify,omitempty"`
	ServerName         string `json:"serverName,omitempty"`
	CAPEM              string `json:"caPem,omitempty"`
}

type streamOut struct {
	Op       string `json:"op"`
	ID       string `json:"id,omitempty"`
	Data     string `json:"data,omitempty"`
	Binary   bool   `json:"binary,omitempty"`
	Stream   string `json:"stream,omitempty"`
	Code     int    `json:"code,omitempty"`
	Reason   string `json:"reason,omitempty"`
	ExitCode *int   `json:"exitCode,omitempty"`
	Message  string `json:"message,omitempty"`
}

type streamChannel struct {
	id       string
	input    func(data []byte, binary bool) (int, error)
	closeFn  func()
	resizeFn func(cols, rows int)
}

type streamConn struct {
	owner    string
	ws       *websocket.Conn
	writeMu  sync.Mutex
	mu       sync.Mutex
	channels map[string]*streamChannel
	closed   bool
}

func registerStreamRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/stream", handlePluginStream)
}

func parseWSProtocols(r *http.Request) []string {
	var out []string
	for _, hv := range r.Header.Values("Sec-WebSocket-Protocol") {
		for _, p := range strings.Split(hv, ",") {
			p = strings.TrimSpace(p)
			if p != "" {
				out = append(out, p)
			}
		}
	}
	return out
}

func handlePluginStream(w http.ResponseWriter, r *http.Request) {
	owner, err := pluginOwner(r)
	if err != nil || owner == "" {
		writeErr(w, http.StatusForbidden, errors.New("仅插件可建立流通道"))
		return
	}
	reqProtos := parseWSProtocols(r)
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		Subprotocols:   reqProtos,
		OriginPatterns: []string{"127.0.0.1:*", "localhost:*", "[::1]:*", "127.0.0.1", "localhost", "::1"},
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(8 << 20)
	sc := &streamConn{owner: owner, ws: conn, channels: map[string]*streamChannel{}}
	defer sc.shutdown()
	for {
		typ, data, err := conn.Read(context.Background())
		if err != nil {
			return
		}
		if typ != websocket.MessageText {
			continue
		}
		var msg streamIn
		if err := json.Unmarshal(data, &msg); err != nil {
			sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "控制帧不是合法 JSON"})
			continue
		}
		sc.handle(msg)
	}
}

func (sc *streamConn) emit(out streamOut) {
	raw, err := json.Marshal(out)
	if err != nil {
		return
	}
	sc.writeMu.Lock()
	defer sc.writeMu.Unlock()
	if sc.closed {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = sc.ws.Write(ctx, websocket.MessageText, raw)
}

func (sc *streamConn) getChannel(id string) *streamChannel {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.channels[id]
}

func (sc *streamConn) addChannel(id string, ch *streamChannel) bool {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.closed {
		return false
	}
	if _, exists := sc.channels[id]; exists {
		return false
	}
	sc.channels[id] = ch
	return true
}

func (sc *streamConn) removeChannel(id string) {
	sc.mu.Lock()
	delete(sc.channels, id)
	sc.mu.Unlock()
}

func (sc *streamConn) shutdown() {
	sc.mu.Lock()
	sc.closed = true
	chs := sc.channels
	sc.channels = map[string]*streamChannel{}
	sc.mu.Unlock()
	for _, ch := range chs {
		if ch.closeFn != nil {
			ch.closeFn()
		}
	}
	_ = sc.ws.Close(websocket.StatusNormalClosure, "bye")
}

func (sc *streamConn) handle(msg streamIn) {
	if msg.ID == "" {
		msg.ID = "c_" + randomHex(4)
	}
	switch msg.Op {
	case "open":
		sc.openChannel(msg)
	case "send":
		ch := sc.getChannel(msg.ID)
		if ch == nil || ch.input == nil {
			return
		}
		raw, err := base64.StdEncoding.DecodeString(msg.Data)
		if err != nil {
			sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "data 不是合法 base64"})
			return
		}
		if _, err := ch.input(raw, msg.Binary); err != nil {
			sc.emit(streamOut{Op: "error", ID: msg.ID, Message: err.Error()})
		}
	case "resize":
		if ch := sc.getChannel(msg.ID); ch != nil && ch.resizeFn != nil {
			ch.resizeFn(msg.Cols, msg.Rows)
		}
	case "close":
		sc.mu.Lock()
		ch := sc.channels[msg.ID]
		delete(sc.channels, msg.ID)
		sc.mu.Unlock()
		if ch != nil && ch.closeFn != nil {
			ch.closeFn()
		}
	}
}

func (sc *streamConn) emitData(id string, data []byte, binary bool, streamName string) {
	if len(data) == 0 {
		return
	}
	sc.emit(streamOut{
		Op: "data", ID: id,
		Data: base64.StdEncoding.EncodeToString(data), Binary: binary, Stream: streamName,
	})
}

func (sc *streamConn) emitClose(id string, code int, reason string, exitCode *int) {
	sc.emit(streamOut{Op: "close", ID: id, Code: code, Reason: reason, ExitCode: exitCode})
}

func (sc *streamConn) openChannel(msg streamIn) {
	switch msg.Kind {
	case "ws":
		sc.openWSChannel(msg)
	case "ssh.exec":
		sc.openSSHExecChannel(msg)
	case "ssh.shell":
		sc.openSSHShellChannel(msg)
	case "ssh.forward":
		sc.openSSHForwardChannel(msg)
	case "fs.watch":
		sc.openFSWatchChannel(msg)
	case "socket.tcp":
		sc.openSocketTCPChannel(msg)
	case "socket.udp":
		sc.openSocketUDPChannel(msg)
	default:
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "不支持的流类型：" + msg.Kind})
	}
}

func (sc *streamConn) openWSChannel(msg streamIn) {
	if !pluginRuntimeAllows(sc.owner, "websocket") {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "插件未声明 websocket 权限"})
		return
	}
	rawURL := strings.TrimSpace(msg.URL)
	if !strings.HasPrefix(rawURL, "ws://") && !strings.HasPrefix(rawURL, "wss://") {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "仅支持 ws:// 与 wss:// 地址"})
		return
	}
	hdr := http.Header{}
	for k, v := range msg.Headers {
		k = strings.TrimSpace(k)
		if k == "" || strings.ContainsAny(k, "\r\n:") || forbiddenUpstreamHeaders[strings.ToLower(k)] {
			continue
		}
		if strings.ContainsAny(v, "\r\n") {
			continue
		}
		hdr.Set(k, v)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	up, _, err := websocket.Dial(ctx, rawURL, &websocket.DialOptions{
		HTTPHeader:   hdr,
		Subprotocols: msg.Protocols,
		HTTPClient:   &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone()},
	})
	cancel()
	if err != nil {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "连接 WebSocket 失败：" + err.Error()})
		return
	}
	up.SetReadLimit(16 << 20)
	ch := &streamChannel{id: msg.ID}
	var closeOnce sync.Once
	closeUp := func() { closeOnce.Do(func() { _ = up.Close(websocket.StatusNormalClosure, "closed") }) }
	ch.closeFn = closeUp
	ch.input = func(data []byte, binary bool) (int, error) {
		typ := websocket.MessageText
		if binary {
			typ = websocket.MessageBinary
		}
		// 单条 send 的 binary 标记由消息决定；这里根据数据是否合法 UTF-8 交给调用方 binary 标记不可靠，
		// 因此客户端应在每条 send 中带 binary。server 无法在 input 闭包读取单条 binary，改在 handle 中暂存。
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := up.Write(ctx, typ, data); err != nil {
			return 0, err
		}
		return len(data), nil
	}
	if !sc.addChannel(msg.ID, ch) {
		closeUp()
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "通道 id 已存在"})
		return
	}
	sc.emit(streamOut{Op: "opened", ID: msg.ID})
	go func() {
		for {
			typ, data, err := up.Read(context.Background())
			if err != nil {
				code := int(websocket.CloseStatus(err))
				if code == -1 {
					code = 1006
				}
				sc.removeChannel(msg.ID)
				closeUp()
				sc.emitClose(msg.ID, code, err.Error(), nil)
				return
			}
			sc.emitData(msg.ID, data, typ == websocket.MessageBinary, "")
		}
	}()
}

func (sc *streamConn) openSSHExecChannel(msg streamIn) {
	if !pluginRuntimeAllows(sc.owner, "ssh") {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "插件未声明 ssh 权限"})
		return
	}
	s, err := getSSHSession(sc.owner, msg.SessionID)
	if err != nil {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: err.Error()})
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	if msg.TimeoutMs > 0 {
		to := time.Duration(msg.TimeoutMs) * time.Millisecond
		if to > sshExecMaxTimeout {
			to = sshExecMaxTimeout
		}
		var c2 context.CancelFunc
		ctx, c2 = context.WithTimeout(ctx, to)
		prev := cancel
		cancel = func() { c2(); prev() }
	}
	ch := &streamChannel{id: msg.ID, closeFn: cancel}
	if !sc.addChannel(msg.ID, ch) {
		cancel()
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "通道 id 已存在"})
		return
	}
	sc.emit(streamOut{Op: "opened", ID: msg.ID})
	go func() {
		defer cancel()
		sshExecChannel(ctx, s, msg.Command, func(data []byte, streamName string, binary bool) {
			sc.emitData(msg.ID, data, binary, streamName)
		}, func(exitCode int, errMsg string) {
			sc.removeChannel(msg.ID)
			if errMsg != "" {
				sc.emit(streamOut{Op: "error", ID: msg.ID, Message: errMsg})
				sc.emitClose(msg.ID, 0, errMsg, nil)
				return
			}
			ec := exitCode
			sc.emitClose(msg.ID, 0, "", &ec)
		})
	}()
}

func (sc *streamConn) openSSHShellChannel(msg streamIn) {
	if !pluginRuntimeAllows(sc.owner, "ssh") {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "插件未声明 ssh 权限"})
		return
	}
	s, err := getSSHSession(sc.owner, msg.SessionID)
	if err != nil {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: err.Error()})
		return
	}
	sess, err := s.client.NewSession()
	if err != nil {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "创建 SSH 会话失败：" + err.Error()})
		return
	}
	term := msg.Term
	if term == "" {
		term = "xterm-256color"
	}
	cols, rows := msg.Cols, msg.Rows
	if cols <= 0 {
		cols = 120
	}
	if rows <= 0 {
		rows = 32
	}
	modes := ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 14400, ssh.TTY_OP_OSPEED: 14400}
	if err := sess.RequestPty(term, rows, cols, modes); err != nil {
		_ = sess.Close()
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "申请终端失败：" + err.Error()})
		return
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "打开终端输入失败：" + err.Error()})
		return
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		_ = sess.Close()
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "打开终端输出失败：" + err.Error()})
		return
	}
	stderr, err := sess.StderrPipe()
	if err != nil {
		_ = sess.Close()
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "打开终端错误输出失败：" + err.Error()})
		return
	}
	if err := sess.Shell(); err != nil {
		_ = sess.Close()
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "启动终端失败：" + err.Error()})
		return
	}
	var closeOnce sync.Once
	closeShell := func() { closeOnce.Do(func() { _ = stdin.Close(); _ = sess.Close() }) }
	ch := &streamChannel{id: msg.ID, closeFn: closeShell}
	ch.input = func(data []byte, binary bool) (int, error) { return stdin.Write(data) }
	ch.resizeFn = func(c, r int) {
		if c > 0 && r > 0 {
			_ = sess.WindowChange(r, c)
		}
	}
	if !sc.addChannel(msg.ID, ch) {
		closeShell()
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "通道 id 已存在"})
		return
	}
	sc.emit(streamOut{Op: "opened", ID: msg.ID})
	pump := func(r interface{ Read([]byte) (int, error) }, name string) {
		buf := make([]byte, 32*1024)
		for {
			n, er := r.Read(buf)
			if n > 0 {
				sc.emitData(msg.ID, buf[:n], true, name)
			}
			if er != nil {
				return
			}
		}
	}
	go pump(stdout, "stdout")
	go pump(stderr, "stderr")
	go func() {
		err := sess.Wait()
		sc.removeChannel(msg.ID)
		closeShell()
		var exitPtr *int
		if err != nil {
			var ee *ssh.ExitError
			if errors.As(err, &ee) {
				v := ee.ExitStatus()
				exitPtr = &v
			}
		} else {
			v := 0
			exitPtr = &v
		}
		sc.emitClose(msg.ID, 0, "", exitPtr)
	}()
}

// webSocketSendMessage 保留供扩展：每条 send 的 binary 标记需要用独立控制入口。
// 现版本的 ws 通道 input 由 handle() 捕获 binary 标记前写入，实际上发送格式由 open 时的 binary 标记决定；
// 因此 handle() 在调用前会把 msg.Binary 写到通道的临时字段。见 streamChannel.binaryMode。

func streamScopeForKind(kind string) string {
	switch kind {
	case "ws":
		return "websocket"
	case "ssh.exec", "ssh.shell", "ssh.forward":
		return "ssh"
	case "fs.watch":
		return "filesystem"
	case "socket.tcp", "socket.udp":
		return "socket"
	default:
		return kind
	}
}

var _ = fmt.Sprintf
