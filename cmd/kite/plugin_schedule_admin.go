package main

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// 宿主设置页「后台任务」管理接口（仅宿主 token 可调用，插件 token 一律 403）：
//   - GET  /api/schedules         任务列表（触发规则、下次运行、上次结果、插件可用性、统计）
//   - POST /api/schedules/toggle  {pluginId, code, enabled} 暂停 / 启用
//   - POST /api/schedules/run     {pluginId, code} 立即执行一次（不改变下次计划时间）
//   - POST /api/schedules/delete  {pluginId, code} 删除任务定义与历史记录
//   - GET  /api/schedules/runs    ?pluginId=&code=&limit= 执行记录

func registerScheduleAdminRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/schedules", handleSchedulesList)
	mux.HandleFunc("/api/schedules/toggle", handleScheduleToggle)
	mux.HandleFunc("/api/schedules/run", handleScheduleRun)
	mux.HandleFunc("/api/schedules/delete", handleScheduleDelete)
	mux.HandleFunc("/api/schedules/runs", handleScheduleRunsList)
}

func scheduleRunStatusCounts() map[string]int {
	out := map[string]int{}
	db, err := ensureHostDB()
	if err != nil {
		return out
	}
	rows, err := db.Query("SELECT status, COUNT(*) FROM plugin_schedule_runs GROUP BY status")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var st string
		var n int
		if rows.Scan(&st, &n) == nil {
			out[st] = n
		}
	}
	return out
}

func schedulePluginMeta(pluginID string) (name string, available bool, consent string) {
	name = pluginID
	p := findPlugin(pluginID)
	if p == nil {
		return name, false, "missing"
	}
	if strings.TrimSpace(p.Name) != "" {
		name = p.Name
	}
	consent = pluginConsentState(*p)
	available = !pluginDisabled(pluginID) && !pluginIncompatible(*p) && consent == "approved"
	return name, available, consent
}

func handleSchedulesList(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	if err := hostOnlyRequest(r); err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	list, err := scheduleList()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	nowMs := time.Now().UnixMilli()
	tasks := make([]map[string]any, 0, len(list))
	enabledCount := 0
	runningTotal := 0
	for _, s := range list {
		if s.Enabled {
			enabledCount++
		}
		name, available, consent := schedulePluginMeta(s.PluginID)
		key := schedKey(s.PluginID, s.Code)
		sched.mu.Lock()
		nextAt := sched.next[key]
		running := sched.running[key]
		sched.mu.Unlock()
		runningTotal += running
		if !s.Enabled {
			nextAt = 0
		}
		var lastRun any
		if runs, rerr := scheduleRunsFilter(s.PluginID, s.Code, 1); rerr == nil && len(runs) > 0 {
			lastRun = runs[0]
		}
		payloadPreview := ""
		if p := strings.TrimSpace(string(s.Payload)); p != "" && p != "null" {
			payloadPreview = truncateStr(p, 160)
		}
		tasks = append(tasks, map[string]any{
			"pluginId": s.PluginID, "code": s.Code, "cron": s.Cron, "intervalMs": s.IntervalMS,
			"oneShotAt": s.OneShotAt, "mode": s.Mode, "enabled": s.Enabled,
			"lastRunAt": s.LastRunAt, "createdAt": s.CreatedAt, "updatedAt": s.UpdatedAt,
			"payloadPreview": payloadPreview, "pluginName": name, "pluginAvailable": available,
			"pluginConsent": consent, "nextRunAt": nextAt, "running": running, "lastRun": lastRun,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"tasks": tasks,
		"stats": map[string]any{
			"total": len(tasks), "enabled": enabledCount, "running": runningTotal,
			"statusCounts": scheduleRunStatusCounts(),
		},
		"serverNow": nowMs, "maxConcurrent": scheduleMaxConcurrent(),
		"timeoutSec": int(scheduleTimeout / time.Second),
	})
}

func handleScheduleToggle(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	if err := hostOnlyRequest(r); err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	var in struct {
		PluginID string `json:"pluginId"`
		Code     string `json:"code"`
		Enabled  *bool  `json:"enabled"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	pluginID := strings.TrimSpace(in.PluginID)
	code := strings.TrimSpace(in.Code)
	if !pluginIDValid(pluginID) || code == "" || in.Enabled == nil {
		writeErr(w, http.StatusBadRequest, errors.New("需要 pluginId、code 与 enabled"))
		return
	}
	s, err := scheduleGet(pluginID, code)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if s == nil {
		writeErr(w, http.StatusNotFound, errors.New("任务不存在"))
		return
	}
	if err := scheduleSetEnabled(pluginID, code, *in.Enabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, errors.New("任务不存在"))
		} else {
			writeErr(w, http.StatusInternalServerError, err)
		}
		return
	}
	rescheduleAll()
	s.Enabled = *in.Enabled
	nextAt := int64(0)
	if s.Enabled {
		nextAt = scheduleNextAt(s, time.Now().UnixMilli())
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "enabled": s.Enabled, "nextRunAt": nextAt})
}

func handleScheduleRun(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	if err := hostOnlyRequest(r); err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	var in struct {
		PluginID string `json:"pluginId"`
		Code     string `json:"code"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	pluginID := strings.TrimSpace(in.PluginID)
	code := strings.TrimSpace(in.Code)
	if !pluginIDValid(pluginID) || code == "" {
		writeErr(w, http.StatusBadRequest, errors.New("需要 pluginId 与 code"))
		return
	}
	s, err := scheduleGet(pluginID, code)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if s == nil {
		writeErr(w, http.StatusNotFound, errors.New("任务不存在"))
		return
	}
	status, errMsg, durationMS := dispatchScheduleSync(s)
	out := map[string]any{
		"ok": status == "success", "status": status, "error": errMsg, "durationMs": durationMS,
	}
	if status == "skipped" {
		out["error"] = errMsg
	}
	writeJSON(w, http.StatusOK, out)
}

func handleScheduleDelete(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	if err := hostOnlyRequest(r); err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	var in struct {
		PluginID string `json:"pluginId"`
		Code     string `json:"code"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	pluginID := strings.TrimSpace(in.PluginID)
	code := strings.TrimSpace(in.Code)
	if !pluginIDValid(pluginID) || code == "" {
		writeErr(w, http.StatusBadRequest, errors.New("需要 pluginId 与 code"))
		return
	}
	if err := scheduleDelete(pluginID, code); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if db, err := ensureHostDB(); err == nil {
		_, _ = db.Exec("DELETE FROM plugin_schedule_runs WHERE plugin_id = ? AND code = ?", pluginID, code)
	}
	sched.mu.Lock()
	delete(sched.next, schedKey(pluginID, code))
	sched.mu.Unlock()
	wakeScheduler()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func handleScheduleRunsList(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	if err := hostOnlyRequest(r); err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	q := r.URL.Query()
	pluginID := strings.TrimSpace(q.Get("pluginId"))
	code := strings.TrimSpace(q.Get("code"))
	if pluginID != "" && !pluginIDValid(pluginID) {
		writeErr(w, http.StatusBadRequest, errors.New("无效的 pluginId"))
		return
	}
	limit := 50
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			limit = n
		}
	}
	if limit < 1 {
		limit = 1
	}
	if limit > 200 {
		limit = 200
	}
	runs, err := scheduleRunsFilter(pluginID, code, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "runs": runs})
}
