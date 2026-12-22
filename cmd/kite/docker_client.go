package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// ---------- 连接配置规范化 ----------

// normalizeDockerConn 补全默认值并校验模式。
func normalizeDockerConn(c DockerConn) DockerConn {
	c.Mode = strings.ToLower(strings.TrimSpace(c.Mode))
	if c.Mode != "tcp" {
		c.Mode = "ssh"
	}
	c.Host = strings.TrimSpace(c.Host)
	if c.Host == "" {
		c.Host = "127.0.0.1"
	}
	if c.Mode == "tcp" {
		if c.Port <= 0 {
			if c.TLS {
				c.Port = 2376
			} else {
				c.Port = 2375
			}
		}
		c.User, c.KeyPath, c.KeyPassphrase, c.Socket, c.HostFingerprint = "", "", "", "", ""
		c.TLSCACert = strings.TrimSpace(c.TLSCACert)
		c.TLSClientCert = strings.TrimSpace(c.TLSClientCert)
	} else {
		if c.Port <= 0 {
			c.Port = 22
		}
		if strings.TrimSpace(c.User) == "" {
			c.User = "root"
		}
		c.Socket = defaultStr(strings.TrimSpace(c.Socket), "/var/run/docker.sock")
		c.KeyPath = strings.TrimSpace(c.KeyPath)
		c.HostFingerprint = strings.TrimSpace(c.HostFingerprint)
		c.TLS = false
		c.TLSCACert, c.TLSClientCert, c.TLSClientKey, c.TLSSkipVerify = "", "", "", false
	}
	return c
}

// normalizeSSHFingerprint 去掉可选的 "SHA256:" 前缀，便于用户粘贴不同格式的指纹。
func normalizeSSHFingerprint(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "SHA256:")
	return strings.TrimSpace(s)
}

// dockerTLSConfig 构造 TCP 直连模式的 TLS 配置：
//   - 未提供 CA 证书：保持历史行为跳过服务端证书校验（自签 / 测试环境开箱可用）；
//   - 提供 CA 证书：默认按该 CA 校验证书与主机名；勾选 TLSSkipVerify 可仍跳过校验；
//   - 提供客户端证书 + 私钥：启用双向 TLS（mTLS）。
func dockerTLSConfig(c DockerConn) (*tls.Config, error) {
	cfg := &tls.Config{InsecureSkipVerify: true, ServerName: c.Host, MinVersion: tls.VersionTLS12}
	if ca := strings.TrimSpace(c.TLSCACert); ca != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(ca)) {
			return nil, errors.New("TLS CA 证书无效（需要 PEM 格式）")
		}
		cfg.RootCAs = pool
		cfg.InsecureSkipVerify = c.TLSSkipVerify
	}
	certPEM := strings.TrimSpace(c.TLSClientCert)
	keyPEM := strings.TrimSpace(c.TLSClientKey)
	if certPEM != "" || keyPEM != "" {
		if certPEM == "" || keyPEM == "" {
			return nil, errors.New("TLS 客户端证书与私钥需要同时填写（mTLS）")
		}
		pair, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
		if err != nil {
			return nil, fmt.Errorf("TLS 客户端证书 / 私钥无效：%w", err)
		}
		cfg.Certificates = []tls.Certificate{pair}
	}
	return cfg, nil
}

// saveDockerHostFingerprint 把首次连接（TOFU）看到的 SSH 主机指纹写回连接配置。
func saveDockerHostFingerprint(connID, fp string) {
	if connID == "" || fp == "" {
		return
	}
	if _, err := updateConfig(func(c *AppConfig) {
		for i := range c.DockerConns {
			if c.DockerConns[i].ID == connID {
				if strings.TrimSpace(c.DockerConns[i].HostFingerprint) == "" {
					c.DockerConns[i].HostFingerprint = fp
				}
				return
			}
		}
	}); err != nil {
		log.Printf("kite: 保存 Docker 连接主机指纹失败: %v", err)
	}
}

// dockerEndpointLabel 返回连接方式的可读描述。
func dockerEndpointLabel(c DockerConn) string {
	c = normalizeDockerConn(c)
	if c.Mode == "tcp" {
		scheme := "http"
		if c.TLS {
			scheme = "https"
		}
		return fmt.Sprintf("%s://%s:%d", scheme, c.Host, c.Port)
	}
	return fmt.Sprintf("ssh://%s@%s:%d → %s", c.User, c.Host, c.Port, c.Socket)
}

