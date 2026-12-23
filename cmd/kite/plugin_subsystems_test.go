package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

type subsystemHarness struct {
	h           http.Handler
	mux         *http.ServeMux
	demoToken   string
	plainToken  string
	otherToken  string
	gitlabToken string
	hostToken   string
}

func setupSubsystemHarness(t *testing.T) *subsystemHarness {
	t.Helper()
	setupPluginTestEnv(t)
	oldOS := hostSecretsOS
	hostSecretsOS = false
	oldHeadless := headlessMode
	headlessMode = false
	oldOpen := oauthOpenBrowser
	oldDispatch := scheduleDispatchFunc
	oldActive := scheduleActivePage
	oldEvalPage := scheduleEvalOnPage
	oldRunHidden := scheduleRunHidden
	oldEvalHidden := commandEvalInHidden
	oldSchedTimeout := scheduleTimeout

	// 目录与插件
	initStorageSubsystem()
	resetCommandSubsystemForTest()
	writePluginFile(t, "demo", "plugin.json", []byte(`{
      "id":"demo","name":"Demo","version":"1.0.0",
      "permissions":["auth","clipboard","commands","files","notification","schedule","storage"]
    }`))
	writePluginFile(t, "other", "plugin.json", []byte(`{
      "id":"other","name":"Other","version":"1.0.0","permissions":["storage","commands"]
    }`))
	writePluginFile(t, "plain", "plugin.json", []byte(`{"id":"plain","name":"Plain","version":"1.0.0"}`))
	// 内置 GitLab 插件（auth / commands / gitlab / shell 权限 + registryCommands + settings）
	writePluginFile(t, "gitlab", "plugin.json", []byte(`{
      "id":"gitlab","name":"GitLab","version":"0.1.0",
      "permissions":["auth","commands","gitlab","shell"],
      "registryCommands":[{"namespace":"glb","label":"GitLab","hint":"输入 GitLab 项目关键词（如 >glb:项目 或 glb 项目）","keywords":["glb","gitlab"],"authService":"gitlab"}],
      "settings":[
        {"key":"baseUrl","label":"GitLab 地址","type":"string"},
        {"key":"clientId","label":"OAuth Client ID","type":"string"},
        {"key":"clientSecret","label":"OAuth Client Secret","type":"password"},
        {"key":"scopes","label":"授权范围","type":"string","default":"api read_user"}
      ]
    }`))
	loadPlugins()
	// permissions 排序后的签名（permissionSig 会排序去重）
	if _, err := updateConfig(func(c *AppConfig) {
		c.ApprovedPlugins = map[string]string{
			"demo":   "auth,clipboard,commands,files,notification,schedule,storage",
			"other":  "commands,storage",
			"gitlab": "auth,commands,gitlab,shell",
		}
	}); err != nil {
		t.Fatal(err)
	}
	initCommandSubsystem()
	mux := http.NewServeMux()
	registerStorageRoutes(mux)
	registerScheduleRoutes(mux)
	registerAuthRoutes(mux)
	registerGitLabRoutes(mux)
	registerCommandRoutes(mux)
	registerPluginSettingsRoutes(mux)
	registerPluginManageRoutes(mux)
	registerFileSettingsRoutes(mux)
	registerScheduleAdminRoutes(mux)
	h := &subsystemHarness{
		mux:         mux,
		demoToken:   pluginToken("demo"),
		plainToken:  pluginToken("plain"),
		otherToken:  pluginToken("other"),
		gitlabToken: pluginToken("gitlab"),
		hostToken:   apiToken,
	}
	h.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := authorizeAPI(r); err != nil {
			writeErr(w, http.StatusForbidden, err)
			return
		}
		mux.ServeHTTP(w, r)
	})
	t.Cleanup(func() {
		stopScheduler()
		closeAllPluginDBs()
		closeHostDB()
		resetCommandSubsystemForTest()
		hostSecretsOS = oldOS
		headlessMode = oldHeadless
		oauthOpenBrowser = oldOpen
		scheduleDispatchFunc = oldDispatch
		scheduleActivePage = oldActive
		scheduleEvalOnPage = oldEvalPage
		scheduleRunHidden = oldRunHidden
		commandEvalInHidden = oldEvalHidden
		scheduleTimeout = oldSchedTimeout
		sched.mu.Lock()
		sched.next = map[string]int64{}
		sched.running = map[string]int{}
		sched.mu.Unlock()
	})
	return h
}

func (h *subsystemHarness) do(t *testing.T, method, path, token string, body any) (int, map[string]any) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rd = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, path, rd)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("X-Kite-Token", token)
	}
	w := httptest.NewRecorder()
	h.h.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func waitUntil(t *testing.T, timeout time.Duration, fn func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", msg)
}

// ---------- cron ----------

func TestCronParseAndNext(t *testing.T) {
	base := time.Date(2026, 12, 22, 10, 30, 15, 0, time.Local)
	spec, err := ParseCron("*/15 * * * * *") // 6 字段：每 15 秒
	if err != nil {
		t.Fatal(err)
	}
	if got := spec.Next(base); !got.Equal(time.Date(2026, 12, 22, 10, 30, 30, 0, time.Local)) {
		t.Fatalf("next = %v", got)
	}
	spec, err = ParseCron("0 */5 * * * *")
	if err != nil {
		t.Fatal(err)
	}
	if got := spec.Next(time.Date(2026, 12, 22, 10, 34, 59, 0, time.Local)); !got.Equal(time.Date(2026, 12, 22, 10, 35, 0, 0, time.Local)) {
		t.Fatalf("next5 = %v", got)
	}
	spec, err = ParseCron("30 8 * * mon-fri")
	if err != nil {
		t.Fatal(err)
	}
	next := spec.Next(time.Date(2026, 12, 25, 9, 0, 0, 0, time.Local)) // 周五 9 点之后 → 周一 8:30
	if next.Weekday() != time.Monday || next.Hour() != 8 || next.Minute() != 30 || next.Second() != 0 {
		t.Fatalf("weekday next = %v", next)
	}
	// 日 / 周都限制时为 OR
	spec, _ = ParseCron("0 9 15 * mon")
	// 2026-12-21 是周一
	if got := spec.Next(time.Date(2026, 12, 21, 9, 0, 0, 0, time.Local)); got.Day() != 15 && got.Weekday() != time.Monday {
		t.Fatalf("dom/dow OR next = %v", got)
	}
	// 年份跨年
	spec, _ = ParseCron("0 0 1 jan *")
	if got := spec.Next(time.Date(2026, 12, 22, 0, 0, 0, 0, time.Local)); got.Year() != 2027 || got.Month() != time.January || got.Day() != 1 {
		t.Fatalf("year next = %v", got)
	}
	for _, bad := range []string{"", "* * * *", "61 * * * *", "* 25 * * *", "* * 32 * *", "* * * 13 *", "* * * * 8", "*/0 * * * *", "1-5/2/3 * * * *", "a * * * *"} {
		if _, err := ParseCron(bad); err == nil {
			t.Errorf("ParseCron(%q) should fail", bad)
		}
	}
}

// ---------- storage ----------

func TestStorageKVAndDocumentsOptimisticConcurrency(t *testing.T) {
	h := setupSubsystemHarness(t)

	// 权限裁剪：无 storage 权限、宿主 token 都被拒绝
	if code, _ := h.do(t, "PUT", "/api/storage/kv?key=a", h.plainToken, map[string]any{"value": 1}); code != 403 {
		t.Fatalf("plain token storage code = %d, want 403", code)
	}
	if code, _ := h.do(t, "PUT", "/api/storage/kv?key=a", h.hostToken, map[string]any{"value": 1}); code != 403 {
		t.Fatalf("host token storage code = %d, want 403", code)
	}
	// KV：demo 写入读取，other 看不到
	if code, out := h.do(t, "PUT", "/api/storage/kv?key=theme", h.demoToken, map[string]any{"value": map[string]any{"dark": true}}); code != 200 || out["ok"] != true {
		t.Fatalf("kv put: %d %v", code, out)
	}
	if code, out := h.do(t, "GET", "/api/storage/kv?key=theme", h.demoToken, nil); code != 200 || out["exists"] != true {
		t.Fatalf("kv get: %d %v", code, out)
	} else if v, _ := out["value"].(map[string]any); v["dark"] != true {
		t.Fatalf("kv value = %v", out["value"])
	}
	if code, out := h.do(t, "GET", "/api/storage/kv?key=theme", h.otherToken, nil); code != 200 || out["exists"] != false {
		t.Fatalf("other plugin should not see demo kv: %d %v", code, out)
	}
	if code, _ := h.do(t, "DELETE", "/api/storage/kv?key=theme", h.demoToken, nil); code != 200 {
		t.Fatalf("kv delete failed")
	}
	if code, out := h.do(t, "GET", "/api/storage/kv?key=theme", h.demoToken, nil); code != 200 || out["exists"] != false {
		t.Fatalf("kv after delete: %d %v", code, out)
	}
	// 插件数据库文件确实落在 plugin-data/demo/data/data.db
	if st, err := os.Stat(filepath.Join(configDir(), "plugin-data", "demo", "data", "data.db")); err != nil || st.IsDir() {
		t.Fatalf("plugin sqlite file missing: %v", err)
	}

	// 文档乐观并发
	code, out := h.do(t, "POST", "/api/storage/doc/put", h.demoToken, map[string]any{"_id": "note-1", "title": "hello"})
	if code != 200 || out["ok"] != true || out["rev"] == "" {
		t.Fatalf("doc create: %d %v", code, out)
	}
	rev1, _ := out["rev"].(string)
	// 未带 _rev 更新已存在文档 → 409
	if code, out := h.do(t, "POST", "/api/storage/doc/put", h.demoToken, map[string]any{"_id": "note-1", "title": "x"}); code != 409 || out["conflict"] != true {
		t.Fatalf("doc put without rev: %d %v", code, out)
	}
	// _rev 不匹配 → 409
	if code, _ := h.do(t, "POST", "/api/storage/doc/put", h.demoToken, map[string]any{"_id": "note-1", "_rev": "wrong", "title": "x"}); code != 409 {
		t.Fatalf("doc put wrong rev should 409")
	}
	// 正确 _rev 更新 → rev2
	code, out = h.do(t, "POST", "/api/storage/doc/put", h.demoToken, map[string]any{"_id": "note-1", "_rev": rev1, "title": "world", "n": 2})
	if code != 200 || out["ok"] != true {
		t.Fatalf("doc update: %d %v", code, out)
	}
	rev2, _ := out["rev"].(string)
	if rev2 == "" || rev2 == rev1 {
		t.Fatalf("rev should change: %q -> %q", rev1, rev2)
	}
	code, got := h.do(t, "GET", "/api/storage/doc?id=note-1", h.demoToken, nil)
	if code != 200 || got["_id"] != "note-1" || got["_rev"] != rev2 || got["title"] != "world" || got["n"] != float64(2) {
		t.Fatalf("doc get: %d %v", code, got)
	}
	if code, _ := h.do(t, "GET", "/api/storage/doc?id=missing", h.demoToken, nil); code != 404 {
		t.Fatalf("missing doc code = %d", code)
	}
	// 删除：旧 rev 冲突、正确 rev 成功
	if code, _ := h.do(t, "POST", "/api/storage/doc/remove", h.demoToken, map[string]any{"_id": "note-1", "_rev": rev1}); code != 409 {
		t.Fatalf("doc remove stale rev should 409")
	}
	if code, _ := h.do(t, "POST", "/api/storage/doc/remove", h.demoToken, map[string]any{"_id": "note-1"}); code != 400 {
		t.Fatalf("doc remove without rev should 400")
	}
	if code, out := h.do(t, "POST", "/api/storage/doc/remove", h.demoToken, map[string]any{"_id": "note-1", "_rev": rev2}); code != 200 || out["ok"] != true {
		t.Fatalf("doc remove: %d %v", code, out)
	}
	if code, _ := h.do(t, "GET", "/api/storage/doc?id=note-1", h.demoToken, nil); code != 404 {
		t.Fatalf("doc should be gone, code = %d", code)
	}
	// 新建带 _rev 拒绝
	if code, _ := h.do(t, "POST", "/api/storage/doc/put", h.demoToken, map[string]any{"_id": "new-1", "_rev": "abc"}); code != 409 {
		t.Fatalf("new doc with rev should 409")
	}
}

