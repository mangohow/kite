package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sync"
)

// LLMConfig 是 OpenAI 兼容的大模型接口配置。
type LLMConfig struct {
	BaseURL string `json:"baseUrl"`
	APIKey  string `json:"apiKey"`
	Model   string `json:"model"`
}

// MySQLConn 是一条保存下来的 MySQL 连接配置。
type MySQLConn struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
	Database string `json:"database"`
	// TLS 为空表示不加密；"skip-verify" / "true" 与 go-sql-driver 的 TLSConfig 取值一致。
	TLS string `json:"tls,omitempty"`
}

// RedisConn 是一条 Redis 连接配置。
type RedisConn struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username,omitempty"`
	Password string `json:"password"`
	DB       int    `json:"db"`
	TLS      bool   `json:"tls,omitempty"`
}

// AppConfig 是落在用户配置目录下的全部设置。
type AppConfig struct {
	LLM        LLMConfig   `json:"llm"`
	MySQLConns []MySQLConn `json:"mysqlConns"`
	RedisConns []RedisConn `json:"redisConns"`
	// MarketURL 是插件市场 registry.json 的地址。
	MarketURL string `json:"marketUrl"`
	// DisabledPlugins 是用户禁用的插件 id 列表。
	DisabledPlugins []string `json:"disabledPlugins,omitempty"`
}

var (
	cfgMu   sync.Mutex
	cfgPath string
)

// initConfig 决定配置文件位置（%APPDATA%\kite\config.json）。
func initConfig() {
	d := configDir()
	if err := os.MkdirAll(d, 0o700); err != nil {
		log.Printf("kite: config dir: %v", err)
	}
	cfgPath = filepath.Join(d, "config.json")
}

func loadConfig() AppConfig {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	return readConfigLocked()
}

func readConfigLocked() AppConfig {
	var c AppConfig
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		return c
	}
	_ = json.Unmarshal(b, &c)
	return c
}

// updateConfig 在写锁内读取、修改并写回配置。
func updateConfig(fn func(c *AppConfig)) (AppConfig, error) {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	c := readConfigLocked()
	fn(&c)
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return c, err
	}
	if err := os.WriteFile(cfgPath, b, 0o600); err != nil {
		return c, err
	}
	return c, nil
}
