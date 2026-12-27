package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Agent 子系统（scope: agent）：
//   - 多轮会话（SQLite 持久化 agent_sessions / agent_messages / agent_runs）
//   - SSE 流式事件 + 多步工具调用循环（OpenAI 兼容 tools / tool_calls）
//   - 插件通过 plugin.json agentTools 声明工具，页面 kite.agent.onToolCall 绑定处理器；
//     runtime 复用隐藏页调度（__kite_dispatchAgentTool）
//   - 上下文压缩（全局设置上下文窗口 / 触发阈值；摘要覆盖旧消息，原始消息保留）
//
// 全局 Agent 设置（设置页「Agent」）对所有插件立即生效：
//   AgentContextWindow / AgentCompressAt / AgentMaxSteps / AgentMaxToolResultChars

const (
	defaultAgentContextWindow      = 32000
	minAgentContextWindow          = 1024
	maxAgentContextWindow          = 2000000
	defaultAgentCompressAt         = 70
	minAgentCompressAt             = 30
	maxAgentCompressAt             = 95
	defaultAgentMaxSteps           = 8
	minAgentMaxSteps               = 1
	maxAgentMaxSteps               = 32
	defaultAgentMaxToolResultChars = 24000
	minAgentMaxToolResultChars     = 512
	maxAgentMaxToolResultChars     = 200000
	agentToolTimeout               = 30 * time.Second
	agentSummaryTimeout            = 60 * time.Second
	agentModelTimeout              = 120 * time.Second
	// 内置工具：分页读取被截断的工具结果工件（不经过插件页面）。
	agentReadArtifactToolName = "runtime__read_artifact"
	agentArtifactDefaultLimit = 8000
	agentArtifactMaxLimit     = 20000
	agentArtifactIDPattern    = `^[A-Za-z0-9_-]{1,64}$`
)

var agentToolNameRE = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,47}$`)

var agentRunsMu sync.Mutex
var agentRuns = map[string]context.CancelFunc{}

// ---------- 全局 Agent 设置 ----------

func normalizeAgentSettings(c *AppConfig) (window, compressAt, maxSteps, maxToolChars int) {
	window = c.AgentContextWindow
	if window <= 0 {
		window = defaultAgentContextWindow
	}
	if window < minAgentContextWindow {
		window = minAgentContextWindow
	}
	if window > maxAgentContextWindow {
		window = maxAgentContextWindow
	}
	compressAt = c.AgentCompressAt
	if compressAt <= 0 {
		compressAt = defaultAgentCompressAt
	}
	if compressAt < minAgentCompressAt {
		compressAt = minAgentCompressAt
	}
	if compressAt > maxAgentCompressAt {
		compressAt = maxAgentCompressAt
	}
	maxSteps = c.AgentMaxSteps
	if maxSteps <= 0 {
		maxSteps = defaultAgentMaxSteps
	}
	if maxSteps < minAgentMaxSteps {
		maxSteps = minAgentMaxSteps
	}
	if maxSteps > maxAgentMaxSteps {
		maxSteps = maxAgentMaxSteps
	}
	maxToolChars = c.AgentMaxToolResultChars
	if maxToolChars <= 0 {
		maxToolChars = defaultAgentMaxToolResultChars
	}
	if maxToolChars < minAgentMaxToolResultChars {
		maxToolChars = minAgentMaxToolResultChars
	}
	if maxToolChars > maxAgentMaxToolResultChars {
		maxToolChars = maxAgentMaxToolResultChars
	}
	return
}

func agentSettingsPayload(cfg AppConfig) map[string]any {
	w, ca, ms, mt := normalizeAgentSettings(&cfg)
	return map[string]any{
		"contextWindow":      w,
		"compressAt":         ca,
		"maxSteps":           ms,
		"maxToolResultChars": mt,
		"defaults": map[string]int{
			"contextWindow": defaultAgentContextWindow, "compressAt": defaultAgentCompressAt,
			"maxSteps": defaultAgentMaxSteps, "maxToolResultChars": defaultAgentMaxToolResultChars,
		},
	}
}

func handleAgentSettings(w http.ResponseWriter, r *http.Request) {
	owner, err := pluginOwner(r)
	if err != nil || owner != "" {
		writeErr(w, http.StatusForbidden, errors.New("仅 Kite 设置页可管理 Agent 设置"))
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, agentSettingsPayload(loadConfig()))
	case http.MethodPost, http.MethodPatch:
		var in struct {
			ContextWindow      *int `json:"contextWindow"`
			CompressAt         *int `json:"compressAt"`
			MaxSteps           *int `json:"maxSteps"`
			MaxToolResultChars *int `json:"maxToolResultChars"`
		}
		if err := decodeBody(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		cfg, err := updateConfig(func(c *AppConfig) {
			if in.ContextWindow != nil {
				c.AgentContextWindow = *in.ContextWindow
			}
			if in.CompressAt != nil {
				c.AgentCompressAt = *in.CompressAt
			}
			if in.MaxSteps != nil {
				c.AgentMaxSteps = *in.MaxSteps
			}
			if in.MaxToolResultChars != nil {
				c.AgentMaxToolResultChars = *in.MaxToolResultChars
			}
			// 归一化后写回，确保非法值落到合法区间
			w, ca, ms, mt := normalizeAgentSettings(c)
			c.AgentContextWindow, c.AgentCompressAt, c.AgentMaxSteps, c.AgentMaxToolResultChars = w, ca, ms, mt
		})
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, agentSettingsPayload(cfg))
	default:
		writeErr(w, http.StatusMethodNotAllowed, errors.New("不支持的请求方法"))
	}
}

// ---------- 清单工具 ----------

func normalizeAgentToolDefs(in []AgentToolDef) []AgentToolDef {
	out := make([]AgentToolDef, 0, len(in))
	seen := map[string]bool{}
	for _, t := range in {
		if len(out) >= 32 {
			break
		}
		name := strings.TrimSpace(t.Name)
		if !agentToolNameRE.MatchString(name) || seen[name] {
			continue
		}
		desc := strings.TrimSpace(t.Description)
		if desc == "" || utf8.RuneCountInString(desc) > 500 {
			continue
		}
		schema := t.InputSchema
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object"}`)
		} else {
			var v map[string]any
			if json.Unmarshal(schema, &v) != nil || v == nil || len(schema) > 16<<10 {
				continue
			}
		}
		seen[name] = true
		out = append(out, AgentToolDef{Name: name, Description: desc, InputSchema: schema})
	}
	return out
}

