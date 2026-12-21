package main

import (
	_ "embed"
	"log"
	"sync"

	"github.com/egoist/mygo"
)

//go:embed assets/icon.png
var appIconPNG []byte

//go:embed assets/tray.png
var trayIconPNG []byte

var (
	trayMu   sync.Mutex
	trayIcon *mygo.Tray
)

// applyWindowIcon 给窗口设置应用图标（PNG 字节）。
func applyWindowIcon(w *mygo.Window) {
	if w == nil || len(appIconPNG) == 0 {
		return
	}
	if err := w.SetIcon(appIconPNG); err != nil {
		log.Printf("kite: set window icon: %v", err)
	}
}

// setupTray 在系统托盘 / 菜单栏创建常驻图标与菜单（打开、插件管理、快捷键设置、退出）。
func setupTray() {
	if len(trayIconPNG) == 0 {
		return
	}
	menu := mygo.NewMenu([]*mygo.MenuItem{
		{
			ID:    "open",
			Label: "打开启动器",
			Click: func(*mygo.MenuItem, *mygo.Window) { showLauncher() },
		},
		{
			ID:    "plugins",
			Label: "插件管理…",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if w := openManagerWindow(); w != nil {
					w.Focus()
				}
			},
		},
		{
			ID:    "settings",
			Label: "快捷键设置…",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if w := openSettingsWindow(""); w != nil {
					w.Focus()
				}
			},
		},
		mygo.Separator(),
		{
			ID:    "quit",
			Label: "退出 Kite",
			Click: func(*mygo.MenuItem, *mygo.Window) { quitApp() },
		},
	})
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:      "kite",
		Icon:    trayIconPNG,
		ToolTip: "Kite 启动器",
		Menu:    menu,
	})
	if err != nil {
		log.Printf("kite: create tray: %v", err)
		return
	}
	trayMu.Lock()
	trayIcon = tray
	trayMu.Unlock()
	// 左键单击 / 双击托盘图标都打开启动器（Windows 双击会连续触发两次 Clicked，
	// openLauncherFromTray 在启动器已可见时只聚焦，不会重复重置输入）。
	tray.OnClick(openLauncherFromTray)
	log.Printf("kite: tray icon ready")
}

// quitApp 是托盘「退出」入口：立即结束进程（配置与 KV 均已落盘）。
func quitApp() {
	log.Printf("kite: quit from tray")
	mygo.App.Exit(0)
}

// notifyShortcutConflict 在启动时快捷键冲突给出系统通知（静音，不抢焦点）。
func notifyShortcutConflict() {
	_, notice := shortcutState()
	if notice == "" {
		return
	}
	n := mygo.NewNotification(mygo.NotificationOptions{
		ID:     "kite-shortcut",
		Title:  "Kite 快捷键提示",
		Body:   notice,
		Silent: true,
		Level:  mygo.NotificationPassive,
	})
	if err := n.Show(); err != nil {
		log.Printf("kite: shortcut notice: %v", err)
	}
}