func TestStorageFilesPathsAndCleanup(t *testing.T) {
	h := setupSubsystemHarness(t)
	// dataFs 读写 + 嵌套目录
	if code, out := h.do(t, "POST", "/api/storage/fs/write", h.demoToken, map[string]any{"path": "notes/a.txt", "content": "你好"}); code != 200 || out["ok"] != true {
		t.Fatalf("fs write: %d %v", code, out)
	}
	if code, out := h.do(t, "GET", "/api/storage/fs/read?path=notes/a.txt", h.demoToken, nil); code != 200 || out["content"] != "你好" {
		t.Fatalf("fs read: %d %v", code, out)
	}
	if code, out := h.do(t, "GET", "/api/storage/fs/list?path=notes", h.demoToken, nil); code != 200 {
		t.Fatalf("fs list: %d %v", code, out)
	}
	// 路径穿越 / 绝对路径 / 保留文件名
	for _, bad := range []string{"../evil.txt", "/etc/passwd", "a/../../b", "C:/x.txt", "data.db", "data.db-wal"} {
		if code, _ := h.do(t, "POST", "/api/storage/fs/write", h.demoToken, map[string]any{"path": bad, "content": "x"}); code != 400 {
			t.Errorf("fs write %q code = %d, want 400", bad, code)
		}
	}
	if code, _ := h.do(t, "GET", "/api/storage/fs/read?path=../x", h.demoToken, nil); code != 400 {
		t.Errorf("fs read traversal code = %d", code)
	}
	// path 接口（tmp / cache）与路径穿越
	code, out := h.do(t, "GET", "/api/storage/path?kind=tmp&name=preview.png", h.demoToken, nil)
	if code != 200 || !strings.Contains(fmt.Sprint(out["path"]), filepath.Join("plugin-data", "demo", "tmp")) {
		t.Fatalf("tmp path: %d %v", code, out)
	}
	if code, _ := h.do(t, "GET", "/api/storage/path?kind=tmp&name=../../evil", h.demoToken, nil); code != 400 {
		t.Errorf("path traversal should 400, got %d", code)
	}
	if code, _ := h.do(t, "GET", "/api/storage/path?kind=other&name=x", h.demoToken, nil); code != 400 {
		t.Errorf("unknown kind should 400, got %d", code)
	}
	// 启动清理 tmp，保留 cache 与 data
	base := filepath.Join(configDir(), "plugin-data", "demo")
	_ = os.WriteFile(filepath.Join(base, "tmp", "junk.bin"), []byte("x"), 0o600)
	_ = os.WriteFile(filepath.Join(base, "cache", "keep.bin"), []byte("x"), 0o600)
	cleanupPluginTmpDirs()
	if _, err := os.Stat(filepath.Join(base, "tmp", "junk.bin")); !os.IsNotExist(err) {
		t.Fatalf("tmp junk not cleaned: %v", err)
	}
	if _, err := os.Stat(filepath.Join(base, "cache", "keep.bin")); err != nil {
		t.Fatalf("cache should be kept: %v", err)
	}

	// 卸载：默认保留数据；removeData=true 清除数据（同时删代码）
	// 先造一个 other 插件的私有文档
	if code, _ := h.do(t, "POST", "/api/storage/doc/put", h.otherToken, map[string]any{"_id": "d1", "v": 1}); code != 200 {
		t.Fatalf("seed other doc failed")
	}
	if code, out := h.do(t, "POST", "/api/plugins/uninstall", h.hostToken, map[string]any{"id": "other"}); code != 200 || out["dataRemoved"] != false {
		t.Fatalf("uninstall keep data: %d %v", code, out)
	}
	otherData := filepath.Join(configDir(), "plugin-data", "other")
	if _, err := os.Stat(filepath.Join(otherData, "data", "data.db")); err != nil {
		t.Fatalf("uninstall default should keep data: %v", err)
	}
	if _, err := os.Stat(filepath.Join(pluginsDir, "other", "plugin.json")); !os.IsNotExist(err) {
		t.Fatalf("plugin code should be removed")
	}
	// 重新写回 other 代码并卸载时清除数据
	writePluginFile(t, "other", "plugin.json", []byte(`{"id":"other","name":"Other","version":"1.0.0","permissions":["storage","commands"]}`))
	loadPlugins()
	if code, out := h.do(t, "POST", "/api/plugins/uninstall", h.hostToken, map[string]any{"id": "other", "removeData": true}); code != 200 || out["dataRemoved"] != true {
		t.Fatalf("uninstall clear data: %d %v", code, out)
	}
	if _, err := os.Stat(otherData); !os.IsNotExist(err) {
		t.Fatalf("removeData should delete plugin data dir: %v", err)
	}
}

func TestSafeJoin(t *testing.T) {
	base := t.TempDir()
	good, err := safeJoin(base, "a/b.txt")
	if err != nil || good != filepath.Join(base, "a", "b.txt") {
		t.Fatalf("safeJoin good = %q %v", good, err)
	}
	for _, bad := range []string{"", ".", "..", "../a", "a/../../b", "/etc/passwd", `C:\x`, "a\x00b"} {
		if bad == "." {
			continue
		}
		if _, err := safeJoin(base, bad); err == nil {
			t.Errorf("safeJoin(%q) should fail", bad)
		}
	}
}

// ---------- schedules ----------

func TestScheduleHTTPValidationAndPermissions(t *testing.T) {
	h := setupSubsystemHarness(t)
	if code, _ := h.do(t, "POST", "/api/schedule/register", h.plainToken, map[string]any{"code": "a", "interval": 1000}); code != 403 {
		t.Fatalf("plain token schedule code = %d, want 403", code)
	}
	cases := []map[string]any{
		{"code": "bad code", "interval": 1000},
		{"code": "a"}, // 三个时间字段都没填
		{"code": "a", "cron": "0 * * * *", "interval": 1000},
		{"code": "a", "cron": "bad"},
		{"code": "a", "interval": 10},
		{"code": "a", "oneShot": -1},
		{"code": "a", "interval": 1000, "mode": "weird"},
	}
	for _, body := range cases {
		if code, _ := h.do(t, "POST", "/api/schedule/register", h.demoToken, body); code != 400 {
			t.Errorf("register %v code = %d, want 400", body, code)
		}
	}
	code, out := h.do(t, "POST", "/api/schedule/register", h.demoToken, map[string]any{
		"code": "sync", "interval": 60000, "payload": map[string]any{"since": "2026-12-01"}, "mode": "both",
	})
	if code != 200 || out["ok"] != true || out["code"] != "sync" || out["nextRunAt"].(float64) <= float64(time.Now().UnixMilli()) {
		t.Fatalf("register valid: %d %v", code, out)
	}
	if code, _ := h.do(t, "POST", "/api/schedule/register", h.otherToken, map[string]any{"code": "sync", "interval": 60000}); code != 403 {
		// other 没有 schedule 权限；同 code 不同插件本身允许（复合主键）
		t.Fatalf("other schedule should 403, got %d", code)
	}
	list, err := scheduleList()
	if err != nil || len(list) != 1 || list[0].PluginID != "demo" || list[0].Code != "sync" || list[0].Mode != "both" {
		t.Fatalf("schedule list = %+v err=%v", list, err)
	}
	if string(list[0].Payload) != `{"since":"2026-12-01"}` {
		t.Errorf("payload = %s", list[0].Payload)
	}
	if code, out := h.do(t, "POST", "/api/schedule/remove", h.demoToken, map[string]any{"code": "sync"}); code != 200 || out["ok"] != true {
		t.Fatalf("remove schedule: %d %v", code, out)
	}
	if list, _ := scheduleList(); len(list) != 0 {
		t.Fatalf("schedule not removed: %+v", list)
	}
}

