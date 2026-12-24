package pluginpkg

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseManifestValidAndInvalid(t *testing.T) {
	good := `{"id":"my-plugin","name":"我的插件","version":"1.2.3-beta.1","description":"d","author":"me","homepage":"https://example.com/p","category":"dev","permissions":["storage","clipboard","storage"],"minAppVersion":"0.16.0"}`
	m, err := ParseManifest([]byte(good))
	if err != nil {
		t.Fatalf("valid manifest: %v", err)
	}
	if m.ID != "my-plugin" || m.Version != "1.2.3-beta.1" || len(m.Permissions) != 2 {
		t.Fatalf("manifest parsed wrong: %+v", m)
	}
	bad := []string{
		`[]`,
		`{"name":"x","version":"1.0.0"}`,
		`{"id":"Bad_ID","name":"x","version":"1.0.0"}`,
		`{"id":"x","name":"","version":"1.0.0"}`,
		`{"id":"x","name":"x","version":"1.0"}`,
		`{"id":"x","name":"x","version":"1.0.0","homepage":"javascript:alert(1)"}`,
		`{"id":"x","name":"x","version":"1.0.0","icon":"../icon.png"}`,
		`{"id":"x","name":"x","version":"1.0.0","icon":"icon.gif"}`,
		`{"id":"x","name":"x","version":"1.0.0","minAppVersion":"0.1"}`,
		`{"id":"x","name":"x","version":"1.0.0","permissions":["Bad Scope"]}`,
		`{"id":"x","name":"x","version":"1.0.0","category":"Bad Cat!"}`,
	}
	for _, raw := range bad {
		if _, err := ParseManifest([]byte(raw)); err == nil {
			t.Errorf("expected error for %s", raw)
		}
	}
}

func writeTestFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestWriteAndInspectRoundTrip(t *testing.T) {
	dir := t.TempDir()
	pluginDir := filepath.Join(dir, "demo")
	writeTestFile(t, filepath.Join(pluginDir, "plugin.json"), `{"id":"demo-plugin","name":"Demo","version":"1.0.0","description":"demo pkg","author":"tester","icon":"assets/icon.png","permissions":["storage"]}`)
	writeTestFile(t, filepath.Join(pluginDir, "index.html"), "<!doctype html><title>demo</title>")
	writeTestFile(t, filepath.Join(pluginDir, "app.js"), "console.log('demo')")
	writeTestFile(t, filepath.Join(pluginDir, "vendor", "lib.js"), "1")
	writeTestFile(t, filepath.Join(pluginDir, ".DS_Store"), "junk")
	writeTestFile(t, filepath.Join(pluginDir, ".env"), "SECRET=1")
	// 1x1 PNG
	png := "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\nIDATx\x9cc\x00\x01\x00\x00\x05\x00\x01\r\n-\xb4\x00\x00\x00\x00IEND\xaeB`\x82"
	writeTestFile(t, filepath.Join(pluginDir, "assets", "icon.png"), png)
	writeTestFile(t, filepath.Join(pluginDir, "node_modules", "x", "index.js"), "skip")

	out := filepath.Join(dir, "dist")
	res, err := WriteZip(pluginDir, out)
	if err != nil {
		t.Fatalf("WriteZip: %v", err)
	}
	if filepath.Base(res.Path) != "demo-plugin-1.0.0.zip" {
		t.Fatalf("zip name = %s", res.Path)
	}
	if res.SHA256 == "" || res.Size == 0 {
		t.Fatalf("missing hash/size: %+v", res)
	}
	// 包内路径应为根级、排序且不含隐藏文件 / node_modules / 外层目录
	zr, err := zip.OpenReader(res.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	want := []string{"app.js", "assets/icon.png", "index.html", "plugin.json", "vendor/lib.js"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("zip entries = %v, want %v", names, want)
	}
	insp, err := InspectZip(res.Path)
	if err != nil {
		t.Fatalf("InspectZip: %v", err)
	}
	if insp.Manifest.ID != "demo-plugin" || insp.Icon == nil || insp.Icon.ContentType != "image/png" {
		t.Fatalf("inspect result wrong: %+v icon=%+v", insp.Manifest, insp.Icon)
	}
	if insp.Files[0].Name != "app.js" {
		t.Fatalf("files not sorted/expected: %+v", insp.Files)
	}
}

func makeZipFrom(t *testing.T, files map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "x.zip")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	_ = zw.Close()
	_ = f.Close()
	return p
}

func TestInspectZipRejectsBadPackages(t *testing.T) {
	base := map[string]string{
		"plugin.json": `{"id":"demo","name":"Demo","version":"1.0.0"}`,
		"index.html":  "<h1>demo</h1>",
	}
	cases := []struct {
		name   string
		mutate func(m map[string]string)
		want   string
	}{
		{"missing manifest", func(m map[string]string) { delete(m, "plugin.json") }, "plugin.json"},
		{"missing index", func(m map[string]string) { delete(m, "index.html") }, "index.html"},
		{"zip slip", func(m map[string]string) { m["../evil.js"] = "x" }, "非法片段"},
		{"absolute", func(m map[string]string) { m["/etc/passwd"] = "x" }, "绝对路径"},
		{"backslash", func(m map[string]string) { m["vendor\\a.js"] = "x" }, "文件名不合法"},
		{"hidden", func(m map[string]string) { m[".env"] = "secret" }, "隐藏"},
		{"install meta", func(m map[string]string) { m[".install.json"] = "{}" }, "隐藏"},
		{"wrapper dir", func(m map[string]string) {
			m["demo/plugin.json"] = m["plugin.json"]
			delete(m, "plugin.json")
		}, "plugin.json"},
		{"bad version", func(m map[string]string) { m["plugin.json"] = `{"id":"demo","name":"Demo","version":"1.0"}` }, "version"},
		{"missing icon", func(m map[string]string) {
			m["plugin.json"] = `{"id":"demo","name":"Demo","version":"1.0.0","icon":"nope.png"}`
		}, "icon"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			files := map[string]string{}
			for k, v := range base {
				files[k] = v
			}
			c.mutate(files)
			_, err := InspectZip(makeZipFrom(t, files))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want contains %q", err, c.want)
			}
		})
	}
	// 合法包通过
	if _, err := InspectZip(makeZipFrom(t, base)); err != nil {
		t.Fatalf("base zip should pass: %v", err)
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0},
		{"1.0.1", "1.0.0", 1},
		{"0.9.0", "0.10.0", -1},
		{"1.0.0", "1.0.0-beta.1", 1},
		{"1.0.0-beta.2", "1.0.0-beta.10", -1},
		{"1.0.0-alpha", "1.0.0-beta", -1},
		{"2.0.0+build1", "2.0.0+build2", 0},
	}
	for _, c := range cases {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("CompareVersions(%s,%s)=%d want %d", c.a, c.b, got, c.want)
		}
	}
	if ValidVersion("01.0.0") || !ValidVersion("0.16.0") || !ValidVersion("1.0.0-rc.1") {
		t.Fatal("ValidVersion mismatch")
	}
}
