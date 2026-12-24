package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// 自动更新文件托管（MyGo updater）：官网数据目录下的 updates/ 存放 mygo build 产出的
// update-<goos>-<goarch>.json 与更新归档 / delta 文件；客户端通过自定义 UpdateSource 读取，
// 归档仍由 MyGo 按内置 Ed25519 公钥验签后才安装。
//
//	GET  /api/updates/{name}       公开读取（update-windows-amd64.json / kite-0.17.0-....tar.gz 等）
//	GET  /api/admin/updates        管理员列出已上传文件
//	POST /api/admin/updates        管理员上传（multipart，字段 files 可多个，单文件上限 300MB）

var updateFileNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

const maxUpdateFileBytes = 300 << 20

func (s *Server) updatesDir() string { return filepath.Join(s.dataDir, "updates") }

func validUpdateFileName(name string) bool {
	if !updateFileNameRe.MatchString(name) {
		return false
	}
	lower := strings.ToLower(name)
	for _, suffix := range []string{".json", ".tar.gz", ".zip", ".gz", ".zst", ".bin", ".sig", ".ps1"} {
		if strings.HasSuffix(lower, suffix) {
			return true
		}
	}
	return false
}

// GET /api/updates/{name}
func (s *Server) handleUpdateFile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeErr(w, http.StatusMethodNotAllowed, errors.New("不支持的请求方法"))
		return
	}
	name := r.PathValue("name")
	if !validUpdateFileName(name) {
		writeErr(w, http.StatusBadRequest, errors.New("无效的更新文件名"))
		return
	}
	f, err := os.Open(filepath.Join(s.updatesDir(), name))
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("更新文件不存在"))
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		writeErr(w, http.StatusNotFound, errors.New("更新文件不存在"))
		return
	}
	ct := "application/octet-stream"
	if strings.HasSuffix(strings.ToLower(name), ".json") {
		ct = "application/json; charset=utf-8"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", st.Size()))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = io.Copy(w, f)
}

// GET /api/admin/updates
func (s *Server) handleAdminUpdatesList(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	entries, err := os.ReadDir(s.updatesDir())
	if err != nil && !os.IsNotExist(err) {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	type item struct {
		Name      string `json:"name"`
		Size      int64  `json:"size"`
		Modified  int64  `json:"modifiedAt"`
		URL       string `json:"url"`
		IsCurrent bool   `json:"isManifest,omitempty"`
	}
	out := make([]item, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !validUpdateFileName(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, item{
			Name: e.Name(), Size: info.Size(), Modified: info.ModTime().Unix(),
			URL: "/api/updates/" + e.Name(), IsCurrent: strings.HasPrefix(e.Name(), "update-") && strings.HasSuffix(e.Name(), ".json"),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Modified != out[j].Modified {
			return out[i].Modified > out[j].Modified
		}
		return out[i].Name < out[j].Name
	})
	writeJSON(w, http.StatusOK, map[string]any{"files": out, "count": len(out)})
}

// POST /api/admin/updates (multipart: files / file 可多个)
func (s *Server) handleAdminUpdateUpload(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUpdateFileBytes+(16<<20))
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("上传内容过大或格式不正确（需 multipart/form-data）"))
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	var files []*multipart.FileHeader
	collect := func(field string) {
		files = append(files, r.MultipartForm.File[field]...)
	}
	collect("files")
	collect("file")
	if len(files) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("请选择要上传的更新文件"))
		return
	}
	dir := s.updatesDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	type saved struct {
		Name   string `json:"name"`
		Size   int64  `json:"size"`
		SHA256 string `json:"sha256"`
		URL    string `json:"url"`
	}
	var results []saved
	cleanup := func(paths []string) {
		for _, p := range paths {
			_ = os.Remove(p)
		}
	}
	var written []string
	for _, f := range files {
		name := filepath.Base(strings.ReplaceAll(f.Filename, "\\", "/"))
		if !validUpdateFileName(name) {
			cleanup(written)
			writeErr(w, http.StatusBadRequest, fmt.Errorf("更新文件名无效或类型不支持：%s（允许字母数字 . _ -，后缀 .json/.tar.gz/.zip/.gz/.zst/.bin/.sig/.ps1）", name))
			return
		}
		if f.Size > maxUpdateFileBytes {
			cleanup(written)
			writeErr(w, http.StatusBadRequest, fmt.Errorf("更新文件过大：%s（上限 %d MB）", name, maxUpdateFileBytes>>20))
			return
		}
		src, err := f.Open()
		if err != nil {
			cleanup(written)
			writeErr(w, http.StatusBadRequest, fmt.Errorf("读取上传文件失败：%v", err))
			return
		}
		tmp, err := os.CreateTemp(dir, ".upload-*")
		if err != nil {
			_ = src.Close()
			cleanup(written)
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		tmpPath := tmp.Name()
		h := sha256.New()
		n, copyErr := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(src, maxUpdateFileBytes+1))
		_ = src.Close()
		closeErr := tmp.Close()
		if copyErr != nil || closeErr != nil || n <= 0 || n > maxUpdateFileBytes {
			_ = os.Remove(tmpPath)
			cleanup(written)
			writeErr(w, http.StatusBadRequest, fmt.Errorf("保存更新文件失败或文件为空/超过上限：%s", name))
			return
		}
		finalPath := filepath.Join(dir, name)
		if err := os.Rename(tmpPath, finalPath); err != nil {
			_ = os.Remove(tmpPath)
			cleanup(written)
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		written = append(written, finalPath)
		results = append(results, saved{Name: name, Size: n, SHA256: hex.EncodeToString(h.Sum(nil)), URL: "/api/updates/" + name})
	}
	s.audit(admin.ID, admin.Username, "update.upload", strings.Join(func() []string {
		names := make([]string, 0, len(results))
		for _, x := range results {
			names = append(names, x.Name)
		}
		return names
	}(), ", "), fmt.Sprintf("%d 个更新文件", len(results)))
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "files": results, "count": len(results)})
}