func agentModelToolName(pluginID, tool string) string {
	var b strings.Builder
	owner := pluginID
	if len(owner) > 24 {
		owner = owner[:24]
	}
	b.WriteString(owner)
	b.WriteString("__")
	b.WriteString(tool)
	raw := b.String()
	clean := make([]rune, 0, len(raw))
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			clean = append(clean, r)
		} else {
			clean = append(clean, '_')
		}
	}
	s := string(clean)
	if len(s) > 64 {
		s = s[:64]
	}
	return s
}

func agentReadArtifactToolSpec() map[string]any {
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        agentReadArtifactToolName,
			"description": "读取此前被截断的工具结果工件（完整输出）。参数：artifactId（必填），offset（字符偏移，默认 0），limit（最多返回字符数，默认 8000，上限 20000）。当工具结果提示已保存为工件时使用。",
			"parameters": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"artifactId": map[string]any{"type": "string", "description": "工件 ID（工具结果提示中的 artifactId）"},
					"offset":     map[string]any{"type": "integer", "description": "起始字符偏移，默认 0"},
					"limit":      map[string]any{"type": "integer", "description": "最多返回字符数，默认 8000，上限 20000"},
				},
				"required": []string{"artifactId"},
			},
		},
	}
}

func agentToolSpecs(p *PluginManifest) ([]map[string]any, map[string]AgentToolDef) {
	out := make([]map[string]any, 0)
	byModel := map[string]AgentToolDef{}
	// 内置工件读取工具始终可用（优先于插件同名工具）。
	out = append(out, agentReadArtifactToolSpec())
	if p == nil {
		return out, byModel
	}
	for _, t := range normalizeAgentToolDefs(p.AgentTools) {
		name := agentModelToolName(p.ID, t.Name)
		if name == agentReadArtifactToolName {
			continue
		}
		params := t.InputSchema
		if len(params) == 0 {
			params = json.RawMessage(`{"type":"object"}`)
		}
		out = append(out, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        name,
				"description": t.Description,
				"parameters":  json.RawMessage(params),
			},
		})
		byModel[name] = t
	}
	return out, byModel
}

// ---------- 模型调用（OpenAI 兼容 tools） ----------

type agentToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type agentProviderMessage struct {
	Role       string          `json:"role"`
	Content    string          `json:"content,omitempty"`
	ToolCalls  []agentToolCall `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
	Name       string          `json:"name,omitempty"`
}

type agentCompletion struct {
	Content      string
	ToolCalls    []agentToolCall
	FinishReason string
	Usage        map[string]any
}

func agentChatCompletion(ctx context.Context, profile LLMProfile, msgs []agentProviderMessage, tools []map[string]any, temperature float64, maxTokens int) (*agentCompletion, error) {
	return agentChatCompletionStream(ctx, profile, msgs, tools, temperature, maxTokens, nil)
}

// agentChatCompletionStream 调用 OpenAI 兼容 /chat/completions；优先使用流式（stream:true），
// 按 SSE delta 聚合 content 与 tool_calls 分片，并通过 onDelta 逐段回调文本增量。
// 若上游忽略 stream 直接返回 JSON（或返回 SSE 但 Content-Type 不是 event-stream），自动兼容。
func agentChatCompletionStream(ctx context.Context, profile LLMProfile, msgs []agentProviderMessage, tools []map[string]any, temperature float64, maxTokens int, onDelta func(string)) (*agentCompletion, error) {
	base := strings.TrimSpace(profile.BaseURL)
	if base == "" || strings.TrimSpace(profile.Model) == "" {
		return nil, errors.New("大模型配置不完整：请在 Kite「设置 → 大模型」中完善接口地址与模型名")
	}
	payload := map[string]any{
		"model":       profile.Model,
		"messages":    msgs,
		"temperature": temperature,
		"stream":      true,
	}
	if maxTokens > 0 {
		payload["max_tokens"] = maxTokens
	}
	if len(tools) > 0 {
		payload["tools"] = tools
		payload["tool_choice"] = "auto"
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, agentModelTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, strings.TrimRight(base, "/")+"/chat/completions", strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream, application/json")
	if key := strings.TrimSpace(profile.APIKey); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := (&http.Client{Timeout: agentModelTimeout}).Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("请求模型接口失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("模型接口返回 %d：%s", resp.StatusCode, truncateStr(string(raw), 500))
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/event-stream") {
		out, perr := agentParseSSEStream(resp.Body, onDelta)
		if perr != nil && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return out, perr
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("读取模型响应失败：%w", err)
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.HasPrefix(trimmed, []byte("data:")) || bytes.Contains(trimmed, []byte("\ndata:")) {
		return agentParseSSEStream(bytes.NewReader(raw), onDelta)
	}
	out, err := parseAgentCompletionJSON(raw)
	if err != nil {
		return nil, err
	}
	if onDelta != nil && out.Content != "" {
		onDelta(out.Content)
	}
	return out, nil
}

func decodeAgentContentJSON(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p.Text)
		}
		return b.String()
	}
	return ""
}

func parseAgentCompletionJSON(raw []byte) (*agentCompletion, error) {
	var parsed struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content   json.RawMessage `json:"content"`
				ToolCalls []agentToolCall `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
		Usage map[string]any `json:"usage"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("模型响应不是合法 JSON：%w", err)
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return nil, errors.New(parsed.Error.Message)
	}
	if len(parsed.Choices) == 0 {
		return nil, errors.New("模型没有返回 choices")
	}
	ch := parsed.Choices[0]
	out := &agentCompletion{
		Content:      decodeAgentContentJSON(ch.Message.Content),
		ToolCalls:    ch.Message.ToolCalls,
		FinishReason: ch.FinishReason,
		Usage:        parsed.Usage,
	}
	return out, nil
}

type agentStreamToolAcc struct {
	id   string
	typ  string
	name string
	args string
}

func agentParseSSEStream(r io.Reader, onDelta func(string)) (*agentCompletion, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 8*1024*1024)
	out := &agentCompletion{}
	var content strings.Builder
	toolAcc := map[int]*agentStreamToolAcc{}
	var order []int
	sawData := false
	streamErr := ""
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, ":") || !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				FinishReason string `json:"finish_reason"`
				Delta        struct {
					Content   json.RawMessage `json:"content"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Type     string `json:"type"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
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
			streamErr = chunk.Error.Message
			break
		}
		if chunk.Usage != nil {
			out.Usage = chunk.Usage
		}
		if len(chunk.Choices) == 0 {
			continue
		}
		sawData = true
		ch := chunk.Choices[0]
		if ch.FinishReason != "" {
			out.FinishReason = ch.FinishReason
		}
		if txt := decodeAgentContentJSON(ch.Delta.Content); txt != "" {
			content.WriteString(txt)
			if onDelta != nil {
				onDelta(txt)
			}
		}
		for _, tc := range ch.Delta.ToolCalls {
			acc := toolAcc[tc.Index]
			if acc == nil {
				acc = &agentStreamToolAcc{}
				toolAcc[tc.Index] = acc
				order = append(order, tc.Index)
			}
			if tc.ID != "" && acc.id == "" {
				acc.id = tc.ID
			}
			if tc.Type != "" && acc.typ == "" {
				acc.typ = tc.Type
			}
			if tc.Function.Name != "" {
				if acc.name == "" || !strings.HasSuffix(acc.name, tc.Function.Name) {
					acc.name += tc.Function.Name
				}
			}
			if tc.Function.Arguments != "" {
				acc.args += tc.Function.Arguments
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("读取模型流式响应失败：%w", err)
	}
	if streamErr != "" {
		return nil, errors.New(streamErr)
	}
	if !sawData && content.Len() == 0 && len(toolAcc) == 0 {
		return nil, errors.New("模型流式响应没有有效数据")
	}
	out.Content = content.String()
	for _, idx := range order {
		acc := toolAcc[idx]
		if acc == nil {
			continue
		}
		tc := agentToolCall{ID: acc.id, Type: acc.typ}
		if tc.Type == "" {
			tc.Type = "function"
		}
		tc.Function.Name = acc.name
		tc.Function.Arguments = acc.args
		out.ToolCalls = append(out.ToolCalls, tc)
	}
	return out, nil
}

// ---------- 存储 ----------

type agentSessionRow struct {
	ID             string
	PluginID       string
	Model          string
	SystemPrompt   string
	Temperature    float64
	MaxTokens      int
	Summary        string
	SummaryCovered int
	Compressed     int
	CreatedAt      int64
	UpdatedAt      int64
}

type agentMessageRow struct {
	ID         int64
	SessionID  string
	Seq        int
	Role       string
	Content    string
	ToolCalls  string
	ToolCallID string
	Name       string
	CreatedAt  int64
}

func agentEnsureDB() (*sql.DB, error) { return ensureHostDB() }

func agentLoadSession(id string) (*agentSessionRow, error) {
	db, err := agentEnsureDB()
	if err != nil {
		return nil, err
	}
	var s agentSessionRow
	err = db.QueryRow(`SELECT id, plugin_id, model, system_prompt, temperature, max_tokens, summary, summary_covered_seq, compressed_count, created_at, updated_at FROM agent_sessions WHERE id=?`, id).
		Scan(&s.ID, &s.PluginID, &s.Model, &s.SystemPrompt, &s.Temperature, &s.MaxTokens, &s.Summary, &s.SummaryCovered, &s.Compressed, &s.CreatedAt, &s.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("Agent 会话不存在")
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func agentLoadMessages(sessionID string) ([]agentMessageRow, error) {
	db, err := agentEnsureDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT id, session_id, seq, role, content, tool_calls, tool_call_id, name, created_at FROM agent_messages WHERE session_id=? ORDER BY seq ASC, id ASC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []agentMessageRow
	for rows.Next() {
		var m agentMessageRow
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Seq, &m.Role, &m.Content, &m.ToolCalls, &m.ToolCallID, &m.Name, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func agentNextSeq(db *sql.DB, sessionID string) (int, error) {
	var maxSeq sql.NullInt64
	if err := db.QueryRow(`SELECT MAX(seq) FROM agent_messages WHERE session_id=?`, sessionID).Scan(&maxSeq); err != nil {
		return 0, err
	}
	if !maxSeq.Valid {
		return 1, nil
	}
	return int(maxSeq.Int64) + 1, nil
}

func agentInsertMessage(db *sql.DB, sessionID, role, content string, toolCalls []agentToolCall, toolCallID, name string) (agentMessageRow, error) {
	seq, err := agentNextSeq(db, sessionID)
	if err != nil {
		return agentMessageRow{}, err
	}
	tcJSON := ""
	if len(toolCalls) > 0 {
		b, _ := json.Marshal(toolCalls)
		tcJSON = string(b)
	}
	now := time.Now().UnixMilli()
	res, err := db.Exec(`INSERT INTO agent_messages(session_id, seq, role, content, tool_calls, tool_call_id, name, created_at) VALUES(?,?,?,?,?,?,?,?)`,
		sessionID, seq, role, content, tcJSON, toolCallID, name, now)
	if err != nil {
		return agentMessageRow{}, err
	}
	id, _ := res.LastInsertId()
	_, _ = db.Exec(`UPDATE agent_sessions SET updated_at=? WHERE id=?`, now, sessionID)
	return agentMessageRow{ID: id, SessionID: sessionID, Seq: seq, Role: role, Content: content, ToolCalls: tcJSON, ToolCallID: toolCallID, Name: name, CreatedAt: now}, nil
}

// ---------- HTTP 接口 ----------

func registerAgentRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/agent/settings", handleAgentSettings)
	mux.HandleFunc("/api/agent/sessions", handleAgentSessions)
	mux.HandleFunc("/api/agent/sessions/", handleAgentSessionItem)
	mux.HandleFunc("/api/agent/runs/", handleAgentRunItem)
	mux.HandleFunc("/api/agent/tools", handleAgentTools)
}

func agentRequireOwner(w http.ResponseWriter, r *http.Request) (string, bool) {
	owner, err := pluginOwner(r)
	if err != nil {
		writeErr(w, http.StatusForbidden, err)
		return "", false
	}
	if owner == "" {
		writeErr(w, http.StatusForbidden, errors.New("仅插件可调用 Agent 会话接口"))
		return "", false
	}
	if !pluginRuntimeAllows(owner, "agent") {
		writeErr(w, http.StatusForbidden, fmt.Errorf("插件 %s 未声明 agent 权限", owner))
		return "", false
	}
	return owner, true
}

func handleAgentTools(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	owner, ok := agentRequireOwner(w, r)
	if !ok {
		return
	}
	p := findPlugin(owner)
	tools := []map[string]any{{
		"name":        "read_artifact",
		"modelName":   agentReadArtifactToolName,
		"description": "读取被截断工具结果保存的工件（运行时内置，分页返回）。",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"artifactId": map[string]any{"type": "string"}, "offset": map[string]any{"type": "integer"}, "limit": map[string]any{"type": "integer"}}, "required": []string{"artifactId"}},
		"builtin":     true,
	}}
	if p != nil {
		for _, t := range normalizeAgentToolDefs(p.AgentTools) {
			var schema any
			_ = json.Unmarshal(t.InputSchema, &schema)
			tools = append(tools, map[string]any{
				"name":        t.Name,
				"modelName":   agentModelToolName(p.ID, t.Name),
				"description": t.Description,
				"inputSchema": schema,
			})
		}
	}
	cfg := loadConfig()
	writeJSON(w, http.StatusOK, map[string]any{"tools": tools, "settings": agentSettingsPayload(cfg)})
}

func handleAgentSessions(w http.ResponseWriter, r *http.Request) {
	owner, ok := agentRequireOwner(w, r)
	if !ok {
		return
	}
	db, err := agentEnsureDB()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	switch r.Method {
	case http.MethodGet:
		rows, err := db.Query(`SELECT id, plugin_id, model, system_prompt, temperature, max_tokens, summary, summary_covered_seq, compressed_count, created_at, updated_at FROM agent_sessions WHERE plugin_id=? ORDER BY updated_at DESC LIMIT 100`, owner)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		defer rows.Close()
		list := make([]map[string]any, 0)
		for rows.Next() {
			var s agentSessionRow
			if err := rows.Scan(&s.ID, &s.PluginID, &s.Model, &s.SystemPrompt, &s.Temperature, &s.MaxTokens, &s.Summary, &s.SummaryCovered, &s.Compressed, &s.CreatedAt, &s.UpdatedAt); err != nil {
				continue
			}
			list = append(list, agentSessionPayload(&s, 0))
		}
		writeJSON(w, http.StatusOK, map[string]any{"sessions": list, "settings": agentSettingsPayload(loadConfig())})
	case http.MethodPost:
		var in struct {
			Model       string   `json:"model"`
			System      string   `json:"system"`
			Temperature *float64 `json:"temperature"`
			MaxTokens   int      `json:"maxTokens"`
		}
		if err := decodeBody(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		system := strings.TrimSpace(in.System)
		if utf8.RuneCountInString(system) > 20000 {
			writeErr(w, http.StatusBadRequest, errors.New("system 过长（最多 20000 字符）"))
			return
		}
		temp := 0.3
		if in.Temperature != nil {
			temp = *in.Temperature
		}
		if temp < 0 || temp > 2 || math.IsNaN(temp) {
			writeErr(w, http.StatusBadRequest, errors.New("temperature 需在 0 到 2 之间"))
			return
		}
		if in.MaxTokens < 0 || in.MaxTokens > 8192 {
			writeErr(w, http.StatusBadRequest, errors.New("maxTokens 需在 0 到 8192 之间"))
			return
		}
		profile, err := resolveLLMProfile(in.Model)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		id := "as_" + randomHex(8)
		now := time.Now().UnixMilli()
		_, err = db.Exec(`INSERT INTO agent_sessions(id, plugin_id, model, system_prompt, temperature, max_tokens, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?)`,
			id, owner, profile.ID, system, temp, in.MaxTokens, now, now)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		s := &agentSessionRow{ID: id, PluginID: owner, Model: profile.ID, SystemPrompt: system, Temperature: temp, MaxTokens: in.MaxTokens, CreatedAt: now, UpdatedAt: now}
		writeJSON(w, http.StatusOK, map[string]any{"session": agentSessionPayload(s, 0), "settings": agentSettingsPayload(loadConfig())})
	default:
		writeErr(w, http.StatusMethodNotAllowed, errors.New("不支持的请求方法"))
	}
}

func agentSessionPayload(s *agentSessionRow, msgCount int) map[string]any {
	return map[string]any{
		"id":                s.ID,
		"model":             s.Model,
		"system":            s.SystemPrompt,
		"temperature":       s.Temperature,
		"maxTokens":         s.MaxTokens,
		"summary":           s.Summary,
		"summaryCoveredSeq": s.SummaryCovered,
		"compressedCount":   s.Compressed,
		"createdAt":         s.CreatedAt,
		"updatedAt":         s.UpdatedAt,
		"messageCount":      msgCount,
	}
}

func handleAgentSessionItem(w http.ResponseWriter, r *http.Request) {
	owner, ok := agentRequireOwner(w, r)
	if !ok {
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/agent/sessions/")
	parts := strings.SplitN(rest, "/", 2)
	id := strings.TrimSpace(parts[0])
	if id == "" {
		writeErr(w, http.StatusNotFound, errors.New("缺少会话 id"))
		return
	}
	sess, err := agentLoadSession(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if sess.PluginID != owner {
		writeErr(w, http.StatusForbidden, errors.New("无权访问其他插件的 Agent 会话"))
		return
	}
	sub := ""
	if len(parts) == 2 {
		sub = strings.Trim(parts[1], "/")
	}
	db, _ := agentEnsureDB()
	switch {
	case sub == "" && r.Method == http.MethodGet:
		msgs, _ := agentLoadMessages(id)
		writeJSON(w, http.StatusOK, map[string]any{"session": agentSessionPayload(sess, len(msgs)), "settings": agentSettingsPayload(loadConfig())})
	case sub == "" && r.Method == http.MethodDelete:
		_, _ = db.Exec(`DELETE FROM agent_messages WHERE session_id=?`, id)
		_, _ = db.Exec(`DELETE FROM agent_runs WHERE session_id=?`, id)
		_, err = db.Exec(`DELETE FROM agent_sessions WHERE id=?`, id)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case sub == "messages" && r.Method == http.MethodGet:
		msgs, err := agentLoadMessages(id)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		out := make([]map[string]any, 0, len(msgs))
		for _, m := range msgs {
			item := map[string]any{
				"id": m.ID, "seq": m.Seq, "role": m.Role, "content": m.Content,
				"toolCallId": m.ToolCallID, "name": m.Name, "createdAt": m.CreatedAt,
			}
			if m.ToolCalls != "" {
				var calls []agentToolCall
				if json.Unmarshal([]byte(m.ToolCalls), &calls) == nil {
					item["toolCalls"] = calls
				}
			}
			out = append(out, item)
		}
		writeJSON(w, http.StatusOK, map[string]any{"messages": out, "session": agentSessionPayload(sess, len(msgs))})
	case sub == "compress" && r.Method == http.MethodPost:
		cfg := loadConfig()
		window, compressAt, _, _ := normalizeAgentSettings(&cfg)
		msgs, err := agentLoadMessages(id)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		profile, err := resolveLLMProfile(sess.Model)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), agentSummaryTimeout)
		defer cancel()
		info, err := agentCompressSession(ctx, db, sess, profile, msgs, window, compressAt, true)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "compression": info, "session": agentSessionPayload(sess, len(msgs)), "settings": agentSettingsPayload(cfg)})
	case sub == "runs" && r.Method == http.MethodPost:
		handleAgentRunStream(w, r, owner, sess)
	default:
		writeErr(w, http.StatusNotFound, errors.New("接口不存在"))
	}
}

func handleAgentRunItem(w http.ResponseWriter, r *http.Request) {
	owner, ok := agentRequireOwner(w, r)
	if !ok {
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/agent/runs/")
	rest = strings.Trim(rest, "/")
	if !strings.HasSuffix(rest, "/cancel") || r.Method != http.MethodPost {
		writeErr(w, http.StatusNotFound, errors.New("接口不存在"))
		return
	}
	runID := strings.TrimSuffix(rest, "/cancel")
	db, _ := agentEnsureDB()
	var pluginID string
	if err := db.QueryRow(`SELECT plugin_id FROM agent_runs WHERE id=?`, runID).Scan(&pluginID); err != nil || pluginID != owner {
		writeErr(w, http.StatusNotFound, errors.New("运行不存在"))
		return
	}
	agentRunsMu.Lock()
	cancel := agentRuns[runID]
	agentRunsMu.Unlock()
	if cancel != nil {
		cancel()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---------- 运行（SSE） ----------

type agentStreamWriter struct {
	w       http.ResponseWriter
	flusher http.Flusher
	mu      sync.Mutex
}

func (s *agentStreamWriter) send(event string, payload map[string]any) {
	if payload == nil {
		payload = map[string]any{}
	}
	payload["type"] = event
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = io.WriteString(s.w, "data: "+string(raw)+"\n\n")
	if s.flusher != nil {
		s.flusher.Flush()
	}
}

func handleAgentRunStream(w http.ResponseWriter, r *http.Request, owner string, sess *agentSessionRow) {
	var in struct {
		Message string `json:"message"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	msg := strings.TrimSpace(in.Message)
	if msg == "" {
		writeErr(w, http.StatusBadRequest, errors.New("message 不能为空"))
		return
	}
	if utf8.RuneCountInString(msg) > 100000 {
		writeErr(w, http.StatusBadRequest, errors.New("message 过长（上限约 100000 字符）"))
		return
	}
	cfg := loadConfig()
	window, compressAt, maxSteps, maxToolChars := normalizeAgentSettings(&cfg)
	profile, err := resolveLLMProfile(sess.Model)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	db, err := agentEnsureDB()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	runID := "ar_" + randomHex(8)
	now := time.Now().UnixMilli()
	_, _ = db.Exec(`INSERT INTO agent_runs(id, session_id, plugin_id, status, started_at) VALUES(?,?,?,?,?)`, runID, sess.ID, owner, "running", now)

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fl, _ := w.(http.Flusher)
	sw := &agentStreamWriter{w: w, flusher: fl}

	ctx, cancel := context.WithCancel(r.Context())
	agentRunsMu.Lock()
	agentRuns[runID] = cancel
	agentRunsMu.Unlock()
	defer func() {
		cancel()
		agentRunsMu.Lock()
		delete(agentRuns, runID)
		agentRunsMu.Unlock()
	}()

	sw.send("run.started", map[string]any{"runId": runID, "sessionId": sess.ID})
	status := "completed"
	errMsg := ""
	defer func() {
		_, _ = db.Exec(`UPDATE agent_runs SET status=?, error=?, finished_at=? WHERE id=?`, status, errMsg, time.Now().UnixMilli(), runID)
	}()

	userMsg, err := agentInsertMessage(db, sess.ID, "user", msg, nil, "", "")
	if err != nil {
		status, errMsg = "error", err.Error()
		sw.send("run.error", map[string]any{"runId": runID, "message": err.Error()})
		return
	}
	_ = userMsg
	msgs, _ := agentLoadMessages(sess.ID)
	p := findPlugin(owner)
	toolSpecs, toolByModel := agentToolSpecs(p)

	var finalContent string
	finished := false
	for step := 0; step < maxSteps; step++ {
		// 每步重新读取全局设置：设置页修改后，所有插件的新请求与进行中的下一步都立即生效。
		cfg = loadConfig()
		window, compressAt, maxSteps, maxToolChars = normalizeAgentSettings(&cfg)
		if ctx.Err() != nil {
			status, errMsg = "cancelled", "已取消"
			sw.send("run.error", map[string]any{"runId": runID, "code": "CANCELLED", "message": "运行已取消"})
			return
		}
		// 上下文压缩检查（全局设置）
		view, compInfo, err := agentBuildView(ctx, db, sess, profile, msgs, window, compressAt, false, nil)
		if err != nil {
			if ctx.Err() != nil {
				status, errMsg = "cancelled", "已取消"
				sw.send("run.error", map[string]any{"runId": runID, "code": "CANCELLED", "message": "运行已取消"})
				return
			}
			status, errMsg = "error", err.Error()
			sw.send("run.error", map[string]any{"runId": runID, "message": err.Error()})
			return
		}
		if compInfo != nil {
			sw.send("context.compressed", compInfo)
		}
		completion, err := agentChatCompletionStream(ctx, profile, view, toolSpecs, sess.Temperature, sess.MaxTokens, func(delta string) {
			if delta == "" {
				return
			}
			sw.send("message.delta", map[string]any{"runId": runID, "text": delta})
		})
		if err != nil {
			if ctx.Err() != nil {
				status, errMsg = "cancelled", "已取消"
				sw.send("run.error", map[string]any{"runId": runID, "code": "CANCELLED", "message": "运行已取消"})
				return
			}
			status, errMsg = "error", err.Error()
			sw.send("run.error", map[string]any{"runId": runID, "message": err.Error()})
			return
		}
		if strings.TrimSpace(completion.Content) != "" {
			finalContent = completion.Content
		}
		if len(completion.ToolCalls) == 0 {
			assistantRow, err := agentInsertMessage(db, sess.ID, "assistant", completion.Content, nil, "", "")
			if err != nil {
				status, errMsg = "error", err.Error()
				sw.send("run.error", map[string]any{"runId": runID, "message": err.Error()})
				return
			}
			msgs = append(msgs, assistantRow)
			sw.send("message.completed", map[string]any{
				"runId": runID, "messageId": assistantRow.ID, "content": completion.Content,
				"finishReason": completion.FinishReason, "usage": completion.Usage,
			})
			finished = true
			break
		}
		assistantRow, err := agentInsertMessage(db, sess.ID, "assistant", completion.Content, completion.ToolCalls, "", "")
		if err != nil {
			status, errMsg = "error", err.Error()
			sw.send("run.error", map[string]any{"runId": runID, "message": err.Error()})
			return
		}
		msgs = append(msgs, assistantRow)
		for _, tc := range completion.ToolCalls {
			if ctx.Err() != nil {
				status, errMsg = "cancelled", "已取消"
				sw.send("run.error", map[string]any{"runId": runID, "code": "CANCELLED", "message": "运行已取消"})
				return
			}
			callID := strings.TrimSpace(tc.ID)
			if callID == "" {
				callID = "call_" + randomHex(4)
			}
			sw.send("tool.call", map[string]any{
				"runId": runID, "callId": callID, "name": tc.Function.Name, "arguments": tc.Function.Arguments,
			})
			resultText := ""
			isErr := false
			if tc.Function.Name == agentReadArtifactToolName {
				resultText, isErr = agentInvokeReadArtifact(owner, sess.ID, tc.Function.Arguments)
			} else if def, known := toolByModel[tc.Function.Name]; !known {
				isErr = true
				resultText = "工具不存在或未在本插件 plugin.json 的 agentTools 中声明：" + tc.Function.Name
			} else {
				resultText, isErr = agentInvokeTool(ctx, owner, sess.ID, callID, def.Name, tc.Function.Arguments, maxToolChars)
			}
			preview := truncateStr(resultText, 500)
			sw.send("tool.result", map[string]any{
				"runId": runID, "callId": callID, "name": tc.Function.Name, "isError": isErr, "preview": preview,
			})
			toolRow, err := agentInsertMessage(db, sess.ID, "tool", resultText, nil, callID, tc.Function.Name)
			if err != nil {
				status, errMsg = "error", err.Error()
				sw.send("run.error", map[string]any{"runId": runID, "message": err.Error()})
				return
			}
			msgs = append(msgs, toolRow)
		}
	}
	if !finished {
		status = "max_steps"
		sw.send("run.completed", map[string]any{"runId": runID, "finishReason": "max_steps", "content": finalContent})
		return
	}
	sw.send("run.completed", map[string]any{"runId": runID, "finishReason": "stop", "content": finalContent})
}

