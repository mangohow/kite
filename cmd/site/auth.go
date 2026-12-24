package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

const sessionCookieName = "kite_sid"
const sessionTTL = 7 * 24 * time.Hour

var (
	usernamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{2,31}$`)
	emailPattern    = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)
)

// User 是站点账号（不包含密码哈希）。
type User struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
	Disabled    bool   `json:"disabled"`
	CreatedAt   int64  `json:"createdAt"`
}

func (u *User) IsAdmin() bool { return u != nil && u.Role == "admin" }

func (u *User) Name() string {
	if u == nil {
		return ""
	}
	if strings.TrimSpace(u.DisplayName) != "" {
		return u.DisplayName
	}
	return u.Username
}

type ctxKey int

const userCtxKey ctxKey = 1

func currentUser(r *http.Request) *User {
	u, _ := r.Context().Value(userCtxKey).(*User)
	return u
}

// withAuth 解析会话 cookie 并把当前用户放进请求上下文（不强制登录）。
func (s *Server) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u := s.userFromRequest(r); u != nil {
			r = r.WithContext(context.WithValue(r.Context(), userCtxKey, u))
		}
		next.ServeHTTP(w, r)
	})
}

func hashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

func randomToken(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

const userCols = `u.id, u.username, u.email, u.password_hash, u.display_name, u.role, u.disabled, u.created_at`

type userRow struct {
	User
	PasswordHash string
}

func scanUser(sc interface{ Scan(...any) error }) (*userRow, error) {
	var u userRow
	var disabled int
	if err := sc.Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.DisplayName, &u.Role, &disabled, &u.CreatedAt); err != nil {
		return nil, err
	}
	u.Disabled = disabled != 0
	return &u, nil
}

func (s *Server) findUserByLogin(login string) (*userRow, error) {
	login = strings.TrimSpace(login)
	row := s.db.QueryRow(`SELECT `+userCols+` FROM users u WHERE u.username = ? OR u.email = ?`, login, login)
	u, err := scanUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return u, err
}

// userFromRequest 读取 cookie 中的会话令牌并校验会话与账号状态。
func (s *Server) userFromRequest(r *http.Request) *User {
	c, err := r.Cookie(sessionCookieName)
	if err != nil || strings.TrimSpace(c.Value) == "" {
		return nil
	}
	th := hashToken(c.Value)
	now := s.now().Unix()
	row := s.db.QueryRow(
		`SELECT `+userCols+`, s.expires_at FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.token_hash = ?`, th)
	var u userRow
	var disabled int
	var expires int64
	if err := row.Scan(&u.ID, &u.Username, &u.Email, &u.PasswordHash, &u.DisplayName, &u.Role, &disabled, &u.CreatedAt, &expires); err != nil {
		return nil
	}
	if expires <= now {
		_, _ = s.db.Exec(`DELETE FROM sessions WHERE token_hash = ?`, th)
		return nil
	}
	if disabled != 0 {
		return nil
	}
	u.Disabled = false
	return &u.User
}

func (s *Server) createSession(w http.ResponseWriter, r *http.Request, userID int64) error {
	tok := randomToken(32)
	now := s.now()
	expires := now.Add(sessionTTL)
	_, err := s.db.Exec(
		`INSERT INTO sessions(token_hash, user_id, created_at, expires_at, user_agent) VALUES(?,?,?,?,?)`,
		hashToken(tok), userID, now.Unix(), expires.Unix(), truncateRunes(r.UserAgent(), 200))
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    tok,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.cookieSecure(r),
		Expires:  expires,
		MaxAge:   int(sessionTTL.Seconds()),
	})
	// 顺手清理已过期会话
	_, _ = s.db.Exec(`DELETE FROM sessions WHERE expires_at <= ?`, now.Unix())
	return nil
}

func (s *Server) cookieSecure(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(s.cfg.PublicURL)), "https://")
}

func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookieName, Value: "", Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: -1, Expires: time.Unix(0, 0),
	})
}

func (s *Server) requireUser(w http.ResponseWriter, r *http.Request) (*User, bool) {
	u := currentUser(r)
	if u == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "请先登录账号", "code": "unauthorized"})
		return nil, false
	}
	return u, true
}

func (s *Server) requireAdmin(w http.ResponseWriter, r *http.Request) (*User, bool) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return nil, false
	}
	if !u.IsAdmin() {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "需要管理员权限", "code": "forbidden"})
		return nil, false
	}
	return u, true
}

func (s *Server) hashPassword(pw string) (string, error) {
	cost := s.bcryptCost
	if cost == 0 {
		cost = bcrypt.DefaultCost
	}
	b, err := bcrypt.GenerateFromPassword([]byte(pw), cost)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func validatePassword(pw string) error {
	if utf8.RuneCountInString(pw) < 8 {
		return errors.New("密码至少需要 8 个字符")
	}
	if len(pw) > 72 {
		return errors.New("密码不能超过 72 个字节")
	}
	return nil
}

// POST /api/auth/register {username,email,password,displayName?}
func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username    string `json:"username"`
		Email       string `json:"email"`
		Password    string `json:"password"`
		DisplayName string `json:"displayName"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	in.Username = strings.TrimSpace(in.Username)
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	in.DisplayName = strings.TrimSpace(in.DisplayName)
	if !usernamePattern.MatchString(in.Username) {
		writeErr(w, http.StatusBadRequest, errors.New("用户名需为 3–32 位字母、数字、下划线、点或连字符，且以字母或数字开头"))
		return
	}
	if !emailPattern.MatchString(in.Email) || len(in.Email) > 200 {
		writeErr(w, http.StatusBadRequest, errors.New("请输入有效的邮箱地址"))
		return
	}
	if err := validatePassword(in.Password); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if in.DisplayName == "" {
		in.DisplayName = in.Username
	}
	if utf8.RuneCountInString(in.DisplayName) > 50 {
		writeErr(w, http.StatusBadRequest, errors.New("显示名称不能超过 50 个字符"))
		return
	}
	if existing, err := s.findUserByLogin(in.Username); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	} else if existing != nil {
		writeErr(w, http.StatusConflict, errors.New("用户名已被占用"))
		return
	}
	if existing, err := s.findUserByLogin(in.Email); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	} else if existing != nil {
		writeErr(w, http.StatusConflict, errors.New("邮箱已被注册"))
		return
	}
	hash, err := s.hashPassword(in.Password)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, errors.New("密码加密失败"))
		return
	}
	now := s.now().Unix()
	res, err := s.db.Exec(
		`INSERT INTO users(username, email, password_hash, display_name, role, disabled, created_at, updated_at) VALUES(?,?,?,?,?,0,?,?)`,
		in.Username, in.Email, hash, in.DisplayName, "user", now, now)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			writeErr(w, http.StatusConflict, errors.New("用户名或邮箱已被注册"))
			return
		}
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	id, _ := res.LastInsertId()
	u := &User{ID: id, Username: in.Username, Email: in.Email, DisplayName: in.DisplayName, Role: "user", CreatedAt: now}
	if err := s.createSession(w, r, id); err != nil {
		writeErr(w, http.StatusInternalServerError, errors.New("创建会话失败"))
		return
	}
	s.audit(id, in.Username, "auth.register", in.Username, "注册账号")
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "user": u})
}

