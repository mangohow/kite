package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeDockerConn(t *testing.T) {
	c := normalizeDockerConn(DockerConn{Name: "x", Host: "h"})
	if c.Mode != "ssh" || c.Port != 22 || c.User != "root" || c.Socket != "/var/run/docker.sock" {
		t.Fatalf("ssh defaults wrong: %+v", c)
	}
	c = normalizeDockerConn(DockerConn{Mode: "tcp", Host: "h", Port: 0, TLS: false})
	if c.Port != 2375 || c.Mode != "tcp" {
		t.Fatalf("tcp defaults wrong: %+v", c)
	}
	c = normalizeDockerConn(DockerConn{Mode: "TCP", Host: "h", TLS: true})
	if c.Port != 2376 || !c.TLS {
		t.Fatalf("tls defaults wrong: %+v", c)
	}
	c = normalizeDockerConn(DockerConn{Mode: "ssh", Host: "h", Port: 2222, User: "ops", Socket: "/run/docker.sock", TLS: true})
	if c.Port != 2222 || c.User != "ops" || c.Socket != "/run/docker.sock" || c.TLS {
		t.Fatalf("ssh custom values wrong: %+v", c)
	}
	if got := dockerEndpointLabel(DockerConn{Mode: "ssh", Host: "1.2.3.4"}); got != "ssh://root@1.2.3.4:22 → /var/run/docker.sock" {
		t.Fatalf("label = %q", got)
	}
}

func TestParsePortSpec(t *testing.T) {
	good := []struct {
		in string
		cp string
		ip string
		hp string
	}{
		{"8080:80", "80/tcp", "", "8080"},
		{"127.0.0.1:5432:5432/tcp", "5432/tcp", "127.0.0.1", "5432"},
		{"53:53/udp", "53/udp", "", "53"},
		{":80", "80/tcp", "", ""},
	}
	for _, g := range good {
		cp, b, err := parsePortSpec(g.in)
		if err != nil || cp != g.cp || b.HostIP != g.ip || b.HostPort != g.hp {
			t.Errorf("parsePortSpec(%q) = %q %+v %v", g.in, cp, b, err)
		}
	}
	for _, bad := range []string{"80", "a:80", "8080:abc", "8080:80/foo", "70000:80", "1:2:3:4"} {
		if _, _, err := parsePortSpec(bad); err == nil {
			t.Errorf("parsePortSpec(%q) should fail", bad)
		}
	}
}

func TestSplitImageRef(t *testing.T) {
	cases := []struct{ in, img, tag string }{
		{"nginx", "nginx", "latest"},
		{"nginx:1.25", "nginx", "1.25"},
		{"registry:5000/team/app", "registry:5000/team/app", "latest"},
		{"registry:5000/team/app:v2", "registry:5000/team/app", "v2"},
		{"nginx@sha256:abc", "nginx@sha256:abc", ""},
	}
	for _, c := range cases {
		img, tag := splitImageRef(c.in)
		if img != c.img || tag != c.tag {
			t.Errorf("splitImageRef(%q) = %q,%q want %q,%q", c.in, img, tag, c.img, c.tag)
		}
	}
}

func TestDockerExecArgv(t *testing.T) {
	if a := dockerExecArgv("redis-cli PING"); len(a) != 2 || a[0] != "redis-cli" || a[1] != "PING" {
		t.Errorf("simple argv = %q", a)
	}
	if a := dockerExecArgv("cat /etc/os-release | head -2"); len(a) != 3 || a[0] != "/bin/sh" || a[1] != "-c" {
		t.Errorf("shell argv = %q", a)
	}
	if a := dockerExecArgv("echo $HOME"); len(a) != 3 || a[0] != "/bin/sh" {
		t.Errorf("variable should use shell: %q", a)
	}
	if a := dockerExecArgv("   "); a != nil {
		t.Errorf("blank should be nil: %q", a)
	}
}

