//go:build windows

package main

import (
	"errors"
	"syscall"
	"unsafe"
)

var (
	shell32DLL        = syscall.NewLazyDLL("shell32.dll")
	procShellExecuteW = shell32DLL.NewProc("ShellExecuteW")
)

// defaultRunAsAdmin 使用 ShellExecuteW 的 "runas" 谓词以管理员身份启动可执行文件（触发 UAC）。
func defaultRunAsAdmin(path string) error {
	verb, _ := syscall.UTF16PtrFromString("runas")
	file, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	ret, _, _ := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)),
		0,
		0,
		1, // SW_SHOWNORMAL
	)
	if ret <= 32 {
		return errors.New("无法以管理员身份启动（可能取消了 UAC 或文件无法执行）")
	}
	return nil
}
