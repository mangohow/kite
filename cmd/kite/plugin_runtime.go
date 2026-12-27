package main

import "net/http"

// registerRuntimeRoutes 注册 0.18+ 的通用运行时能力：
// 外部 HTTP/SSE、WebSocket/SSH 流通道、SSH/SFTP、Agent 会话与工具调用、Agent 全局设置。
func registerRuntimeRoutes(mux *http.ServeMux) {
	registerHTTPRuntimeRoutes(mux)
	registerSSHRoutes(mux)
	registerAgentRoutes(mux)
	registerStreamRoutes(mux)
}
