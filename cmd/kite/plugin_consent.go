package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

// 插件权限知情同意：
//   - 插件在 plugin.json 的 permissions 里声明需要的 API scope；
//   - 首次打开（或权限列表变化后）先弹出确认窗口，列出每条权限的用途；
//   - 用户允许后把 "插件 id → 权限签名" 写入 config.json 的 approvedPlugins；
//   - 未获允许（或已拒绝）的插件，其 token 调任何 /api/* 都会被拒绝（403）。
const consentDeny = "deny"

var (
	consentWinsMu sync.Mutex
	consentWins   = map[string]*mygo.Window{}
)

// permissionSig 生成权限集合的签名（去重、排序、逗号连接）。
func permissionSig(perms []string) string {
	if len(perms) == 0 {
		return ""
	}
	set := make(map[string]struct{}, len(perms))
	for _, p := range perms {
		p = strings.TrimSpace(p)
		if p != "" {
			set[p] = struct{}{}
		}
	}
	if len(set) == 0 {
		return ""
	}
	list := make([]string, 0, len(set))
	for p := range set {
		list = append(list, p)
	}
	sort.Strings(list)
	return strings.Join(list, ",")
}

// pluginConsentState 返回插件当前的授权状态：approved / pending / denied。
// 没有声明任何权限的插件直接视为 approved。
func pluginConsentState(p PluginManifest) string {
	sig := permissionSig(p.Permissions)
	if sig == "" {
		return "approved"
	}
	v := loadConfig().ApprovedPlugins[p.ID]
	switch v {
	case "":
		return "pending"
	case consentDeny:
		return "denied"
	default:
		if v == sig {
			return "approved"
		}
		return "pending" // 权限清单变化，需要重新确认
	}
}

type permScopeInfo struct {
	Scope string `json:"scope"`
	Title string `json:"title"`
	Desc  string `json:"desc"`
}

