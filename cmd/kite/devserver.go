package main

import (
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
)

// runDevServer 是插件开发/自动化测试用的无界面模式（kite --serve）：
// 只启动插件 HTTP 服务、加载用户插件目录并保持运行，不创建窗口、不注册热键。
// 启动后会打印每个插件页面的完整地址（含各自 token），可直接在浏览器里打开调试或截图。
func runDevServer() {
	headlessMode = true
	initConfig()
	migrateConfigSecrets()
	initUsage()
	initPluginDir()
	bootstrapBundledPlugins()
	initStorageSubsystem()
	loadPlugins()
	startPluginServer()
	initCommandSubsystem()
	watchPlugins()

	fmt.Printf("KITE_DEV manager %s/manager/index.html#token=%s\n", apiBase, apiToken)
	pluginMu.RLock()
	ids := make([]string, 0, len(pluginList))
	for _, p := range pluginList {
		ids = append(ids, p.ID)
	}
	pluginMu.RUnlock()
	for _, id := range ids {
		// 每个插件打印独立来源（端口）的地址：在浏览器里打开可验证 localStorage 等按插件隔离
		origin := pluginOriginBase(id)
		if origin == "" {
			origin = apiBase
		}
		fmt.Printf("KITE_DEV plugin %s %s/plugins/%s/index.html#token=%s\n", id, origin, id, pluginToken(id))
		fmt.Printf("KITE_DEV consent %s %s/consent/index.html#plugin=%s&token=%s\n", id, apiBase, id, apiToken)
	}
	fmt.Printf("KITE_DEV settings %s/settings/index.html#token=%s\n", apiBase, apiToken)
	log.Printf("kite: dev server running on %s (Ctrl+C to stop)", apiBase)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
}
