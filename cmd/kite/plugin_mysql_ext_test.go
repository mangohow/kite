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

// ---------- SQL 拆分与读写判定 ----------

func TestSplitSQLStatements(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		want int
		has  []string
	}{
		{"两条语句", "SELECT 1; SELECT 2", 2, []string{"SELECT 1", "SELECT 2"}},
		{"引号内分号", "SELECT 'a;b', \"c;d\", `e;f` FROM t;", 1, []string{"a;b"}},
		{"双写单引号", "INSERT INTO t VALUES ('it''s; ok'); SELECT 1;", 2, []string{"it''s; ok", "SELECT 1"}},
		{"行注释与块注释", "SELECT 1 -- ; 注释里的分号\n; /* ; 块注释 */ SELECT 2; # ;\nSELECT 3", 3, []string{"SELECT 2", "SELECT 3"}},
		{"只有注释的片段被丢弃", "-- only comment\n; /* x */ ; SELECT 1;", 1, []string{"SELECT 1"}},
		{"版本注释算可执行内容", "/*!40101 SET NAMES utf8 */; SELECT 1;", 2, []string{"/*!40101 SET NAMES utf8 */", "SELECT 1"}},
		{"反斜杠转义", `SELECT 'a\';b'; SELECT 2;`, 2, []string{`a\';b`, "SELECT 2"}},
		{"DELIMITER 指令", "DELIMITER ;;\nCREATE PROCEDURE p() BEGIN SELECT 1; SELECT 2; END;;\nDELIMITER ;\nSELECT 3;", 2, []string{"CREATE PROCEDURE p() BEGIN SELECT 1; SELECT 2; END", "SELECT 3"}},
		{"-- 后无空白不算注释", "SELECT 1--2;", 1, []string{"SELECT 1--2"}},
		{"空字符串", "  ; ; ", 0, nil},
	}
	for _, c := range cases {
		got := splitSQLStatements(c.sql)
		if len(got) != c.want {
			t.Errorf("%s: got %d statements %q, want %d", c.name, len(got), got, c.want)
			continue
		}
		for _, sub := range c.has {
			found := false
			for _, s := range got {
				if strings.Contains(s, sub) {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("%s: statements %q missing %q", c.name, got, sub)
			}
		}
	}
}

func TestMySQLStatementClassification(t *testing.T) {
	queries := []string{
		"SELECT 1",
		"-- 注释\nSELECT 1",
		"/* c */ SHOW TABLES",
		"(SELECT 1) UNION (SELECT 2)",
		"WITH x AS (SELECT 1) SELECT * FROM x",
		"EXPLAIN SELECT * FROM t",
		"DESC t",
		"TABLE t",
		"VALUES ROW(1,2)",
	}
	for _, q := range queries {
		if !isMySQLQueryStatement(q) {
			t.Errorf("isMySQLQueryStatement(%q) = false, want true", q)
		}
	}
	for _, q := range []string{"UPDATE t SET a=1", "INSERT INTO t VALUES (1)", "DELETE FROM t", "CREATE TABLE t (id INT)", "  /* c */ DROP TABLE t"} {
		if isMySQLQueryStatement(q) {
			t.Errorf("isMySQLQueryStatement(%q) = true, want false", q)
		}
	}

	readOnlyAllowed := []string{"SELECT 1", "SHOW TABLES", "DESC t", "EXPLAIN SELECT 1", "WITH x AS (SELECT 1) SELECT * FROM x", "TABLE t"}
	for _, q := range readOnlyAllowed {
		if isMySQLWriteStatement(q) {
			t.Errorf("isMySQLWriteStatement(%q) = true, want false (read-only)", q)
		}
	}
	writes := []string{
		"INSERT INTO t VALUES (1)",
		"UPDATE t SET a=1 WHERE id=1",
		"DELETE FROM t WHERE id=1",
		"DROP TABLE t",
		"TRUNCATE TABLE t",
		"ALTER TABLE t ADD COLUMN c INT",
		"CALL p()",
		"SELECT * FROM t INTO OUTFILE '/tmp/a'",
		"WITH x AS (SELECT 1) UPDATE t SET a=1",
		"  -- 注释\n/*!40101 SET NAMES utf8 */",
	}
	for _, q := range writes {
		if !isMySQLWriteStatement(q) {
			t.Errorf("isMySQLWriteStatement(%q) = false, want true", q)
		}
	}
}

