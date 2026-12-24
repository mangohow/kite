// pluginpack 把单个插件目录打成符合 Kite 官网市场规范的 <id>-<version>.zip：
//   - 插件目录里的内容直接位于 zip 根目录（plugin.json / index.html 在根）；
//   - 校验 plugin.json、路径安全、体积与隐藏文件规则（与官网后端上传校验同一套规则）；
//   - 输出文件名、大小、sha256 与包内文件列表，方便提交到官网「账号中心 → 发布插件」。
//
// 用法：
//
//	go run ./cmd/pluginpack -dir ./my-plugin -out ./dist
//	go run ./cmd/pluginpack -dir ./my-plugin -out ./dist -json
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"kite/internal/pluginpkg"
)

func main() {
	dir := flag.String("dir", ".", "插件目录（包含 plugin.json 与 index.html）")
	out := flag.String("out", "dist", "输出目录（也可写以 .zip 结尾的完整输出路径）")
	asJSON := flag.Bool("json", false, "以 JSON 输出结果（便于脚本集成）")
	flag.Parse()

	res, err := pluginpkg.WriteZip(*dir, *out)
	if err != nil {
		fmt.Fprintln(os.Stderr, "打包失败：", err)
		os.Exit(1)
	}
	if *asJSON {
		b, _ := json.MarshalIndent(map[string]any{
			"file": res.Path, "size": res.Size, "sha256": res.SHA256,
			"manifest": res.Manifest, "files": res.Files,
		}, "", "  ")
		fmt.Println(string(b))
		return
	}
	fmt.Printf("已生成插件包：%s\n", res.Path)
	fmt.Printf("插件：%s（%s）v%s  作者：%s\n", res.Manifest.Name, res.Manifest.ID, res.Manifest.Version, res.Manifest.Author)
	fmt.Printf("大小：%d 字节（%.1f KB）  SHA-256：%s\n", res.Size, float64(res.Size)/1024, res.SHA256)
	fmt.Printf("包内文件（%d 个，根目录即插件目录）：\n", len(res.Files))
	for _, f := range res.Files {
		fmt.Printf("  %-40s %8d B\n", f.Name, f.Size)
	}
	fmt.Println("下一步：登录官网 → 账号中心 → 发布插件 / 上传新版本，提交后等待管理员审核。")
}