func TestScheduleDispatchModesAndRecords(t *testing.T) {
	h := setupSubsystemHarness(t)
	_ = h

	// host 模式无活跃页 → skipped
	oldActive, oldEval, oldHidden := scheduleActivePage, scheduleEvalOnPage, scheduleRunHidden
	defer func() { scheduleActivePage, scheduleEvalOnPage, scheduleRunHidden = oldActive, oldEval, oldHidden }()

	scheduleActivePage = func(string) *mygo.Page { return nil }
	scheduleEvalOnPage = func(ctx context.Context, pg *mygo.Page, s *PluginSchedule) (string, string) { return "success", "" }
	hiddenCalled := 0
	scheduleRunHidden = func(ctx context.Context, pluginID string, s *PluginSchedule) (string, string) {
		hiddenCalled++
		return "success", ""
	}
	st, msg := dispatchScheduleToPlugin(context.Background(), &PluginSchedule{PluginID: "demo", Code: "c1", Mode: "host"})
	if st != "skipped" || msg == "" {
		t.Fatalf("host no page = %s %q", st, msg)
	}
	st, msg = dispatchScheduleToPlugin(context.Background(), &PluginSchedule{PluginID: "demo", Code: "c1", Mode: "both"})
	if st != "success" || hiddenCalled != 1 {
		t.Fatalf("both no page should launch hidden: %s %q calls=%d", st, msg, hiddenCalled)
	}
	st, _ = dispatchScheduleToPlugin(context.Background(), &PluginSchedule{PluginID: "demo", Code: "c1", Mode: "launch"})
	if st != "success" || hiddenCalled != 2 {
		t.Fatalf("launch mode failed: %s calls=%d", st, hiddenCalled)
	}
	// 活跃页存在时直接走 Eval，不拉隐藏页
	pageCalled := 0
	scheduleActivePage = func(string) *mygo.Page { return &mygo.Page{} }
	scheduleEvalOnPage = func(ctx context.Context, pg *mygo.Page, s *PluginSchedule) (string, string) {
		pageCalled++
		return "success", ""
	}
	st, _ = dispatchScheduleToPlugin(context.Background(), &PluginSchedule{PluginID: "demo", Code: "c1", Mode: "host"})
	if st != "success" || pageCalled != 1 || hiddenCalled != 2 {
		t.Fatalf("active page routing failed: st=%s page=%d hidden=%d", st, pageCalled, hiddenCalled)
	}
	scheduleActivePage = func(string) *mygo.Page { return nil }

	// 直接 dispatchSchedule 记录 success / failure / panic / timeout
	scheduleDispatchFunc = func(ctx context.Context, s *PluginSchedule) (string, string) { return "success", "" }
	dispatchSchedule(&PluginSchedule{PluginID: "demo", Code: "ok-run"})
	waitUntil(t, time.Second, func() bool {
		runs, _ := scheduleRuns("demo", 10)
		for _, r := range runs {
			if r.Code == "ok-run" && r.Status == "success" && r.FinishedAt > 0 && r.DurationMS >= 0 {
				return true
			}
		}
		return false
	}, "success run record")

	scheduleDispatchFunc = func(ctx context.Context, s *PluginSchedule) (string, string) { panic("boom") }
	dispatchSchedule(&PluginSchedule{PluginID: "demo", Code: "panic-run"})
	waitUntil(t, time.Second, func() bool {
		runs, _ := scheduleRuns("demo", 20)
		for _, r := range runs {
			if r.Code == "panic-run" && r.Status == "failure" && strings.Contains(r.Error, "panic") {
				return true
			}
		}
		return false
	}, "panic run record")

	oldTimeout := scheduleTimeout
	scheduleTimeout = 120 * time.Millisecond
	scheduleDispatchFunc = func(ctx context.Context, s *PluginSchedule) (string, string) {
		<-ctx.Done()
		return "", ""
	}
	dispatchSchedule(&PluginSchedule{PluginID: "demo", Code: "timeout-run"})
	scheduleTimeout = oldTimeout
	waitUntil(t, time.Second, func() bool {
		runs, _ := scheduleRuns("demo", 30)
		for _, r := range runs {
			if r.Code == "timeout-run" && r.Status == "timeout" {
				return true
			}
		}
		return false
	}, "timeout run record")

	// 并发上限：默认每插件 1 个
	release := make(chan struct{})
	started := make(chan struct{}, 4)
	scheduleDispatchFunc = func(ctx context.Context, s *PluginSchedule) (string, string) {
		if s.Code == "block" {
			started <- struct{}{}
			<-release
			return "success", ""
		}
		return "success", ""
	}
	go dispatchSchedule(&PluginSchedule{PluginID: "demo", Code: "block"})
	<-started
	dispatchSchedule(&PluginSchedule{PluginID: "demo", Code: "block"}) // 应立刻 skipped
	runs, _ := scheduleRuns("demo", 10)
	foundSkip := false
	for _, r := range runs {
		if r.Code == "block" && r.Status == "skipped" && strings.Contains(r.Error, "并发上限") {
			foundSkip = true
		}
	}
	if !foundSkip {
		t.Fatalf("concurrency skip not recorded: %+v", runs)
	}
	close(release)
	waitUntil(t, time.Second, func() bool {
		runs, _ := scheduleRuns("demo", 10)
		for _, r := range runs {
			if r.Code == "block" && r.Status == "success" {
				return true
			}
		}
		return false
	}, "block release success")
}

func TestSchedulerRuntimeIntervalOneShotAndRecovery(t *testing.T) {
	h := setupSubsystemHarness(t)
	_ = h
	var mu sync.Mutex
	counts := map[string]int{}
	scheduleDispatchFunc = func(ctx context.Context, s *PluginSchedule) (string, string) {
		mu.Lock()
		counts[s.Code]++
		mu.Unlock()
		return "success", ""
	}
	startScheduler()
	defer stopScheduler()

	// 间隔任务：70ms 至少触发 2 次
	if code, out := h.do(t, "POST", "/api/schedule/register", h.demoToken, map[string]any{"code": "tick", "interval": 70}); code != 200 {
		t.Fatalf("register tick: %d %v", code, out)
	}
	waitUntil(t, 2*time.Second, func() bool {
		runs, _ := scheduleRuns("demo", 50)
		n := 0
		for _, r := range runs {
			if r.Code == "tick" && r.Status == "success" {
				n++
			}
		}
		return n >= 2
	}, "interval task fired twice")

	// 一次性任务：触发一次后禁用且不再触发
	if code, out := h.do(t, "POST", "/api/schedule/register", h.demoToken, map[string]any{"code": "once", "oneShot": time.Now().Add(80 * time.Millisecond).UnixMilli()}); code != 200 {
		t.Fatalf("register once: %d %v", code, out)
	}
	waitUntil(t, 2*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return counts["once"] == 1
	}, "oneShot fired once")
	time.Sleep(250 * time.Millisecond)
	mu.Lock()
	if counts["once"] != 1 {
		t.Fatalf("oneShot fired %d times, want 1", counts["once"])
	}
	mu.Unlock()
	s, _ := scheduleGet("demo", "once")
	if s == nil || s.Enabled {
		t.Fatalf("oneShot schedule should be disabled after trigger: %+v", s)
	}

	// 移除任务后不再触发
	if code, _ := h.do(t, "POST", "/api/schedule/remove", h.demoToken, map[string]any{"code": "tick"}); code != 200 {
		t.Fatalf("remove tick failed")
	}
	time.Sleep(120 * time.Millisecond)
	mu.Lock()
	c1 := counts["tick"]
	mu.Unlock()
	time.Sleep(220 * time.Millisecond)
	mu.Lock()
	c2 := counts["tick"]
	mu.Unlock()
	if c2 != c1 {
		t.Fatalf("removed task still firing: %d -> %d", c1, c2)
	}

	// 重启恢复：错过的触发只记录 skipped，不补跑
	now := time.Now().UnixMilli()
	old := &PluginSchedule{PluginID: "demo", Code: "missed", IntervalMS: 1000, Mode: "both", Enabled: true, CreatedAt: now, LastRunAt: now - 5000, UpdatedAt: now}
	if err := scheduleUpsert(old); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureHostDB(); err == nil {
		if db, _ := ensureHostDB(); db != nil {
			_, _ = db.Exec("UPDATE plugin_schedules SET last_run_at = ? WHERE plugin_id = ? AND code = ?", now-5000, "demo", "missed")
		}
	}
	recoverMissedSchedules(now)
	runs, _ := scheduleRuns("demo", 50)
	foundMissed := false
	for _, r := range runs {
		if r.Code == "missed" && r.Status == "skipped" && strings.Contains(r.Error, "错过") {
			foundMissed = true
		}
	}
	if !foundMissed {
		t.Fatalf("missed run not recorded: %+v", runs)
	}

	// 卸载清理：删除该插件任务定义与记录
	removeSchedulesForPlugin("demo")
	if list, _ := scheduleList(); len(list) != 0 {
		t.Fatalf("schedules not cleaned: %+v", list)
	}
	if runs, _ := scheduleRuns("demo", 10); len(runs) != 0 {
		t.Fatalf("runs not cleaned: %+v", runs)
	}
}

// ---------- auth / OAuth / glb ----------

