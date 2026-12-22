package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// TestDockerExtMockServerTCP 用 mock Docker Engine API 验证扩展接口的流式协议细节：
// pull / push（X-Registry-Auth）/ build（tar 上下文 + buildargs + aux 镜像 ID 回传）/
// tag / history / export / import / prune（filters 与汇总）。无需真实 Docker，CI 可跑。
func TestDockerExtMockServerTCP(t *testing.T) {
	setupP0Config(t)
	var mu sync.Mutex
	var pulledQuery, pushAuth, pushPath, pushQuery, tagRepo, tagVal string
	var buildCT, buildTarName, buildDockerfile, buildQuery string
	var imageFilters, volumeFilters string
	var importBody string
	pruneCalled := map[string]bool{}

	muxSrv := http.NewServeMux()
	writeJSONResp := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	muxSrv.HandleFunc("/version", func(w http.ResponseWriter, r *http.Request) {
		writeJSONResp(w, 200, map[string]any{"Version": "26.1.4", "ApiVersion": "1.45"})
	})
	muxSrv.HandleFunc("/images/create", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		pulledQuery = r.URL.RawQuery
		mu.Unlock()
		if r.URL.Query().Get("fromImage") == "bad/img" {
			_, _ = io.WriteString(w, `{"errorDetail":{"message":"pull access denied for bad/img"}}`+"\n")
			return
		}
		_, _ = io.WriteString(w, `{"status":"Pulling from library/nginx","id":"latest"}`+"\n")
		_, _ = io.WriteString(w, `{"status":"Downloading","progress":"[==>   ] 1kB/2kB","id":"layer1"}`+"\n")
		_, _ = io.WriteString(w, `{"status":"Status: Downloaded newer image for nginx:latest"}`+"\n")
	})
	muxSrv.HandleFunc("/images/", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case strings.HasSuffix(path, "/push") && r.Method == http.MethodPost:
			mu.Lock()
			pushAuth = r.Header.Get("X-Registry-Auth")
			pushPath = path
			pushQuery = r.URL.RawQuery
			mu.Unlock()
			if pushAuth == "" {
				t.Errorf("push missing X-Registry-Auth header")
			}
			_, _ = io.WriteString(w, `{"status":"Preparing"}`+"\n")
			_, _ = io.WriteString(w, `{"status":"Pushed","id":"abc123"}`+"\n")
			_, _ = io.WriteString(w, `{"status":"digest: sha256:0123456789abcdef size: 1234"}`+"\n")
		case strings.HasSuffix(path, "/tag") && r.Method == http.MethodPost:
			mu.Lock()
			tagRepo = r.URL.Query().Get("repo")
			tagVal = r.URL.Query().Get("tag")
			mu.Unlock()
			w.WriteHeader(201)
		case strings.HasSuffix(path, "/history") && r.Method == http.MethodGet:
			writeJSONResp(w, 200, []map[string]any{
				{"Id": "sha256:ccc111", "Created": 1700000100, "CreatedBy": "/bin/sh -c #(nop) CMD [\"nginx\"]", "Size": 0, "Tags": []string{"nginx:latest"}},
				{"Id": "sha256:bbb222", "Created": 1700000000, "CreatedBy": "/bin/sh -c apk add nginx", "Size": 12345},
			})
		case strings.HasSuffix(path, "/get") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/x-tar")
			_, _ = io.WriteString(w, "MOCK-IMAGE-TAR-BYTES")
		default:
			w.WriteHeader(404)
		}
	})
	muxSrv.HandleFunc("/build", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(405)
			return
		}
		mu.Lock()
		buildCT = r.Header.Get("Content-Type")
		buildQuery = r.URL.RawQuery
		mu.Unlock()
		tr := tar.NewReader(r.Body)
		for {
			hdr, err := tr.Next()
			if err != nil {
				break
			}
			if hdr.Name == "Dockerfile" {
				b, _ := io.ReadAll(tr)
				mu.Lock()
				buildTarName = hdr.Name
				buildDockerfile = string(b)
				mu.Unlock()
			}
		}
		_, _ = io.WriteString(w, `{"stream":"Step 1/2 : FROM scratch\n"}`+"\n")
		_, _ = io.WriteString(w, `{"stream":"Successfully built abc123\n"}`+"\n")
		_, _ = io.WriteString(w, `{"aux":{"ID":"sha256:newimage1234567890abcdef"}}`+"\n")
	})
	muxSrv.HandleFunc("/images/load", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(405)
			return
		}
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		importBody = string(b)
		mu.Unlock()
		_, _ = io.WriteString(w, `{"stream":"Loaded image: registry.example.com/team/app:v1\n"}`+"\n")
	})
	muxSrv.HandleFunc("/containers/prune", func(w http.ResponseWriter, r *http.Request) {
		pruneCalled["containers"] = r.Method == http.MethodPost
		writeJSONResp(w, 200, map[string]any{"ContainersDeleted": []string{"a", "b"}, "SpaceReclaimed": 100})
	})
	muxSrv.HandleFunc("/images/prune", func(w http.ResponseWriter, r *http.Request) {
		pruneCalled["images"] = r.Method == http.MethodPost
		mu.Lock()
		imageFilters = r.URL.Query().Get("filters")
		mu.Unlock()
		writeJSONResp(w, 200, map[string]any{"ImagesDeleted": []map[string]any{{"Deleted": "sha256:x"}}, "SpaceReclaimed": 200})
	})
	muxSrv.HandleFunc("/volumes/prune", func(w http.ResponseWriter, r *http.Request) {
		pruneCalled["volumes"] = r.Method == http.MethodPost
		mu.Lock()
		volumeFilters = r.URL.Query().Get("filters")
		mu.Unlock()
		writeJSONResp(w, 200, map[string]any{"VolumesDeleted": []string{"v1"}, "SpaceReclaimed": 300})
	})
	muxSrv.HandleFunc("/networks/prune", func(w http.ResponseWriter, r *http.Request) {
		pruneCalled["networks"] = r.Method == http.MethodPost
		writeJSONResp(w, 200, map[string]any{"NetworksDeleted": []string{"n1"}})
	})
	muxSrv.HandleFunc("/build/prune", func(w http.ResponseWriter, r *http.Request) {
		pruneCalled["builder"] = r.Method == http.MethodPost
		writeJSONResp(w, 200, map[string]any{"CachesDeleted": []string{"c1", "c2"}, "SpaceReclaimed": 400})
	})
	// 镜像 import / build 路径不会走这里；容器 / 网络 prune 与 /build 已单独注册
	srv := httptest.NewServer(muxSrv)
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port := 0
	_, _ = fmt.Sscanf(u.Port(), "%d", &port)
	conn := DockerConn{ID: "mock-ext", Name: "mock-ext", Mode: "tcp", Host: u.Hostname(), Port: port}
	if _, err := updateConfig(func(c *AppConfig) { c.DockerConns = []DockerConn{conn} }); err != nil {
		t.Fatal(err)
	}
	defer closeDockerClients()
	mux := http.NewServeMux()
	registerDockerRoutes(mux)
	base := map[string]any{"connId": "mock-ext"}
	with := func(extra map[string]any) map[string]any {
		m := map[string]any{"connId": "mock-ext"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	_ = base

	// 1. 拉取进度流（成功）
	code, body := livePOSTRaw(t, mux, "/api/docker/image/pull/stream", with(map[string]any{"image": "nginx:latest"}))
	if code != 200 {
		t.Fatalf("pull stream: %d %s", code, body)
	}
	evs := liveParseNDJSON(t, []byte(body))
	var pullDone bool
	var progressCount int
	for _, ev := range evs {
		switch ev["t"] {
		case "error":
			t.Fatalf("pull error: %v", ev["message"])
		case "progress":
			progressCount++
		case "done":
			pullDone = true
			if ev["image"] != "nginx:latest" {
				t.Errorf("pull done image = %v", ev["image"])
			}
		}
	}
	if !pullDone || progressCount < 1 {
		t.Fatalf("pull stream incomplete: %s", body)
	}
	if !strings.Contains(pulledQuery, "fromImage=nginx") || !strings.Contains(pulledQuery, "tag=latest") {
		t.Errorf("pull query = %q", pulledQuery)
	}
	// 拉取进度流（错误行转 error 事件）
	code, body = livePOSTRaw(t, mux, "/api/docker/image/pull/stream", with(map[string]any{"image": "bad/img:1"}))
	if code != 200 {
		t.Fatalf("pull error stream status = %d", code)
	}
	evs = liveParseNDJSON(t, []byte(body))
	if len(evs) == 0 || evs[0]["t"] != "error" || !strings.Contains(fmt.Sprint(evs[0]["message"]), "pull access denied") {
		t.Fatalf("pull error event unexpected: %s", body)
	}
	for _, ev := range evs {
		if ev["t"] == "done" {
			t.Fatalf("pull error stream should not send done")
		}
	}

	// 2. 推送进度流 + X-Registry-Auth
	code, body = livePOSTRaw(t, mux, "/api/docker/image/push/stream", with(map[string]any{
		"image": "registry.example.com/team/app:v1", "username": "alice", "password": "s3cret", "serverAddress": "registry.example.com",
	}))
	if code != 200 {
		t.Fatalf("push stream: %d %s", code, body)
	}
	pushDone := false
	for _, ev := range liveParseNDJSON(t, []byte(body)) {
		if ev["t"] == "error" {
			t.Fatalf("push error: %v", ev["message"])
		}
		if ev["t"] == "done" {
			pushDone = true
		}
	}
	if !pushDone {
		t.Fatalf("push stream incomplete: %s", body)
	}
	if pushPath != "/images/registry.example.com/team/app/push" || !strings.Contains(pushQuery, "tag=v1") {
		t.Errorf("push path/query = %q?%q", pushPath, pushQuery)
	}
	rawAuth, err := base64.URLEncoding.DecodeString(pushAuth)
	if err != nil {
		t.Fatalf("push auth header not base64url: %v", err)
	}
	var authObj map[string]string
	if json.Unmarshal(rawAuth, &authObj) != nil || authObj["username"] != "alice" || authObj["password"] != "s3cret" || authObj["serveraddress"] != "registry.example.com" {
		t.Errorf("push auth payload = %v (%s)", authObj, rawAuth)
	}
	// 摘要引用推送应被拒绝
	code, _ = livePOST(t, mux, "/api/docker/image/push/stream", with(map[string]any{"image": "nginx@sha256:abc"}))
	if code != 400 {
		t.Errorf("push digest should be 400, got %d", code)
	}

	// 3. 构建流：校验 tar 上下文、buildargs、aux ID 回传
	code, body = livePOSTRaw(t, mux, "/api/docker/image/build/stream", with(map[string]any{
		"tag": "mockbuild:v1", "dockerfile": "FROM scratch\nCOPY a /a\n",
		"buildArgs": []string{"FOO=bar", "EMPTY="}, "noCache": true, "pull": true,
		"files": []map[string]any{{"name": "a", "dataBase64": base64.StdEncoding.EncodeToString([]byte("aaa"))}},
	}))
	if code != 200 {
		t.Fatalf("build stream: %d %s", code, body)
	}
	buildDone, buildAux := false, ""
	logText := ""
	for _, ev := range liveParseNDJSON(t, []byte(body)) {
		switch ev["t"] {
		case "error":
			t.Fatalf("build error: %v", ev["message"])
		case "log":
			logText += fmt.Sprint(ev["text"])
		case "done":
			buildDone = true
			buildAux, _ = ev["imageId"].(string)
		}
	}
	if !buildDone || !strings.Contains(logText, "Step 1/2") {
		t.Fatalf("build stream incomplete: %s", body)
	}
	if buildAux != "sha256:newimage1234567890abcdef" {
		t.Errorf("build done imageId = %q, want aux ID", buildAux)
	}
	if buildCT != "application/x-tar" || buildTarName != "Dockerfile" || buildDockerfile != "FROM scratch\nCOPY a /a\n" {
		t.Errorf("build context mismatch: ct=%q tarName=%q dockerfile=%q", buildCT, buildTarName, buildDockerfile)
	}
	q, _ := url.ParseQuery(buildQuery)
	if q.Get("t") != "mockbuild:v1" || q.Get("nocache") != "1" || q.Get("pull") != "1" || q.Get("dockerfile") != "Dockerfile" {
		t.Errorf("build query = %q", buildQuery)
	}
	var gotArgs map[string]string
	if err := json.Unmarshal([]byte(q.Get("buildargs")), &gotArgs); err != nil || gotArgs["FOO"] != "bar" || gotArgs["EMPTY"] != "" {
		t.Errorf("buildargs = %q (%v)", q.Get("buildargs"), err)
	}
	// 缺少标签 / Dockerfile 校验
	if code, _ := livePOST(t, mux, "/api/docker/image/build/stream", with(map[string]any{"dockerfile": "FROM scratch"})); code != 400 {
		t.Errorf("build without tag should be 400, got %d", code)
	}
	if code, _ := livePOST(t, mux, "/api/docker/image/build/stream", with(map[string]any{"tag": "x:1", "dockerfile": "  "})); code != 400 {
		t.Errorf("build without dockerfile should be 400, got %d", code)
	}

	// 4. 标签
	code, out := livePOST(t, mux, "/api/docker/image/tag", with(map[string]any{"id": "nginx:latest", "repo": "reg:5000/team/app", "tag": "v2"}))
	if code != 200 || out["ok"] != true || tagRepo != "reg:5000/team/app" || tagVal != "v2" {
		t.Fatalf("tag: %d %v repo=%q tag=%q", code, out, tagRepo, tagVal)
	}
	if code, _ := livePOST(t, mux, "/api/docker/image/tag", with(map[string]any{"id": "nginx:latest"})); code != 400 {
		t.Errorf("tag without repo should be 400, got %d", code)
	}

	// 5. 历史
	code, out = livePOST(t, mux, "/api/docker/image/history", with(map[string]any{"id": "nginx:latest"}))
	if code != 200 {
		t.Fatalf("history: %d %v", code, out)
	}
	hist, _ := out["history"].([]any)
	if len(hist) != 2 {
		t.Fatalf("history len = %d", len(hist))
	}
	h0, _ := hist[0].(map[string]any)
	if h0["createdBy"] != `/bin/sh -c #(nop) CMD ["nginx"]` || fmt.Sprint(h0["size"]) != "0" {
		t.Errorf("history[0] = %v", h0)
	}
	if tags, _ := h0["tags"].([]any); len(tags) != 1 || tags[0] != "nginx:latest" {
		t.Errorf("history[0].tags = %v", h0["tags"])
	}

	// 6. 导出 / 导入
	rec := liveGET(t, mux, "/api/docker/image/export?connId=mock-ext&id=nginx:latest")
	if rec.Code != 200 || rec.Body.String() != "MOCK-IMAGE-TAR-BYTES" || !strings.Contains(rec.Header().Get("Content-Type"), "tar") {
		t.Fatalf("export: %d ct=%q body=%q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("export missing Content-Disposition")
	}
	impReq := httptest.NewRequest(http.MethodPost, "/api/docker/image/import?connId=mock-ext", bytes.NewReader([]byte("IMPORT-TAR-DATA")))
	impReq.Header.Set("Content-Type", "application/x-tar")
	impW := httptest.NewRecorder()
	mux.ServeHTTP(impW, impReq)
	if impW.Code != 200 {
		t.Fatalf("import: %d %s", impW.Code, impW.Body.String())
	}
	var impOut map[string]any
	_ = json.Unmarshal(impW.Body.Bytes(), &impOut)
	loaded, _ := impOut["loaded"].([]any)
	if len(loaded) != 1 || loaded[0] != "registry.example.com/team/app:v1" || importBody != "IMPORT-TAR-DATA" {
		t.Errorf("import output = %v body=%q", impOut, importBody)
	}

	// 7. 统一清理：全部勾选 + imagesAll / volumesAll
	code, out = livePOST(t, mux, "/api/docker/prune", with(map[string]any{
		"targets": []string{"containers", "images", "volumes", "networks", "builder"}, "imagesAll": true, "volumesAll": true,
	}))
	if code != 200 || out["ok"] != true {
		t.Fatalf("prune: %d %v", code, out)
	}
	if fmt.Sprint(out["deleted"]) != "7" || fmt.Sprint(out["reclaimed"]) != "1000" {
		t.Errorf("prune totals: deleted=%v reclaimed=%v", out["deleted"], out["reclaimed"])
	}
	results, _ := out["results"].([]any)
	if len(results) != 5 {
		t.Fatalf("prune results len = %d", len(results))
	}
	for _, x := range results {
		r, _ := x.(map[string]any)
		if r["ok"] != true {
			t.Errorf("prune result not ok: %v", r)
		}
	}
	for _, k := range []string{"containers", "images", "volumes", "networks", "builder"} {
		if !pruneCalled[k] {
			t.Errorf("prune endpoint %s not called", k)
		}
	}
	if imageFilters != `{"dangling":["false"]}` {
		t.Errorf("images prune filters = %q", imageFilters)
	}
	if volumeFilters != `{"all":["true"]}` {
		t.Errorf("volumes prune filters = %q", volumeFilters)
	}
	// 默认模式（不带 All）不应附加 filters
	imageFilters, volumeFilters = "", ""
	code, _ = livePOST(t, mux, "/api/docker/prune", with(map[string]any{"targets": []string{"images", "volumes"}}))
	if code != 200 || imageFilters != "" || volumeFilters != "" {
		t.Errorf("default prune filters: code=%d images=%q volumes=%q", code, imageFilters, volumeFilters)
	}
	if code, _ := livePOST(t, mux, "/api/docker/prune", with(map[string]any{"targets": []string{"nope"}})); code != 400 {
		t.Errorf("prune invalid target should be 400, got %d", code)
	}
}

// 保证 bufio 导入被使用（供后续调试使用）
var _ = bufio.NewReader