// expandHome 支持私钥路径里的 ~/ 前缀。
func expandHome(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// ---------- Docker 客户端（HTTP over TCP / TLS / SSH 隧道） ----------

type dockerClient struct {
	httpc *http.Client
	base  string
	close func()
	// dial 打开一条到远端 Docker 守护进程的「原始」连接（SSH Socket 通道或 TCP/TLS），
	// 供 exec 的 HTTP Upgrade 劫持（交互式终端）使用。
	dial func(ctx context.Context) (net.Conn, error)
}

// buildDockerClient 构造到远程 Docker 守护进程的 HTTP 客户端：
//   - tcp：直连 http(s)://host:port（TLS 时跳过证书校验，适配自签证书）；
//   - ssh：建立 SSH 连接，再通过 direct-streamlocal 通道连接远端 Docker Unix Socket。
func buildDockerClient(conn DockerConn) (*dockerClient, error) {
	c := normalizeDockerConn(conn)
	if c.Host == "" {
		return nil, errors.New("请填写服务器地址")
	}
	if c.Mode == "tcp" {
		scheme := "http"
		tr := &http.Transport{
			Proxy:               nil,
			DialContext:         (&net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			MaxIdleConnsPerHost: 4,
			IdleConnTimeout:     90 * time.Second,
		}
		var tlsCfg *tls.Config
		if c.TLS {
			scheme = "https"
			var terr error
			tlsCfg, terr = dockerTLSConfig(c)
			if terr != nil {
				return nil, terr
			}
			tr.TLSClientConfig = tlsCfg
		}
		addr := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
		dialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
		rawDial := func(ctx context.Context) (net.Conn, error) {
			if c.TLS {
				td := &tls.Dialer{NetDialer: dialer, Config: tlsCfg}
				return td.DialContext(ctx, "tcp", addr)
			}
			return dialer.DialContext(ctx, "tcp", addr)
		}
		return &dockerClient{
			httpc: &http.Client{Transport: tr},
			base:  scheme + "://" + addr,
			close: tr.CloseIdleConnections,
			dial:  rawDial,
		}, nil
	}

	// SSH 模式：密码 / 私钥（可带口令）至少一个
	var auths []ssh.AuthMethod
	keyPath := expandHome(c.KeyPath)
	if keyPath != "" {
		raw, err := os.ReadFile(keyPath)
		if err != nil {
			return nil, fmt.Errorf("读取 SSH 私钥失败（%s）: %w", keyPath, err)
		}
		var signer ssh.Signer
		if c.KeyPassphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(raw, []byte(c.KeyPassphrase))
			if err != nil {
				return nil, fmt.Errorf("解析 SSH 私钥失败（私钥口令错误或格式不支持）: %w", err)
			}
		} else {
			signer, err = ssh.ParsePrivateKey(raw)
			if err != nil {
				return nil, fmt.Errorf("解析 SSH 私钥失败（如私钥带口令，请填写私钥口令）: %w", err)
			}
		}
		auths = append(auths, ssh.PublicKeys(signer))
	}
	if c.Password != "" {
		auths = append(auths, ssh.Password(c.Password))
	}
	if len(auths) == 0 {
		return nil, errors.New("SSH 模式需要填写密码或私钥文件路径")
	}
	// 主机指纹：填写后严格校验；留空则首次连接信任并记录（TOFU）。
	seenFP := ""
	var hostKeyCB ssh.HostKeyCallback
	if expected := normalizeSSHFingerprint(c.HostFingerprint); expected != "" {
		hostKeyCB = func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			got := ssh.FingerprintSHA256(key)
			if normalizeSSHFingerprint(got) != expected {
				return fmt.Errorf("SSH 主机指纹不匹配（%s）：连接中固定为 SHA256:%s，服务器实际为 %s。如确认服务器重装或更换了密钥，请清空连接中的主机指纹后重试", hostname, expected, got)
			}
			return nil
		}
	} else {
		hostKeyCB = func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			seenFP = ssh.FingerprintSHA256(key)
			return nil
		}
	}
	sshCfg := &ssh.ClientConfig{
		User:            c.User,
		Auth:            auths,
		HostKeyCallback: hostKeyCB,
		Timeout:         8 * time.Second,
	}
	addr := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	tcpConn, err := net.DialTimeout("tcp", addr, 8*time.Second)
	if err != nil {
		return nil, fmt.Errorf("无法连接 SSH 服务器 %s: %w", addr, err)
	}
	sshConn, chans, reqs, err := ssh.NewClientConn(tcpConn, addr, sshCfg)
	if err != nil {
		_ = tcpConn.Close()
		return nil, fmt.Errorf("SSH 认证失败（%s）: %w", addr, err)
	}
	if c.HostFingerprint == "" && seenFP != "" && conn.ID != "" {
		saveDockerHostFingerprint(conn.ID, seenFP)
	}
	sshClient := ssh.NewClient(sshConn, chans, reqs)
	socket := defaultStr(c.Socket, "/var/run/docker.sock")

	// 优先用 OpenSSH 的 direct-streamlocal 直接连远端 Docker Socket；
	// 若服务器禁止转发（AllowStreamLocalForwarding no，会返回 administratively prohibited），
	// 回退到 SSH exec `docker system dial-stdio` 隧道（不依赖转发权限，要求远端有 docker CLI）。
	useStreamLocal := true
	if probe, err := sshClient.Dial("unix", socket); err == nil {
		_ = probe.Close()
	} else {
		useStreamLocal = false
	}

	rawDial := func(ctx context.Context) (net.Conn, error) {
		// 忽略目标 host:port，统一访问远端 Docker Socket
		if useStreamLocal {
			conn, err := sshClient.DialContext(ctx, "unix", socket)
			if err != nil {
				return nil, fmt.Errorf("SSH 通道连接 %s 失败: %w", socket, err)
			}
			return conn, nil
		}
		return dialDockerSSHExec(ctx, sshClient)
	}
	tr := &http.Transport{
		Proxy:               nil,
		DialContext:         func(ctx context.Context, _, _ string) (net.Conn, error) { return rawDial(ctx) },
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     90 * time.Second,
	}
	return &dockerClient{
		httpc: &http.Client{Transport: tr},
		base:  "http://localhost",
		close: func() {
			tr.CloseIdleConnections()
			_ = sshClient.Close()
		},
		dial: rawDial,
	}, nil
}

