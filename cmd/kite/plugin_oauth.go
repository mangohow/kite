package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// 通用 OAuth 2.0 / OIDC（PKCE + 回环回调）能力（scope: oauth）。
//
//	POST /api/oauth/authorize   启动授权流程（打开浏览器 + 127.0.0.1 临时回调）
//	GET  /api/oauth/status      查询授权状态（不返回原始令牌）
//	POST /api/oauth/logout      清除该 provider 的令牌
//	POST /api/oauth/refresh     强制刷新令牌
//	GET  /api/oauth/providers   列出本插件已配置的 provider
//
// 令牌按「插件 + provider」隔离存储在宿主凭据库（hostSecretSet，密文）；
// plugin.json 声明 oauth 权限后，kite.http 可用 auth: "oauth:<provider>"
// 让 runtime 服务端注入 Authorization: Bearer，原始令牌不下发到页面。

var oauthProviderPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

type oauthProviderConfig struct {
	Provider         string            `json:"provider"`
	Name             string            `json:"name,omitempty"`
	AuthorizationURL string            `json:"authorizationUrl"`
	TokenURL         string            `json:"tokenUrl"`
	UserinfoURL      string            `json:"userinfoUrl,omitempty"`
	ClientID         string            `json:"clientId"`
	ClientSecretEnc  string            `json:"clientSecret,omitempty"` // enc:v1:
	Scopes           []string          `json:"scopes,omitempty"`
	AllowedHosts     []string          `json:"allowedHosts,omitempty"`
	TokenAuthStyle   string            `json:"tokenAuthStyle,omitempty"` // body（默认）| basic
	ExtraAuthParams  map[string]string `json:"extraAuthParams,omitempty"`
	CreatedAt        int64             `json:"createdAt,omitempty"`
	UpdatedAt        int64             `json:"updatedAt,omitempty"`
}

type oauthProviderFile struct {
	Providers map[string]oauthProviderConfig `json:"providers"`
}

var (
	oauthProvidersDiskMu sync.Mutex
	pluginOAuthTokenMu   sync.Mutex
	oauthFlowLocksMu     sync.Mutex
	oauthFlowLocks       = map[string]*sync.Mutex{}
)

func pluginOAuthProvidersPath(owner string) string {
	dir := filepath.Join(configDir(), "plugin-data", owner)
	_ = os.MkdirAll(dir, 0o700)
	return filepath.Join(dir, "oauth-providers.json")
}

func loadOAuthProviders(owner string) map[string]oauthProviderConfig {
	out := map[string]oauthProviderConfig{}
	b, err := os.ReadFile(pluginOAuthProvidersPath(owner))
	if err != nil {
		return out
	}
	var f oauthProviderFile
	if json.Unmarshal(b, &f) == nil && f.Providers != nil {
		return f.Providers
	}
	return out
}

