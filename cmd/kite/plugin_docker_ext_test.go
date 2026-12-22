package main

import (
	"archive/tar"
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"
)

func TestParseDockerRestartPolicy(t *testing.T) {
	cases := []struct {
		in       string
		wantName string
		wantMax  int
		wantErr  bool
	}{
		{"", "no", 0, false},
		{"no", "no", 0, false},
		{"always", "always", 0, false},
		{"unless-stopped", "unless-stopped", 0, false},
		{"on-failure", "on-failure", 0, false},
		{"on-failure:5", "on-failure", 5, false},
		{"ON-FAILURE:2", "on-failure", 2, false},
		{"always:3", "always", 0, false},
		{"on-failure:abc", "", 0, true},
		{"on-failure:-1", "", 0, true},
		{"bogus", "", 0, true},
	}
	for _, c := range cases {
		name, max, err := parseDockerRestartPolicy(c.in)
		if (err != nil) != c.wantErr {
			t.Errorf("parseDockerRestartPolicy(%q) err=%v wantErr=%v", c.in, err, c.wantErr)
			continue
		}
		if err == nil && (name != c.wantName || max != c.wantMax) {
			t.Errorf("parseDockerRestartPolicy(%q) = (%q,%d), want (%q,%d)", c.in, name, max, c.wantName, c.wantMax)
		}
	}
}

func TestNormalizeSSHFingerprint(t *testing.T) {
	if got := normalizeSSHFingerprint("  SHA256:abcDEF= "); got != "abcDEF=" {
		t.Fatalf("got %q", got)
	}
	if got := normalizeSSHFingerprint("abcDEF="); got != "abcDEF=" {
		t.Fatalf("got %q", got)
	}
}

func testSelfSignedPEM(t *testing.T) (certPEM, keyPEM string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "kite-test"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	keyPEM = string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	return
}

func TestDockerTLSConfig(t *testing.T) {
	// 未配置 CA：保持历史行为跳过校验
	cfg, err := dockerTLSConfig(DockerConn{Host: "example.com", TLS: true})
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.InsecureSkipVerify || cfg.RootCAs != nil {
		t.Fatalf("default tls config unexpected: %+v", cfg)
	}
	// 非法 CA 应报错
	if _, err := dockerTLSConfig(DockerConn{Host: "example.com", TLS: true, TLSCACert: "not a pem"}); err == nil {
		t.Fatal("expected invalid CA error")
	}
	certPEM, keyPEM := testSelfSignedPEM(t)
	cfg, err = dockerTLSConfig(DockerConn{Host: "example.com", TLS: true, TLSCACert: certPEM})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.InsecureSkipVerify {
		t.Fatal("with CA cert, server verify should be enabled by default")
	}
	if cfg.RootCAs == nil {
		t.Fatal("RootCAs not set")
	}
	// mTLS：证书 + 私钥同时提供
	cfg, err = dockerTLSConfig(DockerConn{Host: "example.com", TLS: true, TLSCACert: certPEM, TLSClientCert: certPEM, TLSClientKey: keyPEM})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Certificates) != 1 {
		t.Fatalf("want 1 client cert, got %d", len(cfg.Certificates))
	}
	// 只给证书不给私钥应报错
	if _, err := dockerTLSConfig(DockerConn{Host: "example.com", TLS: true, TLSClientCert: certPEM}); err == nil {
		t.Fatal("expected mTLS pair error")
	}
	// TLSSkipVerify 显式跳过
	cfg, err = dockerTLSConfig(DockerConn{Host: "example.com", TLS: true, TLSCACert: certPEM, TLSSkipVerify: true})
	if err != nil || !cfg.InsecureSkipVerify {
		t.Fatalf("skip verify config error=%v cfg=%+v", err, cfg)
	}
}