var (
	dockerClientsMu sync.Mutex
	dockerClients   = map[string]*dockerClient{}
)

// getDockerClient 返回缓存连接；conn.ID 为空时创建一次性客户端。
func getDockerClient(conn DockerConn) (dc *dockerClient, cached bool, err error) {
	if conn.ID == "" {
		dc, err = buildDockerClient(conn)
		return dc, false, err
	}
	dockerClientsMu.Lock()
	if c := dockerClients[conn.ID]; c != nil {
		dockerClientsMu.Unlock()
		return c, true, nil
	}
	dockerClientsMu.Unlock()

	dc, err = buildDockerClient(conn)
	if err != nil {
		return nil, false, err
	}
	dockerClientsMu.Lock()
	if old := dockerClients[conn.ID]; old != nil {
		dockerClientsMu.Unlock()
		dc.close()
		return old, true, nil
	}
	dockerClients[conn.ID] = dc
	dockerClientsMu.Unlock()
	return dc, true, nil
}

// dropDockerClient 丢弃失效的缓存连接（SSH 断开 / 守护进程重启后自动重连用）。
func dropDockerClient(conn DockerConn, dc *dockerClient) {
	if conn.ID == "" {
		if dc != nil && dc.close != nil {
			dc.close()
		}
		return
	}
	dockerClientsMu.Lock()
	if dockerClients[conn.ID] == dc {
		delete(dockerClients, conn.ID)
	}
	dockerClientsMu.Unlock()
	if dc != nil && dc.close != nil {
		dc.close()
	}
}

// closeDockerClients 关闭并清空所有缓存的 Docker 客户端（连接配置变化 / 退出时）。
func closeDockerClients() {
	dockerClientsMu.Lock()
	m := dockerClients
	dockerClients = map[string]*dockerClient{}
	dockerClientsMu.Unlock()
	for _, dc := range m {
		if dc.close != nil {
			dc.close()
		}
	}
}

