//go:build !windows

package main

import "errors"

func defaultRunAsAdmin(path string) error {
	return errors.New("以管理员身份运行仅支持 Windows")
}
