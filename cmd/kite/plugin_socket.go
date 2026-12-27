package main

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 原始 TCP / UDP / TLS 客户端（scope: socket），经统一流通道 /api/stream 复用：
//
//	{"op":"open","id":"s1","kind":"socket.tcp","host":"10.0.0.5","port":9000,"tls":false,"timeoutMs":15000}
//	{"op":"open","id":"u1","kind":"socket.udp","host":"1.1.1.1","port":53}
//
// 仅主动出站连接，不提供监听端口；每个插件最多 16 个并发连接；
// 连接超时默认 15 秒（timeoutMs 可覆盖，上限 2 分钟）。

const (
	maxSocketPerPlugin     = 16
	defaultSocketTimeoutMs = 15_000
	maxSocketTimeoutMs     = 120_000
)

var (
	socketActiveMu sync.Mutex
	socketActive   = map[string]int{}
)

func socketAcquire(owner string) bool {
	socketActiveMu.Lock()
	defer socketActiveMu.Unlock()
	if owner != "" && socketActive[owner] >= maxSocketPerPlugin {
		return false
	}
	socketActive[owner]++
	return true
}

func socketRelease(owner string) {
	socketActiveMu.Lock()
	defer socketActiveMu.Unlock()
	if n := socketActive[owner]; n <= 1 {
		delete(socketActive, owner)
	} else {
		socketActive[owner] = n - 1
	}
}

func socketBlockedHost(host string) bool {
	host = strings.TrimSpace(host)
	return host == "169.254.169.254" || strings.EqualFold(host, "metadata.google.internal")
}

func (sc *streamConn) openSocketTCPChannel(msg streamIn) {
	if !pluginRuntimeAllows(sc.owner, "socket") {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "插件未声明 socket 权限"})
		return
	}
	host := strings.TrimSpace(msg.Host)
	if host == "" || strings.ContainsAny(host, " \t\r\n\x00") {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "host 无效"})
		return
	}
	if socketBlockedHost(host) {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "禁止访问云元数据地址"})
		return
	}
	if msg.Port <= 0 || msg.Port > 65535 {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "port 需在 1–65535"})
		return
	}
	if !socketAcquire(sc.owner) {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "连接数已达上限（16 个）"})
		return
	}
	timeout := time.Duration(msg.TimeoutMs) * time.Millisecond
	if msg.TimeoutMs <= 0 {
		timeout = defaultSocketTimeoutMs * time.Millisecond
	}
	if timeout > maxSocketTimeoutMs*time.Millisecond {
		timeout = maxSocketTimeoutMs * time.Millisecond
	}
	addr := net.JoinHostPort(host, strconv.Itoa(msg.Port))
	var (
		conn net.Conn
		err  error
	)
	if msg.TLS {
		cfg := &tls.Config{
			ServerName:         strings.TrimSpace(msg.ServerName),
			InsecureSkipVerify: msg.InsecureSkipVerify, //nolint:gosec // 插件显式选择
		}
		if cfg.ServerName == "" {
			cfg.ServerName = host
		}
		if strings.TrimSpace(msg.CAPEM) != "" {
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM([]byte(msg.CAPEM)) {
				socketRelease(sc.owner)
				sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "caPem 不是有效的 PEM 证书"})
				return
			}
			cfg.RootCAs = pool
		}
		conn, err = tls.DialWithDialer(&net.Dialer{Timeout: timeout}, "tcp", addr, cfg)
	} else {
		conn, err = net.DialTimeout("tcp", addr, timeout)
	}
	if err != nil {
		socketRelease(sc.owner)
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "连接失败：" + err.Error()})
		return
	}
	sc.attachSocketChannel(msg.ID, conn, func() { socketRelease(sc.owner) })
}

func (sc *streamConn) openSocketUDPChannel(msg streamIn) {
	if !pluginRuntimeAllows(sc.owner, "socket") {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "插件未声明 socket 权限"})
		return
	}
	host := strings.TrimSpace(msg.Host)
	if host == "" || strings.ContainsAny(host, " \t\r\n\x00") {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "host 无效"})
		return
	}
	if socketBlockedHost(host) {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "禁止访问云元数据地址"})
		return
	}
	if msg.Port <= 0 || msg.Port > 65535 {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "port 需在 1–65535"})
		return
	}
	if !socketAcquire(sc.owner) {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "连接数已达上限（16 个）"})
		return
	}
	timeout := time.Duration(msg.TimeoutMs) * time.Millisecond
	if msg.TimeoutMs <= 0 {
		timeout = defaultSocketTimeoutMs * time.Millisecond
	}
	if timeout > maxSocketTimeoutMs*time.Millisecond {
		timeout = maxSocketTimeoutMs * time.Millisecond
	}
	addr := net.JoinHostPort(host, strconv.Itoa(msg.Port))
	conn, err := net.DialTimeout("udp", addr, timeout)
	if err != nil {
		socketRelease(sc.owner)
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "连接 UDP 失败：" + err.Error()})
		return
	}
	sc.attachSocketChannel(msg.ID, conn, func() { socketRelease(sc.owner) })
}

func (sc *streamConn) attachSocketChannel(id string, conn net.Conn, release func()) {
	ch := &streamChannel{id: id}
	var closeOnce sync.Once
	closeConn := func() {
		closeOnce.Do(func() {
			_ = conn.Close()
			release()
		})
	}
	ch.closeFn = closeConn
	ch.input = func(data []byte, binary bool) (int, error) {
		_ = conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
		return conn.Write(data)
	}
	if !sc.addChannel(id, ch) {
		closeConn()
		sc.emit(streamOut{Op: "error", ID: id, Message: "通道 id 已存在"})
		return
	}
	sc.emit(streamOut{Op: "opened", ID: id})
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, rerr := conn.Read(buf)
			if n > 0 {
				// 原始字节：binary=true，JS 侧收到 Uint8Array（文本由插件自行解码）。
				sc.emitData(id, buf[:n], true, "")
			}
			if rerr != nil {
				sc.removeChannel(id)
				closeConn()
				code := 0
				reason := ""
				if !errors.Is(rerr, io.EOF) {
					if ne, ok := rerr.(net.Error); ok && ne.Timeout() {
						reason = "timeout"
					} else {
						code = 1006
						reason = rerr.Error()
					}
				}
				sc.emitClose(id, code, reason, nil)
				return
			}
		}
	}()
}
