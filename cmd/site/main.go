// Kite 官网后端（cmd/site）：为静态官网 site/ 提供账号、安装包上传下载、插件提交审核与官方插件市场。
//
// 角色与流程：
//   - 普通用户：注册 / 登录、维护资料、上传插件 zip（进入 pending 待审核）、查看自己插件的版本状态 / 拒绝原因、
//     删除未通过审核的提交；
//   - 管理员：审核插件版本（通过 / 拒绝 / 撤回 / 恢复）、上传安装包并设为当前下载版本、管理用户（角色 / 停用 / 重置密码）；
//   - 公开市场：已通过审核的插件版本以语义化版本取最新，提供 /api/market/registry.json（Ed25519 签名）与公钥，
//     可直接作为 Kite 客户端「插件市场」的 registry.json 地址。
//
// 数据默认保存在 ./site-data（SQLite + 安装包 / 插件 zip / 图标 / 市场签名私钥），可用 KITE_SITE_DATA 指定。
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/bcrypt"
)

type Config struct {
	Addr          string
	DataDir       string
	SiteDir       string
	PublicURL     string // 对外可访问的站点根地址（用于 registry 绝对下载地址），留空按请求 Host 推断
	AdminUser     string
	AdminPassword string
	// MySQLDSN 是官网数据存储的 MySQL 连接串（user:pass@tcp(host:3306)/kite_site?...）。
	MySQLDSN string
}

type Server struct {
	cfg        Config
	db         *sql.DB
	dataDir    string
	siteDir    string
	priv       ed25519.PrivateKey
	pub        ed25519.PublicKey
	bcryptCost int
	now        func() time.Time
	fileServer http.Handler
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func defaultConfig() Config {
	return Config{
		Addr:          envOr("KITE_SITE_ADDR", "127.0.0.1:8080"),
		DataDir:       envOr("KITE_SITE_DATA", "site-data"),
		SiteDir:       envOr("KITE_SITE_DIR", "site"),
		PublicURL:     strings.TrimSpace(os.Getenv("KITE_SITE_PUBLIC_URL")),
		AdminUser:     strings.TrimSpace(os.Getenv("KITE_SITE_ADMIN_USER")),
		AdminPassword: os.Getenv("KITE_SITE_ADMIN_PASSWORD"),
		MySQLDSN:      strings.TrimSpace(os.Getenv("KITE_SITE_MYSQL_DSN")),
	}
}

func main() {
	def := defaultConfig()
	addr := flag.String("addr", def.Addr, "监听地址（默认 127.0.0.1:8080，也可用 KITE_SITE_ADDR）")
	dataDir := flag.String("data", def.DataDir, "文件数据目录（安装包 / 插件包 / 图标 / 签名私钥）")
	siteDir := flag.String("site", def.SiteDir, "静态官网目录（site/）")
	publicURL := flag.String("public-url", def.PublicURL, "对外站点根地址（如 https://kite.example.com），用于市场 registry 绝对下载地址")
	adminUser := flag.String("admin-user", def.AdminUser, "启动时创建 / 提权的管理员用户名（也可用 KITE_SITE_ADMIN_USER）")
	adminPass := flag.String("admin-password", def.AdminPassword, "管理员初始密码（也可用 KITE_SITE_ADMIN_PASSWORD；已存在时不覆盖）")
	mysqlDSN := flag.String("mysql-dsn", def.MySQLDSN, "MySQL 连接串（user:pass@tcp(host:3306)/kite_site?charset=utf8mb4，也可用 KITE_SITE_MYSQL_DSN）")
	flag.Parse()

	srv, err := NewServer(Config{Addr: *addr, DataDir: *dataDir, SiteDir: *siteDir, PublicURL: *publicURL, AdminUser: *adminUser, AdminPassword: *adminPass, MySQLDSN: *mysqlDSN})
	if err != nil {
		log.Fatalf("kite-site: init failed: %v", err)
	}
	defer srv.Close()

	httpSrv := &http.Server{
		Addr:              srv.cfg.Addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("kite-site: listening on http://%s (site=%s data=%s storage=mysql)", srv.cfg.Addr, srv.cfg.SiteDir, srv.dataDir)
	log.Printf("kite-site: market registry URL path /api/market/registry.json")
	log.Printf("kite-site: market public key (Ed25519, base64) %s", base64.StdEncoding.EncodeToString(srv.pub))

	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("kite-site: server error: %v", err)
		}
	}()
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	<-ch
	_ = httpSrv.Close()
}

