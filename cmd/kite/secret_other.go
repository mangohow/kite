//go:build !windows

package main

import "errors"

// 非 Windows 平台使用本地 AES-256-GCM（密钥位于数据目录 secret.key，0600）。
const (
	secretSchemeAES = 'A'
)

func platformProtect(plain []byte) ([]byte, error) {
	enc, err := aesEncrypt(plain)
	if err != nil {
		return nil, err
	}
	return append([]byte{secretSchemeAES}, enc...), nil
}

func platformUnprotect(blob []byte) ([]byte, error) {
	if len(blob) < 2 {
		return nil, errors.New("密文长度无效")
	}
	if blob[0] != secretSchemeAES {
		return nil, errors.New("未知的加密方案")
	}
	return aesDecrypt(blob[1:])
}
