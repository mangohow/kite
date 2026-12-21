package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// guardedHandler 复刻 startPluginServer 的包装：/api/* 先过 authorizeAPI（含授权闸门与 scope 校验）。
func guardedHandler(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if err := authorizeAPI(r); err != nil {
				writeErr(w, http.StatusForbidden, err)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func doHandlerJSON(t *testing.T, h http.Handler, method, path, token string, body any) (int, map[string]any) {
	t.Helper()
	var r *http.Request
	if body != nil {
		b, _ := json.Marshal(body)
		r = httptest.NewRequest(method, path, strings.NewReader(string(b)))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, path, nil)
	}
	if token != "" {
		r.Header.Set("X-Kite-Token", token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestLLMProfileCRUDAndSecret(t *testing.T) {
	setupPluginTestEnv(t)
	mux := http.NewServeMux()
	registerLLMRoutes(mux)
	host := apiToken

	// 新建（带 Key）
	code, out := doJSON(t, mux, http.MethodPost, "/api/llm/profiles", host, map[string]any{
		"name": "DeepSeek 对话", "baseUrl": "https://api.deepseek.com/v1", "model": "deepseek-chat", "apiKey": "sk-secret-1",
	})
	if code != 200 {
		t.Fatalf("create profile: %d %v", code, out)
	}
	prof := out["profile"].(map[string]any)
	id1, _ := prof["id"].(string)
	if id1 == "" || prof["hasKey"] != true {
		t.Fatalf("unexpected created profile: %v", prof)
	}
	if out["defaultId"] != id1 {
		t.Fatalf("first profile should become default: %v", out)
	}
	if list := out["profiles"].([]any); len(list) != 1 {
		t.Fatalf("profiles len = %d", len(list))
	}

	// 列表不回显 Key，且配置文件里不能是明文
	r := httptest.NewRequest(http.MethodGet, "/api/llm/profiles", nil)
	r.Header.Set("X-Kite-Token", host)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	body := w.Body.String()
	if code != 200 || strings.Contains(body, "sk-secret-1") || !strings.Contains(body, `"hasKey":true`) {
		t.Fatalf("GET profiles leaks key or wrong body: %d %s", w.Code, body)
	}
	raw, _ := os.ReadFile(cfgPath)
	if strings.Contains(string(raw), "sk-secret-1") {
		t.Fatalf("api key stored in plaintext: %s", raw)
	}
	if !strings.Contains(string(raw), `"llmProfiles"`) {
		t.Fatalf("profiles not persisted: %s", raw)
	}

	// 新建第二个（无 Key，本地免鉴权模型）
	code, out = doJSON(t, mux, http.MethodPost, "/api/llm/profiles", host, map[string]any{
		"name": "本地 Ollama", "baseUrl": "http://127.0.0.1:11434/v1", "model": "qwen2.5",
	})
	if code != 200 {
		t.Fatalf("create second: %d %v", code, out)
	}
	id2 := out["profile"].(map[string]any)["id"].(string)
	if id2 == id1 || out["profile"].(map[string]any)["hasKey"] != false {
		t.Fatalf("second profile weird: %v", out)
	}
	if out["defaultId"] != id1 {
		t.Fatalf("default should stay %s, got %v", id1, out["defaultId"])
	}

	// 更新：留空 Key 保持原值
	code, out = doJSON(t, mux, http.MethodPost, "/api/llm/profiles", host, map[string]any{
		"id": id1, "name": "DeepSeek V3", "baseUrl": "https://api.deepseek.com/v1", "model": "deepseek-reasoner", "apiKey": "",
	})
	if code != 200 {
		t.Fatalf("update: %d %v", code, out)
	}
	up := out["profile"].(map[string]any)
	if up["hasKey"] != true || up["name"] != "DeepSeek V3" || up["model"] != "deepseek-reasoner" {
		t.Fatalf("blank key should keep existing: %v", up)
	}
	if got := findProfileForTest(t, id1); got.APIKey != "sk-secret-1" || got.Model != "deepseek-reasoner" {
		t.Fatalf("stored profile = %+v", got)
	}

	// 更新 Key 后旧 Key 不再落盘
	code, out = doJSON(t, mux, http.MethodPost, "/api/llm/profiles", host, map[string]any{
		"id": id1, "name": "DeepSeek V3", "baseUrl": "https://api.deepseek.com/v1", "model": "deepseek-reasoner", "apiKey": "sk-secret-2",
	})
	if code != 200 {
		t.Fatalf("update key: %d %v", code, out)
	}
	raw, _ = os.ReadFile(cfgPath)
	if strings.Contains(string(raw), "sk-secret-1") || strings.Contains(string(raw), "sk-secret-2") {
		t.Fatalf("plaintext key in config: %s", raw)
	}
	if got := findProfileForTest(t, id1); got.APIKey != "sk-secret-2" {
		t.Fatalf("key not updated: %+v", got)
	}

	// clearKey 清除
	code, out = doJSON(t, mux, http.MethodPost, "/api/llm/profiles", host, map[string]any{
		"id": id1, "name": "DeepSeek V3", "baseUrl": "https://api.deepseek.com/v1", "model": "deepseek-reasoner", "clearKey": true,
	})
	if code != 200 || out["profile"].(map[string]any)["hasKey"] != false || findProfileForTest(t, id1).APIKey != "" {
		t.Fatalf("clearKey failed: %d %v", code, out)
	}

	// 设为默认 → 删除默认后自动切到剩余模型
	code, out = doJSON(t, mux, http.MethodPost, "/api/llm/default", host, map[string]any{"id": id2})
	if code != 200 || out["defaultId"] != id2 || loadConfig().DefaultLLMID != id2 {
		t.Fatalf("set default: %d %v", code, out)
	}
	code, out = doJSON(t, mux, http.MethodDelete, "/api/llm/profiles?id="+id2, host, nil)
	if code != 200 {
		t.Fatalf("delete: %d %v", code, out)
	}
	if len(out["profiles"].([]any)) != 1 || out["defaultId"] != id1 {
		t.Fatalf("after delete default should fall back to %s: %v", id1, out)
	}

	// 校验错误
	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"bad url", map[string]any{"name": "x", "baseUrl": "api.deepseek.com", "model": "m"}},
		{"ftp url", map[string]any{"name": "x", "baseUrl": "ftp://x/v1", "model": "m"}},
		{"no name", map[string]any{"name": " ", "baseUrl": "https://a/v1", "model": "m"}},
		{"no model", map[string]any{"name": "x", "baseUrl": "https://a/v1", "model": ""}},
		{"unknown id", map[string]any{"id": "llm-nope", "name": "x", "baseUrl": "https://a/v1", "model": "m"}},
	} {
		if code, _ := doJSON(t, mux, http.MethodPost, "/api/llm/profiles", host, tc.body); code != 400 {
			t.Errorf("%s: code = %d, want 400", tc.name, code)
		}
	}
	if code, _ := doJSON(t, mux, http.MethodDelete, "/api/llm/profiles?id=llm-nope", host, nil); code != 400 {
		t.Errorf("delete unknown: code = %d, want 400", code)
	}
	if code, _ := doJSON(t, mux, http.MethodPost, "/api/llm/default", host, map[string]any{"id": "llm-nope"}); code != 400 {
		t.Errorf("default unknown: code = %d, want 400", code)
	}
}

func findProfileForTest(t *testing.T, id string) LLMProfile {
	t.Helper()
	for _, p := range loadConfig().LLMProfiles {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("profile %s not found", id)
	return LLMProfile{}
}

// TestLLMChatPluginFlow 验证插件通过宿主接口调用大模型：
// 只能列模型与对话、拿不到 Key / BaseURL、不能改配置；未声明权限或未授权时 403。
func TestLLMChatPluginFlow(t *testing.T) {
	setupPluginTestEnv(t)

	var gotAuth, gotPath, gotBody, gotMethod string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotAuth = r.Method, r.URL.Path, r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"SELECT 1"}}],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`)
	}))
	defer srv.Close()

	writePluginFile(t, "llm-user", "plugin.json", []byte(`{
		"id":"llm-user","name":"LLM User","version":"0.1.0","description":"d","author":"t",
		"permissions":["llm"],"commands":[{"id":"open","title":"LLM User"}]
	}`))
	writePluginFile(t, "no-llm", "plugin.json", []byte(`{
		"id":"no-llm","name":"No LLM","version":"0.1.0","description":"d","author":"t",
		"permissions":["clipboard"],"commands":[{"id":"open","title":"No LLM"}]
	}`))
	loadPlugins()

	mux := http.NewServeMux()
	registerLLMRoutes(mux)
	host := apiToken

	// 两个模型：带 Key 的远程模型 + 无 Key 的本地模型
	code, out := doJSON(t, mux, http.MethodPost, "/api/llm/profiles", host, map[string]any{
		"name": "Mock 远程", "baseUrl": srv.URL + "/v1", "model": "mock-model", "apiKey": "sk-plugin-secret",
	})
	if code != 200 {
		t.Fatalf("create profile: %d %v", code, out)
	}
	id1 := out["profile"].(map[string]any)["id"].(string)
	code, out = doJSON(t, mux, http.MethodPost, "/api/llm/profiles", host, map[string]any{
		"name": "本地模型", "baseUrl": srv.URL + "/v1", "model": "local-model",
	})
	if code != 200 {
		t.Fatalf("create local profile: %d %v", code, out)
	}
	id2 := out["profile"].(map[string]any)["id"].(string)

	// 授权两个插件：llm-user 声明了 llm，no-llm 未声明
	if _, err := updateConfig(func(c *AppConfig) {
		if c.ApprovedPlugins == nil {
			c.ApprovedPlugins = map[string]string{}
		}
		c.ApprovedPlugins["llm-user"] = permissionSig([]string{"llm"})
		c.ApprovedPlugins["no-llm"] = permissionSig([]string{"clipboard"})
	}); err != nil {
		t.Fatal(err)
	}

	h := guardedHandler(mux)
	llmTok := pluginTokens["llm-user"]
	noLLMTok := pluginTokens["no-llm"]

	// 1) 列模型：插件能拿到 id / name / model / default，但不包含 BaseURL 与 Key
	code, out = doHandlerJSON(t, h, http.MethodGet, "/api/llm/models", llmTok, nil)
	if code != 200 {
		t.Fatalf("models: %d %v", code, out)
	}
	models := out["models"].([]any)
	if len(models) != 2 || out["defaultId"] != id1 {
		t.Fatalf("models payload: %v", out)
	}
	rawOut, _ := json.Marshal(out)
	if strings.Contains(string(rawOut), "sk-plugin-secret") || strings.Contains(string(rawOut), srv.URL) {
		t.Fatalf("models leaks secret/baseUrl: %s", rawOut)
	}
	first := models[0].(map[string]any)
	if first["id"] != id1 || first["model"] != "mock-model" || first["default"] != true {
		t.Fatalf("first model view: %v", first)
	}

	// 2) 对话：prompt + system，默认模型；Key 只在宿主发往上游的 Authorization 头里
	code, out = doHandlerJSON(t, h, http.MethodPost, "/api/llm/chat", llmTok, map[string]any{
		"prompt": "你好", "system": "简洁回答",
	})
	if code != 200 || out["content"] != "SELECT 1" || out["model"] != "mock-model" || out["profileId"] != id1 {
		t.Fatalf("chat: %d %v", code, out)
	}
	if gotMethod != http.MethodPost || gotPath != "/v1/chat/completions" || gotAuth != "Bearer sk-plugin-secret" {
		t.Fatalf("upstream request: %s %s auth=%q", gotMethod, gotPath, gotAuth)
	}
	for _, want := range []string{"你好", "简洁回答", "mock-model"} {
		if !strings.Contains(gotBody, want) {
			t.Errorf("upstream body missing %q: %s", want, gotBody)
		}
	}
	chatResp, _ := json.Marshal(out)
	if strings.Contains(string(chatResp), "sk-plugin-secret") || strings.Contains(string(chatResp), srv.URL) {
		t.Fatalf("chat response leaks secret: %s", chatResp)
	}
	if usage, ok := out["usage"].(map[string]any); !ok || usage["total_tokens"] != float64(5) {
		t.Fatalf("usage not passed through: %v", out["usage"])
	}

	// 3) 指定模型 + messages：无 Key 模型不带 Authorization 头
	code, out = doHandlerJSON(t, h, http.MethodPost, "/api/llm/chat", llmTok, map[string]any{
		"model": id2,
		"messages": []map[string]string{
			{"role": "user", "content": "one"},
			{"role": "assistant", "content": "two"},
			{"role": "user", "content": "three"},
		},
		"temperature": 0.2, "maxTokens": 128,
	})
	if code != 200 || out["model"] != "local-model" || out["profileId"] != id2 {
		t.Fatalf("chat with model id: %d %v", code, out)
	}
	if gotAuth != "" {
		t.Fatalf("keyless model should not send Authorization, got %q", gotAuth)
	}
	for _, want := range []string{`"role":"assistant"`, `"content":"three"`, `"max_tokens":128`, `"temperature":0.2`} {
		if !strings.Contains(gotBody, want) {
			t.Errorf("upstream body missing %q: %s", want, gotBody)
		}
	}

	// 4) 参数校验
	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"empty", map[string]any{}},
		{"bad model", map[string]any{"prompt": "hi", "model": "llm-nope"}},
		{"bad role", map[string]any{"messages": []map[string]string{{"role": "tool", "content": "x"}}}},
		{"empty content", map[string]any{"messages": []map[string]string{{"role": "user", "content": " "}}}},
		{"bad temperature", map[string]any{"prompt": "hi", "temperature": 5}},
		{"bad maxTokens", map[string]any{"prompt": "hi", "maxTokens": 99999}},
	} {
		if code, _ := doHandlerJSON(t, h, http.MethodPost, "/api/llm/chat", llmTok, tc.body); code != 400 {
			t.Errorf("%s: code = %d, want 400", tc.name, code)
		}
	}

	// 5) 权限：插件不能访问模型管理接口；未声明 llm 的插件不能调用 chat / models
	for _, tc := range []struct {
		method, path, token string
		body                any
	}{
		{http.MethodGet, "/api/llm/profiles", llmTok, nil},
		{http.MethodPost, "/api/llm/profiles", llmTok, map[string]any{"name": "x", "baseUrl": "https://a/v1", "model": "m"}},
		{http.MethodPost, "/api/llm/default", llmTok, map[string]any{"id": id1}},
		{http.MethodPost, "/api/llm/test", llmTok, map[string]any{"id": id1}},
		{http.MethodPost, "/api/llm/chat", noLLMTok, map[string]any{"prompt": "hi"}},
		{http.MethodGet, "/api/llm/models", noLLMTok, nil},
	} {
		if code, out := doHandlerJSON(t, h, tc.method, tc.path, tc.token, tc.body); code != http.StatusForbidden {
			t.Errorf("%s %s token=%s: code = %d, want 403 (%v)", tc.method, tc.path, tc.token, code, out)
		}
	}

	// 6) 未授权（pending）即使用声明了 llm 也被拒
	if _, err := updateConfig(func(c *AppConfig) { delete(c.ApprovedPlugins, "llm-user") }); err != nil {
		t.Fatal(err)
	}
	if code, _ := doHandlerJSON(t, h, http.MethodPost, "/api/llm/chat", llmTok, map[string]any{"prompt": "hi"}); code != http.StatusForbidden {
		t.Errorf("pending plugin chat code = %d, want 403", code)
	}
}

func TestLLMTestEndpoint(t *testing.T) {
	setupPluginTestEnv(t)
	var gotAuth, gotModel string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		var in struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(b, &in)
		gotModel = in.Model
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"pong"}}]}`)
	}))
	defer srv.Close()

	mux := http.NewServeMux()
	registerLLMRoutes(mux)
	host := apiToken

	code, out := doJSON(t, mux, http.MethodPost, "/api/llm/profiles", host, map[string]any{
		"name": "Mock", "baseUrl": srv.URL + "/v1", "model": "saved-model", "apiKey": "sk-test-key",
	})
	if code != 200 {
		t.Fatalf("create: %d %v", code, out)
	}
	id := out["profile"].(map[string]any)["id"].(string)

	// 测试已保存的模型（用保存的 Key）
	code, out = doJSON(t, mux, http.MethodPost, "/api/llm/test", host, map[string]any{"id": id})
	if code != 200 || out["ok"] != true || out["reply"] != "pong" || out["model"] != "saved-model" {
		t.Fatalf("test saved: %d %v", code, out)
	}
	if gotAuth != "Bearer sk-test-key" || gotModel != "saved-model" {
		t.Fatalf("upstream auth=%q model=%q", gotAuth, gotModel)
	}
	// 用表单未保存的值覆盖测试
	code, _ = doJSON(t, mux, http.MethodPost, "/api/llm/test", host, map[string]any{
		"baseUrl": srv.URL + "/v1", "model": "form-model", "apiKey": "sk-form",
	})
	if code != 200 || gotAuth != "Bearer sk-form" || gotModel != "form-model" {
		t.Fatalf("test form: code=%d auth=%q model=%q", code, gotAuth, gotModel)
	}
	// 缺少地址 / 模型 → 400
	if code, _ := doJSON(t, mux, http.MethodPost, "/api/llm/test", host, map[string]any{"model": "m"}); code != 400 {
		t.Errorf("missing url code=%d, want 400", code)
	}
	// 上游返回错误 → 400 且带错误信息
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"invalid api key"}}`)
	}))
	defer bad.Close()
	code, out = doJSON(t, mux, http.MethodPost, "/api/llm/test", host, map[string]any{
		"baseUrl": bad.URL + "/v1", "model": "m", "apiKey": "sk-bad",
	})
	if code != 400 || !strings.Contains(out["error"].(string), "invalid api key") {
		t.Errorf("upstream error: %d %v", code, out)
	}
}

// TestLLMLegacyMigration 校验旧版单模型配置（llm 字段，明文密钥）启动时迁移为多模型列表并加密。
func TestLLMLegacyMigration(t *testing.T) {
	setupPluginTestEnv(t)
	legacy := `{"llm":{"baseUrl":"https://legacy.example/v1","apiKey":"sk-legacy-plain","model":"legacy-model"}}`
	if err := os.WriteFile(cfgPath, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	migrateConfigSecrets()

	cfg := loadConfig()
	if len(cfg.LLMProfiles) != 1 {
		t.Fatalf("profiles = %+v", cfg.LLMProfiles)
	}
	p := cfg.LLMProfiles[0]
	if p.ID != "default" || p.Name == "" || p.BaseURL != "https://legacy.example/v1" || p.Model != "legacy-model" || p.APIKey != "sk-legacy-plain" {
		t.Fatalf("migrated profile = %+v", p)
	}
	if cfg.DefaultLLMID != "default" {
		t.Fatalf("default = %q", cfg.DefaultLLMID)
	}
	if legacyLLMConfigured(cfg.LLM) {
		t.Fatalf("legacy llm should be cleared after migration: %+v", cfg.LLM)
	}
	raw, _ := os.ReadFile(cfgPath)
	if strings.Contains(string(raw), "sk-legacy-plain") {
		t.Fatalf("migrated key still plaintext: %s", raw)
	}
	if !strings.Contains(string(raw), `"llmProfiles"`) {
		t.Fatalf("migrated profiles missing: %s", raw)
	}
	got, err := resolveLLMProfile("")
	if err != nil || got.ID != "default" || got.APIKey != "sk-legacy-plain" {
		t.Fatalf("resolve default after migration: %+v %v", got, err)
	}
	// 幂等：再次迁移不改变内容
	migrateConfigSecrets()
	if len(loadConfig().LLMProfiles) != 1 {
		t.Fatalf("migration not idempotent: %+v", loadConfig().LLMProfiles)
	}
}
