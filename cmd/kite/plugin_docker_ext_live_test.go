package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// TestLiveDockerExt 针对真实 Docker 主机验证 0.10 扩展能力：
// 连接安全（TOFU 指纹 / 指纹不匹配拒绝）、运行参数扩展、日志跟随与下载、
// 事件流、容器文件管理（列表 / 上传 / 下载 / 新建目录 / 删除 / 路径校验）、
// 镜像构建 / 历史 / 标签 / 导出 / 导入。
func TestLiveDockerExt(t *testing.T) {
	liveEnv(t)
	host := liveHost("KITE_DOCKER_SSH_HOST", "192.0.2.10")
	pass := liveHost("KITE_DOCKER_SSH_PASS", "mgh99999")
	conn := DockerConn{
		ID: "live-docker-ext", Name: "live-ext", Mode: "ssh", Host: host, Port: 22,
		User: "root", Password: pass, Socket: "/var/run/docker.sock",
	}
	if _, err := updateConfig(func(c *AppConfig) { c.DockerConns = []DockerConn{conn} }); err != nil {
		t.Fatal(err)
	}
	closeDockerClients()
	mux := http.NewServeMux()
	registerDockerRoutes(mux)

	t.Cleanup(func() {
		closeDockerClients()
	})

	// 1. 首次连接：主机指纹留空 → 自动信任并记录（TOFU）
	code, out := livePOST(t, mux, "/api/docker/containers", map[string]any{"connId": conn.ID})
	if code != 200 {
		t.Fatalf("containers: %d %v", code, out)
	}
	saved := loadConfig().DockerConns[0].HostFingerprint
	if !strings.HasPrefix(saved, "SHA256:") || len(saved) < 20 {
		t.Fatalf("TOFU fingerprint not recorded: %q", saved)
	}
	// 指纹不匹配必须拒绝连接
	if _, err := updateConfig(func(c *AppConfig) {
		c.DockerConns[0].HostFingerprint = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	}); err != nil {
		t.Fatal(err)
	}
	closeDockerClients()
	code, out = livePOST(t, mux, "/api/docker/containers", map[string]any{"connId": conn.ID})
	if code == 200 || !strings.Contains(fmt.Sprint(out["error"]), "指纹不匹配") {
		t.Fatalf("fingerprint mismatch should be rejected: %d %v", code, out)
	}
	// 恢复正确指纹
	if _, err := updateConfig(func(c *AppConfig) { c.DockerConns[0].HostFingerprint = saved }); err != nil {
		t.Fatal(err)
	}
	closeDockerClients()

	// 2. 运行容器：完整扩展参数（挂载 / 网络 / 重启策略 / 用户 / 工作目录 / 主机名 / 资源限制 / 标签 / init）
	suffix := randomHex(3)
	volName := "kite-ext-vol-" + suffix
	ctrName := "kite-ext-" + suffix
	imageName := "kite-ext-img-" + suffix + ":v1"
	tagRepo := "kite-ext-ns/repo-" + suffix
	var ctrID, imgID string
	t.Cleanup(func() {
		if ctrID != "" {
			livePOST(t, mux, "/api/docker/container/remove", map[string]any{"connId": conn.ID, "id": ctrID, "force": true})
		}
		if imgID != "" {
			livePOST(t, mux, "/api/docker/image/remove", map[string]any{"connId": conn.ID, "id": imgID, "force": true})
		}
		livePOST(t, mux, "/api/docker/volume/remove", map[string]any{"connId": conn.ID, "name": volName, "force": true})
		closeDockerClients()
	})
	code, out = livePOST(t, mux, "/api/docker/volume/create", map[string]any{"connId": conn.ID, "name": volName})
	if code != 200 {
		t.Fatalf("volume create: %d %v", code, out)
	}
	code, out = livePOST(t, mux, "/api/docker/container/run", map[string]any{
		"connId": conn.ID, "image": "redis:latest", "name": ctrName,
		"command":       "sh -c 'while true; do echo kite-tick; sleep 0.2; done'",
		"autoStart":     true,
		"binds":         []string{volName + ":/data"},
		"networkMode":   "bridge",
		"restartPolicy": "on-failure:3",
		"runUser":       "0",
		"workingDir":    "/data",
		"hostname":      "kite-ext-host",
		"labels":        []string{"kite.test=ext", "suite=docker"},
		"memoryMB":      128,
		"cpus":          0.5,
		"init":          true,
	})
	if code != 200 || out["ok"] != true || out["started"] != true {
		t.Fatalf("run with extended params: %d %v", code, out)
	}
	ctrID, _ = out["id"].(string)
	if ctrID == "" {
		t.Fatalf("run missing container id: %v", out)
	}
	// 等待运行并检查 Docker 实际收到的配置
	var insp map[string]any
	deadline := time.Now().Add(10 * time.Second)
	for {
		code, insp = livePOST(t, mux, "/api/docker/container", map[string]any{"connId": conn.ID, "id": ctrID})
		if code == 200 {
			if st, _ := insp["state"].(map[string]any); st != nil && st["running"] == true {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("container not running: %d %v", code, insp)
		}
		time.Sleep(200 * time.Millisecond)
	}
	cfg, _ := insp["config"].(map[string]any)
	hc, _ := insp["hostConfig"].(map[string]any)
	if cfg["hostname"] != "kite-ext-host" || cfg["workingDir"] != "/data" || fmt.Sprint(cfg["user"]) != "0" {
		t.Errorf("container config mismatch: hostname=%v workingDir=%v user=%v", cfg["hostname"], cfg["workingDir"], cfg["user"])
	}
	if hc["init"] != true {
		t.Errorf("hostConfig.init = %v, want true", hc["init"])
	}
	if labels, _ := cfg["labels"].(map[string]any); labels["kite.test"] != "ext" || labels["suite"] != "docker" {
		t.Errorf("labels mismatch: %v", cfg["labels"])
	}
	if fmt.Sprint(hc["networkMode"]) != "bridge" {
		t.Errorf("networkMode = %v", hc["networkMode"])
	}
	if binds, _ := hc["binds"].([]any); len(binds) != 1 || !strings.HasPrefix(fmt.Sprint(binds[0]), volName+":/data") {
		t.Errorf("binds mismatch: %v", hc["binds"])
	}
	if rp, _ := hc["restartPolicy"].(map[string]any); rp["name"] != "on-failure" || fmt.Sprint(rp["maximumRetryCount"]) != "3" {
		t.Errorf("restartPolicy mismatch: %v", hc["restartPolicy"])
	}
	if m, _ := hc["memory"].(float64); int64(m) != 134217728 {
		t.Errorf("memory = %v, want 134217728", hc["memory"])
	}
	if c, _ := hc["nanoCpus"].(float64); int64(c) != 500000000 {
		t.Errorf("nanoCpus = %v, want 500000000", hc["nanoCpus"])
	}

	// 无效参数校验
	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{"bad restart", map[string]any{"connId": conn.ID, "image": "redis:latest", "restartPolicy": "bogus"}},
		{"bad bind", map[string]any{"connId": conn.ID, "image": "redis:latest", "binds": []string{"/onlyhost"}}},
		{"bad workdir", map[string]any{"connId": conn.ID, "image": "redis:latest", "workingDir": "relative"}},
		{"bad label", map[string]any{"connId": conn.ID, "image": "redis:latest", "labels": []string{"noequals"}}},
		{"bad hostname", map[string]any{"connId": conn.ID, "image": "redis:latest", "hostname": "bad host!"}},
		{"bad user", map[string]any{"connId": conn.ID, "image": "redis:latest", "runUser": "a b"}},
		{"bad memory", map[string]any{"connId": conn.ID, "image": "redis:latest", "memoryMB": -1}},
		{"bad cpus", map[string]any{"connId": conn.ID, "image": "redis:latest", "cpus": 99999}},
	} {
		code, out := livePOST(t, mux, "/api/docker/container/run", tc.body)
		if code != 400 {
			t.Errorf("%s: got code %d %v, want 400", tc.name, code, out)
		}
	}

	time.Sleep(700 * time.Millisecond)

	// 3. 日志快照（含 since / timestamps）+ 流式跟随 + 下载
	code, out = livePOST(t, mux, "/api/docker/container/logs", map[string]any{"connId": conn.ID, "id": ctrID, "tail": 50})
	if code != 200 || !strings.Contains(fmt.Sprint(out["logs"]), "kite-tick") {
		t.Fatalf("logs snapshot missing tick: %d %v", code, out)
	}
	since := fmt.Sprint(time.Now().Add(-time.Hour).Unix())
	code, out = livePOST(t, mux, "/api/docker/container/logs", map[string]any{"connId": conn.ID, "id": ctrID, "tail": 5, "timestamps": true, "since": since})
	if code != 200 || !strings.Contains(fmt.Sprint(out["logs"]), "kite-tick") || !strings.Contains(fmt.Sprint(out["logs"]), "T") {
		t.Fatalf("logs timestamps/since: %d %v", code, out)
	}
	// follow=0 的流式快照
	rec := liveGET(t, mux, fmt.Sprintf("/api/docker/container/logs/stream?connId=%s&id=%s&tail=20&follow=0", conn.ID, ctrID))
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "ndjson") {
		t.Fatalf("logs stream snapshot: %d %s", rec.Code, rec.Body.String())
	}
	evs := liveParseNDJSON(t, rec.Body.Bytes())
	started, ended, lines := false, false, 0
	for _, ev := range evs {
		switch ev["t"] {
		case "start":
			started = true
		case "end":
			ended = true
		case "line":
			lines++
			if !strings.Contains(fmt.Sprint(ev["text"]), "kite-tick") {
				t.Errorf("unexpected log line: %v", ev["text"])
			}
		}
	}
	if !started || !ended || lines == 0 {
		t.Fatalf("logs stream snapshot incomplete: started=%v ended=%v lines=%d evs=%v", started, ended, lines, evs)
	}
	// 实时跟随：用 httptest.Server 真实流式读取，收到 2 行后主动取消
	ts := httptest.NewServer(mux)
	defer ts.Close()
	followCtx, followCancel := context.WithCancel(context.Background())
	followReq, _ := http.NewRequestWithContext(followCtx, http.MethodGet, ts.URL+fmt.Sprintf("/api/docker/container/logs/stream?connId=%s&id=%s&tail=1&follow=1", conn.ID, ctrID), nil)
	followResp, err := http.DefaultClient.Do(followReq)
	if err != nil {
		t.Fatalf("logs follow request: %v", err)
	}
	if followResp.StatusCode != 200 {
		b, _ := io.ReadAll(followResp.Body)
		t.Fatalf("logs follow status %d: %s", followResp.StatusCode, b)
	}
	followGot := make(chan string, 16)
	go func() {
		defer followResp.Body.Close()
		sc := bufio.NewScanner(followResp.Body)
		for sc.Scan() {
			followGot <- sc.Text()
		}
		close(followGot)
	}()
	gotStart, gotLine := false, 0
	timeout := time.After(8 * time.Second)
