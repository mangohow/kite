//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// createNoWindow 对应 Win32 CREATE_NO_WINDOW：不为控制台子进程分配控制台。
const createNoWindow = 0x08000000

// hideChildWindow 让子进程不创建 / 不显示控制台窗口。
// 关键场景：searchEs 在每次 `>file:` 查询时都会启动控制台程序 es.exe，
// 若不隐藏窗口，Windows 会闪现黑框并可能抢走前台焦点，触发启动器 OnBlur 自动收起。
// 同时设置 SW_HIDE（HideWindow）与 CREATE_NO_WINDOW：后者让控制台程序根本不分配控制台。
func hideChildWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= createNoWindow
}
