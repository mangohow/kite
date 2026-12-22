package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// GitLab 插件后端：
//   - OAuth 服务定义（gitlab / glb 别名）由内置 GitLab 插件注册，配置读取插件设置或环境变量；
//   - /api/gitlab/projects：用插件专属 token + gitlab 权限查询 GitLab 项目（授权门控、过期清理）。
//
// 项目搜索命令 `glb` 由插件清单 registryCommands 声明，实际格式化由 GitLab 插件页面 JS 完成；
// 宿主只提供通用命令注册/解析/授权门控与这里的 GitLab 数据接口。

func init() {
	registerOAuthService("gitlab", gitlabOAuthService)
	registerOAuthService("glb", gitlabOAuthService)
}

func gitlabSettingString(settings map[string]any, key string) string {
	v, ok := settings[key]
	if !ok || v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

// gitlabOAuthService 读取 GitLab 插件设置（环境变量优先）构造 OAuth 服务定义。
func gitlabOAuthService() (*oauthService, error) {
	p := findPlugin("gitlab")
	if p == nil {
		return nil, errors.New("GitLab 插件未安装")
	}
	if pluginDisabled("gitlab") {
		return nil, errors.New("GitLab 插件已禁用")
	}
	if pluginIncompatible(*p) {
		return nil, errors.New("GitLab 插件与当前 Kite 版本不兼容")
	}
	if pluginConsentState(*p) != "approved" {
		return nil, errors.New("GitLab 插件尚未获得权限授权，请先打开插件授权")
	}
	settings := effectivePluginSettings(*p)

	base := strings.TrimSpace(os.Getenv("KITE_GITLAB_BASE_URL"))
	if base == "" {
		base = gitlabSettingString(settings, "baseUrl")
	}
	if base == "" {
		base = "https://gitlab.com"
	}
	base = strings.TrimRight(base, "/")
	if u, err := url.Parse(base); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("GitLab 地址无效：%q（需要 http:// 或 https:// 开头）", base)
	}

	clientID := strings.TrimSpace(os.Getenv("KITE_GITLAB_CLIENT_ID"))
	if clientID == "" {
		clientID = gitlabSettingString(settings, "clientId")
	}
	clientSecret := strings.TrimSpace(os.Getenv("KITE_GITLAB_CLIENT_SECRET"))
	if clientSecret == "" {
		clientSecret = gitlabSettingString(settings, "clientSecret")
	}
	scopes := strings.TrimSpace(os.Getenv("KITE_GITLAB_SCOPES"))
	if scopes == "" {
		scopes = gitlabSettingString(settings, "scopes")
	}
	if scopes == "" {
		scopes = "api read_user"
	}
	return &oauthService{
		Service:      "gitlab",
		Name:         "GitLab",
		BaseURL:      base,
		AuthorizeURL: base + "/oauth/authorize",
		TokenURL:     base + "/oauth/token",
		UserinfoURL:  base + "/api/v4/user",
		ClientID:     clientID,
		ClientSecret: clientSecret,
		Scopes:       scopes,
		ConfigHint:   "请在 GitLab 插件设置中填写 OAuth Client ID / Client Secret，或设置环境变量 KITE_GITLAB_CLIENT_ID / KITE_GITLAB_CLIENT_SECRET",
	}, nil
}

type gitlabProject struct {
	ID                int64  `json:"id"`
	PathWithNamespace string `json:"pathWithNamespace"`
	Description       string `json:"description"`
	WebURL            string `json:"webUrl"`
	StarCount         int    `json:"starCount"`
	LastActivityAt    string `json:"lastActivityAt,omitempty"`
	DefaultBranch     string `json:"defaultBranch,omitempty"`
}

func registerGitLabRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/gitlab/projects", handleGitLabProjects)
}

// handleGitLabProjects 供 GitLab 插件查询项目。
//
//	GET /api/gitlab/projects?q=关键词&limit=10
//	  q 为空时列出当前账号有权限访问的最近项目（membership=true）；
//	  未授权 / 令牌过期返回 401 + {error, authRequired:"gitlab", authExpired}。
func handleGitLabProjects(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	owner, err := pluginOwner(r)
	if err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	if owner == "" || !pluginIDValid(owner) {
		writeErr(w, http.StatusForbidden, errors.New("项目搜索接口仅限插件调用"))
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	limit := 10
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, nerr := strconv.Atoi(raw); nerr == nil {
			if n < 1 {
				n = 1
			}
			if n > 30 {
				n = 30
			}
			limit = n
		}
	}
	svc, err := oauthServiceFor("gitlab")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	token, err := oauthAccessToken("gitlab")
	if err != nil {
		expired := strings.Contains(err.Error(), "过期")
		msg := "尚未授权 GitLab，请先授权后再搜索"
		if expired {
			msg = "授权已过期，请重新授权 GitLab"
		}
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error": msg, "authRequired": "gitlab", "authExpired": expired,
		})
		return
	}
	params := url.Values{}
	if q != "" {
		params.Set("search", q)
	} else {
		params.Set("membership", "true")
	}
	params.Set("simple", "true")
	params.Set("per_page", strconv.Itoa(limit))
	params.Set("order_by", "last_activity_at")
	endpoint := svc.BaseURL + "/api/v4/projects?" + params.Encode()

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, endpoint, nil)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := oauthHTTPClient.Do(req)
	if err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("请求 GitLab 失败：%w", err))
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode == http.StatusUnauthorized {
		oauthClearTokens("gitlab")
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error": "授权已过期，请重新授权 GitLab", "authRequired": "gitlab", "authExpired": true,
		})
		return
	}
	if resp.StatusCode != http.StatusOK {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("GitLab 返回错误（%d）：%s", resp.StatusCode, truncateStr(strings.TrimSpace(string(body)), 200)))
		return
	}
	var raw []struct {
		ID                int64  `json:"id"`
		PathWithNamespace string `json:"path_with_namespace"`
		Description       string `json:"description"`
		WebURL            string `json:"web_url"`
		StarCount         int    `json:"star_count"`
		LastActivityAt    string `json:"last_activity_at"`
		DefaultBranch     string `json:"default_branch"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("解析 GitLab 响应失败：%w", err))
		return
	}
	projects := make([]gitlabProject, 0, len(raw))
	for _, p := range raw {
		if strings.TrimSpace(p.PathWithNamespace) == "" {
			continue
		}
		projects = append(projects, gitlabProject{
			ID: p.ID, PathWithNamespace: p.PathWithNamespace, Description: p.Description,
			WebURL: p.WebURL, StarCount: p.StarCount, LastActivityAt: p.LastActivityAt,
			DefaultBranch: p.DefaultBranch,
		})
		if len(projects) >= limit {
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "projects": projects})
}