func writeOAuthProviders(owner string, providers map[string]oauthProviderConfig) error {
	b, err := json.MarshalIndent(oauthProviderFile{Providers: providers}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(pluginOAuthProvidersPath(owner), b, 0o600)
}

func loadOAuthProvider(owner, provider string) (*oauthProviderConfig, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if !oauthProviderPattern.MatchString(provider) {
		return nil, errors.New("OAuth provider 标识无效")
	}
	oauthProvidersDiskMu.Lock()
	providers := loadOAuthProviders(owner)
	oauthProvidersDiskMu.Unlock()
	cfg, ok := providers[provider]
	if !ok {
		return nil, fmt.Errorf("尚未配置 OAuth provider：%s", provider)
	}
	cfg.Provider = provider
	return &cfg, nil
}

func saveOAuthProvider(owner string, cfg oauthProviderConfig) error {
	oauthProvidersDiskMu.Lock()
	defer oauthProvidersDiskMu.Unlock()
	providers := loadOAuthProviders(owner)
	now := time.Now().Unix()
	old, exists := providers[cfg.Provider]
	if exists {
		cfg.CreatedAt = old.CreatedAt
	} else {
		cfg.CreatedAt = now
	}
	cfg.UpdatedAt = now
	providers[cfg.Provider] = cfg
	return writeOAuthProviders(owner, providers)
}

func pluginOAuthSecretKey(owner, provider, field string) string {
	sum := sha256.Sum256([]byte(owner + "\x00" + provider))
	return "plugin-oauth." + hex.EncodeToString(sum[:10]) + "." + field
}

func oauthFlowLock(key string) *sync.Mutex {
	oauthFlowLocksMu.Lock()
	defer oauthFlowLocksMu.Unlock()
	m := oauthFlowLocks[key]
	if m == nil {
		m = &sync.Mutex{}
		oauthFlowLocks[key] = m
	}
	return m
}

func oauthValidateEndpointURL(raw, field string) (string, error) {
	u, err := validateHTTPURL(raw)
	if err != nil {
		return "", fmt.Errorf("%s 无效：%w", field, err)
	}
	u.Fragment = ""
	return u.String(), nil
}

func oauthCleanScopes(in []string) ([]string, error) {
	if len(in) > 32 {
		return nil, errors.New("scopes 最多 32 项")
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		if len(s) > 100 || strings.ContainsAny(s, "\r\n\t") {
			return nil, fmt.Errorf("scope 无效：%q", truncateStr(s, 40))
		}
		seen[s] = true
		out = append(out, s)
	}
	return out, nil
}

func oauthCleanAllowedHosts(in []string) ([]string, error) {
	if len(in) > 32 {
		return nil, errors.New("allowedHosts 最多 32 项")
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, h := range in {
		h = strings.ToLower(strings.TrimSpace(h))
		if h == "" || seen[h] {
			continue
		}
		if strings.ContainsAny(h, "/\\ :?#@") || len(h) > 253 {
			return nil, fmt.Errorf("allowedHosts 仅填写主机名（可带 *. 前缀）：%q", truncateStr(h, 40))
		}
		if strings.Contains(h, "*") && !strings.HasPrefix(h, "*.") || strings.Contains(strings.TrimPrefix(h, "*."), "*") {
			return nil, fmt.Errorf("allowedHosts 通配仅支持 *.example.com：%q", truncateStr(h, 40))
		}
		seen[h] = true
		out = append(out, h)
	}
	return out, nil
}

type oauthTokenData struct {
	AccessToken  string
	RefreshToken string
	TokenType    string
	ExpiresIn    int64
	Scope        string
	CreatedAt    int64
}

func oauthFieldString(m map[string]any, key string) string {
	if v, ok := m[key]; ok {
		if s, ok := v.(string); ok {
			return s
		}
		if v != nil {
			return fmt.Sprint(v)
		}
	}
	return ""
}

func oauthFieldInt64(m map[string]any, key string) int64 {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch n := v.(type) {
	case float64:
		return int64(n)
	case json.Number:
		i, _ := n.Int64()
		return i
	case int64:
		return n
	case int:
		return int64(n)
	case string:
		var i int64
		_, _ = fmt.Sscanf(strings.TrimSpace(n), "%d", &i)
		return i
	}
	return 0
}

func parseOAuthTokenBody(body []byte, contentType string) (oauthTokenData, error) {
	m := map[string]any{}
	ct := strings.ToLower(contentType)
	if strings.Contains(ct, "application/x-www-form-urlencoded") || strings.Contains(ct, "text/plain") {
		vals, err := url.ParseQuery(strings.TrimSpace(string(body)))
		if err != nil {
			return oauthTokenData{}, errors.New("token 响应无法解析")
		}
		for k, vs := range vals {
			if len(vs) > 0 {
				m[k] = vs[0]
			}
		}
	} else {
		dec := json.NewDecoder(strings.NewReader(string(body)))
		dec.UseNumber()
		if err := dec.Decode(&m); err != nil {
			// 兼容未声明 JSON Content-Type 的 form 响应（例如部分旧服务）。
			if vals, perr := url.ParseQuery(strings.TrimSpace(string(body))); perr == nil && vals.Get("access_token") != "" {
				for k, vs := range vals {
					if len(vs) > 0 {
						m[k] = vs[0]
					}
				}
			} else {
				return oauthTokenData{}, errors.New("token 响应不是合法 JSON")
			}
		}
	}
	tr := oauthTokenData{
		AccessToken:  oauthFieldString(m, "access_token"),
		RefreshToken: oauthFieldString(m, "refresh_token"),
		TokenType:    oauthFieldString(m, "token_type"),
		ExpiresIn:    oauthFieldInt64(m, "expires_in"),
		Scope:        oauthFieldString(m, "scope"),
		CreatedAt:    oauthFieldInt64(m, "created_at"),
	}
	if tr.AccessToken == "" {
		// 错误响应：只带简短 error / error_description，避免回显整段 body。
		em := oauthFieldString(m, "error")
		ed := oauthFieldString(m, "error_description")
		if em != "" || ed != "" {
			return oauthTokenData{}, fmt.Errorf("token 端点返回错误：%s %s", em, truncateStr(ed, 160))
		}
		return oauthTokenData{}, errors.New("token 响应缺少 access_token")
	}
	return tr, nil
}

func oauthTokenHTTPClient() *http.Client {
	if oauthHTTPClient != nil {
		return oauthHTTPClient
	}
	return &http.Client{Timeout: 20 * time.Second}
}

// oauthTokenRequest 向 token 端点发送表单请求，按配置决定 client_secret 放 body 还是 HTTP Basic。
func oauthTokenRequest(ctx context.Context, cfg *oauthProviderConfig, clientSecret string, form url.Values) (oauthTokenData, error) {
	if cfg == nil {
		return oauthTokenData{}, errors.New("缺少 OAuth 配置")
	}
	form = cloneURLValues(form)
	form.Set("client_id", cfg.ClientID)
	style := strings.ToLower(strings.TrimSpace(cfg.TokenAuthStyle))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.TokenURL, nil)
	if err != nil {
		return oauthTokenData{}, errors.New("构建 token 请求失败")
	}
	if style == "basic" {
		req.SetBasicAuth(url.QueryEscape(cfg.ClientID), url.QueryEscape(clientSecret))
	} else if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	req.Body = io.NopCloser(strings.NewReader(form.Encode()))
	req.ContentLength = int64(len(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Kite-Plugin/1.0")
	resp, err := oauthTokenHTTPClient().Do(req)
	if err != nil {
		return oauthTokenData{}, fmt.Errorf("请求 token 端点失败：%w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return oauthTokenData{}, errors.New("读取 token 响应失败")
	}
	tr, perr := parseOAuthTokenBody(raw, resp.Header.Get("Content-Type"))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if perr != nil {
			return oauthTokenData{}, fmt.Errorf("token 请求失败：HTTP %d（%s）", resp.StatusCode, perr.Error())
		}
		return oauthTokenData{}, fmt.Errorf("token 请求失败：HTTP %d", resp.StatusCode)
	}
	if perr != nil {
		return oauthTokenData{}, perr
	}
	return tr, nil
}

func cloneURLValues(in url.Values) url.Values {
	out := url.Values{}
	for k, vs := range in {
		cp := make([]string, len(vs))
		copy(cp, vs)
		out[k] = cp
	}
	return out
}

func pluginOAuthClientSecret(cfg *oauthProviderConfig) (string, error) {
	if cfg == nil || strings.TrimSpace(cfg.ClientSecretEnc) == "" {
		return "", nil
	}
	v, err := decryptSecret(cfg.ClientSecretEnc)
	if err != nil {
		return "", errors.New("解密 OAuth clientSecret 失败")
	}
	return v, nil
}

func pluginOAuthStoreTokens(owner, provider string, tr oauthTokenData, fallbackRefresh string) error {
	if tr.AccessToken == "" {
		return errors.New("OAuth 响应缺少 access_token")
	}
	if err := hostSecretSet(pluginOAuthSecretKey(owner, provider, "access_token"), []byte(tr.AccessToken)); err != nil {
		return errors.New("保存 OAuth 令牌失败")
	}
	refresh := tr.RefreshToken
	if refresh == "" {
		refresh = fallbackRefresh
	}
	if refresh != "" {
		_ = hostSecretSet(pluginOAuthSecretKey(owner, provider, "refresh_token"), []byte(refresh))
	}
	expiresAt := int64(0)
	if tr.ExpiresIn > 0 {
		base := time.Now().Unix()
		if tr.CreatedAt > 0 && tr.CreatedAt <= base+60 {
			base = tr.CreatedAt
		}
		expiresAt = base + tr.ExpiresIn
	}
	if err := hostSecretSet(pluginOAuthSecretKey(owner, provider, "expires_at"), []byte(fmt.Sprintf("%d", expiresAt))); err != nil {
		return errors.New("保存 OAuth 令牌过期时间失败")
	}
	if tr.Scope != "" {
		_ = hostSecretSet(pluginOAuthSecretKey(owner, provider, "scope"), []byte(tr.Scope))
	}
	if tr.TokenType != "" {
		_ = hostSecretSet(pluginOAuthSecretKey(owner, provider, "token_type"), []byte(tr.TokenType))
	}
	return nil
}

func pluginOAuthFetchAccount(cfg *oauthProviderConfig, accessToken string) string {
	if cfg == nil || cfg.UserinfoURL == "" || accessToken == "" {
		return ""
	}
	req, err := http.NewRequest(http.MethodGet, cfg.UserinfoURL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Kite-Plugin/1.0")
	resp, err := oauthTokenHTTPClient().Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, key := range []string{"login", "username", "preferred_username", "email", "name", "sub", "id"} {
		if v := strings.TrimSpace(oauthFieldString(m, key)); v != "" {
			return truncateStr(v, 120)
		}
	}
	return ""
}

func pluginOAuthHasTokens(owner, provider string) (authorized, expired bool, expiresAt int64, account string) {
	if _, err := hostSecretGet(pluginOAuthSecretKey(owner, provider, "access_token")); err != nil {
		return false, false, 0, ""
	}
	authorized = true
	if raw, err := hostSecretGet(pluginOAuthSecretKey(owner, provider, "expires_at")); err == nil {
		if ts, perr := parseInt64String(string(raw)); perr == nil && ts > 0 {
			expiresAt = ts
			if time.Now().Unix() >= ts-30 {
				expired = true
			}
		}
	}
	if raw, err := hostSecretGet(pluginOAuthSecretKey(owner, provider, "account")); err == nil {
		account = string(raw)
	}
	return
}

func pluginOAuthClearTokens(owner, provider string) {
	for _, f := range []string{"access_token", "refresh_token", "expires_at", "scope", "token_type", "account"} {
		_ = hostSecretDelete(pluginOAuthSecretKey(owner, provider, f))
	}
}

func pluginOAuthRefresh(owner string, cfg *oauthProviderConfig) error {
	refresh, err := hostSecretGet(pluginOAuthSecretKey(owner, cfg.Provider, "refresh_token"))
	if err != nil || len(strings.TrimSpace(string(refresh))) == 0 {
		return errors.New("没有可用的 refresh_token，请重新授权")
	}
	secret, err := pluginOAuthClientSecret(cfg)
	if err != nil {
		return err
	}
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", string(refresh))
	tr, err := oauthTokenRequest(context.Background(), cfg, secret, form)
	if err != nil {
		return fmt.Errorf("刷新令牌失败：%w", err)
	}
	if err := pluginOAuthStoreTokens(owner, cfg.Provider, tr, string(refresh)); err != nil {
		return err
	}
	if acct := pluginOAuthFetchAccount(cfg, tr.AccessToken); acct != "" {
		_ = hostSecretSet(pluginOAuthSecretKey(owner, cfg.Provider, "account"), []byte(acct))
	}
	return nil
}

// pluginOAuthAccessToken 返回可用的 access_token；过期或 force 时自动刷新。
func pluginOAuthAccessToken(owner, provider string, force bool) (string, *oauthProviderConfig, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	cfg, err := loadOAuthProvider(owner, provider)
	if err != nil {
		return "", nil, err
	}
	pluginOAuthTokenMu.Lock()
	defer pluginOAuthTokenMu.Unlock()
	tokRaw, err := hostSecretGet(pluginOAuthSecretKey(owner, provider, "access_token"))
	if err != nil || len(strings.TrimSpace(string(tokRaw))) == 0 {
		return "", cfg, errors.New("尚未授权，请先调用 kite.oauth.authorize")
	}
	expired := force
	if !expired {
		if raw, err := hostSecretGet(pluginOAuthSecretKey(owner, provider, "expires_at")); err == nil {
			if ts, perr := parseInt64String(string(raw)); perr == nil && ts > 0 && time.Now().Unix() >= ts-30 {
				expired = true
			}
		}
	}
	if expired {
		if rerr := pluginOAuthRefresh(owner, cfg); rerr != nil {
			return "", cfg, rerr
		}
		tokRaw, err = hostSecretGet(pluginOAuthSecretKey(owner, provider, "access_token"))
		if err != nil || len(strings.TrimSpace(string(tokRaw))) == 0 {
			return "", cfg, errors.New("授权已过期且刷新失败，请重新授权")
		}
	}
	return string(tokRaw), cfg, nil
}

func oauthBaseDomain(host string) string {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if host == "" {
		return ""
	}
	if ip := net.ParseIP(host); ip != nil {
		return host
	}
	if host == "localhost" {
		return host
	}
	parts := strings.Split(host, ".")
	if len(parts) <= 2 {
		return host
	}
	return strings.Join(parts[len(parts)-2:], ".")
}

// pluginOAuthAllowsHost 判断能否把 provider 的令牌注入到目标主机。
// 配置了 allowedHosts 时严格按白名单（支持 *.example.com）；否则只允许与
// authorization / token / userinfo 端点同一主域名的主机。
func pluginOAuthAllowsHost(cfg *oauthProviderConfig, host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if cfg == nil || host == "" {
		return false
	}
	if len(cfg.AllowedHosts) > 0 {
		for _, a := range cfg.AllowedHosts {
			a = strings.ToLower(strings.TrimSpace(a))
			if a == "" {
				continue
			}
			if strings.HasPrefix(a, "*.") {
				suffix := a[1:] // ".example.com"
				if strings.HasSuffix(host, suffix) && len(host) > len(suffix) {
					return true
				}
				continue
			}
			if host == a {
				return true
			}
		}
		return false
	}
	base := oauthBaseDomain(host)
	for _, raw := range []string{cfg.AuthorizationURL, cfg.TokenURL, cfg.UserinfoURL} {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		if oauthBaseDomain(u.Hostname()) == base {
			return true
		}
	}
	return false
}

// pluginHTTPApplyOAuth 解析 http 请求的 auth: "oauth:<provider>" 引用并注入 Bearer 令牌。
// 返回 refresh 回调用于 401 时强制刷新并重试一次。
func pluginHTTPApplyOAuth(owner string, meta *httpFetchMeta, target *url.URL, req *http.Request) (func() (string, error), error) {
	if meta == nil {
		return nil, nil
	}
	auth := strings.TrimSpace(meta.Auth)
	if auth == "" {
		return nil, nil
	}
	if !strings.HasPrefix(auth, "oauth:") {
		return nil, errors.New("不支持的 auth 引用（仅支持 oauth:<provider>）")
	}
	if owner == "" {
		return nil, errors.New("oauth 凭据引用仅限插件使用")
	}
	if !pluginRuntimeAllows(owner, "oauth") {
		return nil, errors.New("插件未声明 oauth 权限")
	}
	provider := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(auth, "oauth:")))
	if !oauthProviderPattern.MatchString(provider) {
		return nil, errors.New("oauth provider 标识无效")
	}
	cfg, err := loadOAuthProvider(owner, provider)
	if err != nil {
		return nil, err
	}
	if target == nil || !pluginOAuthAllowsHost(cfg, target.Hostname()) {
		host := ""
		if target != nil {
			host = target.Hostname()
		}
		return nil, fmt.Errorf("OAuth provider %s 不允许向 %s 注入令牌", provider, host)
	}
	tok, _, err := pluginOAuthAccessToken(owner, provider, false)
	if err != nil {
		return nil, err
	}
	if req.Header.Get("Authorization") == "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	refresh := func() (string, error) {
		t, _, err := pluginOAuthAccessToken(owner, provider, true)
		if err != nil {
			return "", err
		}
		return t, nil
	}
	return refresh, nil
}

// ---------- HTTP 端点 ----------

func registerOAuthRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/oauth/authorize", handleOAuthAuthorize)
	mux.HandleFunc("/api/oauth/status", handleOAuthStatus)
	mux.HandleFunc("/api/oauth/logout", handleOAuthLogout)
	mux.HandleFunc("/api/oauth/refresh", handleOAuthRefresh)
	mux.HandleFunc("/api/oauth/providers", handleOAuthProviders)
}

