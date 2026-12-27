package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/fsnotify/fsnotify"
)

// 用户授权目录读写（scope: filesystem）。
//
//	POST /api/fs/pick      弹出系统对话框，用户选择后生成 grantId（持久化在插件数据目录）
//	GET  /api/fs/grants    列出本插件的授权
//	POST /api/fs/revoke    撤销授权（同时关闭该授权的 watcher）
//	POST /api/fs/list|stat|read|write|mkdir|rename|remove
//	GET  /api/fs/download  流式下载；POST /api/fs/upload 流式上传
//	流通道 /api/stream kind: fs.watch 监听变更（recursive 可选）
//
// 所有路径操作只接受 grantId + 相对路径，不接受任意绝对路径；
// 解析时校验根目录前缀与符号链接逃逸。删除默认移入宿主回收目录（可 permanent 明确直删）。

const (
	fsMaxGrants       = 64
	fsMaxListEntries  = 2000
	fsMaxListEntriesH = 10000
	fsMaxReadBytes    = 64 << 20
	fsDefaultReadMax  = 16 << 20
	fsMaxWriteBytes   = 64 << 20
	fsMaxUploadBytes  = 512 << 20
)

type fsGrant struct {
	ID        string `json:"grantId"`
	Path      string `json:"path"`
	Mode      string `json:"mode"`   // file | directory
	Access    string `json:"access"` // read | write
	CreatedAt int64  `json:"createdAt"`
}

type fsGrantFile struct {
	Grants []fsGrant `json:"grants"`
}

var (
	fsGrantMu    sync.Mutex
	fsPickFunc   = func(opts mygo.OpenDialogOptions) ([]string, error) { return dialogOpenFunc(opts) }
	fsWatchersMu sync.Mutex
	fsWatchers   = map[string]fsWatchEntry{} // key: owner\x00grantID\x00watchID
)

type fsWatchEntry struct {
	owner   string
	grantID string
	cancel  func()
}

func fsGrantsPath(owner string) string {
	dir := filepath.Join(configDir(), "plugin-data", owner)
	_ = os.MkdirAll(dir, 0o700)
	return filepath.Join(dir, "fs-grants.json")
}

func loadFSGrants(owner string) []fsGrant {
	b, err := os.ReadFile(fsGrantsPath(owner))
	if err != nil {
		return nil
	}
	var f fsGrantFile
	if json.Unmarshal(b, &f) != nil {
		return nil
	}
	return f.Grants
}

func writeFSGrants(owner string, grants []fsGrant) error {
	b, err := json.MarshalIndent(fsGrantFile{Grants: grants}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(fsGrantsPath(owner), b, 0o600)
}

func findFSGrant(owner, grantID string) (*fsGrant, error) {
	grantID = strings.TrimSpace(grantID)
	if grantID == "" {
		return nil, errors.New("缺少 grantId")
	}
	fsGrantMu.Lock()
	defer fsGrantMu.Unlock()
	for _, g := range loadFSGrants(owner) {
		if g.ID == grantID {
			cp := g
			return &cp, nil
		}
	}
	return nil, errors.New("授权不存在或已撤销，请重新选择文件或目录")
}

func fsCanonicalPath(p string) (string, error) {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Abs(real)
	}
	parent := filepath.Dir(p)
	if realParent, err := filepath.EvalSymlinks(parent); err == nil {
		abs, aerr := filepath.Abs(filepath.Join(realParent, filepath.Base(p)))
		if aerr == nil {
			return abs, nil
		}
	}
	return filepath.Abs(p)
}

func fsIsWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return !filepath.IsAbs(rel)
}

func fsSamePath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}

