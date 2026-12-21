package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// MySQL 插件扩展后端：对象树 / 全库列结构 / 建表改表 / 行编辑 / 导入导出 / 进程与状态。

func registerMySQLExtRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/mysql/objects", handleMySQLObjects)
	mux.HandleFunc("/api/mysql/schema", handleMySQLSchema)
	mux.HandleFunc("/api/mysql/create-table", handleMySQLCreateTable)
	mux.HandleFunc("/api/mysql/alter-table", handleMySQLAlterTable)
	mux.HandleFunc("/api/mysql/database", handleMySQLDatabase)
	mux.HandleFunc("/api/mysql/row", handleMySQLRow)
	mux.HandleFunc("/api/mysql/import-rows", handleMySQLImportRows)
	mux.HandleFunc("/api/mysql/export", handleMySQLExport)
	mux.HandleFunc("/api/mysql/import", handleMySQLImport)
	mux.HandleFunc("/api/mysql/processlist", handleMySQLProcesslist)
	mux.HandleFunc("/api/mysql/kill", handleMySQLKill)
	mux.HandleFunc("/api/mysql/status", handleMySQLStatus)
}

// ---------- 通用校验与 SQL 构造工具 ----------

// validMySQLIdent 校验标识符（表名 / 列名 / 库名 / 索引名）：
// 非空、不超过 64 字符、不含控制字符。转义交给 myQuoteIdent（反引号双写）。
func validMySQLIdent(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > 64 {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// mysqlQuoteString 返回单引号字符串字面量（反斜杠与单引号都转义，兼容两种 sql_mode）。
func mysqlQuoteString(s string) string {
	s = strings.ReplaceAll(s, "\\", "\\\\")
	s = strings.ReplaceAll(s, "'", "''")
	return "'" + s + "'"
}

var mysqlColumnTypeRe = regexp.MustCompile(`(?i)^[a-z]+(\([0-9]+(,[0-9]+)?\))?( unsigned)?( zerofill)?$`)
var mysqlCharsetRe = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

// mysqlColumnDef 是建表 / 加列 / 改列时的列定义（来自前端表单）。
type mysqlColumnDef struct {
	Name          string `json:"name"`
	Type          string `json:"type"`
	NotNull       bool   `json:"notNull"`
	HasDefault    bool   `json:"hasDefault"`
	Default       string `json:"default"`
	AutoIncrement bool   `json:"autoIncrement"`
	Primary       bool   `json:"primary"`
	Comment       string `json:"comment"`
}

// mysqlDefaultLiteral 把表单里的默认值文本转成 DDL 字面量。
func mysqlDefaultLiteral(v string) string {
	v = strings.TrimSpace(v)
	up := strings.ToUpper(v)
	if up == "NULL" {
		return "NULL"
	}
	if up == "TRUE" || up == "FALSE" {
		return up
	}
	if regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`).MatchString(v) {
		return v
	}
	if regexp.MustCompile(`^CURRENT_TIMESTAMP(\([0-9]+\))?$`).MatchString(up) ||
		up == "CURRENT_DATE" || up == "CURRENT_TIME" {
		return up
	}
	return mysqlQuoteString(v)
}

// buildMySQLColumnDef 生成列定义的 DDL 片段（不含列名之外的 KEY 子句，PRIMARY KEY 由调用方处理）。
func buildMySQLColumnDef(c mysqlColumnDef, allowKey bool) (string, error) {
	if !validMySQLIdent(c.Name) {
		return "", fmt.Errorf("无效的列名：%q", c.Name)
	}
	typ := strings.TrimSpace(c.Type)
	if !mysqlColumnTypeRe.MatchString(typ) {
		return "", fmt.Errorf("列 %s 的类型格式不支持：%q（示例：INT、BIGINT、VARCHAR(64)、DECIMAL(10,2)、DATETIME）", c.Name, c.Type)
	}
	var sb strings.Builder
	sb.WriteString(myQuoteIdent(strings.TrimSpace(c.Name)))
	sb.WriteString(" ")
	sb.WriteString(typ)
	if c.NotNull {
		sb.WriteString(" NOT NULL")
	} else {
		sb.WriteString(" NULL")
	}
	if c.HasDefault {
		sb.WriteString(" DEFAULT ")
		sb.WriteString(mysqlDefaultLiteral(c.Default))
	}
	if allowKey && c.AutoIncrement {
		sb.WriteString(" AUTO_INCREMENT")
	}
	if strings.TrimSpace(c.Comment) != "" {
		sb.WriteString(" COMMENT ")
		sb.WriteString(mysqlQuoteString(c.Comment))
	}
	return sb.String(), nil
}

// mysqlObjectColumns 读取一个表的列（含主键标记），找不到表时返回空切片。
func mysqlObjectColumns(ctx context.Context, db *sql.DB, database, table string) ([]mysqlColumn, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT COLUMN_NAME, COLUMN_TYPE, IS_NULLABLE, IFNULL(COLUMN_KEY,''), COLUMN_DEFAULT, IFNULL(EXTRA,''), IFNULL(COLUMN_COMMENT,'')
		 FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ? ORDER BY ORDINAL_POSITION`,
		database, table)
	if err != nil {
		return nil, err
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
	return out, rows.Err()
}

// buildMySQLRowSQL 生成带占位符的行级 INSERT / UPDATE / DELETE 语句。
func buildMySQLRowSQL(action, database, table string, cols []mysqlColumn, where, values map[string]any) (string, []any, error) {
	if !validMySQLIdent(table) {
		return "", nil, errors.New("无效的表名")
	}
	colSet := make(map[string]bool, len(cols))
	var pkCols []string
	for _, c := range cols {
		colSet[c.Name] = true
		if strings.EqualFold(c.Key, "PRI") {
			pkCols = append(pkCols, c.Name)
		}
	}
	if len(colSet) == 0 {
		return "", nil, fmt.Errorf("找不到表 %s", table)
	}
	full := myQuoteIdent(database) + "." + myQuoteIdent(table)

	checkKeys := func(m map[string]any, label string) ([]string, error) {
		keys := make([]string, 0, len(m))
		for k := range m {
			if !colSet[k] {
				return nil, fmt.Errorf("%s 包含不存在的列：%s", label, k)
			}
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return keys, nil
	}
	buildWhere := func() (string, []any, error) {
		if len(where) == 0 {
			return "", nil, errors.New("缺少定位条件（WHERE），拒绝执行")
		}
		keys, err := checkKeys(where, "条件")
		if err != nil {
			return "", nil, err
		}
		for _, pk := range pkCols {
			if _, ok := where[pk]; !ok {
				return "", nil, fmt.Errorf("缺少主键列 %s 的定位值", pk)
			}
		}
		parts := make([]string, 0, len(keys))
		args := make([]any, 0, len(keys))
		for _, k := range keys {
			if where[k] == nil {
				parts = append(parts, myQuoteIdent(k)+" IS NULL")
				continue
			}
			parts = append(parts, myQuoteIdent(k)+" = ?")
			args = append(args, where[k])
		}
		return strings.Join(parts, " AND "), args, nil
	}

	switch strings.ToLower(strings.TrimSpace(action)) {
	case "insert":
		keys, err := checkKeys(values, "插入值")
		if err != nil {
			return "", nil, err
		}
		if len(keys) == 0 {
			return "INSERT INTO " + full + " () VALUES ()", nil, nil
		}
		colSQL := make([]string, len(keys))
		ph := make([]string, len(keys))
		args := make([]any, len(keys))
		for i, k := range keys {
			colSQL[i] = myQuoteIdent(k)
			ph[i] = "?"
			args[i] = values[k]
		}
		return "INSERT INTO " + full + " (" + strings.Join(colSQL, ", ") + ") VALUES (" + strings.Join(ph, ", ") + ")", args, nil
	case "update":
		keys, err := checkKeys(values, "更新值")
		if err != nil {
			return "", nil, err
		}
		if len(keys) == 0 {
			return "", nil, errors.New("没有要更新的字段")
		}
		sets := make([]string, 0, len(keys))
		args := make([]any, 0, len(keys)+len(where))
		for _, k := range keys {
			if values[k] == nil {
				sets = append(sets, myQuoteIdent(k)+" = NULL")
				continue
			}
			sets = append(sets, myQuoteIdent(k)+" = ?")
			args = append(args, values[k])
		}
		cond, wargs, err := buildWhere()
		if err != nil {
			return "", nil, err
		}
		args = append(args, wargs...)
		return "UPDATE " + full + " SET " + strings.Join(sets, ", ") + " WHERE " + cond, args, nil
	case "delete":
		cond, wargs, err := buildWhere()
		if err != nil {
			return "", nil, err
		}
		return "DELETE FROM " + full + " WHERE " + cond, wargs, nil
	}
	return "", nil, fmt.Errorf("不支持的行操作：%s", action)
}

// ---------- 对象树 / 列结构 ----------

type mysqlTableObject struct {
	Name    string  `json:"name"`
	Type    string  `json:"type"` // table | view
	Comment string  `json:"comment"`
	Rows    int64   `json:"rows"`
	SizeMB  float64 `json:"sizeMb"`
}

func handleMySQLObjects(w http.ResponseWriter, r *http.Request) {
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

	tables := make([]mysqlTableObject, 0, 32)
	rows, err := db.QueryContext(ctx,
		`SELECT TABLE_NAME, IFNULL(TABLE_COMMENT,''), IFNULL(TABLE_ROWS,0), TABLE_TYPE,
		        ROUND((IFNULL(DATA_LENGTH,0)+IFNULL(INDEX_LENGTH,0))/1048576, 3)
		 FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? ORDER BY TABLE_TYPE, TABLE_NAME`, req.Database)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	for rows.Next() {
		var t mysqlTableObject
		var typ string
		if err := rows.Scan(&t.Name, &t.Comment, &t.Rows, &typ, &t.SizeMB); err == nil {
			if strings.Contains(strings.ToUpper(typ), "VIEW") {
				t.Type = "view"
			} else {
				t.Type = "table"
			}
			tables = append(tables, t)
		}
	}
	rows.Close()

	routines := make([]map[string]string, 0)
	if rrows, err := db.QueryContext(ctx, `SELECT ROUTINE_NAME, ROUTINE_TYPE FROM information_schema.ROUTINES WHERE ROUTINE_SCHEMA = ? ORDER BY ROUTINE_NAME`, req.Database); err == nil {
		for rrows.Next() {
			var name, typ string
			if rrows.Scan(&name, &typ) == nil {
				routines = append(routines, map[string]string{"name": name, "type": strings.ToLower(typ)})
			}
		}
		rrows.Close()
	}

	triggers := make([]map[string]string, 0)
	if trows, err := db.QueryContext(ctx, `SELECT TRIGGER_NAME, EVENT_OBJECT_TABLE, EVENT_MANIPULATION, ACTION_TIMING FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA = ? ORDER BY TRIGGER_NAME`, req.Database); err == nil {
		for trows.Next() {
			var name, table, event, timing string
			if trows.Scan(&name, &table, &event, &timing) == nil {
				triggers = append(triggers, map[string]string{"name": name, "table": table, "event": event, "timing": timing})
			}
		}
		trows.Close()
	}

	events := make([]map[string]string, 0)
	if erows, err := db.QueryContext(ctx, `SELECT EVENT_NAME, IFNULL(STATUS,'') FROM information_schema.EVENTS WHERE EVENT_SCHEMA = ? ORDER BY EVENT_NAME`, req.Database); err == nil {
		for erows.Next() {
			var name, status string
			if erows.Scan(&name, &status) == nil {
				events = append(events, map[string]string{"name": name, "status": status})
			}
		}
		erows.Close()
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"tables":   tables,
		"routines": routines,
		"triggers": triggers,
		"events":   events,
	})
}

// handleMySQLSchema 一次返回整库所有表 / 视图的列信息（供左侧树与编辑器补全使用）。
func handleMySQLSchema(w http.ResponseWriter, r *http.Request) {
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
		`SELECT TABLE_NAME, COLUMN_NAME, COLUMN_TYPE, IS_NULLABLE, IFNULL(COLUMN_KEY,''), COLUMN_DEFAULT, IFNULL(EXTRA,''), IFNULL(COLUMN_COMMENT,'')
		 FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = ? ORDER BY TABLE_NAME, ORDINAL_POSITION`, req.Database)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	defer rows.Close()
	tables := map[string][]mysqlColumn{}
	for rows.Next() {
		var tbl string
		var c mysqlColumn
		var def any
		if err := rows.Scan(&tbl, &c.Name, &c.Type, &c.Nullable, &c.Key, &def, &c.Extra, &c.Comment); err == nil {
			c.Default = normalizeSQLValue(def)
			tables[tbl] = append(tables[tbl], c)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tables": tables})
}

// ---------- 建表 / 改表 / 建库删库 ----------

func handleMySQLCreateTable(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var in struct {
		mysqlReq
		Name        string           `json:"name"`
		Columns     []mysqlColumnDef `json:"columns"`
		IfNotExists bool             `json:"ifNotExists"`
		Engine      string           `json:"engine"`
		Charset     string           `json:"charset"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if in.Database == "" {
		writeErr(w, http.StatusBadRequest, errors.New("请先选择数据库"))
		return
	}
	if in.ReadOnly {
		writeErr(w, http.StatusBadRequest, errors.New("只读模式：不允许建表"))
		return
	}
	if !validMySQLIdent(in.Name) {
		writeErr(w, http.StatusBadRequest, errors.New("无效的表名"))
		return
	}
	if len(in.Columns) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("请至少添加一个列"))
		return
	}
	seen := map[string]bool{}
	defs := make([]string, 0, len(in.Columns)+1)
	var pks []string
	for i, c := range in.Columns {
		if seen[c.Name] {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("列名重复：%s", c.Name))
			return
		}
		seen[c.Name] = true
		if c.AutoIncrement && !c.Primary {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("列 %s 设置了自增，必须同时设为主键", c.Name))
			return
		}
		if c.Primary && !c.NotNull {
			in.Columns[i].NotNull = true
		}
		def, err := buildMySQLColumnDef(in.Columns[i], true)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		defs = append(defs, "  "+def)
		if c.Primary {
			pks = append(pks, myQuoteIdent(c.Name))
		}
	}
	if len(pks) > 0 {
		defs = append(defs, "  PRIMARY KEY ("+strings.Join(pks, ", ")+")")
	}
	engine := strings.TrimSpace(in.Engine)
	if engine == "" {
		engine = "InnoDB"
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_]+$`).MatchString(engine) {
		writeErr(w, http.StatusBadRequest, errors.New("无效的存储引擎"))
		return
	}
	charset := strings.TrimSpace(in.Charset)
	if charset == "" {
		charset = "utf8mb4"
	}
	if !mysqlCharsetRe.MatchString(charset) {
		writeErr(w, http.StatusBadRequest, errors.New("无效的字符集"))
		return
	}
	stmt := "CREATE TABLE "
	if in.IfNotExists {
		stmt += "IF NOT EXISTS "
	}
	stmt += myQuoteIdent(in.Database) + "." + myQuoteIdent(in.Name) + " (\n" + strings.Join(defs, ",\n") + "\n) ENGINE=" + engine + " DEFAULT CHARSET=" + charset

	conn, err := in.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	db, err := openMySQLCached(conn, in.Database)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("连接失败: %w", err))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := db.ExecContext(ctx, stmt); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sql": stmt})
}

func handleMySQLAlterTable(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var in struct {
		mysqlReq
		Table        string          `json:"table"`
		TableType    string          `json:"tableType"` // table | view（drop 时区分）
		Action       string          `json:"action"`
		Column       *mysqlColumnDef `json:"column"`
		ColumnName   string          `json:"columnName"`
		IndexName    string          `json:"indexName"`
		IndexColumns []string        `json:"indexColumns"`
		Unique       bool            `json:"unique"`
		NewName      string          `json:"newName"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if in.Database == "" || !validMySQLIdent(in.Table) {
		writeErr(w, http.StatusBadRequest, errors.New("缺少数据库名或表名"))
		return
	}
	if in.ReadOnly {
		writeErr(w, http.StatusBadRequest, errors.New("只读模式：不允许修改表结构"))
		return
	}
	full := myQuoteIdent(in.Database) + "." + myQuoteIdent(in.Table)
	action := strings.ToLower(strings.TrimSpace(in.Action))
	var stmt string
	switch action {
	case "add-column":
		if in.Column == nil {
			writeErr(w, http.StatusBadRequest, errors.New("缺少列定义"))
			return
		}
		def, err := buildMySQLColumnDef(*in.Column, true)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		stmt = "ALTER TABLE " + full + " ADD COLUMN " + def
		if in.Column.Primary {
			stmt += " PRIMARY KEY"
		}
	case "modify-column":
		if in.Column == nil || !validMySQLIdent(in.Column.Name) {
			writeErr(w, http.StatusBadRequest, errors.New("缺少列定义"))
			return
		}
		def, err := buildMySQLColumnDef(*in.Column, true)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		stmt = "ALTER TABLE " + full + " MODIFY COLUMN " + def
	case "drop-column":
		if !validMySQLIdent(in.ColumnName) {
			writeErr(w, http.StatusBadRequest, errors.New("缺少要删除的列名"))
			return
		}
		stmt = "ALTER TABLE " + full + " DROP COLUMN " + myQuoteIdent(in.ColumnName)
	case "add-index":
		cols := make([]string, 0, len(in.IndexColumns))
		for _, c := range in.IndexColumns {
			if !validMySQLIdent(c) {
				writeErr(w, http.StatusBadRequest, fmt.Errorf("无效的索引列：%q", c))
				return
			}
			cols = append(cols, myQuoteIdent(c))
		}
		if len(cols) == 0 {
			writeErr(w, http.StatusBadRequest, errors.New("请选择索引列"))
			return
		}
		name := strings.TrimSpace(in.IndexName)
		if name == "" {
			name = fmt.Sprintf("idx_%s_%s", strings.Join(in.IndexColumns, "_"), randomHex(2))
		}
		if !validMySQLIdent(name) || utf8.RuneCountInString(name) > 64 {
			writeErr(w, http.StatusBadRequest, errors.New("无效的索引名（不超过 64 字符）"))
			return
		}
		kind := "INDEX"
		if in.Unique {
			kind = "UNIQUE INDEX"
		}
		stmt = "ALTER TABLE " + full + " ADD " + kind + " " + myQuoteIdent(name) + " (" + strings.Join(cols, ", ") + ")"
	case "drop-index":
		if !validMySQLIdent(in.IndexName) {
			writeErr(w, http.StatusBadRequest, errors.New("缺少索引名"))
			return
		}
		stmt = "ALTER TABLE " + full + " DROP INDEX " + myQuoteIdent(in.IndexName)
	case "rename":
		if !validMySQLIdent(in.NewName) {
			writeErr(w, http.StatusBadRequest, errors.New("无效的新表名"))
			return
		}
		stmt = "RENAME TABLE " + full + " TO " + myQuoteIdent(in.Database) + "." + myQuoteIdent(in.NewName)
	case "truncate":
		stmt = "TRUNCATE TABLE " + full
	case "drop":
		if strings.EqualFold(in.TableType, "view") {
			stmt = "DROP VIEW " + full
		} else {
			stmt = "DROP TABLE " + full
		}
	default:
		writeErr(w, http.StatusBadRequest, fmt.Errorf("不支持的操作：%s", in.Action))
		return
	}

	conn, err := in.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	db, err := openMySQLCached(conn, in.Database)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("连接失败: %w", err))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := db.ExecContext(ctx, stmt); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sql": stmt})
}

func handleMySQLDatabase(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var in struct {
		mysqlReq
		Action  string `json:"action"` // create | drop
		Name    string `json:"name"`
		Charset string `json:"charset"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if in.ReadOnly {
		writeErr(w, http.StatusBadRequest, errors.New("只读模式：不允许创建或删除数据库"))
		return
	}
	if !validMySQLIdent(in.Name) {
		writeErr(w, http.StatusBadRequest, errors.New("无效的数据库名"))
		return
	}
	var stmt string
	switch strings.ToLower(strings.TrimSpace(in.Action)) {
	case "create":
		charset := strings.TrimSpace(in.Charset)
		if charset == "" {
			charset = "utf8mb4"
		}
		if !mysqlCharsetRe.MatchString(charset) {
			writeErr(w, http.StatusBadRequest, errors.New("无效的字符集"))
			return
		}
		stmt = "CREATE DATABASE " + myQuoteIdent(in.Name) + " DEFAULT CHARACTER SET " + charset
	case "drop":
		stmt = "DROP DATABASE " + myQuoteIdent(in.Name)
	default:
		writeErr(w, http.StatusBadRequest, fmt.Errorf("不支持的操作：%s", in.Action))
		return
	}
	conn, err := in.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	db, err := openMySQLCached(conn, "")
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("连接失败: %w", err))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if _, err := db.ExecContext(ctx, stmt); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sql": stmt})
}

// ---------- 行编辑 / 批量导入 ----------

func handleMySQLRow(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var in struct {
		mysqlReq
		Where  map[string]any `json:"where"`
		Values map[string]any `json:"values"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action != "insert" && action != "update" && action != "delete" {
		writeErr(w, http.StatusBadRequest, errors.New("不支持的行操作（仅支持 insert / update / delete）"))
		return
	}
	if in.ReadOnly {
		writeErr(w, http.StatusBadRequest, errors.New("只读模式：不允许修改数据"))
		return
	}
	if in.Database == "" || !validMySQLIdent(in.Table) {
		writeErr(w, http.StatusBadRequest, errors.New("缺少数据库名或表名"))
		return
	}
	conn, err := in.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	db, err := openMySQLCached(conn, in.Database)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("连接失败: %w", err))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cols, err := mysqlObjectColumns(ctx, db, in.Database, in.Table)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	stmt, args, err := buildMySQLRowSQL(action, in.Database, in.Table, cols, in.Where, in.Values)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ret, err := db.ExecContext(ctx, stmt, args...)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	affected, _ := ret.RowsAffected()
	insertID, _ := ret.LastInsertId()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"sql":          stmt,
		"rowsAffected": affected,
		"lastInsertId": insertID,
	})
}

// handleMySQLImportRows 批量插入多行（CSV 导入用），每批最多 200 行。
func handleMySQLImportRows(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var in struct {
		mysqlReq
		Columns []string `json:"columns"`
		Rows    [][]any  `json:"rows"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if in.ReadOnly {
		writeErr(w, http.StatusBadRequest, errors.New("只读模式：不允许导入数据"))
		return
	}
	if in.Database == "" || !validMySQLIdent(in.Table) {
		writeErr(w, http.StatusBadRequest, errors.New("缺少数据库名或表名"))
		return
	}
	if len(in.Columns) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("缺少列名"))
		return
	}
	if len(in.Rows) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("没有可导入的数据行"))
		return
	}
	if len(in.Rows) > 200000 {
		writeErr(w, http.StatusBadRequest, errors.New("一次最多导入 200000 行"))
		return
	}
	conn, err := in.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	db, err := openMySQLCached(conn, in.Database)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("连接失败: %w", err))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cols, err := mysqlObjectColumns(ctx, db, in.Database, in.Table)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	colSet := make(map[string]bool, len(cols))
	for _, c := range cols {
		colSet[c.Name] = true
	}
	if len(colSet) == 0 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("找不到表 %s", in.Table))
		return
	}
	quoted := make([]string, len(in.Columns))
	for i, c := range in.Columns {
		if !colSet[c] {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("列不存在：%s", c))
			return
		}
		quoted[i] = myQuoteIdent(c)
	}
	for i, row := range in.Rows {
		if len(row) != len(in.Columns) {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("第 %d 行列数与表头不一致（%d ≠ %d）", i+1, len(row), len(in.Columns)))
			return
		}
	}
	full := myQuoteIdent(in.Database) + "." + myQuoteIdent(in.Table)
	rowPh := "(" + strings.TrimSuffix(strings.Repeat("?,", len(in.Columns)), ",") + ")"
	batchSize := 200
	if batchSize*len(in.Columns) > 2000 {
		batchSize = 2000 / len(in.Columns)
		if batchSize < 1 {
			batchSize = 1
		}
	}
	start := time.Now()
	inserted := 0
	batches := 0
	for off := 0; off < len(in.Rows); off += batchSize {
		end := off + batchSize
		if end > len(in.Rows) {
			end = len(in.Rows)
		}
		chunk := in.Rows[off:end]
		ph := make([]string, len(chunk))
		args := make([]any, 0, len(chunk)*len(in.Columns))
		for i, row := range chunk {
			ph[i] = rowPh
			args = append(args, row...)
		}
		stmt := "INSERT INTO " + full + " (" + strings.Join(quoted, ", ") + ") VALUES " + strings.Join(ph, ", ")
		if _, err := db.ExecContext(ctx, stmt, args...); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{
				"error":    fmt.Sprintf("第 %d 批数据导入失败：%v", batches+1, err),
				"inserted": inserted,
				"batches":  batches,
			})
			return
		}
		inserted += len(chunk)
		batches++
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"inserted":   inserted,
		"batches":    batches,
		"durationMs": time.Since(start).Milliseconds(),
	})
}