// ---------- 工具调用 ----------

func agentInvokeTool(ctx context.Context, owner, sessionID, callID, toolName, argsRaw string, maxChars int) (string, bool) {
	if strings.TrimSpace(argsRaw) == "" {
		argsRaw = "{}"
	}
	var argsObj map[string]any
	if err := json.Unmarshal([]byte(argsRaw), &argsObj); err != nil || argsObj == nil {
		return "工具参数不是合法 JSON 对象：" + truncateStr(errString(err), 200), true
	}
	callCtx, cancel := context.WithTimeout(ctx, agentToolTimeout)
	defer cancel()
	ready := fmt.Sprintf(`!!(window.kite && typeof window.__kite_dispatchAgentTool === "function" && typeof window.kite.__agentToolReady === "function" && window.kite.__agentToolReady(%s))`, jsQuote(toolName))
	normArgs, _ := json.Marshal(argsObj)
	script := fmt.Sprintf(`window.__kite_dispatchAgentTool(%s, %s, %s)`, jsQuote(toolName), string(normArgs), jsQuote(callID))
	v, err := evalInHiddenPluginPage(callCtx, owner, ready, script, 5*time.Second)
	var content string
	isErr := false
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || callCtx.Err() != nil {
			content = "工具执行超时或已取消"
		} else {
			content = "工具执行失败：" + err.Error()
		}
		isErr = true
	} else {
		content, isErr = normalizeAgentToolResult(v)
	}
	if maxChars <= 0 {
		maxChars = defaultAgentMaxToolResultChars
	}
	if utf8.RuneCountInString(content) > maxChars {
		full := content
		if werr := agentWriteArtifact(owner, sessionID, callID, full); werr == nil {
			content = truncateStr(content, maxChars) + fmt.Sprintf("\n[工具结果过长已截断：完整长度 %d 字符，已保存为工件 artifactId=%s；可调用工具 %s（参数 artifactId、offset、limit）分页读取]", utf8.RuneCountInString(full), callID, agentReadArtifactToolName)
		} else {
			content = truncateStr(content, maxChars) + fmt.Sprintf("\n[工具结果过长已截断：完整长度 %d 字符]", utf8.RuneCountInString(full))
		}
	}
	return content, isErr
}

