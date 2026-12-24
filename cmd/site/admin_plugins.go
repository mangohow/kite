package main

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

// GET /api/admin/plugins → 全部插件与版本（供审核队列与管理列表使用）
func (s *Server) handleAdminPlugins(w http.ResponseWriter, r *http.Request) {
	rows, err := s.loadPluginRows(0)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, p := range rows {
		versions := make([]map[string]any, 0, len(p.Versions))
		latestApproved := ""
		for _, v := range p.Versions {
			if v.Status == "approved" && (latestApproved == "" || pluginVersionGreater(v.Version, latestApproved)) {
				latestApproved = v.Version
			}
			item := map[string]any{
				"id": v.ID, "pluginId": v.PluginID, "version": v.Version, "status": v.Status,
				"changelog": v.Changelog, "permissions": v.Permissions, "minAppVersion": v.MinAppVersion,
				"author": v.Author, "description": v.Description, "homepage": v.Homepage, "category": v.Category,
				"sha256": v.SHA256, "size": v.Size, "downloads": v.Downloads,
				"submittedBy": v.SubmittedBy, "submittedByName": v.SubmittedByName, "createdAt": v.CreatedAt,
				"reviewedBy": v.ReviewedBy, "reviewedByName": v.ReviewedByName, "reviewedAt": v.ReviewedAt,
				"reviewNote": v.ReviewNote, "signature": v.Signature, "hasIcon": v.HasIcon,
				"downloadUrl": "/api/admin/versions/" + strconv.FormatInt(v.ID, 10) + "/download",
				"manifest":    v.Manifest,
			}
			versions = append(versions, item)
		}
		out = append(out, map[string]any{
			"id": p.ID, "name": p.Name, "description": p.Description, "homepage": p.Homepage,
			"category": p.Category, "ownerId": p.OwnerID, "ownerName": p.OwnerName, "ownerEmail": p.OwnerEmail,
			"createdAt": p.CreatedAt, "updatedAt": p.UpdatedAt,
			"latestApprovedVersion": latestApproved, "published": latestApproved != "",
			"versions": versions,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": out})
}

// GET /api/admin/versions/{id}/download → 管理员下载任意状态的版本进行审核
func (s *Server) handleAdminVersionDownload(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, errors.New("无效的版本编号"))
		return
	}
	v, err := s.loadVersionByID(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if v == nil {
		writeErr(w, http.StatusNotFound, errors.New("版本不存在"))
		return
	}
	s.servePluginZip(w, r, filepath.Join(s.dataDir, "plugins", v.PluginID, filepath.Base(v.StorageName)), v.PluginID+"-"+v.Version+".zip", 0)
}

func (s *Server) adminVersionByPath(w http.ResponseWriter, r *http.Request) (*PluginVersion, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, errors.New("无效的版本编号"))
		return nil, false
	}
	v, err := s.loadVersionByID(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return nil, false
	}
	if v == nil {
		writeErr(w, http.StatusNotFound, errors.New("版本不存在"))
		return nil, false
	}
	return v, true
}