type oauthAuthorizeInput struct {
	Provider         string            `json:"provider"`
	Name             string            `json:"name,omitempty"`
	AuthorizationURL string            `json:"authorizationUrl"`
	TokenURL         string            `json:"tokenUrl"`
	UserinfoURL      string            `json:"userinfoUrl,omitempty"`
	ClientID         string            `json:"clientId"`
	ClientSecret     string            `json:"clientSecret,omitempty"`
	ClientSecretRef  string            `json:"clientSecretRef,omitempty"`
	Scopes           []string          `json:"scopes,omitempty"`
	AllowedHosts     []string          `json:"allowedHosts,omitempty"`
	TokenAuthStyle   string            `json:"tokenAuthStyle,omitempty"`
	ExtraAuthParams  map[string]string `json:"extraAuthParams,omitempty"`
	PKCE             *bool             `json:"pkce,omitempty"`
	TimeoutMs        int               `json:"timeoutMs,omitempty"`
}

func oauthOwnerOnly(w http.ResponseWriter, r *http.Request) (string, bool) {
	owner, err := pluginOwner(r)
	if err != nil || owner == "" || !pluginIDValid(owner) {
		writeErr(w, http.StatusForbidden, errors.New("仅插件可调用 OAuth 能力"))
		return "", false
	}
	return owner, true
}

