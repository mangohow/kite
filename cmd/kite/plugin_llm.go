package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// ---------- 宿主「大模型管理」与插件调用 ----------
//
// 配置保存在 config.json 的 llmProfiles[]：每个模型独立 BaseURL / API Key / 模型名，Key 加密落盘，
// defaultLlmId 指定默认模型。任何接口都不回显 Key，插件只能通过宿主接口调用模型，拿不到 Key。
//
// 宿主设置页（仅宿主 token，且插件 token 一律 403）：
//
//	GET    /api/llm/profiles          模型列表（含 hasKey）+ defaultId
//	POST   /api/llm/profiles          新建 / 更新模型（apiKey 留空保持原值，clearKey 清除）
//	DELETE /api/llm/profiles?id=      删除模型（默认模型被删时自动切到剩余第一个）
//	POST   /api/llm/default           {id} 设为默认
//	POST   /api/llm/test              测试连通性（已保存的 id，或直接给 baseUrl / model / apiKey）
//
// 插件可调用（需声明 llm 权限并通过授权；不会返回 BaseURL / API Key）：
//
//	GET    /api/llm/models            可用模型列表（id / name / model / default）
//	POST   /api/llm/chat              对话补全（messages 或 prompt + system）

const llmTestPrompt = "ping（只回复 pong）"

var llmIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,40}$`)

func registerLLMRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/llm/profiles", handleLLMProfiles)
	mux.HandleFunc("/api/llm/default", handleLLMDefault)
	mux.HandleFunc("/api/llm/test", handleLLMTest)
	mux.HandleFunc("/api/llm/models", handleLLMModels)
	mux.HandleFunc("/api/llm/chat", handleLLMChat)
}

// requireHostToken 只允许宿主页面（设置页 / 管理页）调用；插件 token 一律 403。
func requireHostToken(w http.ResponseWriter, r *http.Request) bool {
	owner, err := pluginOwner(r)
	if err != nil || owner != "" {
		writeErr(w, http.StatusForbidden, errors.New("该接口仅限 Kite 设置页调用"))
		return false
	}
	return true
}

// legacyLLMConfigured 报告旧版单模型配置是否有内容。
func legacyLLMConfigured(c LLMConfig) bool {
	return strings.TrimSpace(c.BaseURL) != "" || strings.TrimSpace(c.Model) != "" || strings.TrimSpace(c.APIKey) != ""
}

// ensureLLMProfiles 把旧版单模型配置迁移为多模型列表中的默认项（返回是否有改动）。
func ensureLLMProfiles(c *AppConfig) bool {
	if len(c.LLMProfiles) > 0 || !legacyLLMConfigured(c.LLM) {
		return false
	}
	const id = "default"
	c.LLMProfiles = []LLMProfile{{
		ID:      id,
		Name:    "默认模型",
		BaseURL: strings.TrimSpace(c.LLM.BaseURL),
		APIKey:  strings.TrimSpace(c.LLM.APIKey),
		Model:   strings.TrimSpace(c.LLM.Model),
	}}
	if strings.TrimSpace(c.DefaultLLMID) == "" {
		c.DefaultLLMID = id
	}
	c.LLM = LLMConfig{}
	return true
}

// configuredLLMProfiles 返回当前生效的模型列表（未迁移的旧版配置以一条虚拟模型参与解析）。
func configuredLLMProfiles(c AppConfig) []LLMProfile {
	if len(c.LLMProfiles) > 0 {
		return c.LLMProfiles
	}
	if legacyLLMConfigured(c.LLM) {
		return []LLMProfile{{
			ID:      "default",
			Name:    "默认模型",
			BaseURL: c.LLM.BaseURL,
			APIKey:  c.LLM.APIKey,
			Model:   c.LLM.Model,
		}}
	}
	return nil
}

// effectiveLLMDefault 返回实际生效的默认模型 id：显式默认不存在时回退到第一条。
func effectiveLLMDefault(def string, list []LLMProfile) string {
	if len(list) == 0 {
		return ""
	}
	def = strings.TrimSpace(def)
	for _, p := range list {
		if p.ID == def {
			return def
		}
	}
	return list[0].ID
}

// llmProfileView 是宿主设置页可见的模型视图：永不回显 API Key，只告知是否已保存。
func llmProfileView(p LLMProfile) map[string]any {
	return map[string]any{
		"id":      p.ID,
		"name":    p.Name,
		"baseUrl": p.BaseURL,
		"model":   p.Model,
		"hasKey":  strings.TrimSpace(p.APIKey) != "",
	}
}

// llmStatePayload 返回模型列表（含默认标记）与默认模型 id。
func llmStatePayload() map[string]any {
	cfg := loadConfig()
	list := configuredLLMProfiles(cfg)
	def := effectiveLLMDefault(cfg.DefaultLLMID, list)
	views := make([]map[string]any, 0, len(list))
	for _, p := range list {
		v := llmProfileView(p)
		if p.ID == def {
			v["default"] = true
		}
		views = append(views, v)
	}
	return map[string]any{"profiles": views, "defaultId": def}
}

// resolveLLMProfile 按 id 取模型配置（空 id 取默认模型）；找不到或配置不完整时返回可读错误。
func resolveLLMProfile(id string) (LLMProfile, error) {
	cfg := loadConfig()
	list := configuredLLMProfiles(cfg)
	if len(list) == 0 {
		return LLMProfile{}, errors.New("尚未配置大模型：请在 Kite「设置 → 大模型」中添加")
	}
	want := strings.TrimSpace(id)
	if want == "" {
		want = effectiveLLMDefault(cfg.DefaultLLMID, list)
	}
	for _, p := range list {
		if p.ID != want {
			continue
		}
		if strings.TrimSpace(p.BaseURL) == "" || strings.TrimSpace(p.Model) == "" {
			return LLMProfile{}, fmt.Errorf("大模型「%s」配置不完整（缺少接口地址或模型名），请在 Kite「设置 → 大模型」中补全", p.Name)
		}
		return p, nil
	}
	return LLMProfile{}, fmt.Errorf("找不到大模型：%s", id)
}

func validLLMBaseURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

func newLLMProfileID(existing []LLMProfile) string {
	for i := 0; i < 32; i++ {
		id := "llm-" + randomHex(3)
		used := false
		for _, p := range existing {
			if p.ID == id {
				used = true
				break
			}
		}
		if !used {
			return id
		}
	}
	return "llm-" + randomHex(8)
}

// upsertLLMProfile 新建（id 为空）或更新一个模型配置。
func upsertLLMProfile(id, name, baseURL, model, apiKey string, clearKey bool) (LLMProfile, map[string]any, error) {
	id = strings.TrimSpace(id)
	name = strings.TrimSpace(name)
	baseURL = strings.TrimSpace(baseURL)
	model = strings.TrimSpace(model)
	apiKey = strings.TrimSpace(apiKey)

	if name == "" {
		return LLMProfile{}, nil, errors.New("请填写模型名称（方便在列表中区分）")
	}
	if utf8.RuneCountInString(name) > 40 {
		return LLMProfile{}, nil, errors.New("模型名称过长（最多 40 字）")
	}
	if !validLLMBaseURL(baseURL) {
		return LLMProfile{}, nil, errors.New("接口地址需要是 http:// 或 https:// 开头的完整地址，例如 https://api.deepseek.com/v1")
	}
	if model == "" {
		return LLMProfile{}, nil, errors.New("请填写模型名，例如 deepseek-chat")
	}
	if utf8.RuneCountInString(model) > 100 {
		return LLMProfile{}, nil, errors.New("模型名过长（最多 100 字）")
	}
	if len(apiKey) > 4096 {
		return LLMProfile{}, nil, errors.New("API Key 过长")
	}
	if id != "" && !llmIDPattern.MatchString(id) {
		return LLMProfile{}, nil, errors.New("无效的模型 id（只能是小写字母、数字、下划线和连字符）")
	}

	var saved LLMProfile
	var outErr error
	if _, err := updateConfig(func(c *AppConfig) {
		ensureLLMProfiles(c)
		if id == "" {
			id = newLLMProfileID(c.LLMProfiles)
			p := LLMProfile{ID: id, Name: name, BaseURL: baseURL, Model: model}
			if !clearKey {
				p.APIKey = apiKey
			}
			c.LLMProfiles = append(c.LLMProfiles, p)
			saved = p
		} else {
			idx := -1
			for i := range c.LLMProfiles {
				if c.LLMProfiles[i].ID == id {
					idx = i
					break
				}
			}
			if idx < 0 {
				outErr = fmt.Errorf("找不到大模型：%s", id)
				return
			}
			p := &c.LLMProfiles[idx]
			p.Name, p.BaseURL, p.Model = name, baseURL, model
			if clearKey {
				p.APIKey = ""
			} else if apiKey != "" {
				// 留空表示保持已保存的 Key 不变
				p.APIKey = apiKey
			}
			saved = *p
		}
		if strings.TrimSpace(c.DefaultLLMID) == "" {
			c.DefaultLLMID = saved.ID
		}
	}); err != nil {
		return LLMProfile{}, nil, err
	}
	if outErr != nil {
		return LLMProfile{}, nil, outErr
	}
	return saved, llmStatePayload(), nil
}

func deleteLLMProfile(id string) (map[string]any, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, errors.New("缺少要删除的模型 id")
	}
	var outErr error
	if _, err := updateConfig(func(c *AppConfig) {
		ensureLLMProfiles(c)
		idx := -1
		for i := range c.LLMProfiles {
			if c.LLMProfiles[i].ID == id {
				idx = i
				break
			}
		}
		if idx < 0 {
			outErr = fmt.Errorf("找不到大模型：%s", id)
			return
		}
		c.LLMProfiles = append(c.LLMProfiles[:idx], c.LLMProfiles[idx+1:]...)
		if c.DefaultLLMID == id {
			c.DefaultLLMID = ""
			if len(c.LLMProfiles) > 0 {
				c.DefaultLLMID = c.LLMProfiles[0].ID
			}
		}
	}); err != nil {
		return nil, err
	}
	if outErr != nil {
		return nil, outErr
	}
	return llmStatePayload(), nil
}

func setDefaultLLMProfile(id string) (map[string]any, error) {
	id = strings.TrimSpace(id)
	var outErr error
	if _, err := updateConfig(func(c *AppConfig) {
		ensureLLMProfiles(c)
		if id == "" {
			c.DefaultLLMID = ""
			return
		}
		for _, p := range c.LLMProfiles {
			if p.ID == id {
				c.DefaultLLMID = id
				return
			}
		}
		outErr = fmt.Errorf("找不到大模型：%s", id)
	}); err != nil {
		return nil, err
	}
	if outErr != nil {
		return nil, outErr
	}
	return llmStatePayload(), nil
}

func handleLLMProfiles(w http.ResponseWriter, r *http.Request) {
	if !requireHostToken(w, r) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, llmStatePayload())
	case http.MethodPost:
		var in struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			BaseURL  string `json:"baseUrl"`
			Model    string `json:"model"`
			APIKey   string `json:"apiKey"`
			ClearKey bool   `json:"clearKey"`
		}
		if err := decodeBody(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		saved, state, err := upsertLLMProfile(in.ID, in.Name, in.BaseURL, in.Model, in.APIKey, in.ClearKey)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		state["profile"] = llmProfileView(saved)
		writeJSON(w, http.StatusOK, state)
	case http.MethodDelete:
		state, err := deleteLLMProfile(r.URL.Query().Get("id"))
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, state)
	default:
		writeErr(w, http.StatusMethodNotAllowed, errors.New("不支持的请求方法"))
	}
}

func handleLLMDefault(w http.ResponseWriter, r *http.Request) {
	if !requireHostToken(w, r) {
		return
	}
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	state, err := setDefaultLLMProfile(in.ID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

// respondTest 选取要测试的模型配置：优先按已保存的 id（可用表单未保存的值覆盖），否则直接用表单值。
func resolveTestLLMProfile(id, baseURL, model, apiKey string) (LLMProfile, error) {
	id = strings.TrimSpace(id)
	baseURL = strings.TrimSpace(baseURL)
	model = strings.TrimSpace(model)
	apiKey = strings.TrimSpace(apiKey)

	var p LLMProfile
	if id != "" {
		cfg := loadConfig()
		found := false
		for _, it := range configuredLLMProfiles(cfg) {
			if it.ID == id {
				p = it
				found = true
				break
			}
		}
		if !found {
			return LLMProfile{}, fmt.Errorf("找不到大模型：%s", id)
		}
		if baseURL != "" {
			p.BaseURL = baseURL
		}
		if model != "" {
			p.Model = model
		}
		if apiKey != "" {
			p.APIKey = apiKey
		}
	} else {
		p = LLMProfile{Name: "测试", BaseURL: baseURL, Model: model, APIKey: apiKey}
	}
	if !validLLMBaseURL(p.BaseURL) {
		return LLMProfile{}, errors.New("接口地址需要是 http:// 或 https:// 开头的完整地址")
	}
	if strings.TrimSpace(p.Model) == "" {
		return LLMProfile{}, errors.New("请填写模型名")
	}
	return p, nil
}

func handleLLMTest(w http.ResponseWriter, r *http.Request) {
	if !requireHostToken(w, r) {
		return
	}
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var in struct {
		ID      string `json:"id"`
		BaseURL string `json:"baseUrl"`
		Model   string `json:"model"`
		APIKey  string `json:"apiKey"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	p, err := resolveTestLLMProfile(in.ID, in.BaseURL, in.Model, in.APIKey)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	start := time.Now()
	reply, _, err := chatCompletionMessages(p, []chatMessage{{Role: "user", Content: llmTestPrompt}}, 0, 24, 25*time.Second)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"model":     p.Model,
		"reply":     truncateStr(strings.TrimSpace(reply), 80),
		"latencyMs": time.Since(start).Milliseconds(),
	})
}

