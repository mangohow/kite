package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"kite/internal/pluginpkg"
)

// PluginRow 是一个插件及其全部版本（含待审 / 拒绝 / 撤回）。
type PluginRow struct {
	ID          string          `json:"id"`
	OwnerID     int64           `json:"ownerId"`
	OwnerName   string          `json:"ownerName"`
	OwnerEmail  string          `json:"ownerEmail,omitempty"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Homepage    string          `json:"homepage"`
	Category    string          `json:"category"`
	CreatedAt   int64           `json:"createdAt"`
	UpdatedAt   int64           `json:"updatedAt"`
	Versions    []PluginVersion `json:"versions"`
}

// PluginVersion 是插件的一个版本记录（审核状态与产物元数据）。
type PluginVersion struct {
	ID              int64           `json:"id"`
	PluginID        string          `json:"pluginId"`
	Version         string          `json:"version"`
	Status          string          `json:"status"` // pending | approved | rejected | yanked
	Changelog       string          `json:"changelog"`
	Manifest        json.RawMessage `json:"manifest,omitempty"`
	Permissions     []string        `json:"permissions"`
	MinAppVersion   string          `json:"minAppVersion"`
	Author          string          `json:"author"`
	Description     string          `json:"description"`
	Homepage        string          `json:"homepage"`
	Category        string          `json:"category"`
	SHA256          string          `json:"sha256"`
	Size            int64           `json:"size"`
	IconStorage     string          `json:"-"`
	IconMime        string          `json:"-"`
	HasIcon         bool            `json:"hasIcon"`
	Signature       string          `json:"signature,omitempty"`
	Downloads       int64           `json:"downloads"`
	SubmittedBy     int64           `json:"submittedBy"`
	SubmittedByName string          `json:"submittedByName"`
	CreatedAt       int64           `json:"createdAt"`
	ReviewedBy      int64           `json:"reviewedBy,omitempty"`
	ReviewedByName  string          `json:"reviewedByName,omitempty"`
	ReviewedAt      int64           `json:"reviewedAt,omitempty"`
	ReviewNote      string          `json:"reviewNote"`
	StorageName     string          `json:"-"`
}

func scanVersion(sc interface{ Scan(...any) error }) (*PluginVersion, error) {
	var v PluginVersion
	var perms, manifest string
	var iconSt, iconMime, storage string
	var reviewedBy sql.NullInt64
	var reviewedByName sql.NullString
	if err := sc.Scan(&v.ID, &v.PluginID, &v.Version, &v.Status, &v.Changelog, &manifest, &perms, &v.MinAppVersion,
		&v.Author, &v.Description, &v.Homepage, &v.Category, &v.SHA256, &v.Size, &storage, &iconSt, &iconMime,
		&v.Signature, &v.Downloads, &v.SubmittedBy, &v.SubmittedByName, &v.CreatedAt, &reviewedBy, &reviewedByName, &v.ReviewedAt, &v.ReviewNote); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(perms), &v.Permissions); err != nil || v.Permissions == nil {
		v.Permissions = []string{}
	}
	if manifest != "" {
		v.Manifest = json.RawMessage(manifest)
	}
	v.StorageName = storage
	v.IconStorage = iconSt
	v.IconMime = iconMime
	v.HasIcon = iconSt != ""
	if reviewedBy.Valid {
		v.ReviewedBy = reviewedBy.Int64
	}
	if reviewedByName.Valid {
		v.ReviewedByName = reviewedByName.String
	}
	return &v, nil
}

const versionSelectCols = `v.id, v.plugin_id, v.version, v.status, v.changelog, v.manifest_json, v.permissions_json, v.min_app_version,
 v.author, v.description, v.homepage, v.category, v.sha256, v.size, v.storage_name, v.icon_storage, v.icon_mime,
 v.signature, v.downloads, v.submitted_by, COALESCE(NULLIF(su.display_name,''), su.username, ''), v.created_at,
 v.reviewed_by, COALESCE(NULLIF(ru.display_name,''), ru.username, ''), v.reviewed_at, v.review_note`

const versionFromJoin = `FROM plugin_versions v
 LEFT JOIN users su ON su.id = v.submitted_by
 LEFT JOIN users ru ON ru.id = v.reviewed_by`

// loadPluginRows 加载插件及各版本；ownerID>0 时只加载该用户的插件。
func (s *Server) loadPluginRows(ownerID int64) ([]PluginRow, error) {
	q := `SELECT p.id, p.owner_id, COALESCE(NULLIF(u.display_name,''), u.username, ''), u.email, p.name, p.description, p.homepage, p.category, p.created_at, p.updated_at
	      FROM plugins p JOIN users u ON u.id = p.owner_id`
	var args []any
	if ownerID > 0 {
		q += ` WHERE p.owner_id = ?`
		args = append(args, ownerID)
	}
	q += ` ORDER BY p.updated_at DESC, p.id ASC`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	out := make([]PluginRow, 0)
	index := map[string]int{}
	for rows.Next() {
		var p PluginRow
		var ownerEmail string
		if err := rows.Scan(&p.ID, &p.OwnerID, &p.OwnerName, &ownerEmail, &p.Name, &p.Description, &p.Homepage, &p.Category, &p.CreatedAt, &p.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		p.OwnerEmail = ownerEmail
		p.Versions = []PluginVersion{}
		index[p.ID] = len(out)
		out = append(out, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// 版本查询：与上面保持一致的 owner 过滤
	vq := `SELECT ` + versionSelectCols + ` ` + versionFromJoin
	var vargs []any
	if ownerID > 0 {
		vq += ` JOIN plugins p ON p.id = v.plugin_id WHERE p.owner_id = ?`
		vargs = append(vargs, ownerID)
	}
	vq += ` ORDER BY v.created_at DESC, v.id DESC`
	vrows, err := s.db.Query(vq, vargs...)
	if err != nil {
		return nil, err
	}
	defer vrows.Close()
	for vrows.Next() {
		v, err := scanVersion(vrows)
		if err != nil {
			return nil, err
		}
		if idx, ok := index[v.PluginID]; ok {
			out[idx].Versions = append(out[idx].Versions, *v)
		}
	}
	if err := vrows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Server) loadVersionByID(id int64) (*PluginVersion, error) {
	row := s.db.QueryRow(`SELECT `+versionSelectCols+` `+versionFromJoin+` WHERE v.id = ?`, id)
	v, err := scanVersion(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return v, err
}

func (s *Server) loadPluginByID(id string) (*PluginRow, error) {
	row := s.db.QueryRow(`SELECT p.id, p.owner_id, COALESCE(NULLIF(u.display_name,''), u.username, ''), u.email, p.name, p.description, p.homepage, p.category, p.created_at, p.updated_at
	  FROM plugins p JOIN users u ON u.id = p.owner_id WHERE p.id = ?`, id)
	var p PluginRow
	if err := row.Scan(&p.ID, &p.OwnerID, &p.OwnerName, &p.OwnerEmail, &p.Name, &p.Description, &p.Homepage, &p.Category, &p.CreatedAt, &p.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	p.Versions = []PluginVersion{}
	rows, err := s.db.Query(`SELECT `+versionSelectCols+` `+versionFromJoin+` WHERE v.plugin_id = ? ORDER BY v.created_at DESC, v.id DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		v, err := scanVersion(rows)
		if err != nil {
			return nil, err
		}
		p.Versions = append(p.Versions, *v)
	}
	return &p, rows.Err()
}

