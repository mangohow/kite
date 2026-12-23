package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// ---------- 连接模式与地址处理 ----------

func validRedisType(t string) bool {
	switch t {
	case "string", "hash", "list", "set", "zset", "stream":
		return true
	}
	return false
}

func normalizeRedisMode(m string) string {
	switch strings.ToLower(strings.TrimSpace(m)) {
	case "sentinel":
		return "sentinel"
	case "cluster":
		return "cluster"
	default:
		return "standalone"
	}
}

// normalizeHostPorts 清理地址列表：按逗号 / 空白 / 换行拆分、去掉协议前缀、去重、缺省端口补 6379。
func normalizeHostPorts(in []string) []string {
	out := []string{}
	seen := map[string]struct{}{}
	for _, raw := range in {
		parts := strings.FieldsFunc(raw, func(r rune) bool {
			return r == ',' || r == ';' || r == '\n' || r == '\r' || r == ' ' || r == '\t'
		})
		for _, part := range parts {
			a := strings.TrimSpace(part)
			a = strings.TrimPrefix(a, "redis://")
			a = strings.TrimPrefix(a, "rediss://")
			a = strings.TrimRight(a, "/")
			if a == "" {
				continue
			}
			if _, _, err := net.SplitHostPort(a); err != nil {
				a = net.JoinHostPort(a, "6379")
			}
			if _, ok := seen[a]; ok {
				continue
			}
			seen[a] = struct{}{}
			out = append(out, a)
		}
	}
	return out
}

// normalizeRedisConn 校验并规范化连接配置（保存与测试连接共用）。
func normalizeRedisConn(c *RedisConn) error {
	c.Mode = normalizeRedisMode(c.Mode)
	c.Host = strings.TrimSpace(c.Host)
	c.MasterName = strings.TrimSpace(c.MasterName)
	c.Nodes = normalizeHostPorts(c.Nodes)
	if c.TimeoutSec < 0 || c.TimeoutSec > 120 {
		return errors.New("超时设置需在 0–120 秒之间（0 表示默认 6 秒）")
	}
	switch c.Mode {
	case "sentinel":
		if c.MasterName == "" {
			return errors.New("哨兵模式需要填写主节点名称（Master Name）")
		}
		if len(c.Nodes) == 0 {
			return errors.New("哨兵模式需要至少填写一个哨兵地址（host:port）")
		}
	case "cluster":
		if len(c.Nodes) == 0 {
			return errors.New("集群模式需要至少填写一个种子节点地址（host:port）")
		}
		c.DB = 0
	}
	return nil
}

func clusterAddrs(c RedisConn) []string {
	if addrs := normalizeHostPorts(c.Nodes); len(addrs) > 0 {
		return addrs
	}
	return []string{net.JoinHostPort(defaultStr(c.Host, "127.0.0.1"), strconv.Itoa(defaultInt(c.Port, 6379)))}
}

func redisTimeout(c RedisConn) time.Duration {
	sec := c.TimeoutSec
	if sec <= 0 {
		sec = 6
	}
	if sec > 120 {
		sec = 120
	}
	return time.Duration(sec) * time.Second
}

// ---------- 结构化编辑 ----------

