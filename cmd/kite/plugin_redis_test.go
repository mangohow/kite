package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

// redisMiniFixture 启动一个进程内 Redis（miniredis）并写入覆盖所有类型的夹具数据。
func redisMiniFixture(t *testing.T) (*miniredis.Miniredis, *http.ServeMux) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	ctx := context.Background()

	// string：普通 + 超长（250 字节，用于分段加载）+ 中文（多字节边界）
	if err := rdb.Set(ctx, "kite:t:str", "plain value", 0).Err(); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("0123456789", 25)
	if err := rdb.Set(ctx, "kite:t:long", long, 0).Err(); err != nil {
		t.Fatal(err)
	}
	if err := rdb.Set(ctx, "kite:t:cn", strings.Repeat("中文", 30), 0).Err(); err != nil {
		t.Fatal(err)
	}
	// hash：300 个字段（分页）
	for i := 0; i < 300; i++ {
		if err := rdb.HSet(ctx, "kite:t:hash", fmt.Sprintf("f%03d", i), fmt.Sprintf("v%03d", i)).Err(); err != nil {
			t.Fatal(err)
		}
	}
	// list：250 个元素（按索引分页），包含重复值用于验证按索引删除
	for i := 0; i < 250; i++ {
		val := fmt.Sprintf("item-%03d", i)
		if i == 3 || i == 8 {
			val = "dup"
		}
		if err := rdb.RPush(ctx, "kite:t:list", val).Err(); err != nil {
			t.Fatal(err)
		}
	}
	// set：60 个成员（游标分页）
	for i := 0; i < 60; i++ {
		if err := rdb.SAdd(ctx, "kite:t:set", fmt.Sprintf("m%02d", i)).Err(); err != nil {
			t.Fatal(err)
		}
	}
	// zset：45 个成员
	for i := 0; i < 45; i++ {
		if err := rdb.ZAdd(ctx, "kite:t:zset", redis.Z{Score: float64(i), Member: fmt.Sprintf("z%02d", i)}).Err(); err != nil {
			t.Fatal(err)
		}
	}
	// stream：30 条消息 + 消费组 g1（并有 2 条待处理）
	for i := 0; i < 30; i++ {
		if err := rdb.XAdd(ctx, &redis.XAddArgs{
			Stream: "kite:t:stream",
			Values: []any{"type", "evt", "n", fmt.Sprint(i)},
		}).Err(); err != nil {
			t.Fatal(err)
		}
	}
	if err := rdb.XGroupCreate(ctx, "kite:t:stream", "g1", "0").Err(); err != nil {
		t.Fatal(err)
	}
	if err := rdb.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: "g1", Consumer: "c1", Streams: []string{"kite:t:stream", ">"}, Count: 2,
	}).Err(); err != nil {
		t.Fatal(err)
	}

	host, portStr, _ := net.SplitHostPort(mr.Addr())
	port, _ := strconv.Atoi(portStr)
	if _, err := updateConfig(func(c *AppConfig) {
		c.RedisConns = []RedisConn{{ID: "mini", Name: "mini", Host: host, Port: port}}
	}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	registerRedisRoutes(mux)
	t.Cleanup(func() { _, _ = updateConfig(func(c *AppConfig) { c.RedisConns = nil }) })
	return mr, mux
}