// ---------- 导出 / 导入 ----------

// mysqlDumpValue 把查询结果值转成 SQL 字面量（导出 INSERT 用）。
func mysqlDumpValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "NULL"
	case []byte:
		return mysqlQuoteString(string(x))
	case time.Time:
		return mysqlQuoteString(x.Format("2006-01-02 15:04:05"))
	case string:
		return mysqlQuoteString(x)
	case bool:
		if x {
			return "1"
		}
		return "0"
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	default:
		return mysqlQuoteString(fmt.Sprint(x))
	}
}

func handleMySQLExport(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var in struct {
		mysqlReq
		Tables   []string `json:"tables"`
		WithData bool     `json:"withData"`
		WithDrop bool     `json:"withDrop"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if in.Database == "" {
		writeErr(w, http.StatusBadRequest, errors.New("请先选择要导出的数据库"))
		return
	}
	conn, err := in.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	db, err := openMySQLCached(conn, in.Database)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("连接失败: %w", err))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	names := make([]string, 0, len(in.Tables))
	if len(in.Tables) > 0 {
		for _, t := range in.Tables {
			if !validMySQLIdent(t) {
				writeErr(w, http.StatusBadRequest, fmt.Errorf("无效的表名：%q", t))
				return
			}
			names = append(names, t)
		}
	} else {
		rows, err := db.QueryContext(ctx, `SELECT TABLE_NAME FROM information_schema.TABLES WHERE TABLE_SCHEMA = ? AND TABLE_TYPE = 'BASE TABLE' ORDER BY TABLE_NAME`, in.Database)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		for rows.Next() {
			var n string
			if rows.Scan(&n) == nil {
				names = append(names, n)
			}
		}
		rows.Close()
	}
	if len(names) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("该数据库里没有可导出的表"))
		return
	}
	if len(names) > 300 {
		names = names[:300]
	}

	var sb strings.Builder
	sb.WriteString("-- Kite MySQL 导出\n")
	fmt.Fprintf(&sb, "-- 数据库：%s\n-- 时间：%s\n", in.Database, time.Now().Format("2006-01-02 15:04:05"))
	sb.WriteString("SET NAMES utf8mb4;\nSET FOREIGN_KEY_CHECKS=0;\n\n")

	const maxDumpBytes = 16 << 20
	const maxDumpRows = 100000
	totalRows := 0
	truncated := false
	writeStmt := func(stmt string) {
		if truncated {
			return
		}
		if sb.Len()+len(stmt) > maxDumpBytes {
			truncated = true
			return
		}
		sb.WriteString(stmt)
		if !strings.HasSuffix(stmt, ";") {
			sb.WriteString(";")
		}
		sb.WriteString("\n")
	}

	for _, table := range names {
		full := myQuoteIdent(in.Database) + "." + myQuoteIdent(table)
		rows, err := db.QueryContext(ctx, "SHOW CREATE TABLE "+full)
		if err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("读取表 %s 结构失败：%w", table, err))
			return
		}
		cols, _ := rows.Columns()
		ddl := ""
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
		rows.Close()
		sb.WriteString("\n-- ----------------------------\n")
		fmt.Fprintf(&sb, "-- 表结构：%s\n-- ----------------------------\n", table)
		if in.WithDrop {
			writeStmt("DROP TABLE IF EXISTS " + myQuoteIdent(table))
		}
		writeStmt(ddl)

		if !in.WithData {
			continue
		}
		drows, err := db.QueryContext(ctx, "SELECT * FROM "+full)
		if err != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("读取表 %s 数据失败：%w", table, err))
			return
		}
		dcols, _ := drows.Columns()
		quotedCols := make([]string, len(dcols))
		for i, c := range dcols {
			quotedCols[i] = myQuoteIdent(c)
		}
		head := "INSERT INTO " + myQuoteIdent(table) + " (" + strings.Join(quotedCols, ", ") + ") VALUES\n"
		var batch []string
		flushBatch := func() {
			if len(batch) == 0 {
				return
			}
			writeStmt(head + strings.Join(batch, ",\n"))
			batch = batch[:0]
		}
		for drows.Next() {
			if totalRows >= maxDumpRows {
				truncated = true
				break
			}
			vals := make([]any, len(dcols))
			ptrs := make([]any, len(dcols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := drows.Scan(ptrs...); err != nil {
				continue
			}
			lit := make([]string, len(dcols))
			for i, v := range vals {
				lit[i] = mysqlDumpValue(v)
			}
			batch = append(batch, "("+strings.Join(lit, ", ")+")")
			totalRows++
			if len(batch) >= 50 {
				flushBatch()
			}
		}
		drows.Close()
		flushBatch()
	}
	sb.WriteString("SET FOREIGN_KEY_CHECKS=1;\n")
	if truncated {
		sb.WriteString("-- 注意：导出内容超过上限，已截断（表结构或数据不完整）\n")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sql":       sb.String(),
		"tables":    len(names),
		"rows":      totalRows,
		"truncated": truncated,
	})
}

func handleMySQLImport(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var in struct {
		mysqlReq
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	script := strings.TrimSpace(in.SQL)
	if script == "" {
		writeErr(w, http.StatusBadRequest, errors.New("SQL 脚本不能为空"))
		return
	}
	if len(script) > 10<<20 {
		writeErr(w, http.StatusBadRequest, errors.New("SQL 脚本过大（上限 10MB）"))
		return
	}
	stmts := splitSQLStatements(script)
	if len(stmts) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("脚本里没有可执行的 SQL 语句"))
		return
	}
	if len(stmts) > 5000 {
		writeErr(w, http.StatusBadRequest, errors.New("脚本语句过多（上限 5000 条）"))
		return
	}
	if in.ReadOnly {
		for _, stmt := range stmts {
			if isMySQLWriteStatement(stmt) {
				writeErr(w, http.StatusBadRequest, errors.New("只读模式：不允许导入脚本"))
				return
			}
		}
	}
	if in.Database == "" {
		writeErr(w, http.StatusBadRequest, errors.New("请先选择要导入到的数据库"))
		return
	}
	conn, err := in.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	db, err := openMySQLCached(conn, in.Database)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("连接失败: %w", err))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	start := time.Now()
	executed := 0
	for i, stmt := range stmts {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"total":       len(stmts),
				"executed":    executed,
				"failedIndex": i + 1,
				"statement":   truncateStr(stmt, 300),
				"error":       err.Error(),
				"durationMs":  time.Since(start).Milliseconds(),
			})
			return
		}
		executed++
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total":       len(stmts),
		"executed":    executed,
		"failedIndex": 0,
		"durationMs":  time.Since(start).Milliseconds(),
	})
}

// ---------- 进程列表 / KILL / 服务器状态 ----------

// mysqlQueryMaps 把任意查询结果扫成小写列名的 map 列表。
func mysqlQueryMaps(ctx context.Context, db *sql.DB, query string, args ...any) ([]map[string]any, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, 32)
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(cols))
		for i, c := range cols {
			row[strings.ToLower(c)] = normalizeSQLValue(vals[i])
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func handleMySQLProcesslist(w http.ResponseWriter, r *http.Request) {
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
	procs, err := mysqlQueryMaps(ctx, db, "SHOW FULL PROCESSLIST")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"processes": procs})
}

func handleMySQLKill(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var in struct {
		mysqlReq
		ProcessID int64 `json:"processId"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if in.ProcessID <= 0 {
		writeErr(w, http.StatusBadRequest, errors.New("无效的进程 ID"))
		return
	}
	conn, err := in.resolveConn()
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
	if _, err := db.ExecContext(ctx, "KILL "+strconv.FormatInt(in.ProcessID, 10)); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func handleMySQLStatus(w http.ResponseWriter, r *http.Request) {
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
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	server := map[string]any{}
	infoRows, err := mysqlQueryMaps(ctx, db,
		`SELECT VERSION() AS version, @@character_set_server AS charset, @@collation_server AS collation,
		        @@time_zone AS tz, @@system_time_zone AS system_tz, @@max_connections AS max_connections,
		        IFNULL(@@sql_mode,'') AS sql_mode, CURRENT_USER() AS conn_user, @@read_only AS is_read_only,
		        @@lower_case_table_names AS lctn, @@port AS port`)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if len(infoRows) > 0 {
		server = infoRows[0]
	}

	status := map[string]string{}
	if srows, err := mysqlQueryMaps(ctx, db, "SHOW GLOBAL STATUS"); err == nil {
		wanted := map[string]bool{
			"uptime": true, "threads_connected": true, "threads_running": true, "questions": true,
			"queries": true, "slow_queries": true, "connections": true, "aborted_connects": true,
			"bytes_received": true, "bytes_sent": true, "com_select": true, "com_insert": true,
			"com_update": true, "com_delete": true,
		}
		for _, row := range srows {
			name := fmt.Sprint(row["variable_name"])
			if wanted[strings.ToLower(name)] {
				status[name] = fmt.Sprint(row["value"])
			}
		}
	}

	grants := make([]string, 0)
	if grows, err := mysqlQueryMaps(ctx, db, "SHOW GRANTS"); err == nil {
		for _, row := range grows {
			for _, v := range row {
				if s := fmt.Sprint(v); s != "" {
					grants = append(grants, s)
				}
			}
		}
	}

	databases := make([]map[string]any, 0)
	if drows, err := mysqlQueryMaps(ctx, db,
		`SELECT TABLE_SCHEMA AS name, COUNT(*) AS tables,
		        ROUND(SUM(IFNULL(DATA_LENGTH,0)+IFNULL(INDEX_LENGTH,0))/1048576, 3) AS size_mb
		 FROM information_schema.TABLES
		 WHERE TABLE_SCHEMA NOT IN ('information_schema','performance_schema','mysql','sys')
		 GROUP BY TABLE_SCHEMA ORDER BY size_mb DESC`); err == nil {
		databases = drows
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"server":    server,
		"status":    status,
		"grants":    grants,
		"databases": databases,
	})
}