func dockerStreamChunks(parts ...string) []byte {
	var buf bytes.Buffer
	for _, p := range parts {
		hdr := make([]byte, 8)
		hdr[0] = 1
		binary.BigEndian.PutUint32(hdr[4:], uint32(len(p)))
		buf.Write(hdr)
		buf.WriteString(p)
	}
	return buf.Bytes()
}

func TestDemuxDockerStream(t *testing.T) {
	data := dockerStreamChunks("hello\n", "world\n")
	if got := demuxDockerStream(data, false); got != "hello\nworld\n" {
		t.Fatalf("demux = %q", got)
	}
	if got := demuxDockerStream(data, true); got != string(data) {
		t.Fatal("tty should return raw stream")
	}
	if got := demuxDockerStream([]byte("plain text"), false); got != "plain text" {
		t.Fatalf("raw fallback = %q", got)
	}
}

func TestDockerConnAPIHidesPassword(t *testing.T) {
	setupP0Config(t)
	mux := http.NewServeMux()
	registerDockerRoutes(mux)

	code, out := livePOST(t, mux, "/api/docker/conns", map[string]any{
		"name": "vm", "mode": "ssh", "host": "10.0.0.9", "user": "root", "password": "ssh-secret-xyz",
	})
	if code != 200 {
		t.Fatalf("create: %d %v", code, out)
	}
	conn, _ := out["conn"].(map[string]any)
	if conn["password"] != nil || conn["hasPassword"] != true {
		t.Fatalf("create response leaks password or missing hasPassword: %v", conn)
	}
	if conn["port"] != float64(22) || conn["socket"] != "/var/run/docker.sock" {
		t.Fatalf("defaults not applied: %v", conn)
	}
	id, _ := conn["id"].(string)

	// GET 不回显密码
	r := httptest.NewRequest(http.MethodGet, "/api/docker/conns", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if strings.Contains(w.Body.String(), "ssh-secret-xyz") || !strings.Contains(w.Body.String(), `"hasPassword":true`) {
		t.Fatalf("GET conns unexpected: %s", w.Body.String())
	}

	// 编辑留空密码 → 保留旧密码
	code, out = livePOST(t, mux, "/api/docker/conns", map[string]any{
		"id": id, "name": "vm-renamed", "mode": "ssh", "host": "10.0.0.10", "port": 2222, "user": "ops", "password": "", "keyPath": "/home/ops/.ssh/id_ed25519", "socket": "/run/docker.sock",
	})
	if code != 200 {
		t.Fatalf("update: %d %v", code, out)
	}
	saved := loadConfig().DockerConns[0]
	if saved.Password != "ssh-secret-xyz" || saved.Host != "10.0.0.10" || saved.Port != 2222 || saved.User != "ops" || saved.KeyPath == "" {
		t.Fatalf("blank password should keep secret: %+v", saved)
	}
	if c2, _ := out["conn"].(map[string]any); c2["password"] != nil || c2["hasPassword"] != true {
		t.Fatalf("update leaks: %v", c2)
	}

	// 配置落盘必须是密文
	raw, _ := os.ReadFile(cfgPath)
	if strings.Contains(string(raw), "ssh-secret-xyz") {
		t.Fatalf("config file has plaintext password: %s", raw)
	}

	// 测试连接解析：密码留空复用已保存密码；显式密码优先；其余字段按表单
	got := (dockerReq{ConnID: id, Mode: "ssh", Host: "10.0.0.10", Port: 2222, User: "ops", Socket: "/run/docker.sock"}).resolveTestConn()
	if got.Password != "ssh-secret-xyz" || got.Host != "10.0.0.10" || got.Port != 2222 {
		t.Fatalf("resolveTestConn = %+v", got)
	}
	got = (dockerReq{ConnID: id, Mode: "ssh", Host: "h", Port: 22, User: "u", Password: "new-pw"}).resolveTestConn()
	if got.Password != "new-pw" {
		t.Fatalf("explicit password should win: %+v", got)
	}

	// 切换到 tcp 模式：默认端口 2375、不再带 socket/user
	code, out = livePOST(t, mux, "/api/docker/conns", map[string]any{
		"id": id, "name": "vm", "mode": "tcp", "host": "10.0.0.10", "password": "",
	})
	if code != 200 {
		t.Fatalf("switch tcp: %d %v", code, out)
	}
	saved = loadConfig().DockerConns[0]
	if saved.Mode != "tcp" || saved.Port != 2375 || saved.Socket != "" || saved.User != "" {
		t.Fatalf("tcp normalized fields wrong: %+v", saved)
	}

	// 删除连接
	r = httptest.NewRequest(http.MethodDelete, "/api/docker/conns?id="+url.QueryEscape(id), nil)
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("delete conn: %d %s", w.Code, w.Body.String())
	}
	if len(loadConfig().DockerConns) != 0 {
		t.Fatalf("conn not deleted")
	}
}

