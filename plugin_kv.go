package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// 插件 KV 存储：每个插件（或宿主）一个 JSON 文件，
// 位于 %APPDATA%/kite/plugin-data/<owner>/kv.json。
// 业务代码只需调用 /api/kv/<key>，数据天然按插件 token 归属隔离。

var kvMu sync.Mutex

func registerKVRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/kv", handleKVList)
	mux.HandleFunc("/api/kv/", handleKVItem)
}

func kvOwner(r *http.Request) string {
	owner, err := pluginOwner(r)
	if err != nil || owner == "" {
		return "host"
	}
	if !pluginIDValid(owner) {
		return "plugin"
	}
	return owner
}

func kvPath(owner string) string {
	dir := filepath.Join(configDir(), "plugin-data", owner)
	_ = os.MkdirAll(dir, 0o700)
	return filepath.Join(dir, "kv.json")
}

func kvLoad(owner string) map[string]json.RawMessage {
	m := map[string]json.RawMessage{}
	b, err := os.ReadFile(kvPath(owner))
	if err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func kvSave(owner string, m map[string]json.RawMessage) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(kvPath(owner), b, 0o600)
}

func handleKVList(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	owner := kvOwner(r)
	kvMu.Lock()
	m := kvLoad(owner)
	kvMu.Unlock()
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

func handleKVItem(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/kv/"))
	if key == "" || len(key) > 200 {
		writeErr(w, http.StatusBadRequest, errors.New("无效的 key"))
		return
	}
	owner := kvOwner(r)
	kvMu.Lock()
	defer kvMu.Unlock()
	m := kvLoad(owner)

	switch r.Method {
	case http.MethodGet:
		raw, ok := m[key]
		if !ok {
			writeJSON(w, http.StatusOK, map[string]any{"exists": false})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"exists": true, "value": raw})
	case http.MethodPost, http.MethodPut:
		var in struct {
			Value json.RawMessage `json:"value"`
		}
		if err := decodeBody(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if len(in.Value) == 0 {
			writeErr(w, http.StatusBadRequest, errors.New("缺少 value 字段"))
			return
		}
		m[key] = in.Value
		if err := kvSave(owner, m); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case http.MethodDelete:
		delete(m, key)
		if err := kvSave(owner, m); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		writeErr(w, http.StatusMethodNotAllowed, errors.New("不支持的请求方法"))
	}
}
