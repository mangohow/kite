package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ---------- 插件私有数据存储（每插件独立 SQLite） ----------
//
// 目录约定（Kite 数据根下沿用 plugin-data/<id>/，与 kv.json / settings.json 并列）：
//
//	plugin-data/<id>/
//	  data/      长期数据（data.db 以及 dataFs 读写的用户文件）
//	  tmp/       临时数据，宿主启动时清空
//	  cache/     可重建缓存，不自动清空
//
// 每插件一个 SQLite 文件 data/data.db，内含 kv_store / documents 两张表；
// 插件页面不能直接触碰路径或 SQL，所有读写经宿主桥接接口完成并做权限裁剪。

var (
	pluginDBMu sync.Mutex
	pluginDBs  = map[string]*sql.DB{}

	storageMu sync.Mutex // 串行化文档 CAS / 文件写入等多步操作
)

const pluginDBSchema = `
CREATE TABLE IF NOT EXISTS kv_store (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS documents (
    id         TEXT PRIMARY KEY,
    rev        TEXT NOT NULL,
    body       TEXT NOT NULL,
    updated_at INTEGER NOT NULL
);
`

var reservedStorageFiles = map[string]bool{
	"data.db": true, "data.db-wal": true, "data.db-shm": true, "data.db-journal": true,
}

func pluginDataRoot(id string) string {
	return filepath.Join(configDir(), "plugin-data", id)
}

// pluginStorageDirs 返回并确保 data / tmp / cache 三个目录存在。
func pluginStorageDirs(id string) (dataDir, tmpDir, cacheDir string) {
	base := pluginDataRoot(id)
	dataDir = filepath.Join(base, "data")
	tmpDir = filepath.Join(base, "tmp")
	cacheDir = filepath.Join(base, "cache")
	for _, d := range []string{dataDir, tmpDir, cacheDir} {
		_ = os.MkdirAll(d, 0o700)
	}
	return
}

func pluginDBPath(id string) string {
	dataDir, _, _ := pluginStorageDirs(id)
	return filepath.Join(dataDir, "data.db")
}

// pluginStorageDB 返回插件独立 SQLite 连接（懒打开并建表）。
func pluginStorageDB(id string) (*sql.DB, error) {
	if !pluginIDValid(id) {
		return nil, errors.New("无效的插件 id")
	}
	pluginDBMu.Lock()
	if db := pluginDBs[id]; db != nil {
		pluginDBMu.Unlock()
		return db, nil
	}
	pluginDBMu.Unlock()

	dataDir, _, _ := pluginStorageDirs(id)
	db, err := openSQLiteDB(filepath.Join(dataDir, "data.db"))
	if err != nil {
		return nil, fmt.Errorf("打开插件数据库失败：%w", err)
	}
	if _, err := db.Exec(pluginDBSchema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("初始化插件数据库失败：%w", err)
	}

	pluginDBMu.Lock()
	if old := pluginDBs[id]; old != nil {
		pluginDBMu.Unlock()
		_ = db.Close()
		return old, nil
	}
	pluginDBs[id] = db
	pluginDBMu.Unlock()
	return db, nil
}

func closePluginDB(id string) {
	pluginDBMu.Lock()
	db := pluginDBs[id]
	delete(pluginDBs, id)
	pluginDBMu.Unlock()
	if db != nil {
		_ = db.Close()
	}
}

func closeAllPluginDBs() {
	pluginDBMu.Lock()
	all := pluginDBs
	pluginDBs = map[string]*sql.DB{}
	pluginDBMu.Unlock()
	for _, db := range all {
		_ = db.Close()
	}
}

// removePluginStorageDir 删除插件全部私有数据（卸载时用户选择「清除数据」）。
func removePluginStorageDir(id string) error {
	if !pluginIDValid(id) {
		return errors.New("无效的插件 id")
	}
	closePluginDB(id)
	return os.RemoveAll(pluginDataRoot(id))
}

