package main

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// SSH 连接辅助：支持经已有会话（jumpSessionId）或嵌套跳板机配置（jump）连接目标主机。
// 跳板机只转发 TCP（direct-tcpip），跳板链最多 2 层；跳板连接的生命周期跟随目标会话。

const maxSSHJumpDepth = 2

func sshValidateConnectInput(owner string, in *sshConnectInput, depth int) error {
	if in == nil {
		return errors.New("缺少 SSH 连接配置")
	}
	if depth > maxSSHJumpDepth {
		return fmt.Errorf("跳板机层级过多（最多 %d 层）", maxSSHJumpDepth)
	}
	if strings.TrimSpace(in.Host) == "" {
		return errors.New("缺少 host")
	}
	if in.Port == 0 {
		in.Port = 22
	}
	if in.Port < 1 || in.Port > 65535 {
		return errors.New("port 需在 1–65535")
	}
	if strings.TrimSpace(in.Username) == "" {
		return errors.New("缺少 username")
	}
	if _, err := sshAuthMethods(owner, *in); err != nil {
		return err
	}
	jumpID := strings.TrimSpace(in.JumpSessionID)
	if jumpID != "" && in.Jump != nil {
		return errors.New("jumpSessionId 与 jump 配置不能同时提供")
	}
	if jumpID != "" {
		if depth > 0 {
			return errors.New("仅最外层连接支持通过 jumpSessionId 复用跳板机会话")
		}
	}
	if in.Jump != nil {
		if err := sshValidateConnectInput(owner, in.Jump, depth+1); err != nil {
			return fmt.Errorf("跳板机配置无效：%w", err)
		}
	}
	return nil
}

// sshDialThrough 通过已建立的 SSH 客户端打开到目标地址的 TCP 通道（带超时）。
func sshDialThrough(client *ssh.Client, addr string, timeout time.Duration) (net.Conn, error) {
	if client == nil {
		return nil, errors.New("SSH 客户端不可用")
	}
	if timeout <= 0 {
		timeout = defaultSSHTimeout
	}
	type dialRes struct {
		conn net.Conn
		err  error
	}
	ch := make(chan dialRes, 1)
	go func() {
		conn, err := client.Dial("tcp", addr)
		ch <- dialRes{conn: conn, err: err}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case res := <-ch:
		if res.err != nil {
			return nil, res.err
		}
		return res.conn, nil
	case <-timer.C:
		go func() {
			if res := <-ch; res.conn != nil {
				_ = res.conn.Close()
			}
		}()
		return nil, fmt.Errorf("通过 SSH 连接 %s 超时", addr)
	}
}

// sshDialClient 建立 SSH 客户端连接；返回需要随会话一起关闭的额外跳板机客户端列表。
func sshDialClient(owner string, in sshConnectInput, depth int) (*ssh.Client, []*ssh.Client, func() string, string, error) {
	host := strings.TrimSpace(in.Host)
	port := in.Port
	if port == 0 {
		port = 22
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	timeout := time.Duration(in.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = defaultSSHTimeout
	}
	if timeout > 60*time.Second {
		timeout = 60 * time.Second
	}
	auth, err := sshAuthMethods(owner, in)
	if err != nil {
		return nil, nil, func() string { return "" }, "", err
	}
	cb, presented := sshHostKeyCallback(in.HostKeyPolicy, in.TrustFingerprint)

	var (
		rawConn    net.Conn
		extraClose []*ssh.Client
	)
	closeExtras := func() {
		for _, c := range extraClose {
			if c != nil {
				_ = c.Close()
			}
		}
	}
	jumpID := strings.TrimSpace(in.JumpSessionID)
	switch {
	case jumpID != "":
		js, jerr := getSSHSession(owner, jumpID)
		if jerr != nil {
			return nil, nil, presented, "", fmt.Errorf("跳板机会话不可用：%w", jerr)
		}
		conn, derr := sshDialThrough(js.client, addr, timeout)
		if derr != nil {
			return nil, nil, presented, "", fmt.Errorf("通过跳板机会话连接 %s 失败：%w", addr, derr)
		}
		rawConn = conn
	case in.Jump != nil:
		jumpClient, jumpExtras, _, _, jerr := sshDialClient(owner, *in.Jump, depth+1)
		if jerr != nil {
			return nil, nil, presented, "", fmt.Errorf("连接跳板机失败：%w", jerr)
		}
		extraClose = append(extraClose, jumpExtras...)
		extraClose = append(extraClose, jumpClient)
		conn, derr := sshDialThrough(jumpClient, addr, timeout)
		if derr != nil {
			closeExtras()
			return nil, nil, presented, "", fmt.Errorf("通过跳板机连接 %s 失败：%w", addr, derr)
		}
		rawConn = conn
	default:
		conn, derr := net.DialTimeout("tcp", addr, timeout)
		if derr != nil {
			return nil, nil, presented, "", fmt.Errorf("连接 %s 失败：%w", addr, derr)
		}
		rawConn = conn
	}

	cfg := &ssh.ClientConfig{
		User:            strings.TrimSpace(in.Username),
		Auth:            auth,
		HostKeyCallback: cb,
		Timeout:         timeout,
	}
	_ = rawConn.SetDeadline(time.Now().Add(timeout))
	cc, chans, reqs, err := ssh.NewClientConn(rawConn, addr, cfg)
	_ = rawConn.SetDeadline(time.Time{})
	if err != nil {
		_ = rawConn.Close()
		closeExtras()
		return nil, nil, presented, "", err
	}
	return ssh.NewClient(cc, chans, reqs), extraClose, presented, string(cc.ServerVersion()), nil
}