func TestRedisConnModesValidation(t *testing.T) {
	setupPluginTestEnv(t)
	old := loadConfig().RedisConns
	t.Cleanup(func() { _, _ = updateConfig(func(c *AppConfig) { c.RedisConns = old }) })

	mux := http.NewServeMux()
	registerRedisRoutes(mux)

	// 哨兵：缺主节点名 / 缺地址
	if code, out := livePOST(t, mux, "/api/redis/conns", map[string]any{"name": "s", "mode": "sentinel", "nodes": []string{"10.0.0.1:26379"}}); code != 400 || !strings.Contains(fmt.Sprint(out["error"]), "主节点") {
		t.Fatalf("sentinel missing master = %d %v", code, out)
	}
	if code, out := livePOST(t, mux, "/api/redis/conns", map[string]any{"name": "s", "mode": "sentinel", "masterName": "mymaster"}); code != 400 || !strings.Contains(fmt.Sprint(out["error"]), "哨兵地址") {
		t.Fatalf("sentinel missing nodes = %d %v", code, out)
	}
	if code, out := livePOST(t, mux, "/api/redis/conns", map[string]any{"name": "c", "mode": "cluster"}); code != 400 || !strings.Contains(fmt.Sprint(out["error"]), "种子节点") {
		t.Fatalf("cluster missing nodes = %d %v", code, out)
	}
	if code, _ := livePOST(t, mux, "/api/redis/conns", map[string]any{"name": "t", "timeoutSec": 999}); code != 400 {
		t.Fatalf("timeout out of range should 400, got %d", code)
	}

	// 哨兵：地址归一化（缺省端口 / 去重 / 多分隔符）
	code, out := livePOST(t, mux, "/api/redis/conns", map[string]any{
		"name": "sentinel-a", "mode": "sentinel", "masterName": " mymaster ", "password": "pw",
		"nodes": []string{"10.0.0.1:26379, 10.0.0.2", "redis://10.0.0.1:26379", "  "}, "timeoutSec": 15,
	})
	if code != 200 {
		t.Fatalf("save sentinel = %d %v", code, out)
	}
	saved, _ := out["conn"].(map[string]any)
	if saved["mode"] != "sentinel" || saved["masterName"] != "mymaster" || saved["timeoutSec"] != float64(15) || saved["hasPassword"] != true {
		t.Fatalf("saved sentinel conn = %v", saved)
	}
	if _, has := saved["password"]; has {
		t.Fatalf("password leaked: %v", saved)
	}
	nodes, _ := saved["nodes"].([]any)
	if len(nodes) != 2 || nodes[0] != "10.0.0.1:26379" || nodes[1] != "10.0.0.2:6379" {
		t.Fatalf("normalized nodes = %v", nodes)
	}
	// 再次保存（不传密码）应保留旧密码
	code, out = livePOST(t, mux, "/api/redis/conns", map[string]any{
		"id": saved["id"], "name": "sentinel-b", "mode": "sentinel", "masterName": "mymaster",
		"nodes": []string{"10.0.0.1:26379"}, "timeoutSec": 15,
	})
	if code != 200 {
		t.Fatalf("update sentinel = %d %v", code, out)
	}
	var stored *RedisConn
	for i := range loadConfig().RedisConns {
		if loadConfig().RedisConns[i].ID == saved["id"] {
			stored = &loadConfig().RedisConns[i]
		}
	}
	if stored == nil || stored.Password != "pw" || stored.Name != "sentinel-b" {
		t.Fatalf("stored conn = %+v", stored)
	}

	// 集群：种子节点归一化，DB 强制归零
	code, out = livePOST(t, mux, "/api/redis/conns", map[string]any{
		"name": "cluster-a", "mode": "cluster", "nodes": []string{"10.0.0.3:7000,10.0.0.4"}, "db": 5,
	})
	if code != 200 {
		t.Fatalf("save cluster = %d %v", code, out)
	}
	c2, _ := out["conn"].(map[string]any)
	if c2["mode"] != "cluster" || c2["db"] != float64(0) {
		t.Fatalf("cluster conn = %v", c2)
	}
	cn, _ := c2["nodes"].([]any)
	if len(cn) != 2 || cn[0] != "10.0.0.3:7000" || cn[1] != "10.0.0.4:6379" {
		t.Fatalf("cluster nodes = %v", cn)
	}

	// 未知模式回退 standalone
	code, out = livePOST(t, mux, "/api/redis/conns", map[string]any{"name": "plain", "mode": "weird"})
	if code != 200 {
		t.Fatalf("save plain = %d %v", code, out)
	}
	if p, _ := out["conn"].(map[string]any); p["mode"] != "standalone" {
		t.Fatalf("plain conn mode = %v", p["mode"])
	}
}

