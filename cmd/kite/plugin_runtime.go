package main

import "net/http"

// registerRuntimeRoutes 注册 0.18+ 的通用运行时能力：
// 外部 HTTP/SSE、WebSocket/SSH 流通道、SSH/SFTP、Agent 会话与工具调用、Agent 全局设置、
// 加密凭据库（secrets）、授权目录读写（filesystem）、通用 OAuth 2.0 / OIDC（oauth）、
// 原始 TCP/UDP/TLS（socket）。插件不能启动本地子进程。
func registerRuntimeRoutes(mux *http.ServeMux) {
	registerHTTPRuntimeRoutes(mux)
	registerSSHRoutes(mux)
	registerAgentRoutes(mux)
	registerStreamRoutes(mux)
	registerSecretRoutes(mux)
	registerFSRoutes(mux)
	registerOAuthRoutes(mux)
}