func NewServer(cfg Config) (*Server, error) {
	if cfg.Addr == "" {
		cfg.Addr = "127.0.0.1:8080"
	}
	if cfg.DataDir == "" {
		cfg.DataDir = "site-data"
	}
	if cfg.SiteDir == "" {
		cfg.SiteDir = "site"
	}
	db, err := openSiteDB(cfg.MySQLDSN)
	if err != nil {
		return nil, err
	}
	for _, sub := range []string{"installers", "plugins", "icons", "tmp", "updates"} {
		if err := os.MkdirAll(filepath.Join(cfg.DataDir, sub), 0o755); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	// 启动时清理上次异常退出遗留的上传临时文件
	if entries, err := os.ReadDir(filepath.Join(cfg.DataDir, "tmp")); err == nil {
		for _, e := range entries {
			_ = os.RemoveAll(filepath.Join(cfg.DataDir, "tmp", e.Name()))
		}
	}
	s := &Server{
		cfg: cfg, db: db, dataDir: cfg.DataDir, siteDir: cfg.SiteDir,
		bcryptCost: bcrypt.DefaultCost, now: time.Now,
	}
	if err := s.loadOrCreateSigningKey(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.bootstrapAdmin(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if st, err := os.Stat(cfg.SiteDir); err == nil && st.IsDir() {
		s.fileServer = http.FileServer(http.Dir(cfg.SiteDir))
	}
	return s, nil
}

func (s *Server) Close() { _ = s.db.Close() }

func (s *Server) loadOrCreateSigningKey() error {
	keyPath := filepath.Join(s.dataDir, "market-signing.key")
	if raw, err := os.ReadFile(keyPath); err == nil {
		b, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if derr != nil || len(b) != ed25519.PrivateKeySize {
			return fmt.Errorf("插件市场签名私钥无效：%s", keyPath)
		}
		s.priv = ed25519.PrivateKey(b)
		s.pub = s.priv.Public().(ed25519.PublicKey)
		return nil
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	if err := os.WriteFile(keyPath, []byte(base64.StdEncoding.EncodeToString(priv)+"\n"), 0o600); err != nil {
		return err
	}
	s.priv = priv
	s.pub = pub
	log.Printf("kite-site: generated new market signing key at %s（请备份，用于市场签名）", keyPath)
	return nil
}

func (s *Server) bootstrapAdmin() error {
	user := strings.TrimSpace(s.cfg.AdminUser)
	pass := s.cfg.AdminPassword
	if user == "" || pass == "" {
		return nil
	}
	existing, err := s.findUserByLogin(user)
	if err != nil {
		return err
	}
	now := s.now().Unix()
	if existing != nil {
		if existing.Role != "admin" {
			if _, err := s.db.Exec(`UPDATE users SET role = 'admin', disabled = 0, updated_at = ? WHERE id = ?`, now, existing.ID); err != nil {
				return err
			}
			log.Printf("kite-site: bootstrap user %q promoted to admin", existing.Username)
		}
		return nil
	}
	if err := validatePassword(pass); err != nil {
		return fmt.Errorf("管理员初始密码不符合要求：%v", err)
	}
	hash, err := s.hashPassword(pass)
	if err != nil {
		return err
	}
	email := user
	if !strings.Contains(email, "@") {
		email = user + "@local.invalid"
	}
	if _, err := s.db.Exec(`INSERT INTO users(username, email, password_hash, display_name, role, disabled, created_at, updated_at) VALUES(?,?,?,?, 'admin', 0, ?, ?)`,
		user, email, hash, user, now, now); err != nil {
		return fmt.Errorf("创建初始管理员失败：%w", err)
	}
	log.Printf("kite-site: bootstrap admin %q created", user)
	return nil
}

// ---------- HTTP 基础设施 ----------

const pageCSP = "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; font-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	msg := "请求失败"
	if err != nil {
		msg = err.Error()
	}
	writeJSON(w, status, map[string]any{"error": msg})
}

func decodeJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return errors.New("缺少请求内容")
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("请求内容为空")
		}
		return errors.New("请求内容不是有效的 JSON")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("请求内容包含多余的 JSON 数据")
	}
	return nil
}

func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func (s *Server) baseURL(r *http.Request) string {
	if strings.TrimSpace(s.cfg.PublicURL) != "" {
		return strings.TrimRight(strings.TrimSpace(s.cfg.PublicURL), "/")
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	host := r.Host
	if host == "" {
		host = s.cfg.Addr
	}
	return scheme + "://" + host
}

// Handler 返回完整 HTTP 入口：/api/* 走 JSON API，其余由 site/ 静态官网提供。
func (s *Server) Handler() http.Handler {
	api := s.apiMux()
	root := http.NewServeMux()
	root.Handle("/api/", api)
	root.HandleFunc("/", s.handleStatic)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("kite-site: panic in %s %s: %v", r.Method, r.URL.Path, rec)
				writeErr(w, http.StatusInternalServerError, errors.New("服务内部错误"))
			}
		}()
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			// 自定义请求头要求：配合 SameSite=Lax Cookie，阻止跨站表单 / 脚本伪造写操作
			if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
				if r.Header.Get("X-Kite-Site") != "1" {
					writeErr(w, http.StatusForbidden, errors.New("缺少 X-Kite-Site 请求头"))
					return
				}
			}
		} else {
			w.Header().Set("Content-Security-Policy", pageCSP)
		}
		root.ServeHTTP(w, r)
	})
}