// safeJoin 把插件传来的相对逻辑路径拼到 base 下并防止路径穿越。
func safeJoin(base, rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" || strings.ContainsRune(rel, 0) {
		return "", errors.New("路径不能为空")
	}
	cleaned := filepath.Clean(rel)
	if filepath.IsAbs(cleaned) || filepath.VolumeName(cleaned) != "" || strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, `\`) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) {
		return "", errors.New("不允许绝对路径")
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, `..\`) {
		return "", errors.New("路径不能包含 ..")
	}
	if strings.Contains(cleaned, ":") {
		return "", errors.New("路径包含非法字符")
	}
	base = filepath.Clean(base)
	full := filepath.Join(base, cleaned)
	relBack, err := filepath.Rel(base, full)
	if err != nil || relBack == ".." || strings.HasPrefix(relBack, ".."+string(filepath.Separator)) || filepath.IsAbs(relBack) {
		return "", errors.New("路径越界")
	}
	return full, nil
}

// cleanupPluginTmpDirs 在宿主启动时清空所有插件的 tmp/ 目录。
func cleanupPluginTmpDirs() {
	root := filepath.Join(configDir(), "plugin-data")
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !pluginIDValid(e.Name()) {
			continue
		}
		tmp := filepath.Join(root, e.Name(), "tmp")
		if st, err := os.Stat(tmp); err == nil && st.IsDir() {
			if children, err := os.ReadDir(tmp); err == nil {
				for _, c := range children {
					_ = os.RemoveAll(filepath.Join(tmp, c.Name()))
				}
			}
		}
	}
}

// initStorageSubsystem 在宿主启动时调用：打开宿主数据库并清空插件临时目录。
func initStorageSubsystem() {
	if err := initHostDB(); err != nil {
		log.Printf("kite: %v", err)
	}
	cleanupPluginTmpDirs()
}

// cleanupPluginRuntime 在禁用 / 卸载插件时清理调度器与命令注册（不含持久化数据目录）。
func cleanupPluginRuntime(id string) {
	removeSchedulesForPlugin(id)
	removePluginCommandsForPlugin(id)
}

func registerStorageRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/storage/kv", handleStorageKV)
	mux.HandleFunc("/api/storage/doc", handleStorageDocGet)
	mux.HandleFunc("/api/storage/doc/put", handleStorageDocPut)
	mux.HandleFunc("/api/storage/doc/remove", handleStorageDocRemove)
	mux.HandleFunc("/api/storage/fs/read", handleStorageFSRead)
	mux.HandleFunc("/api/storage/fs/write", handleStorageFSWrite)
	mux.HandleFunc("/api/storage/fs/remove", handleStorageFSRemove)
	mux.HandleFunc("/api/storage/fs/list", handleStorageFSList)
	mux.HandleFunc("/api/storage/path", handleStoragePath)
}

// storageOwner 存储接口只接受插件 token（宿主 token 不归属任何插件）。
func storageOwner(r *http.Request) (string, error) {
	owner, err := pluginOwner(r)
	if err != nil {
		return "", err
	}
	if owner == "" {
		return "", errors.New("存储接口仅限插件调用")
	}
	if !pluginIDValid(owner) {
		return "", errors.New("无效的插件归属")
	}
	return owner, nil
}

func validKVKey(key string) error {
	key = strings.TrimSpace(key)
	if key == "" || len(key) > 200 || strings.ContainsAny(key, "\x00\r\n") {
		return errors.New("无效的 key（长度 1–200，不含控制字符）")
	}
	return nil
}

// handleStorageKV：GET ?key= 读取，PUT/POST {value} 写入，DELETE ?key= 删除；无 key 时 GET 列出全部 key。
func handleStorageKV(w http.ResponseWriter, r *http.Request) {
	owner, err := storageOwner(r)
	if err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	db, err := pluginStorageDB(owner)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	key := r.URL.Query().Get("key")
	if r.Method == http.MethodGet && key == "" {
		rows, err := db.Query("SELECT key FROM kv_store ORDER BY key")
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		defer rows.Close()
		keys := []string{}
		for rows.Next() {
			var k string
			if err := rows.Scan(&k); err == nil {
				keys = append(keys, k)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
		return
	}
	if err := validKVKey(key); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	now := time.Now().UnixMilli()
	switch r.Method {
	case http.MethodGet:
		var raw string
		err := db.QueryRow("SELECT value FROM kv_store WHERE key = ?", key).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			writeJSON(w, http.StatusOK, map[string]any{"exists": false, "value": nil})
			return
		}
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"exists": true, "value": json.RawMessage(raw)})
	case http.MethodPost, http.MethodPut:
		var in struct {
			Value json.RawMessage `json:"value"`
		}
		if err := decodeBody(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if len(in.Value) == 0 {
			writeErr(w, http.StatusBadRequest, errors.New("缺少 value 字段"))
			return
		}
		if len(in.Value) > 1<<20 {
			writeErr(w, http.StatusBadRequest, errors.New("value 过大（上限 1 MB）"))
			return
		}
		storageMu.Lock()
		_, err := db.Exec(`INSERT INTO kv_store(key, value, updated_at) VALUES(?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, key, string(in.Value), now)
		storageMu.Unlock()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case http.MethodDelete:
		storageMu.Lock()
		_, err := db.Exec("DELETE FROM kv_store WHERE key = ?", key)
		storageMu.Unlock()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeErr(w, http.StatusMethodNotAllowed, errors.New("不支持的请求方法"))
	}
}

