package main

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// GET /api/admin/users
func (s *Server) handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAdmin(w, r); !ok {
		return
	}
	rows, err := s.db.Query(`SELECT u.id, u.username, u.email, u.display_name, u.role, u.disabled, u.created_at,
		(SELECT COUNT(1) FROM plugins p WHERE p.owner_id = u.id) FROM users u ORDER BY u.id ASC`)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	defer rows.Close()
	out := make([]map[string]any, 0)
	for rows.Next() {
		var id, createdAt, plugins int64
		var username, email, displayName, role string
		var disabled int
		if err := rows.Scan(&id, &username, &email, &displayName, &role, &disabled, &createdAt, &plugins); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		out = append(out, map[string]any{
			"id": id, "username": username, "email": email, "displayName": displayName,
			"role": role, "disabled": disabled != 0, "createdAt": createdAt, "plugins": plugins,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out})
}

// PATCH /api/admin/users/{id} {role?, disabled?}
func (s *Server) handleAdminUpdateUser(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, errors.New("无效的用户编号"))
		return
	}
	var in struct {
		Role     *string `json:"role"`
		Disabled *bool   `json:"disabled"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	row := s.db.QueryRow(`SELECT id, username, role, disabled FROM users WHERE id = ?`, id)
	var targetUsername, targetRole string
	var targetDisabled int
	if err := row.Scan(&id, &targetUsername, &targetRole, &targetDisabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, errors.New("用户不存在"))
			return
		}
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	newRole := targetRole
	newDisabled := targetDisabled != 0
	if in.Role != nil {
		if *in.Role != "user" && *in.Role != "admin" {
			writeErr(w, http.StatusBadRequest, errors.New("role 只能是 user 或 admin"))
			return
		}
		newRole = *in.Role
	}
	if in.Disabled != nil {
		newDisabled = *in.Disabled
	}
	if id == admin.ID {
		if newRole != "admin" {
			writeErr(w, http.StatusBadRequest, errors.New("不能取消自己的管理员身份"))
			return
		}
		if newDisabled {
			writeErr(w, http.StatusBadRequest, errors.New("不能停用自己的账号"))
			return
		}
	}
	// 保护：最后一个可用的管理员不能被降级或停用
	if targetRole == "admin" && targetDisabled == 0 && (newRole != "admin" || newDisabled) {
		var otherAdmins int
		if err := s.db.QueryRow(`SELECT COUNT(1) FROM users WHERE role = 'admin' AND disabled = 0 AND id <> ?`, id).Scan(&otherAdmins); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		if otherAdmins == 0 {
			writeErr(w, http.StatusBadRequest, errors.New("至少需要保留一个可用的管理员账号"))
			return
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	defer tx.Rollback()
	disabledInt := 0
	if newDisabled {
		disabledInt = 1
	}
	if _, err := tx.Exec(`UPDATE users SET role = ?, disabled = ?, updated_at = ? WHERE id = ?`, newRole, disabledInt, s.now().Unix(), id); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if newDisabled {
		if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id = ?`, id); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	var detail string
	if newRole != targetRole {
		detail = fmt.Sprintf("角色 %s → %s", targetRole, newRole)
	}
	if newDisabled != (targetDisabled != 0) {
		if newDisabled {
			detail += "；停用账号"
		} else {
			detail += "；恢复账号"
		}
	}
	if detail == "" {
		detail = "无变化"
	}
	s.audit(admin.ID, admin.Username, "user.update", targetUsername, strings.TrimPrefix(detail, "；"))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id, "role": newRole, "disabled": newDisabled})
}

// POST /api/admin/users/{id}/reset-password {newPassword}
func (s *Server) handleAdminResetPassword(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.requireAdmin(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, errors.New("无效的用户编号"))
		return
	}
	var in struct {
		NewPassword string `json:"newPassword"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := validatePassword(in.NewPassword); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var username string
	if err := s.db.QueryRow(`SELECT username FROM users WHERE id = ?`, id).Scan(&username); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, errors.New("用户不存在"))
			return
		}
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	hash, err := s.hashPassword(in.NewPassword)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, errors.New("密码加密失败"))
		return
	}
	tx, err := s.db.Begin()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`, hash, s.now().Unix(), id); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if _, err := tx.Exec(`DELETE FROM sessions WHERE user_id = ?`, id); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := tx.Commit(); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.audit(admin.ID, admin.Username, "user.reset_password", username, "管理员重置密码并强制重新登录")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
