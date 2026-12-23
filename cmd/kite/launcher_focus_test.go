package main

import (
	"os/exec"
	"runtime"
	"testing"
	"time"
)

func TestLauncherFocusGuard(t *testing.T) {
	old := launcherFocusGuardUntil.Load()
	launcherFocusGuardUntil.Store(0)
	t.Cleanup(func() { launcherFocusGuardUntil.Store(old) })

	if launcherFocusGuarded() {
		t.Fatalf("should not be guarded initially")
	}
	guardLauncherFocus(70 * time.Millisecond)
	if !launcherFocusGuarded() {
		t.Fatalf("should be guarded after guardLauncherFocus")
	}
	// 更短的 / 负数保护不应缩短已有窗口
	guardLauncherFocus(10 * time.Millisecond)
	guardLauncherFocus(-time.Second)
	if !launcherFocusGuarded() {
		t.Fatalf("shorter guard should not shorten existing window")
	}
	time.Sleep(110 * time.Millisecond)
	if launcherFocusGuarded() {
		t.Fatalf("guard should expire")
	}
}

func TestHideChildWindow(t *testing.T) {
	cmd := exec.Command("es.exe", "-n", "10", "-p", "k")
	hideChildWindow(cmd)
	if cmd.SysProcAttr == nil {
		t.Fatalf("SysProcAttr should be allocated")
	}
	if runtime.GOOS == "windows" {
		if !cmd.SysProcAttr.HideWindow {
			t.Errorf("HideWindow should be true on windows")
		}
		if cmd.SysProcAttr.CreationFlags&0x08000000 == 0 {
			t.Errorf("CREATE_NO_WINDOW should be set on windows, flags=%#x", cmd.SysProcAttr.CreationFlags)
		}
	}
	// nil 防御
	hideChildWindow(nil)
}
