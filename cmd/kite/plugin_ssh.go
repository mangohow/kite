package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// SSH / SFTP 运行时能力（scope: ssh）。
//
//	POST /api/ssh/connect        建立会话（密码 / 私钥 / secretRef，known_hosts 主机密钥校验）
//	POST /api/ssh/close          关闭会话
//	POST /api/ssh/sftp/list      列目录
//	POST /api/ssh/sftp/stat      文件信息
//	POST /api/ssh/sftp/read      读取小文件（base64，≤ 32MB）
//	POST /api/ssh/sftp/write     写入小文件（base64，≤ 32MB）
//	GET  /api/ssh/sftp/download?sessionId=&path=   流式下载
//	POST /api/ssh/sftp/upload?sessionId=&path=    流式上传（请求体）
//	POST /api/ssh/sftp/mkdir|rename|remove|chmod
//
// 交互 shell / exec 流式输出经 /api/stream 通道（kind: ssh.shell / ssh.exec）。

const (
	defaultSSHTimeout   = 10 * time.Second
	maxSSHSessionsPerP  = 8
	sshSessionIdleTTL   = 10 * time.Minute
	sshMaxSmallFileSize = 32 << 20
	sshExecDefaultTO    = 60 * time.Second
	sshExecMaxTimeout   = 10 * time.Minute
	sshMaxOutputBytes   = 8 << 20
)

type sshSession struct {
	id        string
	owner     string
	client    *ssh.Client
	createdAt time.Time
	lastUsed  time.Time
	mu        sync.Mutex // 保护 sftp 客户端与生命周期
	sftp      *sftp.Client
	closed    bool
}

var (
	sshMu          sync.Mutex
	sshSessions    = map[string]*sshSession{}
	sshCleanupOnce sync.Once
	sshCleanupStop = make(chan struct{})
	sshHostKeyMu   sync.Mutex
)

func sshKnownHostsPath() string {
	return filepath.Join(configDir(), "known_hosts")
}

func sshHostToken(hostport string) string {
	h, p, err := net.SplitHostPort(hostport)
	if err != nil {
		return strings.TrimSpace(hostport)
	}
	if p == "22" {
		return h
	}
	return "[" + h + "]:" + p
}

func sshKnownHostsLookup(token string) ([]ssh.PublicKey, error) {
	raw, err := os.ReadFile(sshKnownHostsPath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var keys []ssh.PublicKey
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		matched := false
		for _, pat := range strings.Split(fields[0], ",") {
			if pat == token {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(fields[1] + " " + fields[2]))
		if err != nil {
			continue
		}
		keys = append(keys, key)
	}
	return keys, nil
}

func sshAppendKnownHost(token string, key ssh.PublicKey) error {
	sshHostKeyMu.Lock()
	defer sshHostKeyMu.Unlock()
	path := sshKnownHostsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	line := fmt.Sprintf("%s %s %s\n", token, key.Type(), base64.StdEncoding.EncodeToString(key.Marshal()))
	_, err = f.WriteString(line)
	return err
}

type sshHostKeyUnknownError struct {
	Fingerprint string
	Mismatch    bool
}

func (e *sshHostKeyUnknownError) Error() string {
	if e.Mismatch {
		return fmt.Sprintf("主机密钥与该地址在 known_hosts 中记录不一致（%s）；请核对后更新 known_hosts 或使用 insecure 策略", e.Fingerprint)
	}
	return fmt.Sprintf("主机密钥未记录（%s）；请确认指纹后使用 trustFingerprint 重试，或使用 insecure 策略", e.Fingerprint)
}

func sshHostKeyCallback(policy, trustFingerprint string) (ssh.HostKeyCallback, func() string) {
	var presented string
	policy = strings.ToLower(strings.TrimSpace(policy))
	if policy == "" {
		policy = "strict"
	}
	cb := func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		fp := ssh.FingerprintSHA256(key)
		presented = fp
		if policy == "insecure" {
			return nil
		}
		token := sshHostToken(hostname)
		keys, err := sshKnownHostsLookup(token)
		if err != nil {
			return fmt.Errorf("读取 known_hosts 失败：%w", err)
		}
		for _, k := range keys {
			if string(k.Marshal()) == string(key.Marshal()) {
				return nil
			}
		}
		if len(keys) > 0 {
			return &sshHostKeyUnknownError{Fingerprint: fp, Mismatch: true}
		}
		switch policy {
		case "accept-new":
			if err := sshAppendKnownHost(token, key); err != nil {
				return fmt.Errorf("写入 known_hosts 失败：%w", err)
			}
			return nil
		case "ask":
			if trustFingerprint != "" && strings.TrimSpace(trustFingerprint) == fp {
				if err := sshAppendKnownHost(token, key); err != nil {
					return fmt.Errorf("写入 known_hosts 失败：%w", err)
				}
				return nil
			}
			return &sshHostKeyUnknownError{Fingerprint: fp}
		default:
			return &sshHostKeyUnknownError{Fingerprint: fp}
		}
	}
	return cb, func() string { return presented }
}

