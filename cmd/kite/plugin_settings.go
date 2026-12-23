package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// 插件设置（plugin.json 的 settings 字段）：
//   - 插件在清单里声明配置项 schema（类型、默认值、可选项、说明），宿主在插件管理页自动渲染设置表单；
//   - 设置值保存在 %APPDATA%/kite/plugin-data/<id>/settings.json（与 KV 分开）；
//   - password 类型的值加密落盘（enc:v1:），管理页接口不回显，留空保存表示保持不变；
//   - 插件页面通过 GET /api/plugin/settings 读取自己的生效配置（默认值 + 已保存值）。

// SettingOption 是 select 类型设置的一个选项。
type SettingOption struct {
	Label string `json:"label"`
	Value any    `json:"value"`
}

// PluginSetting 是 plugin.json 里声明的一项插件配置。
type PluginSetting struct {
	Key         string          `json:"key"`
	Label       string          `json:"label"`
	Type        string          `json:"type"` // string | text | number | boolean | select | password
	Description string          `json:"description,omitempty"`
	Placeholder string          `json:"placeholder,omitempty"`
	Default     any             `json:"default,omitempty"`
	Options     []SettingOption `json:"options,omitempty"`
}

var settingsMu sync.Mutex

func pluginSettingsPath(id string) string {
	dir := filepath.Join(configDir(), "plugin-data", id)
	_ = os.MkdirAll(dir, 0o700)
	return filepath.Join(dir, "settings.json")
}

// loadStoredPluginSettings 读取磁盘上的原始保存值（password 字段仍是密文）。
func loadStoredPluginSettings(id string) map[string]any {
	out := map[string]any{}
	b, err := os.ReadFile(pluginSettingsPath(id))
	if err != nil {
		return out
	}
	_ = json.Unmarshal(b, &out)
	return out
}

func writeStoredPluginSettings(id string, values map[string]any) error {
	b, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(pluginSettingsPath(id), b, 0o600)
}

func settingByKey(schema []PluginSetting, key string) (PluginSetting, bool) {
	for _, s := range schema {
		if s.Key == key {
			return s, true
		}
	}
	return PluginSetting{}, false
}

// normalizeSettingType 把未填写或大小写不同的类型归一化。
func normalizeSettingType(t string) string {
	t = strings.ToLower(strings.TrimSpace(t))
	if t == "" {
		return "string"
	}
	return t
}

// effectivePluginSettings 返回插件实际生效的配置：schema 默认值 + 已保存值（password 已解密）。
func effectivePluginSettings(p PluginManifest) map[string]any {
	settingsMu.Lock()
	disk := loadStoredPluginSettings(p.ID)
	settingsMu.Unlock()

	out := make(map[string]any, len(p.Settings))
	for _, s := range p.Settings {
		if s.Key == "" {
			continue
		}
		raw, ok := disk[s.Key]
		if !ok {
			if s.Default != nil {
				out[s.Key] = s.Default
			}
			continue
		}
		if normalizeSettingType(s.Type) == "password" {
			str, _ := raw.(string)
			plain, err := decryptSecret(str)
			if err != nil {
				continue // 解不开的密文忽略，回落到未设置
			}
			if plain != "" {
				out[s.Key] = plain
			}
			continue
		}
		out[s.Key] = raw
	}
	return out
}

// normalizeSettingValue 按 schema 校验并规范化前端提交的值。
func normalizeSettingValue(s PluginSetting, v any) (any, error) {
	switch normalizeSettingType(s.Type) {
	case "string", "text", "password":
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("设置项 %s 需要字符串", s.Key)
		}
		if len(str) > 256<<10 {
			return nil, fmt.Errorf("设置项 %s 内容过长（上限 256KB）", s.Key)
		}
		return str, nil
	case "number":
		f, ok := v.(float64)
		if !ok {
			return nil, fmt.Errorf("设置项 %s 需要数字", s.Key)
		}
		return f, nil
	case "boolean":
		b, ok := v.(bool)
		if !ok {
			return nil, fmt.Errorf("设置项 %s 需要 true / false", s.Key)
		}
		return b, nil
	case "select":
		str, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("设置项 %s 需要从选项中选择字符串值", s.Key)
		}
		if len(s.Options) > 0 {
			matched := false
			for _, opt := range s.Options {
				if fmt.Sprint(opt.Value) == str {
					matched = true
					break
				}
			}
			if !matched {
				return nil, fmt.Errorf("设置项 %s 的值不在可选项中", s.Key)
			}
		}
		return str, nil
	default:
		return nil, fmt.Errorf("设置项 %s 的类型 %q 不受支持", s.Key, s.Type)
	}
}

// pluginSettingsPublicView 是发给管理页的视图：password 字段置空，只告知哪些已保存。
func pluginSettingsPublicView(p PluginManifest) map[string]any {
	eff := effectivePluginSettings(p)
	values := make(map[string]any, len(eff))
	secretsSet := make([]string, 0)
	for _, s := range p.Settings {
		if s.Key == "" {
			continue
		}
		v, ok := eff[s.Key]
		if normalizeSettingType(s.Type) == "password" {
			if ok {
				if str, _ := v.(string); str != "" {
					secretsSet = append(secretsSet, s.Key)
				}
			}
			values[s.Key] = ""
			continue
		}
		if ok {
			values[s.Key] = v
		}
	}
	return map[string]any{"values": values, "secretsSet": secretsSet}
}

