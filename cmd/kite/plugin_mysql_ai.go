package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// MySQL 插件的 AI 动作：generate（生成 SQL）| explain（解释）| optimize（优化建议）| fix（修复报错），
// 支持流式 SSE 输出；生成 / 优化 / 修复会把相关的库表结构作为上下文交给宿主配置的大模型。

func handleMySQLGenerate(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req mysqlReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action == "" {
		action = "generate"
	}
	switch action {
	case "generate", "explain", "optimize", "fix":
	default:
		writeErr(w, http.StatusBadRequest, fmt.Errorf("不支持的 AI 动作：%s", req.Action))
		return
	}
	profile, err := resolveLLMProfile(req.Model)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	msgs, tablesUsed, temperature, maxTokens, err := prepareMySQLAIMessages(req, action)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	if req.Stream {
		handleMySQLAIStream(w, r, profile, action, msgs, temperature, maxTokens, tablesUsed)
		return
	}
	const timeout = 120 * time.Second
	content, _, err := chatCompletionMessages(profile, msgs, temperature, maxTokens, timeout)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, buildMySQLAIResult(action, content, profile, tablesUsed))
}

// handleMySQLAIStream 以 SSE 返回模型的增量输出：
//
//	data: {"delta":"..."}
//	data: {"done":true,"sql":"..." | "text":"...","model":"...","profileName":"..."}
//	data: {"error":"..."}
func handleMySQLAIStream(w http.ResponseWriter, r *http.Request, profile LLMProfile, action string, msgs []chatMessage, temperature float64, maxTokens, tablesUsed int) {
	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	send := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		_, _ = fmt.Fprintf(w, "data: %s\n\n", b)
		if flusher != nil {
			flusher.Flush()
		}
	}
	content, usage, err := chatCompletionStream(r.Context(), profile, msgs, temperature, maxTokens, 120*time.Second, func(delta string) {
		send(map[string]any{"delta": delta})
	})
	if err != nil {
		if r.Context().Err() == nil {
			send(map[string]any{"error": mysqlAIErrorMessage(err)})
		}
		return
	}
	out := buildMySQLAIResult(action, content, profile, tablesUsed)
	out["done"] = true
	if len(usage) > 0 {
		out["usage"] = usage
	}
	send(out)
}

func mysqlAIErrorMessage(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "已停止生成"
	case errors.Is(err, context.DeadlineExceeded):
		return "模型响应超时，请稍后重试"
	}
	return err.Error()
}

// buildMySQLAIResult 按动作整理返回给前端的字段。
func buildMySQLAIResult(action, content string, profile LLMProfile, tablesUsed int) map[string]any {
	out := map[string]any{
		"model":       profile.Model,
		"profileName": profile.Name,
		"tablesUsed":  tablesUsed,
	}
	switch action {
	case "generate", "fix":
		out["sql"] = cleanSQLResponse(content)
	case "explain", "optimize":
		out["text"] = strings.TrimSpace(content)
	}
	return out
}

