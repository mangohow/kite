package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"kite/internal/pluginpkg"
)

const maxInstallerBytes = 600 << 20 // 安装包上传上限 600 MB

// Installer 是官网可下载的 Kite 安装包版本。
type Installer struct {
	ID          int64  `json:"id"`
	Version     string `json:"version"`
	Filename    string `json:"filename"`
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
	Notes       string `json:"notes"`
	Current     bool   `json:"current"`
	Downloads   int64  `json:"downloads"`
	UploadedBy  string `json:"uploadedBy"`
	CreatedAt   int64  `json:"createdAt"`
	DownloadURL string `json:"downloadUrl"`
	StorageName string `json:"-"`
}

func (s *Server) loadInstallers() ([]Installer, error) {
	rows, err := s.db.Query(`SELECT id, version, filename, storage_name, sha256, size, notes, is_current, downloads, uploaded_by, created_at FROM installers ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Installer, 0)
	for rows.Next() {
		var it Installer
		var cur int
		if err := rows.Scan(&it.ID, &it.Version, &it.Filename, &it.StorageName, &it.SHA256, &it.Size, &it.Notes, &cur, &it.Downloads, &it.UploadedBy, &it.CreatedAt); err != nil {
			return nil, err
		}
		it.Current = cur != 0
		it.DownloadURL = fmt.Sprintf("/api/installers/%d/download", it.ID)
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Server) currentInstaller() (*Installer, error) {
	list, err := s.loadInstallers()
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Current {
			return &list[i], nil
		}
	}
	return nil, nil
}

// GET /api/installers → 安装包版本列表 + 当前版本
func (s *Server) handleInstallersList(w http.ResponseWriter, r *http.Request) {
	list, err := s.loadInstallers()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	var latest *Installer
	for i := range list {
		if list[i].Current {
			latest = &list[i]
			break
		}
	}
	if latest == nil && len(list) > 0 {
		latest = &list[0]
	}
	writeJSON(w, http.StatusOK, map[string]any{"installers": list, "latest": latest, "count": len(list)})
}

// GET /api/installers/latest/download → 下载当前版本安装包
func (s *Server) handleInstallerLatestDownload(w http.ResponseWriter, r *http.Request) {
	it, err := s.currentInstaller()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if it == nil {
		writeErr(w, http.StatusNotFound, errors.New("官网暂未上传安装包"))
		return
	}
	s.serveInstaller(w, r, it)
}

// GET /api/installers/{id}/download
func (s *Server) handleInstallerDownload(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, errors.New("无效的安装包编号"))
		return
	}
	var it Installer
	var cur int
	row := s.db.QueryRow(`SELECT id, version, filename, storage_name, sha256, size, notes, is_current, downloads, uploaded_by, created_at FROM installers WHERE id = ?`, id)
	if err := row.Scan(&it.ID, &it.Version, &it.Filename, &it.StorageName, &it.SHA256, &it.Size, &it.Notes, &cur, &it.Downloads, &it.UploadedBy, &it.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, errors.New("安装包不存在"))
			return
		}
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	it.Current = cur != 0
	s.serveInstaller(w, r, &it)
}

func (s *Server) serveInstaller(w http.ResponseWriter, r *http.Request, it *Installer) {
	path := filepath.Join(s.dataDir, "installers", filepath.Base(it.StorageName))
	f, err := os.Open(path)
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("安装包文件不存在"))
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	cd := mime.FormatMediaType("attachment", map[string]string{"filename": it.Filename})
	if cd == "" {
		cd = `attachment; filename="kite-setup.exe"`
	}
	w.Header().Set("Content-Disposition", cd)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		_, _ = s.db.Exec(`UPDATE installers SET downloads = downloads + 1 WHERE id = ?`, it.ID)
	}
	http.ServeContent(w, r, it.Filename, st.ModTime(), f)
}

// POST /api/admin/installers  (multipart: version, notes, file, current=1)
func (s *Server) handleAdminInstallerUpload(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxInstallerBytes+(16<<20))
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("上传内容过大或格式不正确（需 multipart/form-data）"))
		return
	}
	version := strings.TrimSpace(r.FormValue("version"))
	notes := strings.TrimSpace(r.FormValue("notes"))
	setCurrent := r.FormValue("current") == "1" || strings.EqualFold(r.FormValue("current"), "true")
	if !pluginpkg.ValidVersion(version) {
		writeErr(w, http.StatusBadRequest, errors.New("version 必须是 x.y.z 形式的版本号（如 0.16.2）"))
		return
	}
	if utf8.RuneCountInString(notes) > 2000 {
		writeErr(w, http.StatusBadRequest, errors.New("更新说明不能超过 2000 个字符"))
		return
	}
	fh, hdr, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("请选择要上传的安装包文件"))
		return
	}
	defer fh.Close()
	filename := sanitizeFilename(hdr.Filename)
	if filename == "" {
		writeErr(w, http.StatusBadRequest, errors.New("安装包文件名无效"))
		return
	}
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".exe", ".msi", ".zip":
	default:
		writeErr(w, http.StatusBadRequest, errors.New("安装包仅支持 .exe / .msi / .zip"))
		return
	}
	if hdr.Size > maxInstallerBytes {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("安装包过大（上限 %d MB）", maxInstallerBytes>>20))
		return
	}
	var exists int
	if err := s.db.QueryRow(`SELECT COUNT(1) FROM installers WHERE version = ?`, version).Scan(&exists); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if exists > 0 {
		writeErr(w, http.StatusConflict, fmt.Errorf("版本 %s 已存在，请先删除旧记录或使用新的版本号", version))
		return
	}
	tmpDir := filepath.Join(s.dataDir, "tmp")
	_ = os.MkdirAll(tmpDir, 0o755)
	tmp, err := os.CreateTemp(tmpDir, "installer-*")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	tmpName := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpName)
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(fh, maxInstallerBytes+1))
	if cerr := tmp.Close(); cerr != nil && err == nil {
		err = cerr
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("保存安装包失败：%v", err))
		return
	}
	if n <= 0 {
		writeErr(w, http.StatusBadRequest, errors.New("安装包文件为空"))
		return
	}
	if n > maxInstallerBytes {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("安装包过大（上限 %d MB）", maxInstallerBytes>>20))
		return
	}
	sum := hex.EncodeToString(h.Sum(nil))
	storageName := randomHex(16) + ext
	instDir := filepath.Join(s.dataDir, "installers")
	if err := os.MkdirAll(instDir, 0o755); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	finalPath := filepath.Join(instDir, storageName)
	if err := os.Rename(tmpName, finalPath); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	cleanupTmp = false
	tx, err := s.db.Begin()
	if err != nil {
		_ = os.Remove(finalPath)
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	defer tx.Rollback()
	var total int
	if err := tx.QueryRow(`SELECT COUNT(1) FROM installers`).Scan(&total); err != nil {
		_ = os.Remove(finalPath)
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	makeCurrent := setCurrent || total == 0
	if makeCurrent {
		if _, err := tx.Exec(`UPDATE installers SET is_current = 0`); err != nil {
			_ = os.Remove(finalPath)
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	cur := 0
	if makeCurrent {
		cur = 1
	}
	res, err := tx.Exec(`INSERT INTO installers(version, filename, storage_name, sha256, size, notes, is_current, downloads, uploaded_by, created_at) VALUES(?,?,?,?,?,?,?,0,?,?)`,
		version, filename, storageName, sum, n, notes, cur, admin.Username, s.now().Unix())
	if err != nil {
		_ = os.Remove(finalPath)
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := tx.Commit(); err != nil {
		_ = os.Remove(finalPath)
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	id, _ := res.LastInsertId()
	s.audit(admin.ID, admin.Username, "installer.upload", version, fmt.Sprintf("%s (%d bytes)", filename, n))
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok":        true,
		"installer": Installer{ID: id, Version: version, Filename: filename, SHA256: sum, Size: n, Notes: notes, Current: makeCurrent, UploadedBy: admin.Username, CreatedAt: s.now().Unix(), DownloadURL: fmt.Sprintf("/api/installers/%d/download", id)},
	})
}

// POST /api/admin/installers/{id}/current → 设为当前（首页下载）版本
func (s *Server) handleAdminInstallerSetCurrent(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, errors.New("无效的安装包编号"))
		return
	}
	var version string
	if err := s.db.QueryRow(`SELECT version FROM installers WHERE id = ?`, id).Scan(&version); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, errors.New("安装包不存在"))
			return
		}
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	tx, err := s.db.Begin()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE installers SET is_current = 0`); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if _, err := tx.Exec(`UPDATE installers SET is_current = 1 WHERE id = ?`, id); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := tx.Commit(); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.audit(admin.ID, admin.Username, "installer.current", version, "设为当前版本")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// DELETE /api/admin/installers/{id}
func (s *Server) handleAdminInstallerDelete(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, errors.New("无效的安装包编号"))
		return
	}
	var version, storage string
	var cur int
	err = s.db.QueryRow(`SELECT version, storage_name, is_current FROM installers WHERE id = ?`, id).Scan(&version, &storage, &cur)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, errors.New("安装包不存在"))
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if _, err := s.db.Exec(`DELETE FROM installers WHERE id = ?`, id); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	_ = os.Remove(filepath.Join(s.dataDir, "installers", filepath.Base(storage)))
	if cur != 0 {
		// 当前版本被删除：把剩余最新版本设为当前
		list, _ := s.loadInstallers()
		if len(list) > 0 {
			best := list[0]
			for _, it := range list[1:] {
				if pluginpkg.CompareVersions(it.Version, best.Version) > 0 {
					best = it
				}
			}
			_, _ = s.db.Exec(`UPDATE installers SET is_current = 1 WHERE id = ?`, best.ID)
		}
	}
	s.audit(admin.ID, admin.Username, "installer.delete", version, "删除安装包")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func sanitizeFilename(name string) string {
	name = strings.TrimSpace(filepath.Base(strings.ReplaceAll(name, "\\", "/")))
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == '"' || r == '；' || r == ';' {
			return -1
		}
		return r
	}, name)
	if utf8.RuneCountInString(name) > 200 {
		name = string([]rune(name)[:200])
	}
	if name == "." || name == ".." || name == "/" {
		return ""
	}
	return name
}