func TestRedisFixtureOps(t *testing.T) {
	setupPluginTestEnv(t)
	_, mux := redisMiniFixture(t)
	c := map[string]any{"connId": "mini", "db": 0}

	// 连接测试
	if code, out := livePOST(t, mux, "/api/redis/test", map[string]any{"host": "127.0.0.1", "port": 1}); code != 400 {
		t.Fatalf("test wrong port = %d %v", code, out)
	}
	if code, out := livePOST(t, mux, "/api/redis/databases", map[string]any{"connId": "mini"}); code != 200 || out["mode"] != "standalone" {
		t.Fatalf("databases = %d %v", code, out)
	}

	// ---------- SCAN：COUNT 分页 + 类型过滤 + 非法类型 ----------
	if code, _ := livePOST(t, mux, "/api/redis/scan", map[string]any{"connId": "mini", "pattern": "*", "type": "bogus"}); code != 400 {
		t.Fatalf("invalid type filter should 400, got %d", code)
	}
	scanAll := func(typ string) map[string]string {
		got := map[string]string{}
		cursor := "0"
		for i := 0; i < 50; i++ {
			code, out := livePOST(t, mux, "/api/redis/scan", map[string]any{"connId": "mini", "pattern": "kite:t:*", "cursor": cursor, "count": 2, "type": typ})
			if code != 200 {
				t.Fatalf("scan = %d %v", code, out)
			}
			ks, _ := out["keys"].([]any)
			for _, k := range ks {
				m, _ := k.(map[string]any)
				got[fmt.Sprint(m["key"])] = fmt.Sprint(m["type"])
			}
			cursor = fmt.Sprint(out["cursor"])
			if cursor == "0" {
				break
			}
		}
		return got
	}
	all := scanAll("")
	wantTypes := map[string]string{
		"kite:t:str": "string", "kite:t:long": "string", "kite:t:cn": "string",
		"kite:t:hash": "hash", "kite:t:list": "list", "kite:t:set": "set", "kite:t:zset": "zset", "kite:t:stream": "stream",
	}
	if !reflect.DeepEqual(all, wantTypes) {
		t.Fatalf("scan all = %v, want %v", all, wantTypes)
	}
	if got := scanAll("hash"); !reflect.DeepEqual(got, map[string]string{"kite:t:hash": "hash"}) {
		t.Fatalf("scan type hash = %v", got)
	}
	if got := scanAll("stream"); len(got) != 1 || got["kite:t:stream"] != "stream" {
		t.Fatalf("scan type stream = %v", got)
	}
	// 无匹配
	code, out := livePOST(t, mux, "/api/redis/scan", map[string]any{"connId": "mini", "pattern": "nomatch:*"})
	if code != 200 || len(out["keys"].([]any)) != 0 || out["cursor"] != "0" || out["truncated"] != false {
		t.Fatalf("scan empty = %d %v", code, out)
	}

	// ---------- String 分段加载 + KeepTTL ----------
	code, out = livePOST(t, mux, "/api/redis/key", map[string]any{"connId": "mini", "key": "kite:t:long", "limit": 100})
	if code != 200 || out["length"] != float64(250) || out["loaded"] != float64(100) || out["hasMore"] != true {
		t.Fatalf("long first segment = %d %v", code, out)
	}
	full := fmt.Sprint(out["value"])
	offset := int(out["loaded"].(float64))
	for i := 0; i < 10 && out["hasMore"] == true; i++ {
		code, out = livePOST(t, mux, "/api/redis/key", map[string]any{"connId": "mini", "key": "kite:t:long", "limit": 100, "offset": offset})
		if code != 200 {
			t.Fatalf("long next segment = %d %v", code, out)
		}
		full += fmt.Sprint(out["value"])
		offset = int(out["loaded"].(float64))
	}
	if len(full) != 250 || full != strings.Repeat("0123456789", 25) || out["hasMore"] != false {
		t.Fatalf("long concat len=%d hasMore=%v", len(full), out["hasMore"])
	}
	// 中文按字节分段时不能截断多字节字符
	cnWant := strings.Repeat("中文", 30)
	cnGot := ""
	off := 0
	for i := 0; i < 60; i++ {
		code, out = livePOST(t, mux, "/api/redis/key", map[string]any{"connId": "mini", "key": "kite:t:cn", "limit": 7, "offset": off})
		if code != 200 {
			t.Fatalf("cn segment = %d %v", code, out)
		}
		seg := fmt.Sprint(out["value"])
		if !strings.HasPrefix(cnWant[len(cnGot):], seg) {
			t.Fatalf("cn segment boundary broken: %q at %d", seg, len(cnGot))
		}
		cnGot += seg
		off = int(out["loaded"].(float64))
		if out["hasMore"] != true {
			break
		}
	}
	if cnGot != cnWant {
		t.Fatalf("cn concat mismatch len=%d", len(cnGot))
	}
	// 默认分段（不带 limit）一次 64KB 内完整返回
	if code, out = livePOST(t, mux, "/api/redis/key", map[string]any{"connId": "mini", "key": "kite:t:long"}); code != 200 || out["hasMore"] != false || out["value"] != longOf(250) {
		t.Fatalf("default segment = %d hasMore=%v len=%v", code, out["hasMore"], out["length"])
	}
	// 写入保留原 TTL
	if _, out = livePOST(t, mux, "/api/redis/cmd", map[string]any{"connId": "mini", "command": "SET kite:t:ttlstr v1 EX 600"}); out["result"] != "OK" {
		t.Fatalf("seed ttlstr = %v", out)
	}
	if code, out = livePOST(t, mux, "/api/redis/set", map[string]any{"connId": "mini", "key": "kite:t:ttlstr", "value": "v2", "keepTTL": true}); code != 200 {
		t.Fatalf("set keepTTL = %d %v", code, out)
	}
	_, out = livePOST(t, mux, "/api/redis/key", map[string]any{"connId": "mini", "key": "kite:t:ttlstr"})
	if out["value"] != "v2" || out["ttl"].(float64) <= 0 {
		t.Fatalf("keepTTL result = %v", out)
	}

	// ---------- Hash 游标分页 ----------
	seenFields := map[string]string{}
	cursor := ""
	for i := 0; i < 100; i++ {
		code, out = livePOST(t, mux, "/api/redis/key", map[string]any{"connId": "mini", "key": "kite:t:hash", "cursor": cursor, "limit": 40})
		if code != 200 {
			t.Fatalf("hash page = %d %v", code, out)
		}
		pairs, _ := out["pairs"].([]any)
		for _, p := range pairs {
			arr, _ := p.([]any)
			seenFields[fmt.Sprint(arr[0])] = fmt.Sprint(arr[1])
		}
		cursor = fmt.Sprint(out["cursor"])
		if out["hasMore"] != true {
			break
		}
	}
	if len(seenFields) != 300 || seenFields["f299"] != "v299" || out["length"] != float64(300) {
		t.Fatalf("hash pages = %d fields, length=%v", len(seenFields), out["length"])
	}

	// ---------- List 偏移分页 ----------
	var listItems []string
	ofs := 0
	for i := 0; i < 10; i++ {
		code, out = livePOST(t, mux, "/api/redis/key", map[string]any{"connId": "mini", "key": "kite:t:list", "offset": ofs, "limit": 90})
		if code != 200 || out["length"] != float64(250) {
			t.Fatalf("list page = %d %v", code, out)
		}
		items, _ := out["items"].([]any)
		for _, it := range items {
			listItems = append(listItems, fmt.Sprint(it))
		}
		ofs += len(items)
		if out["hasMore"] != true {
			break
		}
	}
	if len(listItems) != 250 || listItems[0] != "item-000" || listItems[3] != "dup" || listItems[249] != "item-249" {
		t.Fatalf("list pages len=%d first=%v last=%v", len(listItems), listItems[0], listItems[len(listItems)-1])
	}

	// ---------- Set 游标分页 ----------
	seenMembers := map[string]bool{}
	cursor = ""
	for i := 0; i < 100; i++ {
		code, out = livePOST(t, mux, "/api/redis/key", map[string]any{"connId": "mini", "key": "kite:t:set", "cursor": cursor, "limit": 15})
		if code != 200 || out["length"] != float64(60) {
			t.Fatalf("set page = %d %v", code, out)
		}
		items, _ := out["items"].([]any)
		for _, it := range items {
			seenMembers[fmt.Sprint(it)] = true
		}
		cursor = fmt.Sprint(out["cursor"])
		if out["hasMore"] != true {
			break
		}
	}
	if len(seenMembers) != 60 || !seenMembers["m59"] {
		t.Fatalf("set pages = %d", len(seenMembers))
	}

	// ---------- ZSet 偏移分页 ----------
	var zItems []any
	ofs = 0
	for i := 0; i < 10; i++ {
		code, out = livePOST(t, mux, "/api/redis/key", map[string]any{"connId": "mini", "key": "kite:t:zset", "offset": ofs, "limit": 20})
		if code != 200 || out["length"] != float64(45) {
			t.Fatalf("zset page = %d %v", code, out)
		}
		items, _ := out["items"].([]any)
		zItems = append(zItems, items...)
		ofs += len(items)
		if out["hasMore"] != true {
			break
		}
	}
	if len(zItems) != 45 {
		t.Fatalf("zset pages = %d", len(zItems))
	}
	if first, _ := zItems[0].(map[string]any); first["member"] != "z00" || first["score"] != float64(0) {
		t.Fatalf("zset first = %v", first)
	}
	if last, _ := zItems[44].(map[string]any); last["member"] != "z44" || last["score"] != float64(44) {
		t.Fatalf("zset last = %v", last)
	}

	// ---------- Stream 分页 + 消费组 ----------
	code, out = livePOST(t, mux, "/api/redis/key", map[string]any{"connId": "mini", "key": "kite:t:stream", "limit": 10})
	if code != 200 || out["length"] != float64(30) || out["hasMore"] != true {
		t.Fatalf("stream first page = %d %v", code, out)
	}
	items, _ := out["items"].([]any)
	if len(items) != 10 {
		t.Fatalf("stream items = %d", len(items))
	}
	groups, _ := out["groups"].([]any)
	if len(groups) != 1 {
		t.Fatalf("stream groups = %v", out["groups"])
	}
	g0, _ := groups[0].(map[string]any)
	if g0["name"] != "g1" || g0["consumers"] != float64(1) || g0["pending"] != float64(2) {
		t.Fatalf("stream group = %v", g0)
	}
	cl, _ := g0["consumerList"].([]any)
	if len(cl) != 1 {
		t.Fatalf("stream consumers = %v", g0["consumerList"])
	}
	if c0, _ := cl[0].(map[string]any); c0["name"] != "c1" || c0["pending"] != float64(2) {
		t.Fatalf("stream consumer = %v", cl[0])
	}
	// 下一页：起始为上一页最后一条的独占游标，最终拿到 30 条且互不重复
	seenIDs := map[string]bool{}
	next := ""
	for _, it := range items {
		m := it.(map[string]any)
		seenIDs[fmt.Sprint(m["id"])] = true
	}
	next = fmt.Sprint(out["nextStart"])
	if !strings.HasPrefix(next, "(") {
		t.Fatalf("nextStart = %q", next)
	}
	for i := 0; i < 10 && out["hasMore"] == true; i++ {
		code, out = livePOST(t, mux, "/api/redis/key", map[string]any{"connId": "mini", "key": "kite:t:stream", "limit": 10, "start": next})
		if code != 200 {
			t.Fatalf("stream next page = %d %v", code, out)
		}
		items, _ = out["items"].([]any)
		for _, it := range items {
			id := fmt.Sprint(it.(map[string]any)["id"])
			if seenIDs[id] {
				t.Fatalf("duplicate stream id across pages: %s", id)
			}
			seenIDs[id] = true
		}
		next = fmt.Sprint(out["nextStart"])
	}
	if len(seenIDs) != 30 {
		t.Fatalf("stream total pages = %d", len(seenIDs))
	}

	// ---------- 结构化编辑 ----------
	edit := func(body map[string]any) (int, map[string]any) {
		for k, v := range c {
			if _, exists := body[k]; !exists {
				body[k] = v
			}
		}
		return livePOST(t, mux, "/api/redis/edit", body)
	}
	// hash
	if code, out = edit(map[string]any{"key": "kite:t:hash", "op": "hset", "field": "newf", "value": "nv"}); code != 200 || out["result"] != float64(1) {
		t.Fatalf("hset = %d %v", code, out)
	}
	if code, out = edit(map[string]any{"key": "kite:t:hash", "op": "hset", "field": "newf", "value": "nv2"}); code != 200 || out["result"] != float64(0) {
		t.Fatalf("hset update = %d %v", code, out)
	}
	if code, _ = edit(map[string]any{"key": "kite:t:hash", "op": "hdel", "field": "newf"}); code != 200 {
		t.Fatalf("hdel = %d", code)
	}
	if code, _ = edit(map[string]any{"key": "kite:t:hash", "op": "hset", "field": "", "value": "x"}); code != 400 {
		t.Fatalf("hset empty field should 400, got %d", code)
	}
	_, out = livePOST(t, mux, "/api/redis/key", map[string]any{"connId": "mini", "key": "kite:t:hash", "limit": 1000})
	if out["length"] != float64(300) {
		t.Fatalf("hash length after edit = %v", out["length"])
	}
	for _, p := range out["pairs"].([]any) {
		if p.([]any)[0] == "newf" {
			t.Fatalf("hdel did not remove field")
		}
	}

	// list：头尾插入 / 按索引修改 / 按索引删除（重复值只删指定位置）
	if code, out = edit(map[string]any{"key": "kite:t:list", "op": "rpush", "value": "tail-x"}); code != 200 || out["result"] != float64(251) {
		t.Fatalf("rpush = %d %v", code, out)
	}
	if code, out = edit(map[string]any{"key": "kite:t:list", "op": "lpush", "value": "head-x"}); code != 200 || out["result"] != float64(252) {
		t.Fatalf("lpush = %d %v", code, out)
	}
	if code, out = edit(map[string]any{"key": "kite:t:list", "op": "lset", "index": 0, "value": "head-y"}); code != 200 {
		t.Fatalf("lset = %d %v", code, out)
	}
	// lpush 后原索引整体后移一位：索引 4 是第一个 dup，索引 5 是 item-004；按索引删除只删 item-004，不误删前面的 dup
	if code, out = edit(map[string]any{"key": "kite:t:list", "op": "lrem", "index": 5}); code != 200 {
		t.Fatalf("lrem = %d %v", code, out)
	}
	code, out = livePOST(t, mux, "/api/redis/key", map[string]any{"connId": "mini", "key": "kite:t:list", "limit": 10})
	if code != 200 || out["length"] != float64(251) {
		t.Fatalf("list after edit = %d %v", code, out)
	}
	first10, _ := out["items"].([]any)
	wantFirst := []string{"head-y", "item-000", "item-001", "item-002", "dup", "item-005", "item-006", "item-007", "dup", "item-009"}
	for i, w := range wantFirst {
		if fmt.Sprint(first10[i]) != w {
			t.Fatalf("list[%d] = %v, want %s (all=%v)", i, first10[i], w, first10)
		}
	}
	if code, _ = edit(map[string]any{"key": "kite:t:list", "op": "lrem", "index": 99999}); code != 404 && code != 400 {
		t.Fatalf("lrem out of range = %d, want 4xx", code)
	}

	// set
	if code, out = edit(map[string]any{"key": "kite:t:set", "op": "sadd", "member": "newm"}); code != 200 || out["result"] != float64(1) {
		t.Fatalf("sadd = %d %v", code, out)
	}
	if code, out = edit(map[string]any{"key": "kite:t:set", "op": "srem", "member": "newm"}); code != 200 || out["result"] != float64(1) {
		t.Fatalf("srem = %d %v", code, out)
	}
	if code, _ = edit(map[string]any{"key": "kite:t:set", "op": "sadd", "member": ""}); code != 400 {
		t.Fatalf("sadd empty should 400, got %d", code)
	}

	// zset：score=0 也要生效（指针字段），缺 score 报错
	if code, out = edit(map[string]any{"key": "kite:t:zset", "op": "zadd", "member": "zero", "score": 0}); code != 200 {
		t.Fatalf("zadd zero = %d %v", code, out)
	}
	if code, out = edit(map[string]any{"key": "kite:t:zset", "op": "zadd", "member": "zero", "score": 12.5}); code != 200 || out["result"] != float64(0) {
		t.Fatalf("zadd update = %d %v", code, out)
	}
	if code, _ = edit(map[string]any{"key": "kite:t:zset", "op": "zadd", "member": "noscore"}); code != 400 {
		t.Fatalf("zadd missing score should 400, got %d", code)
	}
	if code, out = edit(map[string]any{"key": "kite:t:zset", "op": "zrem", "member": "zero"}); code != 200 || out["result"] != float64(1) {
		t.Fatalf("zrem = %d %v", code, out)
	}

	// stream：追加 + 删除
	code, out = edit(map[string]any{"key": "kite:t:stream", "op": "xadd", "fields": map[string]string{"kind": "manual", "note": "hello"}})
	if code != 200 {
		t.Fatalf("xadd = %d %v", code, out)
	}
	newID := fmt.Sprint(out["result"])
	if newID == "" || !strings.Contains(newID, "-") {
		t.Fatalf("xadd id = %q", newID)
	}
	if code, out = edit(map[string]any{"key": "kite:t:stream", "op": "xdel", "id": newID}); code != 200 || out["result"] != float64(1) {
		t.Fatalf("xdel = %d %v", code, out)
	}
	if code, _ = edit(map[string]any{"key": "kite:t:stream", "op": "xadd", "fields": map[string]string{}}); code != 400 {
		t.Fatalf("xadd empty fields should 400, got %d", code)
	}
	// 新建一个不存在的 stream Key（xadd 隐含创建）
	if code, out = edit(map[string]any{"key": "kite:t:newstream", "op": "xadd", "fields": map[string]string{"a": "1"}}); code != 200 {
		t.Fatalf("xadd new key = %d %v", code, out)
	}

	// TTL：设置 / 保留 / 设为永久
	if code, out = edit(map[string]any{"key": "kite:t:str", "op": "expire", "ttl": 120}); code != 200 {
		t.Fatalf("expire = %d %v", code, out)
	}
	_, out = livePOST(t, mux, "/api/redis/key", map[string]any{"connId": "mini", "key": "kite:t:str"})
	if ttl, _ := out["ttl"].(float64); ttl <= 0 || ttl > 120 {
		t.Fatalf("ttl after expire = %v", out["ttl"])
	}
	if code, out = edit(map[string]any{"key": "kite:t:str", "op": "persist"}); code != 200 {
		t.Fatalf("persist = %d %v", code, out)
	}
	_, out = livePOST(t, mux, "/api/redis/key", map[string]any{"connId": "mini", "key": "kite:t:str"})
	if out["ttl"] != float64(-1) {
		t.Fatalf("ttl after persist = %v", out["ttl"])
	}
	if code, _ = edit(map[string]any{"key": "kite:t:str", "op": "expire", "ttl": 0}); code != 400 {
		t.Fatalf("expire 0 should 400, got %d", code)
	}
	if code, _ = edit(map[string]any{"key": "kite:t:str", "op": "persist"}); code != 404 {
		t.Fatalf("persist without ttl should 404, got %d", code)
	}
	if code, _ = edit(map[string]any{"key": "kite:t:ghost", "op": "expire", "ttl": 10}); code != 404 {
		t.Fatalf("expire missing key should 404, got %d", code)
	}
	if code, _ = edit(map[string]any{"key": "kite:t:str", "op": "nope"}); code != 400 {
		t.Fatalf("unknown op should 400, got %d", code)
	}
	if code, _ = edit(map[string]any{"key": "", "op": "persist"}); code != 400 {
		t.Fatalf("empty key should 400, got %d", code)
	}

	// ---------- INFO / 慢查询 ----------
	code, out = livePOST(t, mux, "/api/redis/info", map[string]any{"connId": "mini"})
	if code != 200 {
		t.Fatalf("info = %d %v", code, out)
	}
	sections, _ := out["sections"].([]any)
	if len(sections) == 0 {
		t.Fatalf("info sections empty: %v", out)
	}
	summary, _ := out["summary"].(map[string]any)
	if _, ok := summary["connectedClients"]; !ok || summary["connMode"] != "standalone" {
		t.Fatalf("info summary = %v", summary)
	}
	// miniredis 不支持 SLOWLOG：应降级为错误提示而不是 500/400
	if _, ok := out["slowlog"].([]any); !ok {
		t.Fatalf("slowlog should be array: %v", out["slowlog"])
	}

	// 批量删除
	code, out = livePOST(t, mux, "/api/redis/delete", map[string]any{"connId": "mini", "db": 0, "keys": []string{"kite:t:newstream", "kite:t:str"}})
	if code != 200 || out["deleted"] != float64(2) {
		t.Fatalf("batch delete = %d %v", code, out)
	}
}