func (s *Server) loadVersionByPluginVersion(pluginID, version string) (*PluginVersion, error) {
	row := s.db.QueryRow(`SELECT `+versionSelectCols+` `+versionFromJoin+` WHERE v.plugin_id = ? AND v.version = ?`, pluginID, version)
	v, err := scanVersion(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return v, err
}

// POST /api/plugins/upload (multipart: file=<zip>, changelog=...)
// 普通用户 / 管理员上传插件包；创建或更新自己的插件，版本进入 pending 等待管理员审核。
func (s *Server) handlePluginUpload(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, pluginpkg.MaxZipBytes+(8<<20))
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("上传内容过大或格式不正确（需 multipart/form-data，zip 不超过 60 MB）"))
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	changelog := strings.TrimSpace(r.FormValue("changelog"))
	if utf8.RuneCountInString(changelog) > 2000 {
		writeErr(w, http.StatusBadRequest, errors.New("更新说明不能超过 2000 个字符"))
		return
	}
	fh, hdr, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("请选择插件 zip 文件"))
		return
	}
	defer fh.Close()
	if strings.ToLower(filepath.Ext(hdr.Filename)) != ".zip" {
		writeErr(w, http.StatusBadRequest, errors.New("插件包必须是 .zip 文件（可用 pluginpack 或 zip 打包，plugin.json 位于压缩包根目录）"))
		return
	}
	if hdr.Size > pluginpkg.MaxZipBytes {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("插件包过大（上限 %d MB）", pluginpkg.MaxZipBytes>>20))
		return
	}
	tmpDir := filepath.Join(s.dataDir, "tmp")
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	tmp, err := os.CreateTemp(tmpDir, "plugin-upload-*.zip")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	tmpPath := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(fh, pluginpkg.MaxZipBytes+1))
	if cerr := tmp.Close(); cerr != nil && err == nil {
		err = cerr
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("保存上传文件失败：%v", err))
		return
	}
	if n <= 0 {
		writeErr(w, http.StatusBadRequest, errors.New("插件包为空"))
		return
	}
	if n > pluginpkg.MaxZipBytes {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("插件包过大（上限 %d MB）", pluginpkg.MaxZipBytes>>20))
		return
	}
	insp, err := pluginpkg.InspectZip(tmpPath)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("插件包校验失败：%v", err))
		return
	}
	m := insp.Manifest
	sum := hex.EncodeToString(h.Sum(nil))

	// 归属与插件元数据
	existing, err := s.loadPluginByID(m.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if existing != nil && existing.OwnerID != u.ID {
		writeErr(w, http.StatusForbidden, fmt.Errorf("插件 id「%s」已被其他账号占用，请修改 plugin.json 的 id", m.ID))
		return
	}
	var dupCount int
	if err := s.db.QueryRow(`SELECT COUNT(1) FROM plugin_versions WHERE plugin_id = ? AND version = ?`, m.ID, m.Version).Scan(&dupCount); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if dupCount > 0 {
		writeErr(w, http.StatusConflict, fmt.Errorf("版本 %s 已提交过，请提升 plugin.json 的 version 后重新打包上传", m.Version))
		return
	}

	// 落盘：zip 与可选站点图标（位图）
	pluginDir := filepath.Join(s.dataDir, "plugins", m.ID)
	if err := os.MkdirAll(pluginDir, 0o755); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	storageName := randomHex(16) + ".zip"
	finalZip := filepath.Join(pluginDir, storageName)
	if err := os.Rename(tmpPath, finalZip); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	cleanupTmp = false
	cleanupFiles := []string{finalZip}
	cleanup := func() {
		for _, f := range cleanupFiles {
			_ = os.Remove(f)
		}
	}
	iconStorage, iconMime := "", ""
	if insp.Icon != nil {
		ext := strings.ToLower(filepath.Ext(insp.Icon.Name))
		if ext == ".jpeg" {
			ext = ".jpg"
		}
		iconName := "icon-" + randomHex(12) + ext
		iconPath := filepath.Join(s.dataDir, "icons", iconName)
		if err := os.WriteFile(iconPath, insp.Icon.Data, 0o644); err != nil {
			cleanup()
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		iconStorage, iconMime = iconName, insp.Icon.ContentType
		cleanupFiles = append(cleanupFiles, iconPath)
	}

	permsJSON, _ := json.Marshal(m.Permissions)
	now := s.now().Unix()
	tx, err := s.db.Begin()
	if err != nil {
		cleanup()
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	defer tx.Rollback()
	if existing == nil {
		if _, err := tx.Exec(`INSERT INTO plugins(id, owner_id, name, description, homepage, category, created_at, updated_at) VALUES(?,?,?,?,?,?,?,?)`,
			m.ID, u.ID, m.Name, m.Description, m.Homepage, m.Category, now, now); err != nil {
			cleanup()
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	} else {
		if _, err := tx.Exec(`UPDATE plugins SET name = ?, description = ?, homepage = ?, category = ?, updated_at = ? WHERE id = ?`,
			m.Name, m.Description, m.Homepage, m.Category, now, m.ID); err != nil {
			cleanup()
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	res, err := tx.Exec(`INSERT INTO plugin_versions(plugin_id, version, status, changelog, manifest_json, permissions_json, min_app_version, author, description, homepage, category, sha256, size, storage_name, icon_storage, icon_mime, submitted_by, created_at)
		VALUES(?,?, 'pending', ?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.ID, m.Version, changelog, string(insp.ManifestRaw), string(permsJSON), m.MinAppVersion, m.Author, m.Description, m.Homepage, m.Category,
		sum, n, storageName, iconStorage, iconMime, u.ID, now)
	if err != nil {
		cleanup()
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := tx.Commit(); err != nil {
		cleanup()
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	id, _ := res.LastInsertId()
	s.audit(u.ID, u.Username, "plugin.submit", m.ID+"@"+m.Version, fmt.Sprintf("提交版本（sha256 %s…）", sum[:12]))
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok": true, "id": id, "pluginId": m.ID, "version": m.Version, "status": "pending",
		"sha256": sum, "size": n, "message": "已提交审核，管理员通过后会在插件市场公开",
	})
}

// GET /api/me/plugins → 当前用户的插件与各版本审核状态
func (s *Server) handleMyPlugins(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	plugins, err := s.loadPluginRows(u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out := make([]map[string]any, 0, len(plugins))
	for _, p := range plugins {
		versions := make([]map[string]any, 0, len(p.Versions))
		latestApproved := ""
		pendingCount := 0
		for _, v := range p.Versions {
			if v.Status == "approved" && (latestApproved == "" || pluginpkg.CompareVersions(v.Version, latestApproved) > 0) {
				latestApproved = v.Version
			}
			if v.Status == "pending" {
				pendingCount++
			}
			item := map[string]any{
				"id": v.ID, "version": v.Version, "status": v.Status, "changelog": v.Changelog,
				"permissions": v.Permissions, "minAppVersion": v.MinAppVersion, "author": v.Author,
				"description": v.Description, "homepage": v.Homepage, "category": v.Category,
				"sha256": v.SHA256, "size": v.Size, "downloads": v.Downloads,
				"createdAt": v.CreatedAt, "reviewedAt": v.ReviewedAt, "reviewedByName": v.ReviewedByName,
				"reviewNote": v.ReviewNote, "deletable": v.Status == "pending" || v.Status == "rejected",
				"downloadUrl": "/api/me/plugins/" + p.ID + "/versions/" + v.Version + "/download",
				"hasIcon":     v.HasIcon,
			}
			versions = append(versions, item)
		}
		out = append(out, map[string]any{
			"id": p.ID, "name": p.Name, "description": p.Description, "homepage": p.Homepage,
			"category": p.Category, "createdAt": p.CreatedAt, "updatedAt": p.UpdatedAt,
			"latestApprovedVersion": latestApproved, "pendingCount": pendingCount, "versions": versions,
			"published": latestApproved != "",
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": out})
}

// GET /api/me/plugins/{id}/versions/{version}/download → 作者 / 管理员下载自己的任一版本（含待审）
func (s *Server) handleMyPluginDownload(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, version := r.PathValue("id"), r.PathValue("version")
	p, err := s.loadPluginByID(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if p == nil {
		writeErr(w, http.StatusNotFound, errors.New("插件不存在"))
		return
	}
	if p.OwnerID != u.ID && !u.IsAdmin() {
		writeErr(w, http.StatusForbidden, errors.New("只能下载自己提交的插件版本"))
		return
	}
	v, err := s.loadVersionByPluginVersion(id, version)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if v == nil {
		writeErr(w, http.StatusNotFound, errors.New("版本不存在"))
		return
	}
	s.servePluginZip(w, r, filepath.Join(s.dataDir, "plugins", id, filepath.Base(v.StorageName)), id+"-"+version+".zip", 0)
}

// DELETE /api/me/plugins/{id}/versions/{version} → 删除待审 / 被拒绝的版本（已通过或已撤回的版本由管理员处理）
func (s *Server) handleMyPluginDeleteVersion(w http.ResponseWriter, r *http.Request) {
	u, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	id, version := r.PathValue("id"), r.PathValue("version")
	p, err := s.loadPluginByID(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if p == nil {
		writeErr(w, http.StatusNotFound, errors.New("插件不存在"))
		return
	}
	if p.OwnerID != u.ID && !u.IsAdmin() {
		writeErr(w, http.StatusForbidden, errors.New("只能删除自己提交的插件版本"))
		return
	}
	v, err := s.loadVersionByPluginVersion(id, version)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if v == nil {
		writeErr(w, http.StatusNotFound, errors.New("版本不存在"))
		return
	}
	if v.Status != "pending" && v.Status != "rejected" {
		writeErr(w, http.StatusConflict, errors.New("已通过审核或已撤回的版本不能删除；如需下架请联系管理员撤回"))
		return
	}
	if _, err := s.db.Exec(`DELETE FROM plugin_versions WHERE id = ?`, v.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	// 删除磁盘文件（zip 与图标）
	_ = os.Remove(filepath.Join(s.dataDir, "plugins", id, filepath.Base(v.StorageName)))
	if v.IconStorage != "" {
		_ = os.Remove(filepath.Join(s.dataDir, "icons", filepath.Base(v.IconStorage)))
	}
	// 若插件已没有任何版本，移除插件记录与空目录；否则按剩余的最新版本回写插件元数据，
	// 避免已删除的待审 / 被拒版本的名称与简介继续挂在插件上。
	var left int
	_ = s.db.QueryRow(`SELECT COUNT(1) FROM plugin_versions WHERE plugin_id = ?`, id).Scan(&left)
	if left == 0 {
		_, _ = s.db.Exec(`DELETE FROM plugins WHERE id = ?`, id)
		_ = os.RemoveAll(filepath.Join(s.dataDir, "plugins", id))
	} else {
		s.refreshPluginMeta(id)
	}
	s.audit(u.ID, u.Username, "plugin.delete_version", id+"@"+version, "作者删除未发布版本")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// refreshPluginMeta 用剩余版本中最新提交的一条回写插件表的展示元数据（删除版本后调用）。
func (s *Server) refreshPluginMeta(pluginID string) {
	var raw string
	err := s.db.QueryRow(`SELECT manifest_json FROM plugin_versions WHERE plugin_id = ? ORDER BY created_at DESC, id DESC LIMIT 1`, pluginID).Scan(&raw)
	if err != nil {
		return
	}
	m, err := pluginpkg.ParseManifest([]byte(raw))
	if err != nil {
		return
	}
	_, _ = s.db.Exec(`UPDATE plugins SET name = ?, description = ?, homepage = ?, category = ?, updated_at = ? WHERE id = ?`,
		m.Name, m.Description, m.Homepage, m.Category, s.now().Unix(), pluginID)
}

// servePluginZip 输出插件 zip 下载；incrementVersionID>0 时对 GET 请求累计该版本下载次数。
func (s *Server) servePluginZip(w http.ResponseWriter, r *http.Request, zipPath, downloadName string, incrementVersionID int64) {
	f, err := os.Open(zipPath)
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("插件包文件不存在"))
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	cd := mime.FormatMediaType("attachment", map[string]string{"filename": downloadName})
	if cd == "" {
		cd = `attachment; filename="plugin.zip"`
	}
	w.Header().Set("Content-Disposition", cd)
	w.Header().Set("Content-Type", "application/zip")
	if r.Method == http.MethodGet && incrementVersionID > 0 {
		_, _ = s.db.Exec(`UPDATE plugin_versions SET downloads = downloads + 1 WHERE id = ?`, incrementVersionID)
	}
	http.ServeContent(w, r, downloadName, st.ModTime(), f)
}