func registerPluginSettingsRoutes(mux *http.ServeMux) {
	// 插件页面读取自己的配置（scope "plugin" 隐式允许，仍受授权闸门约束）
	mux.HandleFunc("/api/plugin/settings", handlePluginSelfSettings)
	// 插件请求打开 / 聚焦自己的窗口（同样 scope "plugin" 隐式允许；隐藏页里的 > 命令动作常用）
	mux.HandleFunc("/api/plugin/open-self", handlePluginOpenSelf)
	// 宿主管理页读取（脱敏）与保存
	mux.HandleFunc("/api/plugins/settings", handlePluginSettingsHost)
}

// handlePluginOpenSelf 让插件（含其隐藏页）请求宿主打开 / 聚焦自己的插件窗口。
// 只允许插件 token 调用且只能打开调用者自身；打开逻辑复用 openOrConsentPlugin
// （已授权时聚焦已有窗口或新建窗口，未授权时会拉起授权确认页）。
func handlePluginOpenSelf(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, err := pluginOwner(r)
	if err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	if owner == "" {
		writeErr(w, http.StatusBadRequest, errors.New("该接口仅供插件调用，宿主请使用 /api/plugins/open"))
		return
	}
	p, consent, msg := openOrConsentPlugin(owner)
	if p == nil {
		writeErr(w, http.StatusBadRequest, errors.New(msg))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": p.ID, "consentRequired": consent})
}

func handlePluginSelfSettings(w http.ResponseWriter, r *http.Request) {
	owner, err := pluginOwner(r)
	if err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	if owner == "" {
		writeErr(w, http.StatusBadRequest, errors.New("该接口仅供插件页面调用；宿主请使用 /api/plugins/settings?id=<插件 id>"))
		return
	}
	p := findPlugin(owner)
	if p == nil {
		writeErr(w, http.StatusNotFound, errors.New("插件不存在或已被卸载"))
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"settings": effectivePluginSettings(*p)})
	case http.MethodPost, http.MethodPut:
		// 插件页面修改自己的设置：同样按 manifest 的 settings schema 校验，
		// password 字段留空保持原值，明文不会落盘。
		var in struct {
			Values map[string]any `json:"values"`
		}
		if err := decodeBody(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if len(p.Settings) == 0 {
			writeErr(w, http.StatusBadRequest, errors.New("该插件没有声明可配置的设置项"))
			return
		}
		if err := applyPluginSettings(*p, in.Values); err != nil {
			var bad validationError
			if errors.As(err, &bad) {
				writeErr(w, http.StatusBadRequest, err)
			} else {
				writeErr(w, http.StatusInternalServerError, err)
			}
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "settings": effectivePluginSettings(*p)})
	default:
		writeErr(w, http.StatusMethodNotAllowed, errors.New("不支持的请求方法"))
	}
}

// validationError 表示调用方提交的值不符合 schema（对应 400）。
type validationError struct{ msg string }

func (e validationError) Error() string { return e.msg }

// applyPluginSettings 校验并合并保存插件设置。password 字段留空表示保持原值不变。
func applyPluginSettings(p PluginManifest, values map[string]any) error {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	stored := loadStoredPluginSettings(p.ID)
	// 只接受 schema 里声明的 key，逐个校验类型
	for key, raw := range values {
		s, ok := settingByKey(p.Settings, key)
		if !ok {
			return validationError{fmt.Sprintf("未知的设置项：%s", key)}
		}
		v, err := normalizeSettingValue(s, raw)
		if err != nil {
			return validationError{err.Error()}
		}
		if normalizeSettingType(s.Type) == "password" {
			str, _ := v.(string)
			if str == "" {
				continue // 留空表示保持已保存的密码不变
			}
			enc, err := encryptSecret(str)
			if err != nil {
				return err
			}
			stored[key] = enc
			continue
		}
		stored[key] = v
	}
	return writeStoredPluginSettings(p.ID, stored)
}

func handlePluginSettingsHost(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		id := r.URL.Query().Get("id")
		p := findPlugin(id)
		if p == nil {
			writeErr(w, http.StatusNotFound, errors.New("插件不存在或已被卸载"))
			return
		}
		view := pluginSettingsPublicView(*p)
		writeJSON(w, http.StatusOK, map[string]any{
			"id":         p.ID,
			"name":       p.Name,
			"schema":     p.Settings,
			"values":     view["values"],
			"secretsSet": view["secretsSet"],
		})
	case http.MethodPost:
		var in struct {
			ID     string         `json:"id"`
			Values map[string]any `json:"values"`
		}
		if err := decodeBody(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		p := findPlugin(in.ID)
		if p == nil {
			writeErr(w, http.StatusNotFound, errors.New("插件不存在或已被卸载"))
			return
		}
		if len(p.Settings) == 0 {
			writeErr(w, http.StatusBadRequest, errors.New("该插件没有声明可配置的设置项"))
			return
		}

		if err := applyPluginSettings(*p, in.Values); err != nil {
			var bad validationError
			if errors.As(err, &bad) {
				writeErr(w, http.StatusBadRequest, err)
			} else {
				writeErr(w, http.StatusInternalServerError, err)
			}
			return
		}
		view := pluginSettingsPublicView(*p)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "values": view["values"], "secretsSet": view["secretsSet"]})
	default:
		writeErr(w, http.StatusMethodNotAllowed, errors.New("不支持的请求方法"))
	}
}
