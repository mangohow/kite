package main

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"

	_ "modernc.org/sqlite"
)

// 宿主数据库：独立 SQLite 文件（%APPDATA%/kite/kite.db），保存跨重启需要的
// 宿主级数据：定时任务定义与执行记录、命令使用频率、插件命令声明。
// 插件私有数据在各自独立的 SQLite 文件中（见 plugin_storage.go）。

var (
	hostDBMu sync.Mutex
	hostDB   *sql.DB
)

const hostDBSchema = `
CREATE TABLE IF NOT EXISTS plugin_schedules (
    plugin_id       TEXT NOT NULL,
    code            TEXT NOT NULL,
    cron            TEXT NOT NULL DEFAULT '',
    interval_ms     INTEGER NOT NULL DEFAULT 0,
    one_shot_at     INTEGER NOT NULL DEFAULT 0,
    payload         TEXT NOT NULL DEFAULT 'null',
    mode            TEXT NOT NULL DEFAULT 'both',
    enabled         INTEGER NOT NULL DEFAULT 1,
    last_run_at     INTEGER NOT NULL DEFAULT 0,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL,
    PRIMARY KEY (plugin_id, code)
);
CREATE TABLE IF NOT EXISTS plugin_schedule_runs (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    plugin_id     TEXT NOT NULL,
    code          TEXT NOT NULL,
    started_at    INTEGER NOT NULL,
    finished_at   INTEGER NOT NULL DEFAULT 0,
    status        TEXT NOT NULL,
    error_message TEXT NOT NULL DEFAULT '',
    duration_ms   INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_schedule_runs_plugin_code ON plugin_schedule_runs(plugin_id, code, started_at);
CREATE TABLE IF NOT EXISTS command_usage (
    namespace    TEXT PRIMARY KEY,
    usage_count  INTEGER NOT NULL DEFAULT 0,
    last_used_at INTEGER NOT NULL DEFAULT 0,
    alpha_key    TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS plugin_commands (
    plugin_id  TEXT NOT NULL,
    namespace  TEXT NOT NULL,
    label      TEXT NOT NULL,
    hint       TEXT NOT NULL DEFAULT '',
    keywords   TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    PRIMARY KEY (plugin_id, namespace)
);
CREATE TABLE IF NOT EXISTS agent_sessions (
    id                  TEXT PRIMARY KEY,
    plugin_id           TEXT NOT NULL,
    model               TEXT NOT NULL DEFAULT '',
    system_prompt       TEXT NOT NULL DEFAULT '',
    temperature         REAL NOT NULL DEFAULT 0.3,
    max_tokens          INTEGER NOT NULL DEFAULT 0,
    summary             TEXT NOT NULL DEFAULT '',
    summary_covered_seq INTEGER NOT NULL DEFAULT 0,
    compressed_count    INTEGER NOT NULL DEFAULT 0,
    created_at          INTEGER NOT NULL,
    updated_at          INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_agent_sessions_plugin ON agent_sessions(plugin_id);
CREATE TABLE IF NOT EXISTS agent_messages (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id   TEXT NOT NULL,
    seq          INTEGER NOT NULL,
    role         TEXT NOT NULL,
    content      TEXT NOT NULL DEFAULT '',
    tool_calls   TEXT NOT NULL DEFAULT '',
    tool_call_id TEXT NOT NULL DEFAULT '',
    name         TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL,
    UNIQUE(session_id, seq)
);
CREATE TABLE IF NOT EXISTS agent_runs (
    id          TEXT PRIMARY KEY,
    session_id  TEXT NOT NULL,
    plugin_id   TEXT NOT NULL,
    status      TEXT NOT NULL,
    error       TEXT NOT NULL DEFAULT '',
    started_at  INTEGER NOT NULL,
    finished_at INTEGER NOT NULL DEFAULT 0
);
`

// openSQLiteDB 以统一参数打开 SQLite 文件：单连接串行化写入，WAL + NORMAL
// 同步在保持崩溃安全的同时避免每次写入都做完整 fsync（Windows 上尤其明显）。
func openSQLiteDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA synchronous=NORMAL",
		"PRAGMA busy_timeout=5000",
	} {
		if _, err := db.Exec(pragma); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	return db, nil
}

// initHostDB 打开（并建表）宿主数据库。重复调用会关闭旧连接后重新打开，
// 便于测试在不同临时数据目录之间切换。
func initHostDB() error {
	hostDBMu.Lock()
	defer hostDBMu.Unlock()
	if hostDB != nil {
		_ = hostDB.Close()
		hostDB = nil
	}
	dir := configDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建数据目录失败：%w", err)
	}
	path := filepath.Join(dir, "kite.db")
	db, err := openSQLiteDB(path)
	if err != nil {
		return fmt.Errorf("打开宿主数据库失败：%w", err)
	}
	if _, err := db.Exec(hostDBSchema); err != nil {
		_ = db.Close()
		return fmt.Errorf("初始化宿主数据库失败：%w", err)
	}
	hostDB = db
	return nil
}

func ensureHostDB() (*sql.DB, error) {
	hostDBMu.Lock()
	db := hostDB
	hostDBMu.Unlock()
	if db != nil {
		return db, nil
	}
	if err := initHostDB(); err != nil {
		return nil, err
	}
	hostDBMu.Lock()
	defer hostDBMu.Unlock()
	if hostDB == nil {
		return nil, errors.New("宿主数据库未初始化")
	}
	return hostDB, nil
}

// closeHostDB 关闭宿主数据库连接（退出或测试清理）。
func closeHostDB() {
	hostDBMu.Lock()
	defer hostDBMu.Unlock()
	if hostDB != nil {
		if err := hostDB.Close(); err != nil {
			log.Printf("kite: close host db: %v", err)
		}
		hostDB = nil
	}
}
