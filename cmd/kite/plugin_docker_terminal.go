package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/websocket"
)

// ---------- 交互式容器终端（WebSocket + Docker exec TTY） ----------
//
// 协议：浏览器连接 ws(s)://<插件来源>/api/docker/exec/ws?connId=&container=&shell=&user=，
// token 通过 Sec-WebSocket-Protocol 子协议传入（浏览器 WebSocket 不能自定义请求头）。
// 连接建立后双方收发 JSON 文本帧：
//
//	客户端 → 服务端：
//	  {"type":"input","data":"ls\r"}          键盘输入 / 粘贴文本
//	  {"type":"resize","cols":120,"rows":32}  终端尺寸变化
//	  {"type":"close"}                        主动关闭
//	服务端 → 客户端：
//	  {"type":"ready","shell":"…","execId":"…"}
//	  {"type":"output","data":"<base64>"}      容器 PTY 输出（原始字节）
//	  {"type":"exit","code":0}                 进程结束（code 为退出码，可能缺省）
//	  {"type":"error","message":"…"}           连接 / 启动失败

type dockerTerminalIn struct {
	Type string `json:"type"`
	Data string `json:"data,omitempty"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
}

type dockerTerminalOut struct {
	Type    string `json:"type"`
	Data    string `json:"data,omitempty"`
	Code    *int   `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
	Shell   string `json:"shell,omitempty"`
	ExecID  string `json:"execId,omitempty"`
}

var dockerTerminalWS = websocket.Server{
	Handshake: dockerTerminalHandshake,
	Handler:   dockerTerminalServe,
}

// 容器内可用的常见 shell（也接受 auto：优先 bash，依次回退 sh / ash）。
var dockerAllowedShells = map[string]bool{
	"/bin/sh": true, "/bin/bash": true, "/bin/ash": true, "/bin/zsh": true,
	"/usr/bin/sh": true, "/usr/bin/bash": true, "/usr/bin/zsh": true,
}

// dockerTerminalArgv 把 shell 选择转成 exec 的 Cmd 与展示名。
func dockerTerminalArgv(shell string) ([]string, string, error) {
	s := strings.TrimSpace(shell)
	if s == "" || strings.EqualFold(s, "auto") {
		// 有 bash 用 bash，否则回退 sh / ash（覆盖 Debian/Ubuntu、Alpine、BusyBox 镜像）
		return []string{
			"/bin/sh", "-c",
			"if command -v bash >/dev/null 2>&1; then exec bash; elif command -v sh >/dev/null 2>&1; then exec sh; elif command -v ash >/dev/null 2>&1; then exec ash; else exec /bin/sh; fi",
		}, "自动（优先 bash）", nil
	}
	if !dockerAllowedShells[s] {
		return nil, "", fmt.Errorf("不支持的 shell：%s", shell)
	}
	return []string{s}, s, nil
}

func dockerTerminalHandshake(cfg *websocket.Config, r *http.Request) error {
	// 只允许同源页面连接（防止其他本地页面借用浏览器发起跨站 WebSocket）
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			return errors.New("非法的 WebSocket 来源")
		}
	}
	// 从浏览器传来的子协议中选出有效的 Kite token 并回显（仅一个）
	for _, p := range cfg.Protocol {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, ok := kiteTokenIdentity(p); ok {
			cfg.Protocol = []string{p}
			return nil
		}
	}
	return errors.New("缺少有效的终端令牌")
}

func handleDockerExecWSHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, errors.New("WebSocket 终端仅支持 GET 请求"))
		return
	}
	dockerTerminalWS.ServeHTTP(w, r)
}

// dockerExecCreate 在容器内创建一个 TTY 交互式 exec 实例，返回 exec ID。
func dockerExecCreate(conn DockerConn, container string, cmd []string, user string) (string, error) {
	body := map[string]any{
		"AttachStdin":  true,
		"AttachStdout": true,
		"AttachStderr": true,
		"Tty":          true,
		"Cmd":          cmd,
		"Env":          []string{"TERM=xterm-256color", "COLORTERM=truecolor"},
	}
	if user != "" {
		body["User"] = user
	}
	var created struct {
		ID string `json:"Id"`
	}
	if err := dockerAPICall(conn, 15*time.Second, http.MethodPost, "/containers/"+dockerPathID(container)+"/exec", nil, body, &created); err != nil {
		return "", err
	}
	if created.ID == "" {
		return "", errors.New("Docker 未返回 exec ID")
	}
	return created.ID, nil
}

// dockerExecResize 通知 Docker 调整 exec TTY 的行列数（resize 失败不影响终端主流程）。
func dockerExecResize(conn DockerConn, execID string, rows, cols int) error {
	if rows < 1 {
		rows = 24
	}
	if cols < 1 {
		cols = 80
	}
	if rows > 500 {
		rows = 500
	}
	if cols > 1000 {
		cols = 1000
	}
	q := url.Values{"h": {strconv.Itoa(rows)}, "w": {strconv.Itoa(cols)}}
	return dockerAPICall(conn, 6*time.Second, http.MethodPost, "/exec/"+dockerPathID(execID)+"/resize", q, nil, nil)
}