func TestDockerConnSecretsEncryptedAndSanitized(t *testing.T) {
	t.Setenv("KITE_DATA_DIR", t.TempDir())
	initConfig()
	pass, keyPass, clientKey := "ssh-pass-123", "key-pass-456", "client-key-789"
	cfg, err := updateConfig(func(c *AppConfig) {
		c.DockerConns = []DockerConn{{
			ID: "d1", Name: "test", Mode: "ssh", Host: "1.2.3.4", Port: 22, User: "root",
			Password: pass, KeyPassphrase: keyPass, TLSClientKey: clientKey,
			TLSClientCert: "CERT-PUBLIC", TLSCACert: "CA-PUBLIC", HostFingerprint: "SHA256:abc",
		}}
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{pass, keyPass, clientKey} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("secret %q written to disk in plaintext", secret)
		}
	}
	loaded := loadConfig().DockerConns
	if len(loaded) != 1 || loaded[0].Password != pass || loaded[0].KeyPassphrase != keyPass || loaded[0].TLSClientKey != clientKey {
		t.Fatalf("secrets did not round-trip: %+v", loaded)
	}
	// updateConfig 返回值也应仍为明文（供内存使用）
	if cfg.DockerConns[0].Password != pass {
		t.Fatalf("updateConfig returned encrypted password")
	}
	s := sanitizeDockerConn(loaded[0])
	if s.Password != "" || s.KeyPassphrase != "" || s.TLSClientKey != "" {
		t.Fatalf("sanitize leaked secrets: %+v", s)
	}
	if !s.HasPassword || !s.HasKeyPassphrase || !s.HasTLSClientKey {
		t.Fatalf("sanitize missing has* flags: %+v", s)
	}
	if s.TLSClientCert != "CERT-PUBLIC" || s.TLSCACert != "CA-PUBLIC" || s.HostFingerprint != "SHA256:abc" {
		t.Fatalf("sanitize dropped non-secret fields: %+v", s)
	}
}

func TestBuildDockerContextTar(t *testing.T) {
	payload := []byte("hello kite")
	files := []dockerUploadFile{
		{Name: "hello.txt", DataBase64: base64.StdEncoding.EncodeToString(payload)},
		{Name: "./sub/dir/a.txt", DataBase64: base64.StdEncoding.EncodeToString([]byte("a"))},
	}
	tb, err := buildDockerContextTar("FROM scratch\nCOPY hello.txt /hello.txt\n", files)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(bytes.NewReader(tb))
	got := map[string]string{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(tr)
		got[hdr.Name] = string(b)
	}
	if got["Dockerfile"] != "FROM scratch\nCOPY hello.txt /hello.txt\n" {
		t.Fatalf("Dockerfile content mismatch: %q", got["Dockerfile"])
	}
	if got["hello.txt"] != "hello kite" || got["sub/dir/a.txt"] != "a" {
		t.Fatalf("files mismatch: %v", got)
	}
	bad := []dockerUploadFile{
		{Name: "../evil", DataBase64: base64.StdEncoding.EncodeToString([]byte("x"))},
		{Name: "/abs/path", DataBase64: base64.StdEncoding.EncodeToString([]byte("x"))},
		{Name: "a/../../b", DataBase64: base64.StdEncoding.EncodeToString([]byte("x"))},
		{Name: "Dockerfile", DataBase64: base64.StdEncoding.EncodeToString([]byte("x"))},
		{Name: "ok.txt", DataBase64: "!!!not-base64!!!"},
	}
	for _, f := range bad {
		if _, err := buildDockerContextTar("FROM scratch", []dockerUploadFile{f}); err == nil {
			t.Errorf("expected error for %q", f.Name)
		}
	}
}

func TestRegistryAuthHeader(t *testing.T) {
	h, err := registryAuthHeader("alice", "s3cret", "registry.example.com")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.URLEncoding.DecodeString(h)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]string
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m["username"] != "alice" || m["password"] != "s3cret" || m["serveraddress"] != "registry.example.com" {
		t.Fatalf("unexpected auth payload: %v", m)
	}
	h, _ = registryAuthHeader("", "", "")
	raw, _ = base64.URLEncoding.DecodeString(h)
	m = nil
	_ = json.Unmarshal(raw, &m)
	if m["serveraddress"] != "https://index.docker.io/v1/" {
		t.Fatalf("unexpected anonymous payload: %v", m)
	}
	if got := registryServerForRepo("registry:5000/team/app"); got != "registry:5000" {
		t.Fatalf("registryServerForRepo = %q", got)
	}
	if got := registryServerForRepo("library/nginx"); got != "https://index.docker.io/v1/" {
		t.Fatalf("registryServerForRepo = %q", got)
	}
	if got := registryServerForRepo("ghcr.io/org/app"); got != "ghcr.io" {
		t.Fatalf("registryServerForRepo = %q", got)
	}
}