func handleOAuthAuthorize(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, ok := oauthOwnerOnly(w, r)
	if !ok {
		return
	}
	var in oauthAuthorizeInput
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	if !oauthProviderPattern.MatchString(provider) {
		writeErr(w, http.StatusBadRequest, errors.New("provider 标识无效（小写字母数字，1–32 位）"))
		return
	}
	authURL, err := oauthValidateEndpointURL(in.AuthorizationURL, "authorizationUrl")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	tokenURL, err := oauthValidateEndpointURL(in.TokenURL, "tokenUrl")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	userinfoURL := ""
	if strings.TrimSpace(in.UserinfoURL) != "" {
		userinfoURL, err = oauthValidateEndpointURL(in.UserinfoURL, "userinfoUrl")
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	clientID := strings.TrimSpace(in.ClientID)
	if clientID == "" || len(clientID) > 512 {
		writeErr(w, http.StatusBadRequest, errors.New("clientId 必填且不超过 512 字符"))
		return
	}
	scopes, err := oauthCleanScopes(in.Scopes)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	allowedHosts, err := oauthCleanAllowedHosts(in.AllowedHosts)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	style := strings.ToLower(strings.TrimSpace(in.TokenAuthStyle))
	if style != "" && style != "body" && style != "basic" {
		writeErr(w, http.StatusBadRequest, errors.New("tokenAuthStyle 仅支持 body / basic"))
		return
	}
	extra := map[string]string{}
	for k, v := range in.ExtraAuthParams {
		k = strings.TrimSpace(k)
		if k == "" || len(k) > 64 || strings.ContainsAny(k, "\r\n&=") || len(v) > 512 || strings.ContainsAny(v, "\r\n") {
			continue
		}
		extra[k] = v
	}
	secretPlain := resolveSecretRef(owner, in.ClientSecretRef, in.ClientSecret)
	secretEnc := ""
	if secretPlain != "" {
		secretEnc, err = encryptSecret(secretPlain)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, errors.New("保存 clientSecret 失败"))
			return
		}
	}
	usePKCE := true
	if in.PKCE != nil {
		usePKCE = *in.PKCE
	}

	cfg := oauthProviderConfig{
		Provider:         provider,
		Name:             truncateStr(strings.TrimSpace(in.Name), 80),
		AuthorizationURL: authURL,
		TokenURL:         tokenURL,
		UserinfoURL:      userinfoURL,
		ClientID:         clientID,
		ClientSecretEnc:  secretEnc,
		Scopes:           scopes,
		AllowedHosts:     allowedHosts,
		TokenAuthStyle:   style,
		ExtraAuthParams:  extra,
	}
	if err := saveOAuthProvider(owner, cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, errors.New("保存 OAuth 配置失败"))
		return
	}
	// 重新读取（补齐 createdAt / updatedAt）。
	saved, err := loadOAuthProvider(owner, provider)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, errors.New("保存 OAuth 配置失败"))
		return
	}

	flowMu := oauthFlowLock(owner + "\x00" + provider)
	if !flowMu.TryLock() {
		writeErr(w, http.StatusConflict, errors.New("该 OAuth provider 正在授权中，请先在浏览器完成"))
		return
	}
	defer flowMu.Unlock()

	acct, err := runOAuthLoopbackFlow(r.Context(), owner, saved, secretPlain, usePKCE, in.TimeoutMs)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	_, _, expiresAt, account := pluginOAuthHasTokens(owner, provider)
	if account == "" {
		account = acct
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"provider":   provider,
		"status":     "authorized",
		"authorized": true,
		"account":    account,
		"expiresAt":  expiresAt,
		"scopes":     scopes,
	})
}