// agentInvokeReadArtifact 分页读取被截断工具结果保存的工件（session 内隔离，仅运行时内置工具可用）。
func agentInvokeReadArtifact(owner, sessionID, argsRaw string) (string, bool) {
	if strings.TrimSpace(argsRaw) == "" {
		argsRaw = "{}"
	}
	var in struct {
		ArtifactID string `json:"artifactId"`
		Offset     int    `json:"offset"`
		Limit      int    `json:"limit"`
	}
	var rawMap map[string]any
	if err := json.Unmarshal([]byte(argsRaw), &rawMap); err != nil || rawMap == nil {
		return "工具参数不是合法 JSON 对象", true
	}
	// 容忍模型把参数写成字符串形式的数字。
	if v, ok := rawMap["artifactId"]; ok {
		in.ArtifactID, _ = v.(string)
	}
	if v, ok := rawMap["offset"].(float64); ok {
		in.Offset = int(v)
	}
	if v, ok := rawMap["limit"].(float64); ok {
		in.Limit = int(v)
	}
	if v, ok := rawMap["offset"].(string); ok {
		_, _ = fmt.Sscanf(strings.TrimSpace(v), "%d", &in.Offset)
	}
	if v, ok := rawMap["limit"].(string); ok {
		_, _ = fmt.Sscanf(strings.TrimSpace(v), "%d", &in.Limit)
	}
	in.ArtifactID = strings.TrimSpace(in.ArtifactID)
	artifactRE := regexp.MustCompile(agentArtifactIDPattern)
	if !artifactRE.MatchString(in.ArtifactID) {
		return "artifactId 无效（仅允许字母、数字、下划线与短横线，最长 64 位）", true
	}
	path := agentArtifactPath(owner, sessionID, in.ArtifactID)
	raw, err := os.ReadFile(path)
	if err != nil {
		return "工件不存在或已被清理：" + in.ArtifactID, true
	}
	runes := []rune(string(raw))
	total := len(runes)
	offset := in.Offset
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		offset = total
	}
	limit := in.Limit
	if limit <= 0 {
		limit = agentArtifactDefaultLimit
	}
	if limit > agentArtifactMaxLimit {
		limit = agentArtifactMaxLimit
	}
	end := offset + limit
	if end > total {
		end = total
	}
	payload, _ := json.Marshal(map[string]any{
		"artifactId": in.ArtifactID,
		"offset":     offset,
		"limit":      limit,
		"returned":   end - offset,
		"total":      total,
		"eof":        end >= total,
		"content":    string(runes[offset:end]),
	})
	return string(payload), false
}

