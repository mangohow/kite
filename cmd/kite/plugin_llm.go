package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

func registerLLMRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/llm/config", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, llmPublicView(loadConfig().LLM))
		case http.MethodPost:
			var in struct {
				BaseURL  string `json:"baseUrl"`
				APIKey   string `json:"apiKey"`
				Model    string `json:"model"`
				ClearKey bool   `json:"clearKey"`
			}
			if err := decodeBody(r, &in); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			in.BaseURL = strings.TrimSpace(in.BaseURL)
			in.APIKey = strings.TrimSpace(in.APIKey)
			in.Model = strings.TrimSpace(in.Model)
			saved, err := updateConfig(func(c *AppConfig) {
				c.LLM.BaseURL = in.BaseURL
				c.LLM.Model = in.Model
				// API Key 留空表示保持已保存的 Key 不变；clearKey=true 才会清除。
				if in.ClearKey {
					c.LLM.APIKey = ""
				} else if in.APIKey != "" {
					c.LLM.APIKey = in.APIKey
				}
			})
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err)
				return
			}
			writeJSON(w, http.StatusOK, llmPublicView(saved.LLM))
		default:
			writeErr(w, http.StatusMethodNotAllowed, errors.New("不支持的请求方法"))
		}
	})
}

// llmPublicView 是返回给前端的模型配置视图：永不回显 API Key，只告知是否已保存。
func llmPublicView(c LLMConfig) map[string]any {
	return map[string]any{
		"baseUrl": c.BaseURL,
		"model":   c.Model,
		"hasKey":  c.APIKey != "",
	}
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// chatCompletion 调用 OpenAI 兼容的 /chat/completions 接口。
func chatCompletion(cfg LLMConfig, system, user string) (string, error) {
	if cfg.BaseURL == "" || cfg.APIKey == "" || cfg.Model == "" {
		return "", errors.New("请先点右上角「模型设置」配置 Base URL、API Key 和模型")
	}
	payload := map[string]any{
		"model": cfg.Model,
		"messages": []chatMessage{
			{Role: "system", Content: system},
			{Role: "user", Content: user},
		},
		"temperature": 0.1,
		"stream":      false,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	endpoint := strings.TrimRight(cfg.BaseURL, "/") + "/chat/completions"
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)

	client := &http.Client{Timeout: 90 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("请求模型接口失败: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("模型接口返回 %d: %s", resp.StatusCode, truncateStr(string(raw), 300))
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("无法解析模型响应: %s", truncateStr(string(raw), 300))
	}
	if out.Error != nil {
		return "", errors.New(out.Error.Message)
	}
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("模型没有返回内容: %s", truncateStr(string(raw), 300))
	}
	return out.Choices[0].Message.Content, nil
}

// cleanSQLResponse 去掉模型可能输出的 markdown 代码块围栏。
func cleanSQLResponse(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if i := strings.Index(s, "\n"); i >= 0 {
			s = s[i+1:]
		}
		if i := strings.LastIndex(s, "```"); i >= 0 {
			s = s[:i]
		}
	}
	return strings.TrimSpace(s)
}