func validDocID(id string) error {
	if id == "" || len(id) > 200 || strings.ContainsAny(id, "\x00\r\n") {
		return errors.New("无效的文档 _id（长度 1–200，不含控制字符）")
	}
	return nil
}

// handleStorageDocGet：GET ?id=，返回带 _id / _rev 的文档；不存在返回 404。
func handleStorageDocGet(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	owner, err := storageOwner(r)
	if err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	id := r.URL.Query().Get("id")
	if err := validDocID(id); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	db, err := pluginStorageDB(owner)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	var rev, body string
	err = db.QueryRow("SELECT rev, body FROM documents WHERE id = ?", id).Scan(&rev, &body)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, errors.New("文档不存在"))
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	doc := map[string]any{}
	if err := json.Unmarshal([]byte(body), &doc); err != nil || doc == nil {
		doc = map[string]any{}
	}
	doc["_id"] = id
	doc["_rev"] = rev
	writeJSON(w, http.StatusOK, doc)
}

func writeDocConflict(w http.ResponseWriter, id, rev, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusConflict)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": msg, "conflict": true, "id": id, "rev": rev})
}

// handleStorageDocPut：乐观并发写入（CAS）。请求体为带 _id 的 JSON 对象；
// 已存在的文档必须提供与当前相同的 _rev，否则 409；成功后返回新 _rev。
func handleStorageDocPut(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, err := storageOwner(r)
	if err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 4<<20+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if len(raw) > 4<<20 {
		writeErr(w, http.StatusBadRequest, errors.New("文档过大（上限 4 MB）"))
		return
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		writeErr(w, http.StatusBadRequest, errors.New("文档必须是 JSON 对象"))
		return
	}
	var id, reqRev string
	if v, ok := obj["_id"]; ok {
		if err := json.Unmarshal(v, &id); err != nil {
			writeErr(w, http.StatusBadRequest, errors.New("_id 必须是字符串"))
			return
		}
	}
	if v, ok := obj["_rev"]; ok && string(v) != "null" {
		if err := json.Unmarshal(v, &reqRev); err != nil {
			writeErr(w, http.StatusBadRequest, errors.New("_rev 必须是字符串"))
			return
		}
	}
	if err := validDocID(id); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	delete(obj, "_id")
	delete(obj, "_rev")
	bodyJSON, err := json.Marshal(obj)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	db, err := pluginStorageDB(owner)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	now := time.Now().UnixMilli()
	storageMu.Lock()
	defer storageMu.Unlock()
	tx, err := db.Begin()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	defer func() { _ = tx.Rollback() }()
	var curRev string
	err = tx.QueryRow("SELECT rev FROM documents WHERE id = ?", id).Scan(&curRev)
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	newRev := randomHex(12)
	if exists {
		if reqRev == "" {
			_ = tx.Rollback()
			writeDocConflict(w, id, curRev, "文档已存在，更新时必须提供当前 _rev")
			return
		}
		if reqRev != curRev {
			_ = tx.Rollback()
			writeDocConflict(w, id, curRev, "文档版本冲突（_rev 不匹配），请重新获取后重试")
			return
		}
		res, err := tx.Exec("UPDATE documents SET rev = ?, body = ?, updated_at = ? WHERE id = ? AND rev = ?", newRev, string(bodyJSON), now, id, curRev)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			_ = tx.Rollback()
			writeDocConflict(w, id, curRev, "文档并发冲突，请重试")
			return
		}
		if err := tx.Commit(); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id, "rev": newRev})
		return
	}
	if reqRev != "" {
		_ = tx.Rollback()
		writeDocConflict(w, id, "", "文档不存在或已被删除，不能带 _rev 新建")
		return
	}
	if _, err := tx.Exec("INSERT INTO documents(id, rev, body, updated_at) VALUES(?, ?, ?, ?)", id, newRev, string(bodyJSON), now); err != nil {
		_ = tx.Rollback()
		// 唯一键冲突（其他连接抢先创建）也按版本冲突处理
		if strings.Contains(strings.ToLower(err.Error()), "unique") || strings.Contains(strings.ToLower(err.Error()), "constraint") {
			writeDocConflict(w, id, "", "文档已被创建，请重新获取后重试")
			return
		}
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := tx.Commit(); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id, "rev": newRev})
}