// dockerDo 发起一次 Docker Engine API 请求，返回响应体与状态码。
// 连接层错误（如 SSH 空闲断开）会重建客户端并重试一次。
func dockerDo(ctx context.Context, conn DockerConn, method, path string, query url.Values, body any) ([]byte, int, error) {
	var payload []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		payload = b
	}
	target := path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}

	var firstErr error
	for attempt := 0; attempt < 2; attempt++ {
		dc, cached, err := getDockerClient(conn)
		if err != nil {
			return nil, 0, err
		}
		req, err := http.NewRequestWithContext(ctx, method, dc.base+target, bytes.NewReader(payload))
		if err != nil {
			if !cached {
				dc.close()
			}
			return nil, 0, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		resp, err := dc.httpc.Do(req)
		if err != nil {
			if cached {
				dropDockerClient(conn, dc)
			} else {
				dc.close()
			}
			firstErr = err
			if ctx.Err() != nil {
				return nil, 0, ctx.Err()
			}
			continue // 重试一次（重连 SSH / 重建 TCP 连接）
		}
		data, rerr := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		_ = resp.Body.Close()
		if rerr != nil {
			if cached {
				dropDockerClient(conn, dc)
			} else {
				dc.close()
			}
			firstErr = rerr
			if ctx.Err() != nil {
				return nil, 0, ctx.Err()
			}
			continue
		}
		if !cached {
			dc.close()
		}
		return data, resp.StatusCode, nil
	}
	if firstErr == nil {
		firstErr = errors.New("请求 Docker 失败")
	}
	return nil, 0, firstErr
}

// dockerAPICall 封装 dockerDo：非 2xx/304 状态转成可读错误，并把 JSON 响应解码到 out。
func dockerAPICall(conn DockerConn, timeout time.Duration, method, path string, query url.Values, body any, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	data, status, err := dockerDo(ctx, conn, method, path, query, body)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("请求 Docker 超时（%s）", timeout)
		}
		return fmt.Errorf("无法连接 Docker：%w", err)
	}
	if status < 200 || status >= 300 {
		// 304 Not Modified（例如停止已停止的容器）视为成功
		if status == http.StatusNotModified {
			return nil
		}
		return fmt.Errorf("Docker 返回错误（%d）：%s", status, dockerErrMessage(data, status))
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("解析 Docker 响应失败：%w", err)
		}
	}
	return nil
}

func dockerErrMessage(data []byte, status int) string {
	var e struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &e) == nil && strings.TrimSpace(e.Message) != "" {
		return strings.TrimSpace(e.Message)
	}
	s := strings.TrimSpace(string(data))
	if s == "" {
		return http.StatusText(status)
	}
	return truncateStr(s, 300)
}

// sshExecConn 把一条 SSH exec 会话（stdin/stdout）适配为 net.Conn，供 HTTP Transport 使用。
type sshExecConn struct {
	sess   *ssh.Session
	r      io.Reader
	w      io.WriteCloser
	closed sync.Once
	desc   string
}

func (c *sshExecConn) Read(p []byte) (int, error)  { return c.r.Read(p) }
func (c *sshExecConn) Write(p []byte) (int, error) { return c.w.Write(p) }
func (c *sshExecConn) Close() error {
	c.closed.Do(func() {
		_ = c.w.Close()
		_ = c.sess.Close()
	})
	return nil
}
func (c *sshExecConn) LocalAddr() net.Addr                { return sshConnAddr("local") }
func (c *sshExecConn) RemoteAddr() net.Addr               { return sshConnAddr("remote") }
func (c *sshExecConn) SetDeadline(t time.Time) error      { return nil }
func (c *sshExecConn) SetReadDeadline(t time.Time) error  { return nil }
func (c *sshExecConn) SetWriteDeadline(t time.Time) error { return nil }

type sshConnAddr string

func (a sshConnAddr) Network() string { return "ssh" }
func (a sshConnAddr) String() string  { return string(a) }

// dialDockerSSHExec 启动远端 `docker system dial-stdio`，把 Docker Engine API 的 HTTP 流量
// 通过该进程的 stdin/stdout 透传（等价于 HTTP over Unix Socket 的 SSH 隧道，无需端口转发）。
func dialDockerSSHExec(ctx context.Context, client *ssh.Client) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sess, err := client.NewSession()
	if err != nil {
		return nil, fmt.Errorf("创建 SSH 会话失败: %w", err)
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		return nil, fmt.Errorf("获取 SSH 标准输入失败: %w", err)
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		_ = sess.Close()
		return nil, fmt.Errorf("获取 SSH 标准输出失败: %w", err)
	}
	var stderr bytes.Buffer
	sess.Stderr = &stderr
	if err := sess.Start("docker system dial-stdio"); err != nil {
		_ = sess.Close()
		return nil, fmt.Errorf("远端无法启动 `docker system dial-stdio`（请确认服务器已安装 Docker CLI，或允许 SSH StreamLocal 转发）: %w", err)
	}
	return &sshExecConn{sess: sess, r: stdout, w: stdin, desc: "docker system dial-stdio"}, nil
}

