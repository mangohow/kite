package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestBundledNotesAndJSONEditor 校验两个新增出厂插件（备忘录 / JSON 编辑器）的清单与随包资源完整：
// 它们完全由 plugin.json + 静态页面 + 现有插件 API / > 命令协议组成，不需要额外的 Go 代码。
func TestBundledNotesAndJSONEditor(t *testing.T) {
	read := func(path string) string {
		t.Helper()
		b, err := bundledPlugins.ReadFile(path)
		if err != nil {
			t.Fatalf("missing embedded %s: %v", path, err)
		}
		if len(b) == 0 {
			t.Fatalf("empty embedded %s", path)
		}
		return string(b)
	}
	hasPerm := func(m PluginManifest, perm string) bool {
		for _, p := range m.Permissions {
			if p == perm {
				return true
			}
		}
		return false
	}

	// ---------- 备忘录 ----------
	notesRaw := read("plugins/notes/plugin.json")
	var notes PluginManifest
	if err := json.Unmarshal([]byte(notesRaw), &notes); err != nil {
		t.Fatalf("notes plugin.json: %v", err)
	}
	if notes.ID != "notes" || notes.Name != "备忘录" || notes.Version == "" || len(notes.Commands) == 0 {
		t.Fatalf("notes manifest = %+v", notes)
	}
	for _, perm := range []string{"storage", "clipboard", "commands"} {
		if !hasPerm(notes, perm) {
			t.Errorf("notes missing permission %q (permissions=%v)", perm, notes.Permissions)
		}
	}
	if len(notes.RegistryCommands) != 1 || notes.RegistryCommands[0].Namespace != "memo" {
		t.Fatalf("notes registryCommands = %+v", notes.RegistryCommands)
	}
	notesApp := read("plugins/notes/app.js")
	for _, want := range []string{
		`utools.onCommand("memo"`, `utools.onCommandAction("memo"`,
		`"/api/plugin/open-self"`, `"/api/clipboard"`, `utools.storage`,
		"defaultAction", "keepOpen", "copy: content",
		"measureVisualLines", "renderGutter", "syncGutterScroll", "lineGutterInner",
	} {
		if !strings.Contains(notesApp, want) {
			t.Errorf("notes app.js missing %q", want)
		}
	}
	for _, f := range []string{"index.html", "style.css", "icon.svg"} {
		read("plugins/notes/" + f)
	}

	// ---------- JSON 编辑器 ----------
	jsonRaw := read("plugins/json-editor/plugin.json")
	var je PluginManifest
	if err := json.Unmarshal([]byte(jsonRaw), &je); err != nil {
		t.Fatalf("json-editor plugin.json: %v", err)
	}
	if je.ID != "json-editor" || je.Name != "JSON 编辑器" || je.Version == "" || len(je.Commands) == 0 {
		t.Fatalf("json-editor manifest = %+v", je)
	}
	for _, perm := range []string{"storage", "clipboard"} {
		if !hasPerm(je, perm) {
			t.Errorf("json-editor missing permission %q (permissions=%v)", perm, je.Permissions)
		}
	}
	jeApp := read("plugins/json-editor/app.js")
	for _, want := range []string{
		"function evaluateExpr(", "function toXml(", "function analyzeJson(", "function jsonHint(",
		`"/api/clipboard"`, "utools.storage", "foldAll", "unfoldAll", "function smartEnter(",
	} {
		if !strings.Contains(jeApp, want) {
			t.Errorf("json-editor app.js missing %q", want)
		}
	}
	// 离线编辑器依赖（CodeMirror 5 + 折叠 / 补全 / 括号插件）必须随插件一起打包，不能依赖外网 CDN。
	for _, f := range []string{
		"index.html", "style.css", "icon.svg",
		"vendor/codemirror.js", "vendor/codemirror.css", "vendor/javascript.js",
		"vendor/closebrackets.js", "vendor/matchbrackets.js", "vendor/active-line.js",
		"vendor/foldcode.js", "vendor/foldgutter.js", "vendor/foldgutter.css", "vendor/brace-fold.js",
		"vendor/show-hint.js", "vendor/show-hint.css", "vendor/LICENSE-codemirror.txt",
	} {
		read("plugins/json-editor/" + f)
	}
}
