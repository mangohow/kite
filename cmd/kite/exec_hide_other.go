//go:build !windows

package main

import "os/exec"

// hideChildWindow 在非 Windows 平台无需处理（没有控制台窗口抢占焦点的问题）。
func hideChildWindow(cmd *exec.Cmd) {}