// demuxDockerStream 解析 Docker 多路复用流（8 字节头：streamType + 3 字节 0 + 4 字节长度）。
// tty=true 或数据不符合多路复用格式时按原始文本返回。
func demuxDockerStream(data []byte, tty bool) string {
	if tty || len(data) == 0 {
		return string(data)
	}
	var out bytes.Buffer
	rest := data
	for len(rest) >= 8 {
		if rest[0] > 2 || rest[1] != 0 || rest[2] != 0 || rest[3] != 0 {
			return string(data)
		}
		size := int(binary.BigEndian.Uint32(rest[4:8]))
		if size < 0 || size > len(rest)-8 {
			return string(data)
		}
		out.Write(rest[8 : 8+size])
		rest = rest[8+size:]
	}
	if len(rest) != 0 {
		return string(data)
	}
	return out.String()
}

// dockerExecArgv 决定容器内命令的 argv：包含 shell 元字符时走 /bin/sh -c，否则直接拆分参数。
func dockerExecArgv(command string) []string {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil
	}
	if strings.ContainsAny(command, "|&;<>()$`*?~\\\n'\"") {
		return []string{"/bin/sh", "-c", command}
	}
	args := splitCommand(command)
	if len(args) == 0 {
		return nil
	}
	return args
}

// ---------- 原始连接 / 交互式 exec（HTTP Upgrade 劫持） ----------

// dockerOpenRaw 打开一条到远端 Docker 守护进程的原始连接（用于 exec start 升级后的双向流）。
// 返回的 cleanup 会关闭原始连接；一次性客户端会同时释放 SSH/TCP 资源。
func dockerOpenRaw(conn DockerConn) (net.Conn, func(), error) {
	dc, cached, err := getDockerClient(conn)
	if err != nil {
		return nil, nil, err
	}
	if dc.dial == nil {
		if !cached {
			dc.close()
		}
		return nil, nil, errors.New("当前连接不支持原始流")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	nc, err := dc.dial(ctx)
	if err != nil {
		if cached {
			dropDockerClient(conn, dc)
		} else {
			dc.close()
		}
		return nil, nil, fmt.Errorf("打开 Docker 连接失败：%w", err)
	}
	cleanup := func() {
		_ = nc.Close()
		if !cached && dc.close != nil {
			dc.close()
		}
	}
	return nc, cleanup, nil
}

// dockerExecStartRaw 发送 POST /exec/{id}/start（Connection: Upgrade / Upgrade: tcp），
// 读取 101/200 响应头后返回双向原始流（已处理 bufio 中预读到的输出）。
func dockerExecStartRaw(conn DockerConn, execID string) (net.Conn, func(), error) {
	nc, cleanup, err := dockerOpenRaw(conn)
	if err != nil {
		return nil, nil, err
	}
	payload := []byte(`{"Detach":false,"Tty":true}`)
	req := fmt.Sprintf(
		"POST /exec/%s/start HTTP/1.1\r\nHost: docker\r\nUser-Agent: kite-terminal\r\nContent-Type: application/json\r\nContent-Length: %d\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n%s",
		dockerPathID(execID), len(payload), payload,
	)
	if _, err := nc.Write([]byte(req)); err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("发送 exec 启动请求失败：%w", err)
	}
	br := bufio.NewReaderSize(nc, 64*1024)
	statusLine, err := br.ReadString('\n')
	if err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("读取 exec 响应失败：%w", err)
	}
	statusLine = strings.TrimRight(statusLine, "\r\n")
	parts := strings.SplitN(statusLine, " ", 3)
	code := 0
	if len(parts) >= 2 {
		code, _ = strconv.Atoi(parts[1])
	}
	// 读完响应头
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			cleanup()
			return nil, nil, fmt.Errorf("读取 exec 响应头失败：%w", err)
		}
		if strings.TrimRight(line, "\r\n") == "" {
			break
		}
	}
	if code != http.StatusSwitchingProtocols && code != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(br, 8<<10))
		// 响应体可能是 chunked 编码：尽量提取其中的 JSON message
		msg := dockerErrMessage(body, code)
		if i := strings.Index(msg, `"message"`); i >= 0 {
			var parsed struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(body, &parsed) == nil && strings.TrimSpace(parsed.Message) != "" {
				msg = parsed.Message
			}
		}
		cleanup()
		return nil, nil, fmt.Errorf("Docker exec 启动失败（%d）：%s", code, msg)
	}
	return &dockerPrebufConn{Conn: nc, r: br}, cleanup, nil
}

// dockerPrebufConn 让后续读取优先消费握手时 bufio 已预读到的流数据。
type dockerPrebufConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *dockerPrebufConn) Read(p []byte) (int, error) { return c.r.Read(p) }