// prepareMySQLAIMessages 根据动作校验参数、收集库表结构并组织对话消息。
func prepareMySQLAIMessages(req mysqlReq, action string) (msgs []chatMessage, tablesUsed int, temperature float64, maxTokens int, err error) {
	sqlText := strings.TrimSpace(req.SQL)
	prompt := strings.TrimSpace(req.Prompt)
	errText := strings.TrimSpace(req.Error)

	switch action {
	case "generate":
		if prompt == "" {
			return nil, 0, 0, 0, errors.New("请先用自然语言描述你想查什么")
		}
		if req.Database == "" {
			return nil, 0, 0, 0, errors.New("请先在左侧选择一个数据库")
		}
		schema, used, err := mysqlSchemaForRequest(req, prompt)
		if err != nil {
			return nil, 0, 0, 0, err
		}
		system := "你是资深 MySQL 工程师。请根据用户需求与给定的数据库结构，写出可直接执行的 MySQL 语句。\n" +
			"规则：\n" +
			"1. 只输出 SQL 本身：不要 markdown 代码块、不要解释。\n" +
			"2. 只使用结构里出现的库、表和字段。\n" +
			"3. 不写破坏性语句（DROP / TRUNCATE / 无 WHERE 的 DELETE / UPDATE）。\n" +
			"4. 标识符用反引号包裹。"
		user := "数据库：" + req.Database + "\n\n结构：\n" + schema + "\n\n用户需求：" + prompt
		return []chatMessage{{Role: "system", Content: system}, {Role: "user", Content: user}}, used, 0.1, 0, nil

	case "explain":
		if sqlText == "" {
			return nil, 0, 0, 0, errors.New("请先在编辑器里写好要解释的 SQL")
		}
		var schema string
		if req.Database != "" {
			if s, used, e := mysqlSchemaForRequest(req, sqlText); e == nil {
				schema, tablesUsed = s, used
			}
		}
		system := "你是资深 MySQL 工程师。请用简明中文解释用户给出的 SQL：\n" +
			"1. 一句话说明它做什么；\n" +
			"2. 涉及的表、字段与连接 / 聚合 / 排序逻辑；\n" +
			"3. 可能的性能关注点（索引使用、全表扫描、隐式转换等）；\n" +
			"4. 如有风险（误删、笛卡尔积、NULL 处理），明确提醒。\n" +
			"用 Markdown 输出，简洁准确，不要编造结构里不存在的表或字段。"
		user := "SQL：\n```sql\n" + sqlText + "\n```"
		if schema != "" {
			user = "数据库：" + req.Database + "\n\n结构：\n" + schema + "\n\n" + user
		}
		return []chatMessage{{Role: "system", Content: system}, {Role: "user", Content: user}}, tablesUsed, 0.2, 1536, nil

	case "optimize":
		if sqlText == "" {
			return nil, 0, 0, 0, errors.New("请先在编辑器里写好要优化的 SQL")
		}
		if req.Database == "" {
			return nil, 0, 0, 0, errors.New("请先在左侧选择一个数据库（优化需要结合表结构与执行计划）")
		}
		schema, used, err := mysqlSchemaForRequest(req, sqlText)
		if err != nil {
			return nil, 0, 0, 0, err
		}
		explain := ""
		if conn, e := req.resolveConn(); e == nil {
			if db, e := openMySQLCached(conn, req.Database); e == nil {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				explain = mysqlExplainPlan(ctx, db, sqlText)
				cancel()
			}
		}
		system := "你是资深 MySQL 性能优化顾问。请结合库表结构与 EXPLAIN 执行计划分析这条 SQL：\n" +
			"1. 指出可能的性能瓶颈（全表扫描、缺失 / 失效索引、回表、隐式转换、大偏移分页、函数包裹索引列等）；\n" +
			"2. 给出具体的索引或 SQL 改写建议；\n" +
			"3. 如给出优化后的 SQL，用 ```sql 代码块包裹并说明改动点。\n" +
			"用中文 Markdown 输出，不要编造结构里不存在的字段。"
		user := "数据库：" + req.Database + "\n\n结构：\n" + schema + "\n\n"
		if explain != "" {
			user += "EXPLAIN 结果：\n```\n" + explain + "```\n\n"
		} else {
			user += "（未能获取 EXPLAIN 结果，请仅根据 SQL 与结构分析）\n\n"
		}
		user += "SQL：\n```sql\n" + sqlText + "\n```"
		if prompt != "" {
			user += "\n\n补充要求：" + prompt
		}
		return []chatMessage{{Role: "system", Content: system}, {Role: "user", Content: user}}, used, 0.2, 2048, nil

	case "fix":
		if sqlText == "" {
			return nil, 0, 0, 0, errors.New("没有可修复的 SQL")
		}
		if errText == "" {
			return nil, 0, 0, 0, errors.New("缺少报错信息")
		}
		var schema string
		if req.Database != "" {
			if s, used, e := mysqlSchemaForRequest(req, sqlText); e == nil {
				schema, tablesUsed = s, used
			}
		}
		system := "你是资深 MySQL 工程师。用户执行的 SQL 报错了，请根据 SQL、报错信息与库表结构修正它。\n" +
			"规则：\n" +
			"1. 只输出修正后的可执行 SQL 本身：不要 markdown 代码块、不要解释。\n" +
			"2. 只使用结构里出现的库、表和字段。\n" +
			"3. 保持用户原意，做最小必要修改。"
		user := "SQL：\n" + sqlText + "\n\n报错信息：\n" + errText
		if schema != "" {
			user = "数据库：" + req.Database + "\n\n结构：\n" + schema + "\n\n" + user
		}
		return []chatMessage{{Role: "system", Content: system}, {Role: "user", Content: user}}, tablesUsed, 0.1, 0, nil
	}
	return nil, 0, 0, 0, fmt.Errorf("不支持的 AI 动作：%s", action)
}

