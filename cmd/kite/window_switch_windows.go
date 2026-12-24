//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"unsafe"
)

var (
	wUser32   = syscall.NewLazyDLL("user32.dll")
	wKernel32 = syscall.NewLazyDLL("kernel32.dll")
	wDwmapi   = syscall.NewLazyDLL("dwmapi.dll")

	procEnumWindows                = wUser32.NewProc("EnumWindows")
	procGetWindowTextW             = wUser32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW       = wUser32.NewProc("GetWindowTextLengthW")
	procIsWindowVisible            = wUser32.NewProc("IsWindowVisible")
	procIsWindow                   = wUser32.NewProc("IsWindow")
	procIsIconic                   = wUser32.NewProc("IsIconic")
	procGetWindow                  = wUser32.NewProc("GetWindow")
	procGetWindowLongPtrW          = wUser32.NewProc("GetWindowLongPtrW")
	procGetWindowThreadProcessId   = wUser32.NewProc("GetWindowThreadProcessId")
	procShowWindow                 = wUser32.NewProc("ShowWindow")
	procSetForegroundWindow        = wUser32.NewProc("SetForegroundWindow")
	procBringWindowToTop           = wUser32.NewProc("BringWindowToTop")
	procSwitchToThisWindow         = wUser32.NewProc("SwitchToThisWindow")
	procAllowSetForegroundWindow   = wUser32.NewProc("AllowSetForegroundWindow")
	procGetForegroundWindow        = wUser32.NewProc("GetForegroundWindow")
	procAttachThreadInput          = wUser32.NewProc("AttachThreadInput")
	procGetCurrentThreadId         = wKernel32.NewProc("GetCurrentThreadId")
	procDwmGetWindowAttribute      = wDwmapi.NewProc("DwmGetWindowAttribute")
	procOpenProcess                = wKernel32.NewProc("OpenProcess")
	procQueryFullProcessImageNameW = wKernel32.NewProc("QueryFullProcessImageNameW")
	procCloseHandle                = wKernel32.NewProc("CloseHandle")
)

const (
	gwlExStyle              = -20
	wsExToolWindow          = 0x00000080
	gwOwner                 = 4
	dwmwaCloaked            = 14
	swRestore               = 9
	swShow                  = 5
	swMinimize              = 6
	processQueryLimitedInfo = 0x1000
)

var (
	windowEnumMu  sync.Mutex
	windowEnumOut []switchWindow
)

func getWindowText(hwnd uintptr) string {
	n, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if n == 0 || n > 4096 {
		return ""
	}
	buf := make([]uint16, n+1)
	r, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:r])
}

func processNameForWindow(hwnd uintptr) string {
	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return ""
	}
	h, _, _ := procOpenProcess.Call(processQueryLimitedInfo, 0, uintptr(pid))
	if h == 0 {
		return ""
	}
	defer procCloseHandle.Call(h)
	buf := make([]uint16, 520)
	size := uint32(len(buf))
	r, _, _ := procQueryFullProcessImageNameW.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r == 0 || size == 0 {
		return ""
	}
	return filepath.Base(syscall.UTF16ToString(buf[:size]))
}

func windowOwnerPID(hwnd uintptr) uint32 {
	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid
}

// enumWindowsProc 是 EnumWindows 的回调：把可见顶层窗口收集到 windowEnumOut。
func enumWindowsProc(hwnd uintptr, _ uintptr) uintptr {
	if vis, _, _ := procIsWindowVisible.Call(hwnd); vis == 0 {
		return 1
	}
	if owner, _, _ := procGetWindow.Call(hwnd, gwOwner); owner != 0 {
		return 1
	}
	// GWL_EXSTYLE = -20：按 uintptr 补码传入
	ex, _, _ := procGetWindowLongPtrW.Call(hwnd, ^uintptr(19))
	if ex&wsExToolWindow != 0 {
		return 1
	}
	var cloaked uint32
	if r, _, _ := procDwmGetWindowAttribute.Call(hwnd, dwmwaCloaked, uintptr(unsafe.Pointer(&cloaked)), unsafe.Sizeof(cloaked)); r == 0 && cloaked != 0 {
		return 1
	}
	title := getWindowText(hwnd)
	if title == "" {
		return 1
	}
	if windowOwnerPID(hwnd) == uint32(os.Getpid()) {
		return 1
	}
	minimized, _, _ := procIsIconic.Call(hwnd)
	windowEnumOut = append(windowEnumOut, switchWindow{
		ID:        strconv.FormatUint(uint64(hwnd), 10),
		Title:     title,
		Process:   processNameForWindow(hwnd),
		Minimized: minimized != 0,
	})
	return 1
}

var enumWindowsCallback = syscall.NewCallback(enumWindowsProc)

// listWindowsNative 枚举可见的顶层窗口（Z 序），过滤隐形 / 无标题 / 工具窗口 / 自身进程 / 系统隐藏窗口。
func listWindowsNative() []switchWindow {
	windowEnumMu.Lock()
	defer windowEnumMu.Unlock()
	windowEnumOut = windowEnumOut[:0]
	procEnumWindows.Call(enumWindowsCallback, 0)
	out := make([]switchWindow, len(windowEnumOut))
	copy(out, windowEnumOut)
	return out
}

func parseHwnd(id string) (uintptr, error) {
	v, err := strconv.ParseUint(id, 10, 64)
	if err != nil || v == 0 {
		return 0, errors.New("无效的窗口句柄")
	}
	hwnd := uintptr(v)
	if ok, _, _ := procIsWindow.Call(hwnd); ok == 0 {
		return 0, errors.New("窗口已关闭或不存在")
	}
	return hwnd, nil
}

func focusWindowNative(id string) error {
	hwnd, err := parseHwnd(id)
	if err != nil {
		return err
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		procShowWindow.Call(hwnd, swRestore)
	} else {
		procShowWindow.Call(hwnd, swShow)
	}
	// 允许本进程把前台切换给其它窗口，并临时附加输入队列以绕过前台锁。
	procAllowSetForegroundWindow.Call(^uintptr(0))
	curTid, _, _ := procGetCurrentThreadId.Call()
	fg, _, _ := procGetForegroundWindow.Call()
	var fgPid uint32
	fgTid, _, _ := procGetWindowThreadProcessId.Call(fg, uintptr(unsafe.Pointer(&fgPid)))
	if fgTid != 0 && fgTid != curTid {
		procAttachThreadInput.Call(curTid, fgTid, 1)
		defer procAttachThreadInput.Call(curTid, fgTid, 0)
	}
	var targetPid uint32
	targetTid, _, _ := procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&targetPid)))
	if targetTid != 0 && targetTid != curTid {
		procAttachThreadInput.Call(curTid, targetTid, 1)
		defer procAttachThreadInput.Call(curTid, targetTid, 0)
	}
	procBringWindowToTop.Call(hwnd)
	procSetForegroundWindow.Call(hwnd)
	procSwitchToThisWindow.Call(hwnd, 1)
	return nil
}

func minimizeWindowNative(id string) error {
	hwnd, err := parseHwnd(id)
	if err != nil {
		return err
	}
	procShowWindow.Call(hwnd, swMinimize)
	return nil
}
