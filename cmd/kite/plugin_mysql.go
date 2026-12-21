package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-sql-driver/mysql"
)

// MySQLResult 是一次 SQL 执行的结果。
type MySQLResult struct {
	Columns      []string `json:"columns"`
	Rows         [][]any  `json:"rows"`
	RowsAffected int64    `json:"rowsAffected"`
	LastInsertID int64    `json:"lastInsertId"`
	DurationMs   int64    `json:"durationMs"`
	Truncated    bool     `json:"truncated"`
}

type mysqlReq struct {
	ConnID   string `json:"connId"`
	Database string `json:"database"`
	Table    string `json:"table"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
	SQL      string `json:"sql"`
	Prompt   string `json:"prompt"`
	TLS      string `json:"tls"`
	// Model 是「大模型管理」里的模型 id（留空用默认模型），仅 /api/mysql/generate 使用。
	Model string `json:"model"`
}

func registerMySQLRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/mysql/conns", handleMySQLConns)
	mux.HandleFunc("/api/mysql/test", handleMySQLTest)
	mux.HandleFunc("/api/mysql/databases", handleMySQLDatabases)
	mux.HandleFunc("/api/mysql/tables", handleMySQLTables)
	mux.HandleFunc("/api/mysql/columns", handleMySQLColumns)
	mux.HandleFunc("/api/mysql/query", handleMySQLQuery)
	mux.HandleFunc("/api/mysql/generate", handleMySQLGenerate)
	mux.HandleFunc("/api/mysql/ddl", handleMySQLDDL)
}

func handleMySQLConns(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"conns": sanitizeMySQLConns(loadConfig().MySQLConns)})
	case http.MethodPost:
		var in MySQLConn
		if err := decodeBody(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if strings.TrimSpace(in.Name) == "" {
			writeErr(w, http.StatusBadRequest, errors.New("请填写连接名称"))
			return
		}
		in.Name = strings.TrimSpace(in.Name)
		in.Host = defaultStr(in.Host, "127.0.0.1")
		in.Port = defaultInt(in.Port, 3306)
		in.HasPassword = false
		var saved MySQLConn
		_, err := updateConfig(func(c *AppConfig) {
			if in.ID != "" {
				for i := range c.MySQLConns {
					if c.MySQLConns[i].ID == in.ID {
						// 密码留空表示保持已保存的密码不变
						if in.Password == "" {
							in.Password = c.MySQLConns[i].Password
						}
						c.MySQLConns[i] = in
						saved = in
						return
					}
				}
			}
			in.ID = newID()
			c.MySQLConns = append(c.MySQLConns, in)
			saved = in
		})
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		closeMySQLPool()
		writeJSON(w, http.StatusOK, map[string]any{"conn": sanitizeMySQLConn(saved)})
	case http.MethodDelete:
		id := r.URL.Query().Get("id")
		if _, err := updateConfig(func(c *AppConfig) {
			kept := make([]MySQLConn, 0, len(c.MySQLConns))
			for _, x := range c.MySQLConns {
				if x.ID != id {
					kept = append(kept, x)
				}
			}
			c.MySQLConns = kept
		}); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		closeMySQLPool()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		writeErr(w, http.StatusMethodNotAllowed, fmt.Errorf("不支持的请求方法 %s", r.Method))
	}
}

// resolveConn 优先按 connId 取已保存的连接，否则用请求里的临时连接信息。
func (req mysqlReq) resolveConn() (MySQLConn, error) {
	if req.ConnID != "" {
		for _, c := range loadConfig().MySQLConns {
			if c.ID == req.ConnID {
				return c, nil
			}
		}
		return MySQLConn{}, errors.New("找不到连接，请重新选择")
	}
	return MySQLConn{
		Host:     defaultStr(req.Host, "127.0.0.1"),
		Port:     defaultInt(req.Port, 3306),
		User:     req.User,
		Password: req.Password,
		Database: req.Database,
	}, nil
}

// resolveTestConn 解析“测试连接”的目标：表单里的新值优先；密码留空且指定了已保存连接时复用已保存密码。
func (req mysqlReq) resolveTestConn() (MySQLConn, error) {
	conn := MySQLConn{
		Host:     defaultStr(req.Host, "127.0.0.1"),
		Port:     defaultInt(req.Port, 3306),
		User:     req.User,
		Password: req.Password,
		Database: req.Database,
		TLS:      req.TLS,
	}
	if req.ConnID != "" {
		for _, c := range loadConfig().MySQLConns {
			if c.ID != req.ConnID {
				continue
			}
			if strings.TrimSpace(req.Host) == "" {
				conn.Host = c.Host
			}
			if req.Port == 0 {
				conn.Port = c.Port
			}
			if req.User == "" {
				conn.User = c.User
			}
			if req.Password == "" {
				conn.Password = c.Password
			}
			if req.TLS == "" {
				conn.TLS = c.TLS
			}
			break
		}
	}
	return conn, nil
}

func openMySQL(c MySQLConn, database string) (*sql.DB, error) {
	mc := mysql.NewConfig()
	mc.User = c.User
	mc.Passwd = c.Password
	mc.Net = "tcp"
	mc.Addr = net.JoinHostPort(defaultStr(c.Host, "127.0.0.1"), strconv.Itoa(defaultInt(c.Port, 3306)))
	mc.DBName = database
	mc.ParseTime = true
	mc.Timeout = 8 * time.Second
	mc.ReadTimeout = 30 * time.Second
	mc.WriteTimeout = 30 * time.Second
	mc.AllowNativePasswords = true
	if c.TLS != "" {
		mc.TLSConfig = c.TLS
	}

	db, err := sql.Open("mysql", mc.FormatDSN())
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func handleMySQLTest(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req mysqlReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	conn, err := req.resolveTestConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	db, err := openMySQL(conn, req.Database)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("连接失败: %w", err))
		return
	}
	_ = db.Close()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func handleMySQLDatabases(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req mysqlReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	db, err := openMySQLCached(conn, "")
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("连接失败: %w", err))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	rows, err := db.QueryContext(ctx, "SHOW DATABASES")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	defer rows.Close()
	dbs := make([]string, 0, 16)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err == nil {
			dbs = append(dbs, name)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"databases": dbs})
}

type mysqlTable struct {
	Name    string `json:"name"`
	Comment string `json:"comment"`
	Rows    int64  `json:"rows"`
}

func handleMySQLTables(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req mysqlReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Database == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少数据库名"))
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	db, err := openMySQLCached(conn, req.Database)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("连接失败: %w", err))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	rows, err := db.QueryContext(ctx,
		`SELECT TABLE_NAME, IFNULL(TABLE_COMMENT,''), IFNULL(TABLE_ROWS,0)
		 FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? ORDER BY TABLE_NAME`, req.Database)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	defer rows.Close()
	out := make([]mysqlTable, 0, 32)
	for rows.Next() {
		var t mysqlTable
		if err := rows.Scan(&t.Name, &t.Comment, &t.Rows); err == nil {
			out = append(out, t)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tables": out})
}

type mysqlColumn struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Nullable string `json:"nullable"`
	Key      string `json:"key"`
	Default  any    `json:"default"`
	Extra    string `json:"extra"`
	Comment  string `json:"comment"`
}

func handleMySQLColumns(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req mysqlReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Database == "" || req.Table == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少数据库名或表名"))
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	db, err := openMySQLCached(conn, req.Database)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("连接失败: %w", err))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	rows, err := db.QueryContext(ctx,
		`SELECT COLUMN_NAME, COLUMN_TYPE, IS_NULLABLE, IFNULL(COLUMN_KEY,''), COLUMN_DEFAULT, IFNULL(EXTRA,''), IFNULL(COLUMN_COMMENT,'')
		 FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? ORDER BY ORDINAL_POSITION`,
		req.Database, req.Table)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	defer rows.Close()
	out := make([]mysqlColumn, 0, 16)
	for rows.Next() {
		var c mysqlColumn
		var def any
		if err := rows.Scan(&c.Name, &c.Type, &c.Nullable, &c.Key, &def, &c.Extra, &c.Comment); err == nil {
			c.Default = normalizeSQLValue(def)
			out = append(out, c)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"columns": out})
}

func normalizeSQLValue(v any) any {
	switch x := v.(type) {
	case []byte:
		return string(x)
	case time.Time:
		return x.Format("2006-01-02 15:04:05")
	default:
		return x
	}
}

func handleMySQLQuery(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req mysqlReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	stmt := strings.TrimSpace(req.SQL)
	if stmt == "" {
		writeErr(w, http.StatusBadRequest, errors.New("SQL 不能为空"))
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	db, err := openMySQLCached(conn, req.Database)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("连接失败: %w", err))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	start := time.Now()
	res := MySQLResult{Columns: []string{}, Rows: [][]any{}}

	if isMySQLQueryStatement(stmt) {
		rows, err := db.QueryContext(ctx, stmt)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		res.Columns = cols
		for rows.Next() {
			if len(res.Rows) >= 500 {
				res.Truncated = true
				break
			}
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			row := make([]any, len(cols))
			for i, v := range vals {
				row[i] = normalizeSQLValue(v)
			}
			res.Rows = append(res.Rows, row)
		}
		if err := rows.Err(); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	} else {
		ret, err := db.ExecContext(ctx, stmt)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if n, err := ret.RowsAffected(); err == nil {
			res.RowsAffected = n
		}
		if id, err := ret.LastInsertId(); err == nil {
			res.LastInsertID = id
		}
	}
	res.DurationMs = time.Since(start).Milliseconds()
	writeJSON(w, http.StatusOK, res)
}

func isMySQLQueryStatement(stmt string) bool {
	up := strings.ToUpper(stmt)
	for _, kw := range []string{"SELECT", "SHOW", "DESC", "DESCRIBE", "EXPLAIN", "WITH", "TABLE", "VALUES", "CALL"} {
		if strings.HasPrefix(up, kw) {
			return true
		}
	}
	return false
}

func handleMySQLGenerate(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req mysqlReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(req.Prompt) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("请先用自然语言描述你想查什么"))
		return
	}
	if req.Database == "" {
		writeErr(w, http.StatusBadRequest, errors.New("请先在左侧选择一个数据库"))
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	db, err := openMySQLCached(conn, req.Database)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("连接失败: %w", err))
		return
	}
	schema, err := buildMySQLSchemaContext(db, req.Database, req.Table)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	profile, err := resolveLLMProfile(req.Model)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	sqlText, err := generateSQLText(profile, req.Database, schema, req.Prompt)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"sql": sqlText, "model": profile.Model, "profileName": profile.Name})
}

// buildMySQLSchemaContext 把库表结构整理成给大模型的文本上下文。
func buildMySQLSchemaContext(db *sql.DB, database, onlyTable string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	q := `SELECT TABLE_NAME, IFNULL(TABLE_COMMENT,'') FROM information_schema.TABLES WHERE TABLE_SCHEMA = ?`
	args := []any{database}
	if onlyTable != "" {
		q += " AND TABLE_NAME = ?"
		args = append(args, onlyTable)
	}
	q += " ORDER BY TABLE_NAME LIMIT 30"

	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return "", err
	}
	type tbl struct{ name, comment string }
	var tables []tbl
	for rows.Next() {
		var t tbl
		if err := rows.Scan(&t.name, &t.comment); err != nil {
			rows.Close()
			return "", err
		}
		tables = append(tables, t)
	}
	rows.Close()
	if len(tables) == 0 {
		return "", fmt.Errorf("数据库 %s 里没有表", database)
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "数据库 `%s`：\n", database)
	for _, t := range tables {
		if t.comment != "" {
			fmt.Fprintf(&sb, "表 `%s`（%s）：\n", t.name, t.comment)
		} else {
			fmt.Fprintf(&sb, "表 `%s`：\n", t.name)
		}
		crows, err := db.QueryContext(ctx,
			`SELECT COLUMN_NAME, COLUMN_TYPE, IFNULL(COLUMN_KEY,''), IFNULL(COLUMN_COMMENT,'')
			 FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? ORDER BY ORDINAL_POSITION`,
			database, t.name)
		if err != nil {
			continue
		}
		for crows.Next() {
			var name, typ, key, comment string
			if err := crows.Scan(&name, &typ, &key, &comment); err != nil {
				continue
			}
			fmt.Fprintf(&sb, "  - `%s` %s", name, typ)
			if key != "" {
				fmt.Fprintf(&sb, " [%s]", key)
			}
			if comment != "" {
				fmt.Fprintf(&sb, " -- %s", comment)
			}
			sb.WriteString("\n")
		}
		crows.Close()
	}
	return sb.String(), nil
}

func generateSQLText(profile LLMProfile, database, schema, prompt string) (string, error) {
	system := "你是资深 MySQL 工程师。请根据用户需求与给定的数据库结构，写出可直接执行的 MySQL 语句。\n" +
		"规则：\n" +
		"1. 只输出 SQL 本身：不要 markdown 代码块、不要解释。\n" +
		"2. 只使用结构里出现的库、表和字段。\n" +
		"3. 不写破坏性语句（DROP / TRUNCATE / 无 WHERE 的 DELETE / UPDATE）。\n" +
		"4. 标识符用反引号包裹。"
	user := "数据库：" + database + "\n\n结构：\n" + schema + "\n\n用户需求：" + prompt
	raw, err := chatCompletion(profile, []chatMessage{
		{Role: "system", Content: system},
		{Role: "user", Content: user},
	}, 0.1)
	if err != nil {
		return "", err
	}
	return cleanSQLResponse(raw), nil
}

// cleanSQLResponse 去掉模型可能输出的 markdown 代码块围栏。
func cleanSQLResponse(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if i := strings.Index(s, "\n"); i >= 0 {
			s = s[i+1:]
		}
		if i := strings.LastIndex(s, "```"); i >= 0 {
			s = s[:i]
		}
	}
	return strings.TrimSpace(s)
}