func resolvePluginSettingString(pluginID, key string) string {
	p := findPlugin(pluginID)
	if p == nil || strings.TrimSpace(key) == "" {
		return ""
	}
	eff := effectivePluginSettings(*p)
	if v, ok := eff[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
		return fmt.Sprint(v)
	}
	return ""
}

func resolveSecretRef(pluginID, ref string, inline string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return inline
	}
	for _, prefix := range []string{"settings:", "secrets:", "secret:", "vault:"} {
		if !strings.HasPrefix(ref, prefix) {
			continue
		}
		key := strings.TrimSpace(strings.TrimPrefix(ref, prefix))
		if prefix == "settings:" {
			if v := resolvePluginSettingString(pluginID, key); v != "" {
				return v
			}
			return inline
		}
		if v, ok, err := pluginSecretGet(pluginID, key); err == nil && ok && v != "" {
			return v
		}
		return inline
	}
	return inline
}

type sshConnectInput struct {
	Host             string `json:"host"`
	Port             int    `json:"port"`
	Username         string `json:"username"`
	Password         string `json:"password,omitempty"`
	PasswordRef      string `json:"passwordRef,omitempty"`
	PrivateKey       string `json:"privateKey,omitempty"`
	PrivateKeyRef    string `json:"privateKeyRef,omitempty"`
	Passphrase       string `json:"passphrase,omitempty"`
	PassphraseRef    string `json:"passphraseRef,omitempty"`
	HostKeyPolicy    string `json:"hostKeyPolicy,omitempty"`
	TrustFingerprint string `json:"trustFingerprint,omitempty"`
	TimeoutMs        int    `json:"timeoutMs,omitempty"`
}

func sshSessionCountForOwner(owner string) int {
	n := 0
	for _, s := range sshSessions {
		if s.owner == owner {
			n++
		}
	}
	return n
}

func getSSHSession(owner, id string) (*sshSession, error) {
	sshMu.Lock()
	s := sshSessions[strings.TrimSpace(id)]
	if s == nil || s.owner != owner {
		sshMu.Unlock()
		return nil, errors.New("SSH 会话不存在或已关闭")
	}
	s.lastUsed = time.Now()
	sshMu.Unlock()
	return s, nil
}

func closeSSHSession(s *sshSession) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	if s.sftp != nil {
		_ = s.sftp.Close()
		s.sftp = nil
	}
	s.mu.Unlock()
	_ = s.client.Close()
	sshMu.Lock()
	if cur := sshSessions[s.id]; cur == s {
		delete(sshSessions, s.id)
	}
	sshMu.Unlock()
}

func cleanupSSHSessions() {
	now := time.Now()
	var expired []*sshSession
	sshMu.Lock()
	for id, s := range sshSessions {
		if now.Sub(s.lastUsed) > sshSessionIdleTTL || findPlugin(s.owner) == nil {
			expired = append(expired, s)
			delete(sshSessions, id)
		}
	}
	sshMu.Unlock()
	for _, s := range expired {
		closeSSHSession(s)
	}
}

func startSSHCleanupOnce() {
	sshCleanupOnce.Do(func() {
		go func() {
			t := time.NewTicker(time.Minute)
			defer t.Stop()
			for {
				select {
				case <-sshCleanupStop:
					return
				case <-t.C:
					cleanupSSHSessions()
				}
			}
		}()
	})
}

func sshAuthMethods(owner string, in sshConnectInput) ([]ssh.AuthMethod, error) {
	var methods []ssh.AuthMethod
	password := resolveSecretRef(owner, in.PasswordRef, in.Password)
	if password != "" {
		methods = append(methods, ssh.Password(password))
	}
	keyPEM := resolveSecretRef(owner, in.PrivateKeyRef, in.PrivateKey)
	passphrase := resolveSecretRef(owner, in.PassphraseRef, in.Passphrase)
	if strings.TrimSpace(keyPEM) != "" {
		var (
			signer ssh.Signer
			err    error
		)
		if passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(keyPEM), []byte(passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(keyPEM))
		}
		if err != nil {
			return nil, fmt.Errorf("解析 SSH 私钥失败：%w", err)
		}
		methods = append(methods, ssh.PublicKeys(signer))
	}
	return methods, nil
}

