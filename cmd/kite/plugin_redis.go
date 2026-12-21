package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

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
}

// handleRedisSet 新建或覆盖一个 String 类型的 Key（可带秒级 TTL）。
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
	if err := rdb.Set(ctx, req.Key, req.Value, exp).Err(); err != nil {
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

// resolveTestConn 解析“测试连接”的目标：密码留空且指定了已保存连接时复用已保存密码。
func (req redisReq) resolveTestConn() (RedisConn, error) {
	conn := RedisConn{
		Host:     defaultStr(req.Host, "127.0.0.1"),
		Port:     defaultInt(req.Port, 6379),
		Username: req.Username,
		Password: req.Password,
		TLS:      req.TLS,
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
			break
		}
	}
	return conn, nil
}

func openRedis(c RedisConn, db int) (*redis.Client, error) {
	var tlsCfg *tls.Config
	if c.TLS {
		// 便捷模式：跳过证书校验，适用于自签证书的内网实例。
		tlsCfg = &tls.Config{InsecureSkipVerify: true}
	}
	rdb := redis.NewClient(&redis.Options{
		Addr:         net.JoinHostPort(defaultStr(c.Host, "127.0.0.1"), strconv.Itoa(defaultInt(c.Port, 6379))),
		Username:     c.Username,
		Password:     c.Password,
		DB:           db,
		TLSConfig:    tlsCfg,
		DialTimeout:  6 * time.Second,
		ReadTimeout:  6 * time.Second,
		WriteTimeout: 6 * time.Second,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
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
	writeJSON(w, http.StatusOK, map[string]any{"databases": list, "count": count})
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

	cursor, _ := strconv.ParseUint(defaultStr(req.Cursor, "0"), 10, 64)
	keys, next, err := rdb.Scan(ctx, cursor, defaultStr(req.Pattern, "*"), 100).Result()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	pipe := rdb.Pipeline()
	typeCmds := make([]*redis.StatusCmd, len(keys))
	ttlCmds := make([]*redis.Cmd, len(keys))
	for i, k := range keys {
		typeCmds[i] = pipe.Type(ctx, k)
		ttlCmds[i] = pipe.Do(ctx, "TTL", k)
	}
	_, _ = pipe.Exec(ctx)

	out := make([]redisKeyInfo, 0, len(keys))
	for i, k := range keys {
		ki := redisKeyInfo{Key: k, Type: typeCmds[i].Val(), TTL: -2}
		if v, err := ttlCmds[i].Int64(); err == nil {
			ki.TTL = v
		}
		out = append(out, ki)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"keys":   out,
		"cursor": strconv.FormatUint(next, 10),
	})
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

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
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

	switch typ {
	case "none":
	case "string":
		v, err := rdb.Get(ctx, req.Key).Result()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		resp["length"] = len(v)
		resp["value"] = truncateStr(v, 200000)
	case "hash":
		m, err := rdb.HGetAll(ctx, req.Key).Result()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		fields := make([]string, 0, len(m))
		for f := range m {
			fields = append(fields, f)
		}
		sort.Strings(fields)
		pairs := make([][2]string, 0, len(fields))
		for _, f := range fields {
			pairs = append(pairs, [2]string{f, m[f]})
		}
		resp["pairs"] = pairs
		resp["length"] = len(pairs)
	case "list":
		arr, err := rdb.LRange(ctx, req.Key, 0, 499).Result()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		resp["items"] = arr
		resp["length"] = rdb.LLen(ctx, req.Key).Val()
	case "set":
		arr, err := rdb.SMembers(ctx, req.Key).Result()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		sort.Strings(arr)
		resp["items"] = arr
		resp["length"] = rdb.SCard(ctx, req.Key).Val()
	case "zset":
		zs, err := rdb.ZRangeWithScores(ctx, req.Key, 0, 499).Result()
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		items := make([]map[string]any, 0, len(zs))
		for _, z := range zs {
			items = append(items, map[string]any{"member": z.Member, "score": z.Score})
		}
		resp["items"] = items
		resp["length"] = rdb.ZCard(ctx, req.Key).Val()
	case "stream":
		resp["length"] = rdb.XLen(ctx, req.Key).Val()
		msgs, _ := rdb.XRangeN(ctx, req.Key, "-", "+", 20).Result()
		items := make([]map[string]any, 0, len(msgs))
		for _, m := range msgs {
			items = append(items, map[string]any{"id": m.ID, "values": m.Values})
		}
		resp["items"] = items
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