// fsResolveGrantPath 把相对路径解析为 grant 范围内的安全绝对路径（校验符号链接）。
func fsResolveGrantPath(g *fsGrant, rel string) (string, error) {
	if g == nil {
		return "", errors.New("缺少授权")
	}
	rel = strings.TrimSpace(rel)
	if strings.ContainsRune(rel, 0) {
		return "", errors.New("路径包含非法字符")
	}
	if filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "\\") {
		return "", errors.New("只接受相对于授权的路径")
	}
	rel = filepath.FromSlash(rel)
	root := g.Path
	if g.Mode == "file" {
		if rel != "" && rel != "." && !fsSamePath(filepath.Base(root), rel) {
			return "", errors.New("该授权只能访问所选文件")
		}
		parent := filepath.Dir(root)
		realParent, err := filepath.EvalSymlinks(parent)
		if err != nil {
			return "", errors.New("授权文件所在目录不可用")
		}
		rootAbs, aerr := filepath.Abs(root)
		realParentAbs, berr := filepath.Abs(realParent)
		if aerr != nil || berr != nil || !fsSamePath(filepath.Dir(rootAbs), realParentAbs) {
			return "", errors.New("授权文件路径已变化，请重新选择")
		}
		if linfo, lerr := os.Lstat(root); lerr == nil {
			if linfo.Mode()&os.ModeSymlink != 0 {
				return "", errors.New("授权文件被替换为符号链接，已拒绝访问")
			}
			if linfo.IsDir() {
				return "", errors.New("授权文件路径是目录，请以目录模式重新授权")
			}
		} else if !os.IsNotExist(lerr) {
			return "", errors.New("无法访问授权文件")
		}
		return root, nil
	}
	target := root
	if rel != "" && rel != "." {
		target = filepath.Join(root, rel)
	}
	target = filepath.Clean(target)
	if !fsIsWithin(root, target) {
		return "", errors.New("路径超出授权目录")
	}
	// 逐级校验已存在部分（含符号链接）不逃出根目录。
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", errors.New("授权目录不存在或不可访问")
	}
	probe := target
	for {
		if _, err := os.Lstat(probe); err == nil {
			realProbe, rerr := filepath.EvalSymlinks(probe)
			if rerr != nil {
				return "", errors.New("无法解析路径")
			}
			if !fsIsWithin(realRoot, realProbe) {
				return "", errors.New("路径解析后超出授权目录")
			}
			break
		}
		next := filepath.Dir(probe)
		if next == probe {
			break
		}
		probe = next
	}
	return target, nil
}

func fsRelForGrant(g *fsGrant, abs string) string {
	if g.Mode == "file" {
		return filepath.Base(g.Path)
	}
	rel, err := filepath.Rel(g.Path, abs)
	if err != nil || rel == "." {
		return ""
	}
	return filepath.ToSlash(rel)
}

type fsEntry struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	Mode      string `json:"mode"`
	ModTime   int64  `json:"modTime"`
	IsDir     bool   `json:"isDir"`
	IsSymlink bool   `json:"symlink,omitempty"`
}

func fsEntryFor(g *fsGrant, abs string, info os.FileInfo) fsEntry {
	mode := "file"
	if info.IsDir() {
		mode = "dir"
	} else if info.Mode()&os.ModeSymlink != 0 {
		mode = "symlink"
	}
	return fsEntry{
		Name:      info.Name(),
		Path:      fsRelForGrant(g, abs),
		Size:      info.Size(),
		Mode:      mode,
		ModTime:   info.ModTime().Unix(),
		IsDir:     info.IsDir(),
		IsSymlink: info.Mode()&os.ModeSymlink != 0,
	}
}

// ---------- 路由注册与通用处理 ----------

func registerFSRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/fs/pick", handleFSPick)
	mux.HandleFunc("/api/fs/grants", handleFSGrants)
	mux.HandleFunc("/api/fs/revoke", handleFSRevoke)
	mux.HandleFunc("/api/fs/list", handleFSList)
	mux.HandleFunc("/api/fs/stat", handleFSStat)
	mux.HandleFunc("/api/fs/read", handleFSRead)
	mux.HandleFunc("/api/fs/write", handleFSWrite)
	mux.HandleFunc("/api/fs/mkdir", handleFSMkdir)
	mux.HandleFunc("/api/fs/rename", handleFSRename)
	mux.HandleFunc("/api/fs/remove", handleFSRemove)
	mux.HandleFunc("/api/fs/download", handleFSDownload)
	mux.HandleFunc("/api/fs/upload", handleFSUpload)
}