// TestDockerMockServerTCP 用本地 mock 的 Docker Engine API 覆盖 TCP 模式与主要接口（CI 无真实 Docker 也可跑）。
func TestDockerMockServerTCP(t *testing.T) {
	setupP0Config(t)
	var createBody map[string]any
	var createName string
	var pulledQuery string
	var removedContainer string
	var removedVolume string
	var removedNetwork string
	var actionPath string

	muxSrv := http.NewServeMux()
	writeJSONResp := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	muxSrv.HandleFunc("/version", func(w http.ResponseWriter, r *http.Request) {
		writeJSONResp(w, 200, map[string]any{"Version": "26.1.4", "ApiVersion": "1.45", "MinAPIVersion": "1.24", "Os": "linux", "Arch": "amd64"})
	})
	muxSrv.HandleFunc("/info", func(w http.ResponseWriter, r *http.Request) {
		writeJSONResp(w, 200, map[string]any{
			"Containers": 2, "ContainersRunning": 1, "ContainersPaused": 0, "ContainersStopped": 1,
			"Images": 3, "Driver": "overlay2", "LoggingDriver": "json-file", "NCPU": 4, "MemTotal": 8589934592,
			"OperatingSystem": "Mock Linux", "OSType": "linux", "Architecture": "x86_64", "Name": "mock-host",
			"DockerRootDir": "/var/lib/docker", "ServerVersion": "26.1.4",
		})
	})
	muxSrv.HandleFunc("/system/df", func(w http.ResponseWriter, r *http.Request) {
		writeJSONResp(w, 200, map[string]any{
			"LayersSize": 1000,
			"Containers": []map[string]any{{"SizeRw": 100}},
			"Volumes":    []map[string]any{{"UsageData": map[string]any{"Size": 50, "RefCount": 1}}},
			"BuildCache": []map[string]any{{"Size": 25}},
		})
	})
	muxSrv.HandleFunc("/containers/json", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("all") != "1" {
			t.Errorf("containers list should request all=1")
		}
		writeJSONResp(w, 200, []map[string]any{
			{"Id": "1111111111112222222222223333333333333333333333333333333333334444", "Names": []string{"/web"}, "Image": "nginx:latest", "State": "running", "Status": "Up 2 minutes", "Created": 1700000000, "Ports": []map[string]any{{"PrivatePort": 80, "PublicPort": 8080, "Type": "tcp"}}},
			{"Id": "5555555555552222222222223333333333333333333333333333333333336666", "Names": []string{"/db"}, "Image": "mysql:8.0", "State": "exited", "Status": "Exited (0) 1 hour ago", "Created": 1699990000},
		})
	})
	muxSrv.HandleFunc("/containers/web/json", func(w http.ResponseWriter, r *http.Request) {
		writeJSONResp(w, 200, map[string]any{
			"Id": "1111111111112222222222223333333333333333333333333333333333334444", "Name": "/web", "Created": "2026-12-20T10:00:00.123456789Z",
			"Path": "nginx", "Args": []string{"-g", "daemon off;"}, "Image": "sha256:abc",
			"State":           map[string]any{"Status": "running", "Running": true, "Pid": 123, "ExitCode": 0, "StartedAt": "2026-12-20T10:00:01.000000001Z", "FinishedAt": "0001-01-01T00:00:00Z"},
			"Config":          map[string]any{"Image": "nginx:latest", "Cmd": []string{"nginx", "-g", "daemon off;"}, "Env": []string{"A=1", "B=2"}, "WorkingDir": "/", "Tty": false, "Labels": map[string]string{"app": "web"}},
			"HostConfig":      map[string]any{"RestartPolicy": map[string]any{"Name": "always"}, "NetworkMode": "bridge", "PortBindings": map[string]any{"80/tcp": []map[string]any{{"HostIp": "", "HostPort": "8080"}}}},
			"Mounts":          []map[string]any{{"Type": "volume", "Name": "data", "Source": "/var/lib/docker/volumes/data/_data", "Destination": "/data", "RW": true}},
			"NetworkSettings": map[string]any{"IPAddress": "172.17.0.2", "Ports": map[string]any{"80/tcp": []map[string]any{{"HostIp": "0.0.0.0", "HostPort": "8080"}}}, "Networks": map[string]any{"bridge": map[string]any{"NetworkID": "net1", "IPAddress": "172.17.0.2", "Gateway": "172.17.0.1"}}},
		})
	})
	muxSrv.HandleFunc("/containers/web/logs", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("tail") != "50" || r.URL.Query().Get("stdout") != "1" {
			t.Errorf("logs query unexpected: %s", r.URL.RawQuery)
		}
		_, _ = w.Write(dockerStreamChunks("line1\n", "line2\n"))
	})
	muxSrv.HandleFunc("/containers/web/stats", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("stream") != "0" {
			t.Errorf("stats should use stream=0")
		}
		writeJSONResp(w, 200, map[string]any{
			"cpu_stats":    map[string]any{"cpu_usage": map[string]any{"total_usage": 200}, "system_cpu_usage": 2000, "online_cpus": 2},
			"precpu_stats": map[string]any{"cpu_usage": map[string]any{"total_usage": 100}, "system_cpu_usage": 1000},
			"memory_stats": map[string]any{"usage": 1000, "limit": 4000, "stats": map[string]any{"inactive_file": 200}},
			"networks":     map[string]any{"eth0": map[string]any{"rx_bytes": 100, "tx_bytes": 200}},
			"pids_stats":   map[string]any{"current": 5},
		})
	})
	muxSrv.HandleFunc("/containers/web/stop", func(w http.ResponseWriter, r *http.Request) {
		actionPath = "stop"
		w.WriteHeader(204)
	})
	muxSrv.HandleFunc("/containers/create", func(w http.ResponseWriter, r *http.Request) {
		createName = r.URL.Query().Get("name")
		_ = json.NewDecoder(r.Body).Decode(&createBody)
		writeJSONResp(w, 201, map[string]any{"Id": "newcontainerid1234567890"})
	})
	muxSrv.HandleFunc("/containers/newcontainerid1234567890/start", func(w http.ResponseWriter, r *http.Request) {
		actionPath = "start"
		w.WriteHeader(204)
	})
	muxSrv.HandleFunc("/containers/newcontainerid1234567890", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			removedContainer = r.URL.Query().Get("force")
			w.WriteHeader(204)
			return
		}
		w.WriteHeader(404)
	})
	muxSrv.HandleFunc("/containers/missing/json", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"message":"No such container: missing"}`))
	})
	muxSrv.HandleFunc("/images/json", func(w http.ResponseWriter, r *http.Request) {
		writeJSONResp(w, 200, []map[string]any{
			{"Id": "sha256:aaaa000000000000000000000000000000000000000000000000000000000001", "RepoTags": []string{"nginx:latest"}, "Created": 1700000000, "Size": 123456789, "Containers": 1},
			{"Id": "sha256:bbbb000000000000000000000000000000000000000000000000000000000002", "RepoTags": []string{"<none>:<none>"}, "Created": 1690000000, "Size": 5000, "Containers": -1},
		})
	})
	muxSrv.HandleFunc("/images/create", func(w http.ResponseWriter, r *http.Request) {
		pulledQuery = r.URL.RawQuery
		_, _ = io.WriteString(w, "{\"status\":\"Pulling from library/nginx\"}\n{\"status\":\"Download complete\"}\n")
	})
	muxSrv.HandleFunc("/images/prune", func(w http.ResponseWriter, r *http.Request) {
		writeJSONResp(w, 200, map[string]any{"ImagesDeleted": []map[string]any{{"Deleted": "sha256:x"}}, "SpaceReclaimed": 4096})
	})
	muxSrv.HandleFunc("/images/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			writeJSONResp(w, 200, []map[string]any{{"Untagged": "nginx:latest"}})
			return
		}
		w.WriteHeader(404)
	})
	muxSrv.HandleFunc("/volumes", func(w http.ResponseWriter, r *http.Request) {
		writeJSONResp(w, 200, map[string]any{"Volumes": []map[string]any{
			{"Name": "data", "Driver": "local", "Mountpoint": "/var/lib/docker/volumes/data/_data", "CreatedAt": "2026-12-20T10:00:00Z", "Scope": "local", "UsageData": map[string]any{"Size": 1024, "RefCount": 1}},
		}})
	})
	muxSrv.HandleFunc("/volumes/create", func(w http.ResponseWriter, r *http.Request) {
		writeJSONResp(w, 201, map[string]any{"Name": "newvol", "Driver": "local"})
	})
	muxSrv.HandleFunc("/volumes/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			removedVolume = strings.TrimPrefix(r.URL.Path, "/volumes/")
			w.WriteHeader(204)
			return
		}
		w.WriteHeader(404)
	})
	muxSrv.HandleFunc("/networks", func(w http.ResponseWriter, r *http.Request) {
		writeJSONResp(w, 200, []map[string]any{
			{"Name": "bridge", "Id": "netbridge0000000000", "Driver": "bridge", "Scope": "local", "Containers": map[string]any{"c1": map[string]any{"Name": "web"}}},
			{"Name": "app-net", "Id": "netapp000000000000", "Driver": "bridge", "Scope": "local"},
		})
	})
	muxSrv.HandleFunc("/networks/create", func(w http.ResponseWriter, r *http.Request) {
		writeJSONResp(w, 201, map[string]any{"Id": "netnew0000000000000", "Warning": ""})
	})
	muxSrv.HandleFunc("/networks/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			removedNetwork = strings.TrimPrefix(r.URL.Path, "/networks/")
			w.WriteHeader(204)
			return
		}
		w.WriteHeader(404)
	})
	srv := httptest.NewServer(muxSrv)
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	port := 0
	_, _ = fmt.Sscanf(u.Port(), "%d", &port)

	conn := DockerConn{ID: "mock-tcp", Name: "mock", Mode: "tcp", Host: u.Hostname(), Port: port}
	if _, err := updateConfig(func(c *AppConfig) { c.DockerConns = []DockerConn{conn} }); err != nil {
		t.Fatal(err)
	}
	defer closeDockerClients()
	mux := http.NewServeMux()
	registerDockerRoutes(mux)
	cid := func() map[string]any { return map[string]any{"connId": "mock-tcp"} }
	with := func(extra map[string]any) map[string]any {
		m := cid()
		for k, v := range extra {
			m[k] = v
		}
		return m
	}

	// 测试连接
	code, out := livePOST(t, mux, "/api/docker/test", map[string]any{"mode": "tcp", "host": u.Hostname(), "port": port})
	if code != 200 || out["version"] != "26.1.4" {
		t.Fatalf("test: %d %v", code, out)
	}

	// 概览 + df 汇总
	code, out = livePOST(t, mux, "/api/docker/overview", cid())
	if code != 200 {
		t.Fatalf("overview: %d %v", code, out)
	}
	df, _ := out["df"].(map[string]any)
	if df["available"] != true || df["totalSize"] != float64(1175) {
		t.Errorf("df unexpected: %v", df)
	}

	// 容器列表
	code, out = livePOST(t, mux, "/api/docker/containers", cid())
	if code != 200 {
		t.Fatalf("containers: %d %v", code, out)
	}
	list, _ := out["containers"].([]any)
	if len(list) != 2 {
		t.Fatalf("containers len = %d", len(list))
	}
	first, _ := list[0].(map[string]any)
	if first["name"] != "web" || first["state"] != "running" {
		t.Errorf("running container should sort first: %v", first)
	}
	counts, _ := out["counts"].(map[string]any)
	if counts["running"] != float64(1) || counts["stopped"] != float64(1) {
		t.Errorf("counts = %v", counts)
	}

	// 详情
	code, out = livePOST(t, mux, "/api/docker/container", with(map[string]any{"id": "web"}))
	if code != 200 || out["name"] != "web" {
		t.Fatalf("inspect: %d %v", code, out)
	}
	if st, _ := out["state"].(map[string]any); st["running"] != true || st["pid"] != float64(123) {
		t.Errorf("inspect state = %v", st)
	}
	code, out = livePOST(t, mux, "/api/docker/container", with(map[string]any{"id": "missing"}))
	if code != 400 || !strings.Contains(fmt.Sprint(out["error"]), "No such container: missing") {
		t.Errorf("inspect missing: %d %v", code, out)
	}

	// 日志解复用
	code, out = livePOST(t, mux, "/api/docker/container/logs", with(map[string]any{"id": "web", "tail": 50}))
	if code != 200 || out["logs"] != "line1\nline2\n" || out["tty"] != false {
		t.Fatalf("logs: %d %q %v", code, out["logs"], out["tty"])
	}

	// 监控指标计算
	code, out = livePOST(t, mux, "/api/docker/container/stats", with(map[string]any{"id": "web"}))
	if code != 200 {
		t.Fatalf("stats: %d %v", code, out)
	}
	if out["cpuPercent"] != float64(20) || out["memUsage"] != float64(800) || out["memPercent"] != float64(20) || out["pids"] != float64(5) || out["netRx"] != float64(100) {
		t.Errorf("stats calc wrong: %v", out)
	}

	// 停止动作
	code, _ = livePOST(t, mux, "/api/docker/container/action", with(map[string]any{"id": "web", "action": "stop"}))
	if code != 200 || actionPath != "stop" {
		t.Errorf("stop action failed: %d %v path=%q", code, out, actionPath)
	}
	code, _ = livePOST(t, mux, "/api/docker/container/action", with(map[string]any{"id": "web", "action": "explode"}))
	if code != 400 {
		t.Errorf("invalid action should fail")
	}

	// 创建并启动容器（校验端口/环境变量/命令转换）
	code, out = livePOST(t, mux, "/api/docker/container/run", with(map[string]any{
		"image": "nginx:latest", "name": "my-ctr", "command": "nginx -g 'daemon off;'",
		"env": []string{"A=1", "  ", "B=hello world"}, "ports": []string{"8080:80", "127.0.0.1:5353:53/udp"}, "autoStart": true,
	}))
	if code != 200 || out["ok"] != true || out["started"] != true || out["id"] != "newcontainerid1234567890" {
		t.Fatalf("run: %d %v", code, out)
	}
	if createName != "my-ctr" {
		t.Errorf("create name query = %q", createName)
	}
	if createBody["Image"] != "nginx:latest" {
		t.Errorf("create Image = %v", createBody["Image"])
	}
	if envs, _ := createBody["Env"].([]any); len(envs) != 2 || envs[1] != "B=hello world" {
		t.Errorf("create Env = %v", createBody["Env"])
	}
	hc, _ := createBody["HostConfig"].(map[string]any)
	pb, _ := hc["PortBindings"].(map[string]any)
	if len(pb) != 2 || pb["80/tcp"] == nil || pb["53/udp"] == nil {
		t.Errorf("create PortBindings = %v", pb)
	}
	cmdArr, _ := createBody["Cmd"].([]any)
	if len(cmdArr) != 3 || cmdArr[2] != "daemon off;" {
		t.Errorf("create Cmd = %v", createBody["Cmd"])
	}
	if actionPath != "start" {
		t.Errorf("start not called: %q", actionPath)
	}
	// 删除容器 force=1
	code, out = livePOST(t, mux, "/api/docker/container/remove", with(map[string]any{"id": "newcontainerid1234567890", "force": true}))
	if code != 200 || removedContainer != "1" {
		t.Errorf("remove container: %d %v removed=%q", code, out, removedContainer)
	}
	// 错误的环境变量应被拒绝（不发请求）
	code, _ = livePOST(t, mux, "/api/docker/container/run", with(map[string]any{"image": "nginx", "env": []string{"NOEQUALS"}}))
	if code != 400 {
		t.Errorf("bad env should fail 400")
	}

	// 镜像
	code, out = livePOST(t, mux, "/api/docker/images", cid())
	if code != 200 {
		t.Fatalf("images: %d %v", code, out)
	}
	imgs, _ := out["images"].([]any)
	if len(imgs) != 2 {
		t.Fatalf("images len = %d", len(imgs))
	}
	dangling, _ := imgs[1].(map[string]any)
	if len(dangling["tags"].([]any)) != 0 {
		t.Errorf("dangling tags should be empty: %v", dangling)
	}
	code, out = livePOST(t, mux, "/api/docker/image/pull", with(map[string]any{"image": "nginx:latest"}))
	if code != 200 || out["ok"] != true || !strings.Contains(pulledQuery, "fromImage=nginx") || !strings.Contains(pulledQuery, "tag=latest") {
		t.Errorf("pull: %d %v query=%q", code, out, pulledQuery)
	}
	code, out = livePOST(t, mux, "/api/docker/image/prune", cid())
	if code != 200 || out["deleted"] != float64(1) || out["spaceReclaimed"] != float64(4096) {
		t.Errorf("prune: %d %v", code, out)
	}
	code, out = livePOST(t, mux, "/api/docker/image/remove", with(map[string]any{"id": "sha256:aaaa000000000000000000000000000000000000000000000000000000000001"}))
	if code != 200 || out["deleted"] != float64(1) {
		t.Errorf("image remove: %d %v", code, out)
	}

	// 数据卷
	code, out = livePOST(t, mux, "/api/docker/volumes", cid())
	if code != 200 {
		t.Fatalf("volumes: %d %v", code, out)
	}
	vols, _ := out["volumes"].([]any)
	if len(vols) != 1 {
		t.Fatalf("volumes len = %d", len(vols))
	}
	v0, _ := vols[0].(map[string]any)
	if v0["inUse"] != float64(1) || v0["size"] != float64(1024) {
		t.Errorf("volume usage = %v", v0)
	}
	code, out = livePOST(t, mux, "/api/docker/volume/create", with(map[string]any{"name": "newvol"}))
	if code != 200 || out["ok"] != true {
		t.Errorf("volume create: %d %v", code, out)
	}
	code, _ = livePOST(t, mux, "/api/docker/volume/remove", with(map[string]any{"name": "newvol"}))
	if code != 200 || removedVolume != "newvol" {
		t.Errorf("volume remove: %d removed=%q", code, removedVolume)
	}
	code, _ = livePOST(t, mux, "/api/docker/volume/create", with(map[string]any{"name": "bad name!"}))
	if code != 400 {
		t.Errorf("invalid volume name should fail")
	}

	// 网络
	code, out = livePOST(t, mux, "/api/docker/networks", cid())
	if code != 200 {
		t.Fatalf("networks: %d %v", code, out)
	}
	nets, _ := out["networks"].([]any)
	if len(nets) != 2 {
		t.Fatalf("networks len = %d", len(nets))
	}
	n0, _ := nets[0].(map[string]any)
	if n0["name"] != "bridge" || n0["builtin"] != true || len(n0["containers"].([]any)) != 1 {
		t.Errorf("network builtin info = %v", n0)
	}
	code, out = livePOST(t, mux, "/api/docker/network/create", with(map[string]any{"name": "netx"}))
	if code != 200 || out["ok"] != true || out["id"] != "netnew0000000000000" {
		t.Errorf("network create: %d %v", code, out)
	}
	code, _ = livePOST(t, mux, "/api/docker/network/remove", with(map[string]any{"id": "netnew0000000000000"}))
	if code != 200 || removedNetwork != "netnew0000000000000" {
		t.Errorf("network remove: %d id=%q", code, removedNetwork)
	}
}

func TestLegacySeedMarkerAddsNewBundledPlugin(t *testing.T) {
	oldDir, oldPlugins := configDirOverride, pluginsDir
	configDirOverride = t.TempDir()
	pluginsDir = filepath.Join(configDirOverride, "plugins")
	_ = os.MkdirAll(pluginsDir, 0o755)
	t.Cleanup(func() { configDirOverride, pluginsDir = oldDir, oldPlugins })

	// 模拟 0.3.0 用户：只装过 mysql / redis，.seeded 是旧时间戳格式；此时 docker 是新增内置插件
	if err := installBundledPlugin("mysql"); err != nil {
		t.Fatal(err)
	}
	if err := installBundledPlugin("redis"); err != nil {
		t.Fatal(err)
	}
	_ = os.RemoveAll(filepath.Join(pluginsDir, "docker"))
	marker := filepath.Join(pluginsDir, ".seeded")
	if err := os.WriteFile(marker, []byte("2026-12-20T10:00:00+08:00"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := upgradeBundledPlugins()
	foundAdded := false
	for _, g := range got {
		if strings.HasPrefix(g, "added docker ") {
			foundAdded = true
		}
	}
	if !foundAdded {
		t.Fatalf("new bundled plugin docker should be added for legacy marker, got %v", got)
	}
	raw, err := os.ReadFile(filepath.Join(pluginsDir, "docker", "plugin.json"))
	if err != nil || !strings.Contains(string(raw), `"id": "docker"`) {
		t.Fatalf("docker plugin not installed: %v %s", err, raw)
	}
	// 标记已升级为新格式，包含 docker；再次调用无变更
	mraw, _ := os.ReadFile(marker)
	if !strings.Contains(string(mraw), "seededIds") || !strings.Contains(string(mraw), "docker") {
		t.Fatalf("marker not upgraded: %s", mraw)
	}
	if again := upgradeBundledPlugins(); len(again) != 0 {
		t.Fatalf("second sync should be no-op: %v", again)
	}
	// 用户卸载 docker（已播种过）→ 不再装回
	if err := os.RemoveAll(filepath.Join(pluginsDir, "docker")); err != nil {
		t.Fatal(err)
	}
	if again := upgradeBundledPlugins(); len(again) != 0 {
		t.Fatalf("user-uninstalled docker should not be reinstalled: %v", again)
	}
	if _, err := os.Stat(filepath.Join(pluginsDir, "docker")); !os.IsNotExist(err) {
		t.Fatalf("docker reinstalled unexpectedly")
	}
}