// ---------- 连接池复用 ----------

var (
	mysqlPoolMu sync.Mutex
	mysqlPool   = map[string]*sql.DB{}
)

// openMySQLCached 复用按 connId+database 建立的连接池；配置变更时由 closeMySQLPool 清理。
func openMySQLCached(c MySQLConn, database string) (*sql.DB, error) {
	if c.ID == "" {
		return openMySQL(c, database)
	}
	key := c.ID + "|" + database
	mysqlPoolMu.Lock()
	if db, ok := mysqlPool[key]; ok {
		mysqlPoolMu.Unlock()
		return db, nil
	}
	mysqlPoolMu.Unlock()

	db, err := openMySQL(c, database)
	if err != nil {
		return nil, err
	}
	mysqlPoolMu.Lock()
	defer mysqlPoolMu.Unlock()
	if old, ok := mysqlPool[key]; ok {
		_ = db.Close()
		return old, nil
	}
	mysqlPool[key] = db
	return db, nil
}

func closeMySQLPool() {
	mysqlPoolMu.Lock()
	defer mysqlPoolMu.Unlock()
	for k, db := range mysqlPool {
		_ = db.Close()
		delete(mysqlPool, k)
	}
}

func myQuoteIdent(s string) string {
	return "`" + strings.ReplaceAll(s, "`", "``") + "`"
}