// permissionInfo 把 API scope 翻译成用户能看懂的权限说明。
func permissionInfo(scope string) permScopeInfo {
	switch scope {
	case "mysql":
		return permScopeInfo{scope, "MySQL 数据库", "使用你保存的连接访问 MySQL：浏览库表结构、执行任意 SQL（含增删改）"}
	case "redis":
		return permScopeInfo{scope, "Redis 数据库", "使用你保存的连接访问 Redis：浏览、写入与删除 Key，执行命令"}
	case "docker":
		return permScopeInfo{scope, "Docker 守护进程", "使用你保存的远程连接访问 Docker：查看与管理容器、镜像、数据卷、网络，并可执行容器内命令"}
	case "llm":
		return permScopeInfo{scope, "大模型接口", "通过宿主调用你在「设置 → 大模型」中配置的模型：发送提示词并读取回复。插件拿不到 API Key 与接口地址，也不能修改模型配置"}
	case "kv":
		return permScopeInfo{scope, "插件数据存储", "在本插件专属的存储空间中保存设置与偏好（其他插件无法读取）"}
	case "clipboard":
		return permScopeInfo{scope, "系统剪贴板", "读取与写入系统剪贴板文本（剪贴板里可能包含你复制的密码等敏感内容）"}
	case "notification":
		return permScopeInfo{scope, "系统通知", "向系统发送桌面通知，标题与正文由插件提供"}
	case "shell":
		return permScopeInfo{scope, "打开外部链接", "调用系统默认浏览器打开 http / https / mailto 链接"}
	case "dialog":
		return permScopeInfo{scope, "文件选择对话框", "弹出系统文件选择窗口，获取你主动选择的文件或目录路径"}
	case "storage":
		return permScopeInfo{scope, "插件私有存储", "在本插件独立的 SQLite 数据库与 data / tmp / cache 目录中保存键值、文档和文件（其他插件无法读取）"}
	case "schedule":
		return permScopeInfo{scope, "后台定时任务", "在宿主中注册定时 / 间隔 / 一次性任务；插件窗口关闭后宿主可按需拉起隐藏页面执行任务"}
	case "commands":
		return permScopeInfo{scope, "命令与结果列表", "向启动器的 > 命令系统注册命令，并在下拉列表展示匹配结果（图标 / 标题 / 小字 / 右侧按钮）；用户单击列表项、回车或点击按钮时收到动作回调"}
	case "auth":
		return permScopeInfo{scope, "第三方账号授权", "通过宿主 OAuth 流程连接第三方服务（如 GitLab）；令牌保存在宿主系统凭据中，插件拿不到原始令牌"}
	case "gitlab":
		return permScopeInfo{scope, "GitLab 集成", "使用 GitLab OAuth 授权访问你的 GitLab 账号：搜索并在浏览器中打开你有权限访问的项目"}
	case "files":
		return permScopeInfo{scope, "文件搜索", "使用宿主文件索引（Everything / es.exe / 配置目录）搜索本机文件与文件夹"}
	case "http":
		return permScopeInfo{scope, "外部 HTTP 请求", "以本机网络身份向任意 http / https 地址发起请求、读取流式响应与 SSE，并可把下载内容写入本插件数据目录"}
	case "websocket":
		return permScopeInfo{scope, "WebSocket 连接", "连接外部 ws / wss 服务并收发文本或二进制消息"}
	case "ssh":
		return permScopeInfo{scope, "SSH 远程连接", "用你提供的凭据连接远程主机：执行命令、打开终端、读写 SFTP 文件、建立端口转发；可能访问远程服务器上的任意文件与命令"}
	case "socket":
		return permScopeInfo{scope, "TCP / UDP 连接", "直接与远程主机建立 TCP / UDP / TLS 连接并收发原始数据"}
	case "agent":
		return permScopeInfo{scope, "AI Agent 与工具调用", "使用你配置的大模型进行多轮对话和自动工具调用；对话内容与工具结果会发送给模型提供方，模型可请求调用本插件声明的工具"}
	case "filesystem":
		return permScopeInfo{scope, "授权目录读写", "在你通过系统对话框选择的目录或文件范围内读写、列目录和监听变更（未选择的路径无法访问）"}
	case "oauth":
		return permScopeInfo{scope, "通用 OAuth 授权", "通过浏览器完成第三方 OAuth 2.0 / OIDC 授权，令牌由 Kite 加密保管并自动注入请求，插件拿不到原始令牌"}
	case "secrets":
		return permScopeInfo{scope, "插件加密凭据库", "在本插件专属的加密凭据库中保存与读取密钥、令牌等敏感值"}
	default:
		return permScopeInfo{scope, "接口 " + scope, "访问宿主提供的 /api/" + scope + " 接口"}
	}
}

func permissionInfos(perms []string) []permScopeInfo {
	sig := permissionSig(perms)
	out := make([]permScopeInfo, 0)
	if sig == "" {
		return out
	}
	for _, scope := range strings.Split(sig, ",") {
		out = append(out, permissionInfo(scope))
	}
	return out
}

func registerConsentRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/plugins/consent", handlePluginConsent)
}