func TestStreamDockerLogLinesMultiplexed(t *testing.T) {
	frame := func(stream byte, s string) []byte {
		b := make([]byte, 8+len(s))
		b[0] = stream
		b[4] = byte(len(s) >> 24)
		b[5] = byte(len(s) >> 16)
		b[6] = byte(len(s) >> 8)
		b[7] = byte(len(s))
		copy(b[8:], s)
		return b
	}
	var data []byte
	data = append(data, frame(1, "line one\nline ")...)
	data = append(data, frame(2, "two\n")...)
	data = append(data, frame(1, "partial-no-newline")...)
	// 把数据按 3 字节切成极小的块，模拟网络任意分片
	chunks := [][]byte{}
	for i := 0; i < len(data); i += 3 {
		end := i + 3
		if end > len(data) {
			end = len(data)
		}
		chunks = append(chunks, data[i:end])
	}
	var lines []string
	streamDockerLogLines(&chunkReader{chunks: chunks}, false, func(s string) bool {
		lines = append(lines, s)
		return true
	})
	want := []string{"line one", "line two", "partial-no-newline"}
	if strings.Join(lines, "|") != strings.Join(want, "|") {
		t.Fatalf("lines = %q, want %q", lines, want)
	}
}

func TestStreamDockerLogLinesTTY(t *testing.T) {
	var lines []string
	streamDockerLogLines(strings.NewReader("a\r\nb\nc"), true, func(s string) bool {
		lines = append(lines, s)
		return true
	})
	want := []string{"a", "b", "c"}
	if strings.Join(lines, "|") != strings.Join(want, "|") {
		t.Fatalf("lines = %q, want %q", lines, want)
	}
	// 回调返回 false 应立即停止
	n := 0
	streamDockerLogLines(strings.NewReader("1\n2\n3\n"), true, func(s string) bool {
		n++
		return false
	})
	if n != 1 {
		t.Fatalf("callback not stopped: n=%d", n)
	}
}

type chunkReader struct {
	chunks [][]byte
	idx    int
}

func (c *chunkReader) Read(p []byte) (int, error) {
	if c.idx >= len(c.chunks) {
		return 0, io.EOF
	}
	n := copy(p, c.chunks[c.idx])
	if n < len(c.chunks[c.idx]) {
		c.chunks[c.idx] = c.chunks[c.idx][n:]
	} else {
		c.idx++
	}
	return n, nil
}

func TestDockerCleanContainerPath(t *testing.T) {
	ok := map[string]string{
		"":                "/",
		"/":               "/",
		"/etc/":           "/etc",
		"/tmp/../etc/./x": "/etc/x",
		"//a//b":          "/a/b",
	}
	for in, want := range ok {
		got, err := dockerCleanContainerPath(in, true)
		if err != nil || got != want {
			t.Errorf("clean(%q) = (%q,%v), want %q", in, got, err, want)
		}
	}
	if _, err := dockerCleanContainerPath("etc/passwd", true); err == nil {
		t.Error("relative path should be rejected")
	}
	if _, err := dockerCleanContainerPath("/", false); err == nil {
		t.Error("root path should be rejected when allowRoot=false")
	}
	if _, err := dockerCleanContainerPath("/a\x00b", true); err == nil {
		t.Error("NUL should be rejected")
	}
	if _, err := dockerCleanContainerPath("/a\nb", true); err == nil {
		t.Error("newline should be rejected")
	}
}

func TestShellSingleQuote(t *testing.T) {
	if got := shellSingleQuote("a'b c"); got != `'a'\''b c'` {
		t.Fatalf("got %q", got)
	}
	if got := shellSingleQuote("/tmp/x"); got != "'/tmp/x'" {
		t.Fatalf("got %q", got)
	}
}
