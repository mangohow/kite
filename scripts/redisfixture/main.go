// Command redisfixture 启动一个进程内 Redis（miniredis）并写入演示数据，
// 供本地开发与界面走查使用（不依赖真实 Redis 服务）。
//
//	go run ./scripts/redisfixture -addr 127.0.0.1:6390
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:6390", "监听地址")
	flag.Parse()

	mr := miniredis.NewMiniRedis()
	if err := mr.StartAddr(*addr); err != nil {
		log.Fatalf("start miniredis: %v", err)
	}
	defer mr.Close()
	if err := seed(mr.Addr()); err != nil {
		log.Fatalf("seed: %v", err)
	}
	fmt.Printf("REDIS_FIXTURE %s\n", mr.Addr())
	fmt.Println("按 Ctrl+C 结束")

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	<-sig
}

func seed(addr string) error {
	rdb := redis.NewClient(&redis.Options{Addr: addr})
	defer rdb.Close()
	ctx := context.Background()

	long := strings.Repeat("Kite Redis 分段加载演示 ", 12000) // 约 300KB，默认 64KB 一段
	if err := rdb.Set(ctx, "kite:long:doc", long, 0).Err(); err != nil {
		return err
	}
	if err := rdb.Set(ctx, "user:1001:profile", `{"id":1001,"name":"Ada","vip":true,"score":98.5}`, 0).Err(); err != nil {
		return err
	}
	if err := rdb.Set(ctx, "session:abc", "token-9f3a2c", 600*time.Second).Err(); err != nil {
		return err
	}
	if err := rdb.Set(ctx, "feature:flags", `{"newUI":true,"betaSearch":false}`, 0).Err(); err != nil {
		return err
	}

	if err := rdb.HSet(ctx, "user:1001", "name", "Ada", "age", "28", "city", "Shanghai", "vip", "1", "email", "ada@example.com").Err(); err != nil {
		return err
	}
	if err := rdb.HSet(ctx, "config:app", "theme", "dark", "lang", "zh-CN", "pageSize", "20").Err(); err != nil {
		return err
	}
	for i := 0; i < 230; i++ {
		if err := rdb.HSet(ctx, "demo:big:hash", fmt.Sprintf("field-%03d", i), fmt.Sprintf("value-%03d", i)).Err(); err != nil {
			return err
		}
	}

	if err := rdb.RPush(ctx, "queue:jobs", "build:1001", "build:1002", "deploy:1003", "email:1004").Err(); err != nil {
		return err
	}
	for i := 0; i < 230; i++ {
		if err := rdb.RPush(ctx, "demo:big:list", fmt.Sprintf("item-%03d", i)).Err(); err != nil {
			return err
		}
	}

	if err := rdb.SAdd(ctx, "tags:article:1", "golang", "redis", "kite", "backend", "cache").Err(); err != nil {
		return err
	}

	if err := rdb.ZAdd(ctx, "rank:game", redis.Z{Score: 98.5, Member: "alice"}, redis.Z{Score: 88, Member: "bob"}, redis.Z{Score: 95, Member: "carol"}, redis.Z{Score: 71, Member: "dave"}, redis.Z{Score: 60, Member: "erin"}).Err(); err != nil {
		return err
	}
	for i := 0; i < 210; i++ {
		if err := rdb.ZAdd(ctx, "demo:big:zset", redis.Z{Score: float64(i), Member: fmt.Sprintf("member-%03d", i)}).Err(); err != nil {
			return err
		}
	}

	for i := 0; i < 12; i++ {
		if err := rdb.XAdd(ctx, &redis.XAddArgs{
			Stream: "events:orders",
			Values: []any{"type", []string{"created", "paid", "shipped"}[i%3], "orderNo", fmt.Sprintf("K2025122%04d", i+1), "amount", fmt.Sprint(100 + i*10)},
		}).Err(); err != nil {
			return err
		}
	}
	if err := rdb.XGroupCreate(ctx, "events:orders", "workers", "0").Err(); err != nil && !strings.Contains(err.Error(), "BUSYGROUP") {
		return err
	}
	if err := rdb.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: "workers", Consumer: "worker-1", Streams: []string{"events:orders", ">"}, Count: 3,
	}).Err(); err != nil {
		return err
	}
	return nil
}
