package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestPluginIsolatedOrigin 校验每插件分到不同的 origin 端口，且 closePluginOrigin 能回收。
func TestPluginIsolatedOrigin(t *testing.T) {
	setupPluginTestEnv(t)

	oldAPI, oldTok, oldHandler := apiBase, apiToken, pluginServerHandler
	apiBase = "http://127.0.0.1:1"
	apiToken = "host-token"
	pluginServerHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	t.Cleanup(func() {
		apiBase, apiToken, pluginServerHandler = oldAPI, oldTok, oldHandler
		pluginOriginMu.Lock()
		for id, o := range pluginOrigins {
			_ = o.srv.Close()
			delete(pluginOrigins, id)
		}
		pluginOriginMu.Unlock()
	})

	a := pluginOriginBase("demo-a")
	b := pluginOriginBase("demo-b")
	if a == "" || b == "" {
		t.Fatalf("origin 为空: a=%q b=%q", a, b)
	}
	if a == apiBase || b == apiBase {
		t.Fatalf("插件 origin 不应回退到宿主地址: a=%q b=%q apiBase=%q", a, b, apiBase)
	}
	if a == b {
		t.Fatalf("两个插件拿到同一个 origin: %q", a)
	}
	// 同一插件重复调用应复用同一 origin
	if got := pluginOriginBase("demo-a"); got != a {
		t.Fatalf("重复调用应复用 origin: got %q want %q", got, a)
	}
	// 独立 origin 上确实有服务在监听
	resp, err := http.Get(a + "/plugins/demo-a/index.html")
	if err != nil {
		t.Fatalf("独立 origin 不可达: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("独立 origin 静态路由状态码 = %d, want 200", resp.StatusCode)
	}
	// 端口确实不同（不只是字符串不同）
	if strings.Contains(a, "127.0.0.1:1/") || strings.HasSuffix(a, ":1") {
		t.Fatalf("origin 地址异常: %q", a)
	}

	closePluginOrigin("demo-a")
	pluginOriginMu.Lock()
	_, still := pluginOrigins["demo-a"]
	_, keepB := pluginOrigins["demo-b"]
	pluginOriginMu.Unlock()
	if still {
		t.Fatal("closePluginOrigin 后 origin 仍在映射表里")
	}
	if !keepB {
		t.Fatal("关闭 demo-a 不应影响 demo-b 的 origin")
	}
	// 关闭后端口不再可连
	if _, err := http.Get(a + "/plugins/demo-a/index.html"); err == nil {
		t.Error("关闭后独立 origin 仍可访问")
	}
}

// TestPluginUpdateBannerJS 校验更新提示条脚本含关键元素与「点击才刷新」的语义。
func TestPluginUpdateBannerJS(t *testing.T) {
	js := pluginUpdateBannerJS()
	for _, want := range []string{"__kite_update_banner", "插件已更新", "立即刷新", "location.reload"} {
		if !strings.Contains(js, want) {
			t.Errorf("提示条脚本缺少 %q", want)
		}
	}
}

// TestGenericScopeGating 校验新通用能力 scope 遵循「未授权 403 / 已授权且声明放行 / 未声明仍 403」。
func TestGenericScopeGating(t *testing.T) {
	setupPluginTestEnv(t)

	writePluginFile(t, "gen-a", "plugin.json", []byte(`{
		"id":"gen-a","name":"Gen A","version":"0.1.0","description":"d","author":"t",
		"permissions":["clipboard"],"commands":[{"id":"open","title":"Gen A"}]
	}`))
	loadPlugins()
	tok := pluginToken("gen-a")
	mkReq := func(path string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, path, nil)
		r.Header.Set("X-Kite-Token", tok)
		return r
	}

	// 尚未授权：任何 API 都拒绝
	if err := authorizeAPI(mkReq("/api/clipboard")); err == nil {
		t.Error("未授权插件调用 /api/clipboard 应被拒绝")
	}

	// 授权剪贴板 scope 后：声明的放行，未声明的通知 / 管理接口仍拒绝
	if _, err := updateConfig(func(c *AppConfig) {
		if c.ApprovedPlugins == nil {
			c.ApprovedPlugins = map[string]string{}
		}
		c.ApprovedPlugins["gen-a"] = permissionSig([]string{"clipboard"})
	}); err != nil {
		t.Fatal(err)
	}
	if err := authorizeAPI(mkReq("/api/clipboard")); err != nil {
		t.Errorf("授权后声明过的 clipboard 应放行: %v", err)
	}
	if err := authorizeAPI(mkReq("/api/notification")); err == nil {
		t.Error("未声明 notification 的插件应被拒绝")
	}
	if err := authorizeAPI(mkReq("/api/shell/open-external")); err == nil {
		t.Error("未声明 shell 的插件应被拒绝")
	}
	if err := authorizeAPI(mkReq("/api/plugins")); err == nil {
		t.Error("插件 token 访问 /api/plugins 应被拒绝")
	}
}
