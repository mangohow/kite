package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// 真实服务端到端测试：默认跳过，设置 KITE_LIVE=1 后连接 KITE_MYSQL_HOST / KITE_REDIS_HOST
// （默认 192.0.2.10，账号 root / 密码 kite-test-pass）验证完整链路。
//
//	KITE_LIVE=1 go test -run TestLive -v .
func liveEnv(t *testing.T) {
	t.Helper()
	if os.Getenv("KITE_LIVE") != "1" {
		t.Skip("set KITE_LIVE=1 to run tests against real MySQL/Redis")
	}
	old := configDirOverride
	configDirOverride = t.TempDir()
	t.Cleanup(func() {
		closeMySQLPool()
		configDirOverride = old
	})
	initConfig()
}

func liveHost(env, def string) string {
	if v := os.Getenv(env); v != "" {
		return v
	}
	return def
}

func livePOST(t *testing.T, mux *http.ServeMux, path string, body any) (int, map[string]any) {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestLiveMySQL(t *testing.T) {
	liveEnv(t)
	host := liveHost("KITE_MYSQL_HOST", "192.0.2.10")
	pass := liveHost("KITE_MYSQL_PASS", "kite-test-pass")

	conn := MySQLConn{
		ID: "live-mysql", Name: "live", Host: host, Port: 3306,
		User: "root", Password: pass, Database: "kite_shop",
	}
	if _, err := updateConfig(func(c *AppConfig) { c.MySQLConns = []MySQLConn{conn} }); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	registerMySQLRoutes(mux)

	// 1. 测试连接
	code, out := livePOST(t, mux, "/api/mysql/test", conn)
	if code != 200 || out["ok"] != true {
		t.Fatalf("test: %d %v", code, out)
	}

	// 2. 数据库列表
	code, out = livePOST(t, mux, "/api/mysql/databases", map[string]any{"connId": conn.ID})
	if code != 200 {
		t.Fatalf("databases: %d %v", code, out)
	}
	dbs := fmt.Sprint(out["databases"])
	if !strings.Contains(dbs, "kite_shop") || !strings.Contains(dbs, "kite_analytics") {
		t.Fatalf("databases = %v", out["databases"])
	}

	// 3. 表列表（含注释）
	code, out = livePOST(t, mux, "/api/mysql/tables", map[string]any{"connId": conn.ID, "database": "kite_shop"})
	if code != 200 {
		t.Fatalf("tables: %d %v", code, out)
	}
	tables, _ := out["tables"].([]any)
	names := map[string]string{}
	for _, x := range tables {
		m, _ := x.(map[string]any)
		names[fmt.Sprint(m["name"])] = fmt.Sprint(m["comment"])
	}
	for _, want := range []string{"users", "products", "orders"} {
		if _, ok := names[want]; !ok {
			t.Fatalf("table %s missing: %v", want, names)
		}
	}
	if names["orders"] != "订单表" {
		t.Errorf("table comment = %q, want 订单表", names["orders"])
	}

	// 4. 列信息
	code, out = livePOST(t, mux, "/api/mysql/columns", map[string]any{"connId": conn.ID, "database": "kite_shop", "table": "orders"})
	if code != 200 {
		t.Fatalf("columns: %d %v", code, out)
	}
	colsJSON, _ := json.Marshal(out["columns"])
	for _, want := range []string{"order_no", "total_amount", "status", "订单状态", "enum("} {
		if !strings.Contains(string(colsJSON), want) {
			t.Errorf("columns missing %q: %s", want, colsJSON)
		}
	}

	// 5. 聚合查询
	code, out = livePOST(t, mux, "/api/mysql/query", map[string]any{
		"connId": conn.ID, "database": "kite_shop",
		"sql": "SELECT status, COUNT(*) AS cnt, SUM(total_amount) AS amount FROM orders GROUP BY status ORDER BY status",
	})
	if code != 200 {
		t.Fatalf("query: %d %v", code, out)
	}
	rows, _ := out["rows"].([]any)
	if len(rows) != 5 {
		t.Fatalf("want 5 status groups, got %d: %v", len(rows), rows)
	}
	wantCounts := map[string]float64{"cancelled": 1, "done": 3, "paid": 2, "pending": 2, "shipped": 2}
	for _, x := range rows {
		r, _ := x.([]any)
		st := fmt.Sprint(r[0])
		cnt, _ := r[1].(float64)
		if wantCounts[st] != cnt {
			t.Errorf("status %s count = %v, want %v", st, cnt, wantCounts[st])
		}
	}
	if ms, _ := out["durationMs"].(float64); ms < 0 {
		t.Errorf("durationMs invalid: %v", out["durationMs"])
	}

	// 6. 多表 JOIN + NULL
	code, out = livePOST(t, mux, "/api/mysql/query", map[string]any{
		"connId": conn.ID, "database": "kite_shop",
		"sql": "SELECT u.username, COUNT(o.id) AS orders, COALESCE(SUM(o.total_amount), 0) AS spent FROM users u LEFT JOIN orders o ON o.user_id = u.id GROUP BY u.id ORDER BY spent DESC, u.username LIMIT 3",
	})
	if code != 200 {
		t.Fatalf("join: %d %v", code, out)
	}
	rows, _ = out["rows"].([]any)
	if len(rows) != 3 {
		t.Fatalf("join rows = %d: %v", len(rows), rows)
	}
	top, _ := rows[0].([]any)
	if fmt.Sprint(top[0]) != "erin" {
		t.Errorf("top spender = %v, want erin", top[0])
	}

	// 7. 表结构 + 索引
	code, out = livePOST(t, mux, "/api/mysql/ddl", map[string]any{"connId": conn.ID, "database": "kite_shop", "table": "orders"})
	if code != 200 {
		t.Fatalf("ddl: %d %v", code, out)
	}
	ddl, _ := out["ddl"].(string)
	if !strings.Contains(ddl, "CREATE TABLE `orders`") || !strings.Contains(ddl, "idx_status_created") {
		t.Errorf("unexpected ddl: %s", ddl)
	}
	idx, _ := out["indexes"].([]any)
	if len(idx) < 4 {
		t.Errorf("want >=4 index rows, got %d", len(idx))
	}

	// 8. DML：建表 / 插入 / 更新 / 查询 / 删除（失败也必须清理）
	_, _ = livePOST(t, mux, "/api/mysql/query", map[string]any{"connId": conn.ID, "database": "kite_shop", "sql": "DROP TABLE IF EXISTS e2e_tmp"})
	t.Cleanup(func() {
		livePOST(t, mux, "/api/mysql/query", map[string]any{"connId": conn.ID, "database": "kite_shop", "sql": "DROP TABLE IF EXISTS e2e_tmp"})
	})
	steps := []struct {
		sql      string
		affected float64
	}{
		{"CREATE TABLE e2e_tmp (id INT PRIMARY KEY AUTO_INCREMENT, name VARCHAR(32), note VARCHAR(64)) COMMENT='e2e 临时表'", 0},
		{"INSERT INTO e2e_tmp (name, note) VALUES ('alice', 'first'), ('bob', NULL)", 2},
		{"UPDATE e2e_tmp SET note = 'updated' WHERE name = 'bob'", 1},
	}
	for _, s := range steps {
		code, out = livePOST(t, mux, "/api/mysql/query", map[string]any{"connId": conn.ID, "database": "kite_shop", "sql": s.sql})
		if code != 200 {
			t.Fatalf("%s: %d %v", s.sql, code, out)
		}
		if aff, _ := out["rowsAffected"].(float64); aff != s.affected {
			t.Errorf("%s: rowsAffected = %v, want %v", s.sql, out["rowsAffected"], s.affected)
		}
	}
	code, out = livePOST(t, mux, "/api/mysql/query", map[string]any{"connId": conn.ID, "database": "kite_shop", "sql": "SELECT name, note FROM e2e_tmp ORDER BY id"})
	if code != 200 {
		t.Fatalf("select e2e_tmp: %d %v", code, out)
	}
	rows, _ = out["rows"].([]any)
	if len(rows) != 2 {
		t.Fatalf("e2e_tmp rows = %d", len(rows))
	}
	second, _ := rows[1].([]any)
	if second[1] != "updated" {
		t.Errorf("updated row = %v", second)
	}

	// 9. 错误 SQL 返回明确错误
	code, out = livePOST(t, mux, "/api/mysql/query", map[string]any{"connId": conn.ID, "database": "kite_shop", "sql": "SELECT * FROM no_such_table"})
	if code != 400 || !strings.Contains(fmt.Sprint(out["error"]), "no_such_table") {
		t.Errorf("bad sql: code=%d out=%v", code, out)
	}
}

func TestLiveRedis(t *testing.T) {
	liveEnv(t)
	host := liveHost("KITE_REDIS_HOST", "192.0.2.10")
	pass := liveHost("KITE_REDIS_PASS", "kite-test-pass")

	conn := RedisConn{ID: "live-redis", Name: "live", Host: host, Port: 6379, Password: pass}
	if _, err := updateConfig(func(c *AppConfig) { c.RedisConns = []RedisConn{conn} }); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	registerRedisRoutes(mux)

	// 1. 测试连接
	code, out := livePOST(t, mux, "/api/redis/test", conn)
	if code != 200 || out["ok"] != true {
		t.Fatalf("test: %d %v", code, out)
	}

	// 2. DB 概览
	code, out = livePOST(t, mux, "/api/redis/databases", map[string]any{"connId": conn.ID})
	if code != 200 {
		t.Fatalf("databases: %d %v", code, out)
	}
	dbs, _ := out["databases"].([]any)
	if len(dbs) == 0 {
		t.Fatalf("no databases: %v", out)
	}
	db0, _ := dbs[0].(map[string]any)
	if k, _ := db0["keys"].(float64); k < 14 {
		t.Errorf("db0 keys = %v, want >= 14", db0["keys"])
	}
	if e, _ := db0["expires"].(float64); e < 4 {
		t.Errorf("db0 expires = %v, want >= 4", db0["expires"])
	}

	// 3. SCAN 模式匹配
	code, out = livePOST(t, mux, "/api/redis/scan", map[string]any{"connId": conn.ID, "db": 0, "pattern": "user:*", "cursor": "0"})
	if code != 200 {
		t.Fatalf("scan: %d %v", code, out)
	}
	keys, _ := out["keys"].([]any)
	if len(keys) < 4 {
		t.Fatalf("scan user:* = %d keys: %v", len(keys), out)
	}
	types := map[string]string{}
	for _, x := range keys {
		m, _ := x.(map[string]any)
		types[fmt.Sprint(m["key"])] = fmt.Sprint(m["type"])
	}
	for k, want := range map[string]string{
		"user:1001:profile":  "string",
		"user:1001:hash":     "hash",
		"user:1001:timeline": "list",
	} {
		if types[k] != want {
			t.Errorf("type of %s = %q, want %s", k, types[k], want)
		}
	}

	// 4. Key 详情：各类型
	keyTests := []struct {
		key      string
		wantType string
		check    func(resp map[string]any) string
	}{
		{"user:1001:profile", "string", func(r map[string]any) string {
			if s, _ := r["value"].(string); strings.Contains(s, `"Alice"`) {
				return ""
			}
			return fmt.Sprintf("value=%v", r["value"])
		}},
		{"user:1001:hash", "hash", func(r map[string]any) string {
			if n, _ := r["length"].(float64); n == 4 {
				return ""
			}
			return fmt.Sprintf("length=%v", r["length"])
		}},
		{"user:1001:timeline", "list", func(r map[string]any) string {
			if n, _ := r["length"].(float64); n == 3 {
				return ""
			}
			return fmt.Sprintf("length=%v", r["length"])
		}},
		{"tag:go", "set", func(r map[string]any) string {
			if n, _ := r["length"].(float64); n == 3 {
				return ""
			}
			return fmt.Sprintf("length=%v", r["length"])
		}},
		{"rank:score", "zset", func(r map[string]any) string {
			items, _ := r["items"].([]any)
			if len(items) != 5 {
				return fmt.Sprintf("items=%v", r["items"])
			}
			first, _ := items[0].(map[string]any)
			if first["member"] != "erin" || first["score"] != float64(60) {
				return fmt.Sprintf("first=%v", first)
			}
			return ""
		}},
		{"events:order", "stream", func(r map[string]any) string {
			items, _ := r["items"].([]any)
			if len(items) != 3 {
				return fmt.Sprintf("items=%v", r["items"])
			}
			return ""
		}},
	}
	for _, kt := range keyTests {
		code, out = livePOST(t, mux, "/api/redis/key", map[string]any{"connId": conn.ID, "db": 0, "key": kt.key})
		if code != 200 {
			t.Errorf("key %s: %d %v", kt.key, code, out)
			continue
		}
		if fmt.Sprint(out["type"]) != kt.wantType {
			t.Errorf("key %s type = %v, want %s", kt.key, out["type"], kt.wantType)
			continue
		}
		if msg := kt.check(out); msg != "" {
			t.Errorf("key %s: %s", kt.key, msg)
		}
	}

	// 5. 原始命令控制台
	code, out = livePOST(t, mux, "/api/redis/cmd", map[string]any{"connId": conn.ID, "db": 0, "command": `SET e2e:cmd "hello world" EX 60`})
	if code != 200 {
		t.Fatalf("cmd SET: %d %v", code, out)
	}
	code, out = livePOST(t, mux, "/api/redis/cmd", map[string]any{"connId": conn.ID, "db": 0, "command": "GET e2e:cmd"})
	if code != 200 || out["result"] != "hello world" {
		t.Fatalf("cmd GET: %d %v", code, out)
	}
	code, out = livePOST(t, mux, "/api/redis/cmd", map[string]any{"connId": conn.ID, "db": 0, "command": "HSET e2e:hash f1 v1 f2 v2"})
	if code != 200 || fmt.Sprint(out["result"]) != "2" {
		t.Fatalf("cmd HSET: %d %v", code, out)
	}
	code, out = livePOST(t, mux, "/api/redis/cmd", map[string]any{"connId": conn.ID, "db": 0, "command": "NOSUCHCMD"})
	if code != 400 {
		t.Errorf("unknown cmd should fail: %d %v", code, out)
	}

	// 6. 新建 String（带 TTL）→ 删除
	code, out = livePOST(t, mux, "/api/redis/set", map[string]any{"connId": conn.ID, "db": 0, "key": "e2e:set", "value": "v", "ttl": 30})
	if code != 200 {
		t.Fatalf("set: %d %v", code, out)
	}
	_, out = livePOST(t, mux, "/api/redis/key", map[string]any{"connId": conn.ID, "db": 0, "key": "e2e:set"})
	if out["value"] != "v" {
		t.Errorf("set value = %v", out["value"])
	}
	if ttl, _ := out["ttl"].(float64); ttl <= 0 || ttl > 30 {
		t.Errorf("set ttl = %v, want (0,30]", out["ttl"])
	}
	code, out = livePOST(t, mux, "/api/redis/delete", map[string]any{"connId": conn.ID, "db": 0, "keys": []string{"e2e:set", "e2e:cmd", "e2e:hash"}})
	if code != 200 {
		t.Fatalf("delete: %d %v", code, out)
	}
	if n, _ := out["deleted"].(float64); n != 3 {
		t.Errorf("deleted = %v, want 3", out["deleted"])
	}
	_, out = livePOST(t, mux, "/api/redis/key", map[string]any{"connId": conn.ID, "db": 0, "key": "e2e:set"})
	if out["exists"] != false {
		t.Errorf("deleted key still exists: %v", out)
	}
}
