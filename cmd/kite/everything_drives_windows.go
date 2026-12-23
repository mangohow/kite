//go:build windows

package main

import (
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	// kernel32DLL 由 secret_windows.go 提供（同一包内复用）。
	procGetLogicalDriveStringsW = kernel32DLL.NewProc("GetLogicalDriveStringsW")
	procGetDriveTypeW           = kernel32DLL.NewProc("GetDriveTypeW")
)

const driveFixed = 3

// fixedDriveRoots 返回所有本地固定磁盘根目录（如 C:\、D:\）。
// 内置 Everything 以非管理员「文件夹索引」方式默认索引这些磁盘，避免只能搜到
// 桌面 / 文档 / 下载而找不到项目目录里的文件；移动磁盘 / 网络驱动器 / 光驱不纳入。
func fixedDriveRoots() []string {
	buf := make([]uint16, 260)
	n, _, _ := procGetLogicalDriveStringsW.Call(uintptr(len(buf)), uintptr(unsafe.Pointer(&buf[0])))
	if n == 0 || int(n) >= len(buf) {
		return nil
	}
	// GetLogicalDriveStringsW 返回以 NUL 分隔、双 NUL 结尾的盘符列表；
	// syscall.UTF16ToString 只转到第一个 NUL，这里按 NUL 手工切分。
	var (
		cur  []uint16
		out  []string
		seen = map[string]bool{}
	)
	flush := func() {
		if len(cur) == 0 {
			return
		}
		root := strings.TrimSpace(syscall.UTF16ToString(cur))
		cur = cur[:0]
		if len(root) < 2 {
			return
		}
		p, err := syscall.UTF16PtrFromString(root)
		if err != nil {
			return
		}
		typ, _, _ := procGetDriveTypeW.Call(uintptr(unsafe.Pointer(p)))
		if typ != driveFixed {
			return
		}
		clean := filepath.Clean(root)
		key := strings.ToLower(clean)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, clean)
	}
	for _, ch := range buf[:n] {
		if ch == 0 {
			flush()
			continue
		}
		cur = append(cur, ch)
	}
	flush()
	return out
}