func handleSSHConnect(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, err := pluginOwner(r)
	if err != nil || owner == "" {
		writeErr(w, http.StatusForbidden, errors.New("仅插件可调用"))
		return
	}
	startSSHCleanupOnce()
	var in sshConnectInput
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	host := strings.TrimSpace(in.Host)
	if host == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少 host"))
		return
	}
	port := in.Port
	if port == 0 {
		port = 22
	}
	if port < 1 || port > 65535 {
		writeErr(w, http.StatusBadRequest, errors.New("port 需在 1–65535"))
		return
	}
	username := strings.TrimSpace(in.Username)
	if username == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少 username"))
		return
	}
	auth, err := sshAuthMethods(owner, in)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	sshMu.Lock()
	count := sshSessionCountForOwner(owner)
	sshMu.Unlock()
	if count >= maxSSHSessionsPerP {
		writeErr(w, http.StatusTooManyRequests, fmt.Errorf("SSH 会话数量已达上限（%d）", maxSSHSessionsPerP))
		return
	}
	timeout := time.Duration(in.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = defaultSSHTimeout
	}
	if timeout > 60*time.Second {
		timeout = 60 * time.Second
	}
	cb, presented := sshHostKeyCallback(in.HostKeyPolicy, in.TrustFingerprint)
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("连接 %s 失败：%w", addr, err))
		return
	}
	cfg := &ssh.ClientConfig{
		User:            username,
		Auth:            auth,
		HostKeyCallback: cb,
		Timeout:         timeout,
	}
	_ = conn.SetDeadline(time.Now().Add(timeout))
	cc, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	_ = conn.SetDeadline(time.Time{})
	if err != nil {
		_ = conn.Close()
		var hkErr *sshHostKeyUnknownError
		if errors.As(err, &hkErr) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":       hkErr.Error(),
				"code":        "host_key_unknown",
				"mismatch":    hkErr.Mismatch,
				"fingerprint": hkErr.Fingerprint,
			})
			return
		}
		writeErr(w, http.StatusBadGateway, fmt.Errorf("SSH 认证或握手失败：%w", err))
		return
	}
	client := ssh.NewClient(cc, chans, reqs)
	sess := &sshSession{
		id:        "ssh_" + randomHex(8),
		owner:     owner,
		client:    client,
		createdAt: time.Now(),
		lastUsed:  time.Now(),
	}
	sshMu.Lock()
	sshSessions[sess.id] = sess
	sshMu.Unlock()
	fp := presented()
	writeJSON(w, http.StatusOK, map[string]any{
		"sessionId":     sess.id,
		"host":          host,
		"port":          port,
		"username":      username,
		"fingerprint":   fp,
		"serverVersion": string(cc.ServerVersion()),
		"hostKeyPolicy": in.HostKeyPolicy,
	})
}

