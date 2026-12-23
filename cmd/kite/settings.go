package main

import (
	"embed"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

//go:embed settings
var settingsDist embed.FS

// 默认设置页也支持自定义快捷键：
//   - config.Shortcut 为空：按 shortcutCandidates 顺序自动选择第一个可用组合；
//   - config.Shortcut 非空：只注册该组合，失败则提示并回退到自动选择。
var (
	shortcutMu         sync.RWMutex
	shortcutNotice     string
	shortcutCandidates = []string{"Alt+Shift+Space", "Ctrl+Alt+Space", "Alt+Space", "Ctrl+Shift+Space"}
	settingsWindow     *mygo.Window
)

const appVersion = "0.15.0"

func shortcutState() (registered, notice string) {
	shortcutMu.RLock()
	defer shortcutMu.RUnlock()
	return registeredShortcut, shortcutNotice
}

func setShortcutState(registered, notice string) {
	shortcutMu.Lock()
	registeredShortcut = registered
	shortcutNotice = notice
	shortcutMu.Unlock()
}

// registerInitialShortcut 在应用就绪后注册全局快捷键，返回是否需要立即显示启动器（一个都没注册成功时）。
func registerInitialShortcut() bool {
	pref := strings.TrimSpace(loadConfig().Shortcut)
	failure := ""
	if pref != "" {
		if err := mygo.GlobalShortcut.Register(pref, toggleLauncher); err == nil {
			setShortcutState(pref, "")
			log.Printf("kite: registered custom shortcut %s", pref)
			return true
		} else {
			log.Printf("kite: register custom %s failed: %v", pref, err)
			failure = fmt.Sprintf("自定义快捷键 %s 注册失败（可能被其他程序占用），已自动回退。", pref)
		}
	}
	for i, acc := range shortcutCandidates {
		if err := mygo.GlobalShortcut.Register(acc, toggleLauncher); err != nil {
			log.Printf("kite: register %s failed: %v", acc, err)
			continue
		}
		notice := failure
		if i > 0 && notice == "" {
			notice = fmt.Sprintf("默认快捷键 %s 被其他程序占用，已自动改用 %s；可在设置中自定义。", shortcutCandidates[0], acc)
		}
		setShortcutState(acc, notice)
		log.Printf("kite: registered %s", acc)
		return true
	}
	msg := failure + "所有候选快捷键都被占用，请打开设置手动指定全局快捷键。"
	setShortcutState("", msg)
	log.Printf("kite: no shortcut could be registered; showing the launcher")
	return false
}

// applyShortcut 切换全局快捷键（pref 为空表示恢复自动选择）。
// 先注册新组合、成功后再注销旧组合，避免失败时丢失原有快捷键；
// 返回最终生效的组合与提示文案，失败时保持原状。
func applyShortcut(pref string) (string, string, error) {
	pref = strings.TrimSpace(pref)
	oldReg, oldNotice := shortcutState()
	if pref == oldReg {
		if _, err := updateConfig(func(c *AppConfig) { c.Shortcut = pref }); err != nil {
			return oldReg, oldNotice, err
		}
		return oldReg, "", nil
	}

	if pref != "" {
		if err := mygo.GlobalShortcut.Register(pref, toggleLauncher); err != nil {
			return oldReg, oldNotice, fmt.Errorf("快捷键 %q 注册失败（可能被其他程序占用，或格式不支持）: %v", pref, err)
		}
		if oldReg != "" {
			mygo.GlobalShortcut.Unregister(oldReg)
		}
		if _, err := updateConfig(func(c *AppConfig) { c.Shortcut = pref }); err != nil {
			// 配置写入失败：回滚到旧组合
			mygo.GlobalShortcut.Unregister(pref)
			if oldReg != "" {
				_ = mygo.GlobalShortcut.Register(oldReg, toggleLauncher)
			}
			return oldReg, oldNotice, err
		}
		setShortcutState(pref, "")
		return pref, "", nil
	}

	// 恢复自动选择：逐个尝试候选（如果当前生效的就是候选之一，直接用它）
	for i, acc := range shortcutCandidates {
		if acc == oldReg {
			if _, err := updateConfig(func(c *AppConfig) { c.Shortcut = "" }); err != nil {
				return oldReg, oldNotice, err
			}
			setShortcutState(oldReg, "")
			return oldReg, "", nil
		}
		if err := mygo.GlobalShortcut.Register(acc, toggleLauncher); err != nil {
			continue
		}
		if oldReg != "" {
			mygo.GlobalShortcut.Unregister(oldReg)
		}
		notice := ""
		if i > 0 {
			notice = fmt.Sprintf("默认快捷键 %s 被其他程序占用，已自动改用 %s。", shortcutCandidates[0], acc)
		}
		if _, err := updateConfig(func(c *AppConfig) { c.Shortcut = "" }); err != nil {
			mygo.GlobalShortcut.Unregister(acc)
			if oldReg != "" {
				_ = mygo.GlobalShortcut.Register(oldReg, toggleLauncher)
			}
			return oldReg, oldNotice, err
		}
		setShortcutState(acc, notice)
		return acc, notice, nil
	}
	return oldReg, oldNotice, errors.New("所有候选快捷键都被占用，请手动输入一个组合键")
}

func registerSettingsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/settings", handleSettings)
}

func settingsPayload() map[string]any {
	reg, notice := shortcutState()
	return map[string]any{
		"shortcut":   reg,
		"notice":     notice,
		"preferred":  loadConfig().Shortcut,
		"candidates": shortcutCandidates,
		"version":    appVersion,
	}
}

func handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, settingsPayload())
	case http.MethodPost:
		var in struct {
			Shortcut string `json:"shortcut"`
		}
		if err := decodeBody(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		reg, notice, err := applyShortcut(in.Shortcut)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		out := settingsPayload()
		out["shortcut"] = reg
		out["notice"] = notice
		writeJSON(w, http.StatusOK, out)
	default:
		writeErr(w, http.StatusMethodNotAllowed, errors.New("不支持的请求方法"))
	}
}

// openSettingsWindow 打开设置窗口。tab 可指定初始页签（如 "llm" 打开「大模型」页）。
func openSettingsWindow(tab string) *mygo.Window {
	tab = strings.TrimSpace(tab)
	if settingsWindow != nil && !settingsWindow.IsDestroyed() {
		if tab != "" {
			if pg := settingsWindow.Page(); pg != nil {
				// 设置页暴露 window.__kiteSettingsTab，用于已打开时切到指定页签
				_, _ = pg.Eval(fmt.Sprintf("window.__kiteSettingsTab && window.__kiteSettingsTab(%q)", tab))
			}
		}
		settingsWindow.Show()
		settingsWindow.Focus()
		return settingsWindow
	}
	if apiBase == "" || headlessMode {
		return nil
	}
	u := fmt.Sprintf("%s/settings/index.html#token=%s&v=%d", apiBase, apiToken, time.Now().UnixMilli())
	if tab != "" {
		u += "&tab=" + url.QueryEscape(tab)
	}
	settingsWindow = mygo.NewWindow(mygo.WindowOptions{
		Title:           "设置 · Kite",
		Width:           860,
		Height:          650,
		MinWidth:        720,
		MinHeight:       520,
		URL:             u,
		BackgroundColor: "light-dark(#f5f6f8, #14171c)",
	})
	applyWindowIcon(settingsWindow)
	return settingsWindow
}