// handleLLMModels 给插件（或宿主）列出可用模型：只返回 id / 名称 / 模型名，不返回 BaseURL 与 Key。
func handleLLMModels(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	cfg := loadConfig()
	list := configuredLLMProfiles(cfg)
	def := effectiveLLMDefault(cfg.DefaultLLMID, list)
	models := make([]map[string]any, 0, len(list))
	for _, p := range list {
		models = append(models, map[string]any{
			"id":      p.ID,
			"name":    p.Name,
			"model":   p.Model,
			"default": p.ID == def,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models, "defaultId": def})
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type llmChatInput struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	Prompt      string        `json:"prompt"`
	System      string        `json:"system"`
	Temperature *float64      `json:"temperature"`
	MaxTokens   int           `json:"maxTokens"`
}

// buildLLMChatMessages 校验并整理插件传入的对话参数（messages 或 prompt + system）。
func buildLLMChatMessages(in llmChatInput) ([]chatMessage, float64, int, error) {
	temp := 0.3
	if in.Temperature != nil {
		temp = *in.Temperature
	}
	if temp < 0 || temp > 2 {
		return nil, 0, 0, errors.New("temperature 需在 0 到 2 之间")
	}
	maxTokens := in.MaxTokens
	if maxTokens < 0 || maxTokens > 8192 {
		return nil, 0, 0, errors.New("maxTokens 需在 0 到 8192 之间")
	}
	const maxContentChars = 100_000
	if len(in.Messages) > 0 {
		if len(in.Messages) > 64 {
			return nil, 0, 0, errors.New("messages 最多 64 条")
		}
		total := 0
		msgs := make([]chatMessage, 0, len(in.Messages))
		for _, m := range in.Messages {
			role := strings.TrimSpace(m.Role)
			if role == "" {
				role = "user"
			}
			switch role {
			case "system", "user", "assistant":
			default:
				return nil, 0, 0, fmt.Errorf("不支持的 role：%s（仅支持 system / user / assistant）", role)
			}
			if strings.TrimSpace(m.Content) == "" {
				return nil, 0, 0, errors.New("messages 的 content 不能为空")
			}
			total += utf8.RuneCountInString(m.Content)
			if total > maxContentChars {
				return nil, 0, 0, errors.New("消息内容过长（上限约 100000 字符）")
			}
			msgs = append(msgs, chatMessage{Role: role, Content: m.Content})
		}
		return msgs, temp, maxTokens, nil
	}

	prompt := strings.TrimSpace(in.Prompt)
	if prompt == "" {
		return nil, 0, 0, errors.New("缺少 messages 或 prompt")
	}
	if utf8.RuneCountInString(prompt) > maxContentChars {
		return nil, 0, 0, errors.New("prompt 过长（上限约 100000 字符）")
	}
	msgs := make([]chatMessage, 0, 2)
	if sys := strings.TrimSpace(in.System); sys != "" {
		if utf8.RuneCountInString(sys) > 20_000 {
			return nil, 0, 0, errors.New("system 过长（最多 20000 字符）")
		}
		msgs = append(msgs, chatMessage{Role: "system", Content: sys})
	}
	msgs = append(msgs, chatMessage{Role: "user", Content: prompt})
	return msgs, temp, maxTokens, nil
}

func handleLLMChat(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var in llmChatInput
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	msgs, temp, maxTokens, err := buildLLMChatMessages(in)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	profile, err := resolveLLMProfile(in.Model)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	content, usage, err := chatCompletionMessages(profile, msgs, temp, maxTokens, 90*time.Second)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	out := map[string]any{
		"content":     content,
		"model":       profile.Model,
		"profileId":   profile.ID,
		"profileName": profile.Name,
	}
	if len(usage) > 0 {
		out["usage"] = usage
	}
	writeJSON(w, http.StatusOK, out)
}

// chatCompletionMessages 调用 OpenAI 兼容的 /chat/completions 接口，返回首条回复与 usage。
// API Key 只在宿主侧放进 Authorization 请求头；空 Key 时不带该头（兼容本地免鉴权的推理服务）。
func chatCompletionMessages(p LLMProfile, msgs []chatMessage, temperature float64, maxTokens int, timeout time.Duration) (string, map[string]any, error) {
	base := strings.TrimSpace(p.BaseURL)
	model := strings.TrimSpace(p.Model)
	if base == "" || model == "" {
		return "", nil, errors.New("大模型配置不完整（缺少接口地址或模型名）：请在 Kite「设置 → 大模型」中补全")
	}
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	payload := map[string]any{
		"model":       model,
		"messages":    msgs,
		"temperature": temperature,
		"stream":      false,
	}
	if maxTokens > 0 {
		payload["max_tokens"] = maxTokens
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", nil, err
	}
	endpoint := strings.TrimRight(base, "/") + "/chat/completions"
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(p.APIKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}

	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("请求模型接口失败: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", nil, fmt.Errorf("模型接口返回 %d: %s", resp.StatusCode, truncateStr(string(raw), 300))
	}
	return parseChatCompletionJSON(raw)
}

// parseChatCompletionJSON 解析非流式的 /chat/completions 响应。
func parseChatCompletionJSON(raw []byte) (string, map[string]any, error) {
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage map[string]any `json:"usage"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", nil, fmt.Errorf("无法解析模型响应: %s", truncateStr(string(raw), 300))
	}
	if out.Error != nil && out.Error.Message != "" {
		return "", nil, errors.New(out.Error.Message)
	}
	if len(out.Choices) == 0 {
		return "", nil, fmt.Errorf("模型没有返回内容: %s", truncateStr(string(raw), 300))
	}
	return out.Choices[0].Message.Content, out.Usage, nil
}

// chatCompletionStream 以流式方式调用模型（OpenAI 兼容 SSE），每收到一段增量内容就回调 onDelta。
// 上游不支持 SSE（直接返回 application/json）时退回一次性解析。ctx 取消时立即中断上游请求。
func chatCompletionStream(ctx context.Context, p LLMProfile, msgs []chatMessage, temperature float64, maxTokens int, timeout time.Duration, onDelta func(string)) (string, map[string]any, error) {
	base := strings.TrimSpace(p.BaseURL)
	model := strings.TrimSpace(p.Model)
	if base == "" || model == "" {
		return "", nil, errors.New("大模型配置不完整（缺少接口地址或模型名）：请在 Kite「设置 → 大模型」中补全")
	}
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	payload := map[string]any{
		"model":       model,
		"messages":    msgs,
		"temperature": temperature,
		"stream":      true,
	}
	if maxTokens > 0 {
		payload["max_tokens"] = maxTokens
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", nil, err
	}
	endpoint := strings.TrimRight(base, "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	if key := strings.TrimSpace(p.APIKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := &http.Client{Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("请求模型接口失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
		return "", nil, fmt.Errorf("模型接口返回 %d: %s", resp.StatusCode, truncateStr(string(raw), 300))
	}
	if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "application/json") {
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil {
			return "", nil, err
		}
		content, usage, err := parseChatCompletionJSON(raw)
		if err != nil {
			return "", nil, err
		}
		if content != "" && onDelta != nil {
			onDelta(content)
		}
		return content, usage, nil
	}

	var full strings.Builder
	var usage map[string]any
	sawData := false
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") || !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			sawData = true
			break
		}
		sawData = true
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
			Usage map[string]any `json:"usage"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			return full.String(), usage, errors.New(chunk.Error.Message)
		}
		if len(chunk.Usage) > 0 {
			usage = chunk.Usage
		}
		if len(chunk.Choices) > 0 {
			delta := chunk.Choices[0].Delta.Content
			if delta == "" {
				delta = chunk.Choices[0].Message.Content
			}
			if delta != "" {
				full.WriteString(delta)
				if onDelta != nil {
					onDelta(delta)
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		if ctx.Err() != nil {
			return full.String(), usage, ctx.Err()
		}
		return full.String(), usage, err
	}
	if !sawData && full.Len() == 0 {
		return "", nil, errors.New("模型没有返回内容")
	}
	return full.String(), usage, nil
}

// chatCompletion 是简单的 system + user 调用封装（供 MySQL 等宿主侧功能使用）。
func chatCompletion(p LLMProfile, msgs []chatMessage, temperature float64) (string, error) {
	content, _, err := chatCompletionMessages(p, msgs, temperature, 0, 90*time.Second)
	return content, err
}
