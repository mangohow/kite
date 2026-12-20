//go:build windows

package main

import (
	"errors"
	"runtime"
	"syscall"
	"unsafe"
)

// Windows 使用 DPAPI（CryptProtectData）加密配置文件中的敏感字段：
// 密文绑定当前 Windows 用户，复制到其他账户 / 机器无法解密。
// 若 DPAPI 在本环境不可用（例如受限服务账户），回退到本地 AES 密钥。

var (
	crypt32DLL             = syscall.NewLazyDLL("crypt32.dll")
	kernel32DLL            = syscall.NewLazyDLL("kernel32.dll")
	procCryptProtectData   = crypt32DLL.NewProc("CryptProtectData")
	procCryptUnprotectData = crypt32DLL.NewProc("CryptUnprotectData")
	procLocalFree          = kernel32DLL.NewProc("LocalFree")
)

type dataBlob struct {
	cbData uint32
	pbData *byte
}

const (
	cryptProtectUIForbidden = 0x1
	secretSchemeDPAPI       = 'D'
	secretSchemeAES         = 'A'
)

var secretEntropy = []byte("kite.config.v1")

func newDataBlob(b []byte) dataBlob {
	if len(b) == 0 {
		return dataBlob{}
	}
	return dataBlob{cbData: uint32(len(b)), pbData: &b[0]}
}

func dpapiProtect(plain []byte) ([]byte, error) {
	if len(plain) == 0 {
		return nil, errors.New("empty secret")
	}
	inBlob := newDataBlob(plain)
	entBlob := newDataBlob(secretEntropy)
	var outBlob dataBlob
	ok, _, callErr := procCryptProtectData.Call(
		uintptr(unsafe.Pointer(&inBlob)),
		0, // 不写入描述
		uintptr(unsafe.Pointer(&entBlob)),
		0, 0, cryptProtectUIForbidden,
		uintptr(unsafe.Pointer(&outBlob)),
	)
	runtime.KeepAlive(plain)
	runtime.KeepAlive(secretEntropy)
	if ok == 0 {
		return nil, callErr
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))
	if outBlob.pbData == nil || outBlob.cbData == 0 {
		return nil, errors.New("DPAPI 返回空数据")
	}
	return append([]byte(nil), unsafe.Slice(outBlob.pbData, int(outBlob.cbData))...), nil
}

func dpapiUnprotect(blob []byte) ([]byte, error) {
	if len(blob) == 0 {
		return nil, errors.New("empty secret")
	}
	inBlob := newDataBlob(blob)
	entBlob := newDataBlob(secretEntropy)
	var outBlob dataBlob
	ok, _, callErr := procCryptUnprotectData.Call(
		uintptr(unsafe.Pointer(&inBlob)),
		0,
		uintptr(unsafe.Pointer(&entBlob)),
		0, 0, cryptProtectUIForbidden,
		uintptr(unsafe.Pointer(&outBlob)),
	)
	runtime.KeepAlive(blob)
	runtime.KeepAlive(secretEntropy)
	if ok == 0 {
		return nil, callErr
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))
	if outBlob.pbData == nil || outBlob.cbData == 0 {
		return nil, errors.New("DPAPI 返回空数据")
	}
	return append([]byte(nil), unsafe.Slice(outBlob.pbData, int(outBlob.cbData))...), nil
}

// platformProtect 返回带方案标识的密文：'D' + DPAPI 密文，失败时 'A' + AES-GCM 密文。
func platformProtect(plain []byte) ([]byte, error) {
	if enc, err := dpapiProtect(plain); err == nil {
		return append([]byte{secretSchemeDPAPI}, enc...), nil
	} else if fallback, aerr := aesEncrypt(plain); aerr == nil {
		return append([]byte{secretSchemeAES}, fallback...), nil
	} else {
		return nil, err
	}
}

func platformUnprotect(blob []byte) ([]byte, error) {
	if len(blob) < 2 {
		return nil, errors.New("密文长度无效")
	}
	switch blob[0] {
	case secretSchemeDPAPI:
		return dpapiUnprotect(blob[1:])
	case secretSchemeAES:
		return aesDecrypt(blob[1:])
	default:
		return nil, errors.New("未知的加密方案")
	}
}
