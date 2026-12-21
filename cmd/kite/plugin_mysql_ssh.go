package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/ssh"
)

// MySQL 连接可选的 SSH 隧道：通过跳板机（SSH）拨号到 MySQL 地址。
// 每条底层 TCP 连接对应一个独立的 SSH 客户端，连接关闭时一并关闭，不需要额外清理缓存。

var sshDialSeq uint64

// mysqlSSHConn 把 SSH 通道拨出的 net.Conn 与其 SSH 客户端绑定，Close 时两者一起释放。
type mysqlSSHConn struct {
	net.Conn
	client *ssh.Client
}

func (c *mysqlSSHConn) Close() error {
	err := c.Conn.Close()
	if c.client != nil {
		_ = c.client.Close()
		c.client = nil
	}
	return err
}

// SSH 通道（x/crypto/ssh 的 tcpChan）不支持设置读写超时，go-sql-driver 在握手 / 查询时
// 会调用 SetDeadline 并检查错误，因此这里把超时设置降级为 no-op；查询超时与取消由
// context 关闭连接（Close 会一并关闭 SSH 客户端）来保证。
func (c *mysqlSSHConn) SetDeadline(time.Time) error      { return nil }
func (c *mysqlSSHConn) SetReadDeadline(time.Time) error  { return nil }
func (c *mysqlSSHConn) SetWriteDeadline(time.Time) error { return nil }

// dialMySQLSSHClient 按连接配置建立 SSH 客户端（密码 / 私钥至少一个）。
func dialMySQLSSHClient(ctx context.Context, c MySQLConn) (*ssh.Client, error) {
	host := strings.TrimSpace(c.SSHHost)
	if host == "" {
		return nil, errors.New("未填写 SSH 主机")
	}
	user := strings.TrimSpace(c.SSHUser)
	if user == "" {
		return nil, errors.New("SSH 隧道需要填写 SSH 用户名")
	}
	var auths []ssh.AuthMethod
	keyPath := expandHome(strings.TrimSpace(c.SSHKeyPath))
	if keyPath != "" {
		raw, err := os.ReadFile(keyPath)
		if err != nil {
			return nil, fmt.Errorf("读取 SSH 私钥失败（%s）: %w", keyPath, err)
		}
		signer, err := ssh.ParsePrivateKey(raw)
		if err != nil {
			return nil, fmt.Errorf("解析 SSH 私钥失败（暂不支持带口令的私钥）: %w", err)
		}
		auths = append(auths, ssh.PublicKeys(signer))
	}
	if c.SSHPassword != "" {
		auths = append(auths, ssh.Password(c.SSHPassword))
	}
	if len(auths) == 0 {
		return nil, errors.New("SSH 隧道需要填写密码或私钥文件路径")
	}
	cfg := &ssh.ClientConfig{
		User:            user,
		Auth:            auths,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         8 * time.Second,
	}
	addr := net.JoinHostPort(host, strconv.Itoa(defaultInt(c.SSHPort, 22)))
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	tcpConn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("无法连接 SSH 服务器 %s: %w", addr, err)
	}
	sshConn, chans, reqs, err := ssh.NewClientConn(tcpConn, addr, cfg)
	if err != nil {
		_ = tcpConn.Close()
		return nil, fmt.Errorf("SSH 认证失败（%s）: %w", addr, err)
	}
	return ssh.NewClient(sshConn, chans, reqs), nil
}

// registerMySQLSSHDialer 为一条连接注册自定义 DialContext（net 名 "kite-ssh:<id>"），
// 让 go-sql-driver 通过 SSH 隧道访问 MySQL 地址。
func registerMySQLSSHDialer(c MySQLConn) string {
	name := "kite-ssh:" + strings.TrimSpace(c.ID)
	if strings.TrimSpace(c.ID) == "" {
		name = fmt.Sprintf("kite-ssh:adhoc-%d", atomic.AddUint64(&sshDialSeq, 1))
	}
	conn := c
	mysql.RegisterDialContext(name, func(ctx context.Context, addr string) (net.Conn, error) {
		client, err := dialMySQLSSHClient(ctx, conn)
		if err != nil {
			return nil, err
		}
		nc, err := client.DialContext(ctx, "tcp", addr)
		if err != nil {
			_ = client.Close()
			return nil, fmt.Errorf("SSH 隧道连接 MySQL %s 失败: %w", addr, err)
		}
		return &mysqlSSHConn{Conn: nc, client: client}, nil
	})
	return name
}
