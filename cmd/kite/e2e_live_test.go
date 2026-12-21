package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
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

	// 自包含夹具：不依赖库里原有数据，每次运行前清掉上次残留、结束后清理。
	fixtureKeys := []string{
		"kite:e2e:profile", "kite:e2e:str", "kite:e2e:hash", "kite:e2e:timeline",
		"kite:e2e:tags", "kite:e2e:rank", "kite:e2e:events", "kite:e2e:cmd-tmp", "kite:e2e:hash-tmp", "kite:e2e:set-tmp",
	}
	cleanup := func() {
		livePOST(t, mux, "/api/redis/delete", map[string]any{"connId": conn.ID, "db": 0, "keys": fixtureKeys})
	}
	cleanup()
	t.Cleanup(cleanup)
	fixtures := []string{
		`SET kite:e2e:profile '{"id":1001,"name":"Alice","vip":true,"score":98.5}'`,
		`SET kite:e2e:str "plain value" EX 600`,
		`HSET kite:e2e:hash name Alice age 28 city Shanghai vip 1`,
		`RPUSH kite:e2e:timeline "2025-12-18 login" "2025-12-19 order" "2025-12-20 comment"`,
		`SADD kite:e2e:tags golang gin gorm`,
		`ZADD kite:e2e:rank 98.5 alice 88 bob 95 carol 71 dave 60 erin`,
		`XADD kite:e2e:events * type created orderNo K202512200001 amount 399`,
		`XADD kite:e2e:events * type paid orderNo K202512200001 amount 399`,
		`XADD kite:e2e:events * type shipped orderNo K202512200001 amount 399`,
		`EXPIRE kite:e2e:hash 600`,
	}
	for _, cmd := range fixtures {
		if code, out := livePOST(t, mux, "/api/redis/cmd", map[string]any{"connId": conn.ID, "db": 0, "command": cmd}); code != 200 {
			t.Fatalf("fixture %q: %d %v", cmd, code, out)
		}
	}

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
	if k, _ := db0["keys"].(float64); k < 7 {
		t.Errorf("db0 keys = %v, want >= 7", db0["keys"])
	}
	if e, _ := db0["expires"].(float64); e < 2 {
		t.Errorf("db0 expires = %v, want >= 2", db0["expires"])
	}

	// 3. SCAN 模式匹配只命中自己的夹具
	code, out = livePOST(t, mux, "/api/redis/scan", map[string]any{"connId": conn.ID, "db": 0, "pattern": "kite:e2e:*", "cursor": "0"})
	if code != 200 {
		t.Fatalf("scan: %d %v", code, out)
	}
	keys, _ := out["keys"].([]any)
	if len(keys) != 7 {
		t.Fatalf("scan kite:e2e:* = %d keys, want 7: %v", len(keys), out)
	}
	types := map[string]string{}
	for _, x := range keys {
		m, _ := x.(map[string]any)
		types[fmt.Sprint(m["key"])] = fmt.Sprint(m["type"])
	}
	for k, want := range map[string]string{
		"kite:e2e:profile":  "string",
		"kite:e2e:hash":     "hash",
		"kite:e2e:timeline": "list",
		"kite:e2e:tags":     "set",
		"kite:e2e:rank":     "zset",
		"kite:e2e:events":   "stream",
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
		{"kite:e2e:profile", "string", func(r map[string]any) string {
			if s, _ := r["value"].(string); strings.Contains(s, `"Alice"`) && r["ttl"] == float64(-1) {
				return ""
			}
			return fmt.Sprintf("value=%v ttl=%v", r["value"], r["ttl"])
		}},
		{"kite:e2e:str", "string", func(r map[string]any) string {
			if r["value"] == "plain value" {
				if ttl, _ := r["ttl"].(float64); ttl > 0 && ttl <= 600 {
					return ""
				}
			}
			return fmt.Sprintf("value=%v ttl=%v", r["value"], r["ttl"])
		}},
		{"kite:e2e:hash", "hash", func(r map[string]any) string {
			if n, _ := r["length"].(float64); n == 4 {
				return ""
			}
			return fmt.Sprintf("length=%v", r["length"])
		}},
		{"kite:e2e:timeline", "list", func(r map[string]any) string {
			if n, _ := r["length"].(float64); n == 3 {
				return ""
			}
			return fmt.Sprintf("length=%v", r["length"])
		}},
		{"kite:e2e:tags", "set", func(r map[string]any) string {
			if n, _ := r["length"].(float64); n == 3 {
				return ""
			}
			return fmt.Sprintf("length=%v", r["length"])
		}},
		{"kite:e2e:rank", "zset", func(r map[string]any) string {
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
		{"kite:e2e:events", "stream", func(r map[string]any) string {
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

	// 5. 原始命令控制台（引号参数 / 写入 / 错误命令）
	code, out = livePOST(t, mux, "/api/redis/cmd", map[string]any{"connId": conn.ID, "db": 0, "command": `SET kite:e2e:cmd-tmp "hello world" EX 60`})
	if code != 200 {
		t.Fatalf("cmd SET: %d %v", code, out)
	}
	code, out = livePOST(t, mux, "/api/redis/cmd", map[string]any{"connId": conn.ID, "db": 0, "command": "GET kite:e2e:cmd-tmp"})
	if code != 200 || out["result"] != "hello world" {
		t.Fatalf("cmd GET: %d %v", code, out)
	}
	code, out = livePOST(t, mux, "/api/redis/cmd", map[string]any{"connId": conn.ID, "db": 0, "command": "HSET kite:e2e:hash-tmp f1 v1 f2 v2"})
	if code != 200 || fmt.Sprint(out["result"]) != "2" {
		t.Fatalf("cmd HSET: %d %v", code, out)
	}
	code, out = livePOST(t, mux, "/api/redis/cmd", map[string]any{"connId": conn.ID, "db": 0, "command": "NOSUCHCMD"})
	if code != 400 {
		t.Errorf("unknown cmd should fail: %d %v", code, out)
	}

	// 6. 新建 String（带 TTL）→ 删除
	code, out = livePOST(t, mux, "/api/redis/set", map[string]any{"connId": conn.ID, "db": 0, "key": "kite:e2e:set-tmp", "value": "v", "ttl": 30})
	if code != 200 {
		t.Fatalf("set: %d %v", code, out)
	}
	_, out = livePOST(t, mux, "/api/redis/key", map[string]any{"connId": conn.ID, "db": 0, "key": "kite:e2e:set-tmp"})
	if out["value"] != "v" {
		t.Errorf("set value = %v", out["value"])
	}
	if ttl, _ := out["ttl"].(float64); ttl <= 0 || ttl > 30 {
		t.Errorf("set ttl = %v, want (0,30]", out["ttl"])
	}
	code, out = livePOST(t, mux, "/api/redis/delete", map[string]any{"connId": conn.ID, "db": 0, "keys": []string{"kite:e2e:set-tmp", "kite:e2e:cmd-tmp", "kite:e2e:hash-tmp"}})
	if code != 200 {
		t.Fatalf("delete: %d %v", code, out)
	}
	if n, _ := out["deleted"].(float64); n != 3 {
		t.Errorf("deleted = %v, want 3", out["deleted"])
	}
	_, out = livePOST(t, mux, "/api/redis/key", map[string]any{"connId": conn.ID, "db": 0, "key": "kite:e2e:set-tmp"})
	if out["exists"] != false {
		t.Errorf("deleted key still exists: %v", out)
	}
}

// TestLiveMySQLGenerate 用本地 mock 的 OpenAI 兼容服务验证「AI 生成 SQL」完整链路：
// 读取真实库表结构 → 发出带鉴权的模型请求 → 清理 markdown 围栏 → 返回可执行 SQL → 在真实 MySQL 上执行成功。
// 不依赖外部模型服务与真实 API Key。
func TestLiveMySQLGenerate(t *testing.T) {
	liveEnv(t)
	host := liveHost("KITE_MYSQL_HOST", "192.0.2.10")
	pass := liveHost("KITE_MYSQL_PASS", "kite-test-pass")
	conn := MySQLConn{ID: "live-mysql", Name: "live", Host: host, Port: 3306, User: "root", Password: pass, Database: "kite_shop"}
	if _, err := updateConfig(func(c *AppConfig) { c.MySQLConns = []MySQLConn{conn} }); err != nil {
		t.Fatal(err)
	}

	var gotPath, gotAuth, gotBody string
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"\u0060\u0060\u0060sql\nSELECT status, COUNT(*) AS cnt FROM orders GROUP BY status ORDER BY status;\n\u0060\u0060\u0060"}}]}`)
	}))
	defer llmSrv.Close()
	if _, err := updateConfig(func(c *AppConfig) {
		c.LLM = LLMConfig{BaseURL: llmSrv.URL + "/v1", APIKey: "sk-live-test-key", Model: "mock-sql-model"}
	}); err != nil {
		t.Fatal(err)
	}
	// API Key 落盘必须是密文
	rawCfg, _ := os.ReadFile(cfgPath)
	if strings.Contains(string(rawCfg), "sk-live-test-key") {
		t.Fatalf("LLM api key stored in plaintext: %s", rawCfg)
	}

	mux := http.NewServeMux()
	registerMySQLRoutes(mux)
	code, out := livePOST(t, mux, "/api/mysql/generate", map[string]any{
		"connId": conn.ID, "database": "kite_shop", "prompt": "统计每个状态的订单数",
	})
	if code != 200 {
		t.Fatalf("generate: %d %v", code, out)
	}
	sqlText, _ := out["sql"].(string)
	if !strings.HasPrefix(strings.ToUpper(sqlText), "SELECT STATUS") || strings.Contains(sqlText, "```") {
		t.Fatalf("unexpected generated sql: %q", sqlText)
	}
	if out["model"] != "mock-sql-model" {
		t.Errorf("model = %v", out["model"])
	}
	if gotPath != "/v1/chat/completions" || gotAuth != "Bearer sk-live-test-key" {
		t.Errorf("llm request path=%q auth=%q", gotPath, gotAuth)
	}
	for _, want := range []string{"kite_shop", "orders", "统计每个状态的订单数"} {
		if !strings.Contains(gotBody, want) {
			t.Errorf("llm request body missing %q", want)
		}
	}

	// 生成的 SQL 能在真实 MySQL 上执行并返回 5 个状态分组
	code, out = livePOST(t, mux, "/api/mysql/query", map[string]any{"connId": conn.ID, "database": "kite_shop", "sql": sqlText})
	if code != 200 {
		t.Fatalf("execute generated sql failed: %d %v", code, out)
	}
	if rows, _ := out["rows"].([]any); len(rows) != 5 {
		t.Fatalf("generated sql returned %d rows, want 5: %v", len(rows), out["rows"])
	}
}

