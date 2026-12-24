//go:build !windows

package main

func listWindowsNative() []switchWindow    { return nil }
func focusWindowNative(id string) error    { return errWindowsOnly }
func minimizeWindowNative(id string) error { return errWindowsOnly }

var errWindowsOnly = &unsupportedOSError{"窗口切换目前仅支持 Windows"}

type unsupportedOSError struct{ msg string }

func (e *unsupportedOSError) Error() string { return e.msg }