// handleRedisEdit 对已有（或新建）的 Key 执行结构化修改：
// hash（hset/hdel）、list（rpush/lpush/lset/lrem）、set（sadd/srem）、zset（zadd/zrem）、
// stream（xadd/xdel）以及过期时间（expire/persist）。
func handleRedisEdit(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req redisReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	invalid := func(msg string) { writeErr(w, http.StatusBadRequest, errors.New(msg)) }
	if strings.TrimSpace(req.Key) == "" {
		invalid("Key 不能为空")
		return
	}
	op := strings.ToLower(strings.TrimSpace(req.Op))
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	rdb, err := openRedis(conn, req.DB)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("连接失败: %w", err))
		return
	}
	defer rdb.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// precheck 只做参数校验，真正写库在 switch 里完成，便于统一处理 err。
	var result any
	switch op {
	case "hset":
		if req.Field == "" {
			invalid("字段名不能为空")
			return
		}
		n, err := rdb.HSet(ctx, req.Key, req.Field, req.Value).Result()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		result = n
	case "hdel":
		if req.Field == "" {
			invalid("字段名不能为空")
			return
		}
		n, err := rdb.HDel(ctx, req.Key, req.Field).Result()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		result = n
	case "rpush", "lpush":
		var n int64
		if op == "rpush" {
			n, err = rdb.RPush(ctx, req.Key, req.Value).Result()
		} else {
			n, err = rdb.LPush(ctx, req.Key, req.Value).Result()
		}
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		result = n
	case "lset":
		if req.Index < 0 {
			invalid("索引不能为负数")
			return
		}
		if err := rdb.LSet(ctx, req.Key, int64(req.Index), req.Value).Err(); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		result = int64(1)
	case "lrem":
		if req.Index < 0 {
			invalid("索引不能为负数")
			return
		}
		// 先确认索引存在，再把该位置替换成唯一哨兵后 LREM 1，避免误删前面重复的相同元素。
		if _, err := rdb.LIndex(ctx, req.Key, int64(req.Index)).Result(); err != nil {
			if errors.Is(err, redis.Nil) {
				writeErr(w, http.StatusNotFound, errors.New("该索引不存在（列表可能已变化，请刷新）"))
				return
			}
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		sentinel := "__kite_removed__" + newID()
		pipe := rdb.TxPipeline()
		pipe.LSet(ctx, req.Key, int64(req.Index), sentinel)
		pipe.LRem(ctx, req.Key, 1, sentinel)
		if _, err := pipe.Exec(ctx); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		result = int64(1)
	case "sadd", "srem":
		if req.Member == "" {
			invalid("成员不能为空")
			return
		}
		var n int64
		if op == "sadd" {
			n, err = rdb.SAdd(ctx, req.Key, req.Member).Result()
		} else {
			n, err = rdb.SRem(ctx, req.Key, req.Member).Result()
		}
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		result = n
	case "zadd":
		if req.Member == "" {
			invalid("成员不能为空")
			return
		}
		if req.Score == nil {
			invalid("缺少分值（score）")
			return
		}
		if math.IsNaN(*req.Score) || math.IsInf(*req.Score, 0) {
			invalid("分值必须是有效数字")
			return
		}
		n, err := rdb.ZAdd(ctx, req.Key, redis.Z{Score: *req.Score, Member: req.Member}).Result()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		result = n
	case "zrem":
		if req.Member == "" {
			invalid("成员不能为空")
			return
		}
		n, err := rdb.ZRem(ctx, req.Key, req.Member).Result()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		result = n
	case "xadd":
		if len(req.Fields) == 0 {
			invalid("至少需要一个字段（field=value）")
			return
		}
		names := make([]string, 0, len(req.Fields))
		for k := range req.Fields {
			names = append(names, k)
		}
		sort.Strings(names)
		vals := make([]any, 0, len(names)*2)
		for _, k := range names {
			if k == "" {
				invalid("字段名不能为空")
				return
			}
			vals = append(vals, k, req.Fields[k])
		}
		id, err := rdb.XAdd(ctx, &redis.XAddArgs{Stream: req.Key, Values: vals}).Result()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		result = id
	case "xdel":
		if strings.TrimSpace(req.EntryID) == "" {
			invalid("缺少消息 ID")
			return
		}
		n, err := rdb.XDel(ctx, req.Key, strings.TrimSpace(req.EntryID)).Result()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		result = n
	case "expire":
		if req.TTL <= 0 {
			invalid("TTL 需大于 0 秒；取消过期请使用「设为永久」")
			return
		}
		if req.TTL > 10*365*86400 {
			invalid("TTL 过大（最多 10 年）")
			return
		}
		ok, err := rdb.Expire(ctx, req.Key, time.Duration(req.TTL)*time.Second).Result()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if !ok {
			writeErr(w, http.StatusNotFound, errors.New("Key 不存在"))
			return
		}
		result = ok
	case "persist":
		ok, err := rdb.Persist(ctx, req.Key).Result()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if !ok {
			writeErr(w, http.StatusNotFound, errors.New("Key 不存在或没有设置过期时间"))
			return
		}
		result = ok
	default:
		invalid("不支持的操作：" + req.Op)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "result": result})
}

// ---------- INFO / SLOWLOG ----------

type redisInfoSection struct {
	Name  string      `json:"name"`
	Items [][2]string `json:"items"`
}

// parseRedisInfo 把 INFO 原始文本解析成分段的有序键值列表。
func parseRedisInfo(text string) []redisInfoSection {
	sections := []redisInfoSection{}
	cur := -1
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(strings.TrimRight(raw, "\r"))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			name := strings.TrimSpace(strings.TrimLeft(line, "#"))
			if name == "" {
				continue
			}
			sections = append(sections, redisInfoSection{Name: name, Items: [][2]string{}})
			cur = len(sections) - 1
			continue
		}
		idx := strings.Index(line, ":")
		if idx <= 0 {
			continue
		}
		if cur < 0 {
			sections = append(sections, redisInfoSection{Name: "general", Items: [][2]string{}})
			cur = len(sections) - 1
		}
		k := strings.TrimSpace(line[:idx])
		v := strings.TrimSpace(line[idx+1:])
		sections[cur].Items = append(sections[cur].Items, [2]string{k, v})
	}
	return sections
}

func flattenRedisInfo(sections []redisInfoSection) map[string]string {
	flat := make(map[string]string)
	for _, sec := range sections {
		for _, it := range sec.Items {
			flat[it[0]] = it[1]
		}
	}
	return flat
}

