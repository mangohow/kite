package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

// ---------- 敏感凭据（OS 级 secrets 优先，回退加密文件） ----------
//
// design.md §2.5：业务级授权 token 由宿主放进 OS 级密钥存储（mygo.Secrets）。
// 在无 GUI（--serve / 单元测试）或平台没有凭据存储时回退到宿主数据目录下的
// secrets.json（每个值用现有 DPAPI / AES-256-GCM 加密，0600）。

var errSecretNotFound = errors.New("secret not found")

// hostSecretsOS 允许测试关闭对系统凭据库的访问（只用加密回退文件，避免污染本机凭据）。
var hostSecretsOS = true

var secretFallbackMu sync.Mutex

func secretStorePath() string { return filepath.Join(configDir(), "secrets.json") }

func secretStoreLoad() map[string]string {
	out := map[string]string{}
	b, err := os.ReadFile(secretStorePath())
	if err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

func secretStoreSave(m map[string]string) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	_ = os.MkdirAll(configDir(), 0o700)
	return os.WriteFile(secretStorePath(), b, 0o600)
}

func safeOSSecretSet(key string, value []byte) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("secrets backend panic: %v", r)
		}
	}()
	return mygo.Secrets.Set(key, value)
}

func safeOSSecretGet(key string) (v []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("secrets backend panic: %v", r)
		}
	}()
	return mygo.Secrets.Get(key)
}

func safeOSSecretDelete(key string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("secrets backend panic: %v", r)
		}
	}()
	return mygo.Secrets.Delete(key)
}

// hostSecretSet 写入一条宿主侧秘密（插件不可直接读写）。
func hostSecretSet(key string, value []byte) error {
	key = strings.TrimSpace(key)
	if key == "" || strings.ContainsRune(key, 0) {
		return errors.New("无效的密钥名")
	}
	if hostSecretsOS {
		if err := safeOSSecretSet(key, value); err == nil {
			return nil
		}
	}
	secretFallbackMu.Lock()
	defer secretFallbackMu.Unlock()
	m := secretStoreLoad()
	enc, err := encryptSecret(string(value))
	if err != nil {
		return err
	}
	m[key] = enc
	return secretStoreSave(m)
}

func hostSecretGet(key string) ([]byte, error) {
	key = strings.TrimSpace(key)
	if key == "" || strings.ContainsRune(key, 0) {
		return nil, errSecretNotFound
	}
	if hostSecretsOS {
		if v, err := safeOSSecretGet(key); err == nil {
			return v, nil
		}
	}
	secretFallbackMu.Lock()
	defer secretFallbackMu.Unlock()
	m := secretStoreLoad()
	enc, ok := m[key]
	if !ok {
		return nil, errSecretNotFound
	}
	plain, err := decryptSecret(enc)
	if err != nil {
		return nil, err
	}
	return []byte(plain), nil
}

func hostSecretDelete(key string) error {
	if hostSecretsOS {
		_ = safeOSSecretDelete(key)
	}
	secretFallbackMu.Lock()
	defer secretFallbackMu.Unlock()
	m := secretStoreLoad()
	if _, ok := m[key]; ok {
		delete(m, key)
		return secretStoreSave(m)
	}
	return nil
}

// ---------- OAuth 服务（GitLab 样板） ----------

type oauthService struct {
	Service      string
	Name         string
	BaseURL      string
	AuthorizeURL string
	TokenURL     string
	UserinfoURL  string
	ClientID     string
	ClientSecret string
	Scopes       string
	// ConfigHint 在缺少 Client ID 时提示如何配置（由提供该服务的插件填写）。
	ConfigHint string
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// OAuth 服务提供者由各插件后端注册（例如内置 GitLab 插件注册 gitlab / glb），
// 宿主本身不再硬编码具体第三方服务。
var (
	oauthProvidersMu sync.RWMutex
	oauthProviders   = map[string]func() (*oauthService, error){}
)

func registerOAuthService(name string, fn func() (*oauthService, error)) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" || fn == nil {
		return
	}
	oauthProvidersMu.Lock()
	oauthProviders[name] = fn
	oauthProvidersMu.Unlock()
}

