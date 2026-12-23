package main

import (
	"sync/atomic"
	"time"
)

// launcherFocusGuardUntil 是启动器失焦保护的截止时间（Unix 毫秒）。
//
// 启动器窗口在 OnBlur 时自动收起；但宿主为命令列表 / 搜索启动子进程（最典型的是
// 控制台程序 es.exe）的瞬间，Windows 可能短暂把前台焦点切给子进程窗口。即使已经
// 用 HideWindow 隐藏了控制台，也在这里加一层保险：这段时间内的失焦不收起启动器。
var launcherFocusGuardUntil atomic.Int64

// guardLauncherFocus 在接下来 d 时间内忽略启动器失焦事件。
func guardLauncherFocus(d time.Duration) {
	if d <= 0 {
		return
	}
	until := time.Now().Add(d).UnixMilli()
	for {
		old := launcherFocusGuardUntil.Load()
		if old >= until || launcherFocusGuardUntil.CompareAndSwap(old, until) {
			return
		}
	}
}

// launcherFocusGuarded 报告当前是否处于失焦保护窗口内。
func launcherFocusGuarded() bool {
	return time.Now().UnixMilli() < launcherFocusGuardUntil.Load()
}
