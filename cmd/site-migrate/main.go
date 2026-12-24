// site-migrate 把旧版 SQLite 官网数据（site.db）迁移到 MySQL。
//
// 用法：
//
//	go run ./cmd/site-migrate -sqlite site-data/site.db \
//	  -mysql-dsn 'user:pass@tcp(127.0.0.1:3306)/kite_site?charset=utf8mb4'
//
// 迁移 users / installers / plugins / plugin_versions / audit_logs（会话不迁移，用户需重新登录）；
// 文件（installers/、plugins/、icons/、market-signing.key）不随数据库迁移，继续留在 -data 目录。
// 目标库必须为空（users / plugins / installers 均为空）或全新创建；启动时会自动建表。
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"

	"kite/internal/siteschema"
)

type tableSpec struct {
	name string
	cols []string
}

var tables = []tableSpec{
	{"users", []string{"id", "username", "email", "password_hash", "display_name", "role", "disabled", "created_at", "updated_at"}},
	{"installers", []string{"id", "version", "filename", "storage_name", "sha256", "size", "notes", "is_current", "downloads", "uploaded_by", "created_at"}},
	{"plugins", []string{"id", "owner_id", "name", "description", "homepage", "category", "created_at", "updated_at"}},
	{"plugin_versions", []string{"id", "plugin_id", "version", "status", "changelog", "manifest_json", "permissions_json", "min_app_version", "author", "description", "homepage", "category", "sha256", "size", "storage_name", "icon_storage", "icon_mime", "signature", "downloads", "submitted_by", "created_at", "reviewed_by", "reviewed_at", "review_note"}},
	{"audit_logs", []string{"id", "actor_id", "actor_name", "action", "target", "detail", "created_at"}},
}

func normMySQLDSN(dsn string) (string, error) {
	cfg, err := mysql.ParseDSN(strings.TrimSpace(dsn))
	if err != nil {
		return "", fmt.Errorf("MySQL 连接串无效：%w", err)
	}
	if cfg.DBName == "" {
		return "", errors.New("MySQL 连接串需包含数据库名（.../kite_site）")
	}
	if cfg.Params == nil {
		cfg.Params = map[string]string{}
	}
	if _, ok := cfg.Params["charset"]; !ok {
		cfg.Params["charset"] = "utf8mb4"
	}
	if _, ok := cfg.Params["collation"]; !ok && strings.EqualFold(cfg.Params["charset"], "utf8mb4") {
		cfg.Params["collation"] = "utf8mb4_unicode_ci"
	}
	cfg.ParseTime = false
	cfg.InterpolateParams = true
	cfg.MultiStatements = false
	return cfg.FormatDSN(), nil
}

func main() {
	sqlitePath := flag.String("sqlite", "site-data/site.db", "旧版 SQLite 数据库文件")
	dsn := flag.String("mysql-dsn", strings.TrimSpace(os.Getenv("KITE_SITE_MYSQL_DSN")), "目标 MySQL 连接串（也可用 KITE_SITE_MYSQL_DSN）")
	flag.Parse()

	if err := run(*sqlitePath, *dsn); err != nil {
		log.Fatalf("site-migrate: %v", err)
	}
}

func run(sqlitePath, dsn string) error {
	if _, err := os.Stat(sqlitePath); err != nil {
		return fmt.Errorf("读取 SQLite 文件失败：%w", err)
	}
	src, err := sql.Open("sqlite", "file:"+sqlitePath+"?mode=ro")
	if err != nil {
		return fmt.Errorf("打开 SQLite：%w", err)
	}
	defer src.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := src.PingContext(ctx); err != nil {
		return fmt.Errorf("读取 SQLite：%w", err)
	}

	norm, err := normMySQLDSN(dsn)
	if err != nil {
		return err
	}
	dst, err := sql.Open("mysql", norm)
	if err != nil {
		return fmt.Errorf("打开 MySQL：%w", err)
	}
	defer dst.Close()
	if err := dst.PingContext(ctx); err != nil {
		return fmt.Errorf("连接 MySQL 失败：%w", err)
	}
	// 自动建表
	for _, stmt := range siteschema.Statements {
		stmt = strings.TrimSpace(stmt)
		if stmt == "" {
			continue
		}
		if _, err := dst.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("初始化表结构失败：%w", err)
		}
	}

	// 目标库必须为空，避免重复导入或覆盖线上数据
	for _, t := range []string{"users", "plugins", "installers"} {
		var n int
		if err := dst.QueryRowContext(ctx, "SELECT COUNT(1) FROM "+t).Scan(&n); err != nil {
			return fmt.Errorf("检查目标表 %s：%w", t, err)
		}
		if n > 0 {
			return fmt.Errorf("目标 MySQL 的 %s 表已有 %d 行数据；请先迁移到空库（或清空目标表后重试）", t, n)
		}
	}

	// 确认 SQLite 源表存在
	existing := map[string]bool{}
	rows, err := src.QueryContext(ctx, "SELECT name FROM sqlite_master WHERE type='table'")
	if err != nil {
		return fmt.Errorf("读取 SQLite 表清单：%w", err)
	}
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil {
			existing[name] = true
		}
	}
	rows.Close()

	tx, err := dst.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	summary := make([]string, 0, len(tables))
	for _, spec := range tables {
		if !existing[spec.name] {
			summary = append(summary, spec.name+": 源库无此表，跳过")
			continue
		}
		n, err := copyTable(ctx, src, tx, spec)
		if err != nil {
			return fmt.Errorf("迁移 %s：%w", spec.name, err)
		}
		summary = append(summary, fmt.Sprintf("%s: %d 行", spec.name, n))
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交事务：%w", err)
	}
	for _, line := range summary {
		fmt.Println("  " + line)
	}
	fmt.Println("迁移完成。文件目录（installers/、plugins/、icons/、market-signing.key）请继续使用原来的 -data 目录。")
	return nil
}

func copyTable(ctx context.Context, src *sql.DB, tx *sql.Tx, spec tableSpec) (int, error) {
	cols := strings.Join(spec.cols, ", ")
	rows, err := src.QueryContext(ctx, "SELECT "+cols+" FROM "+spec.name+" ORDER BY rowid")
	if err != nil {
		// 没有 rowid 的表（如 WITHOUT ROWID）退回默认顺序
		rows, err = src.QueryContext(ctx, "SELECT "+cols+" FROM "+spec.name)
		if err != nil {
			return 0, err
		}
	}
	defer rows.Close()
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(spec.cols)), ",")
	insert := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", spec.name, cols, placeholders)
	n := 0
	for rows.Next() {
		vals := make([]any, len(spec.cols))
		ptrs := make([]any, len(spec.cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return n, err
		}
		for i, v := range vals {
			if b, ok := v.([]byte); ok {
				vals[i] = string(b)
			}
		}
		if _, err := tx.ExecContext(ctx, insert, vals...); err != nil {
			return n, fmt.Errorf("第 %d 行写入失败：%w", n+1, err)
		}
		n++
	}
	return n, rows.Err()
}
