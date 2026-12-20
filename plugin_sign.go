package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// 插件包签名：
//   - 发布者用 Ed25519 私钥对 "${id}\n${version}\n${sha256小写}" 签名，得到 base64；
//   - registry.json 条目里同时给出 sha256 与 signature；
//   - 客户端只信任 config.json 中 trustedKeys 配置的发布者公钥（base64）。
//
// 只校验 sha256 只能防传输损坏，无法防“把 zip 和 hash 一起换掉”的中间人；
// 强制签名后，攻击者没有发布者私钥就无法伪造可安装的包。

// marketSignPayload 是要签名的规范化文本。
func marketSignPayload(id, version, sha256hex string) []byte {
	return []byte(strings.TrimSpace(id) + "\n" + strings.TrimSpace(version) + "\n" + strings.ToLower(strings.TrimSpace(sha256hex)))
}

// decodeTrustedKey 解析 base64（标准或 URL 安全、带或不带填充）的 Ed25519 公钥。
func decodeTrustedKey(s string) (ed25519.PublicKey, error) {
	s = strings.TrimSpace(s)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			if len(b) != ed25519.PublicKeySize {
				return nil, fmt.Errorf("公钥长度应为 %d 字节，实际 %d", ed25519.PublicKeySize, len(b))
			}
			return ed25519.PublicKey(b), nil
		}
	}
	return nil, errors.New("不是有效的 base64")
}

func decodeSignature(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			if len(b) != ed25519.SignatureSize {
				return nil, fmt.Errorf("签名长度应为 %d 字节，实际 %d", ed25519.SignatureSize, len(b))
			}
			return b, nil
		}
	}
	return nil, errors.New("签名不是有效的 base64")
}

// signMarketManifest 生成市场条目签名（供 kitesign 工具与测试使用）。
func signMarketManifest(priv ed25519.PrivateKey, id, version, sha256hex string) string {
	sig := ed25519.Sign(priv, marketSignPayload(id, version, sha256hex))
	return base64.StdEncoding.EncodeToString(sig)
}

// verifyMarketSignature 校验签名是否由任一受信任公钥签发。
func verifyMarketSignature(id, version, sha256hex, sigB64 string, trustedKeys []string) error {
	if len(trustedKeys) == 0 {
		return errors.New("未配置受信任的发布者公钥（插件管理 → 市场设置 → 发布者公钥），无法验证插件来源")
	}
	if strings.TrimSpace(sha256hex) == "" {
		return errors.New("市场条目缺少 sha256，无法校验签名")
	}
	if _, err := hex.DecodeString(strings.TrimSpace(sha256hex)); err != nil || len(strings.TrimSpace(sha256hex)) != 64 {
		return errors.New("市场条目的 sha256 格式无效")
	}
	if strings.TrimSpace(sigB64) == "" {
		return errors.New("市场条目缺少签名（signature），已拒绝安装未验证的插件")
	}
	sig, err := decodeSignature(sigB64)
	if err != nil {
		return fmt.Errorf("插件签名无效：%v", err)
	}
	payload := marketSignPayload(id, version, sha256hex)
	for _, k := range trustedKeys {
		pub, err := decodeTrustedKey(k)
		if err != nil {
			continue
		}
		if ed25519.Verify(pub, payload, sig) {
			return nil
		}
	}
	return errors.New("插件签名校验失败：签名与 id / 版本 / 文件摘要不匹配，或发布者公钥不在受信任列表中")
}

// verifyMarketManifest 在下载前校验市场条目的签名、摘要与必填字段。
func verifyMarketManifest(m marketPlugin, trustedKeys []string) error {
	if strings.TrimSpace(m.Version) == "" {
		return errors.New("市场条目缺少 version")
	}
	if strings.TrimSpace(m.SHA256) == "" {
		return errors.New("市场条目缺少 sha256；市场安装必须提供摘要与签名")
	}
	return verifyMarketSignature(m.ID, m.Version, m.SHA256, m.Signature, trustedKeys)
}
