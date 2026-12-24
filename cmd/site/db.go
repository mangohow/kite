package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

const siteSchema = `
CREATE TABLE IF NOT EXISTS users (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
    email         TEXT NOT NULL UNIQUE COLLATE NOCASE,
    password_hash TEXT NOT NULL,
    display_name  TEXT NOT NULL DEFAULT '',
    role          TEXT NOT NULL DEFAULT 'user' CHECK(role IN ('user','admin')),
    disabled      INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
    token_hash TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    user_agent TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id);
CREATE TABLE IF NOT EXISTS installers (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    version      TEXT NOT NULL UNIQUE,
    filename     TEXT NOT NULL,
    storage_name TEXT NOT NULL,
    sha256       TEXT NOT NULL,
    size         INTEGER NOT NULL,
    notes        TEXT NOT NULL DEFAULT '',
    is_current   INTEGER NOT NULL DEFAULT 0,
    downloads    INTEGER NOT NULL DEFAULT 0,
    uploaded_by  TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS plugins (
    id          TEXT PRIMARY KEY,
    owner_id    INTEGER NOT NULL REFERENCES users(id),
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    homepage    TEXT NOT NULL DEFAULT '',
    category    TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS plugin_versions (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    plugin_id       TEXT NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,
    version         TEXT NOT NULL,
    status          TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','approved','rejected','yanked')),
    changelog       TEXT NOT NULL DEFAULT '',
    manifest_json   TEXT NOT NULL,
    permissions_json TEXT NOT NULL DEFAULT '[]',
    min_app_version TEXT NOT NULL DEFAULT '',
    author          TEXT NOT NULL DEFAULT '',
    description     TEXT NOT NULL DEFAULT '',
    homepage        TEXT NOT NULL DEFAULT '',
    category        TEXT NOT NULL DEFAULT '',
    sha256          TEXT NOT NULL,
    size            INTEGER NOT NULL,
    storage_name    TEXT NOT NULL,
    icon_storage    TEXT NOT NULL DEFAULT '',
    icon_mime       TEXT NOT NULL DEFAULT '',
    signature       TEXT NOT NULL DEFAULT '',
    downloads       INTEGER NOT NULL DEFAULT 0,
    submitted_by    INTEGER NOT NULL REFERENCES users(id),
    created_at      INTEGER NOT NULL,
    reviewed_by     INTEGER REFERENCES users(id),
    reviewed_at     INTEGER NOT NULL DEFAULT 0,
    review_note     TEXT NOT NULL DEFAULT '',
    UNIQUE(plugin_id, version)
);
CREATE INDEX IF NOT EXISTS idx_versions_plugin ON plugin_versions(plugin_id);
CREATE INDEX IF NOT EXISTS idx_versions_status ON plugin_versions(status);
CREATE TABLE IF NOT EXISTS audit_logs (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    actor_id   INTEGER,
    actor_name TEXT NOT NULL DEFAULT '',
    action     TEXT NOT NULL,
    target     TEXT NOT NULL DEFAULT '',
    detail     TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);
`

func openSiteDB(dataDir string) (*sql.DB, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, "site.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA synchronous=NORMAL",
		"PRAGMA busy_timeout=5000",
		"PRAGMA foreign_keys=ON",
	} {
		if _, err := db.Exec(pragma); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("sqlite pragma %q: %w", pragma, err)
		}
	}
	if _, err := db.Exec(siteSchema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init schema: %w", err)
	}
	return db, nil
}

func nowUnix() int64 { return time.Now().Unix() }

// audit 记录一条管理员 / 用户关键操作日志（失败不影响主流程）。
func (s *Server) audit(actorID int64, actorName, action, target, detail string) {
	if s.db == nil {
		return
	}
	_, _ = s.db.Exec(
		`INSERT INTO audit_logs(actor_id, actor_name, action, target, detail, created_at) VALUES(?,?,?,?,?,?)`,
		actorID, actorName, action, target, detail, s.now().Unix(),
	)
}

// placeholders 生成 ?,?,? 占位符（简单辅助）。
func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	b := make([]byte, 0, n*2-1)
	for i := 0; i < n; i++ {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, '?')
	}
	return string(b)
}
