package main

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// 安装来源、版本备份与回滚。
//
// 每个插件目录里有一份 .install.json 记录来源（bundled / market / upload / dev / manual / rollback）；
// 覆盖安装（市场升级、上传 zip、回滚）前，旧版本会复制到 %APPDATA%/kite/plugin-backups/<id>/<version>/，
// 每个插件保留最近 3 份，管理页可一键回滚到上一版本。

const installMetaFile = ".install.json"

// installMeta 是一个插件目录的安装来源信息。
type installMeta struct {
	Source      string `json:"source"` // bundled | market | upload | dev | manual | rollback
	URL         string `json:"url,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
	Version     string `json:"version,omitempty"`
	InstalledAt string `json:"installedAt,omitempty"`
}

func writeInstallMeta(dir string, m installMeta) {
	if dir == "" {
		return
	}
	if m.InstalledAt == "" {
		m.InstalledAt = time.Now().Format(time.RFC3339)
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, installMetaFile), b, 0o644)
}

func readInstallMeta(dir string) (installMeta, bool) {
	var m installMeta
	b, err := os.ReadFile(filepath.Join(dir, installMetaFile))
	if err != nil || json.Unmarshal(b, &m) != nil {
		return m, false
	}
	return m, true
}

// pluginSource 返回插件来源：本地开发绑定优先，其次是 .install.json，没有记录的视为手动放置 / 旧版本。
func pluginSource(id string) string {
	if devLinkDir(id) != "" {
		return "dev"
	}
	if m, ok := readInstallMeta(pluginDir(id)); ok && m.Source != "" {
		return m.Source
	}
	return "manual"
}

// ---------- 目录复制 ----------

// copyDir 递归复制目录内容（dst 需不存在或为空；不复制根目录自身权限）。
func copyDir(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("不是目录: " + src)
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil // 跳过符号链接 / 设备文件
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	})
}

// ---------- 备份与回滚 ----------

func pluginBackupsRoot() string { return filepath.Join(configDir(), "plugin-backups") }

// pluginBackupDir 返回某个插件版本的备份目录（版本号含异常字符时回退为时间戳目录名）。
func pluginBackupDir(id, version string) string {
	v := strings.TrimSpace(version)
	if v == "" || v == "." || v == ".." || strings.ContainsAny(v, `/\:`) || strings.Contains(v, "..") {
		return filepath.Join(pluginBackupsRoot(), id, "unknown-"+time.Now().Format("20060102150405"))
	}
	return filepath.Join(pluginBackupsRoot(), id, v)
}

// backupPluginVersion 把当前插件目录备份到 plugin-backups/<id>/<version>/（同版本会覆盖旧备份），并只保留最近 keep 份。
func backupPluginVersion(id, version string) error {
	if !pluginIDValid(id) {
		return errors.New("无效的插件 id")
	}
	src := pluginDir(id)
	st, err := os.Stat(src)
	if err != nil || !st.IsDir() {
		return nil // 原本没有安装，无需备份
	}
	dst := pluginBackupDir(id, version)
	_ = os.RemoveAll(dst)
	if err := copyDir(src, dst); err != nil {
		return err
	}
	prunePluginBackups(id, 3)
	return nil
}

type pluginBackup struct {
	Version string
	Path    string
	ModTime int64
}

// listPluginBackups 返回某插件的历史备份，按修改时间从新到旧。
func listPluginBackups(id string) []pluginBackup {
	if !pluginIDValid(id) {
		return nil
	}
	dir := filepath.Join(pluginBackupsRoot(), id)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []pluginBackup
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		full := filepath.Join(dir, e.Name())
		if _, err := os.Stat(filepath.Join(full, "plugin.json")); err != nil {
			continue
		}
		var mt int64
		if info, err := e.Info(); err == nil {
			mt = info.ModTime().Unix()
		}
		out = append(out, pluginBackup{Version: e.Name(), Path: full, ModTime: mt})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ModTime != out[j].ModTime {
			return out[i].ModTime > out[j].ModTime
		}
		return out[i].Version > out[j].Version
	})
	return out
}

func prunePluginBackups(id string, keep int) {
	list := listPluginBackups(id)
	for i := keep; i < len(list); i++ {
		_ = os.RemoveAll(list[i].Path)
	}
}

// pluginCanRollback 报告该插件是否存在可切换的历史版本（不同于当前版本）。
func pluginCanRollback(p PluginManifest) bool {
	if devLinkDir(p.ID) != "" {
		return false
	}
	for _, b := range listPluginBackups(p.ID) {
		if b.Version != p.Version {
			return true
		}
	}
	return false
}

// rollbackPlugin 把插件切换到最近一份与当前版本不同的历史备份。
// 切换前先把当前版本备份下来（同版本备份会更新），因此再次回滚可以切回来。
func rollbackPlugin(id string) (string, error) {
	if !pluginIDValid(id) {
		return "", errors.New("无效的插件 id")
	}
	if devLinkDir(id) != "" {
		return "", errors.New("本地开发目录绑定的插件不支持回滚，请直接修改源码")
	}
	cur := findPlugin(id)
	curVersion := "0.0.0"
	if cur != nil {
		curVersion = cur.Version
	} else if st, err := os.Stat(pluginDir(id)); err != nil || !st.IsDir() {
		return "", errors.New("插件未安装")
	} else if m, ok := readInstalledManifestDir(pluginDir(id)); ok {
		curVersion = m.Version
	}

	backups := listPluginBackups(id)
	var target *pluginBackup
	for i := range backups {
		if backups[i].Version != curVersion {
			target = &backups[i]
			break
		}
	}
	if target == nil {
		return "", errors.New("没有可回滚的历史版本（只有升级或覆盖安装时才会自动备份旧版本）")
	}

	// 备份当前版本，保证回滚可逆
	if cur != nil {
		if err := backupPluginVersion(id, curVersion); err != nil {
			return "", err
		}
	}

	dst := filepath.Join(pluginsDir, id)
	// 暂存目录放在插件目录之外（配置目录下）：既避免 fsnotify 把 .rollback-* 当作新插件，
	// 也避免 Windows 下 watcher 占用目录句柄导致 rename 失败。
	if err := os.MkdirAll(configDir(), 0o700); err != nil {
		return "", err
	}
	staging, err := os.MkdirTemp(filepath.Clean(configDir()), "plugin-rollback-")
	if err != nil {
		return "", err
	}
	staging = filepath.Clean(staging)
	_ = os.Remove(staging) // copyDir 需要创建目标目录
	if err := copyDir(target.Path, staging); err != nil {
		_ = os.RemoveAll(staging)
		return "", err
	}
	// 备份里的 .install.json 记录安装来源；回滚后保留来源，但市场来源的插件回滚到
	// 早先的内置版本时仍标记为 market，这样下次启动不会被内置同步逻辑自动升回去。
	if meta, ok := readInstallMeta(staging); ok {
		if pluginSource(id) == "market" && meta.Source != "market" {
			meta.Source = "market"
		}
		meta.Version = target.Version
		writeInstallMeta(staging, meta)
	}
	_ = os.RemoveAll(dst)
	if err := moveDirWithRetry(staging, dst); err != nil {
		_ = os.RemoveAll(staging)
		return "", err
	}
	_ = os.RemoveAll(target.Path) // 本次备份已切回，消费掉
	return target.Version, nil
}

// readInstalledManifestDir 读取某目录下的 plugin.json（不依赖内存中的插件列表）。
func readInstalledManifestDir(dir string) (PluginManifest, bool) {
	var m PluginManifest
	raw, err := os.ReadFile(filepath.Join(dir, "plugin.json"))
	if err != nil || json.Unmarshal(raw, &m) != nil {
		return m, false
	}
	return m, true
}

// handlePluginsRollback 回滚插件到上一历史版本（仅宿主 token / 管理页可调用）。
func handlePluginsRollback(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	version, err := rollbackPlugin(in.ID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	changed := reloadPlugins()
	syncPluginWindows(changed)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": in.ID, "version": version})
}
