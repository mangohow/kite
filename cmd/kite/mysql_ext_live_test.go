package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestLiveMySQLExt 在真实 MySQL 上验证新增后端接口：
// 对象树 / 全库列 / 建表改表 / 行 CRUD / 批量导入 / 导出 / 导入脚本 / 状态 / 进程列表 / 多语句 / 取消 / 只读 / AI 动作。
func TestLiveMySQLExt(t *testing.T) {
	liveEnv(t)
	host := liveHost("KITE_MYSQL_HOST", "192.0.2.10")
	pass := liveHost("KITE_MYSQL_PASS", "kite-test-pass")
	conn := MySQLConn{ID: "live-mysql", Name: "live", Host: host, Port: 3306, User: "root", Password: pass, Database: "kite_shop"}
	if _, err := updateConfig(func(c *AppConfig) { c.MySQLConns = []MySQLConn{conn} }); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	registerMySQLRoutes(mux)
	base := map[string]any{"connId": conn.ID, "database": "kite_shop"}

	_, _ = livePOST(t, mux, "/api/mysql/query", map[string]any{"connId": conn.ID, "database": "kite_shop", "sql": "DROP TABLE IF EXISTS kite_ext_tmp"})
	t.Cleanup(func() {
		livePOST(t, mux, "/api/mysql/query", map[string]any{"connId": conn.ID, "database": "kite_shop", "sql": "DROP TABLE IF EXISTS kite_ext_tmp"})
	})

	// 1. 对象树
	code, out := livePOST(t, mux, "/api/mysql/objects", base)
	if code != 200 {
		t.Fatalf("objects: %d %v", code, out)
	}
	tables, _ := out["tables"].([]any)
	found := map[string]string{}
	for _, x := range tables {
		m := x.(map[string]any)
		found[fmt.Sprint(m["name"])] = fmt.Sprint(m["type"])
	}
	if found["orders"] != "table" {
		t.Fatalf("objects tables = %v", found)
	}
	if _, ok := out["routines"]; !ok {
		t.Fatalf("objects missing routines: %v", out)
	}

	// 2. 全库列
	code, out = livePOST(t, mux, "/api/mysql/schema", base)
	if code != 200 {
		t.Fatalf("schema: %d %v", code, out)
	}
	schemaTables, _ := out["tables"].(map[string]any)
	orderCols, _ := schemaTables["orders"].([]any)
	if len(orderCols) == 0 {
		t.Fatalf("schema orders missing: %v", schemaTables)
	}

	// 3. 建表
	code, out = livePOST(t, mux, "/api/mysql/create-table", map[string]any{
		"connId": conn.ID, "database": "kite_shop", "name": "kite_ext_tmp",
		"columns": []map[string]any{
			{"name": "id", "type": "INT", "notNull": true, "primary": true, "autoIncrement": true},
			{"name": "name", "type": "VARCHAR(64)", "notNull": true, "hasDefault": true, "default": "", "comment": "名称"},
			{"name": "score", "type": "INT", "hasDefault": true, "default": "0"},
			{"name": "note", "type": "TEXT"},
		},
	})
	if code != 200 {
		t.Fatalf("create-table: %d %v", code, out)
	}
	if sqlText, _ := out["sql"].(string); !strings.Contains(sqlText, "PRIMARY KEY") || !strings.Contains(sqlText, "AUTO_INCREMENT") {
		t.Fatalf("unexpected create sql: %s", out["sql"])
	}
	// 非法类型被拒绝
	code, _ = livePOST(t, mux, "/api/mysql/create-table", map[string]any{
		"connId": conn.ID, "database": "kite_shop", "name": "kite_ext_bad",
		"columns": []map[string]any{{"name": "x", "type": "INT; DROP TABLE users"}},
	})
	if code != 400 {
		t.Fatalf("bad column type should be rejected, got %d", code)
	}

	// 4. 改表：加列 / 加索引 / 改列 / 删索引 / 删列
	alter := func(body map[string]any) map[string]any {
		t.Helper()
		b := map[string]any{"connId": conn.ID, "database": "kite_shop", "table": "kite_ext_tmp"}
		for k, v := range body {
			b[k] = v
		}
		c, o := livePOST(t, mux, "/api/mysql/alter-table", b)
		if c != 200 {
			t.Fatalf("alter %v: %d %v", body, c, o)
		}
		return o
	}
	alter(map[string]any{"action": "add-column", "column": map[string]any{"name": "extra", "type": "VARCHAR(32)", "comment": "备注"}})
	alter(map[string]any{"action": "add-index", "indexName": "idx_score", "indexColumns": []string{"score"}})
	alter(map[string]any{"action": "modify-column", "column": map[string]any{"name": "extra", "type": "VARCHAR(64)"}})
	code, out = livePOST(t, mux, "/api/mysql/schema", base)
	cols := out["tables"].(map[string]any)["kite_ext_tmp"].([]any)
	if len(cols) != 5 {
		t.Fatalf("after add-column cols = %d: %v", len(cols), cols)
	}
	code, out = livePOST(t, mux, "/api/mysql/ddl", map[string]any{"connId": conn.ID, "database": "kite_shop", "table": "kite_ext_tmp"})
	if code != 200 || !strings.Contains(fmt.Sprint(out["ddl"]), "idx_score") {
		t.Fatalf("ddl after add-index = %v", out)
	}
	alter(map[string]any{"action": "drop-index", "indexName": "idx_score"})
	alter(map[string]any{"action": "drop-column", "columnName": "extra"})

	// 5. 行 CRUD
	code, out = livePOST(t, mux, "/api/mysql/row", map[string]any{
		"connId": conn.ID, "database": "kite_shop", "table": "kite_ext_tmp", "action": "insert",
		"values": map[string]any{"name": "alice", "score": 10},
	})
	if code != 200 {
		t.Fatalf("row insert: %d %v", code, out)
	}
	newID := fmt.Sprint(out["lastInsertId"])
	code, out = livePOST(t, mux, "/api/mysql/row", map[string]any{
		"connId": conn.ID, "database": "kite_shop", "table": "kite_ext_tmp", "action": "update",
		"where":  map[string]any{"id": newID},
		"values": map[string]any{"score": 20, "note": nil},
	})
	if code != 200 || fmt.Sprint(out["rowsAffected"]) != "1" {
		t.Fatalf("row update: %d %v", code, out)
	}
	code, out = livePOST(t, mux, "/api/mysql/query", map[string]any{"connId": conn.ID, "database": "kite_shop", "sql": "SELECT name, score, note FROM kite_ext_tmp WHERE id = " + newID})
	rows := out["rows"].([]any)
	if code != 200 || len(rows) != 1 || fmt.Sprint(rows[0].([]any)[1]) != "20" || rows[0].([]any)[2] != nil {
		t.Fatalf("row verify: %d %v", code, out)
	}
	// 缺条件 / 缺主键 / 只读 都拒绝
	if c, _ := livePOST(t, mux, "/api/mysql/row", map[string]any{"connId": conn.ID, "database": "kite_shop", "table": "kite_ext_tmp", "action": "delete", "where": map[string]any{}}); c != 400 {
		t.Fatalf("delete without where should 400, got %d", c)
	}
	if c, _ := livePOST(t, mux, "/api/mysql/row", map[string]any{"connId": conn.ID, "database": "kite_shop", "table": "kite_ext_tmp", "action": "delete", "where": map[string]any{"name": "alice"}}); c != 400 {
		t.Fatalf("delete without pk should 400, got %d", c)
	}
	if c, _ := livePOST(t, mux, "/api/mysql/row", map[string]any{"connId": conn.ID, "database": "kite_shop", "table": "kite_ext_tmp", "action": "delete", "readOnly": true, "where": map[string]any{"id": newID}}); c != 400 {
		t.Fatalf("readOnly row delete should 400, got %d", c)
	}
	code, out = livePOST(t, mux, "/api/mysql/row", map[string]any{"connId": conn.ID, "database": "kite_shop", "table": "kite_ext_tmp", "action": "delete", "where": map[string]any{"id": newID}})
	if code != 200 || fmt.Sprint(out["rowsAffected"]) != "1" {
		t.Fatalf("row delete: %d %v", code, out)
	}

	// 6. 批量导入行（CSV 导入用）
	code, out = livePOST(t, mux, "/api/mysql/import-rows", map[string]any{
		"connId": conn.ID, "database": "kite_shop", "table": "kite_ext_tmp",
		"columns": []string{"name", "score"},
		"rows":    [][]any{{"b1", "1"}, {"b2", "2"}, {"b3", nil}},
	})
	if code != 200 || fmt.Sprint(out["inserted"]) != "3" {
		t.Fatalf("import-rows: %d %v", code, out)
	}

	// 7. 导出（表）
	code, out = livePOST(t, mux, "/api/mysql/export", map[string]any{
		"connId": conn.ID, "database": "kite_shop", "tables": []string{"kite_ext_tmp"}, "withData": true, "withDrop": true,
	})
	if code != 200 {
		t.Fatalf("export: %d %v", code, out)
	}
	dump, _ := out["sql"].(string)
	for _, want := range []string{"DROP TABLE IF EXISTS `kite_ext_tmp`", "CREATE TABLE `kite_ext_tmp`", "INSERT INTO `kite_ext_tmp`", "'b1'", "'b3'"} {
		if !strings.Contains(dump, want) {
			t.Fatalf("export sql missing %q:\n%s", want, dump)
		}
	}

	// 8. 导入脚本：清空后回灌导出内容
	code, out = livePOST(t, mux, "/api/mysql/import", map[string]any{
		"connId": conn.ID, "database": "kite_shop",
		"sql": "DELETE FROM kite_ext_tmp;\n" + dump,
	})
	if code != 200 || fmt.Sprint(out["failedIndex"]) != "0" {
		t.Fatalf("import: %d %v", code, out)
	}
	code, out = livePOST(t, mux, "/api/mysql/query", map[string]any{"connId": conn.ID, "database": "kite_shop", "sql": "SELECT COUNT(*) FROM kite_ext_tmp"})
	if n := fmt.Sprint(out["rows"].([]any)[0].([]any)[0]); code != 200 || n != "3" {
		t.Fatalf("import verify count = %v (%d %v)", n, code, out)
	}
	// 脚本有错时报告失败位置
	code, out = livePOST(t, mux, "/api/mysql/import", map[string]any{"connId": conn.ID, "database": "kite_shop", "sql": "SELECT 1; SELECT * FROM no_such_kite_table;"})
	if code != 200 || fmt.Sprint(out["failedIndex"]) != "2" || !strings.Contains(fmt.Sprint(out["error"]), "no_such_kite_table") {
		t.Fatalf("import error report: %d %v", code, out)
	}

	// 9. 服务器状态 / 进程列表
	code, out = livePOST(t, mux, "/api/mysql/status", map[string]any{"connId": conn.ID})
	if code != 200 {
		t.Fatalf("status: %d %v", code, out)
	}
	server, _ := out["server"].(map[string]any)
	if !strings.Contains(fmt.Sprint(server["version"]), "8.") {
		t.Fatalf("status server = %v", server)
	}
	if !strings.Contains(fmt.Sprint(out["databases"]), "kite_shop") {
		t.Fatalf("status databases = %v", out["databases"])
	}
	code, out = livePOST(t, mux, "/api/mysql/processlist", map[string]any{"connId": conn.ID})
	if code != 200 || len(out["processes"].([]any)) == 0 {
		t.Fatalf("processlist: %d %v", code, out)
	}
	if c, _ := livePOST(t, mux, "/api/mysql/kill", map[string]any{"connId": conn.ID, "processId": 0}); c != 400 {
		t.Fatalf("kill invalid id should 400, got %d", c)
	}

	// 10. 多语句 / 少报错 / maxRows / 只读
	code, out = livePOST(t, mux, "/api/mysql/query", map[string]any{
		"connId": conn.ID, "database": "kite_shop",
		"sql": "SELECT 1 AS a; SELECT 2 AS b; SELECT * FROM no_such_kite_table;",
	})
	if code != 200 || out["multi"] != true {
		t.Fatalf("multi query: %d %v", code, out)
	}
	results, _ := out["results"].([]any)
	if len(results) != 3 {
		t.Fatalf("multi results = %d: %v", len(results), results)
	}
	if fmt.Sprint(results[0].(map[string]any)["rows"].([]any)[0].([]any)[0]) != "1" {
		t.Fatalf("multi first result = %v", results[0])
	}
	if errText, _ := results[2].(map[string]any)["error"].(string); !strings.Contains(errText, "no_such_kite_table") {
		t.Fatalf("multi third error = %v", results[2])
	}
	// 多语句里的注释与引号内分号
	code, out = livePOST(t, mux, "/api/mysql/query", map[string]any{
		"connId": conn.ID, "database": "kite_shop",
		"sql": "SELECT 'a;b' AS s -- 注释里的 ; 不算分隔\n; /* ; */ SELECT 2 AS t;",
	})
	results, _ = out["results"].([]any)
	if code != 200 || len(results) != 2 || fmt.Sprint(results[0].(map[string]any)["rows"].([]any)[0].([]any)[0]) != "a;b" {
		t.Fatalf("multi quotes/comments: %d %v", code, out)
	}
	// 多语句复用同一连接：会话变量跨语句可见；事务可回滚
	code, out = livePOST(t, mux, "/api/mysql/query", map[string]any{"connId": conn.ID, "database": "kite_shop", "sql": "SET @kite_var = 42; SELECT @kite_var AS v;"})
	if res, _ := out["results"].([]any); code != 200 || len(res) != 2 || fmt.Sprint(res[1].(map[string]any)["rows"].([]any)[0].([]any)[0]) != "42" {
		t.Fatalf("multi-statement session var: %d %v", code, out)
	}
	code, out = livePOST(t, mux, "/api/mysql/query", map[string]any{
		"connId": conn.ID, "database": "kite_shop",
		"sql": "START TRANSACTION; INSERT INTO kite_ext_tmp (name, score) VALUES ('tx_rollback', 99); ROLLBACK; SELECT COUNT(*) AS n FROM kite_ext_tmp WHERE name = 'tx_rollback';",
	})
	if res, _ := out["results"].([]any); code != 200 || len(res) != 4 || fmt.Sprint(res[3].(map[string]any)["rows"].([]any)[0].([]any)[0]) != "0" {
		t.Fatalf("multi-statement transaction rollback: %d %v", code, out)
	}
	code, out = livePOST(t, mux, "/api/mysql/query", map[string]any{"connId": conn.ID, "database": "kite_shop", "sql": "SELECT * FROM orders ORDER BY id", "maxRows": 2})
	if code != 200 || len(out["rows"].([]any)) != 2 || out["hasMore"] != true || out["truncated"] != true {
		t.Fatalf("maxRows: %d %v", code, out)
	}
	if c, o := livePOST(t, mux, "/api/mysql/query", map[string]any{"connId": conn.ID, "database": "kite_shop", "sql": "DROP TABLE kite_ext_tmp", "readOnly": true}); c != 400 || !strings.Contains(fmt.Sprint(o["error"]), "只读") {
		t.Fatalf("readOnly drop should 400: %d %v", c, o)
	}
	if c, _ := livePOST(t, mux, "/api/mysql/query", map[string]any{"connId": conn.ID, "database": "kite_shop", "sql": "SELECT 1; DROP TABLE kite_ext_tmp", "readOnly": true}); c != 400 {
		t.Fatalf("readOnly multi containing write should 400, got %d", c)
	}

	// 11. 取消查询：SLEEP 1 秒的查询在 100ms 后取消
	cancelled := false
	done := make(chan map[string]any, 1)
	go func() {
		b, _ := json.Marshal(map[string]any{"connId": conn.ID, "database": "kite_shop", "sql": "SELECT SLEEP(5)", "queryId": "live-cancel-1"})
		r := httptest.NewRequest(http.MethodPost, "/api/mysql/query", bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var m map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &m)
		m["_code"] = float64(w.Code)
		done <- m
	}()
	time.Sleep(150 * time.Millisecond)
	code, out = livePOST(t, mux, "/api/mysql/cancel", map[string]any{"queryId": "live-cancel-1"})
	if code == 200 && out["cancelled"] == true {
		cancelled = true
	}
	select {
	case res := <-done:
		if !cancelled {
			t.Fatalf("cancel not acknowledged: %v", out)
		}
		if fmt.Sprint(res["error"]) != "查询已取消" {
			t.Fatalf("cancel result = %v", res)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancel did not interrupt query in time")
	}

	// 12. 删除表 / 建库删库
	code, out = livePOST(t, mux, "/api/mysql/alter-table", map[string]any{"connId": conn.ID, "database": "kite_shop", "table": "kite_ext_tmp", "action": "drop"})
	if code != 200 {
		t.Fatalf("drop table: %d %v", code, out)
	}
	code, out = livePOST(t, mux, "/api/mysql/database", map[string]any{"connId": conn.ID, "action": "create", "name": "kite_ext_db"})
	if code != 200 {
		t.Fatalf("create database: %d %v", code, out)
	}
	t.Cleanup(func() {
		livePOST(t, mux, "/api/mysql/database", map[string]any{"connId": conn.ID, "action": "drop", "name": "kite_ext_db"})
	})
	code, out = livePOST(t, mux, "/api/mysql/database", map[string]any{"connId": conn.ID, "action": "drop", "name": "kite_ext_db"})
	if code != 200 {
		t.Fatalf("drop database: %d %v", code, out)
	}

	// 12.5 SSH 隧道：通过 VM 的 SSH 跳板机连接 VM 本机 MySQL（测试连接 + 保存连接后复用连接池）
	sshPass := liveHost("KITE_MYSQL_SSH_PASS", "mgh99999")
	code, out = livePOST(t, mux, "/api/mysql/test", map[string]any{
		"host": "127.0.0.1", "port": 3306, "user": "root", "password": pass,
		"sshHost": host, "sshPort": 22, "sshUser": "root", "sshPassword": sshPass,
	})
	if code != 200 || out["ok"] != true {
		t.Fatalf("ssh tunnel test: %d %v", code, out)
	}
	code, out = livePOST(t, mux, "/api/mysql/conns", map[string]any{
		"name": "live-ssh", "host": "127.0.0.1", "port": 3306, "user": "root", "password": pass, "database": "kite_shop",
		"sshHost": host, "sshPort": 22, "sshUser": "root", "sshPassword": sshPass,
	})
	if code != 200 {
		t.Fatalf("save ssh conn: %d %v", code, out)
	}
	saved := out["conn"].(map[string]any)
	if saved["hasSshPassword"] != true || saved["sshPassword"] != nil {
		t.Fatalf("ssh conn sanitize failed: %v", saved)
	}
	sshID, _ := saved["id"].(string)
	if sshID == "" {
		t.Fatalf("ssh conn id missing: %v", saved)
	}
	t.Cleanup(func() { livePOST(t, mux, "/api/mysql/conns?id="+sshID, nil) })
	code, out = livePOST(t, mux, "/api/mysql/query", map[string]any{"connId": sshID, "database": "kite_shop", "sql": "SELECT COUNT(*) AS n FROM orders"})
	if code != 200 || fmt.Sprint(out["rows"].([]any)[0].([]any)[0]) != "10" {
		t.Fatalf("ssh query: %d %v", code, out)
	}
	// 删除连接应清理该连接（closeMySQLPool），避免后续测试复用旧隧道
	req, _ := http.NewRequest(http.MethodDelete, "/api/mysql/conns?id="+sshID, nil)
	req.Header.Set("Content-Type", "application/json")
	wrec := httptest.NewRecorder()
	mux.ServeHTTP(wrec, req)
	if wrec.Code != 200 {
		t.Fatalf("delete ssh conn: %d %s", wrec.Code, wrec.Body.String())
	}

	// 13. AI 动作：解释 / 优化（带 EXPLAIN）/ 修复（mock 上游，不依赖外部模型）
	var gotBodies []string
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		gotBodies = append(gotBodies, string(body))
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(string(body), "修正后的可执行 SQL") {
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"\u0060\u0060\u0060sql\nSELECT COUNT(*) FROM orders WHERE status = '\u5df2\u5b8c\u6210';\n\u0060\u0060\u0060"}}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"## \u5206\u6790\n\u8fd9\u6761 SQL \u4f1a\u5168\u8868\u626b\u63cf\u3002"}}]}`)
	}))
	defer llmSrv.Close()
	if _, err := updateConfig(func(c *AppConfig) {
		c.LLMProfiles = []LLMProfile{{ID: "mock", Name: "Mock", BaseURL: llmSrv.URL + "/v1", Model: "mock-model", APIKey: "sk-x"}}
		c.DefaultLLMID = "mock"
		c.LLM = LLMConfig{}
	}); err != nil {
		t.Fatal(err)
	}
	code, out = livePOST(t, mux, "/api/mysql/generate", map[string]any{
		"connId": conn.ID, "database": "kite_shop", "action": "explain",
		"sql": "SELECT status, COUNT(*) FROM orders GROUP BY status",
	})
	if code != 200 || !strings.Contains(fmt.Sprint(out["text"]), "全表扫描") {
		t.Fatalf("ai explain: %d %v", code, out)
	}
	code, out = livePOST(t, mux, "/api/mysql/generate", map[string]any{
		"connId": conn.ID, "database": "kite_shop", "action": "optimize",
		"sql": "SELECT status, COUNT(*) FROM orders GROUP BY status",
	})
	if code != 200 || !strings.Contains(fmt.Sprint(out["text"]), "分析") {
		t.Fatalf("ai optimize: %d %v", code, out)
	}
	last := gotBodies[len(gotBodies)-1]
	if !strings.Contains(last, "EXPLAIN") && !strings.Contains(last, "orders") {
		t.Fatalf("optimize prompt missing schema/explain: %s", last)
	}
	code, out = livePOST(t, mux, "/api/mysql/generate", map[string]any{
		"connId": conn.ID, "database": "kite_shop", "action": "fix",
		"sql": "SELECT COUNT(*) FROM orders WHERE status = '已完成'", "error": "Unknown column 'status' in 'where clause'",
	})
	if code != 200 {
		t.Fatalf("ai fix: %d %v", code, out)
	}
	if sqlText, _ := out["sql"].(string); !strings.HasPrefix(strings.ToUpper(sqlText), "SELECT COUNT(*)") || strings.Contains(sqlText, "```") {
		t.Fatalf("ai fix sql = %q", out["sql"])
	}
}