// mysqlSchemaForRequest 解析连接并生成与 prompt 相关的库表结构上下文。
func mysqlSchemaForRequest(req mysqlReq, prompt string) (string, int, error) {
	conn, err := req.resolveConn()
	if err != nil {
		return "", 0, err
	}
	db, err := openMySQLCached(conn, req.Database)
	if err != nil {
		return "", 0, fmt.Errorf("连接失败: %w", err)
	}
	return buildMySQLSchemaContext(db, req.Database, req.Table, prompt)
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

// mysqlExplainPlan 尝试对查询语句执行 EXPLAIN，把结果渲染成文本供模型参考。
func mysqlExplainPlan(ctx context.Context, db *sql.DB, sqlText string) string {
	stmts := splitSQLStatements(sqlText)
	if len(stmts) == 0 {
		return ""
	}
	stmt := stmts[0]
	kw := leadingSQLKeyword(stmt)
	if kw == "EXPLAIN" || kw == "SHOW" || kw == "DESC" || kw == "DESCRIBE" {
		return ""
	}
	if !isMySQLQueryStatement(stmt) {
		return ""
	}
	rows, err := db.QueryContext(ctx, "EXPLAIN "+stmt)
	if err != nil {
		return ""
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil || len(cols) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString(strings.Join(cols, " | "))
	sb.WriteString("\n")
	for n := 0; rows.Next() && n < 60; n++ {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if rows.Scan(ptrs...) != nil {
			continue
		}
		parts := make([]string, len(cols))
		for i, v := range vals {
			parts[i] = fmt.Sprint(normalizeSQLValue(v))
		}
		sb.WriteString(strings.Join(parts, " | "))
		sb.WriteString("\n")
	}
	return strings.TrimRight(sb.String(), "\n")
}

// ---------- 库表结构上下文（按 prompt 相关性裁剪） ----------

type mysqlSchemaTable struct {
	name    string
	comment string
	cols    []mysqlSchemaCol
}

type mysqlSchemaCol struct {
	name    string
	typ     string
	key     string
	comment string
}

const (
	mysqlSchemaMaxTables = 30
	mysqlSchemaMaxChars  = 20000
)

// buildMySQLSchemaContext 把库表结构整理成给大模型的文本上下文，返回文本与实际使用的表数量。
// 表数量不超过上限且未超出字符预算时包含全部表；超出时按与 prompt 的相关性挑选。
func buildMySQLSchemaContext(db *sql.DB, database, onlyTable, prompt string) (string, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	q := `SELECT TABLE_NAME, IFNULL(TABLE_COMMENT,'') FROM information_schema.TABLES WHERE TABLE_SCHEMA = ?`
	args := []any{database}
	if onlyTable != "" {
		q += " AND TABLE_NAME = ?"
		args = append(args, onlyTable)
	}
	q += " ORDER BY TABLE_NAME"
	trows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return "", 0, err
	}
	var all []mysqlSchemaTable
	index := map[string]int{}
	for trows.Next() {
		var t mysqlSchemaTable
		if err := trows.Scan(&t.name, &t.comment); err != nil {
			trows.Close()
			return "", 0, err
		}
		index[t.name] = len(all)
		all = append(all, t)
	}
	trows.Close()
	if len(all) == 0 {
		return "", 0, fmt.Errorf("数据库 %s 里没有表", database)
	}

	crows, err := db.QueryContext(ctx,
		`SELECT TABLE_NAME, COLUMN_NAME, COLUMN_TYPE, IFNULL(COLUMN_KEY,''), IFNULL(COLUMN_COMMENT,'')
		 FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = ? ORDER BY TABLE_NAME, ORDINAL_POSITION`, database)
	if err == nil {
		for crows.Next() {
			var tn string
			var c mysqlSchemaCol
			if crows.Scan(&tn, &c.name, &c.typ, &c.key, &c.comment) == nil {
				if i, ok := index[tn]; ok {
					all[i].cols = append(all[i].cols, c)
				}
			}
		}
		crows.Close()
	}

	// 超过表数上限时，按 prompt 与表名 / 注释 / 列名 / 列注释的相关度排序后再挑选。
	tokens := mysqlRelevanceTokens(prompt)
	if onlyTable == "" && len(all) > mysqlSchemaMaxTables {
		scores := make(map[int]int, len(all))
		for i, t := range all {
			scores[i] = scoreMySQLSchemaTable(t, tokens)
		}
		order := make([]int, len(all))
		for i := range order {
			order[i] = i
		}
		sort.SliceStable(order, func(a, b int) bool {
			return scores[order[a]] > scores[order[b]]
		})
		sorted := make([]mysqlSchemaTable, len(all))
		for i, oi := range order {
			sorted[i] = all[oi]
		}
		all = sorted
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "数据库 `%s`：\n", database)
	used := 0
	for _, t := range all {
		if used >= mysqlSchemaMaxTables {
			break
		}
		if used > 0 && sb.Len() >= mysqlSchemaMaxChars {
			break
		}
		if used > 0 && sb.Len() > mysqlSchemaMaxChars {
			break
		}
		var tb strings.Builder
		if t.comment != "" {
			fmt.Fprintf(&tb, "表 `%s`（%s）：\n", t.name, t.comment)
		} else {
			fmt.Fprintf(&tb, "表 `%s`：\n", t.name)
		}
		for _, c := range t.cols {
			fmt.Fprintf(&tb, "  - `%s` %s", c.name, c.typ)
			if c.key != "" {
				fmt.Fprintf(&tb, " [%s]", c.key)
			}
			if c.comment != "" {
				fmt.Fprintf(&tb, " -- %s", c.comment)
			}
			tb.WriteString("\n")
		}
		sb.WriteString(tb.String())
		used++
	}
	if used == 0 {
		return "", 0, fmt.Errorf("数据库 %s 里没有表", database)
	}
	return sb.String(), used, nil
}

// mysqlRelevanceTokens 从自然语言里提取英文词与中文二元组，用于表结构相关性打分。
func mysqlRelevanceTokens(prompt string) []string {
	lower := strings.ToLower(prompt)
	if strings.TrimSpace(lower) == "" {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(t string) {
		if t == "" || utf8.RuneCountInString(t) < 2 || seen[t] {
			return
		}
		seen[t] = true
		out = append(out, t)
	}
	for _, f := range strings.FieldsFunc(lower, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r))
	}) {
		if f != "" && isASCIIString(f) {
			add(f)
		}
	}
	runes := []rune(lower)
	for i := 0; i+1 < len(runes); i++ {
		if isCJKRune(runes[i]) && isCJKRune(runes[i+1]) {
			add(string(runes[i : i+2]))
		}
	}
	return out
}

func isASCIIString(s string) bool {
	for _, r := range s {
		if r > 127 {
			return false
		}
	}
	return true
}

func isCJKRune(r rune) bool {
	return unicode.Is(unicode.Han, r)
}

// scoreMySQLSchemaTable 计算表与 prompt 的相关度：表名命中 > 表注释 > 列名 / 列注释。
func scoreMySQLSchemaTable(t mysqlSchemaTable, tokens []string) int {
	if len(tokens) == 0 {
		return 0
	}
	score := 0
	nameL := strings.ToLower(t.name)
	commentL := strings.ToLower(t.comment)
	for _, tok := range tokens {
		if strings.Contains(nameL, tok) {
			score += 6
		}
		if commentL != "" && strings.Contains(commentL, tok) {
			score += 4
		}
		for _, c := range t.cols {
			if strings.Contains(strings.ToLower(c.name), tok) || (c.comment != "" && strings.Contains(strings.ToLower(c.comment), tok)) {
				score += 2
				break
			}
		}
	}
	return score
}