// parseRedisKeyspaceTotal 从 keyspace 段的 dbN:keys=X,expires=Y,... 行累加 Key 总数。
func parseRedisKeyspaceTotal(sections []redisInfoSection) int64 {
	var total int64
	for _, sec := range sections {
		if !strings.EqualFold(sec.Name, "keyspace") {
			continue
		}
		for _, it := range sec.Items {
			for _, part := range strings.Split(it[1], ",") {
				kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
				if len(kv) == 2 && kv[0] == "keys" {
					if n, err := strconv.ParseInt(kv[1], 10, 64); err == nil {
						total += n
					}
				}
			}
		}
	}
	return total
}

func redisToInt64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case uint64:
		return int64(x)
	case float64:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	case []byte:
		n, _ := strconv.ParseInt(strings.TrimSpace(string(x)), 10, 64)
		return n
	default:
		n, _ := strconv.ParseInt(fmt.Sprint(v), 10, 64)
		return n
	}
}

func redisToSecondsFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int64:
		return float64(x)
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	default:
		f, _ := strconv.ParseFloat(fmt.Sprint(v), 64)
		return f
	}
}

// parseRedisSlowlog 解析 SLOWLOG GET 的原始返回：[id, unix秒, 耗时微秒, argv[], 客户端地址, 客户端名]。
func parseRedisSlowlog(raw any) []map[string]any {
	out := []map[string]any{}
	entries, ok := raw.([]any)
	if !ok {
		return out
	}
	for _, e := range entries {
		arr, ok := e.([]any)
		if !ok || len(arr) < 4 {
			continue
		}
		item := map[string]any{
			"id":         redisToInt64(arr[0]),
			"ts":         redisToInt64(arr[1]),
			"durationUs": redisToInt64(arr[2]),
		}
		argv := []string{}
		if list, ok := arr[3].([]any); ok {
			for _, a := range list {
				argv = append(argv, fmt.Sprint(a))
			}
		}
		item["argv"] = argv
		if len(arr) > 4 {
			item["clientAddr"] = fmt.Sprint(arr[4])
		}
		if len(arr) > 5 {
			item["clientName"] = fmt.Sprint(arr[5])
		}
		out = append(out, item)
	}
	return out
}

// handleRedisInfo 返回 INFO 分段、摘要指标与慢查询日志（SLOWLOG 不可用时给出提示）。
func handleRedisInfo(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req redisReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	rdb, err := openRedis(conn, req.DB)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("连接失败: %w", err))
		return
	}
	defer rdb.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	raw, err := rdb.Info(ctx).Result()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	sections := parseRedisInfo(raw)
	flat := flattenRedisInfo(sections)
	hits := redisToInt64(flat["keyspace_hits"])
	misses := redisToInt64(flat["keyspace_misses"])
	hitRate := 0.0
	if hits+misses > 0 {
		hitRate = math.Round(float64(hits)/float64(hits+misses)*10000) / 10000
	}
	summary := map[string]any{
		"version":             flat["redis_version"],
		"mode":                flat["redis_mode"],
		"role":                flat["role"],
		"uptimeSeconds":       redisToInt64(flat["uptime_in_seconds"]),
		"connectedClients":    redisToInt64(flat["connected_clients"]),
		"usedMemoryHuman":     flat["used_memory_human"],
		"usedMemory":          redisToInt64(flat["used_memory"]),
		"maxMemoryHuman":      flat["maxmemory_human"],
		"maxMemoryPolicy":     flat["maxmemory_policy"],
		"opsPerSec":           redisToInt64(flat["instantaneous_ops_per_sec"]),
		"keysTotal":           parseRedisKeyspaceTotal(sections),
		"keyspaceHits":        hits,
		"keyspaceMisses":      misses,
		"hitRate":             hitRate,
		"rejectedConnections": redisToInt64(flat["rejected_connections"]),
		"rdbLastStatus":       flat["rdb_last_bgsave_status"],
		"aofEnabled":          flat["aof_enabled"] == "1",
		"memFragmentation":    redisToSecondsFloat(flat["mem_fragmentation_ratio"]),
		"connMode":            normalizeRedisMode(conn.Mode),
	}

	slowlog := []map[string]any{}
	slowErr := ""
	slowLen := int64(0)
	if rawSlow, err := rdb.Do(ctx, "SLOWLOG", "GET", 30).Result(); err != nil {
		slowErr = err.Error()
	} else {
		slowlog = parseRedisSlowlog(rawSlow)
	}
	if n, err := rdb.Do(ctx, "SLOWLOG", "LEN").Int64(); err == nil {
		slowLen = n
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"sections":     sections,
		"summary":      summary,
		"slowlog":      slowlog,
		"slowlogLen":   slowLen,
		"slowlogError": slowErr,
	})
}
