// kitesign 是 Kite 插件市场的发布者工具：生成 Ed25519 密钥对、为插件条目签名、校验签名。
//
//	kitesign keygen
//	kitesign sign -key <private-base64> -id mysql -version 1.2.0 -sha256 <zip-sha256>
//	kitesign verify -pub <public-base64> -id mysql -version 1.2.0 -sha256 <zip-sha256> -sig <signature>
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"strings"
)

func payload(id, version, sum string) []byte {
	return []byte(strings.TrimSpace(id) + "\n" + strings.TrimSpace(version) + "\n" + strings.ToLower(strings.TrimSpace(sum)))
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "keygen":
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			fatal(err)
		}
		fmt.Printf("PRIVATE_KEY=%s\n", base64.StdEncoding.EncodeToString(priv))
		fmt.Printf("PUBLIC_KEY=%s\n", base64.StdEncoding.EncodeToString(pub))
		fmt.Fprintln(os.Stderr, "私钥只用于签发插件包，请离线妥善保管；公钥填到 Kite「插件管理 → 市场设置 → 发布者公钥」。")
	case "sign":
		fs := flag.NewFlagSet("sign", flag.ExitOnError)
		key := fs.String("key", "", "Ed25519 私钥（base64，64 字节）")
		id := fs.String("id", "", "插件 id")
		version := fs.String("version", "", "插件版本")
		sum := fs.String("sha256", "", "插件 zip 的 sha256（64 位十六进制）")
		_ = fs.Parse(os.Args[2:])
		priv, err := base64.StdEncoding.DecodeString(strings.TrimSpace(*key))
		if err != nil || len(priv) != ed25519.PrivateKeySize {
			fatal(fmt.Errorf("私钥无效：需要 %d 字节 Ed25519 私钥的 base64", ed25519.PrivateKeySize))
		}
		if *id == "" || *version == "" || *sum == "" {
			fatal(fmt.Errorf("必须提供 -key -id -version -sha256"))
		}
		if b, err := hex.DecodeString(strings.TrimSpace(*sum)); err != nil || len(b) != sha256.Size {
			fatal(fmt.Errorf("-sha256 必须是 64 位十六进制摘要"))
		}
		fmt.Println(base64.StdEncoding.EncodeToString(ed25519.Sign(ed25519.PrivateKey(priv), payload(*id, *version, *sum))))
	case "verify":
		fs := flag.NewFlagSet("verify", flag.ExitOnError)
		pub := fs.String("pub", "", "Ed25519 公钥（base64）")
		id := fs.String("id", "", "")
		version := fs.String("version", "", "")
		sum := fs.String("sha256", "", "")
		sig := fs.String("sig", "", "")
		_ = fs.Parse(os.Args[2:])
		pubRaw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(*pub))
		if err != nil || len(pubRaw) != ed25519.PublicKeySize {
			fatal(fmt.Errorf("公钥无效"))
		}
		sigRaw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(*sig))
		if err != nil || len(sigRaw) != ed25519.SignatureSize {
			fatal(fmt.Errorf("签名无效"))
		}
		if !ed25519.Verify(ed25519.PublicKey(pubRaw), payload(*id, *version, *sum), sigRaw) {
			fatal(fmt.Errorf("签名校验失败"))
		}
		fmt.Println("OK")
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "用法：kitesign keygen | sign -key ... -id ... -version ... -sha256 ... | verify -pub ...")
	os.Exit(2)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