func normalizeAgentToolResult(v any) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "", false
	case string:
		return x, false
	case map[string]any:
		isErr, _ := x["isError"].(bool)
		if c, ok := x["content"].(string); ok {
			return c, isErr
		}
		if x["error"] != nil {
			return fmt.Sprint(x["error"]), true
		}
		raw, err := json.Marshal(x)
		if err != nil {
			return fmt.Sprint(x), false
		}
		return string(raw), isErr
	default:
		raw, err := json.Marshal(x)
		if err != nil {
			return fmt.Sprint(x), false
		}
		return string(raw), false
	}
}

func agentArtifactPath(owner, sessionID, callID string) string {
	safe := func(s string) string {
		var b strings.Builder
		for _, r := range s {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
				b.WriteRune(r)
			} else {
				b.WriteByte('_')
			}
		}
		return b.String()
	}
	return filepath.Join(configDir(), "agent-data", safe(owner), safe(sessionID), safe(callID)+".txt")
}

func agentWriteArtifact(owner, sessionID, callID, content string) error {
	path := agentArtifactPath(owner, sessionID, callID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o600)
}

// ---------- 视角构建 / 上下文压缩 ----------

func estimateAgentTokens(s string) int {
	ascii := 0
	nonASCII := 0
	for _, r := range s {
		if r < 128 && r != '\n' && r != '\r' {
			ascii++
		} else {
			nonASCII++
		}
	}
	return (ascii+3)/4 + nonASCII
}