waitLoop:
	for {
		select {
		case raw, ok := <-followGot:
			if !ok {
				break waitLoop
			}
			var ev map[string]any
			if json.Unmarshal([]byte(raw), &ev) != nil {
				continue
			}
			if ev["t"] == "start" {
				gotStart = true
			}
			if ev["t"] == "line" {
				gotLine++
				if gotLine >= 2 {
					break waitLoop
				}
			}
		case <-timeout:
			break waitLoop
		}
	}
	followCancel()
	if !gotStart || gotLine < 2 {
		t.Fatalf("logs follow: start=%v lines=%d", gotStart, gotLine)
	}
	// 日志下载（关键字过滤）
	rec = liveGET(t, mux, fmt.Sprintf("/api/docker/container/logs/download?connId=%s&id=%s&tail=100&filter=kite-tick", conn.ID, ctrID))
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("logs download: %d %v", rec.Code, rec.Header())
	}
	dl := strings.TrimSpace(rec.Body.String())
	if dl == "" {
		t.Fatal("logs download empty")
	}
	for _, line := range strings.Split(dl, "\n") {
		if !strings.Contains(line, "kite-tick") {
			t.Errorf("filter leaked line: %q", line)
		}
	}

	// 4. 事件流：订阅后创建 + 删除数据卷，应收到 volume 事件
	evCtx, evCancel := context.WithCancel(context.Background())
	defer evCancel()
	evReq, _ := http.NewRequestWithContext(evCtx, http.MethodGet, ts.URL+fmt.Sprintf("/api/docker/events/stream?connId=%s", conn.ID), nil)
	evResp, err := http.DefaultClient.Do(evReq)
	if err != nil {
		t.Fatalf("events request: %v", err)
	}
	if evResp.StatusCode != 200 {
		b, _ := io.ReadAll(evResp.Body)
		t.Fatalf("events status %d: %s", evResp.StatusCode, b)
	}
	evCh := make(chan map[string]any, 64)
	go func() {
		defer evResp.Body.Close()
		sc := bufio.NewScanner(evResp.Body)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			var ev map[string]any
			if json.Unmarshal(sc.Bytes(), &ev) == nil {
				evCh <- ev
			}
		}
		close(evCh)
	}()
	// 等 start 事件后触发资源变更
	select {
	case ev := <-evCh:
		if ev["t"] != "start" {
			t.Fatalf("events first event = %v, want start", ev)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("events stream start timeout")
	}
	evVol := "kite-ev-vol-" + suffix
	code, out = livePOST(t, mux, "/api/docker/volume/create", map[string]any{"connId": conn.ID, "name": evVol})
	if code != 200 {
		t.Fatalf("events trigger volume create: %d %v", code, out)
	}
	t.Cleanup(func() {
		livePOST(t, mux, "/api/docker/volume/remove", map[string]any{"connId": conn.ID, "name": evVol, "force": true})
	})
	gotVolumeEvent := false
	evDeadline := time.After(10 * time.Second)
	for !gotVolumeEvent {
		select {
		case ev, ok := <-evCh:
			if !ok {
				t.Fatal("events stream closed prematurely")
			}
			if ev["t"] == "error" {
				t.Fatalf("events stream error: %v", ev["message"])
			}
			if ev["t"] == "event" && ev["type"] == "volume" && strings.Contains(fmt.Sprint(ev["action"]), "create") && strings.Contains(fmt.Sprint(ev["name"]), evVol) {
				gotVolumeEvent = true
			}
		case <-evDeadline:
			t.Fatal("timeout waiting for volume create event")
		}
	}
	evCancel()
	livePOST(t, mux, "/api/docker/volume/remove", map[string]any{"connId": conn.ID, "name": evVol, "force": true})

	// 5. 容器文件管理
	dir := "/tmp/kite-ext-dir-" + suffix
	code, out = livePOST(t, mux, "/api/docker/container/file/mkdir", map[string]any{"connId": conn.ID, "id": ctrID, "path": dir})
	if code != 200 || out["ok"] != true {
		t.Fatalf("file mkdir: %d %v", code, out)
	}
	fileContent := "hello 容器\nline2\n"
	b64 := base64.StdEncoding.EncodeToString([]byte(fileContent))
	code, out = livePOST(t, mux, "/api/docker/container/file/upload", map[string]any{
		"connId": conn.ID, "id": ctrID, "dir": dir,
		"files": []map[string]any{{"name": "hello.txt", "dataBase64": b64}},
	})
	if code != 200 || out["ok"] != true {
		t.Fatalf("file upload: %d %v", code, out)
	}
	// 列出目录：名称必须已去除目录前缀
	rec = liveGET(t, mux, fmt.Sprintf("/api/docker/container/files?connId=%s&id=%s&path=%s", conn.ID, ctrID, dir))
	if rec.Code != 200 {
		t.Fatalf("files list: %d %s", rec.Code, rec.Body.String())
	}
	var fl struct {
		Path    string            `json:"path"`
		Parent  string            `json:"parent"`
		Entries []dockerFileEntry `json:"entries"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &fl); err != nil {
		t.Fatal(err)
	}
	if fl.Path != dir || fl.Parent != "/tmp" {
		t.Errorf("files list path=%q parent=%q", fl.Path, fl.Parent)
	}
	if len(fl.Entries) != 1 || fl.Entries[0].Name != "hello.txt" || fl.Entries[0].Type != "file" || fl.Entries[0].Size != int64(len(fileContent)) {
		t.Fatalf("files list entries unexpected: %+v", fl.Entries)
	}
	// 列出 /etc：不得出现带 etc/ 前缀或含 / 的名称
	rec = liveGET(t, mux, fmt.Sprintf("/api/docker/container/files?connId=%s&id=%s&path=/etc", conn.ID, ctrID))
	if rec.Code != 200 {
		t.Fatalf("files list /etc: %d %s", rec.Code, rec.Body.String())
	}
	var etcList struct {
		Entries []dockerFileEntry `json:"entries"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &etcList)
	if len(etcList.Entries) == 0 {
		t.Fatalf("/etc listing empty")
	}
	for _, e := range etcList.Entries {
		if strings.Contains(e.Name, "/") || strings.HasPrefix(e.Name, "etc") {
			t.Errorf("bad normalized entry name: %q", e.Name)
		}
	}
	// 下载文件
	rec = liveGET(t, mux, fmt.Sprintf("/api/docker/container/file/download?connId=%s&id=%s&path=%s/hello.txt", conn.ID, ctrID, dir))
	if rec.Code != 200 || rec.Body.String() != fileContent {
		t.Fatalf("file download: %d body=%q", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "hello.txt") {
		t.Errorf("download missing Content-Disposition: %v", rec.Header())
	}
	// 目录不能下载
	rec = liveGET(t, mux, fmt.Sprintf("/api/docker/container/file/download?connId=%s&id=%s&path=%s", conn.ID, ctrID, dir))
	if rec.Code != 400 {
		t.Errorf("downloading a directory should fail, got %d", rec.Code)
	}
	// 上传路径穿越 / 非法文件名
	for _, badName := range []string{"../evil.txt", "a/b.txt", "..", ""} {
		code, _ = livePOST(t, mux, "/api/docker/container/file/upload", map[string]any{
			"connId": conn.ID, "id": ctrID, "dir": dir,
			"files": []map[string]any{{"name": badName, "dataBase64": b64}},
		})
		if code != 400 {
			t.Errorf("uploaded bad filename %q should be rejected, got %d", badName, code)
		}
	}
	// 删除根目录必须拒绝
	code, _ = livePOST(t, mux, "/api/docker/container/file/delete", map[string]any{"connId": conn.ID, "id": ctrID, "path": "/"})
	if code != 400 {
		t.Errorf("delete / should be rejected, got %d", code)
	}
	code, _ = livePOST(t, mux, "/api/docker/container/file/mkdir", map[string]any{"connId": conn.ID, "id": ctrID, "path": "relative/dir"})
	if code != 400 {
		t.Errorf("mkdir relative path should be rejected, got %d", code)
	}
	// 删除文件与目录
	code, out = livePOST(t, mux, "/api/docker/container/file/delete", map[string]any{"connId": conn.ID, "id": ctrID, "path": dir})
	if code != 200 || out["ok"] != true {
		t.Fatalf("file delete: %d %v", code, out)
	}
	rec = liveGET(t, mux, fmt.Sprintf("/api/docker/container/files?connId=%s&id=%s&path=/tmp", conn.ID, ctrID))
	_ = json.Unmarshal(rec.Body.Bytes(), &fl)
	for _, e := range fl.Entries {
		if e.Name == "kite-ext-dir-"+suffix {
			t.Fatalf("deleted dir still listed: %+v", fl.Entries)
		}
	}

	// 6. 镜像工作流：构建 → 列表 → 历史 → 标签 → 导出 → 删除 → 导入
	df := "FROM scratch\nCOPY hello.txt /hello.txt\n"
	code, body := livePOSTRaw(t, mux, "/api/docker/image/build/stream", map[string]any{
		"connId": conn.ID, "tag": imageName, "dockerfile": df,
		"files": []map[string]any{{"name": "hello.txt", "dataBase64": b64}},
	})
	if code != 200 {
		t.Fatalf("build stream status %d: %s", code, body)
	}
	buildOK, builtID := false, ""
	for _, ev := range liveParseNDJSON(t, []byte(body)) {
		switch ev["t"] {
		case "error":
			t.Fatalf("build error: %v", ev["message"])
		case "done":
			buildOK = true
		}
		if id, _ := ev["imageId"].(string); id != "" {
			builtID = id
		}
	}
	if !buildOK || builtID == "" {
		t.Fatalf("build stream incomplete: %s", body)
	}
	findImageByTag := func(tag string) (string, bool) {
		c, o := livePOST(t, mux, "/api/docker/images", map[string]any{"connId": conn.ID})
		if c != 200 {
			t.Fatalf("images: %d %v", c, o)
		}
		list, _ := o["images"].([]any)
		for _, x := range list {
			im, _ := x.(map[string]any)
			for _, tg := range toStringSlice(im["tags"]) {
				if tg == tag {
					return fmt.Sprint(im["id"]), true
				}
			}
		}
		return "", false
	}
	if id, ok := findImageByTag(imageName); !ok || id != builtID {
		t.Fatalf("built image %s not found / id mismatch: got %q want %q (ok=%v)", imageName, id, builtID, ok)
	}
	imgID = builtID
	code, out = livePOST(t, mux, "/api/docker/image/history", map[string]any{"connId": conn.ID, "id": imageName})
	if code != 200 {
		t.Fatalf("history: %d %v", code, out)
	}
	hist, _ := out["history"].([]any)
	if len(hist) == 0 {
		t.Fatalf("history empty: %v", out)
	}
	foundCopy := false
	for _, x := range hist {
		h, _ := x.(map[string]any)
		if strings.Contains(fmt.Sprint(h["createdBy"]), "hello.txt") {
			foundCopy = true
		}
	}
	if !foundCopy {
		t.Errorf("history missing COPY layer: %v", hist)
	}
	// 打标签
	targetRef := tagRepo + ":v2"
	code, out = livePOST(t, mux, "/api/docker/image/tag", map[string]any{"connId": conn.ID, "id": imageName, "repo": tagRepo, "tag": "v2"})
	if code != 200 || out["ok"] != true {
		t.Fatalf("tag: %d %v", code, out)
	}
	if id, ok := findImageByTag(targetRef); !ok || id != builtID {
		t.Fatalf("tagged image %s missing (id=%q ok=%v)", targetRef, id, ok)
	}
	// 导出 tar（用带命名空间斜杠的标签引用，验证路径转义）
	rec = liveGET(t, mux, fmt.Sprintf("/api/docker/image/export?connId=%s&id=%s", conn.ID, url.QueryEscape(targetRef)))
	if rec.Code != 200 || rec.Body.Len() < 512 {
		t.Fatalf("export: %d len=%d", rec.Code, rec.Body.Len())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "tar") {
		t.Errorf("export content-type = %q", ct)
	}
	tarData := append([]byte(nil), rec.Body.Bytes()...)
	// 删除镜像（会一并移除该 ID 的所有标签）
	code, out = livePOST(t, mux, "/api/docker/image/remove", map[string]any{"connId": conn.ID, "id": builtID, "force": true})
	if code != 200 {
		t.Fatalf("image remove: %d %v", code, out)
	}
	if _, ok := findImageByTag(imageName); ok {
		t.Fatalf("image %s still listed after removal", imageName)
	}
	// 导入刚才导出的 tar
	impReq := httptest.NewRequest(http.MethodPost, "/api/docker/image/import?connId="+conn.ID, bytes.NewReader(tarData))
	impReq.Header.Set("Content-Type", "application/x-tar")
	impW := httptest.NewRecorder()
	mux.ServeHTTP(impW, impReq)
	if impW.Code != 200 {
		t.Fatalf("import: %d %s", impW.Code, impW.Body.String())
	}
	var impOut map[string]any
	_ = json.Unmarshal(impW.Body.Bytes(), &impOut)
	loaded, _ := impOut["loaded"].([]any)
	if len(loaded) == 0 {
		t.Fatalf("import returned no loaded images: %s", impW.Body.String())
	}
	if id, ok := findImageByTag(targetRef); ok {
		imgID = id
	} else if id, ok := findImageByTag(imageName); ok {
		imgID = id
	} else {
		t.Fatalf("imported image (%s / %s) not listed; loaded=%v", targetRef, imageName, loaded)
	}

	// 7. 清理接口参数校验（避免真实清理共享宿主上的资源）
	code, _ = livePOST(t, mux, "/api/docker/prune", map[string]any{"connId": conn.ID, "targets": []string{"nope"}})
	if code != 400 {
		t.Errorf("prune with no valid targets should be 400, got %d", code)
	}
}

func liveGET(t *testing.T, mux *http.ServeMux, path string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func livePOSTRaw(t *testing.T, mux *http.ServeMux, path string, body any) (int, string) {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func liveParseNDJSON(t *testing.T, data []byte) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("invalid ndjson line %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}