func oauthServiceFor(service string) (*oauthService, error) {
	name := strings.ToLower(strings.TrimSpace(service))
	oauthProvidersMu.RLock()
	fn := oauthProviders[name]
	oauthProvidersMu.RUnlock()
	if fn == nil {
		return nil, fmt.Errorf("不支持的授权服务：%s", service)
	}
	svc, err := fn()
	if err != nil {
		return nil, err
	}
	if svc == nil {
		return nil, fmt.Errorf("授权服务 %s 不可用", service)
	}
	return svc, nil
}

func oauthSecretKey(service, field string) string {
	return "oauth." + service + "." + field
}

var (
	oauthMu          sync.Mutex
	oauthOpenBrowser = func(u string) error { return mygo.Shell.OpenExternal(u) }
	oauthHTTPClient  = &http.Client{Timeout: 20 * time.Second}
	oauthFlowTimeout = 3 * time.Minute
)

func oauthClearTokens(service string) {
	for _, f := range []string{"access_token", "refresh_token", "expires_at", "account"} {
		_ = hostSecretDelete(oauthSecretKey(service, f))
	}
}

func oauthStatusFor(service string) (authorized, expired bool, account string) {
	svc, err := oauthServiceFor(service)
	if err != nil {
		return false, false, ""
	}
	service = svc.Service
	tok, err := hostSecretGet(oauthSecretKey(service, "access_token"))
	if err != nil || len(tok) == 0 {
		return false, false, ""
	}
	authorized = true
	if raw, err := hostSecretGet(oauthSecretKey(service, "expires_at")); err == nil {
		if ts, perr := parseInt64String(string(raw)); perr == nil && ts > 0 && time.Now().Unix() >= ts-30 {
			expired = true
		}
	}
	if b, err := hostSecretGet(oauthSecretKey(service, "account")); err == nil {
		account = string(b)
	}
	return
}

func parseInt64String(s string) (int64, error) {
	var n int64
	_, err := fmt.Sscanf(strings.TrimSpace(s), "%d", &n)
	return n, err
}

type oauthTokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	CreatedAt    int64  `json:"created_at"`
}

func oauthStoreTokens(service string, tr oauthTokenResponse, fallbackRefresh string) error {
	if tr.AccessToken == "" {
		return errors.New("OAuth 响应缺少 access_token")
	}
	if err := hostSecretSet(oauthSecretKey(service, "access_token"), []byte(tr.AccessToken)); err != nil {
		return err
	}
	refresh := tr.RefreshToken
	if refresh == "" {
		refresh = fallbackRefresh
	}
	if refresh != "" {
		_ = hostSecretSet(oauthSecretKey(service, "refresh_token"), []byte(refresh))
	}
	expiresAt := int64(0)
	if tr.ExpiresIn > 0 {
		base := time.Now().Unix()
		if tr.CreatedAt > 0 {
			base = tr.CreatedAt
		}
		expiresAt = base + tr.ExpiresIn
	}
	return hostSecretSet(oauthSecretKey(service, "expires_at"), []byte(fmt.Sprintf("%d", expiresAt)))
}