// handleMySQLDDL 返回表的建表语句与索引信息。
func handleMySQLDDL(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req mysqlReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Database == "" || req.Table == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少数据库名或表名"))
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	db, err := openMySQLCached(conn, req.Database)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("连接失败: %w", err))
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	full := myQuoteIdent(req.Database) + "." + myQuoteIdent(req.Table)

	ddl := ""
	rows, err := db.QueryContext(ctx, "SHOW CREATE TABLE "+full)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	cols, _ := rows.Columns()
	if rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if rows.Scan(ptrs...) == nil && len(vals) > 1 {
			ddl = fmt.Sprint(normalizeSQLValue(vals[1]))
		}
	}
	rows.Close()

	indexes := []map[string]any{}
	irows, err := db.QueryContext(ctx, "SHOW INDEX FROM "+full)
	if err == nil {
		icols, _ := irows.Columns()
		for irows.Next() {
			vals := make([]any, len(icols))
			ptrs := make([]any, len(icols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if irows.Scan(ptrs...) != nil {
				continue
			}
			row := map[string]any{}
			for i, c := range icols {
				row[strings.ToLower(c)] = normalizeSQLValue(vals[i])
			}
			indexes = append(indexes, row)
		}
		irows.Close()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ddl": ddl, "indexes": indexes})
}