func TestOAuthGitLabAndGlbCommand(t *testing.T) {
	h := setupSubsystemHarness(t)
	var refreshCount int
	var accessSeq int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth/authorize":
			q := r.URL.Query()
			if q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256" || q.Get("client_id") != "test-client" {
				http.Error(w, "bad authorize", 400)
				return
			}
			dest := q.Get("redirect_uri") + "?code=test-code&state=" + url.QueryEscape(q.Get("state"))
			http.Redirect(w, r, dest, http.StatusFound)
		case "/oauth/token":
			_ = r.ParseForm()
			if r.Form.Get("client_id") != "test-client" {
				http.Error(w, "bad client", 401)
				return
			}
			accessSeq++
			switch r.Form.Get("grant_type") {
			case "authorization_code":
				if r.Form.Get("code") != "test-code" || r.Form.Get("code_verifier") == "" {
					http.Error(w, "bad code", 400)
					return
				}
				_, _ = io.WriteString(w, `{"access_token":"tok-1","refresh_token":"ref-1","expires_in":3600,"token_type":"Bearer"}`)
			case "refresh_token":
				refreshCount++
				if r.Form.Get("refresh_token") != "ref-1" {
					http.Error(w, "bad refresh", 400)
					return
				}
				_, _ = io.WriteString(w, `{"access_token":"tok-2","refresh_token":"ref-2","expires_in":3600}`)
			default:
				http.Error(w, "bad grant", 400)
			}
		case "/api/v4/user":
			if r.Header.Get("Authorization") != "Bearer tok-1" && r.Header.Get("Authorization") != "Bearer tok-2" {
				http.Error(w, "unauthorized", 401)
				return
			}
			_, _ = io.WriteString(w, `{"username":"alice"}`)
		case "/api/v4/projects":
			tok := r.Header.Get("Authorization")
			if tok != "Bearer tok-1" && tok != "Bearer tok-2" {
				http.Error(w, "unauthorized", 401)
				return
			}
			if r.URL.Query().Get("search") == "expired" {
				http.Error(w, "unauthorized", 401)
				return
			}
			if r.URL.Query().Get("search") == "recent" {
				// 验证 q 为空 / 列表分支使用 membership=true
			}
			_, _ = io.WriteString(w, `[{"id":42,"path_with_namespace":"team/app","description":"demo project","web_url":"https://gitlab.example/team/app","star_count":7,"default_branch":"main","last_activity_at":"2026-12-20T10:00:00Z"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	t.Setenv("KITE_GITLAB_BASE_URL", ts.URL)
	t.Setenv("KITE_GITLAB_CLIENT_ID", "test-client")
	t.Setenv("KITE_GITLAB_CLIENT_SECRET", "test-secret")
	oauthOpenBrowser = func(u string) error {
		resp, err := (&http.Client{Timeout: 5 * time.Second}).Get(u)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			return fmt.Errorf("browser auth status %d", resp.StatusCode)
		}
		return nil
	}
	oauthClearTokens("gitlab")

	// 命令来源：glb 由 GitLab 插件 registryCommands 声明（不再是宿主 builtin）
	foundGlb := false
	for _, c := range commandSnapshot() {
		if c.Namespace == "glb" {
			foundGlb = true
			if c.Source != "plugin:gitlab" || c.AuthService != "gitlab" {
				t.Fatalf("glb command source = %+v", c)
			}
		}
	}
	if !foundGlb {
		t.Fatal("glb command declared by gitlab plugin missing")
	}

	// 未授权：Resolver 应给出授权候选而非无匹配
	res := resolveCommandInput(">glb:proj")
	if res.Mode != "args" || res.AuthRequired != "gitlab" || len(res.Candidates) != 1 || res.Candidates[0].Kind != "auth" || !strings.Contains(res.Candidates[0].Label, "授权 GitLab") {
		t.Fatalf("unauthorized glb resolve = %+v", res)
	}
	resComplete := resolveCommandInput(">glb")
	foundAuthCand := false
	for _, c := range resComplete.Candidates {
		if c.Namespace == "glb" && c.Kind == "auth" && strings.Contains(c.Label, "授权 GitLab") {
			foundAuthCand = true
		}
	}
	if resComplete.AuthRequired != "gitlab" || !foundAuthCand {
		t.Fatalf("complete unauthorized glb = %+v", resComplete)
	}
	// 接口未授权：/api/gitlab/projects 返回 401 + authRequired
	if code, out := h.do(t, "GET", "/api/gitlab/projects?q=proj", h.gitlabToken, nil); code != 401 || out["authRequired"] != "gitlab" || out["authExpired"] != false {
		t.Fatalf("unauthorized projects = %d %v", code, out)
	}
	// HTTP 权限：plain 未声明 auth → 403；宿主 token 不能调用 GitLab 项目接口；gitlab token 可查询状态
	if code, _ := h.do(t, "GET", "/api/auth/status?service=gitlab", h.plainToken, nil); code != 403 {
		t.Fatalf("plain auth status = %d, want 403", code)
	}
	if code, _ := h.do(t, "GET", "/api/gitlab/projects?q=proj", h.plainToken, nil); code != 403 {
		t.Fatalf("plain projects = %d, want 403", code)
	}
	if code, _ := h.do(t, "GET", "/api/gitlab/projects?q=proj", h.demoToken, nil); code != 403 {
		t.Fatalf("demo projects (no gitlab perm) = %d, want 403", code)
	}
	if code, _ := h.do(t, "GET", "/api/gitlab/projects?q=proj", h.hostToken, nil); code != 403 {
		t.Fatalf("host token projects = %d, want 403", code)
	}
	if code, out := h.do(t, "GET", "/api/auth/status?service=gitlab", h.gitlabToken, nil); code != 200 || out["authorized"] != false || out["configured"] != true || out["baseUrl"] != ts.URL {
		t.Fatalf("gitlab auth status before = %d %v", code, out)
	}

	// 走 OAuth：PKCE + loopback 回调 + token 交换 + userinfo
	authRes := map[string]any{}
	_ = json.Unmarshal([]byte(launcherStartAuthJSON("gitlab")), &authRes)
	if authRes["ok"] != true || authRes["authorized"] != true || authRes["account"] != "alice" {
		t.Fatalf("start auth = %v", authRes)
	}
	if rawStore, _ := os.ReadFile(filepath.Join(configDir(), "secrets.json")); strings.Contains(string(rawStore), "tok-1") {
		t.Fatalf("access token stored in plaintext: %s", rawStore)
	}
	if code, out := h.do(t, "GET", "/api/auth/status?service=gitlab", h.gitlabToken, nil); code != 200 || out["authorized"] != true || out["expired"] != false || out["account"] != "alice" {
		t.Fatalf("auth status after = %d %v", code, out)
	}
	// 已授权：Resolve 不再提示授权；/api/gitlab/projects 返回项目列表
	res = resolveCommandInput(">glb:proj")
	if res.AuthRequired != "" || len(res.Candidates) != 0 {
		t.Fatalf("authorized glb resolve = %+v", res)
	}
	code, out := h.do(t, "GET", "/api/gitlab/projects?q=proj", h.gitlabToken, nil)
	if code != 200 || out["ok"] != true {
		t.Fatalf("projects = %d %v", code, out)
	}
	projects, _ := out["projects"].([]any)
	if len(projects) != 1 {
		t.Fatalf("projects len = %v", out["projects"])
	}
	proj, _ := projects[0].(map[string]any)
	if proj["pathWithNamespace"] != "team/app" || proj["starCount"] != float64(7) || proj["webUrl"] != "https://gitlab.example/team/app" || proj["defaultBranch"] != "main" {
		t.Fatalf("project fields = %v", proj)
	}
	// 命令执行：由 GitLab 插件页面 JS 通过隐藏页投递（测试桩模拟 JS 返回值）
	var dispatchPluginID, dispatchScript string
	commandEvalInHidden = func(ctx context.Context, pluginID, readyExpr, script string, wait time.Duration) (any, error) {
		dispatchPluginID, dispatchScript = pluginID, script
		if strings.Contains(script, `"auth-required"`) {
			return map[string]any{"authRequired": "gitlab", "authExpired": true, "text": "授权已过期，请重新授权 GitLab"}, nil
		}
		return map[string]any{"title": "GitLab 项目（1）", "text": "team/app  ★7"}, nil
	}
	execOut := map[string]any{}
	_ = json.Unmarshal([]byte(launcherExecuteCommandJSON("glb", "proj")), &execOut)
	if execOut["ok"] != true {
		t.Fatalf("authorized glb exec = %v", execOut)
	}
	result, _ := execOut["result"].(map[string]any)
	if !strings.Contains(fmt.Sprint(result["text"]), "team/app") || !strings.Contains(fmt.Sprint(result["text"]), "★7") {
		t.Fatalf("glb result = %v", result)
	}
	if dispatchPluginID != "gitlab" || !strings.Contains(dispatchScript, `__utools_dispatchCommand(\"glb\", \"proj\")`) && !strings.Contains(dispatchScript, "glb") {
		t.Fatalf("dispatch = %q %q", dispatchPluginID, dispatchScript)
	}
	// 执行成功累加 usage_count
	if u := loadCommandUsage()["glb"]; u.count != 1 || u.last == 0 {
		t.Fatalf("glb usage = %+v", u)
	}
	// 插件返回 authRequired：执行失败且不累加频率
	execOut = map[string]any{}
	_ = json.Unmarshal([]byte(launcherExecuteCommandJSON("glb", "auth-required")), &execOut)
	if execOut["ok"] != false || execOut["authRequired"] != "gitlab" || execOut["authExpired"] != true {
		t.Fatalf("auth-required glb exec = %v", execOut)
	}
	if u := loadCommandUsage()["glb"]; u.count != 1 {
		t.Fatalf("auth-required should not count usage: %+v", u)
	}

	// 令牌临过期自动刷新
	if err := hostSecretSet(oauthSecretKey("gitlab", "expires_at"), []byte("1")); err != nil {
		t.Fatal(err)
	}
	tok, err := oauthAccessToken("gitlab")
	if err != nil || tok != "tok-2" || refreshCount != 1 {
		t.Fatalf("refresh token = %q err=%v refreshCount=%d", tok, err, refreshCount)
	}

	// GitLab API 返回 401：清理 token 并提示已过期（返回 401 + authRequired/authExpired）
	code, out = h.do(t, "GET", "/api/gitlab/projects?q=expired", h.gitlabToken, nil)
	if code != 401 || out["authRequired"] != "gitlab" || out["authExpired"] != true {
		t.Fatalf("401 projects = %d %v", code, out)
	}
	if authorized, _, _ := oauthStatusFor("gitlab"); authorized {
		t.Fatalf("401 should clear tokens")
	}

	// 登出
	if err := hostSecretSet(oauthSecretKey("gitlab", "access_token"), []byte("tok-1")); err != nil {
		t.Fatal(err)
	}
	if code, _ := h.do(t, "POST", "/api/auth/logout", h.gitlabToken, map[string]any{"service": "gitlab"}); code != 200 {
		t.Fatalf("logout failed")
	}
	if authorized, _, _ := oauthStatusFor("gitlab"); authorized {
		t.Fatalf("logout should clear tokens")
	}
}

func TestGitLabPluginSelfSettingsAndDisabledCommand(t *testing.T) {
	h := setupSubsystemHarness(t)
	// 插件页面保存自己的设置（POST /api/plugin/settings）：password 加密落盘
	code, out := h.do(t, "POST", "/api/plugin/settings", h.gitlabToken, map[string]any{
		"values": map[string]any{"baseUrl": "https://gitlab.example.com", "clientId": "cid-1", "clientSecret": "csecret-1", "scopes": "api"},
	})
	if code != 200 || out["ok"] != true {
		t.Fatalf("plugin self settings POST = %d %v", code, out)
	}
	raw, err := os.ReadFile(filepath.Join(configDir(), "plugin-data", "gitlab", "settings.json"))
	if err != nil || strings.Contains(string(raw), "csecret-1") || !strings.Contains(string(raw), secretPrefix) {
		t.Fatalf("plugin secret not encrypted: %v %s", err, raw)
	}
	if code, out := h.do(t, "GET", "/api/plugin/settings", h.gitlabToken, nil); code != 200 {
		t.Fatalf("plugin self settings GET = %d %v", code, out)
	} else if vals, _ := out["settings"].(map[string]any); vals["clientId"] != "cid-1" || vals["scopes"] != "api" {
		t.Fatalf("plugin self settings = %v", vals)
	}
	// 未知字段 / 类型错误沿用 schema 校验
	if code, out := h.do(t, "POST", "/api/plugin/settings", h.gitlabToken, map[string]any{"values": map[string]any{"nope": "x"}}); code != 400 || !strings.Contains(fmt.Sprint(out["error"]), "未知的设置项") {
		t.Fatalf("invalid plugin self settings = %d %v", code, out)
	}
	if code, _ := h.do(t, "POST", "/api/plugin/settings", h.demoToken, map[string]any{"values": map[string]any{"baseUrl": "x"}}); code != 400 {
		t.Fatalf("demo plugin has no settings schema, want 400 got %d", code)
	}

	// 禁用插件后：插件命令被取消注册，Resolver 不再显示 glb，执行被拒绝
	if code, out := h.do(t, "POST", "/api/plugins/disable", h.hostToken, map[string]any{"id": "gitlab", "disabled": true}); code != 200 {
		t.Fatalf("disable gitlab = %d %v", code, out)
	}
	t.Cleanup(func() {
		loadPlugins()
	})
	found := false
	for _, c := range commandSnapshot() {
		if c.Namespace == "glb" {
			found = true
		}
	}
	if found {
		t.Fatal("glb should be removed after disabling gitlab plugin")
	}
	ex := map[string]any{}
	_ = json.Unmarshal([]byte(launcherExecuteCommandJSON("glb", "proj")), &ex)
	if ex["ok"] != false {
		t.Fatalf("disabled plugin command exec = %v", ex)
	}
	// 重新启用后由 loadPlugins 重新同步清单命令
	if code, out := h.do(t, "POST", "/api/plugins/disable", h.hostToken, map[string]any{"id": "gitlab", "disabled": false}); code != 200 {
		t.Fatalf("enable gitlab = %d %v", code, out)
	}
	found = false
	for _, c := range commandSnapshot() {
		if c.Namespace == "glb" && c.Source == "plugin:gitlab" {
			found = true
		}
	}
	if !found {
		t.Fatal("glb should be restored after enabling gitlab plugin")
	}
}

func TestOAuthStartRequiresConfig(t *testing.T) {
	setupSubsystemHarness(t)
	t.Setenv("KITE_GITLAB_BASE_URL", "http://127.0.0.1:1")
	t.Setenv("KITE_GITLAB_CLIENT_ID", "")
	out := map[string]any{}
	_ = json.Unmarshal([]byte(launcherStartAuthJSON("gitlab")), &out)
	if out["ok"] != false || !strings.Contains(fmt.Sprint(out["error"]), "KITE_GITLAB_CLIENT_ID") {
		t.Fatalf("auth without client id = %v", out)
	}
}

// ---------- commands / completion ----------

