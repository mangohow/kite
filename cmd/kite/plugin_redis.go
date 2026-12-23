package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/redis/go-redis/v9"
)

type redisReq struct {
	ConnID   string   `json:"connId"`
	DB       int      `json:"db"`
	Host     string   `json:"host"`
	Port     int      `json:"port"`
	Password string   `json:"password"`
	Pattern  string   `json:"pattern"`
	Cursor   string   `json:"cursor"`
	Key      string   `json:"key"`
	Keys     []string `json:"keys"`
	Value    string   `json:"value"`
	TTL      int64    `json:"ttl"`
	Command  string   `json:"command"`
	Username string   `json:"username"`
	TLS      bool     `json:"tls"`
	// 连接模式（测试连接 / 保存连接）
	Mode       string   `json:"mode"`
	MasterName string   `json:"masterName"`
	Nodes      []string `json:"nodes"`
	TimeoutSec int      `json:"timeoutSec"`

	// 扫描增强：COUNT 与类型过滤
	Count int    `json:"count"`
	Type  string `json:"type"`
	// 详情分页 / 分段加载
	Offset  int    `json:"offset"`
	Limit   int    `json:"limit"`
	Start   string `json:"start"`
	KeepTTL bool   `json:"keepTTL"`
	// 结构化编辑
	Op      string            `json:"op"`
	Field   string            `json:"field"`
	Fields  map[string]string `json:"fields"`
	Member  string            `json:"member"`
	Score   *float64          `json:"score"`
	Index   int               `json:"index"`
	EntryID string            `json:"id"`
}

func registerRedisRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/redis/conns", handleRedisConns)
	mux.HandleFunc("/api/redis/test", handleRedisTest)
	mux.HandleFunc("/api/redis/databases", handleRedisDatabases)
	mux.HandleFunc("/api/redis/scan", handleRedisScan)
	mux.HandleFunc("/api/redis/key", handleRedisKey)
	mux.HandleFunc("/api/redis/set", handleRedisSet)
	mux.HandleFunc("/api/redis/cmd", handleRedisCmd)
	mux.HandleFunc("/api/redis/delete", handleRedisDelete)
	mux.HandleFunc("/api/redis/edit", handleRedisEdit)
	mux.HandleFunc("/api/redis/info", handleRedisInfo)
}

// handleRedisSet 新建或覆盖一个 String 类型的 Key（可带秒级 TTL 或保留原 TTL）。
func handleRedisSet(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req redisReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(req.Key) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("Key 不能为空"))
		return
	}
	if req.KeepTTL && req.TTL < 0 {
		writeErr(w, http.StatusBadRequest, errors.New("TTL 不能为负数"))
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

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var exp time.Duration
	if req.TTL > 0 {
		exp = time.Duration(req.TTL) * time.Second
	}
	if req.KeepTTL {
		if err := rdb.SetArgs(ctx, req.Key, req.Value, redis.SetArgs{KeepTTL: true}).Err(); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	} else if err := rdb.Set(ctx, req.Key, req.Value, exp).Err(); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func handleRedisConns(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"conns": sanitizeRedisConns(loadConfig().RedisConns)})
	case http.MethodPost:
		var in RedisConn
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
		in.Port = defaultInt(in.Port, 6379)
		in.HasPassword = false
		if err := normalizeRedisConn(&in); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		var saved RedisConn
		_, err := updateConfig(func(c *AppConfig) {
			if in.ID != "" {
				for i := range c.RedisConns {
					if c.RedisConns[i].ID == in.ID {
						// 密码留空表示保持已保存的密码不变
						if in.Password == "" {
							in.Password = c.RedisConns[i].Password
						}
						c.RedisConns[i] = in
						saved = in
						return
					}
				}
			}
			in.ID = newID()
			c.RedisConns = append(c.RedisConns, in)
			saved = in
		})
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"conn": sanitizeRedisConn(saved)})
	case http.MethodDelete:
		id := r.URL.Query().Get("id")
		if _, err := updateConfig(func(c *AppConfig) {
			kept := make([]RedisConn, 0, len(c.RedisConns))
			for _, x := range c.RedisConns {
				if x.ID != id {
					kept = append(kept, x)
				}
			}
			c.RedisConns = kept
		}); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		writeErr(w, http.StatusMethodNotAllowed, fmt.Errorf("不支持的请求方法 %s", r.Method))
	}
}