func handleSSHClose(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, err := pluginOwner(r)
	if err != nil || owner == "" {
		writeErr(w, http.StatusForbidden, errors.New("仅插件可调用"))
		return
	}
	var in struct {
		SessionID string `json:"sessionId"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s, err := getSSHSession(owner, in.SessionID)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	closeSSHSession(s)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *sshSession) sftpClient() (*sftp.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("SSH 会话已关闭")
	}
	if s.sftp != nil {
		return s.sftp, nil
	}
	c, err := sftp.NewClient(s.client)
	if err != nil {
		return nil, fmt.Errorf("打开 SFTP 子系统失败：%w", err)
	}
	s.sftp = c
	return c, nil
}

func requireOwnerSession(w http.ResponseWriter, r *http.Request) (string, *sshSession, bool) {
	owner, err := pluginOwner(r)
	if err != nil || owner == "" {
		writeErr(w, http.StatusForbidden, errors.New("仅插件可调用"))
		return "", nil, false
	}
	id := strings.TrimSpace(r.URL.Query().Get("sessionId"))
	if id == "" {
		var body struct {
			SessionID string `json:"sessionId"`
		}
		_ = decodeBody(r, &body)
		id = body.SessionID
	}
	if id == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少 sessionId"))
		return "", nil, false
	}
	s, err := getSSHSession(owner, id)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return "", nil, false
	}
	return owner, s, true
}

type sshFileEntry struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	Mode    string `json:"mode"`
	IsDir   bool   `json:"isDir"`
	ModTime int64  `json:"modTime"`
}

func toSSHFileEntry(fi os.FileInfo, path string) sshFileEntry {
	return sshFileEntry{
		Name:    fi.Name(),
		Path:    path,
		Size:    fi.Size(),
		Mode:    fi.Mode().String(),
		IsDir:   fi.IsDir(),
		ModTime: fi.ModTime().UnixMilli(),
	}
}

func handleSSHSFTPList(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, err := pluginOwner(r)
	if err != nil || owner == "" {
		writeErr(w, http.StatusForbidden, errors.New("仅插件可调用"))
		return
	}
	var in struct {
		SessionID string `json:"sessionId"`
		Path      string `json:"path"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s, err := getSSHSession(owner, in.SessionID)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	c, err := s.sftpClient()
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	path := strings.TrimSpace(in.Path)
	if path == "" {
		path = "."
	}
	infos, err := c.ReadDir(path)
	if err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("列出远程目录失败：%w", err))
		return
	}
	entries := make([]sshFileEntry, 0, len(infos))
	for _, fi := range infos {
		p := strings.TrimRight(path, "/") + "/" + fi.Name()
		if path == "." {
			p = fi.Name()
		}
		entries = append(entries, toSSHFileEntry(fi, p))
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": path, "entries": entries})
}

func handleSSHSFTPStat(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, err := pluginOwner(r)
	if err != nil || owner == "" {
		writeErr(w, http.StatusForbidden, errors.New("仅插件可调用"))
		return
	}
	var in struct {
		SessionID string `json:"sessionId"`
		Path      string `json:"path"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	s, err := getSSHSession(owner, in.SessionID)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	c, err := s.sftpClient()
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	fi, err := c.Stat(in.Path)
	if err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("读取远程文件信息失败：%w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": toSSHFileEntry(fi, in.Path)})
}

func handleSSHSFTPRead(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, err := pluginOwner(r)
	if err != nil || owner == "" {
		writeErr(w, http.StatusForbidden, errors.New("仅插件可调用"))
		return
	}
	var in struct {
		SessionID string `json:"sessionId"`
		Path      string `json:"path"`
		MaxBytes  int64  `json:"maxBytes,omitempty"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(in.Path) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少 path"))
		return
	}
	s, err := getSSHSession(owner, in.SessionID)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	c, err := s.sftpClient()
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	f, err := c.Open(in.Path)
	if err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("打开远程文件失败：%w", err))
		return
	}
	defer f.Close()
	limit := in.MaxBytes
	if limit <= 0 || limit > sshMaxSmallFileSize {
		limit = sshMaxSmallFileSize
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("读取远程文件失败：%w", err))
		return
	}
	if int64(len(data)) > limit {
		writeErr(w, http.StatusRequestEntityTooLarge, fmt.Errorf("远程文件超过读取上限（%d 字节）", limit))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":          in.Path,
		"size":          len(data),
		"contentBase64": base64.StdEncoding.EncodeToString(data),
	})
}