func TestParseInputPure(t *testing.T) {
	ensureCommandRegistry()
	cmds := commandSnapshot()
	// glb 由 GitLab 插件清单声明（独立测试不依赖插件环境），这里以纯函数输入补充一份
	cmds = append(cmds, RegistryCommand{Namespace: "glb", Keywords: []string{"glb", "gitlab"}, Label: "GitLab", AlphaKey: commandAlphaKey("GitLab")})
	cases := []struct {
		raw  string
		mode InputMode
		ns   string
		q    string
	}{
		{"", InputNormal, "", ""},
		{"hello", InputNormal, "", ""},
		{">", InputCommandComplete, "", ""},
		{">fi", InputCommandComplete, "", "fi"},
		{">file", InputCommandComplete, "", "file"},
		{">file:", InputCommandArgs, "file", ""},
		{">file:简历", InputCommandArgs, "file", "简历"},
		{">file 简历", InputCommandArgs, "file", "简历"},
		{"file 简历", InputCommandArgs, "file", "简历"},
		{"glb team/app", InputCommandArgs, "glb", "team/app"},
		{"foo bar", InputNormal, "", ""},
		{">foo bar", InputCommandComplete, "", "foo bar"},
	}
	for _, c := range cases {
		got := ParseInput(c.raw, cmds)
		if got.Mode != c.mode || got.Namespace != c.ns || got.Query != c.q {
			t.Errorf("ParseInput(%q) = %+v, want mode=%v ns=%q q=%q", c.raw, got, c.mode, c.ns, c.q)
		}
	}
	// 纯函数：重复调用结果一致
	if a, b := ParseInput(">file:abc", cmds), ParseInput(">file:abc", cmds); a != b {
		t.Fatalf("ParseInput not pure: %+v vs %+v", a, b)
	}
}

func TestCommandRegistryCompletionOrderingAndFiltering(t *testing.T) {
	h := setupSubsystemHarness(t)

	// 无 commands 权限被拒
	if code, _ := h.do(t, "POST", "/api/commands/register", h.plainToken, map[string]any{"namespace": "x", "label": "X"}); code != 403 {
		t.Fatalf("plain register command code = %d, want 403", code)
	}
	// 合法注册
	if code, out := h.do(t, "POST", "/api/commands/register", h.demoToken, map[string]any{"namespace": "notes", "label": "笔记搜索", "hint": "输入笔记关键词"}); code != 200 || out["namespace"] != "notes" {
		t.Fatalf("register notes: %d %v", code, out)
	}
	if code, out := h.do(t, "POST", "/api/commands/register", h.demoToken, map[string]any{"namespace": "translate", "label": "翻译", "hint": "输入要翻译的文本"}); code != 200 {
		t.Fatalf("register translate: %d %v", code, out)
	}
	// 冲突：namespace 占用 / 标识符共享（keyword 与 namespace 同名）
	if code, out := h.do(t, "POST", "/api/commands/register", h.demoToken, map[string]any{"namespace": "file", "label": "伪造文件"}); code != 400 || !strings.Contains(fmt.Sprint(out["error"]), "占用") {
		t.Fatalf("conflict namespace: %d %v", code, out)
	}
	if code, _ := h.do(t, "POST", "/api/commands/register", h.demoToken, map[string]any{"namespace": "Bad Name"}); code != 400 {
		t.Fatalf("invalid namespace should 400, got %d", code)
	}
	// 跨插件 namespace 冲突
	if code, out := h.do(t, "POST", "/api/commands/register", h.otherToken, map[string]any{"namespace": "notes", "label": "Other Notes"}); code != 400 || !strings.Contains(fmt.Sprint(out["error"]), "plugin:demo") {
		t.Fatalf("cross plugin conflict: %d %v", code, out)
	}
	// 同来源重复注册是更新
	if code, _ := h.do(t, "POST", "/api/commands/register", h.demoToken, map[string]any{"namespace": "notes", "label": "笔记搜索 Pro"}); code != 200 {
		t.Fatalf("re-register same plugin failed: %d", code)
	}
	// 中文 AlphaKey 取拼音首字母：搜索文件 → sswj；翻译 → fy
	if ak := commandAlphaKey("搜索文件"); ak != "sswj" {
		t.Fatalf("alphaKey 搜索文件 = %q", ak)
	}
	if ak := commandAlphaKey("翻译"); ak != "fy" {
		t.Fatalf("alphaKey 翻译 = %q", ak)
	}

	// 补全：> 显示所有命令
	res := resolveCommandInput(">")
	names := map[string]bool{}
	for _, c := range res.Candidates {
		names[c.Namespace] = true
		if c.Group != "all" {
			t.Errorf("fresh command %s group = %s, want all", c.Namespace, c.Group)
		}
	}
	for _, want := range []string{"file", "dir", "glb", "notes", "translate"} {
		if !names[want] {
			t.Errorf("command %s missing in complete list: %+v", want, res.Candidates)
		}
	}

	// 分档排序：常用档（usage>=3 或 7 天内使用）在前，其余按 AlphaKey 升序
	for i := 0; i < 3; i++ {
		recordCommandUsage("dir")
	}
	recordCommandUsage("file") // 最近使用 → 也进入常用档
	res = resolveCommandInput(">")
	if len(res.Candidates) < 2 || res.Candidates[0].Namespace != "dir" || res.Candidates[0].Group != "common" || res.Candidates[0].UsageCount != 3 {
		t.Fatalf("common ordering failed: %+v", res.Candidates)
	}
	if res.Candidates[1].Namespace != "file" || res.Candidates[1].Group != "common" {
		t.Fatalf("recent usage should be common: %+v", res.Candidates[:3])
	}
	// 其余全为 all 且按 alphaKey 升序
	seenAll := false
	prevAlpha := ""
	for _, c := range res.Candidates {
		if c.Group == "common" {
			if seenAll {
				t.Errorf("common candidate after all: %+v", res.Candidates)
			}
			continue
		}
		seenAll = true
		if prevAlpha != "" && c.AlphaKey < prevAlpha {
			t.Errorf("all group not sorted by alphaKey: %q after %q", c.AlphaKey, prevAlpha)
		}
		prevAlpha = c.AlphaKey
	}
	// 筛选：前缀 fi → file
	res = resolveCommandInput(">fi")
	if len(res.Candidates) != 1 || res.Candidates[0].Namespace != "file" {
		t.Fatalf(">fi = %+v", res.Candidates)
	}
	// 子序列 fl → file（folder 的 f…l 也满足子序列，所以只要求包含 file）
	res = resolveCommandInput(">fl")
	foundFlFile := false
	for _, c := range res.Candidates {
		if c.Namespace == "file" {
			foundFlFile = true
		}
	}
	if !foundFlFile {
		t.Fatalf(">fl missing file: %+v", res.Candidates)
	}
	// 拼音首字母 / 全拼：fy → 翻译；fanyi → 翻译
	for _, q := range []string{"fy", "fanyi"} {
		res = resolveCommandInput(">" + q)
		found := false
		for _, c := range res.Candidates {
			if c.Namespace == "translate" {
				found = true
			}
		}
		if !found {
			t.Errorf("pinyin query %q missing translate: %+v", q, res.Candidates)
		}
	}
	// Label 匹配：sou → 搜索文件/搜索文件夹（拼音全拼）；label 子串
	res = resolveCommandInput(">sou")
	foundFile := false
	for _, c := range res.Candidates {
		if c.Namespace == "file" {
			foundFile = true
		}
	}
	if !foundFile {
		t.Errorf("label/pinyin query sou missing file: %+v", res.Candidates)
	}
	// 未知 namespace：>zzz → complete + 全部命令 + 轻提示
	res = resolveCommandInput(">zzz")
	if res.Mode != "complete" || len(res.Candidates) == 0 || !strings.Contains(res.Message, "没有名为") {
		t.Fatalf("unknown namespace = %+v", res)
	}
	// 参数模式返回 Hint
	res = resolveCommandInput(">notes:")
	if res.Mode != "args" || res.Hint != "输入笔记关键词" {
		t.Fatalf("args hint = %+v", res)
	}
	// 参数模式保留已输入 query
	res = resolveCommandInput("notes hello world")
	if res.Mode != "args" || res.Namespace != "notes" || res.Query != "hello world" {
		t.Fatalf("keyword args = %+v snapshot=%+v", res, commandSnapshot())
	}
	// 频率跨重启保留（重新初始化注册表后从 SQLite 读回）
	resetCommandSubsystemForTest()
	initCommandSubsystem()
	usage := loadCommandUsage()
	if usage["dir"].count != 3 || usage["file"].count != 1 {
		t.Fatalf("usage not persisted: %+v", usage)
	}
	// 注册表恢复持久化插件命令
	cmds := commandSnapshot()
	foundNotes := false
	for _, c := range cmds {
		if c.Namespace == "notes" && c.Source == "plugin:demo" && c.Label == "笔记搜索 Pro" {
			foundNotes = true
		}
	}
	if !foundNotes {
		t.Fatalf("plugin command not restored from DB: %+v", cmds)
	}
}

func TestPluginCommandExecutionRouting(t *testing.T) {
	h := setupSubsystemHarness(t)
	if code, _ := h.do(t, "POST", "/api/commands/register", h.demoToken, map[string]any{"namespace": "notes", "label": "笔记搜索", "hint": "输入关键词"}); code != 200 {
		t.Fatalf("register notes failed")
	}
	oldActive, oldHidden := scheduleActivePage, commandEvalInHidden
	defer func() { scheduleActivePage, commandEvalInHidden = oldActive, oldHidden }()
	usedHidden := 0
	commandEvalInHidden = func(ctx context.Context, pluginID, readyExpr, script string, timeout time.Duration) (any, error) {
		usedHidden++
		if pluginID != "demo" || !strings.Contains(script, `__utools_dispatchCommand("notes", "hello")`) || !strings.Contains(readyExpr, `__commandHandlerReady("notes")`) {
			t.Fatalf("unexpected hidden eval: plugin=%s ready=%s script=%s", pluginID, readyExpr, script)
		}
		return "找到 2 条笔记", nil
	}
	// 无活跃页 → 隐藏页面路由
	scheduleActivePage = func(string) *mygo.Page { return nil }
	out := map[string]any{}
	_ = json.Unmarshal([]byte(launcherExecuteCommandJSON("notes", "hello")), &out)
	if out["ok"] != true || usedHidden != 1 {
		t.Fatalf("plugin command via hidden = %v hidden=%d", out, usedHidden)
	}
	result, _ := out["result"].(map[string]any)
	if result["text"] != "找到 2 条笔记" {
		t.Fatalf("plugin command result = %v", result)
	}
	if u := loadCommandUsage()["notes"]; u.count != 1 {
		t.Fatalf("plugin command usage = %+v", u)
	}
	// 隐藏页出错 → 失败，不累加 usage
	commandEvalInHidden = func(ctx context.Context, pluginID, readyExpr, script string, timeout time.Duration) (any, error) {
		return nil, fmt.Errorf("no handler for command: notes")
	}
	out = map[string]any{}
	_ = json.Unmarshal([]byte(launcherExecuteCommandJSON("notes", "again")), &out)
	if out["ok"] != false || !strings.Contains(fmt.Sprint(out["error"]), "no handler") {
		t.Fatalf("plugin command error = %v", out)
	}
	if u := loadCommandUsage()["notes"]; u.count != 1 {
		t.Fatalf("failed exec should not increment usage: %+v", u)
	}
	// 未知命令
	out = map[string]any{}
	_ = json.Unmarshal([]byte(launcherExecuteCommandJSON("nope", "x")), &out)
	if out["ok"] != false || !strings.Contains(fmt.Sprint(out["error"]), "未知命令") {
		t.Fatalf("unknown command = %v", out)
	}
	// 插件卸载后命令被清理
	if code, _ := h.do(t, "POST", "/api/plugins/uninstall", h.hostToken, map[string]any{"id": "demo"}); code != 200 {
		t.Fatalf("uninstall demo failed")
	}
	if _, exists := cmdSys.byNS["notes"]; exists {
		t.Fatalf("plugin command should be removed after uninstall")
	}
	if u := loadCommandUsage(); u["notes"].count != 0 {
		t.Fatalf("plugin command usage should be cleaned: %+v", u)
	}
}