// POST /api/admin/versions/{id}/approve → 审核通过：签名并公开到插件市场
func (s *Server) handleAdminVersionApprove(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	v, ok := s.adminVersionByPath(w, r)
	if !ok {
		return
	}
	if v.Status != "pending" {
		writeErr(w, http.StatusConflict, fmt.Errorf("只能通过待审核（pending）的版本，当前状态：%s", v.Status))
		return
	}
	sig := s.signManifest(v.PluginID, v.Version, v.SHA256)
	now := s.now().Unix()
	if _, err := s.db.Exec(`UPDATE plugin_versions SET status = 'approved', signature = ?, reviewed_by = ?, reviewed_at = ?, review_note = '' WHERE id = ?`, sig, admin.ID, now, v.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.audit(admin.ID, admin.Username, "plugin.approve", v.PluginID+"@"+v.Version, "审核通过并签名发布")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": v.ID, "pluginId": v.PluginID, "version": v.Version, "status": "approved", "signature": sig})
}

// POST /api/admin/versions/{id}/reject {reason} → 驳回并填写原因（作者可见）
func (s *Server) handleAdminVersionReject(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	v, ok := s.adminVersionByPath(w, r)
	if !ok {
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		writeErr(w, http.StatusBadRequest, errors.New("请填写拒绝原因，方便作者修改后重新提交"))
		return
	}
	if utf8.RuneCountInString(reason) > 500 {
		writeErr(w, http.StatusBadRequest, errors.New("拒绝原因不能超过 500 个字符"))
		return
	}
	if v.Status != "pending" {
		writeErr(w, http.StatusConflict, fmt.Errorf("只能驳回待审核（pending）的版本，当前状态：%s", v.Status))
		return
	}
	now := s.now().Unix()
	if _, err := s.db.Exec(`UPDATE plugin_versions SET status = 'rejected', reviewed_by = ?, reviewed_at = ?, review_note = ? WHERE id = ?`, admin.ID, now, reason, v.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.audit(admin.ID, admin.Username, "plugin.reject", v.PluginID+"@"+v.Version, reason)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": v.ID, "status": "rejected"})
}

// POST /api/admin/versions/{id}/yank → 撤回已发布版本（不再出现在市场 / registry，可恢复）
func (s *Server) handleAdminVersionYank(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	v, ok := s.adminVersionByPath(w, r)
	if !ok {
		return
	}
	if v.Status != "approved" {
		writeErr(w, http.StatusConflict, fmt.Errorf("只能撤回已通过审核（approved）的版本，当前状态：%s", v.Status))
		return
	}
	if _, err := s.db.Exec(`UPDATE plugin_versions SET status = 'yanked' WHERE id = ?`, v.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.audit(admin.ID, admin.Username, "plugin.yank", v.PluginID+"@"+v.Version, "撤回已发布版本")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": v.ID, "status": "yanked"})
}

// POST /api/admin/versions/{id}/restore → 恢复被撤回的已发布版本（重新签名）
func (s *Server) handleAdminVersionRestore(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	v, ok := s.adminVersionByPath(w, r)
	if !ok {
		return
	}
	if v.Status != "yanked" {
		writeErr(w, http.StatusConflict, fmt.Errorf("只能恢复已撤回（yanked）的版本，当前状态：%s", v.Status))
		return
	}
	sig := s.signManifest(v.PluginID, v.Version, v.SHA256)
	now := s.now().Unix()
	if _, err := s.db.Exec(`UPDATE plugin_versions SET status = 'approved', signature = ?, reviewed_by = ?, reviewed_at = ?, review_note = '' WHERE id = ?`, sig, admin.ID, now, v.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.audit(admin.ID, admin.Username, "plugin.restore", v.PluginID+"@"+v.Version, "恢复已撤回版本")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": v.ID, "status": "approved", "signature": sig})
}

// GET /api/admin/stats → 后台概览统计
func (s *Server) handleAdminStats(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	count := func(q string, args ...any) int64 {
		var n int64
		_ = s.db.QueryRow(q, args...).Scan(&n)
		return n
	}
	stats := map[string]any{
		"users":              count(`SELECT COUNT(1) FROM users`),
		"admins":             count(`SELECT COUNT(1) FROM users WHERE role = 'admin'`),
		"disabledUsers":      count(`SELECT COUNT(1) FROM users WHERE disabled = 1`),
		"plugins":            count(`SELECT COUNT(1) FROM plugins`),
		"pendingVersions":    count(`SELECT COUNT(1) FROM plugin_versions WHERE status = 'pending'`),
		"approvedPlugins":    count(`SELECT COUNT(DISTINCT plugin_id) FROM plugin_versions WHERE status = 'approved'`),
		"rejectedVersions":   count(`SELECT COUNT(1) FROM plugin_versions WHERE status = 'rejected'`),
		"installers":         count(`SELECT COUNT(1) FROM installers`),
		"installerDownloads": count(`SELECT COALESCE(SUM(downloads),0) FROM installers`),
		"pluginDownloads":    count(`SELECT COALESCE(SUM(downloads),0) FROM plugin_versions WHERE status = 'approved'`),
	}
	writeJSON(w, http.StatusOK, map[string]any{"stats": stats})
}

// GET /api/admin/audit?limit=50 → 最近的管理 / 发布操作记录
func (s *Server) handleAdminAudit(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	rows, err := s.db.Query(`SELECT id, actor_id, actor_name, action, target, detail, created_at FROM audit_logs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var id, actorID, createdAt int64
		var actorName, action, target, detail string
		if err := rows.Scan(&id, &actorID, &actorName, &action, &target, &detail, &createdAt); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		out = append(out, map[string]any{"id": id, "actorId": actorID, "actorName": actorName, "action": action, "target": target, "detail": detail, "createdAt": createdAt})
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": out})
}