// handlePluginConsent 只允许宿主 token 调用（管理页 / 授权确认页）。
//
//	GET  ?id=mysql                 → 插件信息、当前状态、权限说明
//	POST {id, approve, open}       → 记录允许 / 拒绝；允许且 open=true 时接着打开插件窗口
func handlePluginConsent(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		id := r.URL.Query().Get("id")
		p := findPlugin(id)
		if p == nil {
			writeErr(w, http.StatusNotFound, errors.New("插件不存在或已被卸载"))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"id":          p.ID,
			"name":        p.Name,
			"version":     p.Version,
			"author":      p.Author,
			"description": p.Description,
			"icon":        pluginIconDataURL(*p),
			"settings":    len(p.Settings) > 0,
			"state":       pluginConsentState(*p),
			"permissions": permissionInfos(p.Permissions),
			"dataDir":     fmt.Sprintf("plugin-data/%s", p.ID),
		})
	case http.MethodPost:
		var in struct {
			ID      string `json:"id"`
			Approve bool   `json:"approve"`
			Open    bool   `json:"open"`
		}
		if err := decodeBody(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		p := findPlugin(in.ID)
		if p == nil {
			writeErr(w, http.StatusNotFound, errors.New("插件不存在或已被卸载"))
			return
		}
		sig := permissionSig(p.Permissions)
		value := sig
		if !in.Approve {
			value = consentDeny
		}
		if _, err := updateConfig(func(c *AppConfig) {
			if c.ApprovedPlugins == nil {
				c.ApprovedPlugins = map[string]string{}
			}
			if value == "" {
				delete(c.ApprovedPlugins, p.ID)
			} else {
				c.ApprovedPlugins[p.ID] = value
			}
		}); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		closeConsentWindow(p.ID)
		if in.Approve && in.Open {
			openPluginWindow(p.ID)
		}
		state := "denied"
		if in.Approve {
			state = "approved"
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "state": state})
	default:
		writeErr(w, http.StatusMethodNotAllowed, errors.New("不支持的请求方法"))
	}
}

// openConsentWindow 打开（或聚焦）某个插件的权限确认窗口。
func openConsentWindow(p *PluginManifest) *mygo.Window {
	consentWinsMu.Lock()
	w := consentWins[p.ID]
	consentWinsMu.Unlock()
	if w != nil && !w.IsDestroyed() {
		w.Show()
		w.Focus()
		return w
	}
	if apiBase == "" || headlessMode {
		return nil
	}
	// token 放在 URL fragment 中：不会发送到服务器，也不会出现在 Referer 中。
	u := fmt.Sprintf("%s/consent/index.html#plugin=%s&token=%s&v=%d",
		apiBase, url.QueryEscape(p.ID), apiToken, time.Now().UnixMilli())
	w = mygo.NewWindow(mygo.WindowOptions{
		Title:           "授权 · " + p.Name,
		Width:           520,
		Height:          600,
		MinWidth:        460,
		MinHeight:       480,
		URL:             u,
		BackgroundColor: "light-dark(#f5f6f8, #14171c)",
	})
	applyWindowIcon(w)
	consentWinsMu.Lock()
	consentWins[p.ID] = w
	consentWinsMu.Unlock()
	w.OnClosed(func() {
		consentWinsMu.Lock()
		if consentWins[p.ID] == w {
			delete(consentWins, p.ID)
		}
		consentWinsMu.Unlock()
	})
	return w
}

func closeConsentWindow(id string) {
	consentWinsMu.Lock()
	w := consentWins[id]
	delete(consentWins, id)
	consentWinsMu.Unlock()
	if w != nil && !w.IsDestroyed() {
		w.Close()
	}
}

// openOrConsentPlugin 打开插件；若尚未授权则改为打开授权确认窗口。
// consent 返回 true 表示打开了授权窗口（插件尚未打开）。
func openOrConsentPlugin(id string) (p *PluginManifest, consent bool, errMsg string) {
	pl := findPlugin(id)
	if pl == nil {
		return nil, false, "插件不存在或已被卸载"
	}
	if pluginIncompatible(*pl) {
		return nil, false, fmt.Sprintf("%s 需要 Kite %s 及以上版本（当前 %s），请先升级 Kite", pl.Name, pl.MinAppVersion, appVersion)
	}
	if pluginDisabled(id) {
		return nil, false, "插件已被禁用，请在插件管理中启用"
	}
	if apiBase == "" {
		return nil, false, "插件服务未启动"
	}
	if pluginConsentState(*pl) != "approved" {
		openConsentWindow(pl)
		return pl, true, ""
	}
	w := openPluginWindow(id)
	if w == nil {
		return nil, false, "打开插件失败"
	}
	return w, false, ""
}
