package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// 配置文件中的敏感字段（连接密码、模型 API Key）以 "enc:v1:" 前缀保存，
// 具体加密方式由各平台文件提供：
//   - Windows：DPAPI（当前用户绑定）为主，失败时回退本地 AES 密钥；
//   - macOS / Linux：AES-256-GCM，密钥保存在数据目录的 secret.key（0600）。
//
// 读取时兼容历史明文配置：没有前缀的值按原样返回，下次保存时自动加密。

const secretPrefix = "enc:v1:"

// encryptSecret 加密一个敏感字段。空串保持为空。
func encryptSecret(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	if strings.HasPrefix(plain, secretPrefix) {
		// 已是密文（例如调用方直接回写了读出的存储值），不重复加密。
		return plain, nil
	}
	blob, err := platformProtect([]byte(plain))
	if err != nil {
		return "", err
	}
	return secretPrefix + base64.StdEncoding.EncodeToString(blob), nil
}

// decryptSecret 解密一个敏感字段，兼容历史明文。
func decryptSecret(stored string) (string, error) {
	if stored == "" {
		return "", nil
	}
	if !strings.HasPrefix(stored, secretPrefix) {
		return stored, nil // 旧版明文
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, secretPrefix))
	if err != nil {
		return "", errors.New("密文格式无效")
	}
	plain, err := platformUnprotect(raw)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// encryptConfigForDisk 返回用于写入磁盘的配置副本（不修改入参）。
func encryptConfigForDisk(c AppConfig) (AppConfig, error) {
	disk := c
	var err error
	if disk.LLM.APIKey, err = encryptSecret(c.LLM.APIKey); err != nil {
		return c, err
	}
	disk.LLMProfiles = make([]LLMProfile, len(c.LLMProfiles))
	for i, p := range c.LLMProfiles {
		disk.LLMProfiles[i] = p
		disk.LLMProfiles[i].HasKey = false
		if disk.LLMProfiles[i].APIKey, err = encryptSecret(p.APIKey); err != nil {
			return c, err
		}
	}
	disk.MySQLConns = make([]MySQLConn, len(c.MySQLConns))
	for i, mc := range c.MySQLConns {
		disk.MySQLConns[i] = mc
		if disk.MySQLConns[i].Password, err = encryptSecret(mc.Password); err != nil {
			return c, err
		}
		if disk.MySQLConns[i].SSHPassword, err = encryptSecret(mc.SSHPassword); err != nil {
			return c, err
		}
	}
	disk.RedisConns = make([]RedisConn, len(c.RedisConns))
	for i, rc := range c.RedisConns {
		disk.RedisConns[i] = rc
		if disk.RedisConns[i].Password, err = encryptSecret(rc.Password); err != nil {
			return c, err
		}
	}
	disk.DockerConns = make([]DockerConn, len(c.DockerConns))
	for i, dc := range c.DockerConns {
		disk.DockerConns[i] = dc
		if disk.DockerConns[i].Password, err = encryptSecret(dc.Password); err != nil {
			return c, err
		}
		if disk.DockerConns[i].KeyPassphrase, err = encryptSecret(dc.KeyPassphrase); err != nil {
			return c, err
		}
		if disk.DockerConns[i].TLSClientKey, err = encryptSecret(dc.TLSClientKey); err != nil {
			return c, err
		}
	}
	return disk, nil
}

// decryptConfigFromDisk 解密读入的配置。
func decryptConfigFromDisk(c AppConfig) AppConfig {
	var err error
	if c.LLM.APIKey, err = decryptSecret(c.LLM.APIKey); err != nil {
		log.Printf("kite: 无法解密模型 API Key（已忽略）: %v", err)
		c.LLM.APIKey = ""
	}
	for i := range c.LLMProfiles {
		if c.LLMProfiles[i].APIKey, err = decryptSecret(c.LLMProfiles[i].APIKey); err != nil {
			log.Printf("kite: 无法解密大模型 %s 的 API Key（已忽略）: %v", c.LLMProfiles[i].ID, err)
			c.LLMProfiles[i].APIKey = ""
		}
	}
	for i := range c.MySQLConns {
		if c.MySQLConns[i].Password, err = decryptSecret(c.MySQLConns[i].Password); err != nil {
			log.Printf("kite: 无法解密 MySQL 连接 %s 的密码（已忽略）: %v", c.MySQLConns[i].ID, err)
			c.MySQLConns[i].Password = ""
		}
		if c.MySQLConns[i].SSHPassword, err = decryptSecret(c.MySQLConns[i].SSHPassword); err != nil {
			log.Printf("kite: 无法解密 MySQL 连接 %s 的 SSH 密码（已忽略）: %v", c.MySQLConns[i].ID, err)
			c.MySQLConns[i].SSHPassword = ""
		}
	}
	for i := range c.RedisConns {
		if c.RedisConns[i].Password, err = decryptSecret(c.RedisConns[i].Password); err != nil {
			log.Printf("kite: 无法解密 Redis 连接 %s 的密码（已忽略）: %v", c.RedisConns[i].ID, err)
			c.RedisConns[i].Password = ""
		}
	}
	for i := range c.DockerConns {
		if c.DockerConns[i].Password, err = decryptSecret(c.DockerConns[i].Password); err != nil {
			log.Printf("kite: 无法解密 Docker 连接 %s 的密码（已忽略）: %v", c.DockerConns[i].ID, err)
			c.DockerConns[i].Password = ""
		}
		if c.DockerConns[i].KeyPassphrase, err = decryptSecret(c.DockerConns[i].KeyPassphrase); err != nil {
			log.Printf("kite: 无法解密 Docker 连接 %s 的 SSH 私钥口令（已忽略）: %v", c.DockerConns[i].ID, err)
			c.DockerConns[i].KeyPassphrase = ""
		}
		if c.DockerConns[i].TLSClientKey, err = decryptSecret(c.DockerConns[i].TLSClientKey); err != nil {
			log.Printf("kite: 无法解密 Docker 连接 %s 的 TLS 客户端私钥（已忽略）: %v", c.DockerConns[i].ID, err)
			c.DockerConns[i].TLSClientKey = ""
		}
	}
	return c
}

// ---------- 本地 AES-256-GCM（非 Windows 主路径 / Windows DPAPI 失败回退） ----------

// localSecretKey 读取或创建数据目录下的 secret.key（32 字节，权限 0600）。
func localSecretKey() ([]byte, error) {
	p := filepath.Join(configDir(), "secret.key")
	if b, err := os.ReadFile(p); err == nil && len(b) == 32 {
		return b, nil
	}
	if err := os.MkdirAll(configDir(), 0o700); err != nil {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		// 并发创建：直接读已存在的
		if b, rerr := os.ReadFile(p); rerr == nil && len(b) == 32 {
			return b, nil
		}
		return nil, err
	}
	defer f.Close()
	if _, err := f.Write(key); err != nil {
		return nil, err
	}
	return key, nil
}

func aesEncrypt(plain []byte) ([]byte, error) {
	key, err := localSecretKey()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plain, []byte("kite-config-v1")), nil
}

func aesDecrypt(blob []byte) ([]byte, error) {
	key, err := localSecretKey()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	ns := gcm.NonceSize()
	if len(blob) < ns {
		return nil, errors.New("密文长度无效")
	}
	return gcm.Open(nil, blob[:ns], blob[ns:], []byte("kite-config-v1"))
}
