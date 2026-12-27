package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// SSH 端口转发：
//   - 直连通道：/api/stream kind "ssh.forward"（经当前 SSH 会话打开到 host:port 的 TCP 通道，字节流双向转发）
//   - 本地回环转发：POST /api/ssh/local-forward/start|stop、GET /api/ssh/local-forward/list
//     在 127.0.0.1 监听本地端口，把接受的连接经 SSH 会话转发到远端 host:port。
//
// 约束：仅出站；禁止云元数据地址；每插件直连转发上限 16、本地监听转发上限 8；
// 本地监听只绑定 127.0.0.1；会话关闭或授权撤销时自动停止关联的本地转发。

const (
	maxSSHForwardsPerPlugin       = 16
	maxSSHLocalForwardsPerPlugin  = 8
	sshForwardDialTimeout         = 15 * time.Second
	sshLocalForwardListenLoopback = "127.0.0.1"
)

var (
	sshForwardMu     sync.Mutex
	sshForwardActive = map[string]int{}
	sshLocalForwards = map[string]*sshLocalForward{}
)

func sshForwardAcquire(owner string) bool {
	sshForwardMu.Lock()
	defer sshForwardMu.Unlock()
	if owner != "" && sshForwardActive[owner] >= maxSSHForwardsPerPlugin {
		return false
	}
	sshForwardActive[owner]++
	return true
}

func sshForwardRelease(owner string) {
	sshForwardMu.Lock()
	defer sshForwardMu.Unlock()
	if n := sshForwardActive[owner]; n <= 1 {
		delete(sshForwardActive, owner)
	} else {
		sshForwardActive[owner] = n - 1
	}
}

func (sc *streamConn) openSSHForwardChannel(msg streamIn) {
	if !pluginRuntimeAllows(sc.owner, "ssh") {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "插件未声明 ssh 权限"})
		return
	}
	s, err := getSSHSession(sc.owner, msg.SessionID)
	if err != nil {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: err.Error()})
		return
	}
	host := strings.TrimSpace(msg.Host)
	if host == "" || strings.ContainsAny(host, " \t\r\n\x00") {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "转发目标 host 无效"})
		return
	}
	if socketBlockedHost(host) {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "禁止转发到云元数据地址"})
		return
	}
	if msg.Port <= 0 || msg.Port > 65535 {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "转发目标 port 需在 1–65535"})
		return
	}
	if !sshForwardAcquire(sc.owner) {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "SSH 转发通道数已达上限（16）"})
		return
	}
	addr := net.JoinHostPort(host, strconv.Itoa(msg.Port))
	timeout := time.Duration(msg.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = sshForwardDialTimeout
	}
	if timeout > 60*time.Second {
		timeout = 60 * time.Second
	}
	conn, err := sshDialThrough(s.client, addr, timeout)
	if err != nil {
		sshForwardRelease(sc.owner)
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "通过 SSH 打开转发通道失败：" + err.Error()})
		return
	}
	ch := &streamChannel{id: msg.ID}
	var closeOnce sync.Once
	closeConn := func() {
		closeOnce.Do(func() {
			_ = conn.Close()
			sshForwardRelease(sc.owner)
		})
	}
	ch.closeFn = closeConn
	ch.input = func(data []byte, binary bool) (int, error) {
		_ = conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
		return conn.Write(data)
	}
	if !sc.addChannel(msg.ID, ch) {
		closeConn()
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "通道 id 已存在"})
		return
	}
	sc.emit(streamOut{Op: "opened", ID: msg.ID})
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, rerr := conn.Read(buf)
			if n > 0 {
				sc.emitData(msg.ID, buf[:n], true, "")
			}
			if rerr != nil {
				sc.removeChannel(msg.ID)
				closeConn()
				code := 0
				reason := ""
				if !errors.Is(rerr, io.EOF) {
					code = 1006
					reason = rerr.Error()
				}
				sc.emitClose(msg.ID, code, reason, nil)
				return
			}
		}
	}()
}

// ---------- 本地回环转发（127.0.0.1） ----------

type sshLocalForward struct {
	id        string
	owner     string
	sessionID string
	listen    string
	target    string
	sshClient *ssh.Client
	ln        net.Listener
	mu        sync.Mutex
	conns     map[net.Conn]struct{}
}

func (f *sshLocalForward) track(local, remote net.Conn) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.conns == nil {
		return false
	}
	f.conns[local] = struct{}{}
	f.conns[remote] = struct{}{}
	return true
}

func (f *sshLocalForward) untrack(local, remote net.Conn) {
	f.mu.Lock()
	delete(f.conns, local)
	delete(f.conns, remote)
	f.mu.Unlock()
}

func (f *sshLocalForward) close() {
	f.mu.Lock()
	if f.conns == nil {
		f.mu.Unlock()
		return
	}
	conns := f.conns
	f.conns = nil
	ln := f.ln
	f.ln = nil
	f.mu.Unlock()
	if ln != nil {
		_ = ln.Close()
	}
	for c := range conns {
		_ = c.Close()
	}
}