func (s *Server) apiMux() http.Handler {
	mux := http.NewServeMux()
	h := func(pattern string, fn http.HandlerFunc) { mux.HandleFunc(pattern, fn) }

	h("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "service": "kite-site", "version": "1.0.0", "storage": "mysql"})
	})

	// 账号
	h("POST /api/auth/register", s.handleRegister)
	h("POST /api/auth/login", s.handleLogin)
	h("POST /api/auth/logout", s.handleLogout)
	h("GET /api/auth/me", s.handleMe)
	h("PATCH /api/auth/me", s.handleUpdateMe)
	h("POST /api/auth/password", s.handleChangePassword)

	// 安装包（公开）
	h("GET /api/installers", s.handleInstallersList)
	h("GET /api/installers/latest/download", s.handleInstallerLatestDownload)
	h("GET /api/installers/{id}/download", s.handleInstallerDownload)

	// 插件市场（公开）
	h("GET /api/market/plugins", s.handleMarketPlugins)
	h("GET /api/market/plugins/{id}", s.handleMarketPlugin)
	h("GET /api/market/plugins/{id}/icon", s.handleMarketPluginIcon)
	h("GET /api/market/plugins/{id}/download", s.handleMarketPluginDownload)
	h("GET /api/market/plugins/{id}/versions/{version}/download", s.handleMarketPluginVersionDownload)
	h("GET /api/market/registry.json", s.handleMarketRegistry)
	h("GET /api/market/public-key", s.handleMarketPublicKey)

	// 用户插件
	h("POST /api/plugins/upload", s.handlePluginUpload)
	h("GET /api/me/plugins", s.handleMyPlugins)
	h("GET /api/me/plugins/{id}/versions/{version}/download", s.handleMyPluginDownload)
	h("DELETE /api/me/plugins/{id}/versions/{version}", s.handleMyPluginDeleteVersion)

	// 管理员：插件审核
	h("GET /api/admin/stats", s.handleAdminStats)
	h("GET /api/admin/plugins", s.handleAdminPlugins)
	h("GET /api/admin/versions/{id}/download", s.handleAdminVersionDownload)
	h("POST /api/admin/versions/{id}/approve", s.handleAdminVersionApprove)
	h("POST /api/admin/versions/{id}/reject", s.handleAdminVersionReject)
	h("POST /api/admin/versions/{id}/yank", s.handleAdminVersionYank)
	h("POST /api/admin/versions/{id}/restore", s.handleAdminVersionRestore)

	// 管理员：安装包
	h("POST /api/admin/installers", s.handleAdminInstallerUpload)
	h("POST /api/admin/installers/{id}/current", s.handleAdminInstallerSetCurrent)
	h("DELETE /api/admin/installers/{id}", s.handleAdminInstallerDelete)

	// 自动更新文件（MyGo updater 签名包托管）
	h("GET /api/updates/{name}", s.handleUpdateFile)
	h("GET /api/admin/updates", s.handleAdminUpdatesList)
	h("POST /api/admin/updates", s.handleAdminUpdateUpload)

	// 管理员：用户 / 审计
	h("GET /api/admin/users", s.handleAdminUsers)
	h("PATCH /api/admin/users/{id}", s.handleAdminUpdateUser)
	h("POST /api/admin/users/{id}/reset-password", s.handleAdminResetPassword)
	h("GET /api/admin/audit", s.handleAdminAudit)

	// API 404 保持 JSON
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, errors.New("接口不存在"))
	})
	return s.withAuth(mux)
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.fileServer == nil {
		http.Error(w, "官网静态目录不存在（请用 -site 指定 site/ 目录）", http.StatusServiceUnavailable)
		return
	}
	ext := strings.ToLower(path.Ext(r.URL.Path))
	switch ext {
	case ".html", ".htm", ".js", ".css", ".json":
		w.Header().Set("Cache-Control", "no-cache")
	case ".png", ".jpg", ".jpeg", ".webp", ".svg", ".ico":
		w.Header().Set("Cache-Control", "public, max-age=300")
	default:
		w.Header().Set("Cache-Control", "no-cache")
	}
	s.fileServer.ServeHTTP(w, r)
}
