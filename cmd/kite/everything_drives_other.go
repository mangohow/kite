//go:build !windows

package main

// fixedDriveRoots 在非 Windows 平台没有「本地固定磁盘」概念，返回空列表；
// 内置 Everything 也仅在 Windows 启用。
func fixedDriveRoots() []string { return nil }