func fsRequireOwner(w http.ResponseWriter, r *http.Request) (string, bool) {
	owner, err := pluginOwner(r)
	if err != nil || owner == "" || !pluginIDValid(owner) {
		writeErr(w, http.StatusForbidden, errors.New("仅插件可调用文件系统能力"))
		return "", false
	}
	if !pluginRuntimeAllows(owner, "filesystem") {
		writeErr(w, http.StatusForbidden, errors.New("插件未声明 filesystem 权限"))
		return "", false
	}
	return owner, true
}

// ---------- grant 管理 ----------

func handleFSPick(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, ok := fsRequireOwner(w, r)
	if !ok {
		return
	}
	if headlessMode {
		writeErr(w, http.StatusServiceUnavailable, errors.New("无界面模式（--serve）下不可用文件对话框"))
		return
	}
	var in struct {
		Mode        string `json:"mode"`
		Access      string `json:"access"`
		Title       string `json:"title"`
		Multiple    bool   `json:"multiple"`
		DefaultPath string `json:"defaultPath"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode == "" {
		mode = "file"
	}
	if mode != "file" && mode != "directory" && mode != "save" {
		writeErr(w, http.StatusBadRequest, errors.New("mode 仅支持 file / directory / save"))
		return
	}
	access := strings.ToLower(strings.TrimSpace(in.Access))
	if access == "" {
		access = "read"
	}
	if access != "read" && access != "write" {
		writeErr(w, http.StatusBadRequest, errors.New("access 仅支持 read / write"))
		return
	}
	storedMode := mode
	if storedMode == "save" {
		storedMode = "file"
	}
	opts := mygo.OpenDialogOptions{
		Title:       truncateStr(strings.TrimSpace(in.Title), 80),
		Directory:   mode == "directory",
		Multiple:    in.Multiple && mode != "directory",
		DefaultPath: strings.TrimSpace(in.DefaultPath),
	}
	if opts.Title == "" {
		if mode == "directory" {
			opts.Title = "选择要授权的目录"
		} else {
			opts.Title = "选择要授权的文件"
		}
	}
	paths, err := fsPickFunc(opts)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("打开文件选择框失败：%w", err))
		return
	}
	if len(paths) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"grants": []fsGrant{}, "cancelled": true})
		return
	}
	if len(paths) > 16 {
		paths = paths[:16]
	}
	fsGrantMu.Lock()
	defer fsGrantMu.Unlock()
	grants := loadFSGrants(owner)
	added := make([]fsGrant, 0, len(paths))
	for _, raw := range paths {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		abs, err := filepath.Abs(raw)
		if err != nil {
			continue
		}
		canonical, err := fsCanonicalPath(abs)
		if err != nil {
			continue
		}
		info, serr := os.Stat(canonical)
		if serr == nil {
			if mode == "directory" && !info.IsDir() {
				continue
			}
			if mode != "directory" && info.IsDir() {
				// 选择目录但模式为文件时自动拒绝，避免误授权。
				continue
			}
		} else if mode == "directory" {
			continue
		}
		if storedMode == "file" && serr != nil {
			// save 模式允许尚不存在的文件，但父目录必须存在。
			parent, perr := filepath.EvalSymlinks(filepath.Dir(canonical))
			if perr != nil {
				continue
			}
			canonical = filepath.Join(parent, filepath.Base(canonical))
		}
		if len(grants) >= fsMaxGrants {
			writeErr(w, http.StatusBadRequest, errors.New("授权数量已达上限（64 个），请先撤销不用的授权"))
			return
		}
		g := fsGrant{
			ID:        "fs_" + randomHex(8),
			Path:      canonical,
			Mode:      storedMode,
			Access:    access,
			CreatedAt: time.Now().Unix(),
		}
		grants = append(grants, g)
		added = append(added, g)
	}
	if err := writeFSGrants(owner, grants); err != nil {
		writeErr(w, http.StatusInternalServerError, errors.New("保存授权失败"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"grants": added})
}

func handleFSGrants(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	owner, ok := fsRequireOwner(w, r)
	if !ok {
		return
	}
	fsGrantMu.Lock()
	grants := loadFSGrants(owner)
	fsGrantMu.Unlock()
	if grants == nil {
		grants = []fsGrant{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"grants": grants})
}

func handleFSRevoke(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, ok := fsRequireOwner(w, r)
	if !ok {
		return
	}
	var in struct {
		GrantID string `json:"grantId"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	grantID := strings.TrimSpace(in.GrantID)
	if grantID == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少 grantId"))
		return
	}
	fsGrantMu.Lock()
	grants := loadFSGrants(owner)
	filtered := make([]fsGrant, 0, len(grants))
	removed := false
	for _, g := range grants {
		if g.ID == grantID {
			removed = true
			continue
		}
		filtered = append(filtered, g)
	}
	var werr error
	if removed {
		werr = writeFSGrants(owner, filtered)
	}
	fsGrantMu.Unlock()
	if werr != nil {
		writeErr(w, http.StatusInternalServerError, errors.New("保存授权失败"))
		return
	}
	closeFSWatches(owner, grantID)
	writeJSON(w, http.StatusOK, map[string]any{"grantId": grantID, "revoked": removed})
}