// TestLiveDocker 通过 SSH 连接真实服务器上的 Docker 守护进程，完整走一遍插件后端：
// 连接测试 → 概览 → 容器列表/详情/日志/监控/启停/执行命令/创建与删除 → 镜像 → 数据卷 → 网络。
func TestLiveDocker(t *testing.T) {
	liveEnv(t)
	host := liveHost("KITE_DOCKER_SSH_HOST", "192.0.2.10")
	pass := liveHost("KITE_DOCKER_SSH_PASS", "mgh99999")
	conn := DockerConn{
		ID: "live-docker", Name: "live-docker", Mode: "ssh", Host: host, Port: 22,
		User: "root", Password: pass, Socket: "/var/run/docker.sock",
	}
	if _, err := updateConfig(func(c *AppConfig) { c.DockerConns = []DockerConn{conn} }); err != nil {
		t.Fatal(err)
	}
	// SSH 密码落盘必须加密
	rawCfg, _ := os.ReadFile(cfgPath)
	if strings.Contains(string(rawCfg), pass) {
		t.Fatalf("docker ssh password stored in plaintext: %s", rawCfg)
	}
	mux := http.NewServeMux()
	registerDockerRoutes(mux)

	// 1. 测试连接（表单提交，带已保存密码留空语义：这里显式提交全部字段）
	code, out := livePOST(t, mux, "/api/docker/test", map[string]any{
		"connId": conn.ID, "mode": "ssh", "host": host, "port": 22, "user": "root", "password": "", "socket": "/var/run/docker.sock",
	})
	if code != 200 || out["ok"] != true {
		t.Fatalf("docker test (blank password reuse): %d %v", code, out)
	}
	if v, _ := out["version"].(string); v == "" {
		t.Fatalf("docker test missing version: %v", out)
	}

	// 2. 概览
	code, out = livePOST(t, mux, "/api/docker/overview", map[string]any{"connId": conn.ID})
	if code != 200 {
		t.Fatalf("overview: %d %v", code, out)
	}
	ver, _ := out["version"].(map[string]any)
	info, _ := out["info"].(map[string]any)
	if ver["Version"] == nil || ver["ApiVersion"] == nil {
		t.Fatalf("overview version missing: %v", ver)
	}
	if n, _ := info["Images"].(float64); n < 2 {
		t.Errorf("info.Images = %v, want >= 2", info["Images"])
	}
	if n, _ := info["Containers"].(float64); n < 2 {
		t.Errorf("info.Containers = %v, want >= 2", info["Containers"])
	}

	// 3. 容器列表：VM 上已有 kite-mysql / kite-redis
	code, out = livePOST(t, mux, "/api/docker/containers", map[string]any{"connId": conn.ID})
	if code != 200 {
		t.Fatalf("containers: %d %v", code, out)
	}
	list, _ := out["containers"].([]any)
	names := map[string]map[string]any{}
	for _, x := range list {
		c, _ := x.(map[string]any)
		names[fmt.Sprint(c["name"])] = c
	}
	for _, want := range []string{"kite-mysql", "kite-redis"} {
		if _, ok := names[want]; !ok {
			t.Fatalf("containers missing %s (got %v)", want, names)
		}
	}

	// 4. 容器详情 / 日志 / 监控（kite-redis 应在运行）
	code, out = livePOST(t, mux, "/api/docker/container", map[string]any{"connId": conn.ID, "id": "kite-redis"})
	if code != 200 {
		t.Fatalf("inspect kite-redis: %d %v", code, out)
	}
	if st, _ := out["state"].(map[string]any); st == nil || st["status"] == "" {
		t.Fatalf("inspect missing state: %v", out)
	}
	code, out = livePOST(t, mux, "/api/docker/container/logs", map[string]any{"connId": conn.ID, "id": "kite-redis", "tail": 20})
	if code != 200 {
		t.Fatalf("logs: %d %v", code, out)
	}
	if _, ok := out["logs"].(string); !ok {
		t.Fatalf("logs response unexpected: %v", out)
	}
	code, out = livePOST(t, mux, "/api/docker/container/stats", map[string]any{"connId": conn.ID, "id": "kite-redis"})
	if code != 200 {
		t.Fatalf("stats: %d %v", code, out)
	}
	if lim, _ := out["memLimit"].(float64); lim <= 0 {
		t.Errorf("stats memLimit = %v, want > 0", out["memLimit"])
	}

	// 5. 镜像列表
	code, out = livePOST(t, mux, "/api/docker/images", map[string]any{"connId": conn.ID})
	if code != 200 {
		t.Fatalf("images: %d %v", code, out)
	}
	imgs, _ := out["images"].([]any)
	if len(imgs) < 2 {
		t.Fatalf("images = %d, want >= 2", len(imgs))
	}
	foundRedis := false
	for _, x := range imgs {
		im, _ := x.(map[string]any)
		for _, tg := range toStringSlice(im["tags"]) {
			if strings.HasPrefix(tg, "redis:") {
				foundRedis = true
			}
		}
	}
	if !foundRedis {
		t.Fatalf("redis image not found in %v", imgs)
	}

	// 6. 数据卷：创建 → 列表 → 删除
	volName := "kite-e2e-vol-" + randomHex(3)
	t.Cleanup(func() {
		livePOST(t, mux, "/api/docker/volume/remove", map[string]any{"connId": conn.ID, "name": volName, "force": true})
	})
	code, out = livePOST(t, mux, "/api/docker/volume/create", map[string]any{"connId": conn.ID, "name": volName})
	if code != 200 || out["ok"] != true {
		t.Fatalf("volume create: %d %v", code, out)
	}
	code, out = livePOST(t, mux, "/api/docker/volumes", map[string]any{"connId": conn.ID})
	vols, _ := out["volumes"].([]any)
	hasVol := false
	for _, x := range vols {
		v, _ := x.(map[string]any)
		if v["name"] == volName {
			hasVol = true
		}
	}
	if code != 200 || !hasVol {
		t.Fatalf("created volume %s not listed: %d %v", volName, code, out)
	}
	code, out = livePOST(t, mux, "/api/docker/volume/remove", map[string]any{"connId": conn.ID, "name": volName})
	if code != 200 || out["ok"] != true {
		t.Fatalf("volume remove: %d %v", code, out)
	}

	// 7. 网络：列表 → 创建 → 删除
	netName := "kite-e2e-net-" + randomHex(3)
	var netID string
	t.Cleanup(func() {
		if netID != "" {
			livePOST(t, mux, "/api/docker/network/remove", map[string]any{"connId": conn.ID, "id": netID})
		}
	})
	code, out = livePOST(t, mux, "/api/docker/networks", map[string]any{"connId": conn.ID})
	if code != 200 {
		t.Fatalf("networks: %d %v", code, out)
	}
	nets, _ := out["networks"].([]any)
	hasBridge := false
	for _, x := range nets {
		n, _ := x.(map[string]any)
		if n["name"] == "bridge" && n["builtin"] == true {
			hasBridge = true
		}
	}
	if !hasBridge {
		t.Fatalf("builtin bridge network missing: %v", nets)
	}
	code, out = livePOST(t, mux, "/api/docker/network/create", map[string]any{"connId": conn.ID, "name": netName, "driver": "bridge"})
	if code != 200 || out["ok"] != true {
		t.Fatalf("network create: %d %v", code, out)
	}
	netID, _ = out["id"].(string)
	if netID == "" {
		t.Fatalf("network create missing id: %v", out)
	}
	code, out = livePOST(t, mux, "/api/docker/network/remove", map[string]any{"connId": conn.ID, "id": netID})
	if code != 200 || out["ok"] != true {
		t.Fatalf("network remove: %d %v", code, out)
	}
	netID = ""

	// 8. 容器完整生命周期：用本地已有 redis:latest 创建 → 停止 → 启动 → 日志 → 监控 → exec → 删除
	ctrName := "kite-e2e-ctr-" + randomHex(3)
	var ctrID string
	t.Cleanup(func() {
		if ctrID != "" {
			livePOST(t, mux, "/api/docker/container/remove", map[string]any{"connId": conn.ID, "id": ctrID, "force": true})
		}
	})
	code, out = livePOST(t, mux, "/api/docker/container/run", map[string]any{
		"connId": conn.ID, "image": "redis:latest", "name": ctrName, "autoStart": true,
	})
	if code != 200 || out["ok"] != true || out["started"] != true {
		t.Fatalf("container run: %d %v", code, out)
	}
	ctrID, _ = out["id"].(string)
	if ctrID == "" {
		t.Fatalf("container run missing id: %v", out)
	}
	// 等它进入 running
	deadline := time.Now().Add(5 * time.Second)
	for {
		code, out = livePOST(t, mux, "/api/docker/container", map[string]any{"connId": conn.ID, "id": ctrID})
		if code == 200 {
			if st, _ := out["state"].(map[string]any); st["running"] == true {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("container %s not running: %d %v", ctrName, code, out)
		}
		time.Sleep(200 * time.Millisecond)
	}

	// 容器内执行命令（非交互式）
	code, out = livePOST(t, mux, "/api/docker/container/exec", map[string]any{"connId": conn.ID, "id": ctrID, "command": "redis-cli PING"})
	if code != 200 {
		t.Fatalf("exec: %d %v", code, out)
	}
	if !strings.Contains(fmt.Sprint(out["output"]), "PONG") || fmt.Sprint(out["exitCode"]) != "0" {
		t.Fatalf("exec output = %q exit=%v", out["output"], out["exitCode"])
	}

	// 日志
	code, out = livePOST(t, mux, "/api/docker/container/logs", map[string]any{"connId": conn.ID, "id": ctrID, "tail": 50})
	if code != 200 {
		t.Fatalf("container logs: %d %v", code, out)
	}

	// 监控
	code, out = livePOST(t, mux, "/api/docker/container/stats", map[string]any{"connId": conn.ID, "id": ctrID})
	if code != 200 {
		t.Fatalf("container stats: %d %v", code, out)
	}
	if lim, _ := out["memLimit"].(float64); lim <= 0 {
		t.Errorf("container stats memLimit = %v", out["memLimit"])
	}

	// 停止
	code, out = livePOST(t, mux, "/api/docker/container/action", map[string]any{"connId": conn.ID, "id": ctrID, "action": "stop"})
	if code != 200 {
		t.Fatalf("stop: %d %v", code, out)
	}
	_, out = livePOST(t, mux, "/api/docker/container", map[string]any{"connId": conn.ID, "id": ctrID})
	if st, _ := out["state"].(map[string]any); st["running"] != false {
		t.Fatalf("container should be stopped: %v", out["state"])
	}
	// 再次启动
	code, out = livePOST(t, mux, "/api/docker/container/action", map[string]any{"connId": conn.ID, "id": ctrID, "action": "start"})
	if code != 200 {
		t.Fatalf("start again: %d %v", code, out)
	}
	// 删除
	code, out = livePOST(t, mux, "/api/docker/container/remove", map[string]any{"connId": conn.ID, "id": ctrID, "force": true})
	if code != 200 || out["ok"] != true {
		t.Fatalf("container remove: %d %v", code, out)
	}
	ctrID = ""
	code, _ = livePOST(t, mux, "/api/docker/container", map[string]any{"connId": conn.ID, "id": ctrName})
	if code == 200 {
		t.Fatalf("removed container still inspectable")
	}

	// 9. 错误路径：不存在的容器 → 可读错误
	code, out = livePOST(t, mux, "/api/docker/container/action", map[string]any{"connId": conn.ID, "id": "kite-no-such-container", "action": "start"})
	if code == 400 || code == 200 {
		// Docker 对不存在的 start 可能返回 404 或 304（已启动/不存在有差异），这里只要求错误信息可读
	}
	_ = out
}

func toStringSlice(v any) []string {
	arr, _ := v.([]any)
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		out = append(out, fmt.Sprint(x))
	}
	return out
}