func agentMsgTextForTokens(m agentMessageRow) string {
	return m.Role + ":" + m.Content + m.ToolCalls + m.ToolCallID + m.Name
}

func agentRowToProvider(m agentMessageRow) agentProviderMessage {
	pm := agentProviderMessage{Role: m.Role, Content: m.Content, ToolCallID: m.ToolCallID, Name: m.Name}
	if strings.TrimSpace(m.ToolCalls) != "" {
		var calls []agentToolCall
		if json.Unmarshal([]byte(m.ToolCalls), &calls) == nil {
			pm.ToolCalls = calls
		}
	}
	return pm
}

// agentBuildView 构造发送给模型的视角：system + 摘要 + 未覆盖原始消息；超过阈值时压缩旧消息，
// 压缩后仍超限则临时截断最老消息（不动 DB 原消息）。compressNow 强制触发压缩。
func agentBuildView(ctx context.Context, db *sql.DB, sess *agentSessionRow, profile LLMProfile, msgs []agentMessageRow, window, compressAt int, compressNow bool, events *agentStreamWriter) ([]agentProviderMessage, map[string]any, error) {
	build := func() ([]agentProviderMessage, int) {
		view := make([]agentProviderMessage, 0, len(msgs)+2)
		sys := strings.TrimSpace(sess.SystemPrompt)
		if strings.TrimSpace(sess.Summary) != "" {
			block := "[此前对话摘要]\n" + strings.TrimSpace(sess.Summary)
			if sys != "" {
				sys += "\n\n" + block
			} else {
				sys = block
			}
		}
		if sys != "" {
			view = append(view, agentProviderMessage{Role: "system", Content: sys})
		}
		started := false
		for _, m := range msgs {
			if m.Seq <= sess.SummaryCovered {
				continue
			}
			started = true
			view = append(view, agentRowToProvider(m))
		}
		if !started && len(view) == 0 {
			view = append(view, agentProviderMessage{Role: "system", Content: "你是 Kite 插件内的 AI 助手。"})
		}
		return view, 0
	}
	totalTokens := func(view []agentProviderMessage) int {
		n := 0
		for _, m := range view {
			n += estimateAgentTokens(m.Content) + 4
			for _, tc := range m.ToolCalls {
				n += estimateAgentTokens(tc.Function.Name) + estimateAgentTokens(tc.Function.Arguments) + 8
			}
		}
		return n
	}
	view, _ := build()
	used := totalTokens(view)
	threshold := window * compressAt / 100
	if threshold < 1 {
		threshold = window
	}
	var compInfo map[string]any
	if used > threshold || compressNow {
		info, err := agentCompressSession(ctx, db, sess, profile, msgs, window, compressAt, compressNow)
		if (err != nil || info == nil) && !compressNow && len(msgs) > 2 {
			// 消息较少但单条很大时，允许压缩更早的消息（至少保留最近 2 条）
			info, err = agentCompressSession(ctx, db, sess, profile, msgs, window, compressAt, true)
		}
		if err == nil && info != nil {
			compInfo = info
			if events != nil {
				events.send("context.compressed", info)
			}
			view, _ = build()
			used = totalTokens(view)
		}
	}
	// 仍然超预算：临时丢弃最老的非 system 消息，至少保留最近 2 条
	for used > window && len(view) > 3 {
		drop := 1
		if view[drop].Role == "system" {
			drop = 2
		}
		if drop >= len(view)-1 {
			break
		}
		removed := view[drop]
		view = append(view[:drop], view[drop+1:]...)
		used -= estimateAgentTokens(removed.Content) + 4
		// 不拆断 assistant tool_calls 与其 tool 结果：紧随其后的 tool 若只剩半截则一起丢
		for drop < len(view) && view[drop].Role == "tool" && len(view) > 3 {
			removed = view[drop]
			view = append(view[:drop], view[drop+1:]...)
			used -= estimateAgentTokens(removed.Content) + 4
		}
	}
	return view, compInfo, nil
}

