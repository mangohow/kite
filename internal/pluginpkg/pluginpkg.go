// Package pluginpkg 定义 Kite 插件包（zip）的统一规格与校验规则：
//   - 插件目录内容直接位于 zip 根目录（plugin.json / index.html 必须在根）；
//   - plugin.json 必填 id / name / version，可选描述、作者、权限、图标、minAppVersion、category 等；
//   - 限制包大小、解压体积、文件数量与路径安全，拒绝符号链接、加密条目、zip-slip 与保留文件；
//   - pluginpack（作者本地打包）与官网后端（市场审核上传）共用同一套规则，避免两边标准漂移。
package pluginpkg

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	MaxZipBytes          = 60 << 20  // 插件 zip 上限（与 Kite 客户端市场下载上限一致）
	MaxFileBytes         = 64 << 20  // 单文件解压上限
	MaxTotalUncompressed = 200 << 20 // 整包解压总量上限
	MaxFiles             = 5000      // 文件条目上限
	MaxManifestBytes     = 1 << 20   // plugin.json 上限
	MaxIconBytes         = 128 << 10 // 图标上限（与 Kite 一致）
)

var (
	idPattern      = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$`)
	permPattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)
	categoryRegexp = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,24}$`)
	agentToolNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,47}$`)
)

// AgentTool 是插件声明的 Agent 工具元数据。
type AgentTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}

// Manifest 是 plugin.json 中与官网/市场相关的字段（未知字段原样保留在 Raw 中由 Kite 读取）。
type Manifest struct {
	ID            string          `json:"id"`
	Name          string          `json:"name"`
	Version       string          `json:"version"`
	Description   string          `json:"description,omitempty"`
	Author        string          `json:"author,omitempty"`
	Homepage      string          `json:"homepage,omitempty"`
	Icon          string          `json:"icon,omitempty"`
	MinAppVersion string          `json:"minAppVersion,omitempty"`
	Category      string          `json:"category,omitempty"`
	Permissions   []string        `json:"permissions,omitempty"`
	AgentTools    []AgentTool     `json:"agentTools,omitempty"`
	Raw           json.RawMessage `json:"-"`
}

// FileEntry 描述包内一个文件（解压后大小）。
type FileEntry struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// IconAsset 是从包里提取出的站点展示图标（仅位图 png / jpeg / webp）。
type IconAsset struct {
	Name        string
	ContentType string
	Data        []byte
}

// InspectResult 是校验通过的插件包摘要。
type InspectResult struct {
	Manifest     Manifest
	ManifestRaw  []byte
	Files        []FileEntry
	ZipSize      int64
	Uncompressed int64
	Icon         *IconAsset
}

// ValidVersion 判断是否是合法语义化版本（x.y.z，可带 -pre / +build）。
func ValidVersion(v string) bool {
	return versionPattern.MatchString(strings.TrimSpace(v))
}

// ValidPluginID 判断插件 id 是否合法（小写字母/数字/. _ -，首字符为字母或数字，最长 64）。
func ValidPluginID(id string) bool { return idPattern.MatchString(id) }

// ParseManifest 解析并校验 plugin.json。返回规范化后的 Manifest 与原始 JSON。
func ParseManifest(raw []byte) (Manifest, error) {
	var m Manifest
	if len(raw) == 0 {
		return m, errors.New("plugin.json 为空")
	}
	if len(raw) > MaxManifestBytes {
		return m, fmt.Errorf("plugin.json 过大（上限 %d KB）", MaxManifestBytes/1024)
	}
	trimmed := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(trimmed, "{") {
		return m, errors.New("plugin.json 必须是 JSON 对象")
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, fmt.Errorf("plugin.json 解析失败：%v", err)
	}
	m.ID = strings.TrimSpace(m.ID)
	m.Name = strings.TrimSpace(m.Name)
	m.Version = strings.TrimSpace(m.Version)
	m.Description = strings.TrimSpace(m.Description)
	m.Author = strings.TrimSpace(m.Author)
	m.Homepage = strings.TrimSpace(m.Homepage)
	m.Icon = strings.TrimSpace(m.Icon)
	m.MinAppVersion = strings.TrimSpace(m.MinAppVersion)
	m.Category = strings.ToLower(strings.TrimSpace(m.Category))
	m.Raw = append(json.RawMessage(nil), raw...)

	if !ValidPluginID(m.ID) {
		return m, errors.New("plugin.json 的 id 无效：只能是小写字母、数字、点、下划线、连字符，且以字母或数字开头（最长 64）")
	}
	if m.Name == "" || utf8.RuneCountInString(m.Name) > 100 {
		return m, errors.New("plugin.json 的 name 不能为空，且不超过 100 个字符")
	}
	if !ValidVersion(m.Version) {
		return m, errors.New("plugin.json 的 version 必须是 x.y.z 形式的语义化版本（可带 -beta.1 / +build 后缀）")
	}
	if utf8.RuneCountInString(m.Description) > 2000 {
		return m, errors.New("plugin.json 的 description 不能超过 2000 个字符")
	}
	if utf8.RuneCountInString(m.Author) > 100 {
		return m, errors.New("plugin.json 的 author 不能超过 100 个字符")
	}
	if m.Homepage != "" {
		if len(m.Homepage) > 500 {
			return m, errors.New("homepage 不能超过 500 个字符")
		}
		u, err := url.Parse(m.Homepage)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return m, errors.New("homepage 必须是 http:// 或 https:// 开头的完整地址")
		}
	}
	if m.Icon != "" {
		if len(m.Icon) > 200 || strings.ContainsAny(m.Icon, "\\:\x00") || strings.HasPrefix(m.Icon, "/") {
			return m, errors.New("icon 必须是插件目录内的相对路径（不允许绝对路径或 ..）")
		}
		clean := filepath.ToSlash(filepath.Clean(m.Icon))
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || clean != m.Icon {
			return m, errors.New("icon 必须是规范的相对路径（如 icon.png / assets/icon.png）")
		}
		ext := strings.ToLower(filepath.Ext(clean))
		switch ext {
		case ".svg", ".png", ".jpg", ".jpeg", ".webp":
		default:
			return m, errors.New("icon 仅支持 svg / png / jpg / jpeg / webp")
		}
	}
	if m.MinAppVersion != "" && !ValidVersion(m.MinAppVersion) {
		return m, errors.New("minAppVersion 必须是 x.y.z 形式（如 0.16.0）")
	}
	if m.Category != "" && !categoryRegexp.MatchString(m.Category) {
		return m, errors.New("category 只能包含小写字母、数字、下划线、连字符（如 dev / efficiency / integration / other）")
	}
	seen := map[string]bool{}
	cleaned := make([]string, 0, len(m.Permissions))
	for _, p := range m.Permissions {
		p = strings.TrimSpace(p)
		if !permPattern.MatchString(p) {
			return m, fmt.Errorf("permissions 中的 scope 无效：%q", p)
		}
		if p != "*" && p != "" {
			// permPattern 不接受 *，保留显式拒绝；通配权限不属于市场插件规范
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		cleaned = append(cleaned, p)
	}
	if len(cleaned) > 32 {
		return m, errors.New("permissions 不能超过 32 项")
	}
	m.Permissions = cleaned
	if len(m.AgentTools) > 32 {
		return m, errors.New("agentTools 不能超过 32 项")
	}
	toolSeen := map[string]bool{}
	for i := range m.AgentTools {
		tool := &m.AgentTools[i]
		tool.Name = strings.TrimSpace(tool.Name)
		tool.Description = strings.TrimSpace(tool.Description)
		if !agentToolNamePattern.MatchString(tool.Name) {
			return m, fmt.Errorf("agentTools[%d].name 无效：%q", i, tool.Name)
		}
		if toolSeen[tool.Name] {
			return m, fmt.Errorf("agentTools 名称重复：%s", tool.Name)
		}
		toolSeen[tool.Name] = true
		if tool.Description == "" || len([]rune(tool.Description)) > 500 {
			return m, fmt.Errorf("agentTools[%d].description 需为 1–500 字符", i)
		}
		if len(tool.InputSchema) > 0 {
			var schema map[string]any
			if err := json.Unmarshal(tool.InputSchema, &schema); err != nil || schema == nil {
				return m, fmt.Errorf("agentTools[%d].inputSchema 必须是 JSON Schema 对象", i)
			}
			if len(tool.InputSchema) > 16<<10 {
				return m, fmt.Errorf("agentTools[%d].inputSchema 超过 16KB", i)
			}
		} else {
			tool.InputSchema = json.RawMessage(`{"type":"object"}`)
		}
	}
	return m, nil
}

// CheckEntryName 校验包内文件的规范化相对路径：只允许 / 分隔、不允许 .. / 绝对路径 / 盘符 / 反斜杠。
func CheckEntryName(name string) (string, error) {
	if name == "" {
		return "", errors.New("文件名为空")
	}
	if strings.ContainsRune(name, '\x00') || strings.Contains(name, "\\") {
		return "", fmt.Errorf("文件名不合法：%s", name)
	}
	if strings.HasPrefix(name, "/") || strings.Contains(name, ":") {
		return "", fmt.Errorf("不允许绝对路径或盘符：%s", name)
	}
	clean := name
	for _, seg := range strings.Split(name, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("路径包含非法片段：%s", name)
		}
		if strings.HasPrefix(seg, ".") {
			return "", fmt.Errorf("不允许隐藏文件或目录：%s", name)
		}
	}
	if clean != name {
		return "", fmt.Errorf("路径未规范化：%s", name)
	}
	return clean, nil
}

// InspectZip 打开并校验一个插件包 zip；返回清单、文件清单与可选的站点图标。
func InspectZip(path string) (*InspectResult, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Size() <= 0 {
		return nil, errors.New("文件为空")
	}
	if st.Size() > MaxZipBytes {
		return nil, fmt.Errorf("插件包过大（%.1f MB，上限 %d MB）", float64(st.Size())/(1<<20), MaxZipBytes>>20)
	}
	zr, err := zip.OpenReader(path)
	if err != nil {
		return nil, errors.New("不是有效的 zip 文件")
	}
	defer zr.Close()

	res := &InspectResult{ZipSize: st.Size()}
	var iconAsset *IconAsset
	seen := map[string]bool{}
	var manifestData []byte

	for _, f := range zr.File {
		name := f.Name
		if name == "" {
			return nil, errors.New("压缩包包含空文件名条目")
		}
		if strings.HasSuffix(name, "/") {
			// 目录条目：只做安全校验，不参与文件统计（允许但不要求存在）
			trimmed := strings.TrimSuffix(name, "/")
			if trimmed != "" {
				if _, err := CheckEntryName(trimmed); err != nil {
					return nil, err
				}
			}
			continue
		}
		clean, err := CheckEntryName(name)
		if err != nil {
			return nil, err
		}
		if seen[clean] {
			return nil, fmt.Errorf("压缩包包含重复条目：%s", clean)
		}
		seen[clean] = true
		if clean == ".install.json" {
			return nil, errors.New("压缩包不能包含 .install.json（安装来源由宿主记录）")
		}
		if f.Flags&1 != 0 {
			return nil, fmt.Errorf("不支持加密的 zip 条目：%s", clean)
		}
		if f.Method != zip.Store && f.Method != zip.Deflate {
			return nil, fmt.Errorf("不支持的压缩方式（仅 Store / Deflate）：%s", clean)
		}
		mode := f.Mode()
		if mode&os.ModeSymlink != 0 || (!mode.IsRegular() && mode.Type() != 0) {
			return nil, fmt.Errorf("不允许符号链接或特殊文件：%s", clean)
		}
		if len(res.Files) >= MaxFiles {
			return nil, fmt.Errorf("文件条目过多（上限 %d）", MaxFiles)
		}
		size := int64(f.UncompressedSize64)
		if size < 0 || size > MaxFileBytes {
			return nil, fmt.Errorf("单个文件过大：%s（上限 %d MB）", clean, MaxFileBytes>>20)
		}
		res.Uncompressed += size
		if res.Uncompressed > MaxTotalUncompressed {
			return nil, fmt.Errorf("解压后总体积过大（上限 %d MB）", MaxTotalUncompressed>>20)
		}
		res.Files = append(res.Files, FileEntry{Name: clean, Size: size})

		// 读取 plugin.json（有大小上限，防压缩炸弹声明不实）；图标在解析清单后按声明路径提取。
		if clean == "plugin.json" {
			rc, err := f.Open()
			if err != nil {
				return nil, fmt.Errorf("读取条目失败：%s（%v）", clean, err)
			}
			limited := io.LimitReader(rc, MaxManifestBytes+1)
			manifestData, err = io.ReadAll(limited)
			_ = rc.Close()
			if err != nil {
				return nil, fmt.Errorf("读取 plugin.json 失败：%v", err)
			}
			if len(manifestData) > MaxManifestBytes {
				return nil, errors.New("plugin.json 过大")
			}
		}
	}

	if !seen["plugin.json"] {
		return nil, errors.New("插件包根目录缺少 plugin.json")
	}
	if !seen["index.html"] {
		return nil, errors.New("插件包根目录缺少 index.html（插件入口页）")
	}
	m, err := ParseManifest(manifestData)
	if err != nil {
		return nil, err
	}
	res.Manifest = m
	res.ManifestRaw = manifestData

	// 校验声明的 icon 必须真实存在于包内；位图则提取为站点图标，svg 只做存在与大小检查。
	if m.Icon != "" {
		found := false
		for _, f := range zr.File {
			if f.Name != m.Icon {
				continue
			}
			found = true
			if strings.HasSuffix(f.Name, "/") {
				break
			}
			ext := strings.ToLower(filepath.Ext(m.Icon))
			rc, err := f.Open()
			if err != nil {
				return nil, fmt.Errorf("读取图标失败：%v", err)
			}
			data, err := io.ReadAll(io.LimitReader(rc, MaxIconBytes+1))
			_ = rc.Close()
			if err != nil {
				return nil, fmt.Errorf("读取图标失败：%v", err)
			}
			if len(data) > MaxIconBytes {
				return nil, fmt.Errorf("图标文件过大（上限 %d KB）", MaxIconBytes>>10)
			}
			ct := ""
			switch ext {
			case ".png":
				if len(data) < 8 || string(data[:8]) != "\x89PNG\r\n\x1a\n" {
					return nil, errors.New("icon 文件不是有效的 PNG 图片")
				}
				ct = "image/png"
			case ".jpg", ".jpeg":
				if len(data) < 3 || data[0] != 0xFF || data[1] != 0xD8 || data[2] != 0xFF {
					return nil, errors.New("icon 文件不是有效的 JPEG 图片")
				}
				ct = "image/jpeg"
			case ".webp":
				if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
					return nil, errors.New("icon 文件不是有效的 WebP 图片")
				}
				ct = "image/webp"
			case ".svg":
				ct = ""
			}
			if ct != "" {
				iconAsset = &IconAsset{Name: m.Icon, ContentType: ct, Data: data}
			}
			break
		}
		if !found {
			return nil, fmt.Errorf("plugin.json 声明的 icon 文件不存在：%s", m.Icon)
		}
	}
	res.Icon = iconAsset
	return res, nil
}

// Result 是 WriteZip 的产物信息。
type Result struct {
	Path       string
	Size       int64
	SHA256     string
	Manifest   Manifest
	Files      []FileEntry
	ZipEntries []string
}

// WriteZip 把插件目录打包成符合规范的 <id>-<version>.zip（目录内容直接位于 zip 根，路径按字典序）。
// outPath 若以路径分隔符结尾或为已存在目录，则自动在其中生成 <id>-<version>.zip。
func WriteZip(dir, outPath string) (*Result, error) {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("插件目录不存在：%s", dir)
	}
	manifestRaw, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	if err != nil {
		return nil, errors.New("插件目录缺少 plugin.json")
	}
	m, err := ParseManifest(manifestRaw)
	if err != nil {
		return nil, err
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	// 收集文件（按规范化路径排序，保证输出稳定）
	type srcFile struct {
		rel  string
		abs  string
		info os.FileInfo
	}
	var files []srcFile
	total := int64(0)
	err = filepath.WalkDir(absDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == absDir {
			return nil
		}
		rel, err := filepath.Rel(absDir, p)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if d.IsDir() {
			// 跳过 .git / node_modules 之类常见非插件目录（但保留 vendor）
			base := filepath.Base(p)
			if strings.HasPrefix(base, ".") || base == "node_modules" {
				return filepath.SkipDir
			}
			if _, err := CheckEntryName(relSlash); err != nil {
				return err
			}
			return nil
		}
		if strings.HasPrefix(filepath.Base(p), ".") {
			if filepath.Base(p) == ".install.json" {
				return errors.New("插件目录不能包含 .install.json（由宿主记录安装来源）")
			}
			return nil // 跳过隐藏文件（如 .DS_Store / .env），避免误打包
		}
		if _, err := CheckEntryName(relSlash); err != nil {
			return err
		}
		li, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if li.Mode()&os.ModeSymlink != 0 || !li.Mode().IsRegular() {
			return fmt.Errorf("不允许符号链接或特殊文件：%s", relSlash)
		}
		if len(files) >= MaxFiles {
			return fmt.Errorf("文件过多（上限 %d）", MaxFiles)
		}
		if li.Size() > MaxFileBytes {
			return fmt.Errorf("单个文件过大：%s（上限 %d MB）", relSlash, MaxFileBytes>>20)
		}
		total += li.Size()
		if total > MaxTotalUncompressed {
			return fmt.Errorf("插件目录总体积过大（上限 %d MB）", MaxTotalUncompressed>>20)
		}
		files = append(files, srcFile{rel: relSlash, abs: p, info: li})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].rel < files[j].rel })
	hasManifest, hasIndex := false, false
	for _, f := range files {
		if f.rel == "plugin.json" {
			hasManifest = true
		}
		if f.rel == "index.html" {
			hasIndex = true
		}
	}
	if !hasManifest || !hasIndex {
		return nil, errors.New("插件目录根目录需要 index.html 入口页与 plugin.json")
	}
	if m.Icon != "" {
		found := false
		for _, f := range files {
			if f.rel == m.Icon {
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("plugin.json 声明的 icon 文件不存在：%s", m.Icon)
		}
	}

	dst := outPath
	if dst == "" {
		dst = "."
	}
	stDst, stErr := os.Stat(dst)
	asDir := (stErr == nil && stDst.IsDir()) || strings.HasSuffix(dst, string(os.PathSeparator)) || strings.HasSuffix(dst, "/") ||
		(stErr != nil && !strings.HasSuffix(strings.ToLower(dst), ".zip"))
	if asDir {
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return nil, err
		}
		dst = filepath.Join(dst, m.ID+"-"+m.Version+".zip")
	} else {
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return nil, err
		}
	}
	absOut, err := filepath.Abs(dst)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(absOut, absDir+string(os.PathSeparator)) {
		return nil, errors.New("输出文件不能放在插件目录内部（会被打进包或触发重复扫描）")
	}
	tmp := absOut + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return nil, err
	}
	zw := zip.NewWriter(f)
	for _, sf := range files {
		hdr, err := zip.FileInfoHeader(sf.info)
		if err != nil {
			_ = zw.Close()
			_ = f.Close()
			_ = os.Remove(tmp)
			return nil, err
		}
		hdr.Name = sf.rel
		hdr.Method = zip.Deflate
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			_ = zw.Close()
			_ = f.Close()
			_ = os.Remove(tmp)
			return nil, err
		}
		in, err := os.Open(sf.abs)
		if err != nil {
			_ = zw.Close()
			_ = f.Close()
			_ = os.Remove(tmp)
			return nil, err
		}
		_, err = io.Copy(w, in)
		_ = in.Close()
		if err != nil {
			_ = zw.Close()
			_ = f.Close()
			_ = os.Remove(tmp)
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return nil, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	if err := os.Rename(tmp, absOut); err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	if st, err := os.Stat(absOut); err == nil && st.Size() > MaxZipBytes {
		_ = os.Remove(absOut)
		return nil, fmt.Errorf("打出的插件包过大（%.1f MB，上限 %d MB）", float64(st.Size())/(1<<20), MaxZipBytes>>20)
	}
	inspected, err := InspectZip(absOut)
	if err != nil {
		_ = os.Remove(absOut)
		return nil, fmt.Errorf("生成的插件包未通过自检：%v", err)
	}
	sum, size, err := FileSHA256(absOut)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(inspected.Files))
	for _, f := range inspected.Files {
		names = append(names, f.Name)
	}
	return &Result{Path: absOut, Size: size, SHA256: sum, Manifest: inspected.Manifest, Files: inspected.Files, ZipEntries: names}, nil
}

// FileSHA256 计算文件 sha256 与小大。
func FileSHA256(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// CompareVersions 比较两个语义化版本：a<b 返回 -1，相等 0，a>b 返回 1。
func CompareVersions(a, b string) int {
	pa, prea := splitVersion(a)
	pb, preb := splitVersion(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	if prea == preb {
		return 0
	}
	if prea == "" {
		return 1 // 正式版高于预发布
	}
	if preb == "" {
		return -1
	}
	ia, ib := strings.Split(prea, "."), strings.Split(preb, ".")
	for i := 0; i < len(ia) && i < len(ib); i++ {
		na, oka := parseUint(ia[i])
		nb, okb := parseUint(ib[i])
		switch {
		case oka && okb:
			if na != nb {
				if na < nb {
					return -1
				}
				return 1
			}
		case oka && !okb:
			return -1
		case !oka && okb:
			return 1
		default:
			if ia[i] != ib[i] {
				if ia[i] < ib[i] {
					return -1
				}
				return 1
			}
		}
	}
	if len(ia) < len(ib) {
		return -1
	}
	if len(ia) > len(ib) {
		return 1
	}
	return 0
}

func splitVersion(v string) ([3]uint64, string) {
	v = strings.TrimSpace(v)
	if i := strings.IndexAny(v, "+"); i >= 0 {
		v = v[:i]
	}
	pre := ""
	if i := strings.Index(v, "-"); i >= 0 {
		pre = v[i+1:]
		v = v[:i]
	}
	var out [3]uint64
	parts := strings.Split(v, ".")
	for i := 0; i < len(parts) && i < 3; i++ {
		out[i], _ = parseUint(parts[i])
	}
	return out, pre
}

func parseUint(s string) (uint64, bool) {
	if s == "" {
		return 0, false
	}
	var n uint64
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
		n = n*10 + uint64(r-'0')
	}
	return n, true
}
