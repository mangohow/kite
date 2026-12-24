package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
)

// GitLab 能力后端（GitLab 集成作为权限 scope 暴露给插件，宿主不绑定任何插件 id）：
//   - OAuth 服务定义（gitlab / glb）：从已安装、已授权且声明 auth + gitlab 权限的插件读取设置
//     （环境变量优先），找不到时给出明确提示；
//   - /api/gitlab/projects：用插件专属 token + gitlab 权限查询 GitLab 项目（授权门控、过期清理）。
//
// 项目搜索命令 `glb` 由插件清单 registryCommands 声明，实际格式化由 GitLab 插件页面 JS 完成；
// 宿主只提供通用命令注册/解析/授权门控与这里的 GitLab 数据接口，插件可从插件市场独立安装。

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

// gitlabIntegrationPlugins 返回已安装的 GitLab 集成插件（同时声明 auth 与 gitlab 权限），
// 优先 id 恰为 "gitlab" 的插件，其余按 id 排序。宿主不硬编码具体插件 id：
// 从插件市场安装的 GitLab 插件、或社区 fork（自定义 id）都可以提供配置并接入。
func gitlabIntegrationPlugins() []PluginManifest {
	pluginMu.RLock()
	defer pluginMu.RUnlock()
	var out []PluginManifest
	has := func(p PluginManifest, scope string) bool {
		for _, x := range p.Permissions {
			if x == scope || x == "*" {
				return true
			}
		}
		return false
	}
	for _, p := range pluginList {
		if has(p, "auth") && has(p, "gitlab") {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].ID == "gitlab" {
			return true
		}
		if out[j].ID == "gitlab" {
			return false
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// gitlabOAuthService 读取 GitLab 集成插件的设置（环境变量优先）构造 OAuth 服务定义。
func gitlabOAuthService() (*oauthService, error) {
	candidates := gitlabIntegrationPlugins()
	if len(candidates) == 0 {
		return nil, errors.New("未安装 GitLab 插件（需要声明 auth 与 gitlab 权限的插件）")
	}
	var p *PluginManifest
	var reason string
	for i := range candidates {
		cand := candidates[i]
		if pluginDisabled(cand.ID) {
			reason = fmt.Sprintf("GitLab 插件 %s 已禁用", cand.ID)
			continue
		}
		if pluginIncompatible(cand) {
			reason = fmt.Sprintf("GitLab 插件 %s 与当前 Kite 版本不兼容", cand.ID)
			continue
		}
		if pluginConsentState(cand) != "approved" {
			reason = fmt.Sprintf("GitLab 插件 %s 尚未获得权限授权，请先打开插件授权", cand.ID)
			continue
		}
		p = &cand
		break
	}
	if p == nil {
		if reason == "" {
			reason = "GitLab 插件未安装"
		}
		return nil, errors.New(reason)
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