// ---------- FileIndex ----------

func TestFileSearchMinimalAndContentMatch(t *testing.T) {
	setupSubsystemHarness(t)
	root := t.TempDir()
	sub := filepath.Join(root, "docs")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	report := filepath.Join(root, "report.txt")
	if err := os.WriteFile(report, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "resume.md"), []byte("cv"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 关闭 Everything（不可达端口）与 es，并配置最小索引根目录
	if _, err := updateConfig(func(c *AppConfig) {
		c.EverythingHost = "127.0.0.1"
		c.EverythingPort = 1
		c.EsPath = filepath.Join(root, "no-such-es.exe")
		c.FileSearchRoots = []string{root}
	}); err != nil {
		t.Fatal(err)
	}
	results, err := searchFiles(context.Background(), "report", FileKindFile, 10)
	if err != nil || len(results) != 1 || results[0].Path != report || results[0].IsDir {
		t.Fatalf("minimal file search = %+v err=%v", results, err)
	}
	results, err = searchFiles(context.Background(), "docs", FileKindDir, 10)
	if err != nil || len(results) != 1 || results[0].Path != sub || !results[0].IsDir {
		t.Fatalf("minimal dir search = %+v err=%v", results, err)
	}
	// 内置命令执行
	out := map[string]any{}
	_ = json.Unmarshal([]byte(launcherExecuteCommandJSON("file", "resume")), &out)
	if out["ok"] != true {
		t.Fatalf("file command exec = %v", out)
	}
	if r, _ := out["result"].(map[string]any); !strings.Contains(fmt.Sprint(r["text"]), "resume.md") {
		t.Fatalf("file command result = %v", out["result"])
	}
	out = map[string]any{}
	_ = json.Unmarshal([]byte(launcherExecuteCommandJSON("dir", "docs")), &out)
	if out["ok"] != true {
		t.Fatalf("dir command exec = %v", out)
	}
	if r, _ := out["result"].(map[string]any); !strings.Contains(fmt.Sprint(r["text"]), "[文件夹]") {
		t.Fatalf("dir command result = %v", out["result"])
	}
	// 内容感知匹配：文件路径 → file 命令；目录路径 → dir 命令；普通文本 → normal
	res := resolveCommandInput(report)
	if res.Mode != "content" || len(res.Candidates) != 1 || res.Candidates[0].Namespace != "file" {
		t.Fatalf("content match file = %+v", res)
	}
	res = resolveCommandInput(sub)
	if res.Mode != "content" || len(res.Candidates) != 1 || res.Candidates[0].Namespace != "dir" {
		t.Fatalf("content match dir = %+v", res)
	}
	if res := resolveCommandInput("just some text"); res.Mode != "normal" {
		t.Fatalf("plain text should be normal: %+v", res)
	}
	// /api/files/test（宿主 token 可用）
	h := setupSubsystemHarness(t)
	if code, out := h.do(t, "GET", "/api/files/test", h.hostToken, nil); code != 200 {
		t.Fatalf("files test = %d %v", code, out)
	} else if ev, _ := out["everything"].(map[string]any); ev["available"] != false {
		t.Fatalf("files test everything = %v", out)
	}
}

func TestFileSearchEverythingHTTP(t *testing.T) {
	setupSubsystemHarness(t)
	var seenQuery url.Values
	ev := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenQuery = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"results":[
          {"name":"resume.pdf","path":"C:\\Users\\me\\resume.pdf","type":"file","size":1234},
          {"name":"resume-dir","path":"C:\\Users\\me\\resume-dir","type":"folder","size":0},
          {"name":"other.txt","path":"C:\\Users\\me\\other.txt","type":"file","size":1}
        ]}`)
	}))
	defer ev.Close()
	u, _ := url.Parse(ev.URL)
	port := 0
	_, _ = fmt.Sscanf(u.Port(), "%d", &port)
	if _, err := updateConfig(func(c *AppConfig) {
		c.EverythingHost = u.Hostname()
		c.EverythingPort = port
	}); err != nil {
		t.Fatal(err)
	}
	results, err := searchFiles(context.Background(), "resume", FileKindFile, 10)
	if err != nil || len(results) != 2 || results[0].Name != "resume.pdf" || results[1].IsDir {
		t.Fatalf("everything search = %+v err=%v", results, err)
	}
	if seenQuery.Get("search") != "resume" || seenQuery.Get("json") != "1" || seenQuery.Get("path_column") != "1" || seenQuery.Get("count") == "" {
		t.Errorf("everything query = %v", seenQuery)
	}
	results, err = searchFiles(context.Background(), "resume", FileKindDir, 10)
	if err != nil || len(results) != 1 || results[0].Name != "resume-dir" || !results[0].IsDir {
		t.Fatalf("everything dir = %+v err=%v", results, err)
	}
	s := &fileSearchService{}
	if ok, err := s.probeEverything(context.Background()); !ok || err != nil {
		t.Fatalf("probe everything = %v %v", ok, err)
	}
}

func TestEverythingHTTPRealFormatAndBundledConfig(t *testing.T) {
	setupSubsystemHarness(t)
	var seenQuery url.Values
	ev := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenQuery = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		// 官方 Everything HTTP：path 是父目录、size 是字符串、date_modified 是 FILETIME 字符串
		_, _ = io.WriteString(w, `{"totalResults":3,"results":[
          {"type":"file","name":"report-2026.pdf","path":"C:\\Users\\me\\Documents","size":"2048","date_modified":"133900000000000000"},
          {"type":"folder","name":"Projects","path":"C://Users//me","size":"","date_modified":"133900000000000000"},
          {"type":"folder","name":"D:\\Archive","path":"","size":"","date_modified":""}
        ]}`)
	}))
	defer ev.Close()
	u, _ := url.Parse(ev.URL)
	port := 0
	_, _ = fmt.Sscanf(u.Port(), "%d", &port)
	if _, err := updateConfig(func(c *AppConfig) {
		c.EverythingHost = u.Hostname()
		c.EverythingPort = port
	}); err != nil {
		t.Fatal(err)
	}
	files, err := searchFiles(context.Background(), "report", FileKindFile, 10)
	if err != nil || len(files) != 1 {
		t.Fatalf("real-format files = %+v err=%v", files, err)
	}
	wantPath := filepath.Join(`C:\Users\me\Documents`, "report-2026.pdf")
	if files[0].Name != "report-2026.pdf" || files[0].Path != wantPath || files[0].Size != 2048 || files[0].IsDir || files[0].ModTime.Year() < 2000 {
		t.Fatalf("real-format file result = %+v (want path %q)", files[0], wantPath)
	}
	if seenQuery.Get("size_column") != "1" || seenQuery.Get("date_modified_column") != "1" || seenQuery.Get("path_column") != "1" {
		t.Fatalf("everything query columns = %v", seenQuery)
	}
	dirs, err := searchFiles(context.Background(), "Projects", FileKindDir, 10)
	if err != nil || len(dirs) != 2 {
		t.Fatalf("real-format dirs = %+v err=%v", dirs, err)
	}
	if dirs[0].Name != "Projects" || dirs[0].Path != filepath.Join(`C:\Users\me`, "Projects") || !dirs[0].IsDir || dirs[0].Size != 0 {
		t.Fatalf("dir join result = %+v", dirs[0])
	}
	if dirs[1].Name != "Archive" || dirs[1].Path != `D:\Archive` || !dirs[1].IsDir {
		t.Fatalf("absolute dir result = %+v", dirs[1])
	}
	// 旧的“path 即完整路径 + 数字 size”格式仍兼容
	if got := everythingEntryFullPath(everythingEntry{Name: "resume.pdf", Path: `C:\Users\me\resume.pdf`}); got != `C:\Users\me\resume.pdf` {
		t.Fatalf("legacy full path = %q", got)
	}

	// 内置 Everything 折叠配置生成
	root := t.TempDir()
	subA := filepath.Join(root, "a")
	subB := filepath.Join(root, "b")
	_ = os.MkdirAll(subA, 0o755)
	_ = os.MkdirAll(subB, 0o755)
	if _, err := updateConfig(func(c *AppConfig) {
		c.FileSearchRoots = []string{subA, subA, subB}
	}); err != nil {
		t.Fatal(err)
	}
	folders := bundledEverythingFolders()
	// 自定义目录要么直接列出，要么已被固定磁盘根目录覆盖（Windows 上 subA/subB 位于 C: 下），
	// 同一路径绝不允许出现两次。
	countA, countB, countBase := 0, 0, 0
	for _, f := range folders {
		if strings.EqualFold(f, subA) {
			countA++
		}
		if strings.EqualFold(f, subB) {
			countB++
		}
		for _, root := range fixedDriveRoots() {
			if strings.EqualFold(f, root) {
				countBase++
			}
		}
	}
	if countA > 1 || countB > 1 || countBase != len(fixedDriveRoots()) {
		t.Fatalf("bundled folders dedupe = %v (a=%d b=%d base=%d)", folders, countA, countB, countBase)
	}
	if runtime.GOOS != "windows" && (countA != 1 || countB != 1) {
		t.Fatalf("non-windows bundled folders should include custom roots: %v", folders)
	}
	// 合并规则：base 目录覆盖其子目录（不重复索引）；不相关的额外目录保留；重复项只出现一次。
	baseDir, inside := t.TempDir(), ""
	inside = filepath.Join(baseDir, "inside")
	_ = os.MkdirAll(inside, 0o755)
	outside := filepath.Join(t.TempDir(), "outside")
	_ = os.MkdirAll(outside, 0o755)
	merged := mergeIndexFolders([]string{baseDir, baseDir}, []string{inside, outside, outside, filepath.Join(outside, "..", "outside")})
	if len(merged) != 2 || !strings.EqualFold(merged[0], baseDir) || !strings.EqualFold(merged[1], outside) {
		t.Fatalf("mergeIndexFolders = %v, want [%s %s]", merged, baseDir, outside)
	}
	ini := bundledEverythingIni(37333, "kite-test", []string{subA, subB})
	for _, want := range []string{
		"[Everything]", "app_data=0", "instance_name=kite-test", "run_in_background=1",
		"http_server_enabled=1", "http_server_port=37333", "http_server_bindings=127.0.0.1",
		"http_server_allow_file_download=0", "folder_update_rescan_asap=1",
		`folders="` + filepath.ToSlash(subA) + `","` + filepath.ToSlash(subB) + `"`, "folder_monitor_changes=1,1", "folder_update_types=1,1", "folder_update_intervals=60,60",
	} {
		if !strings.Contains(ini, want) {
			t.Errorf("bundled ini missing %q:/n%s", want, ini)
		}
	}
	// 未调用 startBundledEverything 时端点为空（单元测试不启动外部进程）
	if ep := bundledEverythingEndpoint(context.Background()); ep != "" {
		t.Fatalf("bundled endpoint should be empty before start, got %q", ep)
	}
	info := bundledEverythingInfo()
	if info["enabled"] != false || info["ready"] != false {
		t.Fatalf("bundled info before start = %v", info)
	}
}

func TestFixedDriveRootsAndMergeFolders(t *testing.T) {
	if runtime.GOOS == "windows" {
		roots := fixedDriveRoots()
		if len(roots) == 0 {
			t.Fatalf("fixedDriveRoots returned none on windows")
		}
		for _, r := range roots {
			if len(r) < 2 || r[1] != ':' || !strings.HasSuffix(r, `\`) {
				t.Fatalf("bad fixed drive root: %q", r)
			}
			if strings.EqualFold(r, `A://`) || strings.EqualFold(r, `B://`) {
				t.Fatalf("floppy drive should not be treated as fixed: %q", r)
			}
		}
	} else if roots := fixedDriveRoots(); len(roots) != 0 {
		t.Fatalf("non-windows fixedDriveRoots = %v", roots)
	}
	// pathWithin：同级 / 子目录 / 大小写 / 前缀相似但非子目录
	base := filepath.Join(t.TempDir(), "proj")
	if !pathWithin(base, base) || !pathWithin(filepath.Join(base, "sub"), base) {
		t.Fatalf("pathWithin should match same / child")
	}
	if pathWithin(base+"2", base) || pathWithin(filepath.Dir(base), base) {
		t.Fatalf("pathWithin false positive")
	}
}

