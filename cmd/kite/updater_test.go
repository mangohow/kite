package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
)

func TestUpdateFeedSourceManifestAndOpen(t *testing.T) {
	var gotPaths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPaths = append(gotPaths, r.URL.Path)
		switch r.URL.Path {
		case fmt.Sprintf("/update-%s-%s.json", runtime.GOOS, runtime.GOARCH):
			_, _ = io.WriteString(w, `{"version":"9.9.9","url":"https://kite.example.com/updates/kite-9.9.9-windows-amd64.tar.gz"}`)
		case "/kite-9.9.9-windows-amd64.tar.gz":
			_, _ = io.WriteString(w, "archive-bytes")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	src := &updateFeedSource{base: srv.URL + "/", client: srv.Client()}
	rc, err := src.Manifest(context.Background(), false)
	if err != nil {
		t.Fatalf("Manifest: %v", err)
	}
	b, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !strings.Contains(string(b), `"9.9.9"`) {
		t.Fatalf("manifest body = %s", b)
	}
	// 清单里是占位域名（https://kite.example.com/updates/...），Open 必须按文件名从当前源读取
	arc, err := src.Open(context.Background(), "https://kite.example.com/updates/kite-9.9.9-windows-amd64.tar.gz")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	ab, _ := io.ReadAll(arc)
	_ = arc.Close()
	if string(ab) != "archive-bytes" {
		t.Fatalf("archive = %q", ab)
	}
	// 带查询串也能取到同名文件
	arc2, err := src.Open(context.Background(), "https://other.example/whatever/kite-9.9.9-windows-amd64.tar.gz?x=1")
	if err != nil {
		t.Fatalf("Open query: %v", err)
	}
	_, _ = io.Copy(io.Discard, arc2)
	_ = arc2.Close()
	// 非法文件名被拒绝
	for _, bad := range []string{"https://x/..", "https://x/", ""} {
		if _, err := src.Open(context.Background(), bad); err == nil {
			t.Errorf("Open(%q) should fail", bad)
		}
	}
	// 404 转为可读错误
	if _, err := src.Open(context.Background(), "https://x/missing.tar.gz"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("missing file err = %v", err)
	}
	if len(gotPaths) == 0 || gotPaths[0] != fmt.Sprintf("/update-%s-%s.json", runtime.GOOS, runtime.GOARCH) {
		t.Fatalf("paths = %v", gotPaths)
	}
}

func TestUpdateRoutesDisabledInNonReleaseBuild(t *testing.T) {
	setupPluginTestEnv(t)
	// 测试二进制没有更新 ldflags / 更新公钥 → 检查更新应明确返回 enabled=false
	mux := http.NewServeMux()
	registerUpdaterRoutes(mux)
	code, out := doJSON(t, mux, http.MethodGet, "/api/update/check", "", nil)
	if code != 200 || out["ok"] != true || out["current"] != appVersion {
		t.Fatalf("check = %d %v", code, out)
	}
	if out["enabled"] == true {
		t.Skip("测试二进制意外启用了 updates（以发布构建运行）；跳过 disabled 断言")
	}
	if out["available"] == true || !strings.Contains(fmt.Sprint(out["error"]), "未启用") {
		t.Fatalf("disabled check = %v", out)
	}
	// 没有待安装更新时 install 返回 ok:false + 错误
	code, out = doJSON(t, mux, http.MethodPost, "/api/update/install", "", map[string]any{})
	if code != 200 || out["ok"] != false || !strings.Contains(fmt.Sprint(out["error"]), "没有待安装") {
		t.Fatalf("install = %d %v", code, out)
	}
	// 错误方法
	if code, _ := doJSON(t, mux, http.MethodGet, "/api/update/install", "", nil); code != 405 {
		t.Fatalf("GET install = %d, want 405", code)
	}
	if code, _ := doJSON(t, mux, http.MethodDelete, "/api/update/check", "", nil); code != 405 {
		t.Fatalf("DELETE check = %d, want 405", code)
	}
}