func (f *sshLocalForward) serve(local net.Conn) {
	remote, err := sshDialThrough(f.sshClient, f.target, sshForwardDialTimeout)
	if err != nil {
		_ = local.Close()
		return
	}
	if !f.track(local, remote) {
		_ = local.Close()
		_ = remote.Close()
		return
	}
	defer func() {
		f.untrack(local, remote)
		_ = local.Close()
		_ = remote.Close()
	}()
	var wg sync.WaitGroup
	wg.Add(2)
	copyDir := func(dst, src net.Conn) {
		defer wg.Done()
		_, _ = io.Copy(dst, src)
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		}
	}
	go copyDir(remote, local)
	go copyDir(local, remote)
	wg.Wait()
}

func sshForwardOwner(w http.ResponseWriter, r *http.Request) (string, bool) {
	owner, err := pluginOwner(r)
	if err != nil || owner == "" || !pluginIDValid(owner) {
		writeErr(w, http.StatusForbidden, errors.New("仅插件可调用"))
		return "", false
	}
	if !pluginRuntimeAllows(owner, "ssh") {
		writeErr(w, http.StatusForbidden, errors.New("插件未声明 ssh 权限"))
		return "", false
	}
	return owner, true
}

func registerSSHForwardRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/ssh/local-forward/start", handleSSHLocalForwardStart)
	mux.HandleFunc("/api/ssh/local-forward/stop", handleSSHLocalForwardStop)
	mux.HandleFunc("/api/ssh/local-forward/list", handleSSHLocalForwardList)
}

func handleSSHLocalForwardStart(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, ok := sshForwardOwner(w, r)
	if !ok {
		return
	}
	var in struct {
		SessionID  string `json:"sessionId"`
		Host       string `json:"host"`
		Port       int    `json:"port"`
		ListenPort int    `json:"listenPort"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	host := strings.TrimSpace(in.Host)
	if host == "" || strings.ContainsAny(host, " \t\r\n\x00") {
		writeErr(w, http.StatusBadRequest, errors.New("host 无效"))
		return
	}
	if socketBlockedHost(host) {
		writeErr(w, http.StatusBadRequest, errors.New("禁止转发到云元数据地址"))
		return
	}
	if in.Port < 1 || in.Port > 65535 {
		writeErr(w, http.StatusBadRequest, errors.New("port 需在 1–65535"))
		return
	}
	if in.ListenPort < 0 || in.ListenPort > 65535 {
		writeErr(w, http.StatusBadRequest, errors.New("listenPort 需在 0–65535（0 为自动分配）"))
		return
	}
	sess, err := getSSHSession(owner, in.SessionID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	sshForwardMu.Lock()
	count := 0
	for _, f := range sshLocalForwards {
		if f.owner == owner {
			count++
		}
	}
	if count >= maxSSHLocalForwardsPerPlugin {
		sshForwardMu.Unlock()
		writeErr(w, http.StatusTooManyRequests, fmt.Errorf("本地转发数量已达上限（%d）", maxSSHLocalForwardsPerPlugin))
		return
	}
	addr := net.JoinHostPort(sshLocalForwardListenLoopback, strconv.Itoa(in.ListenPort))
	ln, lerr := net.Listen("tcp", addr)
	if lerr != nil {
		sshForwardMu.Unlock()
		writeErr(w, http.StatusBadRequest, errors.New("监听本地回环端口失败（端口可能已被占用）"))
		return
	}
	target := net.JoinHostPort(host, strconv.Itoa(in.Port))
	f := &sshLocalForward{
		id:        "sshf_" + randomHex(6),
		owner:     owner,
		sessionID: sess.id,
		listen:    ln.Addr().String(),
		target:    target,
		sshClient: sess.client,
		ln:        ln,
		conns:     map[net.Conn]struct{}{},
	}
	sshLocalForwards[f.id] = f
	sshForwardMu.Unlock()
	go func() {
		for {
			local, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go f.serve(local)
		}
	}()
	writeJSON(w, http.StatusOK, map[string]any{
		"id":        f.id,
		"sessionId": sess.id,
		"listen":    f.listen,
		"host":      host,
		"port":      in.Port,
		"target":    target,
	})
}

func handleSSHLocalForwardStop(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, ok := sshForwardOwner(w, r)
	if !ok {
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	id := strings.TrimSpace(in.ID)
	sshForwardMu.Lock()
	f := sshLocalForwards[id]
	if f != nil && f.owner != owner {
		f = nil
	}
	if f != nil {
		delete(sshLocalForwards, id)
	}
	sshForwardMu.Unlock()
	if f == nil {
		writeErr(w, http.StatusNotFound, errors.New("本地转发不存在或已停止"))
		return
	}
	f.close()
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "stopped": true})
}

func handleSSHLocalForwardList(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	owner, ok := sshForwardOwner(w, r)
	if !ok {
		return
	}
	sshForwardMu.Lock()
	list := make([]map[string]any, 0, 4)
	for _, f := range sshLocalForwards {
		if f.owner != owner {
			continue
		}
		list = append(list, map[string]any{
			"id": f.id, "sessionId": f.sessionID, "listen": f.listen, "target": f.target,
		})
	}
	sshForwardMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"forwards": list})
}

// stopSSHForwardsForSession 在 SSH 会话关闭时停止关联的本地转发。
func stopSSHForwardsForSession(sessionID string) {
	sshForwardMu.Lock()
	var stop []*sshLocalForward
	for id, f := range sshLocalForwards {
		if f.sessionID == sessionID {
			stop = append(stop, f)
			delete(sshLocalForwards, id)
		}
	}
	sshForwardMu.Unlock()
	for _, f := range stop {
		f.close()
	}
}