// dockerExecExitCode 读取 exec 退出码：进程刚结束时 Docker 可能短暂仍返回 Running=true，重试几次。
func dockerExecExitCode(conn DockerConn, execID string) (int, bool) {
	for attempt := 0; attempt < 4; attempt++ {
		var insp struct {
			ExitCode *int `json:"ExitCode"`
			Running  bool `json:"Running"`
		}
		err := dockerAPICall(conn, 8*time.Second, http.MethodGet, "/exec/"+dockerPathID(execID)+"/json", nil, nil, &insp)
		if err == nil && insp.ExitCode != nil && !insp.Running {
			return *insp.ExitCode, true
		}
		if attempt < 3 {
			time.Sleep(70 * time.Millisecond)
		}
	}
	return 0, false
}

func dockerTerminalServe(ws *websocket.Conn) {
	ws.PayloadType = websocket.TextFrame
	send := func(ev dockerTerminalOut) bool {
		b, err := json.Marshal(ev)
		if err != nil {
			return false
		}
		return websocket.Message.Send(ws, string(b)) == nil
	}
	fail := func(msg string) {
		send(dockerTerminalOut{Type: "error", Message: msg})
		// 留一点时间让浏览器把错误帧派发给页面，再关闭连接
		time.Sleep(30 * time.Millisecond)
		_ = ws.Close()
	}

	q := ws.Request().URL.Query()
	container := strings.TrimSpace(q.Get("container"))
	if container == "" {
		fail("缺少容器 ID")
		return
	}
	if len(container) > 256 || strings.ContainsAny(container, "\r\n\x00") {
		fail("无效的容器 ID")
		return
	}
	user := strings.TrimSpace(q.Get("user"))
	if len(user) > 64 || strings.ContainsAny(user, "\r\n\x00") {
		fail("无效的用户名")
		return
	}
	cmd, shellName, err := dockerTerminalArgv(q.Get("shell"))
	if err != nil {
		fail(err.Error())
		return
	}
	conn, err := (dockerReq{ConnID: strings.TrimSpace(q.Get("connId"))}).resolveConn()
	if err != nil {
		fail(err.Error())
		return
	}

	execID, err := dockerExecCreate(conn, container, cmd, user)
	if err != nil {
		fail(err.Error())
		return
	}
	raw, cleanup, err := dockerExecStartRaw(conn, execID)
	if err != nil {
		fail(err.Error())
		return
	}
	defer cleanup()

	var closeOnce sync.Once
	closeAll := func(ev *dockerTerminalOut) {
		closeOnce.Do(func() {
			if ev != nil {
				send(*ev)
				// 确保 exit / error 事件先被页面处理，再断开 WebSocket
				time.Sleep(20 * time.Millisecond)
			}
			_ = raw.Close()
			_ = ws.Close()
		})
	}
	if !send(dockerTerminalOut{Type: "ready", Shell: shellName, ExecID: execID}) {
		closeAll(nil)
		return
	}

	// 容器 PTY 输出 → WebSocket
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		buf := make([]byte, 32*1024)
		for {
			n, rerr := raw.Read(buf)
			if n > 0 {
				if !send(dockerTerminalOut{Type: "output", Data: base64.StdEncoding.EncodeToString(buf[:n])}) {
					return
				}
			}
			if rerr == nil {
				continue
			}
			// 本端主动关闭（浏览器断开 / close 消息）：
			if errors.Is(rerr, net.ErrClosed) || errors.Is(rerr, io.ErrClosedPipe) {
				return
			}
			if code, ok := dockerExecExitCode(conn, execID); ok {
				closeAll(&dockerTerminalOut{Type: "exit", Code: &code})
			} else if errors.Is(rerr, io.EOF) {
				closeAll(&dockerTerminalOut{Type: "exit", Message: "终端会话已结束"})
			} else {
				closeAll(&dockerTerminalOut{Type: "exit", Message: "终端连接中断：" + rerr.Error()})
			}
			return
		}
	}()

	// WebSocket 输入 → 容器 stdin / 尺寸调整
inputLoop:
	for {
		var rawMsg string
		if err := websocket.Message.Receive(ws, &rawMsg); err != nil {
			break
		}
		var in dockerTerminalIn
		if err := json.Unmarshal([]byte(rawMsg), &in); err != nil {
			continue
		}
		switch in.Type {
		case "input":
			if in.Data == "" {
				continue
			}
			if _, werr := raw.Write([]byte(in.Data)); werr != nil {
				if code, ok := dockerExecExitCode(conn, execID); ok {
					closeAll(&dockerTerminalOut{Type: "exit", Code: &code})
				} else {
					closeAll(&dockerTerminalOut{Type: "exit", Message: "写入终端失败：" + werr.Error()})
				}
				break inputLoop
			}
		case "resize":
			if in.Cols > 0 && in.Rows > 0 {
				_ = dockerExecResize(conn, execID, in.Rows, in.Cols)
			}
		case "close":
			break inputLoop
		}
	}

	_ = raw.Close()
	select {
	case <-readDone:
	case <-time.After(1500 * time.Millisecond):
	}
	_ = ws.Close()
}
