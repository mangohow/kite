package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// 插件专属加密凭据库（scope: secrets）。
//
//	GET  /api/secrets/list     列出本插件的凭据 key 与元信息（绝不返回值）
//	POST /api/secrets/get      {key} → {key, value}
//	POST /api/secrets/set      {key, value} → 加密落盘（enc:v1:）
//	POST /api/secrets/remove   {key}
//
// 与 storage 的区别：仅用于密钥 / 令牌等敏感值，密文保存在插件数据目录；
// 也可作为 SSH passwordRef / 私有钥引用（secrets:<key> / vault:<key>）。

const (
	pluginSecretMaxEntries = 200
	pluginSecretMaxValue   = 64 << 10
)

var pluginSecretKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

type pluginSecretEntry struct {
	Value     string `json:"value"` // enc:v1: 密文
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

type pluginSecretFile struct {
	Entries map[string]pluginSecretEntry `json:"entries"`
}

var pluginSecretsMu sync.Mutex

func pluginSecretsPath(id string) string {
	dir := filepath.Join(configDir(), "plugin-data", id)
	_ = os.MkdirAll(dir, 0o700)
	return filepath.Join(dir, "secrets.json")
}

func loadPluginSecrets(id string) map[string]pluginSecretEntry {
	out := map[string]pluginSecretEntry{}
	b, err := os.ReadFile(pluginSecretsPath(id))
	if err != nil {
		return out
	}
	var f pluginSecretFile
	if json.Unmarshal(b, &f) == nil && f.Entries != nil {
		return f.Entries
	}
	return out
}

func writePluginSecrets(id string, entries map[string]pluginSecretEntry) error {
	b, err := json.MarshalIndent(pluginSecretFile{Entries: entries}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(pluginSecretsPath(id), b, 0o600)
}

func pluginSecretValidKey(key string) bool {
	return pluginSecretKeyPattern.MatchString(key)
}

func pluginSecretSet(owner, key, value string) (*pluginSecretEntry, error) {
	if owner == "" || !pluginIDValid(owner) {
		return nil, errors.New("仅插件可保存凭据")
	}
	key = strings.TrimSpace(key)
	if !pluginSecretValidKey(key) {
		return nil, errors.New("凭据 key 无效（1–64 位字母、数字、点、下划线或短横线）")
	}
	if len(value) > pluginSecretMaxValue {
		return nil, errors.New("凭据值过大（上限 64KB）")
	}
	enc, err := encryptSecret(value)
	if err != nil {
		return nil, errors.New("加密凭据失败")
	}
	pluginSecretsMu.Lock()
	defer pluginSecretsMu.Unlock()
	entries := loadPluginSecrets(owner)
	if _, exists := entries[key]; !exists && len(entries) >= pluginSecretMaxEntries {
		return nil, errors.New("凭据数量已达上限（200 条）")
	}
	now := time.Now().Unix()
	entry := pluginSecretEntry{Value: enc, CreatedAt: now, UpdatedAt: now}
	if old, ok := entries[key]; ok {
		entry.CreatedAt = old.CreatedAt
	}
	entries[key] = entry
	if err := writePluginSecrets(owner, entries); err != nil {
		return nil, errors.New("保存凭据失败")
	}
	return &pluginSecretEntry{CreatedAt: entry.CreatedAt, UpdatedAt: entry.UpdatedAt}, nil
}

func pluginSecretGet(owner, key string) (string, bool, error) {
	if owner == "" || !pluginIDValid(owner) {
		return "", false, errors.New("仅插件可读取凭据")
	}
	key = strings.TrimSpace(key)
	if !pluginSecretValidKey(key) {
		return "", false, errors.New("凭据 key 无效")
	}
	pluginSecretsMu.Lock()
	entries := loadPluginSecrets(owner)
	entry, ok := entries[key]
	pluginSecretsMu.Unlock()
	if !ok {
		return "", false, nil
	}
	plain, err := decryptSecret(entry.Value)
	if err != nil {
		return "", false, errors.New("解密凭据失败")
	}
	return plain, true, nil
}

func pluginSecretRemove(owner, key string) (bool, error) {
	if owner == "" || !pluginIDValid(owner) {
		return false, errors.New("仅插件可删除凭据")
	}
	key = strings.TrimSpace(key)
	if !pluginSecretValidKey(key) {
		return false, errors.New("凭据 key 无效")
	}
	pluginSecretsMu.Lock()
	defer pluginSecretsMu.Unlock()
	entries := loadPluginSecrets(owner)
	if _, ok := entries[key]; !ok {
		return false, nil
	}
	delete(entries, key)
	if err := writePluginSecrets(owner, entries); err != nil {
		return false, errors.New("保存凭据失败")
	}
	return true, nil
}

func registerSecretRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/secrets/list", handleSecretsList)
	mux.HandleFunc("/api/secrets/get", handleSecretsGet)
	mux.HandleFunc("/api/secrets/set", handleSecretsSet)
	mux.HandleFunc("/api/secrets/remove", handleSecretsRemove)
}

func secretOwnerOnly(w http.ResponseWriter, r *http.Request) (string, bool) {
	owner, err := pluginOwner(r)
	if err != nil || owner == "" || !pluginIDValid(owner) {
		writeErr(w, http.StatusForbidden, errors.New("仅插件可调用凭据库"))
		return "", false
	}
	return owner, true
}

func handleSecretsList(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	owner, ok := secretOwnerOnly(w, r)
	if !ok {
		return
	}
	pluginSecretsMu.Lock()
	entries := loadPluginSecrets(owner)
	type item struct {
		Key       string `json:"key"`
		CreatedAt int64  `json:"createdAt"`
		UpdatedAt int64  `json:"updatedAt"`
	}
	keys := make([]item, 0, len(entries))
	for k, e := range entries {
		keys = append(keys, item{Key: k, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt})
	}
	pluginSecretsMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

func handleSecretsGet(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, ok := secretOwnerOnly(w, r)
	if !ok {
		return
	}
	var in struct {
		Key string `json:"key"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	value, found, err := pluginSecretGet(owner, in.Key)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if !found {
		writeErr(w, http.StatusNotFound, errors.New("凭据不存在"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": strings.TrimSpace(in.Key), "value": value})
}

func handleSecretsSet(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, ok := secretOwnerOnly(w, r)
	if !ok {
		return
	}
	var in struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	entry, err := pluginSecretSet(owner, in.Key, in.Value)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"key":       strings.TrimSpace(in.Key),
		"createdAt": entry.CreatedAt,
		"updatedAt": entry.UpdatedAt,
	})
}

func handleSecretsRemove(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, ok := secretOwnerOnly(w, r)
	if !ok {
		return
	}
	var in struct {
		Key string `json:"key"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	removed, err := pluginSecretRemove(owner, in.Key)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": strings.TrimSpace(in.Key), "removed": removed})
}