// runOAuthLoopbackFlow 执行 PKCE + 127.0.0.1 回环回调换取令牌；不返回原始令牌。
func runOAuthLoopbackFlow(ctx context.Context, owner string, cfg *oauthProviderConfig, clientSecret string, usePKCE bool, timeoutMs int) (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", errors.New("创建本地回调监听失败")
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", port)

	state := randomHex(16)
	verifier := ""
	challenge := ""
	if usePKCE {
		vb := make([]byte, 32)
		if _, err := rand.Read(vb); err != nil {
			return "", errors.New("生成 PKCE 校验码失败")
		}
		verifier = base64.RawURLEncoding.EncodeToString(vb)
		sum := sha256.Sum256([]byte(verifier))
		challenge = base64.RawURLEncoding.EncodeToString(sum[:])
	}

	u, err := url.Parse(cfg.AuthorizationURL)
	if err != nil {
		return "", errors.New("authorizationUrl 无效")
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", cfg.ClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)
	if len(cfg.Scopes) > 0 {
		q.Set("scope", strings.Join(cfg.Scopes, " "))
	}
	if usePKCE {
		q.Set("code_challenge", challenge)
		q.Set("code_challenge_method", "S256")
	}
	for k, v := range cfg.ExtraAuthParams {
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()

	type cbResult struct {
		code string
		err  error
	}
	cbCh := make(chan cbResult, 1)
	send := func(res cbResult) {
		select {
		case cbCh <- res:
		default:
		}
	}
	cbHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/callback" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if e := r.URL.Query().Get("error"); e != "" {
			msg := e
			if d := r.URL.Query().Get("error_description"); d != "" {
				msg += "：" + d
			}
			_, _ = io.WriteString(w, "<!doctype html><meta charset=utf-8><title>授权失败</title><body style=\"font-family:system-ui;padding:40px;color:#333\"><h3>授权失败</h3><p>"+htmlEscape(truncateStr(msg, 400))+"</p><p>可以关闭此窗口并返回 Kite。</p></body>")
			send(cbResult{err: fmt.Errorf("授权被拒绝：%s", truncateStr(msg, 200))})
			return
		}
		if r.URL.Query().Get("state") != state {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, "<!doctype html><meta charset=utf-8><title>授权失败</title><body style=\"font-family:system-ui;padding:40px;color:#333\"><h3>授权失败</h3><p>state 校验失败，请重新发起授权。</p></body>")
			send(cbResult{err: errors.New("OAuth state 校验失败")})
			return
		}
		code := strings.TrimSpace(r.URL.Query().Get("code"))
		if code == "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, "<!doctype html><meta charset=utf-8><title>授权失败</title><body style=\"font-family:system-ui;padding:40px;color:#333\"><h3>授权失败</h3><p>回调缺少 code 参数。</p></body>")
			send(cbResult{err: errors.New("OAuth 回调缺少 code")})
			return
		}
		_, _ = io.WriteString(w, "<!doctype html><meta charset=utf-8><title>授权完成</title><body style=\"font-family:system-ui;display:grid;place-items:center;height:90vh;color:#333\"><div><h3>授权完成</h3><p>可以关闭此窗口并返回 Kite。</p></div></body>")
		send(cbResult{code: code})
	})
	srv := &http.Server{Handler: cbHandler, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	if err := oauthOpenBrowser(u.String()); err != nil {
		return "", errors.New("打开浏览器进行授权失败")
	}
	timeout := time.Duration(timeoutMs) * time.Millisecond
	if timeout <= 0 || timeout > 5*time.Minute {
		timeout = oauthFlowTimeout
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var res cbResult
	select {
	case res = <-cbCh:
	case <-ctx.Done():
		return "", errors.New("授权已取消")
	case <-timer.C:
		return "", errors.New("等待授权回调超时")
	}
	if res.err != nil {
		return "", res.err
	}

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", res.code)
	form.Set("redirect_uri", redirectURI)
	if usePKCE && verifier != "" {
		form.Set("code_verifier", verifier)
	}
	tr, err := oauthTokenRequest(ctx, cfg, clientSecret, form)
	if err != nil {
		return "", err
	}
	if err := pluginOAuthStoreTokens(owner, cfg.Provider, tr, ""); err != nil {
		return "", err
	}
	account := pluginOAuthFetchAccount(cfg, tr.AccessToken)
	if account != "" {
		_ = hostSecretSet(pluginOAuthSecretKey(owner, cfg.Provider, "account"), []byte(account))
	}
	return account, nil
}

func handleOAuthStatus(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	owner, ok := oauthOwnerOnly(w, r)
	if !ok {
		return
	}
	provider := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("provider")))
	if !oauthProviderPattern.MatchString(provider) {
		writeErr(w, http.StatusBadRequest, errors.New("缺少或无效的 provider"))
		return
	}
	_, cfgErr := loadOAuthProvider(owner, provider)
	authorized, expired, expiresAt, account := pluginOAuthHasTokens(owner, provider)
	writeJSON(w, http.StatusOK, map[string]any{
		"provider":   provider,
		"configured": cfgErr == nil,
		"authorized": authorized,
		"expired":    expired,
		"account":    account,
		"expiresAt":  expiresAt,
	})
}

