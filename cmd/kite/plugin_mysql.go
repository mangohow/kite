package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-sql-driver/mysql"
)

// MySQLResult 是一次 SQL 执行的结果。
type MySQLResult struct {
	// Statement 是该结果对应的 SQL 语句（仅多语句响应里有意义）。
	Statement    string   `json:"statement,omitempty"`
	Columns      []string `json:"columns"`
	Rows         [][]any  `json:"rows"`
	RowsAffected int64    `json:"rowsAffected"`
	LastInsertID int64    `json:"lastInsertId"`
	DurationMs   int64    `json:"durationMs"`
	Truncated    bool     `json:"truncated"`
	HasMore      bool     `json:"hasMore,omitempty"`
	Error        string   `json:"error,omitempty"`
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
	// SSH 隧道参数（可选）：测试连接 / 保存连接时随表单提交。
	SSHHost     string `json:"sshHost"`
	SSHPort     int    `json:"sshPort"`
	SSHUser     string `json:"sshUser"`
	SSHPassword string `json:"sshPassword"`
	SSHKeyPath  string `json:"sshKeyPath"`
	// Model 是「大模型管理」里的模型 id（留空用默认模型），仅 /api/mysql/generate 使用。
	Model string `json:"model"`
	// 以下用于 /api/mysql/query：
	QueryID   string `json:"queryId"`   // 客户端生成的查询 id，可供 /api/mysql/cancel 取消
	TimeoutMs int    `json:"timeoutMs"` // 查询超时（毫秒），默认 60s，范围 1s–10min
	MaxRows   int    `json:"maxRows"`   // 最多返回行数，默认 200，上限 5000
	ReadOnly  bool   `json:"readOnly"`  // 只读模式：拒绝任何写语句
	// TableType 是 /api/mysql/ddl 的对象类型：table（默认）| view | procedure | function | trigger | event。
	TableType string `json:"tableType"`
	// Action / Stream / Error / SQL 用于 /api/mysql/generate 的 AI 动作与流式输出：
	// action = generate（默认）| explain | optimize | fix。
	Action string `json:"action"`
	Stream bool   `json:"stream"`
	Error  string `json:"error"`
}

func registerMySQLRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/mysql/conns", handleMySQLConns)
	mux.HandleFunc("/api/mysql/test", handleMySQLTest)
	mux.HandleFunc("/api/mysql/databases", handleMySQLDatabases)
	mux.HandleFunc("/api/mysql/tables", handleMySQLTables)
	mux.HandleFunc("/api/mysql/columns", handleMySQLColumns)
	mux.HandleFunc("/api/mysql/query", handleMySQLQuery)
	mux.HandleFunc("/api/mysql/cancel", handleMySQLCancel)
	mux.HandleFunc("/api/mysql/generate", handleMySQLGenerate)
	mux.HandleFunc("/api/mysql/ddl", handleMySQLDDL)
	registerMySQLExtRoutes(mux)
}