func oauthFetchAccount(svc *oauthService, accessToken string) string {
	if svc.UserinfoURL == "" || accessToken == "" {
		return ""
	}
	req, err := http.NewRequest(http.MethodGet, svc.UserinfoURL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := oauthHTTPClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var u struct {
		Username string `json:"username"`
		Name     string `json:"name"`
	}
	if json.Unmarshal(b, &u) != nil {
		return ""
	}
	if u.Username != "" {
		return u.Username
	}
	return u.Name
}

func oauthRefresh(service string) error {
	oauthMu.Lock()
	defer oauthMu.Unlock()
	return oauthRefreshLocked(service)
}

func oauthRefreshLocked(service string) error {
	svc, err := oauthServiceFor(service)
	if err != nil {
		return err
	}
	service = svc.Service
	refresh, err := hostSecretGet(oauthSecretKey(service, "refresh_token"))
	if err != nil || len(refresh) == 0 {
		return errors.New("没有可用的 refresh_token")
	}
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", string(refresh))
	if svc.ClientID != "" {
		form.Set("client_id", svc.ClientID)
	}
	if svc.ClientSecret != "" {
		form.Set("client_secret", svc.ClientSecret)
	}
	resp, err := oauthHTTPClient.PostForm(svc.TokenURL, form)
	if err != nil {
		return fmt.Errorf("刷新令牌失败：%w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("刷新令牌失败：HTTP %d %s", resp.StatusCode, truncateStr(strings.TrimSpace(string(body)), 200))
	}
	var tr oauthTokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return fmt.Errorf("解析刷新响应失败：%w", err)
	}
	if err := oauthStoreTokens(service, tr, string(refresh)); err != nil {
		return err
	}
	if account := oauthFetchAccount(svc, tr.AccessToken); account != "" {
		_ = hostSecretSet(oauthSecretKey(service, "account"), []byte(account))
	}
	return nil
}

// oauthAccessToken 返回可用 access_token；临过期时自动用 refresh_token 刷新。
// 失败返回错误并清理失效凭据，调用方据此提示重新授权。
func oauthAccessToken(service string) (string, error) {
	svc, err := oauthServiceFor(service)
	if err != nil {
		return "", err
	}
	service = svc.Service
	oauthMu.Lock()
	defer oauthMu.Unlock()
	tok, err := hostSecretGet(oauthSecretKey(service, "access_token"))
	if err != nil || len(tok) == 0 {
		return "", errors.New("尚未授权")
	}
	expired := false
	if raw, err := hostSecretGet(oauthSecretKey(service, "expires_at")); err == nil {
		if ts, perr := parseInt64String(string(raw)); perr == nil && ts > 0 && time.Now().Unix() >= ts-30 {
			expired = true
		}
	}
	if expired {
		if rerr := oauthRefreshLocked(service); rerr != nil {
			oauthClearTokens(service)
			return "", fmt.Errorf("授权已过期且刷新失败：%w", rerr)
		}
		tok, err = hostSecretGet(oauthSecretKey(service, "access_token"))
		if err != nil || len(tok) == 0 {
			return "", errors.New("授权已过期，请重新授权")
		}
	}
	return string(tok), nil
}

// oauthStart 走 PKCE + loopback 回调流程，成功后把 token 存入宿主 secrets。
func oauthStart(ctx context.Context, service string) error {
	svc, err := oauthServiceFor(service)
	if err != nil {
		return err
	}
	if svc.ClientID == "" {
		hint := strings.TrimSpace(svc.ConfigHint)
		if hint == "" {
			hint = "请在插件设置中填写 OAuth Client ID / Client Secret"
		}
		return fmt.Errorf("未配置 %s OAuth 应用：%s", svc.Name, hint)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("创建回调监听失败：%w", err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", port)

	verifierBytes := make([]byte, 32)
	_, _ = rand.Read(verifierBytes)
	verifier := base64.RawURLEncoding.EncodeToString(verifierBytes)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	state := randomHex(16)

	q := url.Values{}
	q.Set("client_id", svc.ClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("response_type", "code")
	q.Set("state", state)
	q.Set("scope", svc.Scopes)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	authURL := svc.AuthorizeURL + "?" + q.Encode()

	type cbResult struct {
		code string
		err  error
	}
	cbCh := make(chan cbResult, 1)
	cbHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if e := r.URL.Query().Get("error"); e != "" {
			msg := e
			if d := r.URL.Query().Get("error_description"); d != "" {
				msg += "：" + d
			}
			_, _ = io.WriteString(w, "<!doctype html><meta charset=utf-8><title>授权失败</title><p>授权失败："+htmlEscape(msg)+"</p>")
			select {
			case cbCh <- cbResult{err: fmt.Errorf("授权被拒绝：%s", msg)}:
			default:
			}
			return
		}
		if r.URL.Query().Get("state") != state {
			_, _ = io.WriteString(w, "<!doctype html><meta charset=utf-8><title>授权失败</title><p>state 校验失败</p>")
			select {
			case cbCh <- cbResult{err: errors.New("OAuth state 校验失败")}:
			default:
			}
			return
		}
		code := r.URL.Query().Get("code")
		if code == "" {
			_, _ = io.WriteString(w, "<!doctype html><meta charset=utf-8><title>授权失败</title><p>缺少 code 参数</p>")
			select {
			case cbCh <- cbResult{err: errors.New("OAuth 回调缺少 code")}:
			default:
			}
			return
		}
		_, _ = io.WriteString(w, "<!doctype html><meta charset=utf-8><title>授权完成</title><body style=\"font-family:system-ui;display:grid;place-items:center;height:90vh;color:#333\"><div><h3>授权完成</h3><p>可以关闭此窗口并返回 Kite。</p></div></body>")
		select {
		case cbCh <- cbResult{code: code}:
		default:
		}
	})
	srv := &http.Server{Handler: cbHandler, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	if err := oauthOpenBrowser(authURL); err != nil {
		return fmt.Errorf("打开浏览器进行授权失败：%w", err)
	}
	timeout := time.NewTimer(oauthFlowTimeout)
	defer timeout.Stop()
	var res cbResult
	select {
	case res = <-cbCh:
	case <-ctx.Done():
		return errors.New("授权已取消")
	case <-timeout.C:
		return errors.New("等待授权回调超时")
	}
	if res.err != nil {
		return res.err
	}
	// 用授权码 + PKCE verifier 换取 token
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", res.code)
	form.Set("redirect_uri", redirectURI)
	form.Set("code_verifier", verifier)
	form.Set("client_id", svc.ClientID)
	if svc.ClientSecret != "" {
		form.Set("client_secret", svc.ClientSecret)
	}
	tokenResp, err := oauthHTTPClient.PostForm(svc.TokenURL, form)
	if err != nil {
		return fmt.Errorf("换取 token 失败：%w", err)
	}
	defer tokenResp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(tokenResp.Body, 1<<20))
	if tokenResp.StatusCode != http.StatusOK {
		return fmt.Errorf("换取 token 失败：HTTP %d %s", tokenResp.StatusCode, truncateStr(strings.TrimSpace(string(body)), 200))
	}
	var tr oauthTokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return fmt.Errorf("解析 token 响应失败：%w", err)
	}
	if err := oauthStoreTokens(svc.Service, tr, ""); err != nil {
		return err
	}
	if account := oauthFetchAccount(svc, tr.AccessToken); account != "" {
		_ = hostSecretSet(oauthSecretKey(svc.Service, "account"), []byte(account))
	}
	return nil
}

func htmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}

func registerAuthRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/auth/status", handleAuthStatus)
	mux.HandleFunc("/api/auth/oauth/start", handleAuthStart)
	mux.HandleFunc("/api/auth/logout", handleAuthLogout)
}

func authOwner(r *http.Request) (string, error) {
	owner, err := pluginOwner(r)
	if err != nil {
		return "", err
	}
	if owner == "" || !pluginIDValid(owner) {
		return "", errors.New("授权接口仅限插件调用")
	}
	return owner, nil
}

func handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	if _, err := authOwner(r); err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	svcName := r.URL.Query().Get("service")
	if svcName == "" {
		svcName = "gitlab"
	}
	svc, err := oauthServiceFor(svcName)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	authorized, expired, account := oauthStatusFor(svc.Service)
	writeJSON(w, http.StatusOK, map[string]any{
		"service": svc.Service, "name": svc.Name, "authorized": authorized,
		"expired": expired, "account": account, "baseUrl": svc.BaseURL,
		"configured": strings.TrimSpace(svc.ClientID) != "",
	})
}

func handleAuthStart(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	if _, err := authOwner(r); err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	var in struct {
		Service string `json:"service"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	svcName := in.Service
	if svcName == "" {
		svcName = "gitlab"
	}
	if err := oauthStart(r.Context(), svcName); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	if _, err := authOwner(r); err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	var in struct {
		Service string `json:"service"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	svcName := in.Service
	if svcName == "" {
		svcName = "gitlab"
	}
	svc, err := oauthServiceFor(svcName)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	oauthClearTokens(svc.Service)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