// ---------- 文件操作 ----------

func handleFSList(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, ok := fsRequireOwner(w, r)
	if !ok {
		return
	}
	var in struct {
		GrantID   string `json:"grantId"`
		Path      string `json:"path"`
		Recursive bool   `json:"recursive"`
		Max       int    `json:"maxEntries"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	g, err := findFSGrant(owner, in.GrantID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	target, err := fsResolveGrantPath(g, in.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	info, err := os.Stat(target)
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("路径不存在"))
		return
	}
	limit := in.Max
	if limit <= 0 {
		limit = fsMaxListEntries
	}
	if limit > fsMaxListEntriesH {
		limit = fsMaxListEntriesH
	}
	entries := make([]fsEntry, 0, 32)
	truncated := false
	addDir := func(abs string) error {
		dirents, err := os.ReadDir(abs)
		if err != nil {
			return err
		}
		sort.Slice(dirents, func(i, j int) bool { return strings.ToLower(dirents[i].Name()) < strings.ToLower(dirents[j].Name()) })
		for _, de := range dirents {
			if len(entries) >= limit {
				truncated = true
				return nil
			}
			fi, ierr := os.Lstat(filepath.Join(abs, de.Name()))
			if ierr != nil {
				continue
			}
			entries = append(entries, fsEntryFor(g, filepath.Join(abs, de.Name()), fi))
		}
		return nil
	}
	if !info.IsDir() {
		entries = append(entries, fsEntryFor(g, target, info))
	} else if !in.Recursive {
		if err := addDir(target); err != nil {
			writeErr(w, http.StatusBadRequest, errors.New("读取目录失败"))
			return
		}
	} else {
		walkErr := filepath.WalkDir(target, func(p string, d os.DirEntry, werr error) error {
			if werr != nil {
				if p == target {
					return werr
				}
				return nil
			}
			if p == target {
				return nil
			}
			if len(entries) >= limit {
				truncated = true
				return filepath.SkipAll
			}
			fi, ierr := d.Info()
			if ierr != nil {
				return nil
			}
			entries = append(entries, fsEntryFor(g, p, fi))
			return nil
		})
		if walkErr != nil && len(entries) == 0 {
			writeErr(w, http.StatusBadRequest, errors.New("读取目录失败"))
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "truncated": truncated})
}

func handleFSStat(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, ok := fsRequireOwner(w, r)
	if !ok {
		return
	}
	var in struct {
		GrantID string `json:"grantId"`
		Path    string `json:"path"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	g, err := findFSGrant(owner, in.GrantID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	target, err := fsResolveGrantPath(g, in.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	info, err := os.Stat(target)
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("路径不存在"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"entry": fsEntryFor(g, target, info)})
}

func handleFSRead(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, ok := fsRequireOwner(w, r)
	if !ok {
		return
	}
	var in struct {
		GrantID  string `json:"grantId"`
		Path     string `json:"path"`
		Binary   bool   `json:"binary"`
		MaxBytes int64  `json:"maxBytes"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	g, err := findFSGrant(owner, in.GrantID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	target, err := fsResolveGrantPath(g, in.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	info, err := os.Stat(target)
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("文件不存在"))
		return
	}
	if info.IsDir() {
		writeErr(w, http.StatusBadRequest, errors.New("目标是目录，不能按文件读取"))
		return
	}
	limit := in.MaxBytes
	if limit <= 0 {
		limit = fsDefaultReadMax
	}
	if limit > fsMaxReadBytes {
		limit = fsMaxReadBytes
	}
	f, err := os.Open(target)
	if err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("打开文件失败"))
		return
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("读取文件失败"))
		return
	}
	truncated := int64(len(raw)) > limit
	if truncated {
		raw = raw[:limit]
	}
	out := map[string]any{
		"path":      fsRelForGrant(g, target),
		"size":      len(raw),
		"fileSize":  info.Size(),
		"truncated": truncated,
	}
	if in.Binary || !utf8.Valid(raw) {
		out["encoding"] = "base64"
		out["base64"] = base64.StdEncoding.EncodeToString(raw)
	} else {
		out["encoding"] = "utf8"
		out["text"] = string(raw)
	}
	writeJSON(w, http.StatusOK, out)
}

func handleFSWrite(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, ok := fsRequireOwner(w, r)
	if !ok {
		return
	}
	var in struct {
		GrantID       string `json:"grantId"`
		Path          string `json:"path"`
		Text          string `json:"text"`
		ContentBase64 string `json:"contentBase64"`
		Append        bool   `json:"append"`
		CreateDirs    *bool  `json:"createDirs"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	g, err := findFSGrant(owner, in.GrantID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if g.Access != "write" {
		writeErr(w, http.StatusForbidden, errors.New("该授权为只读，不能写入（请以 write 权限重新选择）"))
		return
	}
	if strings.TrimSpace(in.Path) == "" && g.Mode != "file" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少 path"))
		return
	}
	target, err := fsResolveGrantPath(g, in.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var data []byte
	if in.ContentBase64 != "" {
		data, err = base64.StdEncoding.DecodeString(in.ContentBase64)
		if err != nil {
			writeErr(w, http.StatusBadRequest, errors.New("contentBase64 无效"))
			return
		}
	} else {
		data = []byte(in.Text)
	}
	if len(data) > fsMaxWriteBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, errors.New("写入内容超过上限（64MB），大文件请使用 upload 流式上传"))
		return
	}
	createDirs := true
	if in.CreateDirs != nil {
		createDirs = *in.CreateDirs
	}
	if createDirs && g.Mode != "file" {
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			writeErr(w, http.StatusBadRequest, errors.New("创建父目录失败"))
			return
		}
	}
	flags := os.O_CREATE | os.O_WRONLY
	if in.Append {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(target, flags, 0o644)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("打开写入目标失败：%w", err))
		return
	}
	n, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		writeErr(w, http.StatusInternalServerError, errors.New("写入文件失败"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": fsRelForGrant(g, target), "size": n, "appended": in.Append})
}

func handleFSMkdir(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, ok := fsRequireOwner(w, r)
	if !ok {
		return
	}
	var in struct {
		GrantID   string `json:"grantId"`
		Path      string `json:"path"`
		Recursive bool   `json:"recursive"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	g, err := findFSGrant(owner, in.GrantID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if g.Access != "write" {
		writeErr(w, http.StatusForbidden, errors.New("该授权为只读，不能创建目录"))
		return
	}
	if g.Mode == "file" || strings.TrimSpace(in.Path) == "" || strings.TrimSpace(in.Path) == "." {
		writeErr(w, http.StatusBadRequest, errors.New("缺少要创建的目录"))
		return
	}
	target, err := fsResolveGrantPath(g, in.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if in.Recursive {
		err = os.MkdirAll(target, 0o755)
	} else {
		err = os.Mkdir(target, 0o755)
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("创建目录失败：%w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": fsRelForGrant(g, target), "created": true})
}

func handleFSRename(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, ok := fsRequireOwner(w, r)
	if !ok {
		return
	}
	var in struct {
		GrantID string `json:"grantId"`
		From    string `json:"from"`
		To      string `json:"to"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	g, err := findFSGrant(owner, in.GrantID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if g.Access != "write" {
		writeErr(w, http.StatusForbidden, errors.New("该授权为只读，不能重命名"))
		return
	}
	if g.Mode == "file" && strings.TrimSpace(in.From) == "" {
		in.From = filepath.Base(g.Path)
	}
	if strings.TrimSpace(in.From) == "" || strings.TrimSpace(in.To) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少 from / to"))
		return
	}
	from, err := fsResolveGrantPath(g, in.From)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	to, err := fsResolveGrantPath(g, in.To)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if fsSamePath(from, g.Path) && g.Mode == "directory" {
		writeErr(w, http.StatusBadRequest, errors.New("不能重命名授权根目录"))
		return
	}
	if err := os.Rename(from, to); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("重命名失败：%w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"from": fsRelForGrant(g, from), "to": fsRelForGrant(g, to), "renamed": true})
}

func handleFSRemove(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, ok := fsRequireOwner(w, r)
	if !ok {
		return
	}
	var in struct {
		GrantID   string `json:"grantId"`
		Path      string `json:"path"`
		Recursive bool   `json:"recursive"`
		Permanent bool   `json:"permanent"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	g, err := findFSGrant(owner, in.GrantID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if g.Access != "write" {
		writeErr(w, http.StatusForbidden, errors.New("该授权为只读，不能删除"))
		return
	}
	if strings.TrimSpace(in.Path) == "" || strings.TrimSpace(in.Path) == "." {
		writeErr(w, http.StatusBadRequest, errors.New("不能删除授权根目录"))
		return
	}
	if g.Mode == "file" && fsSamePath(filepath.Base(g.Path), in.Path) {
		writeErr(w, http.StatusBadRequest, errors.New("不能删除授权根文件"))
		return
	}
	target, err := fsResolveGrantPath(g, in.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	info, err := os.Lstat(target)
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("路径不存在"))
		return
	}
	if in.Permanent {
		if info.IsDir() {
			if !in.Recursive {
				writeErr(w, http.StatusBadRequest, errors.New("删除目录需要 recursive: true"))
				return
			}
			err = os.RemoveAll(target)
		} else {
			err = os.Remove(target)
		}
		if err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("删除失败：%w", err))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"path": fsRelForGrant(g, target), "removed": true, "permanent": true})
		return
	}
	// 默认移入宿主回收目录，便于用户手动恢复。
	trashDir := filepath.Join(configDir(), "trash", owner, g.ID)
	if err := os.MkdirAll(trashDir, 0o700); err != nil {
		writeErr(w, http.StatusInternalServerError, errors.New("创建回收目录失败"))
		return
	}
	dest := filepath.Join(trashDir, fmt.Sprintf("%d-%s", time.Now().UnixMilli(), info.Name()))
	if _, err := os.Lstat(dest); err == nil {
		dest = filepath.Join(trashDir, fmt.Sprintf("%d-%s-%s", time.Now().UnixMilli(), randomHex(4), info.Name()))
	}
	if err := os.Rename(target, dest); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("移至回收目录失败（跨磁盘时请使用 permanent: true）：%w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": fsRelForGrant(g, target), "removed": true, "trashed": true})
}

func handleFSDownload(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	owner, ok := fsRequireOwner(w, r)
	if !ok {
		return
	}
	grantID := r.URL.Query().Get("grantId")
	rel := r.URL.Query().Get("path")
	g, err := findFSGrant(owner, grantID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	target, err := fsResolveGrantPath(g, rel)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	info, err := os.Stat(target)
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("文件不存在"))
		return
	}
	if info.IsDir() {
		writeErr(w, http.StatusBadRequest, errors.New("不能下载目录"))
		return
	}
	f, err := os.Open(target)
	if err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("打开文件失败"))
		return
	}
	defer f.Close()
	name := info.Name()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name))
	w.Header().Set("X-Kite-FS-Path", url.PathEscape(fsRelForGrant(g, target)))
	http.ServeContent(w, r, name, info.ModTime(), f)
}

func handleFSUpload(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, ok := fsRequireOwner(w, r)
	if !ok {
		return
	}
	grantID := r.URL.Query().Get("grantId")
	rel := r.URL.Query().Get("path")
	g, err := findFSGrant(owner, grantID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if g.Access != "write" {
		writeErr(w, http.StatusForbidden, errors.New("该授权为只读，不能上传"))
		return
	}
	if strings.TrimSpace(rel) == "" && g.Mode != "file" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少 path"))
		return
	}
	target, err := fsResolveGrantPath(g, rel)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	dir := filepath.Dir(target)
	if g.Mode != "file" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			writeErr(w, http.StatusBadRequest, errors.New("创建父目录失败"))
			return
		}
	}
	tmp, err := os.CreateTemp(dir, ".kite-up-*")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, errors.New("创建上传临时文件失败"))
		return
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	n, copyErr := io.Copy(tmp, io.LimitReader(r.Body, fsMaxUploadBytes+1))
	if copyErr != nil {
		writeErr(w, http.StatusBadRequest, errors.New("读取上传内容失败"))
		return
	}
	if n > fsMaxUploadBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, errors.New("上传内容超过上限（512MB）"))
		return
	}
	if err := tmp.Close(); err != nil {
		writeErr(w, http.StatusInternalServerError, errors.New("写入上传文件失败"))
		return
	}
	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(target)
		if err2 := os.Rename(tmpName, target); err2 != nil {
			writeErr(w, http.StatusInternalServerError, errors.New("保存上传文件失败"))
			return
		}
	}
	cleanup = false
	writeJSON(w, http.StatusOK, map[string]any{"path": fsRelForGrant(g, target), "size": n})
}

// ---------- watcher（经流通道 fs.watch） ----------

func fsWatchKey(owner, grantID, watchID string) string {
	return owner + "\x00" + grantID + "\x00" + watchID
}

func fsRegistryAdd(key string, e fsWatchEntry) {
	fsWatchersMu.Lock()
	fsWatchers[key] = e
	fsWatchersMu.Unlock()
}

func fsRegistryRemove(key string) {
	fsWatchersMu.Lock()
	delete(fsWatchers, key)
	fsWatchersMu.Unlock()
}

func closeFSWatches(owner, grantID string) {
	fsWatchersMu.Lock()
	var cancels []func()
	for key, e := range fsWatchers {
		if e.owner == owner && e.grantID == grantID {
			delete(fsWatchers, key)
			if e.cancel != nil {
				cancels = append(cancels, e.cancel)
			}
		}
	}
	fsWatchersMu.Unlock()
	for _, fn := range cancels {
		fn()
	}
}

func fsEventName(op fsnotify.Op) string {
	switch {
	case op&fsnotify.Create != 0:
		return "create"
	case op&fsnotify.Write != 0:
		return "write"
	case op&fsnotify.Remove != 0:
		return "remove"
	case op&fsnotify.Rename != 0:
		return "rename"
	case op&fsnotify.Chmod != 0:
		return "chmod"
	}
	return "change"
}

func (sc *streamConn) openFSWatchChannel(msg streamIn) {
	if !pluginRuntimeAllows(sc.owner, "filesystem") {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "插件未声明 filesystem 权限"})
		return
	}
	g, err := findFSGrant(sc.owner, msg.GrantID)
	if err != nil {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: err.Error()})
		return
	}
	target, err := fsResolveGrantPath(g, msg.Path)
	if err != nil {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: err.Error()})
		return
	}
	info, err := os.Stat(target)
	if err != nil {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "监听路径不存在"})
		return
	}
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "创建文件监听失败"})
		return
	}
	watchDir := target
	if !info.IsDir() {
		watchDir = filepath.Dir(target)
	}
	addDir := func(dir string) {
		_ = watcher.Add(dir)
	}
	if info.IsDir() {
		if msg.Recursive {
			_ = filepath.WalkDir(target, func(p string, d os.DirEntry, werr error) error {
				if werr == nil && d.IsDir() {
					addDir(p)
				}
				return nil
			})
		} else {
			addDir(target)
		}
	} else {
		addDir(watchDir)
	}

	watchCh := make(chan struct{})
	var closeOnce sync.Once
	var stopWatcher = func() {
		closeOnce.Do(func() {
			close(watchCh)
			_ = watcher.Close()
		})
	}
	watchID := msg.ID
	regKey := fsWatchKey(sc.owner, msg.GrantID, watchID)
	revoke := func() {
		stopWatcher()
		sc.removeChannel(msg.ID)
		sc.emitClose(msg.ID, 0, "授权已撤销", nil)
	}
	ch := &streamChannel{id: msg.ID}
	ch.closeFn = func() {
		fsRegistryRemove(regKey)
		stopWatcher()
	}
	if !sc.addChannel(msg.ID, ch) {
		stopWatcher()
		sc.emit(streamOut{Op: "error", ID: msg.ID, Message: "通道 id 已存在"})
		return
	}
	fsRegistryAdd(regKey, fsWatchEntry{owner: sc.owner, grantID: msg.GrantID, cancel: revoke})
	sc.emit(streamOut{Op: "opened", ID: msg.ID})

	scopedInTarget := func(p string) bool {
		if g.Mode == "file" {
			return fsSamePath(p, g.Path)
		}
		if info.IsDir() {
			return fsIsWithin(target, p)
		}
		return fsSamePath(p, target)
	}
	go func() {
		defer fsRegistryRemove(regKey)
		for {
			select {
			case <-watchCh:
				return
			case ev, ok := <-watcher.Events:
				if !ok {
					return
				}
				evPath := filepath.Clean(ev.Name)
				if !scopedInTarget(evPath) {
					// 文件模式下忽略同目录兄弟文件事件；目录递归新增子目录时也确保在根内。
					continue
				}
				if msg.Recursive && info.IsDir() && ev.Op&fsnotify.Create != 0 {
					if st, serr := os.Stat(evPath); serr == nil && st.IsDir() {
						_ = filepath.WalkDir(evPath, func(p string, d os.DirEntry, werr error) error {
							if werr == nil && d.IsDir() {
								addDir(p)
							}
							return nil
						})
					}
				}
				payload, _ := json.Marshal(map[string]any{
					"event":  fsEventName(ev.Op),
					"events": ev.Op.String(),
					"path":   fsRelForGrant(g, evPath),
					"name":   filepath.Base(evPath),
				})
				sc.emitData(msg.ID, payload, false, "fs")
			case _, ok := <-watcher.Errors:
				if !ok {
					return
				}
			}
		}
	}()
}