// normalizeMySQLConn 整理连接配置的空白与默认值。
func normalizeMySQLConn(in MySQLConn) MySQLConn {
	in.Name = strings.TrimSpace(in.Name)
	in.Host = strings.TrimSpace(defaultStr(in.Host, "127.0.0.1"))
	in.Port = defaultInt(in.Port, 3306)
	in.User = strings.TrimSpace(in.User)
	in.Database = strings.TrimSpace(in.Database)
	in.TLS = strings.TrimSpace(in.TLS)
	in.SSHHost = strings.TrimSpace(in.SSHHost)
	in.SSHUser = strings.TrimSpace(in.SSHUser)
	in.SSHKeyPath = strings.TrimSpace(in.SSHKeyPath)
	if in.SSHHost != "" {
		in.SSHPort = defaultInt(in.SSHPort, 22)
	} else {
		in.SSHPort = 0
		in.SSHUser = ""
		in.SSHPassword = ""
		in.SSHKeyPath = ""
	}
	return in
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
		in = normalizeMySQLConn(in)
		in.HasPassword = false
		in.HasSSHPassword = false
		var saved MySQLConn
		_, err := updateConfig(func(c *AppConfig) {
			if in.ID != "" {
				for i := range c.MySQLConns {
					if c.MySQLConns[i].ID == in.ID {
						// 密码留空表示保持已保存的密码不变
						if in.Password == "" {
							in.Password = c.MySQLConns[i].Password
						}
						if in.SSHPassword == "" && in.SSHHost != "" && in.SSHHost == c.MySQLConns[i].SSHHost {
							in.SSHPassword = c.MySQLConns[i].SSHPassword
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
		Host:        defaultStr(req.Host, "127.0.0.1"),
		Port:        defaultInt(req.Port, 3306),
		User:        req.User,
		Password:    req.Password,
		Database:    req.Database,
		TLS:         req.TLS,
		SSHHost:     req.SSHHost,
		SSHPort:     defaultInt(req.SSHPort, 22),
		SSHUser:     req.SSHUser,
		SSHPassword: req.SSHPassword,
		SSHKeyPath:  req.SSHKeyPath,
	}
	conn = normalizeMySQLConn(conn)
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
			if strings.TrimSpace(req.SSHHost) != "" && strings.TrimSpace(req.SSHHost) == c.SSHHost {
				if conn.SSHPort == 22 && req.SSHPort == 0 {
					conn.SSHPort = defaultInt(c.SSHPort, 22)
				}
				if conn.SSHUser == "" {
					conn.SSHUser = c.SSHUser
				}
				if conn.SSHPassword == "" {
					conn.SSHPassword = c.SSHPassword
				}
				if conn.SSHKeyPath == "" {
					conn.SSHKeyPath = c.SSHKeyPath
				}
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
	if strings.TrimSpace(c.SSHHost) != "" {
		// 通过 SSH 隧道拨号到 MySQL
		mc.Net = registerMySQLSSHDialer(c)
	}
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

	connector, err := mysql.NewConnector(mc)
	if err != nil {
		return nil, err
	}
	db := sql.OpenDB(connector)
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
	Name    string  `json:"name"`
	Comment string  `json:"comment"`
	Rows    int64   `json:"rows"`
	Type    string  `json:"type,omitempty"`   // table | view
	SizeMB  float64 `json:"sizeMb,omitempty"` // 数据 + 索引占用（MB）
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
		`SELECT TABLE_NAME, IFNULL(TABLE_COMMENT,''), IFNULL(TABLE_ROWS,0), TABLE_TYPE,
		        ROUND((IFNULL(DATA_LENGTH,0)+IFNULL(INDEX_LENGTH,0))/1048576, 3)
		 FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? ORDER BY TABLE_NAME`, req.Database)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	defer rows.Close()
	out := make([]mysqlTable, 0, 32)
	for rows.Next() {
		var t mysqlTable
		var typ string
		if err := rows.Scan(&t.Name, &t.Comment, &t.Rows, &typ, &t.SizeMB); err == nil {
			if strings.Contains(strings.ToUpper(typ), "VIEW") {
				t.Type = "view"
			} else {
				t.Type = "table"
			}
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

// ---------- 查询执行：多语句 / 分页 / 取消 / 超时 / 只读 ----------

var (
	mysqlQueryMu sync.Mutex
	mysqlQueries = map[string]context.CancelFunc{}
)

func registerMySQLQuery(id string, cancel context.CancelFunc) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	mysqlQueryMu.Lock()
	mysqlQueries[id] = cancel
	mysqlQueryMu.Unlock()
}

func unregisterMySQLQuery(id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	mysqlQueryMu.Lock()
	delete(mysqlQueries, id)
	mysqlQueryMu.Unlock()
}

func cancelMySQLQuery(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	mysqlQueryMu.Lock()
	cancel, ok := mysqlQueries[id]
	mysqlQueryMu.Unlock()
	if ok && cancel != nil {
		cancel()
		return true
	}
	return false
}

func handleMySQLCancel(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var in struct {
		QueryID string `json:"queryId"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"cancelled": cancelMySQLQuery(in.QueryID)})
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
	rawSQL := strings.TrimSpace(req.SQL)
	if rawSQL == "" {
		writeErr(w, http.StatusBadRequest, errors.New("SQL 不能为空"))
		return
	}
	stmts := splitSQLStatements(rawSQL)
	if len(stmts) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("没有可执行的 SQL 语句"))
		return
	}
	if req.ReadOnly {
		for _, stmt := range stmts {
			if isMySQLWriteStatement(stmt) {
				writeErr(w, http.StatusBadRequest, errors.New("只读模式：只能执行查询语句（SELECT / SHOW / DESC / EXPLAIN 等），已拦截："+truncateStr(stmt, 80)))
				return
			}
		}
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

	timeout := 60 * time.Second
	if req.TimeoutMs > 0 {
		timeout = time.Duration(req.TimeoutMs) * time.Millisecond
		if timeout < time.Second {
			timeout = time.Second
		}
		if timeout > 10*time.Minute {
			timeout = 10 * time.Minute
		}
	}
	maxRows := req.MaxRows
	if maxRows <= 0 {
		maxRows = 200
	}
	if maxRows > 5000 {
		maxRows = 5000
	}

	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	registerMySQLQuery(req.QueryID, cancel)
	defer unregisterMySQLQuery(req.QueryID)

	// 整批语句复用同一条连接：事务（START TRANSACTION / COMMIT / ROLLBACK）、
	// 会话变量（SET @x）、临时表与 USE 库等多语句场景才能保持一致。
	sconn, err := db.Conn(ctx)
	if err != nil {
		writeErr(w, http.StatusBadRequest, errors.New(mysqlQueryErrorMessage(err.Error(), ctx, timeout)))
		return
	}
	defer sconn.Close()

	startAll := time.Now()
	results := make([]MySQLResult, 0, len(stmts))
	for _, stmt := range stmts {
		res := execOneMySQLStatement(ctx, sconn, stmt, maxRows)
		if res.Error != "" {
			res.Error = mysqlQueryErrorMessage(res.Error, ctx, timeout)
		}
		results = append(results, res)
		if res.Error != "" {
			break
		}
	}

	if len(stmts) == 1 {
		res := results[0]
		if res.Error != "" {
			writeErr(w, http.StatusBadRequest, errors.New(res.Error))
			return
		}
		res.Statement = ""
		flat := map[string]any{
			"columns":      res.Columns,
			"rows":         res.Rows,
			"rowsAffected": res.RowsAffected,
			"lastInsertId": res.LastInsertID,
			"durationMs":   res.DurationMs,
			"truncated":    res.Truncated,
			"hasMore":      res.HasMore,
			"results":      []MySQLResult{res},
		}
		writeJSON(w, http.StatusOK, flat)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"multi":      true,
		"results":    results,
		"durationMs": time.Since(startAll).Milliseconds(),
	})
}

// mysqlQueryErrorMessage 把取消 / 超时导致的底层错误翻译成可读提示。
func mysqlQueryErrorMessage(msg string, ctx context.Context, timeout time.Duration) string {
	if ctx == nil {
		return msg
	}
	switch ctx.Err() {
	case context.Canceled:
		return "查询已取消"
	case context.DeadlineExceeded:
		return fmt.Sprintf("查询超时（超过 %s）", formatMySQLTimeout(timeout))
	}
	return msg
}

func formatMySQLTimeout(d time.Duration) string {
	if d%time.Minute == 0 {
		return fmt.Sprintf("%d 分钟", int(d/time.Minute))
	}
	return fmt.Sprintf("%.0f 秒", d.Seconds())
}

// execOneMySQLStatement 执行单条语句，结果里的 Error 非空表示该语句失败。
// 使用 *sql.Conn 以保证同一次请求的多条语句运行在同一连接（事务 / 会话状态一致）。
func execOneMySQLStatement(ctx context.Context, db *sql.Conn, stmt string, maxRows int) (res MySQLResult) {
	res = MySQLResult{Statement: stmt, Columns: []string{}, Rows: [][]any{}}
	start := time.Now()
	defer func() {
		res.DurationMs = time.Since(start).Milliseconds()
	}()
	if isMySQLQueryStatement(stmt) {
		rows, err := db.QueryContext(ctx, stmt)
		if err != nil {
			res.Error = err.Error()
			return
		}
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			res.Error = err.Error()
			return
		}
		res.Columns = cols
		for rows.Next() {
			if len(res.Rows) >= maxRows {
				res.Truncated = true
				res.HasMore = true
				break
			}
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				res.Error = err.Error()
				return
			}
			row := make([]any, len(cols))
			for i, v := range vals {
				row[i] = normalizeSQLValue(v)
			}
			res.Rows = append(res.Rows, row)
		}
		if err := rows.Err(); err != nil {
			res.Error = err.Error()
			return
		}
		return
	}
	ret, err := db.ExecContext(ctx, stmt)
	if err != nil {
		res.Error = err.Error()
		return
	}
	if n, err := ret.RowsAffected(); err == nil {
		res.RowsAffected = n
	}
	if id, err := ret.LastInsertId(); err == nil {
		res.LastInsertID = id
	}
	return
}

var sqlDelimiterDirective = regexp.MustCompile(`(?i)^[ \t]*DELIMITER[ \t]+(\S+)[ \t]*(?:\r?\n|$)`)

// splitSQLStatements 把一段 SQL 脚本拆成多条语句：
//   - 忽略单引号 / 双引号 / 反引号字符串里的分号，处理反斜杠转义与 ” 双写；
//   - 忽略 -- / # 行注释与 /* */ 块注释里的分号（/*! */ 版本注释里的分号也忽略，但整段保留）；
//   - 支持脚本顶部的 DELIMITER 指令（mysqldump 的存储过程常用），指令本身不返回；
//   - 只含空白 / 注释的片段会被丢弃。
func splitSQLStatements(src string) []string {
	const (
		stNormal = iota
		stSingle
		stDouble
		stBacktick
		stLineComment
		stBlockComment
	)
	delimiter := ";"
	var out []string
	var cur strings.Builder
	state := stNormal
	n := len(src)
	i := 0

	flush := func() {
		s := strings.TrimSpace(cur.String())
		cur.Reset()
		if s != "" && hasSQLCode(s) {
			out = append(out, s)
		}
	}

	for i < n {
		// DELIMITER 指令：仅出现在行首、且当前语句缓冲里还没有实际 SQL 时生效
		if state == stNormal && (i == 0 || src[i-1] == '\n') && !hasSQLCode(cur.String()) {
			if m := sqlDelimiterDirective.FindStringSubmatch(src[i:]); m != nil {
				cur.Reset()
				delimiter = m[1]
				i += len(m[0])
				continue
			}
		}
		c := src[i]

		switch state {
		case stNormal:
			if strings.HasPrefix(src[i:], delimiter) {
				flush()
				i += len(delimiter)
				continue
			}
			if c == '\'' {
				state = stSingle
				cur.WriteByte(c)
				i++
				continue
			}
			if c == '"' {
				state = stDouble
				cur.WriteByte(c)
				i++
				continue
			}
			if c == '`' {
				state = stBacktick
				cur.WriteByte(c)
				i++
				continue
			}
			if c == '#' {
				state = stLineComment
				cur.WriteByte(c)
				i++
				continue
			}
			if c == '-' && i+1 < n && src[i+1] == '-' && (i+2 >= n || src[i+2] == ' ' || src[i+2] == '\t' || src[i+2] == '\n' || src[i+2] == '\r') {
				state = stLineComment
				cur.WriteString("--")
				i += 2
				continue
			}
			if c == '/' && i+1 < n && src[i+1] == '*' {
				state = stBlockComment
				cur.WriteString("/*")
				i += 2
				continue
			}
			cur.WriteByte(c)
			i++
		case stSingle:
			cur.WriteByte(c)
			if c == '\\' && i+1 < n {
				cur.WriteByte(src[i+1])
				i += 2
				continue
			}
			if c == '\'' {
				if i+1 < n && src[i+1] == '\'' {
					cur.WriteByte(src[i+1])
					i += 2
					continue
				}
				state = stNormal
			}
			i++
		case stDouble:
			cur.WriteByte(c)
			if c == '\\' && i+1 < n {
				cur.WriteByte(src[i+1])
				i += 2
				continue
			}
			if c == '"' {
				if i+1 < n && src[i+1] == '"' {
					cur.WriteByte(src[i+1])
					i += 2
					continue
				}
				state = stNormal
			}
			i++
		case stBacktick:
			cur.WriteByte(c)
			if c == '`' {
				if i+1 < n && src[i+1] == '`' {
					cur.WriteByte(src[i+1])
					i += 2
					continue
				}
				state = stNormal
			}
			i++
		case stLineComment:
			cur.WriteByte(c)
			if c == '\n' {
				state = stNormal
			}
			i++
		case stBlockComment:
			if c == '*' && i+1 < n && src[i+1] == '/' {
				cur.WriteString("*/")
				i += 2
				state = stNormal
				continue
			}
			cur.WriteByte(c)
			i++
		}
	}
	flush()
	return out
}

// hasSQLCode 判断一段 SQL 去掉空白与注释后是否还有可执行内容（/*! */ 版本注释算代码）。
func hasSQLCode(s string) bool {
	i, n := 0, len(s)
	for i < n {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			i++
			continue
		}
		if c == '#' {
			for i < n && s[i] != '\n' {
				i++
			}
			continue
		}
		if c == '-' && i+1 < n && s[i+1] == '-' && (i+2 >= n || s[i+2] == ' ' || s[i+2] == '\t' || s[i+2] == '\n' || s[i+2] == '\r') {
			for i < n && s[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < n && s[i+1] == '*' {
			if i+2 < n && s[i+2] == '!' {
				return true // 版本注释会真正执行
			}
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return false
			}
			i += 2 + end + 2
			continue
		}
		return true
	}
	return false
}

// leadingSQLKeyword 跳过前导空白与注释，返回第一条关键字（大写）。
func leadingSQLKeyword(stmt string) string {
	i, n := 0, len(stmt)
	for i < n {
		c := stmt[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			i++
			continue
		}
		if c == '#' {
			for i < n && stmt[i] != '\n' {
				i++
			}
			continue
		}
		if c == '-' && i+1 < n && stmt[i+1] == '-' && (i+2 >= n || stmt[i+2] == ' ' || stmt[i+2] == '\t' || stmt[i+2] == '\n' || stmt[i+2] == '\r') {
			for i < n && stmt[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < n && stmt[i+1] == '*' {
			end := strings.Index(stmt[i+2:], "*/")
			if end < 0 {
				return ""
			}
			i += 2 + end + 2
			continue
		}
		break
	}
	if i < n && stmt[i] == '(' {
		return "SELECT"
	}
	start := i
	for i < n {
		c := stmt[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
			i++
			continue
		}
		break
	}
	return strings.ToUpper(stmt[start:i])
}

func isMySQLQueryStatement(stmt string) bool {
	switch leadingSQLKeyword(stmt) {
	case "SELECT", "SHOW", "DESC", "DESCRIBE", "EXPLAIN", "WITH", "TABLE", "VALUES", "CALL":
		return true
	}
	return false
}

// isMySQLWriteStatement 报告语句是否可能修改数据 / 结构（只读模式用于拦截）。
func isMySQLWriteStatement(stmt string) bool {
	kw := leadingSQLKeyword(stmt)
	switch kw {
	case "SELECT":
		up := strings.ToUpper(stmt)
		if strings.Contains(up, " INTO OUTFILE") || strings.Contains(up, " INTO DUMPFILE") {
			return true
		}
		return false
	case "SHOW", "DESC", "DESCRIBE", "EXPLAIN", "TABLE", "VALUES":
		return false
	case "WITH":
		// CTE 通常为查询；包含写操作关键字时按写语句处理
		up := strings.ToUpper(stmt)
		for _, w := range []string{" INSERT ", " UPDATE ", " DELETE ", " REPLACE "} {
			if strings.Contains(up, w) {
				return true
			}
		}
		return false
	}
	return true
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

// handleMySQLDDL 返回表 / 视图 / 存储过程 / 函数 / 触发器 / 事件的创建语句与（表）索引信息。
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
		writeErr(w, http.StatusBadRequest, errors.New("缺少数据库名或对象名"))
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

	kind := strings.ToLower(strings.TrimSpace(req.TableType))
	if kind == "" {
		kind = "table"
	}
	full := myQuoteIdent(req.Database) + "." + myQuoteIdent(req.Table)

	var showSQL string
	switch kind {
	case "table", "view":
		showSQL = "SHOW CREATE TABLE " + full
	case "procedure":
		showSQL = "SHOW CREATE PROCEDURE " + full
	case "function":
		showSQL = "SHOW CREATE FUNCTION " + full
	case "trigger":
		showSQL = "SHOW CREATE TRIGGER " + full
	case "event":
		showSQL = "SHOW CREATE EVENT " + full
	default:
		writeErr(w, http.StatusBadRequest, fmt.Errorf("不支持的对象类型：%s", kind))
		return
	}

	ddl := ""
	rows, err := db.QueryContext(ctx, showSQL)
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
		if rows.Scan(ptrs...) == nil {
			ddl = pickShowCreateText(cols, vals)
		}
	}
	_ = rows.Err()
	rows.Close()

	indexes := []map[string]any{}
	if kind == "table" {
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
	}
	writeJSON(w, http.StatusOK, map[string]any{"ddl": ddl, "indexes": indexes, "type": kind})
}

// pickShowCreateText 从 SHOW CREATE ... 的结果行里找出创建语句列。
func pickShowCreateText(cols []string, vals []any) string {
	for i, c := range cols {
		l := strings.ToLower(strings.TrimSpace(c))
		if strings.HasPrefix(l, "create ") || strings.Contains(l, "original statement") {
			return fmt.Sprint(normalizeSQLValue(vals[i]))
		}
	}
	if len(vals) > 1 {
		return fmt.Sprint(normalizeSQLValue(vals[1]))
	}
	return ""
}