// handleStorageDocRemove：{_id, _rev}（也兼容 id / rev），必须提供匹配 _rev。
func handleStorageDocRemove(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, err := storageOwner(r)
	if err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	var in struct {
		ID   string `json:"_id"`
		Rev  string `json:"_rev"`
		ID2  string `json:"id"`
		Rev2 string `json:"rev"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	id, rev := in.ID, in.Rev
	if id == "" {
		id = in.ID2
	}
	if rev == "" {
		rev = in.Rev2
	}
	if err := validDocID(id); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if rev == "" {
		writeErr(w, http.StatusBadRequest, errors.New("删除文档必须提供 _rev"))
		return
	}
	db, err := pluginStorageDB(owner)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	storageMu.Lock()
	defer storageMu.Unlock()
	var curRev string
	err = db.QueryRow("SELECT rev FROM documents WHERE id = ?", id).Scan(&curRev)
	if errors.Is(err, sql.ErrNoRows) {
		writeDocConflict(w, id, "", "文档不存在或已被删除")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if curRev != rev {
		writeDocConflict(w, id, curRev, "文档版本冲突（_rev 不匹配），请重新获取后重试")
		return
	}
	res, err := db.Exec("DELETE FROM documents WHERE id = ? AND rev = ?", id, rev)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		writeDocConflict(w, id, curRev, "文档并发冲突，请重试")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
}

func storageFSPath(owner, rel string) (string, error) {
	dataDir, _, _ := pluginStorageDirs(owner)
	full, err := safeJoin(dataDir, rel)
	if err != nil {
		return "", err
	}
	base := filepath.Base(full)
	if reservedStorageFiles[base] && filepath.Dir(full) == dataDir {
		return "", errors.New("该文件名被插件数据库保留")
	}
	return full, nil
}

func handleStorageFSRead(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	owner, err := storageOwner(r)
	if err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	full, err := storageFSPath(owner, r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	info, err := os.Stat(full)
	if err != nil {
		if os.IsNotExist(err) {
			writeErr(w, http.StatusNotFound, errors.New("文件不存在"))
			return
		}
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if info.IsDir() {
		writeErr(w, http.StatusBadRequest, errors.New("不能把目录当文件读取"))
		return
	}
	if info.Size() > 8<<20 {
		writeErr(w, http.StatusBadRequest, errors.New("文件过大（读取上限 8 MB）"))
		return
	}
	b, err := os.ReadFile(full)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"content": string(b)})
}

func handleStorageFSWrite(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, err := storageOwner(r)
	if err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	var in struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if len(in.Content) > 8<<20 {
		writeErr(w, http.StatusBadRequest, errors.New("文件过大（写入上限 8 MB）"))
		return
	}
	full, err := storageFSPath(owner, in.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	storageMu.Lock()
	defer storageMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	tmp := full + ".tmp-" + randomHex(4)
	if err := os.WriteFile(tmp, []byte(in.Content), 0o600); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := os.Rename(tmp, full); err != nil {
		_ = os.Remove(tmp)
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func handleStorageFSRemove(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, err := storageOwner(r)
	if err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	var in struct {
		Path string `json:"path"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	full, err := storageFSPath(owner, in.Path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	dataDir, _, _ := pluginStorageDirs(owner)
	if filepath.Clean(full) == filepath.Clean(dataDir) {
		writeErr(w, http.StatusBadRequest, errors.New("不能删除 data 根目录"))
		return
	}
	if err := os.RemoveAll(full); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func handleStorageFSList(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	owner, err := storageOwner(r)
	if err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	dataDir, _, _ := pluginStorageDirs(owner)
	rel := r.URL.Query().Get("path")
	full := dataDir
	if strings.TrimSpace(rel) != "" && rel != "." {
		full, err = storageFSPath(owner, rel)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	entries, err := os.ReadDir(full)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	type item struct {
		Name  string `json:"name"`
		IsDir bool   `json:"isDir"`
		Size  int64  `json:"size"`
	}
	out := make([]item, 0, len(entries))
	for _, e := range entries {
		info, _ := e.Info()
		if info == nil {
			continue
		}
		out = append(out, item{Name: e.Name(), IsDir: e.IsDir(), Size: info.Size()})
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": out})
}

// handleStoragePath：GET ?kind=tmp|cache&name=... 返回经过 safeJoin 的安全路径。
func handleStoragePath(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	owner, err := storageOwner(r)
	if err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	_, tmpDir, cacheDir := pluginStorageDirs(owner)
	base := tmpDir
	switch r.URL.Query().Get("kind") {
	case "tmp", "":
		base = tmpDir
	case "cache":
		base = cacheDir
	default:
		writeErr(w, http.StatusBadRequest, errors.New("kind 只能是 tmp 或 cache"))
		return
	}
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		name = "."
	}
	full, err := safeJoin(base, name)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": full})
}