func TestFileSearchBundledPreferredOverEs(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("es.exe 空输出回退用例复用 Windows 自带 hostname.exe 作为无结果桩")
	}
	setupSubsystemHarness(t)
	sysRoot := os.Getenv("SystemRoot")
	if sysRoot == "" {
		t.Skip("SystemRoot not set")
	}
	stubSrc := filepath.Join(sysRoot, "System32", "hostname.exe")
	if _, err := os.Stat(stubSrc); err != nil {
		t.Skip("hostname.exe not found")
	}
	root := t.TempDir()
	fakeEs := filepath.Join(root, "es.exe")
	// hostname.exe 退出码 0 且输出主机名（不是有效路径）：searchEs 解析后得到 0 条结果但 available=true，
	// 用来复现「本机默认 Everything 实例未运行 / 索引不完整导致 es 空输出」的场景。
	data, err := os.ReadFile(stubSrc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fakeEs, data, 0o755); err != nil {
		t.Fatal(err)
	}
	ev := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"totalResults":1,"results":[{"type":"file","name":"kite-fallback.txt","path":"E:////go_projects////kite","size":"12","date_modified":"133900000000000000"}]}`)
	}))
	defer ev.Close()
	u, _ := url.Parse(ev.URL)
	port := 0
	_, _ = fmt.Sscanf(u.Port(), "%d", &port)

	be := bundledEverything
	be.mu.Lock()
	origStarted, origDisabled, origReady := be.started, be.disabled, be.ready
	origEndpoint, origPort, origReadyCh, origInstance, origDir := be.endpoint, be.port, be.readyCh, be.instance, be.dir
	be.started, be.disabled, be.ready = true, false, true
	be.endpoint, be.port, be.readyCh, be.instance, be.dir = u.Host, port, nil, "test", root
	be.mu.Unlock()
	t.Cleanup(func() {
		be.mu.Lock()
		be.started, be.disabled, be.ready = origStarted, origDisabled, origReady
		be.endpoint, be.port, be.readyCh, be.instance, be.dir = origEndpoint, origPort, origReadyCh, origInstance, origDir
		be.mu.Unlock()
	})

	if _, err := updateConfig(func(c *AppConfig) {
		c.EverythingHost = "127.0.0.1"
		c.EverythingPort = 1
		c.EsPath = fakeEs
		c.FileSearchRoots = nil
	}); err != nil {
		t.Fatal(err)
	}
	// es 桩（hostname.exe）无结果且本机默认 Everything 可能很慢：内置 Everything 可用时必须优先走它，
	// 不再等待 es.exe 进程（真实环境下默认实例未响应时 es 单次可达 2 秒以上）。
	start := time.Now()
	results, source, err := searchFilesWithSource(context.Background(), "kite", FileKindAny, 5)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("searchFilesWithSource err = %v", err)
	}
	if source != "bundled" {
		t.Fatalf("source = %q, want bundled (bundled HTTP must be preferred over es.exe)", source)
	}
	if elapsed > time.Second {
		t.Fatalf("bundled search took %v, es.exe should not have been awaited", elapsed)
	}
	want := filepath.Join(`E://go_projects//kite`, "kite-fallback.txt")
	if len(results) != 1 || results[0].Path != want || results[0].Name != "kite-fallback.txt" {
		t.Fatalf("fallback results = %+v, want path %q", results, want)
	}
}

func TestPluginOpenSelfAPI(t *testing.T) {
	h := setupSubsystemHarness(t)
	oldBase := apiBase
	apiBase = ""
	t.Cleanup(func() { apiBase = oldBase })

	if code, _ := h.do(t, "GET", "/api/plugin/open-self", h.demoToken, nil); code != 405 {
		t.Fatalf("GET open-self = %d, want 405", code)
	}
	if code, out := h.do(t, "POST", "/api/plugin/open-self", h.hostToken, map[string]any{}); code != 400 || !strings.Contains(fmt.Sprint(out["error"]), "仅供插件") {
		t.Fatalf("host open-self = %d %v", code, out)
	}
	// 已授权插件：接口放行并进入 openOrConsentPlugin（单测无界面环境 apiBase 为空 → 400 插件服务未启动 / 打开失败）
	code, out := h.do(t, "POST", "/api/plugin/open-self", h.demoToken, map[string]any{})
	if code != 400 || strings.TrimSpace(fmt.Sprint(out["error"])) == "" {
		t.Fatalf("plugin open-self = %d %v", code, out)
	}
}

// ---------- 设置页：文件搜索与后台任务管理接口 ----------