// POST /api/auth/login {login,password}（login 可为用户名或邮箱）
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Login    string `json:"login"`
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	login := strings.TrimSpace(in.Login)
	if login == "" {
		login = strings.TrimSpace(in.Username)
	}
	if login == "" {
		login = strings.TrimSpace(in.Email)
	}
	if login == "" || in.Password == "" {
		writeErr(w, http.StatusBadRequest, errors.New("请输入账号和密码"))
		return
	}
	u, err := s.findUserByLogin(login)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if u == nil || bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(in.Password)) != nil {
		writeErr(w, http.StatusUnauthorized, errors.New("账号或密码不正确"))
		return
	}
	if u.Disabled {
		writeErr(w, http.StatusForbidden, errors.New("账号已被停用，请联系管理员"))
		return
	}
	if err := s.createSession(w, r, u.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, errors.New("创建会话失败"))
		return
	}
	s.audit(u.ID, u.Username, "auth.login", u.Username, "登录")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": &u.User})
}

// POST /api/auth/logout
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		_, _ = s.db.Exec(`DELETE FROM sessions WHERE token_hash = ?`, hashToken(c.Value))
	}
	clearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// GET /api/auth/me
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	if u == nil {
		writeJSON(w, http.StatusOK, map[string]any{"user": nil, "authenticated": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "authenticated": true})
}

// PATCH /api/auth/me {displayName?, email?}
func (s *Server) handleUpdateMe(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var in struct {
		DisplayName *string `json:"displayName"`
		Email       *string `json:"email"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	displayName, email := u.DisplayName, u.Email
	if in.DisplayName != nil {
		displayName = strings.TrimSpace(*in.DisplayName)
		if displayName == "" {
			displayName = u.Username
		}
		if utf8.RuneCountInString(displayName) > 50 {
			writeErr(w, http.StatusBadRequest, errors.New("显示名称不能超过 50 个字符"))
			return
		}
	}
	if in.Email != nil {
		email = strings.ToLower(strings.TrimSpace(*in.Email))
		if !emailPattern.MatchString(email) || len(email) > 200 {
			writeErr(w, http.StatusBadRequest, errors.New("请输入有效的邮箱地址"))
			return
		}
		if !strings.EqualFold(email, u.Email) {
			if other, err := s.findUserByLogin(email); err != nil {
				writeErr(w, http.StatusInternalServerError, err)
				return
			} else if other != nil && other.ID != u.ID {
				writeErr(w, http.StatusConflict, errors.New("邮箱已被其他账号使用"))
				return
			}
		}
	}
	if _, err := s.db.Exec(`UPDATE users SET display_name = ?, email = ?, updated_at = ? WHERE id = ?`, displayName, email, s.now().Unix(), u.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	u.DisplayName = displayName
	u.Email = email
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "user": u})
}

// POST /api/auth/password {currentPassword,newPassword}
func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var in struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := validatePassword(in.NewPassword); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	row, err := s.findUserByLogin(u.Username)
	if err != nil || row == nil {
		writeErr(w, http.StatusInternalServerError, errors.New("读取账号失败"))
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(row.PasswordHash), []byte(in.CurrentPassword)) != nil {
		writeErr(w, http.StatusBadRequest, errors.New("当前密码不正确"))
		return
	}
	hash, err := s.hashPassword(in.NewPassword)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, errors.New("密码加密失败"))
		return
	}
	if _, err := s.db.Exec(`UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`, hash, s.now().Unix(), u.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// 吊销该账号的其它会话（保留当前会话）
	curHash := ""
	if c, err := r.Cookie(sessionCookieName); err == nil {
		curHash = hashToken(c.Value)
	}
	_, _ = s.db.Exec(`DELETE FROM sessions WHERE user_id = ? AND token_hash <> ?`, u.ID, curHash)
	s.audit(u.ID, u.Username, "auth.password", u.Username, "修改密码")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
