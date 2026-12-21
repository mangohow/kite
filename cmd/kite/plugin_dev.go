package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// 本地开发模式：把某个插件 id 映射到本机的源码目录（DevPlugins）。
//   - 清单从源码目录读取，静态文件从源码目录提供，改动即时热加载（fsnotify 监听源码目录）；
//   - 无需打包/安装，改完源码在管理器里「绑定目录」即可调试；
//   - 绑定期间不能从市场/上传覆盖安装该 id（先解除绑定），也不支持版本回滚 / 卸载删除源码。
// 映射保存在 %APPDATA%/kite/config.json 的 devPlugins 字段。

// devLinkDir 返回插件绑定的本地开发目录（未绑定返回空串）。
func devLinkDir(id string) string {
	if !pluginIDValid(id) {
		return ""
	}
	links := loadConfig().DevPlugins
	if len(links) == 0 {
		return ""
	}
	return strings.TrimSpace(links[id])
}

// pluginDir 返回插件实际所在的目录：绑定了本地开发目录就用它，否则是用户插件目录。
func pluginDir(id string) string {
	if dev := devLinkDir(id); dev != "" {
		return dev
	}
	return filepath.Join(pluginsDir, id)
}

// setDevLink 绑定或解除某个插件的本地开发目录（dir 为空表示解除）。
func setDevLink(id, dir string) error {
	if !pluginIDValid(id) {
		return errors.New("无效的插件 id（只能包含小写字母、数字、点、下划线和连字符）")
	}
	dir = strings.TrimSpace(dir)
	if dir == "" {
		_, err := updateConfig(func(c *AppConfig) {
			if c.DevPlugins != nil {
				delete(c.DevPlugins, id)
			}
		})
		return err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("目录路径无效：%v", err)
	}
	abs = filepath.Clean(abs)
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("目录不存在：%s", abs)
	}
	raw, err := os.ReadFile(filepath.Join(abs, "plugin.json"))
	if err != nil {
		return errors.New("该目录下没有 plugin.json（请指向插件源码根目录）")
	}
	var m PluginManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("plugin.json 解析失败：%v", err)
	}
	if m.ID != "" && m.ID != id {
		return fmt.Errorf("plugin.json 的 id（%s）与要绑定的 id（%s）不一致", m.ID, id)
	}
	_, err = updateConfig(func(c *AppConfig) {
		if c.DevPlugins == nil {
			c.DevPlugins = map[string]string{}
		}
		c.DevPlugins[id] = abs
	})
	if err != nil {
		return err
	}
	return nil
}

func registerDevLinkRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/plugins/dev-links", handleDevLinks)
}

// handleDevLinks 管理本地开发目录绑定：
//
//	GET              → {links: {id: dir}}
//	POST {id, dir}   → 绑定（dir 非空）或解除（dir 为空），并立即热加载
func handleDevLinks(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		links := loadConfig().DevPlugins
		if links == nil {
			links = map[string]string{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"links": links})
	case http.MethodPost:
		var in struct {
			ID  string `json:"id"`
			Dir string `json:"dir"`
		}
		if err := decodeBody(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := setDevLink(in.ID, in.Dir); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		// 绑定目录加入监听（fsnotify 可用时）
		if dir := devLinkDir(in.ID); dir != "" {
			watchTree(dir)
		}
		changed := reloadPlugins()
		if len(changed) == 0 {
			changed[in.ID] = true // 即使内容相同也刷新一次窗口/启动器命令
		}
		syncPluginWindows(changed)
		links := loadConfig().DevPlugins
		if links == nil {
			links = map[string]string{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "links": links})
	default:
		writeErr(w, http.StatusMethodNotAllowed, errors.New("不支持的请求方法"))
	}
}