func (req redisReq) resolveConn() (RedisConn, error) {
	if req.ConnID != "" {
		for _, c := range loadConfig().RedisConns {
			if c.ID == req.ConnID {
				return c, nil
			}
		}
		return RedisConn{}, errors.New("找不到连接，请重新选择")
	}
	return RedisConn{
		Host:     defaultStr(req.Host, "127.0.0.1"),
		Port:     defaultInt(req.Port, 6379),
		Password: req.Password,
	}, nil
}

// resolveTestConn 解析“测试连接”的目标：密码 / 模式 / 节点留空且指定了已保存连接时复用已保存值。
func (req redisReq) resolveTestConn() (RedisConn, error) {
	conn := RedisConn{
		Host:       defaultStr(req.Host, "127.0.0.1"),
		Port:       defaultInt(req.Port, 6379),
		Username:   req.Username,
		Password:   req.Password,
		TLS:        req.TLS,
		Mode:       strings.TrimSpace(req.Mode),
		MasterName: strings.TrimSpace(req.MasterName),
		Nodes:      req.Nodes,
		TimeoutSec: req.TimeoutSec,
	}
	if req.ConnID != "" {
		for _, c := range loadConfig().RedisConns {
			if c.ID != req.ConnID {
				continue
			}
			if strings.TrimSpace(req.Host) == "" {
				conn.Host = c.Host
			}
			if req.Port == 0 {
				conn.Port = c.Port
			}
			if req.Username == "" {
				conn.Username = c.Username
			}
			if req.Password == "" {
				conn.Password = c.Password
			}
			if !req.TLS {
				conn.TLS = c.TLS
			}
			if conn.Mode == "" {
				conn.Mode = c.Mode
			}
			if conn.MasterName == "" {
				conn.MasterName = c.MasterName
			}
			if len(normalizeHostPorts(req.Nodes)) == 0 {
				conn.Nodes = c.Nodes
			}
			if conn.TimeoutSec == 0 {
				conn.TimeoutSec = c.TimeoutSec
			}
			break
		}
	}
	if err := normalizeRedisConn(&conn); err != nil {
		return conn, err
	}
	return conn, nil
}

func openRedis(c RedisConn, db int) (redis.UniversalClient, error) {
	to := redisTimeout(c)
	var tlsCfg *tls.Config
	if c.TLS {
		// 便捷模式：跳过证书校验，适用于自签证书的内网实例。
		tlsCfg = &tls.Config{InsecureSkipVerify: true}
	}
	var rdb redis.UniversalClient
	switch normalizeRedisMode(c.Mode) {
	case "sentinel":
		rdb = redis.NewFailoverClient(&redis.FailoverOptions{
			MasterName:    strings.TrimSpace(c.MasterName),
			SentinelAddrs: normalizeHostPorts(c.Nodes),
			Username:      c.Username,
			Password:      c.Password,
			DB:            db,
			TLSConfig:     tlsCfg,
			DialTimeout:   to,
			ReadTimeout:   to,
			WriteTimeout:  to,
		})
	case "cluster":
		rdb = redis.NewClusterClient(&redis.ClusterOptions{
			Addrs:        clusterAddrs(c),
			Username:     c.Username,
			Password:     c.Password,
			TLSConfig:    tlsCfg,
			DialTimeout:  to,
			ReadTimeout:  to,
			WriteTimeout: to,
		})
	default:
		rdb = redis.NewClient(&redis.Options{
			Addr:         net.JoinHostPort(defaultStr(c.Host, "127.0.0.1"), strconv.Itoa(defaultInt(c.Port, 6379))),
			Username:     c.Username,
			Password:     c.Password,
			DB:           db,
			TLSConfig:    tlsCfg,
			DialTimeout:  to,
			ReadTimeout:  to,
			WriteTimeout: to,
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), to)
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		_ = rdb.Close()
		return nil, err
	}
	return rdb, nil
}

func handleRedisTest(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req redisReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	conn, err := req.resolveTestConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	rdb, err := openRedis(conn, req.DB)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("连接失败: %w", err))
		return
	}
	_ = rdb.Close()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