// ---------- 行级 SQL 构造 ----------

func TestBuildMySQLRowSQL(t *testing.T) {
	cols := []mysqlColumn{
		{Name: "id", Type: "int", Key: "PRI"},
		{Name: "name", Type: "varchar(64)"},
		{Name: "note", Type: "text", Nullable: "YES"},
	}

	// insert：按列名排序，使用占位符
	stmt, args, err := buildMySQLRowSQL("insert", "db", "t", cols, nil, map[string]any{"name": "alice", "id": 1})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if stmt != "INSERT INTO `db`.`t` (`id`, `name`) VALUES (?, ?)" || len(args) != 2 || args[0] != 1 || args[1] != "alice" {
		t.Fatalf("insert got %q %v", stmt, args)
	}
	// insert 空 values
	stmt, args, err = buildMySQLRowSQL("insert", "db", "t", cols, nil, map[string]any{})
	if err != nil || stmt != "INSERT INTO `db`.`t` () VALUES ()" || len(args) != 0 {
		t.Fatalf("insert empty: %q %v %v", stmt, args, err)
	}

	// update：NULL 直接写 NULL，where 必须含主键
	stmt, args, err = buildMySQLRowSQL("update", "db", "t", cols, map[string]any{"id": 7}, map[string]any{"name": "bob", "note": nil})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if stmt != "UPDATE `db`.`t` SET `name` = ?, `note` = NULL WHERE `id` = ?" || len(args) != 2 || args[0] != "bob" || args[1] != 7 {
		t.Fatalf("update got %q %v", stmt, args)
	}
	if _, _, err := buildMySQLRowSQL("update", "db", "t", cols, map[string]any{"name": "x"}, map[string]any{"name": "y"}); err == nil || !strings.Contains(err.Error(), "主键") {
		t.Fatalf("update without pk should fail, got %v", err)
	}
	if _, _, err := buildMySQLRowSQL("update", "db", "t", cols, nil, map[string]any{"name": "y"}); err == nil {
		t.Fatal("update without where should fail")
	}
	if _, _, err := buildMySQLRowSQL("update", "db", "t", cols, map[string]any{"id": 1}, map[string]any{}); err == nil {
		t.Fatal("update without values should fail")
	}

	// delete
	stmt, args, err = buildMySQLRowSQL("delete", "db", "t", cols, map[string]any{"id": 3}, nil)
	if err != nil || stmt != "DELETE FROM `db`.`t` WHERE `id` = ?" || len(args) != 1 || args[0] != 3 {
		t.Fatalf("delete got %q %v %v", stmt, args, err)
	}
	if _, _, err := buildMySQLRowSQL("delete", "db", "t", cols, map[string]any{}, nil); err == nil {
		t.Fatal("delete without where should fail")
	}
	if _, _, err := buildMySQLRowSQL("delete", "db", "t", cols, map[string]any{"bogus": 1}, nil); err == nil || !strings.Contains(err.Error(), "不存在的列") {
		t.Fatalf("unknown column should fail, got %v", err)
	}

	// 无主键表：where 可以是任意列，NULL 用 IS NULL
	noPk := []mysqlColumn{{Name: "name"}, {Name: "note", Nullable: "YES"}}
	stmt, args, err = buildMySQLRowSQL("delete", "db", "t", noPk, map[string]any{"name": nil, "note": "x"}, nil)
	if err != nil || stmt != "DELETE FROM `db`.`t` WHERE `name` IS NULL AND `note` = ?" || len(args) != 1 || args[0] != "x" {
		t.Fatalf("no-pk delete got %q %v %v", stmt, args, err)
	}

	if _, _, err := buildMySQLRowSQL("insert", "db", "", cols, nil, map[string]any{}); err == nil {
		t.Fatal("invalid table ident should fail")
	}
}