func handleSSHSFTPWrite(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, err := pluginOwner(r)
	if err != nil || owner == "" {
		writeErr(w, http.StatusForbidden, errors.New("仅插件可调用"))
		return
	}
	var in struct {
		SessionID     string `json:"sessionId"`
		Path          string `json:"path"`
		ContentBase64 string `json:"contentBase64"`
		Mode          string `json:"mode,omitempty"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(in.Path) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少 path"))
		return
	}
	data, err := base64.StdEncoding.DecodeString(in.ContentBase64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("contentBase64 无效"))
		return
	}
	if len(data) > sshMaxSmallFileSize {
		writeErr(w, http.StatusRequestEntityTooLarge, fmt.Errorf("写入内容超过上限（%d 字节）", sshMaxSmallFileSize))
		return
	}
	s, err := getSSHSession(owner, in.SessionID)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	c, err := s.sftpClient()
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	mode := sftpFileMode(in.Mode, 0o644)
	f, err := c.OpenFile(in.Path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC)
	if err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("打开远程文件失败：%w", err))
		return
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		writeErr(w, http.StatusBadGateway, fmt.Errorf("写入远程文件失败：%w", err))
		return
	}
	if err := f.Close(); err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("关闭远程文件失败：%w", err))
		return
	}
	_ = c.Chmod(in.Path, mode)
	writeJSON(w, http.StatusOK, map[string]any{"path": in.Path, "size": len(data)})
}

func sftpFileMode(s string, def os.FileMode) os.FileMode {
	s = strings.TrimSpace(s)
	if s == "" {
		return def
	}
	v, err := strconv.ParseUint(s, 8, 32)
	if err != nil {
		return def
	}
	return os.FileMode(v)
}

func handleSSHSFTPMkdir(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, err := pluginOwner(r)
	if err != nil || owner == "" {
		writeErr(w, http.StatusForbidden, errors.New("仅插件可调用"))
		return
	}
	var in struct {
		SessionID string `json:"sessionId"`
		Path      string `json:"path"`
		Recursive bool   `json:"recursive"`
		Mode      string `json:"mode,omitempty"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(in.Path) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少 path"))
		return
	}
	s, err := getSSHSession(owner, in.SessionID)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	c, err := s.sftpClient()
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	if in.Recursive {
		err = c.MkdirAll(in.Path)
	} else {
		err = c.Mkdir(in.Path)
	}
	if err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("创建远程目录失败：%w", err))
		return
	}
	_ = c.Chmod(in.Path, sftpFileMode(in.Mode, 0o755))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": in.Path})
}

func handleSSHSFTPRename(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, err := pluginOwner(r)
	if err != nil || owner == "" {
		writeErr(w, http.StatusForbidden, errors.New("仅插件可调用"))
		return
	}
	var in struct {
		SessionID string `json:"sessionId"`
		OldPath   string `json:"oldPath"`
		NewPath   string `json:"newPath"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(in.OldPath) == "" || strings.TrimSpace(in.NewPath) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少 oldPath / newPath"))
		return
	}
	s, err := getSSHSession(owner, in.SessionID)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	c, err := s.sftpClient()
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	if err := c.Rename(in.OldPath, in.NewPath); err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("重命名失败：%w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func handleSSHSFTPRemove(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, err := pluginOwner(r)
	if err != nil || owner == "" {
		writeErr(w, http.StatusForbidden, errors.New("仅插件可调用"))
		return
	}
	var in struct {
		SessionID string `json:"sessionId"`
		Path      string `json:"path"`
		Recursive bool   `json:"recursive"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(in.Path) == "" || in.Path == "/" || in.Path == "." {
		writeErr(w, http.StatusBadRequest, errors.New("路径不能为空或根目录"))
		return
	}
	s, err := getSSHSession(owner, in.SessionID)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	c, err := s.sftpClient()
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	if in.Recursive {
		if err := c.RemoveAll(in.Path); err != nil {
			writeErr(w, http.StatusBadGateway, fmt.Errorf("删除远程目录失败：%w", err))
			return
		}
	} else {
		if err := c.Remove(in.Path); err != nil {
			writeErr(w, http.StatusBadGateway, fmt.Errorf("删除远程文件失败：%w", err))
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func handleSSHSFTPDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, errors.New("仅支持 GET"))
		return
	}
	owner, err := pluginOwner(r)
	if err != nil || owner == "" {
		writeErr(w, http.StatusForbidden, errors.New("仅插件可调用"))
		return
	}
	id := r.URL.Query().Get("sessionId")
	path := r.URL.Query().Get("path")
	if strings.TrimSpace(path) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少 path"))
		return
	}
	s, err := getSSHSession(owner, id)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	c, err := s.sftpClient()
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	f, err := c.Open(path)
	if err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("打开远程文件失败：%w", err))
		return
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil {
		w.Header().Set("X-Kite-File-Size", strconv.FormatInt(fi.Size(), 10))
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment; filename=\""+filepath.Base(path)+"\"")
	fl, _ := w.(http.Flusher)
	buf := make([]byte, 64*1024)
	for {
		n, er := f.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if fl != nil {
				fl.Flush()
			}
		}
		if er == io.EOF {
			return
		}
		if er != nil {
			return
		}
	}
}

func handleSSHSFTPUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		writeErr(w, http.StatusMethodNotAllowed, errors.New("仅支持 POST / PUT"))
		return
	}
	owner, err := pluginOwner(r)
	if err != nil || owner == "" {
		writeErr(w, http.StatusForbidden, errors.New("仅插件可调用"))
		return
	}
	id := r.URL.Query().Get("sessionId")
	path := r.URL.Query().Get("path")
	if strings.TrimSpace(path) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少 path"))
		return
	}
	s, err := getSSHSession(owner, id)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	c, err := s.sftpClient()
	if err != nil {
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	f, err := c.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC)
	if err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("打开远程文件失败：%w", err))
		return
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r.Body, 1<<30+1))
	if err != nil {
		_ = f.Close()
		writeErr(w, http.StatusBadGateway, fmt.Errorf("上传失败：%w", err))
		return
	}
	if n > 1<<30 {
		_ = f.Close()
		writeErr(w, http.StatusRequestEntityTooLarge, errors.New("上传文件超过 1GB 上限"))
		return
	}
	if err := f.Close(); err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("关闭远程文件失败：%w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": path, "size": n, "sha256": hex.EncodeToString(h.Sum(nil))})
}

func registerSSHRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/ssh/connect", handleSSHConnect)
	mux.HandleFunc("/api/ssh/close", handleSSHClose)
	mux.HandleFunc("/api/ssh/sftp/list", handleSSHSFTPList)
	mux.HandleFunc("/api/ssh/sftp/stat", handleSSHSFTPStat)
	mux.HandleFunc("/api/ssh/sftp/read", handleSSHSFTPRead)
	mux.HandleFunc("/api/ssh/sftp/write", handleSSHSFTPWrite)
	mux.HandleFunc("/api/ssh/sftp/mkdir", handleSSHSFTPMkdir)
	mux.HandleFunc("/api/ssh/sftp/rename", handleSSHSFTPRename)
	mux.HandleFunc("/api/ssh/sftp/remove", handleSSHSFTPRemove)
	mux.HandleFunc("/api/ssh/sftp/download", handleSSHSFTPDownload)
	mux.HandleFunc("/api/ssh/sftp/upload", handleSSHSFTPUpload)
}

// 避免 syscall 在其它平台空白引用；Windows 错误判断保留（连接被重置/关闭）。
var _ = syscall.Errno(0)

// sshSignalError 让 context 取消可中断阻塞中的 SSH 操作（用于 stream exec / shell）。
type sshEmitFunc func(data []byte, stream string, binary bool)

func sshExecChannel(ctx context.Context, s *sshSession, command string, emit sshEmitFunc, done func(exitCode int, errMsg string)) {
	ctx, cancel := context.WithTimeout(ctx, sshExecMaxTimeout)
	defer cancel()
	sess, err := s.client.NewSession()
	if err != nil {
		done(0, fmt.Sprintf("创建 SSH 会话失败：%v", err))
		return
	}
	defer sess.Close()
	stdout, err := sess.StdoutPipe()
	if err != nil {
		done(0, fmt.Sprintf("获取 stdout 失败：%v", err))
		return
	}
	stderr, err := sess.StderrPipe()
	if err != nil {
		done(0, fmt.Sprintf("获取 stderr 失败：%v", err))
		return
	}
	if err := sess.Start(command); err != nil {
		done(0, fmt.Sprintf("执行命令失败：%v", err))
		return
	}
	var wg sync.WaitGroup
	var total int64
	var totalMu sync.Mutex
	pump := func(r io.Reader, streamName string) {
		defer wg.Done()
		buf := make([]byte, 32*1024)
		for {
			n, er := r.Read(buf)
			if n > 0 {
				totalMu.Lock()
				remain := sshMaxOutputBytes - total
				totalMu.Unlock()
				if remain <= 0 {
					continue
				}
				chunk := buf[:n]
				if int64(len(chunk)) > remain {
					chunk = chunk[:remain]
				}
				totalMu.Lock()
				total += int64(len(chunk))
				totalMu.Unlock()
				emit(chunk, streamName, true)
			}
			if er != nil {
				return
			}
		}
	}
	wg.Add(2)
	go pump(stdout, "stdout")
	go pump(stderr, "stderr")
	waitCh := make(chan error, 1)
	go func() { waitCh <- sess.Wait() }()
	select {
	case <-ctx.Done():
		_ = sess.Signal(ssh.SIGTERM)
		_ = sess.Close()
		wg.Wait()
		done(0, "命令执行超时或已取消")
	case err := <-waitCh:
		wg.Wait()
		if err != nil {
			var exitErr *ssh.ExitError
			if errors.As(err, &exitErr) {
				done(exitErr.ExitStatus(), "")
				return
			}
			done(0, fmt.Sprintf("命令执行失败：%v", err))
			return
		}
		done(0, "")
	}
}
