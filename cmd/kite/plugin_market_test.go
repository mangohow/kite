package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func makeZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestInstallZipBytes(t *testing.T) {
	dir := t.TempDir()
	pluginsDir = filepath.Join(dir, "plugins")
	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	data := makeZip(t, map[string]string{
		"plugin.json": `{"id":"demo","name":"Demo","version":"1.0.0","commands":[{"id":"open","title":"Demo"}]}`,
		"index.html":  "<h1>demo</h1>",
	})
	m, err := installZipBytes(data, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "demo" || m.Version != "1.0.0" {
		t.Fatalf("unexpected manifest: %+v", m)
	}
	b, err := os.ReadFile(filepath.Join(pluginsDir, "demo", "index.html"))
	if err != nil || string(b) != "<h1>demo</h1>" {
		t.Fatalf("index.html: err=%v content=%q", err, b)
	}
}

func TestInstallZipRejectsMismatchedID(t *testing.T) {
	pluginsDir = filepath.Join(t.TempDir(), "plugins")
	_ = os.MkdirAll(pluginsDir, 0o755)
	data := makeZip(t, map[string]string{
		"plugin.json": `{"id":"demo","name":"Demo","version":"1.0.0"}`,
	})
	if _, err := installZipBytes(data, "other"); err == nil {
		t.Fatal("expected id mismatch error")
	}
}

func TestInstallZipRejectsZipSlip(t *testing.T) {
	pluginsDir = filepath.Join(t.TempDir(), "plugins")
	_ = os.MkdirAll(pluginsDir, 0o755)
	data := makeZip(t, map[string]string{
		"../evil.txt": "evil",
		"plugin.json": `{"id":"bad","name":"Bad","version":"0.1.0"}`,
	})
	if _, err := installZipBytes(data, ""); err == nil {
		t.Fatal("expected zip-slip rejection")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(pluginsDir), "evil.txt")); err == nil {
		t.Fatal("evil file was written outside plugins dir")
	}
}
