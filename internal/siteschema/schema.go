// Package siteschema 保存 Kite 官网后端（cmd/site）与迁移工具（cmd/site-migrate）共用的 MySQL 表结构。
package siteschema

import "strings"

const schemaSQL = `
CREATE TABLE IF NOT EXISTS users (
    id            BIGINT NOT NULL AUTO_INCREMENT,
    username      VARCHAR(64) NOT NULL,
    email         VARCHAR(200) NOT NULL,
    password_hash VARCHAR(255) NOT NULL,
    display_name  VARCHAR(100) NOT NULL DEFAULT '',
    role          VARCHAR(16) NOT NULL DEFAULT 'user',
    disabled      TINYINT NOT NULL DEFAULT 0,
    created_at    BIGINT NOT NULL,
    updated_at    BIGINT NOT NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uk_users_username (username),
    UNIQUE KEY uk_users_email (email)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS sessions (
    token_hash CHAR(64) NOT NULL,
    user_id    BIGINT NOT NULL,
    created_at BIGINT NOT NULL,
    expires_at BIGINT NOT NULL,
    user_agent VARCHAR(255) NOT NULL DEFAULT '',
    PRIMARY KEY (token_hash),
    KEY idx_sessions_user (user_id),
    KEY idx_sessions_expires (expires_at),
    CONSTRAINT fk_sessions_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS installers (
    id           BIGINT NOT NULL AUTO_INCREMENT,
    version      VARCHAR(64) NOT NULL,
    filename     VARCHAR(255) NOT NULL,
    storage_name VARCHAR(128) NOT NULL,
    sha256       CHAR(64) NOT NULL,
    size         BIGINT NOT NULL,
    notes        TEXT NOT NULL,
    is_current   TINYINT NOT NULL DEFAULT 0,
    downloads    BIGINT NOT NULL DEFAULT 0,
    uploaded_by  VARCHAR(100) NOT NULL DEFAULT '',
    created_at   BIGINT NOT NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uk_installers_version (version)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS plugins (
    id          VARCHAR(64) NOT NULL,
    owner_id    BIGINT NOT NULL,
    name        VARCHAR(200) NOT NULL,
    description TEXT NOT NULL,
    homepage    VARCHAR(500) NOT NULL DEFAULT '',
    category    VARCHAR(64) NOT NULL DEFAULT '',
    created_at  BIGINT NOT NULL,
    updated_at  BIGINT NOT NULL,
    PRIMARY KEY (id),
    KEY idx_plugins_owner (owner_id),
    CONSTRAINT fk_plugins_owner FOREIGN KEY (owner_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS plugin_versions (
    id               BIGINT NOT NULL AUTO_INCREMENT,
    plugin_id        VARCHAR(64) NOT NULL,
    version          VARCHAR(64) NOT NULL,
    status           VARCHAR(16) NOT NULL DEFAULT 'pending',
    changelog        TEXT NOT NULL,
    manifest_json    LONGTEXT NOT NULL,
    permissions_json TEXT NOT NULL,
    min_app_version  VARCHAR(64) NOT NULL DEFAULT '',
    author           VARCHAR(100) NOT NULL DEFAULT '',
    description      TEXT NOT NULL,
    homepage         VARCHAR(500) NOT NULL DEFAULT '',
    category         VARCHAR(64) NOT NULL DEFAULT '',
    sha256           CHAR(64) NOT NULL,
    size             BIGINT NOT NULL,
    storage_name     VARCHAR(128) NOT NULL,
    icon_storage     VARCHAR(128) NOT NULL DEFAULT '',
    icon_mime        VARCHAR(64) NOT NULL DEFAULT '',
    signature        VARCHAR(512) NOT NULL DEFAULT '',
    downloads        BIGINT NOT NULL DEFAULT 0,
    submitted_by     BIGINT NOT NULL,
    created_at       BIGINT NOT NULL,
    reviewed_by      BIGINT NULL,
    reviewed_at      BIGINT NOT NULL DEFAULT 0,
    review_note      VARCHAR(1000) NOT NULL DEFAULT '',
    PRIMARY KEY (id),
    UNIQUE KEY uk_plugin_version (plugin_id, version),
    KEY idx_versions_status (status),
    KEY idx_versions_created (created_at),
    CONSTRAINT fk_versions_plugin FOREIGN KEY (plugin_id) REFERENCES plugins(id) ON DELETE CASCADE,
    CONSTRAINT fk_versions_submitter FOREIGN KEY (submitted_by) REFERENCES users(id),
    CONSTRAINT fk_versions_reviewer FOREIGN KEY (reviewed_by) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE TABLE IF NOT EXISTS audit_logs (
    id         BIGINT NOT NULL AUTO_INCREMENT,
    actor_id   BIGINT NULL,
    actor_name VARCHAR(100) NOT NULL DEFAULT '',
    action     VARCHAR(64) NOT NULL,
    target     VARCHAR(255) NOT NULL DEFAULT '',
    detail     TEXT NOT NULL,
    created_at BIGINT NOT NULL,
    PRIMARY KEY (id),
    KEY idx_audit_created (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
`

// Statements 是逐条执行的建表语句（不依赖 multiStatements）。
var Statements = strings.Split(schemaSQL, ";\n")