type redisDBInfo struct {
	Index   int   `json:"index"`
	Keys    int64 `json:"keys"`
	Expires int64 `json:"expires"`
}

func handleRedisDatabases(w http.ResponseWriter, r *http.Request) {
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
	rdb, err := openRedis(conn, 0)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("连接失败: %w", err))
		return
	}
	defer rdb.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 集群模式没有多 DB 概念：汇总各主节点 DBSIZE 作为 db0。
	if normalizeRedisMode(conn.Mode) == "cluster" {
		total := int64(0)
		if cc, ok := rdb.(*redis.ClusterClient); ok {
			_ = cc.ForEachMaster(ctx, func(ctx context.Context, node *redis.Client) error {
				if n, err := node.DBSize(ctx).Result(); err == nil {
					total += n
				}
				return nil
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"databases": []redisDBInfo{{Index: 0, Keys: total}},
			"count":     1,
			"mode":      "cluster",
		})
		return
	}

	count := 16
	if cfg, err := rdb.ConfigGet(ctx, "databases").Result(); err == nil {
		if v, err := strconv.Atoi(cfg["databases"]); err == nil && v > 0 && v <= 1024 {
			count = v
		}
	}
	list := make([]redisDBInfo, count)
	for i := range list {
		list[i].Index = i
	}
	if info, err := rdb.Info(ctx, "keyspace").Result(); err == nil {
		for _, line := range strings.Split(info, "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "db") {
				continue
			}
			colon := strings.Index(line, ":")
			if colon < 0 {
				continue
			}
			idx, err := strconv.Atoi(strings.TrimPrefix(line[:colon], "db"))
			if err != nil || idx < 0 || idx >= count {
				continue
			}
			for _, kv := range strings.Split(line[colon+1:], ",") {
				parts := strings.SplitN(kv, "=", 2)
				if len(parts) != 2 {
					continue
				}
				n, _ := strconv.ParseInt(parts[1], 10, 64)
				switch parts[0] {
				case "keys":
					list[idx].Keys = n
				case "expires":
					list[idx].Expires = n
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"databases": list, "count": count, "mode": normalizeRedisMode(conn.Mode)})
}

type redisKeyInfo struct {
	Key  string `json:"key"`
	Type string `json:"type"`
	TTL  int64  `json:"ttl"`
}

func handleRedisScan(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req redisReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	count := req.Count
	if count <= 0 {
		count = 100
	}
	if count > 1000 {
		count = 1000
	}
	typFilter := strings.ToLower(strings.TrimSpace(req.Type))
	if typFilter != "" && !validRedisType(typFilter) {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("不支持的类型过滤：%s", req.Type))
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

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	pattern := defaultStr(req.Pattern, "*")
	keys := []string{}
	nextCursor := "0"
	truncated := false

	if cc, ok := rdb.(*redis.ClusterClient); ok {
		// 集群模式：对每个主节点执行完整 SCAN，单次最多收集 2000 个匹配 Key（超出截断并提示缩小匹配）。
		const clusterCap = 2000
		err = cc.ForEachMaster(ctx, func(ctx context.Context, node *redis.Client) error {
			cur := uint64(0)
			for {
				if len(keys) >= clusterCap {
					truncated = true
					return nil
				}
				batch, n, err := node.Scan(ctx, cur, pattern, int64(count)).Result()
				if err != nil {
					return err
				}
				keys = append(keys, batch...)
				cur = n
				if cur == 0 {
					break
				}
			}
			return nil
		})
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	} else {
		cursor, _ := strconv.ParseUint(defaultStr(req.Cursor, "0"), 10, 64)
		// 带类型过滤时，一个 COUNT 批次可能全是其他类型：最多连续循环 20 轮直到有匹配或扫描结束。
		for round := 0; round < 20; round++ {
			batch, n, err := rdb.Scan(ctx, cursor, pattern, int64(count)).Result()
			if err != nil {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
			keys = append(keys, batch...)
			nextCursor = strconv.FormatUint(n, 10)
			cursor = n
			if typFilter == "" || len(keys) > 0 || cursor == 0 {
				break
			}
		}
	}

	// SCAN 可能返回重复 Key，去重后保持顺序。
	seen := make(map[string]struct{}, len(keys))
	uniq := keys[:0]
	for _, k := range keys {
		if _, ok := seen[k]; ok {
			continue
		}
		seen[k] = struct{}{}
		uniq = append(uniq, k)
	}
	keys = uniq

	pipe := rdb.Pipeline()
	typeCmds := make([]*redis.StatusCmd, len(keys))
	ttlCmds := make([]*redis.Cmd, len(keys))
	for i, k := range keys {
		typeCmds[i] = pipe.Type(ctx, k)
		ttlCmds[i] = pipe.Do(ctx, "TTL", k)
	}
	if len(keys) > 0 {
		_, _ = pipe.Exec(ctx)
	}

	out := make([]redisKeyInfo, 0, len(keys))
	for i, k := range keys {
		t := typeCmds[i].Val()
		if typFilter != "" && t != typFilter {
			continue
		}
		ki := redisKeyInfo{Key: k, Type: t, TTL: -2}
		if v, err := ttlCmds[i].Int64(); err == nil {
			ki.TTL = v
		}
		out = append(out, ki)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"keys":      out,
		"cursor":    nextCursor,
		"truncated": truncated,
	})
}

// trimIncompleteUTF8 去掉分段读取时被截断的末尾多字节字符，避免分段边界出现乱码。
func trimIncompleteUTF8(s string) string {
	for i := 0; i < 3 && len(s) > 0; i++ {
		r, size := utf8.DecodeLastRuneInString(s)
		if r != utf8.RuneError || size > 1 {
			break
		}
		s = s[:len(s)-1]
	}
	return s
}

func handleRedisKey(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req redisReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Key == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少 key"))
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

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	typ, err := rdb.Type(ctx, req.Key).Result()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	resp := map[string]any{
		"key":    req.Key,
		"type":   typ,
		"ttl":    int64(-2),
		"exists": typ != "none",
	}
	if ttl, err := rdb.Do(ctx, "TTL", req.Key).Int64(); err == nil {
		resp["ttl"] = ttl
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 200
	}
	if limit > 1000 {
		limit = 1000
	}
	offset := req.Offset
	if offset < 0 {
		offset = 0
	}

	switch typ {
	case "none":
	case "string":
		// 超长值分段读取：offset / limit 以字节计，默认每段 64KB；返回 loaded（已加载到的字节位置）与 hasMore。
		total, _ := rdb.StrLen(ctx, req.Key).Result()
		seg := req.Limit
		if seg <= 0 {
			seg = 65536
		}
		if seg > 1<<20 {
			seg = 1 << 20
		}
		val := ""
		if int64(offset) < total {
			val, err = rdb.GetRange(ctx, req.Key, int64(offset), int64(offset+seg-1)).Result()
			if err != nil && !errors.Is(err, redis.Nil) {
				writeErr(w, http.StatusBadRequest, err)
				return
			}
		}
		if int64(offset)+int64(len(val)) < total {
			val = trimIncompleteUTF8(val)
		}
		loaded := offset + len(val)
		resp["value"] = val
		resp["length"] = total
		resp["offset"] = offset
		resp["loaded"] = loaded
		resp["hasMore"] = int64(loaded) < total
	case "hash":
		cursor, _ := strconv.ParseUint(defaultStr(req.Cursor, "0"), 10, 64)
		keys, next, err := rdb.HScan(ctx, req.Key, cursor, "", int64(limit)).Result()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		pairs := make([][2]string, 0, len(keys)/2)
		for i := 0; i+1 < len(keys); i += 2 {
			pairs = append(pairs, [2]string{keys[i], keys[i+1]})
		}
		resp["pairs"] = pairs
		resp["cursor"] = strconv.FormatUint(next, 10)
		resp["hasMore"] = next != 0
		resp["length"] = rdb.HLen(ctx, req.Key).Val()
	case "list":
		arr, err := rdb.LRange(ctx, req.Key, int64(offset), int64(offset+limit-1)).Result()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		total := rdb.LLen(ctx, req.Key).Val()
		resp["items"] = arr
		resp["offset"] = offset
		resp["length"] = total
		resp["hasMore"] = int64(offset+len(arr)) < total
	case "set":
		cursor, _ := strconv.ParseUint(defaultStr(req.Cursor, "0"), 10, 64)
		arr, next, err := rdb.SScan(ctx, req.Key, cursor, "", int64(limit)).Result()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		resp["items"] = arr
		resp["cursor"] = strconv.FormatUint(next, 10)
		resp["hasMore"] = next != 0
		resp["length"] = rdb.SCard(ctx, req.Key).Val()
	case "zset":
		zs, err := rdb.ZRangeWithScores(ctx, req.Key, int64(offset), int64(offset+limit-1)).Result()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		items := make([]map[string]any, 0, len(zs))
		for _, z := range zs {
			items = append(items, map[string]any{"member": z.Member, "score": z.Score})
		}
		total := rdb.ZCard(ctx, req.Key).Val()
		resp["items"] = items
		resp["offset"] = offset
		resp["length"] = total
		resp["hasMore"] = int64(offset+len(items)) < total
	case "stream":
		slimit := req.Limit
		if slimit <= 0 {
			slimit = 20
		}
		if slimit > 500 {
			slimit = 500
		}
		start := strings.TrimSpace(req.Start)
		if start == "" {
			start = "-"
		}
		msgs, err := rdb.XRangeN(ctx, req.Key, start, "+", int64(slimit)).Result()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		items := make([]map[string]any, 0, len(msgs))
		for _, m := range msgs {
			items = append(items, map[string]any{"id": m.ID, "values": m.Values})
		}
		resp["items"] = items
		resp["length"] = rdb.XLen(ctx, req.Key).Val()
		resp["hasMore"] = len(msgs) == slimit
		if len(msgs) > 0 {
			resp["nextStart"] = "(" + msgs[len(msgs)-1].ID
		}
		// Stream 消费组（XINFO GROUPS / CONSUMERS），旧版 Redis 不支持时返回空列表。
		groups := make([]map[string]any, 0)
		if gs, err := rdb.XInfoGroups(ctx, req.Key).Result(); err == nil {
			for i, g := range gs {
				if i >= 30 {
					break
				}
				gm := map[string]any{
					"name":            g.Name,
					"consumers":       g.Consumers,
					"pending":         g.Pending,
					"lastDeliveredId": g.LastDeliveredID,
					"entriesRead":     g.EntriesRead,
					"lag":             g.Lag,
				}
				cl := make([]map[string]any, 0)
				if cs, err := rdb.XInfoConsumers(ctx, req.Key, g.Name).Result(); err == nil {
					for _, c := range cs {
						cl = append(cl, map[string]any{
							"name":     c.Name,
							"pending":  c.Pending,
							"idle":     int64(c.Idle.Seconds()),
							"inactive": int64(c.Inactive.Seconds()),
						})
					}
				}
				gm["consumerList"] = cl
				groups = append(groups, gm)
			}
		}
		resp["groups"] = groups
	}
	writeJSON(w, http.StatusOK, resp)
}

func handleRedisDelete(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req redisReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if len(req.Keys) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("没有要删除的 key"))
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
	n, err := rdb.Del(ctx, req.Keys...).Result()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": n})
}

// splitCommand 按空白拆分命令，支持单/双引号包裹的参数。
func splitCommand(s string) []string {
	var args []string
	var cur strings.Builder
	var quote rune
	has := false
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
			has = true
		case r == '"' || r == '\'':
			quote = r
			has = true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if has {
				args = append(args, cur.String())
				cur.Reset()
				has = false
			}
		default:
			cur.WriteRune(r)
			has = true
		}
	}
	if has {
		args = append(args, cur.String())
	}
	return args
}

// handleRedisCmd 执行一条原始 Redis 命令（用于命令控制台与其它类型写入）。
func handleRedisCmd(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req redisReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	args := splitCommand(req.Command)
	if len(args) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("请输入命令，例如：KEYS *"))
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

	argv := make([]any, len(args))
	for i, a := range args {
		argv[i] = a
	}
	val, err := rdb.Do(ctx, argv...).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if errors.Is(err, redis.Nil) {
		val = nil
	}
	writeJSON(w, http.StatusOK, map[string]any{"result": val})
}