// ---------- 建表 / 列定义校验 ----------

func TestMySQLColumnDefAndQuoting(t *testing.T) {
	if got := mysqlQuoteString("a'b\\c"); got != `'a''b\\c'` {
		t.Errorf("mysqlQuoteString = %s", got)
	}
	// 标识符校验
	for _, ok := range []string{"users", "订单表", "col_1$", strings.Repeat("a", 64)} {
		if !validMySQLIdent(ok) {
			t.Errorf("validMySQLIdent(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "  ", strings.Repeat("a", 65), "a\nb", "a\x00b"} {
		if validMySQLIdent(bad) {
			t.Errorf("validMySQLIdent(%q) = true", bad)
		}
	}

	// 默认值字面量
	defs := map[string]string{
		"NULL": "NULL", "null": "NULL", "0": "0", "-12": "-12", "1.5": "1.5",
		"current_timestamp": "CURRENT_TIMESTAMP", "CURRENT_TIMESTAMP(3)": "CURRENT_TIMESTAMP(3)",
		"TRUE": "TRUE", "hello": "'hello'", "it's": "'it''s'",
	}
	for in, want := range defs {
		if got := mysqlDefaultLiteral(in); got != want {
			t.Errorf("mysqlDefaultLiteral(%q) = %q, want %q", in, got, want)
		}
	}

	def, err := buildMySQLColumnDef(mysqlColumnDef{
		Name: "title", Type: "VARCHAR(64)", NotNull: true, HasDefault: true, Default: "it's", Comment: "标题'名",
	}, true)
	if err != nil {
		t.Fatalf("buildMySQLColumnDef: %v", err)
	}
	want := "`title` VARCHAR(64) NOT NULL DEFAULT 'it''s' COMMENT '标题''名'"
	if def != want {
		t.Fatalf("column def = %q, want %q", def, want)
	}
	def, err = buildMySQLColumnDef(mysqlColumnDef{Name: "id", Type: "INT UNSIGNED", NotNull: true, AutoIncrement: true}, true)
	if err != nil || !strings.Contains(def, "INT UNSIGNED NOT NULL AUTO_INCREMENT") {
		t.Fatalf("auto increment def = %q, %v", def, err)
	}
	// allowKey=false 时不写 AUTO_INCREMENT
	def, _ = buildMySQLColumnDef(mysqlColumnDef{Name: "id", Type: "INT", AutoIncrement: true}, false)
	if strings.Contains(def, "AUTO_INCREMENT") {
		t.Fatalf("allowKey=false should omit AUTO_INCREMENT: %q", def)
	}
	// 非法类型 / 类型注入被拒绝
	for _, badType := range []string{"", "INT; DROP TABLE users", "VARCHAR(abc)", "enum('a','b')", "INT UNSIGNED ZEROFILL PRIMARY KEY"} {
		if _, err := buildMySQLColumnDef(mysqlColumnDef{Name: "c", Type: badType}, true); err == nil {
			t.Errorf("type %q should be rejected", badType)
		}
	}
	if _, err := buildMySQLColumnDef(mysqlColumnDef{Name: "a\nb", Type: "INT"}, true); err == nil {
		t.Error("invalid column name should be rejected")
	}
}

func TestMySQLExportValuesAndRelevance(t *testing.T) {
	if mysqlDumpValue(nil) != "NULL" {
		t.Error("nil should dump as NULL")
	}
	if got := mysqlDumpValue([]byte("a'b")); got != "'a''b'" {
		t.Errorf("dump bytes = %s", got)
	}
	if got := mysqlDumpValue(int64(42)); got != "42" {
		t.Errorf("dump int = %s", got)
	}
	if got := mysqlDumpValue(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)); got != "'2026-01-02 03:04:05'" {
		t.Errorf("dump time = %s", got)
	}
	if got := mysqlDumpValue("x\\y"); got != `'x\\y'` {
		t.Errorf("dump backslash = %s", got)
	}

	tokens := mysqlRelevanceTokens("统计每个状态的订单数 orders 2026")
	joined := strings.Join(tokens, ",")
	for _, want := range []string{"订单", "orders", "2026"} {
		if !strings.Contains(joined, want) {
			t.Errorf("tokens %v missing %q", tokens, want)
		}
	}
	orders := mysqlSchemaTable{
		name: "orders", comment: "订单表",
		cols: []mysqlSchemaCol{{name: "status", comment: "订单状态"}, {name: "total_amount", comment: "订单金额"}},
	}
	users := mysqlSchemaTable{
		name: "users", comment: "用户表",
		cols: []mysqlSchemaCol{{name: "username", comment: "昵称"}},
	}
	so := scoreMySQLSchemaTable(orders, tokens)
	su := scoreMySQLSchemaTable(users, tokens)
	if so <= su || so <= 0 {
		t.Fatalf("relevance score orders=%d users=%d, want orders > users", so, su)
	}
	if got := scoreMySQLSchemaTable(orders, nil); got != 0 {
		t.Fatalf("no tokens score = %d, want 0", got)
	}
}

// ---------- SSH 密码加密与脱敏 ----------

func TestMySQLSSHSecretAndSanitize(t *testing.T) {
	setupPluginTestEnv(t)
	cfg := AppConfig{MySQLConns: []MySQLConn{{
		ID: "c1", Name: "ssh", Host: "127.0.0.1", Password: "db-pass", SSHPassword: "ssh-pass", SSHHost: "10.0.0.1", SSHUser: "root",
	}}}
	disk, err := encryptConfigForDisk(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(disk.MySQLConns[0].SSHPassword, "ssh-pass") || !strings.HasPrefix(disk.MySQLConns[0].SSHPassword, secretPrefix) {
		t.Fatalf("ssh password not encrypted on disk: %q", disk.MySQLConns[0].SSHPassword)
	}
	if strings.Contains(disk.MySQLConns[0].Password, "db-pass") {
		t.Fatalf("db password not encrypted on disk: %q", disk.MySQLConns[0].Password)
	}
	back := decryptConfigFromDisk(disk)
	if back.MySQLConns[0].SSHPassword != "ssh-pass" || back.MySQLConns[0].Password != "db-pass" {
		t.Fatalf("decrypt mismatch: %+v", back.MySQLConns[0])
	}
	san := sanitizeMySQLConn(back.MySQLConns[0])
	if san.Password != "" || san.SSHPassword != "" || !san.HasPassword || !san.HasSSHPassword {
		t.Fatalf("sanitize failed: %+v", san)
	}
	// 明文密码也应被迁移函数识别
	if !secretNeedsEncrypt("plain-ssh-pass") || secretNeedsEncrypt(secretPrefix+"abc") {
		t.Fatal("secretNeedsEncrypt mismatch")
	}
}

// ---------- AI 动作（mock 上游）：流式 / JSON 回退 / 修复 ----------

func TestMySQLAIExplainStreamAndFallback(t *testing.T) {
	setupPluginTestEnv(t)
	var mode = "sse"
	var gotStream, gotAuth, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		gotStream = string(raw)
		if mode == "sse" {
			w.Header().Set("Content-Type", "text/event-stream")
			chunks := []string{"## 分析\n", "这条 SQL ", "会按状态聚合。"}
			for _, c := range chunks {
				_, _ = fmt.Fprintf(w, "data: %s\n\n", `{"choices":[{"delta":{"content":`+mustJSON(c)+`}}]}`)
			}
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(string(raw), "修正后的可执行 SQL") {
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"`+"```sql\\nSELECT COUNT(*) FROM orders;\\n```"+`"}}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"JSON 解释结果"}}]}`)
	}))
	defer srv.Close()
	if _, err := updateConfig(func(c *AppConfig) {
		c.LLM = LLMConfig{}
		c.LLMProfiles = []LLMProfile{{ID: "mock", Name: "Mock", BaseURL: srv.URL + "/v1", Model: "mock-model", APIKey: "sk-test"}}
		c.DefaultLLMID = "mock"
	}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	registerMySQLRoutes(mux)

	// 1. 流式解释（SSE 上游）
	code, raw := doMySQLRaw(t, mux, map[string]any{"action": "explain", "sql": "SELECT status, COUNT(*) FROM orders GROUP BY status", "stream": true})
	if code != 200 {
		t.Fatalf("stream explain: %d %s", code, raw)
	}
	if gotPath != "/v1/chat/completions" || gotAuth != "Bearer sk-test" || !strings.Contains(gotStream, `"stream":true`) {
		t.Fatalf("upstream request path=%q auth=%q body=%s", gotPath, gotAuth, gotStream)
	}
	events := parseSSEEvents(t, raw)
	var deltas strings.Builder
	var done map[string]any
	for _, ev := range events {
		if d, ok := ev["delta"].(string); ok {
			deltas.WriteString(d)
		}
		if ev["done"] == true {
			done = ev
		}
	}
	if deltas.String() != "## 分析\n这条 SQL 会按状态聚合。" {
		t.Fatalf("deltas = %q", deltas.String())
	}
	if done == nil || done["model"] != "mock-model" || !strings.Contains(fmt.Sprint(done["text"]), "按状态聚合") {
		t.Fatalf("done event = %v", done)
	}

	// 2. 上游返回普通 JSON（兼容不支持流式的服务）：仍以 SSE 形式返回 done
	mode = "json"
	code, raw = doMySQLRaw(t, mux, map[string]any{"action": "explain", "sql": "SELECT 1", "stream": true})
	if code != 200 {
		t.Fatalf("json fallback: %d %s", code, raw)
	}
	events = parseSSEEvents(t, raw)
	if len(events) == 0 || events[len(events)-1]["done"] != true || !strings.Contains(fmt.Sprint(events[len(events)-1]["text"]), "JSON 解释结果") {
		t.Fatalf("fallback events = %v", events)
	}

	// 3. 非流式解释
	code, raw = doMySQLRaw(t, mux, map[string]any{"action": "explain", "sql": "SELECT 1", "stream": false})
	var out map[string]any
	_ = json.Unmarshal([]byte(raw), &out)
	if code != 200 || !strings.Contains(fmt.Sprint(out["text"]), "JSON 解释结果") || out["model"] != "mock-model" {
		t.Fatalf("non-stream explain: %d %s", code, raw)
	}

	// 4. 修复动作：去掉 markdown 围栏，返回可执行 SQL（database 为空时不需要连接）
	code, raw = doMySQLRaw(t, mux, map[string]any{
		"action": "fix", "sql": "SELECT COUNT(*) FORM orders", "error": "You have an error in your SQL syntax near 'FORM'",
	})
	out = map[string]any{}
	_ = json.Unmarshal([]byte(raw), &out)
	if code != 200 {
		t.Fatalf("fix: %d %s", code, raw)
	}
	if sqlText, _ := out["sql"].(string); sqlText != "SELECT COUNT(*) FROM orders;" {
		t.Fatalf("fix sql = %q", out["sql"])
	}

	// 5. 参数校验：缺 prompt / 不支持的 action
	code, raw = doMySQLRaw(t, mux, map[string]any{"action": "generate", "prompt": ""})
	if code != 400 || !strings.Contains(raw, "描述") {
		t.Fatalf("generate without prompt: %d %s", code, raw)
	}
	code, raw = doMySQLRaw(t, mux, map[string]any{"action": "unknown"})
	if code != 400 {
		t.Fatalf("unknown action: %d %s", code, raw)
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func doMySQLRaw(t *testing.T, mux *http.ServeMux, body map[string]any) (int, string) {
	t.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest(http.MethodPost, "/api/mysql/generate", bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func parseSSEEvents(t *testing.T, raw string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &ev); err != nil {
			t.Fatalf("bad SSE data line %q: %v", line, err)
		}
		out = append(out, ev)
	}
	return out
}
