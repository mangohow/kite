package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

// ---------- 后台任务调度子系统 ----------
//
// 设计要点（design.md §1）：
//   - 任务定义持久化在宿主 SQLite 的 plugin_schedules 表，执行记录在 plugin_schedule_runs；
//   - 插件只通过 PreloadScript 暴露的 window.utools.requestSchedule / onScheduleTrigger 声明与响应；
//   - 执行模式 host（仅活跃插件页）/ launch（无活跃页时创建隐藏窗口）/ both（默认）；
//   - 插件窗口关闭后任务仍可继续（launch / both 会按需拉起隐藏页面执行后再销毁）；
//   - 并发上限默认每插件 1 个，超过记 skipped；Eval 超时记 timeout；panic / reject 记 failure。

type PluginSchedule struct {
	PluginID   string          `json:"pluginId"`
	Code       string          `json:"code"`
	Cron       string          `json:"cron,omitempty"`
	IntervalMS int64           `json:"intervalMs,omitempty"`
	OneShotAt  int64           `json:"oneShotAt,omitempty"` // Unix 毫秒
	Payload    json.RawMessage `json:"payload,omitempty"`
	Mode       string          `json:"mode"`
	Enabled    bool            `json:"enabled"`
	LastRunAt  int64           `json:"lastRunAt,omitempty"` // Unix 毫秒
	CreatedAt  int64           `json:"createdAt"`
	UpdatedAt  int64           `json:"updatedAt"`
}

type ScheduleRun struct {
	ID         int64  `json:"id"`
	PluginID   string `json:"pluginId"`
	Code       string `json:"code"`
	StartedAt  int64  `json:"startedAt"`
	FinishedAt int64  `json:"finishedAt"`
	Status     string `json:"status"` // running | success | failure | timeout | skipped
	Error      string `json:"error,omitempty"`
	DurationMS int64  `json:"durationMs"`
}

const (
	scheduleModeHost   = "host"
	scheduleModeLaunch = "launch"
	scheduleModeBoth   = "both"
)

var scheduleCodeRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,63}$`)

// 以下变量可在测试中替换以验证调度 / 路由逻辑。
var (
	scheduleDispatchFunc = dispatchScheduleToPlugin
	scheduleActivePage   = activePluginPage
	scheduleEvalOnPage   = evalScheduleOnMygoPage
	scheduleRunHidden    = runScheduleOnHiddenPage
	scheduleTimeout      = 60 * time.Second
	scheduleFinalizeWait = 3 * time.Second
)

type schedulerState struct {
	mu      sync.Mutex
	started bool
	wake    chan struct{}
	stop    chan struct{}
	done    chan struct{}
	next    map[string]int64 // key(pluginID, code) -> 下次触发 Unix 毫秒
	running map[string]int   // key -> 当前执行中的任务数
}

var sched = &schedulerState{
	wake:    make(chan struct{}, 1),
	next:    map[string]int64{},
	running: map[string]int{},
}

func schedKey(pluginID, code string) string { return pluginID + "\x00" + code }

func splitSchedKey(key string) (pluginID, code string) {
	parts := strings.SplitN(key, "\x00", 2)
	if len(parts) != 2 {
		return key, ""
	}
	return parts[0], parts[1]
}

func wakeScheduler() {
	select {
	case sched.wake <- struct{}{}:
	default:
	}
}

func scheduleMaxConcurrent() int {
	n := loadConfig().ScheduleMaxConcurrent
	if n <= 0 {
		n = 1
	}
	if n > 32 {
		n = 32
	}
	return n
}

// ---------- 持久化 ----------

func scheduleFromRow(rows interface{ Scan(...any) error }) (*PluginSchedule, error) {
	var s PluginSchedule
	var payload string
	var enabled int
	if err := rows.Scan(&s.PluginID, &s.Code, &s.Cron, &s.IntervalMS, &s.OneShotAt, &payload, &s.Mode, &enabled, &s.LastRunAt, &s.CreatedAt, &s.UpdatedAt); err != nil {
		return nil, err
	}
	s.Enabled = enabled != 0
	if strings.TrimSpace(payload) == "" {
		payload = "null"
	}
	s.Payload = json.RawMessage(payload)
	return &s, nil
}

const scheduleColumns = "plugin_id, code, cron, interval_ms, one_shot_at, payload, mode, enabled, last_run_at, created_at, updated_at"

func scheduleList() ([]*PluginSchedule, error) {
	db, err := ensureHostDB()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query("SELECT " + scheduleColumns + " FROM plugin_schedules ORDER BY plugin_id, code")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*PluginSchedule{}
	for rows.Next() {
		s, err := scheduleFromRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func scheduleGet(pluginID, code string) (*PluginSchedule, error) {
	db, err := ensureHostDB()
	if err != nil {
		return nil, err
	}
	row := db.QueryRow("SELECT "+scheduleColumns+" FROM plugin_schedules WHERE plugin_id = ? AND code = ?", pluginID, code)
	s, err := scheduleFromRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return s, err
}

func scheduleUpsert(s *PluginSchedule) error {
	db, err := ensureHostDB()
	if err != nil {
		return err
	}
	payload := string(s.Payload)
	if strings.TrimSpace(payload) == "" {
		payload = "null"
	}
	enabled := 0
	if s.Enabled {
		enabled = 1
	}
	_, err = db.Exec(`INSERT INTO plugin_schedules
		(plugin_id, code, cron, interval_ms, one_shot_at, payload, mode, enabled, last_run_at, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,0,?,?)
		ON CONFLICT(plugin_id, code) DO UPDATE SET
			cron = excluded.cron,
			interval_ms = excluded.interval_ms,
			one_shot_at = excluded.one_shot_at,
			payload = excluded.payload,
			mode = excluded.mode,
			enabled = excluded.enabled,
			updated_at = excluded.updated_at`,
		s.PluginID, s.Code, s.Cron, s.IntervalMS, s.OneShotAt, payload, s.Mode, enabled, s.CreatedAt, s.UpdatedAt)
	return err
}

func scheduleDelete(pluginID, code string) error {
	db, err := ensureHostDB()
	if err != nil {
		return err
	}
	_, err = db.Exec("DELETE FROM plugin_schedules WHERE plugin_id = ? AND code = ?", pluginID, code)
	return err
}

func scheduleSetLastRun(pluginID, code string, ms int64, disable bool) error {
	db, err := ensureHostDB()
	if err != nil {
		return err
	}
	if disable {
		_, err = db.Exec("UPDATE plugin_schedules SET last_run_at = ?, enabled = 0, updated_at = ? WHERE plugin_id = ? AND code = ?", ms, time.Now().UnixMilli(), pluginID, code)
	} else {
		_, err = db.Exec("UPDATE plugin_schedules SET last_run_at = ?, updated_at = ? WHERE plugin_id = ? AND code = ?", ms, time.Now().UnixMilli(), pluginID, code)
	}
	return err
}

func scheduleSetEnabled(pluginID, code string, enabled bool) error {
	db, err := ensureHostDB()
	if err != nil {
		return err
	}
	v := 0
	if enabled {
		v = 1
	}
	res, err := db.Exec("UPDATE plugin_schedules SET enabled = ?, updated_at = ? WHERE plugin_id = ? AND code = ?", v, time.Now().UnixMilli(), pluginID, code)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func scheduleInsertRun(pluginID, code string, startedAt int64, status string) (int64, error) {
	db, err := ensureHostDB()
	if err != nil {
		return 0, err
	}
	res, err := db.Exec("INSERT INTO plugin_schedule_runs(plugin_id, code, started_at, status) VALUES (?,?,?,?)", pluginID, code, startedAt, status)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func scheduleFinishRun(id int64, status, errMsg string, finishedAt int64, durationMS int64) {
	if db, err := ensureHostDB(); err == nil {
		_, _ = db.Exec("UPDATE plugin_schedule_runs SET status = ?, error_message = ?, finished_at = ?, duration_ms = ? WHERE id = ?", status, errMsg, finishedAt, durationMS, id)
	}
}

func scheduleInsertPlainRun(pluginID, code string, startedAt, finishedAt int64, status, errMsg string, durationMS int64) {
	if db, err := ensureHostDB(); err == nil {
		_, _ = db.Exec("INSERT INTO plugin_schedule_runs(plugin_id, code, started_at, finished_at, status, error_message, duration_ms) VALUES (?,?,?,?,?,?,?)",
			pluginID, code, startedAt, finishedAt, status, errMsg, durationMS)
	}
}

// scheduleRuns 返回某个插件的执行记录（新的在前，最多 limit 条）。
func scheduleRuns(pluginID string, limit int) ([]ScheduleRun, error) {
	return scheduleRunsFilter(pluginID, "", limit)
}

// scheduleRunsFilter 按插件 / 任务 code 过滤执行记录（pluginID 或 code 为空表示不过滤）。
func scheduleRunsFilter(pluginID, code string, limit int) ([]ScheduleRun, error) {
	db, err := ensureHostDB()
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := "SELECT id, plugin_id, code, started_at, finished_at, status, error_message, duration_ms FROM plugin_schedule_runs WHERE 1=1"
	args := []any{}
	if pluginID != "" {
		q += " AND plugin_id = ?"
		args = append(args, pluginID)
	}
	if code != "" {
		q += " AND code = ?"
		args = append(args, code)
	}
	q += " ORDER BY id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ScheduleRun{}
	for rows.Next() {
		var r ScheduleRun
		if err := rows.Scan(&r.ID, &r.PluginID, &r.Code, &r.StartedAt, &r.FinishedAt, &r.Status, &r.Error, &r.DurationMS); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// scheduleUninstallPluginCleanup 删除插件全部任务定义与执行记录（卸载/禁用时）。
func scheduleUninstallPluginCleanup(pluginID string) {
	if db, err := ensureHostDB(); err == nil {
		_, _ = db.Exec("DELETE FROM plugin_schedules WHERE plugin_id = ?", pluginID)
		_, _ = db.Exec("DELETE FROM plugin_schedule_runs WHERE plugin_id = ?", pluginID)
	}
}

// removeSchedulesForPlugin 取消该插件全部任务的调度并删除持久化定义与记录。
func removeSchedulesForPlugin(pluginID string) {
	if pluginID == "" {
		return
	}
	scheduleUninstallPluginCleanup(pluginID)
	sched.mu.Lock()
	for k := range sched.next {
		if strings.HasPrefix(k, pluginID+"\x00") {
			delete(sched.next, k)
		}
	}
	sched.mu.Unlock()
	wakeScheduler()
}

// ---------- 计算下次触发 ----------

func scheduleSpec(s *PluginSchedule) (*CronSpec, error) {
	if strings.TrimSpace(s.Cron) != "" {
		return ParseCron(s.Cron)
	}
	return nil, nil
}

// scheduleNextAt 计算任务在 now 之后的下一次触发时间（Unix 毫秒）。
func scheduleNextAt(s *PluginSchedule, nowMs int64) int64 {
	if !s.Enabled {
		return 0
	}
	switch {
	case strings.TrimSpace(s.Cron) != "":
		spec, err := ParseCron(s.Cron)
		if err != nil {
			return 0
		}
		base := time.Now()
		if nowMs > 0 {
			base = time.UnixMilli(nowMs)
		}
		base = base.Add(time.Millisecond) // Next 严格晚于 base
		next := spec.Next(base)
		if next.IsZero() {
			return 0
		}
		return next.UnixMilli()
	case s.IntervalMS > 0:
		if s.LastRunAt > 0 {
			next := s.LastRunAt + s.IntervalMS
			if next > nowMs {
				return next
			}
		}
		return nowMs + s.IntervalMS
	case s.OneShotAt > 0:
		if s.OneShotAt > nowMs {
			return s.OneShotAt
		}
		return nowMs
	}
	return 0
}

// ---------- 调度循环 ----------

// startScheduler 启动宿主调度循环，并在启动时恢复持久化任务（错过的触发只记一条 skipped，不补跑）。
func startScheduler() {
	if err := initHostDB(); err != nil {
		log.Printf("kite: scheduler db: %v", err)
		return
	}
	sched.mu.Lock()
	if sched.started {
		sched.mu.Unlock()
		return
	}
	sched.started = true
	sched.stop = make(chan struct{})
	sched.done = make(chan struct{})
	sched.next = map[string]int64{}
	sched.mu.Unlock()

	recoverMissedSchedules(time.Now().UnixMilli())
	rescheduleAll()
	go schedulerLoop()
}

// stopScheduler 停止调度循环（测试 / 退出清理）。
func stopScheduler() {
	sched.mu.Lock()
	if !sched.started {
		sched.mu.Unlock()
		return
	}
	close(sched.stop)
	done := sched.done
	sched.started = false
	sched.mu.Unlock()
	<-done
}

// recoverMissedSchedules：重启后检查 (lastRunAt, now] 内是否错过的触发，仅记录 skipped。
func recoverMissedSchedules(nowMs int64) {
	list, err := scheduleList()
	if err != nil {
		return
	}
	for _, s := range list {
		if !s.Enabled {
			continue
		}
		var missedAt int64
		switch {
		case strings.TrimSpace(s.Cron) != "":
			if s.LastRunAt > 0 {
				if spec, err := ParseCron(s.Cron); err == nil {
					if next := spec.Next(time.UnixMilli(s.LastRunAt)); !next.IsZero() && next.UnixMilli() <= nowMs {
						missedAt = next.UnixMilli()
					}
				}
			}
		case s.IntervalMS > 0:
			if s.LastRunAt > 0 && s.LastRunAt+s.IntervalMS <= nowMs {
				missedAt = s.LastRunAt + s.IntervalMS
			}
		case s.OneShotAt > 0:
			if s.OneShotAt <= nowMs {
				missedAt = s.OneShotAt
			}
		}
		if missedAt == 0 {
			continue
		}
		scheduleInsertPlainRun(s.PluginID, s.Code, missedAt, nowMs, "skipped", "进程未运行，错过触发（默认不补跑）", 0)
		_ = scheduleSetLastRun(s.PluginID, s.Code, nowMs, s.OneShotAt > 0)
	}
}

// rescheduleAll 根据数据库中的定义重算内存中的下次触发时间。
func rescheduleAll() {
	list, err := scheduleList()
	if err != nil {
		return
	}
	nowMs := time.Now().UnixMilli()
	next := map[string]int64{}
	for _, s := range list {
		if !s.Enabled {
			continue
		}
		if at := scheduleNextAt(s, nowMs); at > 0 {
			next[schedKey(s.PluginID, s.Code)] = at
		}
	}
	sched.mu.Lock()
	sched.next = next
	sched.mu.Unlock()
	wakeScheduler()
}

func schedulerLoop() {
	defer close(sched.done)
	for {
		sched.mu.Lock()
		stop := sched.stop
		earliest := int64(0)
		for _, at := range sched.next {
			if at > 0 && (earliest == 0 || at < earliest) {
				earliest = at
			}
		}
		sched.mu.Unlock()

		wait := time.Hour
		if earliest > 0 {
			if d := time.Until(time.UnixMilli(earliest)); d < wait {
				wait = d
			}
			if wait < 0 {
				wait = 0
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-stop:
			timer.Stop()
			return
		case <-sched.wake:
			timer.Stop()
			continue
		case <-timer.C:
			nowMs := time.Now().UnixMilli()
			var due []string
			sched.mu.Lock()
			for k, at := range sched.next {
				if at > 0 && at <= nowMs {
					delete(sched.next, k)
					due = append(due, k)
				}
			}
			sched.mu.Unlock()
			for _, k := range due {
				pluginID, code := splitSchedKey(k)
				triggerSchedule(pluginID, code, nowMs)
			}
		}
	}
}

func triggerSchedule(pluginID, code string, nowMs int64) {
	s, err := scheduleGet(pluginID, code)
	if err != nil || s == nil || !s.Enabled {
		return
	}
	oneShot := s.OneShotAt > 0
	if err := scheduleSetLastRun(pluginID, code, nowMs, oneShot); err != nil {
		log.Printf("kite: schedule %s/%s update last_run: %v", pluginID, code, err)
	}
	s.LastRunAt = nowMs
	if oneShot {
		s.Enabled = false
	} else {
		// 下一次触发必须以「数据库写完后的当前时间」为基准计算：
		// SQLite 写入偶尔抖动时，用旧的 nowMs 算出的下次时间可能已经过去，会导致立即重复触发。
		freshNow := time.Now().UnixMilli()
		if at := scheduleNextAt(s, freshNow); at > 0 {
			sched.mu.Lock()
			sched.next[schedKey(pluginID, code)] = at
			sched.mu.Unlock()
		}
	}
	go dispatchSchedule(s)
}

// dispatchSchedule 执行一次触发并记录运行结果（异步调用方通常用 go dispatchSchedule）。
func dispatchSchedule(s *PluginSchedule) {
	_, _, _ = dispatchScheduleSync(s)
}

// dispatchScheduleSync 同步执行一次任务调度：并发超限直接记录 skipped；
// 否则在调用方 goroutine 中执行并写入执行记录，返回最终状态、错误与耗时（宿主设置页「立即运行」复用）。
func dispatchScheduleSync(s *PluginSchedule) (status, errMsg string, durationMS int64) {
	key := schedKey(s.PluginID, s.Code)
	nowMs := time.Now().UnixMilli()
	sched.mu.Lock()
	limit := scheduleMaxConcurrent()
	if sched.running[key] >= limit {
		running := sched.running[key]
		sched.mu.Unlock()
		msg := fmt.Sprintf("并发上限（%d）已达，当前运行 %d 个", limit, running)
		scheduleInsertPlainRun(s.PluginID, s.Code, nowMs, nowMs, "skipped", msg, 0)
		return "skipped", msg, 0
	}
	sched.running[key]++
	sched.mu.Unlock()
	defer func() {
		sched.mu.Lock()
		if sched.running[key] > 0 {
			sched.running[key]--
		}
		sched.mu.Unlock()
	}()

	runID, err := scheduleInsertRun(s.PluginID, s.Code, nowMs, "running")
	if err != nil {
		log.Printf("kite: schedule %s/%s insert run: %v", s.PluginID, s.Code, err)
	}
	start := time.Now()
	status, errMsg = runScheduleProtected(s)
	finish := time.Now()
	duration := finish.Sub(start).Milliseconds()
	if status == "" {
		status = "failure"
	}
	if runID > 0 {
		scheduleFinishRun(runID, status, errMsg, finish.UnixMilli(), duration)
	} else {
		scheduleInsertPlainRun(s.PluginID, s.Code, start.UnixMilli(), finish.UnixMilli(), status, errMsg, duration)
	}
	return status, errMsg, duration
}

func runScheduleProtected(s *PluginSchedule) (status, errMsg string) {
	defer func() {
		if r := recover(); r != nil {
			status = "failure"
			errMsg = fmt.Sprintf("panic: %v", r)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), scheduleTimeout)
	defer cancel()
	status, errMsg = scheduleDispatchFunc(ctx, s)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "timeout", firstNonEmpty(errMsg, fmt.Sprintf("执行超时（%s）", scheduleTimeout))
	}
	return status, errMsg
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// ---------- 执行路由：host / launch / both ----------

func scheduleEvalScript(code string, payload json.RawMessage) string {
	if len(payload) == 0 || !json.Valid(payload) {
		payload = json.RawMessage("null")
	}
	codeJSON, _ := json.Marshal(code)
	return fmt.Sprintf("window.__utools_dispatchSchedule(%s, %s)", codeJSON, string(payload))
}

func evalScheduleOnMygoPage(ctx context.Context, pg *mygo.Page, s *PluginSchedule) (string, string) {
	if pg == nil {
		return "failure", "插件页面不存在"
	}
	_, err := pg.EvalContext(ctx, scheduleEvalScript(s.Code, s.Payload))
	if err == nil {
		return "success", ""
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "timeout", fmt.Sprintf("执行超时（%s）", scheduleTimeout)
	}
	return "failure", err.Error()
}

// activePluginPage 返回插件当前活跃的普通窗口页面（不含隐藏调度窗口）。
func activePluginPage(id string) *mygo.Page {
	pluginWinsMu.Lock()
	w := pluginWins[id]
	pluginWinsMu.Unlock()
	if w == nil || w.IsDestroyed() {
		return nil
	}
	return w.Page()
}

func dispatchScheduleToPlugin(ctx context.Context, s *PluginSchedule) (string, string) {
	p := findPlugin(s.PluginID)
	if p == nil {
		return "failure", "插件不存在或已被卸载"
	}
	if pluginDisabled(s.PluginID) {
		return "failure", "插件已被禁用"
	}
	if pluginIncompatible(*p) {
		return "failure", fmt.Sprintf("插件需要 Kite %s 及以上版本", p.MinAppVersion)
	}
	if pluginConsentState(*p) != "approved" {
		return "failure", "插件尚未获得权限授权"
	}
	mode := s.Mode
	if mode == "" {
		mode = scheduleModeBoth
	}
	if pg := scheduleActivePage(s.PluginID); pg != nil {
		return scheduleEvalOnPage(ctx, pg, s)
	}
	if mode == scheduleModeHost {
		return "skipped", "host 模式无活跃插件页面"
	}
	return scheduleRunHidden(ctx, s.PluginID, s)
}

// ---------- 隐藏窗口执行（launch / both 无活跃页时） ----------

// runScheduleOnHiddenPage 为无活跃页的插件创建隐藏窗口（Untrusted + ThrottlingOff + PreloadScript），
// 等待插件注册 onScheduleTrigger 后投递 Eval，执行完成后销毁。
func runScheduleOnHiddenPage(ctx context.Context, pluginID string, s *PluginSchedule) (string, string) {
	readyExpr := `!!(window.utools && typeof window.__utools_dispatchSchedule === "function" && typeof window.utools.__scheduleHandlerReady === "function" && window.utools.__scheduleHandlerReady())`
	script := scheduleEvalScript(s.Code, s.Payload)
	_, err := evalInHiddenPluginPage(ctx, pluginID, readyExpr, script, scheduleFinalizeWait)
	if err == nil {
		return "success", ""
	}
	if errors.Is(err, errNoHeadlessWindow) {
		return "skipped", err.Error()
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "timeout", fmt.Sprintf("执行超时（%s）", scheduleTimeout)
	}
	return "failure", err.Error()
}

// ---------- 桥接 HTTP 接口 ----------

func registerScheduleRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/schedule/register", handleScheduleRegister)
	mux.HandleFunc("/api/schedule/remove", handleScheduleRemove)
}

func scheduleOwner(r *http.Request) (string, error) {
	owner, err := pluginOwner(r)
	if err != nil {
		return "", err
	}
	if owner == "" || !pluginIDValid(owner) {
		return "", errors.New("调度接口仅限插件调用")
	}
	return owner, nil
}

func handleScheduleRegister(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, err := scheduleOwner(r)
	if err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	var in struct {
		Code     string          `json:"code"`
		Cron     string          `json:"cron"`
		Interval int64           `json:"interval"`
		OneShot  int64           `json:"oneShot"`
		Payload  json.RawMessage `json:"payload"`
		Mode     string          `json:"mode"`
		Enabled  *bool           `json:"enabled"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	code := strings.TrimSpace(in.Code)
	if !scheduleCodeRe.MatchString(code) {
		writeErr(w, http.StatusBadRequest, errors.New("无效的任务 code（字母数字开头，可含 _ . : -，最长 64）"))
		return
	}
	cron := strings.TrimSpace(in.Cron)
	interval := in.Interval
	oneShot := in.OneShot
	set := 0
	if cron != "" {
		set++
	}
	if interval != 0 {
		set++
	}
	if oneShot != 0 {
		set++
	}
	if set != 1 {
		writeErr(w, http.StatusBadRequest, errors.New("cron、interval、oneShot 必须且只能填写一个"))
		return
	}
	if cron != "" {
		if _, err := ParseCron(cron); err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("cron 表达式无效：%w", err))
			return
		}
	}
	if interval != 0 {
		if interval < 0 {
			writeErr(w, http.StatusBadRequest, errors.New("interval 必须为正整数（毫秒）"))
			return
		}
		if interval < 50 {
			writeErr(w, http.StatusBadRequest, errors.New("interval 最小 50 毫秒"))
			return
		}
	}
	if oneShot != 0 && oneShot < 0 {
		writeErr(w, http.StatusBadRequest, errors.New("oneShot 必须是毫秒时间戳"))
		return
	}
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode == "" {
		mode = scheduleModeBoth
	}
	if mode != scheduleModeHost && mode != scheduleModeLaunch && mode != scheduleModeBoth {
		writeErr(w, http.StatusBadRequest, errors.New("mode 只能是 host / launch / both"))
		return
	}
	payload := in.Payload
	if len(payload) == 0 {
		payload = json.RawMessage("null")
	}
	if !json.Valid(payload) {
		writeErr(w, http.StatusBadRequest, errors.New("payload 不是有效 JSON"))
		return
	}
	if len(payload) > 64<<10 {
		writeErr(w, http.StatusBadRequest, errors.New("payload 过大（上限 64 KB）"))
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	nowMs := time.Now().UnixMilli()
	s := &PluginSchedule{
		PluginID: owner, Code: code, Cron: cron, IntervalMS: interval, OneShotAt: oneShot,
		Payload: payload, Mode: mode, Enabled: enabled, CreatedAt: nowMs, UpdatedAt: nowMs,
	}
	if err := scheduleUpsert(s); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	rescheduleAll()
	// 返回给插件当前计算出的下次触发时间，便于调试
	stored, _ := scheduleGet(owner, code)
	nextAt := int64(0)
	if stored != nil {
		nextAt = scheduleNextAt(stored, nowMs)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "code": code, "nextRunAt": nextAt})
}

func handleScheduleRemove(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, err := scheduleOwner(r)
	if err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	code := strings.TrimSpace(in.Code)
	if code == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少任务 code"))
		return
	}
	if err := scheduleDelete(owner, code); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	sched.mu.Lock()
	delete(sched.next, schedKey(owner, code))
	sched.mu.Unlock()
	wakeScheduler()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
