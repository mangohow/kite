// marketbuild 生成插件市场的静态分发内容：
//   - 把 -plugins 下的每个插件目录打成 <id>-<version>.zip；
//   - 计算 zip 的 sha256；
//   - 若提供 -key（Ed25519 私钥 base64），按 Kite 的规则签名："<id>\n<version>\n<sha256小写>"；
//   - 输出 registry.json（含 downloadUrl / sha256 / signature）与所有 zip 到 -out 目录。
//
// 用法：
//
//	go run ./cmd/marketbuild -plugins cmd/kite/plugins -out dist-market -base-url https://example.com/kite-market -key "$KITESIGN_KEY"
package main

import (
	"archive/zip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type manifest struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Version       string   `json:"version"`
	Description   string   `json:"description"`
	Author        string   `json:"author"`
	Permissions   []string `json:"permissions"`
	MinAppVersion string   `json:"minAppVersion,omitempty"`
}

type entry struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Version       string   `json:"version"`
	Description   string   `json:"description"`
	Author        string   `json:"author"`
	Permissions   []string `json:"permissions"`
	MinAppVersion string   `json:"minAppVersion,omitempty"`
	DownloadURL   string   `json:"downloadUrl"`
	SHA256        string   `json:"sha256"`
	Signature     string   `json:"signature,omitempty"`
}

func main() {
	pluginsDir := flag.String("plugins", "cmd/kite/plugins", "插件源码目录（每个子目录一个插件）")
	outDir := flag.String("out", "dist-market", "输出目录")
	baseURL := flag.String("base-url", "https://example.com/kite-market", "zip 下载地址前缀（末尾不带 /）")
	keyB64 := flag.String("key", os.Getenv("KITESIGN_KEY"), "Ed25519 私钥 base64（也可用环境变量 KITESIGN_KEY）；不提供则生成未签名 registry（仅本地调试）")
	flag.Parse()

	var priv ed25519.PrivateKey
	if k := strings.TrimSpace(*keyB64); k != "" {
		raw, err := base64.StdEncoding.DecodeString(k)
		if err != nil || len(raw) != ed25519.PrivateKeySize {
			fatal(fmt.Errorf("私钥无效：需要 Ed25519 私钥（%d 字节）的 base64", ed25519.PrivateKeySize))
		}
		priv = ed25519.PrivateKey(raw)
	} else {
		fmt.Fprintln(os.Stderr, "警告：未提供签名私钥，生成的 registry.json 不包含签名，Kite 会拒绝从市场安装这些条目（仅用于本地预览）。")
	}

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fatal(err)
	}
	entries, err := os.ReadDir(*pluginsDir)
	if err != nil {
		fatal(err)
	}
	var reg []entry
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := filepath.Join(*pluginsDir, e.Name())
		raw, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
		if err != nil {
			continue
		}
		var m manifest
		if err := json.Unmarshal(raw, &m); err != nil {
			fatal(fmt.Errorf("%s/plugin.json: %w", dir, err))
		}
		if m.ID == "" {
			m.ID = e.Name()
		}
		if m.Version == "" {
			fatal(fmt.Errorf("%s/plugin.json 缺少 version", dir))
		}
		zipName := fmt.Sprintf("%s-%s.zip", m.ID, m.Version)
		zipPath := filepath.Join(*outDir, zipName)
		if err := zipDir(dir, zipPath); err != nil {
			fatal(err)
		}
		sum, err := fileSHA256(zipPath)
		if err != nil {
			fatal(err)
		}
		ent := entry{
			ID: m.ID, Name: m.Name, Version: m.Version, Description: m.Description, Author: m.Author,
			Permissions: m.Permissions, MinAppVersion: m.MinAppVersion,
			DownloadURL: strings.TrimRight(*baseURL, "/") + "/" + zipName,
			SHA256:      sum,
		}
		if priv != nil {
			payload := []byte(m.ID + "\n" + m.Version + "\n" + sum)
			ent.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, payload))
		}
		reg = append(reg, ent)
	}
	sort.Slice(reg, func(i, j int) bool { return reg[i].ID < reg[j].ID })
	out, err := json.MarshalIndent(map[string]any{"plugins": reg}, "", "  ")
	if err != nil {
		fatal(err)
	}
	if err := os.WriteFile(filepath.Join(*outDir, "registry.json"), append(out, '\n'), 0o644); err != nil {
		fatal(err)
	}
	fmt.Printf("registry.json: %d plugins → %s\n", len(reg), filepath.Join(*outDir, "registry.json"))
	for _, ent := range reg {
		signed := "unsigned"
		if ent.Signature != "" {
			signed = "signed"
		}
		fmt.Printf("  %-8s v%-8s %s  (%s)\n", ent.ID, ent.Version, ent.SHA256[:12]+"…", signed)
	}
}

// zipDir 把目录内容（不含目录本身）打成 zip，路径统一用 / 分隔。
func zipDir(src, dst string) error {
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		hdr.Method = zip.Deflate
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		_, err = io.Copy(w, in)
		return err
	})
	if err != nil {
		_ = zw.Close()
		return err
	}
	return zw.Close()
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