func handleOAuthLogout(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, ok := oauthOwnerOnly(w, r)
	if !ok {
		return
	}
	var in struct {
		Provider string `json:"provider"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	if !oauthProviderPattern.MatchString(provider) {
		writeErr(w, http.StatusBadRequest, errors.New("provider 标识无效"))
		return
	}
	pluginOAuthTokenMu.Lock()
	pluginOAuthClearTokens(owner, provider)
	pluginOAuthTokenMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"provider": provider, "authorized": false})
}

func handleOAuthRefresh(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, ok := oauthOwnerOnly(w, r)
	if !ok {
		return
	}
	var in struct {
		Provider string `json:"provider"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	if !oauthProviderPattern.MatchString(provider) {
		writeErr(w, http.StatusBadRequest, errors.New("provider 标识无效"))
		return
	}
	if _, _, err := pluginOAuthAccessToken(owner, provider, true); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	_, _, expiresAt, account := pluginOAuthHasTokens(owner, provider)
	writeJSON(w, http.StatusOK, map[string]any{
		"provider": provider, "authorized": true, "account": account, "expiresAt": expiresAt,
	})
}

func handleOAuthProviders(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	owner, ok := oauthOwnerOnly(w, r)
	if !ok {
		return
	}
	oauthProvidersDiskMu.Lock()
	providers := loadOAuthProviders(owner)
	oauthProvidersDiskMu.Unlock()
	list := make([]map[string]any, 0, len(providers))
	for p, cfg := range providers {
		authorized, expired, expiresAt, account := pluginOAuthHasTokens(owner, p)
		list = append(list, map[string]any{
			"provider":   p,
			"name":       cfg.Name,
			"authorized": authorized,
			"expired":    expired,
			"account":    account,
			"expiresAt":  expiresAt,
			"scopes":     cfg.Scopes,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": list})
}
