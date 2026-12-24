package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"kite/internal/siteschema"
)

// 官网后端数据存储：MySQL（InnoDB / utf8mb4）。
// DSN 通过 -mysql-dsn 或 KITE_SITE_MYSQL_DSN 提供，例如：
//
//	user:pass@tcp(127.0.0.1:3306)/kite_site?charset=utf8mb4&collation=utf8mb4_unicode_ci&parseTime=false
//
// 启动时自动建表（CREATE TABLE IF NOT EXISTS），重复启动幂等；不自动创建数据库与账号，详见 README。
// 文件类数据（安装包、插件 zip、图标、市场签名私钥）仍保存在 -data 指定的数据目录。

// normalizeSiteDSN 补全 MySQL DSN 的默认参数（utf8mb4、解析时间关闭、客户端插值）并校验格式。
func normalizeSiteDSN(dsn string) (string, error) {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return "", errors.New("未配置 MySQL 连接串：请通过 -mysql-dsn 或环境变量 KITE_SITE_MYSQL_DSN 指定（如 user:pass@tcp(127.0.0.1:3306)/kite_site）")
	}
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		return "", fmt.Errorf("MySQL 连接串格式无效：%w", err)
	}
	if cfg.DBName == "" {
		return "", errors.New("MySQL 连接串需要包含数据库名（如 /kite_site）")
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
	// 会话令牌 / 各种 Unix 秒均以整数处理，不需要驱动解析 time.Time。
	cfg.ParseTime = false
	cfg.InterpolateParams = true
	cfg.MultiStatements = false
	if cfg.Timeout == 0 {
		cfg.Timeout = 5 * time.Second
	}
	return cfg.FormatDSN(), nil
}

func openSiteDB(dsn string) (*sql.DB, error) {
	norm, err := normalizeSiteDSN(dsn)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("mysql", norm)
	if err != nil {
		return nil, fmt.Errorf("open mysql: %w", err)
	}
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(8)
	db.SetConnMaxLifetime(30 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("连接 MySQL 失败：%w", err)
	}
	for _, stmt := range siteschema.Statements {
		stmt = strings.TrimSpace(stmt)
		if stmt == "" {
			continue
		}
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("初始化 MySQL 表结构失败：%w", err)
		}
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