func longOf(n int) string {
	return strings.Repeat("0123456789", n/10)
}

func TestRedisInfoParsing(t *testing.T) {
	raw := "# Server\r\nredis_version:7.2.4\r\nredis_mode:standalone\r\nconfig_file:C:\\redis\\redis.conf\r\n\r\n" +
		"# Clients\r\nconnected_clients:3\r\n\r\n" +
		"# Stats\r\nkeyspace_hits:75\r\nkeyspace_misses:25\r\ninstantaneous_ops_per_sec:12\r\n\r\n" +
		"# Keyspace\r\ndb0:keys=5,expires=2,avg_ttl=100\r\ndb1:keys=7,expires=0,avg_ttl=0\r\n"
	secs := parseRedisInfo(raw)
	if len(secs) != 4 || secs[0].Name != "Server" || secs[1].Name != "Clients" || secs[3].Name != "Keyspace" {
		t.Fatalf("sections = %+v", secs)
	}
	flat := flattenRedisInfo(secs)
	if flat["redis_version"] != "7.2.4" || flat["config_file"] != `C:\redis\redis.conf` || flat["connected_clients"] != "3" {
		t.Fatalf("flat = %v", flat)
	}
	if n := parseRedisKeyspaceTotal(secs); n != 12 {
		t.Fatalf("keyspace total = %d, want 12", n)
	}
	// 无段头的裸键值归入 general
	bare := parseRedisInfo("foo:bar\n# Empty\n")
	if len(bare) != 2 || bare[0].Name != "general" || bare[0].Items[0] != [2]string{"foo", "bar"} || len(bare[1].Items) != 0 {
		t.Fatalf("bare = %+v", bare)
	}

	// SLOWLOG GET 原始数组：id / unix 秒 / 微秒 / argv / 客户端地址 / 客户端名
	slowRaw := []any{
		[]any{int64(128), int64(1700000000), int64(15234), []any{"GET", "kite:key"}, "127.0.0.1:50000", "app"},
		[]any{int64(127), int64(1699999999), int64(900), []any{"PING"}},
		"garbage",
	}
	slow := parseRedisSlowlog(slowRaw)
	if len(slow) != 2 {
		t.Fatalf("slowlog len = %d: %v", len(slow), slow)
	}
	if slow[0]["id"] != int64(128) || slow[0]["durationUs"] != int64(15234) || slow[0]["clientAddr"] != "127.0.0.1:50000" || slow[0]["clientName"] != "app" {
		t.Fatalf("slow[0] = %v", slow[0])
	}
	if argv, _ := slow[0]["argv"].([]string); len(argv) != 2 || argv[0] != "GET" || argv[1] != "kite:key" {
		t.Fatalf("slow[0] argv = %v", slow[0]["argv"])
	}
	if _, has := slow[1]["clientAddr"]; has {
		t.Fatalf("slow[1] should not have clientAddr: %v", slow[1])
	}
	if len(parseRedisSlowlog("not-a-list")) != 0 {
		t.Fatalf("non-list slowlog should be empty")
	}

	// 地址归一化
	got := normalizeHostPorts([]string{"redis://a:6379, b", "a", "c:26379;d", "[::1]:6379"})
	want := []string{"a:6379", "b:6379", "c:26379", "d:6379", "[::1]:6379"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("normalizeHostPorts = %v, want %v", got, want)
	}
}