// agentCompressSession 将较早消息压缩为摘要；保留最近若干条（不拆 tool 配对）。
// force=true 时即使只有 2 条以上旧消息也压缩；否则仅在超过触发阈值时由调用方决定。
func agentCompressSession(ctx context.Context, db *sql.DB, sess *agentSessionRow, profile LLMProfile, msgs []agentMessageRow, window, compressAt int, force bool) (map[string]any, error) {
	// 只在未覆盖消息中挑选
	pending := make([]agentMessageRow, 0, len(msgs))
	for _, m := range msgs {
		if m.Seq > sess.SummaryCovered {
			pending = append(pending, m)
		}
	}
	const keepRecent = 6
	if len(pending) <= keepRecent+1 {
		if !force {
			return nil, nil
		}
		if len(pending) <= 1 {
			return nil, errors.New("消息太少，无需压缩")
		}
	}
	boundary := len(pending) - keepRecent
	if boundary < 1 {
		boundary = 1
	}
	// 边界不能落在 tool 消息上，也不能把带 tool_calls 的 assistant 与其 tool 拆开
	for boundary > 0 && boundary < len(pending) && (pending[boundary].Role == "tool" || func() bool {
		for _, tc := range parseToolCalls(pending[boundary-1].ToolCalls) {
			_ = tc
			return true
		}
		return false
	}()) {
		boundary--
	}
	if boundary <= 0 {
		boundary = 1
		for boundary < len(pending) && (pending[boundary].Role == "tool" || pending[boundary].Role == "assistant") {
			boundary++
		}
	}
	if boundary <= 0 || boundary >= len(pending) {
		if !force {
			return nil, nil
		}
		return nil, errors.New("当前没有可压缩的历史消息（最近消息需保留）")
	}
	old := pending[:boundary]
	coveredSeq := old[len(old)-1].Seq
	beforeTokens := 0
	var transcript strings.Builder
	for _, m := range old {
		beforeTokens += estimateAgentTokens(agentMsgTextForTokens(m))
		content := m.Content
		if m.ToolCalls != "" {
			content += "\n[tool_calls] " + m.ToolCalls
		}
		if m.ToolCallID != "" {
			content = "[tool_result " + m.ToolCallID + " " + m.Name + "] " + content
		}
		transcript.WriteString(m.Role)
		transcript.WriteString(": ")
		transcript.WriteString(truncateStr(content, 4000))
		transcript.WriteString("\n")
	}
	var prompt strings.Builder
	if strings.TrimSpace(sess.Summary) != "" {
		prompt.WriteString("已有摘要：\n")
		prompt.WriteString(sess.Summary)
		prompt.WriteString("\n\n")
	}
	prompt.WriteString("请把以下新增对话压缩为更新后的会话摘要，供后续继续对话使用。保留：用户目标与约束、已确认的关键事实/配置/路径、已做决定、未决问题、重要工具结果与标识符。不要编造未出现的信息。输出简体中文纯文本，控制在 1200 字以内。\n\n新增对话：\n")
	prompt.WriteString(transcript.String())
	summaryMsgs := []agentProviderMessage{
		{Role: "system", Content: "你是对话上下文压缩器，只输出更新后的摘要文本，不调用工具。"},
		{Role: "user", Content: prompt.String()},
	}
	sctx, cancel := context.WithTimeout(ctx, agentSummaryTimeout)
	defer cancel()
	comp, err := agentChatCompletion(sctx, profile, summaryMsgs, nil, 0.1, 0)
	if err != nil {
		return nil, fmt.Errorf("生成上下文摘要失败：%w", err)
	}
	summary := strings.TrimSpace(comp.Content)
	if summary == "" {
		return nil, errors.New("摘要模型没有返回内容")
	}
	now := time.Now().UnixMilli()
	if _, err := db.Exec(`UPDATE agent_sessions SET summary=?, summary_covered_seq=?, compressed_count=compressed_count+1, updated_at=? WHERE id=?`,
		summary, coveredSeq, now, sess.ID); err != nil {
		return nil, err
	}
	oldCovered := sess.SummaryCovered
	sess.Summary = summary
	sess.SummaryCovered = coveredSeq
	sess.Compressed++
	sess.UpdatedAt = now
	// 计算压缩后视角估算 token（摘要 + 剩余消息）
	afterTokens := estimateAgentTokens(summary) + 4
	for _, m := range pending[boundary:] {
		afterTokens += estimateAgentTokens(agentMsgTextForTokens(m))
	}
	_ = oldCovered
	return map[string]any{
		"summaryChars": len([]rune(summary)),
		"coveredSeq":   coveredSeq,
		"coveredCount": len(old),
		"beforeTokens": beforeTokens,
		"afterTokens":  afterTokens,
		"trigger":      map[string]any{"contextWindow": window, "compressAt": compressAt, "force": force},
	}, nil
}

func parseToolCalls(raw string) []agentToolCall {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var calls []agentToolCall
	_ = json.Unmarshal([]byte(raw), &calls)
	return calls
}

func jsQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// 过滤未使用的 unicode 导入占位（CJK 分词扩展预留）
var _ = unicode.IsSpace