func TestFileSettingsAdminAPI(t *testing.T) {
	h := setupSubsystemHarness(t)

	// 宿主读取配置与内置 Everything 状态
	code, out := h.do(t, "GET", "/api/settings/files", h.hostToken, nil)
	if code != 200 || out["platform"] == "" || out["maxRoots"] != float64(32) {
		t.Fatalf("GET file settings = %d %v", code, out)
	}
	if _, ok := out["bundled"].(map[string]any); !ok {
		t.Fatalf("file settings missing bundled info: %v", out)
	}
	if roots, _ := out["roots"].([]any); len(roots) != 0 {
		t.Fatalf("initial roots = %v", out["roots"])
	}
	// 插件 token 不可访问
	if code, _ := h.do(t, "GET", "/api/settings/files", h.demoToken, nil); code != 403 {
		t.Fatalf("plugin GET file settings = %d, want 403", code)
	}
	if code, _ := h.do(t, "POST", "/api/settings/files", h.demoToken, map[string]any{"roots": []string{}}); code != 403 {
		t.Fatalf("plugin POST file settings = %d, want 403", code)
	}

	// 准备搜索根目录、测试文件与伪 es.exe
	root := t.TempDir()
	sub := filepath.Join(root, "docs")
	_ = os.MkdirAll(sub, 0o755)
	report := filepath.Join(root, "report-admin.txt")
	if err := os.WriteFile(report, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	fakeEs := filepath.Join(root, "es.exe")
	if err := os.WriteFile(fakeEs, []byte("stub"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 校验失败路径
	if code, out := h.do(t, "POST", "/api/settings/files", h.hostToken, map[string]any{"roots": []string{filepath.Join(root, "missing")}}); code != 400 || !strings.Contains(fmt.Sprint(out["error"]), "不存在") {
		t.Fatalf("missing root = %d %v", code, out)
	}
	if code, _ := h.do(t, "POST", "/api/settings/files", h.hostToken, map[string]any{"everythingPort": 70000}); code != 400 {
		t.Fatalf("bad port should 400, got %d", code)
	}
	if code, _ := h.do(t, "POST", "/api/settings/files", h.hostToken, map[string]any{"everythingHost": "http://127.0.0.1"}); code != 400 {
		t.Fatalf("bad host should 400, got %d", code)
	}
	if code, _ := h.do(t, "POST", "/api/settings/files", h.hostToken, map[string]any{"esPath": sub}); code != 400 {
		t.Fatalf("directory esPath should 400, got %d", code)
	}

	// 保存：目录去重归一化 + 外部 Everything + es.exe
	code, out = h.do(t, "POST", "/api/settings/files", h.hostToken, map[string]any{
		"roots": []string{root, root, " "}, "everythingHost": "127.0.0.1", "everythingPort": 12345, "esPath": fakeEs,
	})
	if code != 200 || out["ok"] != true {
		t.Fatalf("save file settings = %d %v", code, out)
	}
	if roots, _ := out["roots"].([]any); len(roots) != 1 || roots[0] != root {
		t.Fatalf("saved roots = %v", out["roots"])
	}
	cfg := loadConfig()
	if len(cfg.FileSearchRoots) != 1 || cfg.EverythingHost != "127.0.0.1" || cfg.EverythingPort != 12345 || cfg.EsPath != fakeEs {
		t.Fatalf("persisted config = roots=%v host=%q port=%d es=%q", cfg.FileSearchRoots, cfg.EverythingHost, cfg.EverythingPort, cfg.EsPath)
	}

	// 通道检测（无 query）：返回 everything / bundled / es / roots
	code, out = h.do(t, "POST", "/api/settings/files/test", h.hostToken, map[string]any{})
	if code != 200 || out["ok"] != true {
		t.Fatalf("channels test = %d %v", code, out)
	}
	chs, _ := out["channels"].(map[string]any)
	if chs == nil {
		t.Fatalf("missing channels: %v", out)
	}
	for _, k := range []string{"everything", "bundled", "es", "roots"} {
		if _, ok := chs[k]; !ok {
			t.Errorf("channels missing %s: %v", k, chs)
		}
	}
	if ev, _ := chs["everything"].(map[string]any); ev["available"] != false {
		t.Errorf("everything should be unavailable in test: %v", ev)
	}
	if es, _ := chs["es"].(map[string]any); es["available"] != true || es["path"] != fakeEs {
		t.Errorf("es channel = %v", es)
	}
	if code, _ := h.do(t, "POST", "/api/settings/files/test", h.demoToken, map[string]any{}); code != 403 {
		t.Fatalf("plugin channels test = %d, want 403", code)
	}
	if code, _ := h.do(t, "GET", "/api/settings/files/test", h.hostToken, nil); code != 405 {
		t.Fatalf("GET file test = %d, want 405", code)
	}

	// 测试搜索：强制外部 HTTP 不可达、es 不存在（mock 无真实 es），走最小索引并返回来源
	if _, err := updateConfig(func(c *AppConfig) {
		c.EverythingHost = "127.0.0.1"
		c.EverythingPort = 1
		c.EsPath = filepath.Join(root, "missing-es.exe")
	}); err != nil {
		t.Fatal(err)
	}
	code, out = h.do(t, "POST", "/api/settings/files/test", h.hostToken, map[string]any{"query": "report-admin"})
	if code != 200 || out["ok"] != true || out["source"] != "minimal" {
		t.Fatalf("test search = %d %v", code, out)
	}
	results, _ := out["results"].([]any)
	if len(results) != 1 {
		t.Fatalf("test search results = %v", out["results"])
	}
	if r0, _ := results[0].(map[string]any); r0["path"] != report || r0["name"] != "report-admin.txt" {
		t.Fatalf("test search result = %v", r0)
	}
	if code, _ := h.do(t, "POST", "/api/settings/files/test", h.hostToken, map[string]any{"query": "bad\nquery"}); code != 400 {
		t.Fatalf("bad query control char should 400, got %d", code)
	}

	// 清除配置（端口 0、空目录、空 es）
	code, out = h.do(t, "POST", "/api/settings/files", h.hostToken, map[string]any{
		"roots": []string{}, "everythingHost": "", "everythingPort": 0, "esPath": "",
	})
	if code != 200 || out["ok"] != true {
		t.Fatalf("clear file settings = %d %v", code, out)
	}
	cfg = loadConfig()
	if len(cfg.FileSearchRoots) != 0 || cfg.EverythingHost != "" || cfg.EverythingPort != 0 || cfg.EsPath != "" {
		t.Fatalf("cleared config = %+v", cfg)
	}
}

func TestScheduleAdminAPI(t *testing.T) {
	h := setupSubsystemHarness(t)
	oldHidden := scheduleRunHidden
	t.Cleanup(func() { scheduleRunHidden = oldHidden })

	// 插件注册两条任务（both 模式 + host 模式）
	if code, out := h.do(t, "POST", "/api/schedule/register", h.demoToken, map[string]any{"code": "adm1", "interval": 60000, "mode": "both"}); code != 200 {
		t.Fatalf("register adm1 = %d %v", code, out)
	}
	if code, out := h.do(t, "POST", "/api/schedule/register", h.demoToken, map[string]any{"code": "adm2", "cron": "*/5 * * * *", "mode": "host", "payload": map[string]any{"x": 1}}); code != 200 {
		t.Fatalf("register adm2 = %d %v", code, out)
	}

	// 列表：宿主可读，插件不可读
	if code, _ := h.do(t, "GET", "/api/schedules", h.demoToken, nil); code != 403 {
		t.Fatalf("plugin list schedules = %d, want 403", code)
	}
	code, out := h.do(t, "GET", "/api/schedules", h.hostToken, nil)
	if code != 200 || out["ok"] != true {
		t.Fatalf("list schedules = %d %v", code, out)
	}
	tasks, _ := out["tasks"].([]any)
	if len(tasks) != 2 {
		t.Fatalf("tasks len = %d %v", len(tasks), tasks)
	}
	byCode := map[string]map[string]any{}
	for _, it := range tasks {
		m, _ := it.(map[string]any)
		byCode[fmt.Sprint(m["code"])] = m
	}
	t1, t2 := byCode["adm1"], byCode["adm2"]
	if t1["pluginName"] != "Demo" || t1["enabled"] != true || t1["mode"] != "both" || t1["pluginAvailable"] != true || t1["nextRunAt"].(float64) <= 0 {
		t.Fatalf("adm1 task = %v", t1)
	}
	if t2["cron"] != "*/5 * * * *" || t2["mode"] != "host" || !strings.Contains(fmt.Sprint(t2["payloadPreview"]), `"x":1`) {
		t.Fatalf("adm2 task = %v", t2)
	}
	stats, _ := out["stats"].(map[string]any)
	if stats["total"] != float64(2) || stats["enabled"] != float64(2) || out["maxConcurrent"] != float64(1) || out["timeoutSec"] != float64(60) {
		t.Fatalf("schedules stats = %v timeout=%v", stats, out["timeoutSec"])
	}

	// 暂停 / 启用
	if code, _ := h.do(t, "POST", "/api/schedules/toggle", h.demoToken, map[string]any{"pluginId": "demo", "code": "adm1", "enabled": false}); code != 403 {
		t.Fatalf("plugin toggle = %d, want 403", code)
	}
	code, out = h.do(t, "POST", "/api/schedules/toggle", h.hostToken, map[string]any{"pluginId": "demo", "code": "adm1", "enabled": false})
	if code != 200 || out["enabled"] != false || out["nextRunAt"] != float64(0) {
		t.Fatalf("toggle disable = %d %v", code, out)
	}
	if s, _ := scheduleGet("demo", "adm1"); s == nil || s.Enabled {
		t.Fatalf("adm1 should be disabled in DB: %+v", s)
	}
	if code, out := h.do(t, "POST", "/api/schedules/toggle", h.hostToken, map[string]any{"pluginId": "demo", "code": "adm1", "enabled": true}); code != 200 || out["enabled"] != true || out["nextRunAt"].(float64) <= 0 {
		t.Fatalf("toggle enable = %d %v", code, out)
	}
	if code, _ := h.do(t, "POST", "/api/schedules/toggle", h.hostToken, map[string]any{"pluginId": "demo", "code": "missing", "enabled": true}); code != 404 {
		t.Fatalf("toggle missing = %d, want 404", code)
	}

	// 立即运行（同步，both 模式无活跃页 → 隐藏页桩）
	var gotRun *PluginSchedule
	scheduleRunHidden = func(ctx context.Context, pluginID string, s *PluginSchedule) (string, string) {
		gotRun = s
		return "success", ""
	}
	code, out = h.do(t, "POST", "/api/schedules/run", h.hostToken, map[string]any{"pluginId": "demo", "code": "adm1"})
	if code != 200 || out["ok"] != true || out["status"] != "success" || out["durationMs"].(float64) < 0 {
		t.Fatalf("run adm1 = %d %v", code, out)
	}
	if gotRun == nil || gotRun.Code != "adm1" {
		t.Fatalf("manual run did not dispatch plugin schedule: %+v", gotRun)
	}
	// 失败结果
	scheduleRunHidden = func(ctx context.Context, pluginID string, s *PluginSchedule) (string, string) {
		return "failure", "boom"
	}
	code, out = h.do(t, "POST", "/api/schedules/run", h.hostToken, map[string]any{"pluginId": "demo", "code": "adm1"})
	if code != 200 || out["ok"] != false || out["status"] != "failure" || out["error"] != "boom" {
		t.Fatalf("run adm1 failure = %d %v", code, out)
	}
	if code, _ := h.do(t, "POST", "/api/schedules/run", h.demoToken, map[string]any{"pluginId": "demo", "code": "adm1"}); code != 403 {
		t.Fatalf("plugin run = %d, want 403", code)
	}
	if code, _ := h.do(t, "POST", "/api/schedules/run", h.hostToken, map[string]any{"pluginId": "demo", "code": "missing"}); code != 404 {
		t.Fatalf("run missing = %d, want 404", code)
	}

	// 运行记录与列表 lastRun
	code, out = h.do(t, "GET", "/api/schedules/runs?pluginId=demo&code=adm1&limit=10", h.hostToken, nil)
	if code != 200 {
		t.Fatalf("runs list = %d %v", code, out)
	}
	runs, _ := out["runs"].([]any)
	if len(runs) != 2 {
		t.Fatalf("runs len = %d %v", len(runs), runs)
	}
	r0, _ := runs[0].(map[string]any)
	if r0["status"] != "failure" || r0["error"] != "boom" || r0["code"] != "adm1" {
		t.Fatalf("latest run = %v", r0)
	}
	if r1, _ := runs[1].(map[string]any); r1["status"] != "success" {
		t.Fatalf("older run = %v", r1)
	}
	if code, _ := h.do(t, "GET", "/api/schedules/runs?pluginId=demo&code=adm1", h.demoToken, nil); code != 403 {
		t.Fatalf("plugin runs = %d, want 403", code)
	}
	code, out = h.do(t, "GET", "/api/schedules", h.hostToken, nil)
	for _, it := range out["tasks"].([]any) {
		m, _ := it.(map[string]any)
		if m["code"] == "adm1" {
			lr, _ := m["lastRun"].(map[string]any)
			if lr["status"] != "failure" || lr["error"] != "boom" {
				t.Fatalf("list lastRun = %v", m["lastRun"])
			}
		}
	}
	stats, _ = out["stats"].(map[string]any)
	sc, _ := stats["statusCounts"].(map[string]any)
	if sc["success"] != float64(1) || sc["failure"] != float64(1) {
		t.Fatalf("status counts = %v", sc)
	}

	// 删除（连带历史记录）
	if code, _ := h.do(t, "POST", "/api/schedules/delete", h.demoToken, map[string]any{"pluginId": "demo", "code": "adm1"}); code != 403 {
		t.Fatalf("plugin delete = %d, want 403", code)
	}
	code, out = h.do(t, "POST", "/api/schedules/delete", h.hostToken, map[string]any{"pluginId": "demo", "code": "adm1"})
	if code != 200 || out["ok"] != true {
		t.Fatalf("delete adm1 = %d %v", code, out)
	}
	if s, _ := scheduleGet("demo", "adm1"); s != nil {
		t.Fatalf("adm1 still exists after delete: %+v", s)
	}
	if runs, _ := scheduleRunsFilter("demo", "adm1", 10); len(runs) != 0 {
		t.Fatalf("adm1 runs not deleted: %v", runs)
	}
	code, out = h.do(t, "GET", "/api/schedules", h.hostToken, nil)
	if len(out["tasks"].([]any)) != 1 {
		t.Fatalf("tasks after delete = %v", out["tasks"])
	}
}

// ---------- bridge script & eval result normalization ----------

func TestBridgeScriptContainsContract(t *testing.T) {
	setupSubsystemHarness(t)
	js := hostBridgeScript("demo")
	for _, want := range []string{
		"window.utools", "requestSchedule", "removeSchedule", "onScheduleTrigger",
		"registerCommand", "onCommand", "onCommandAction", "getItem", "setItem", "removeItem",
		"/api/storage/doc/put", "/api/storage/fs/read", "getTmpPath", "getCachePath",
		"getStatus", "startOAuth", "logout", "showNotification", "getClipboard",
		"__utools_dispatchSchedule", "__utools_dispatchCommand", "__utools_dispatchCommandAction", "__scheduleHandlerReady",
		`"pluginId":"demo"`, "tmpBase",
	} {
		if !strings.Contains(js, want) {
			t.Errorf("bridge script missing %q", want)
		}
	}
	// 未声明权限的插件拿到的是拒绝桩
	writePluginFile(t, "limited", "plugin.json", []byte(`{"id":"limited","name":"Limited","version":"1.0.0"}`))
	loadPlugins()
	jsLimited := hostBridgeScript("limited")
	if !strings.Contains(jsLimited, "未声明 storage 权限") || !strings.Contains(jsLimited, "未声明 schedule 权限") || !strings.Contains(jsLimited, "未声明 auth 权限") {
		t.Errorf("limited plugin should get permission stubs")
	}
}

func TestCommandResultNormalization(t *testing.T) {
	if r, err := commandResultFromEval("hello", nil); err != nil || r.Text != "hello" {
		t.Fatalf("string result = %+v %v", r, err)
	}
	if r, err := commandResultFromEval(map[string]any{"title": "T", "text": "body"}, nil); err != nil || r.Title != "T" || r.Text != "body" {
		t.Fatalf("map result = %+v %v", r, err)
	}
	if r, err := commandResultFromEval(map[string]any{"count": 2}, nil); err != nil || !strings.Contains(r.Text, `"count":2`) {
		t.Fatalf("generic map result = %+v %v", r, err)
	}
	if _, err := commandResultFromEval(nil, context.DeadlineExceeded); err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("timeout result = %v", err)
	}
}
