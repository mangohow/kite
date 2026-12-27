package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// LLMConfig 是旧版单模型配置（仅用于兼容历史配置与测试）。
// 新版多模型配置保存在 AppConfig.LLMProfiles；启动时由 ensureLLMProfiles 自动迁移。
type LLMConfig struct {
	BaseURL string `json:"baseUrl"`
	APIKey  string `json:"apiKey"`
	Model   string `json:"model"`
}

// LLMProfile 是宿主「大模型管理」中的一条模型配置（OpenAI 兼容接口）。
// APIKey 加密落盘，任何接口都不会回显；插件只能通过宿主接口调用，拿不到 Key。
type LLMProfile struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	BaseURL string `json:"baseUrl"`
	APIKey  string `json:"apiKey,omitempty"`
	Model   string `json:"model"`
	// HasKey 仅用于接口响应，告知前端是否已保存 API Key（Key 本身永不回显）。
	HasKey bool `json:"hasKey,omitempty"`
}

// MySQLConn 是一条保存下来的 MySQL 连接配置。
type MySQLConn struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password,omitempty"`
	Database string `json:"database"`
	// TLS 为空表示不加密；"skip-verify" / "true" 与 go-sql-driver 的 TLSConfig 取值一致。
	TLS string `json:"tls,omitempty"`
	// SSH 隧道（可选）：填写 SSHHost 后先通过 SSH 登录跳板机，再从跳板机连接 MySQL；为空表示直连。
	SSHHost     string `json:"sshHost,omitempty"`
	SSHPort     int    `json:"sshPort,omitempty"`
	SSHUser     string `json:"sshUser,omitempty"`
	SSHPassword string `json:"sshPassword,omitempty"`
	SSHKeyPath  string `json:"sshKeyPath,omitempty"`
	// ReadOnly 为该连接默认的只读模式开关（前端可临时切换）。
	ReadOnly bool `json:"readOnly,omitempty"`
	// HasPassword / HasSSHPassword 仅用于接口响应，告知前端已保存密码（密码本身永不回显）。
	HasPassword    bool `json:"hasPassword,omitempty"`
	HasSSHPassword bool `json:"hasSshPassword,omitempty"`
}

// RedisConn 是一条 Redis 连接配置。
type RedisConn struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	DB       int    `json:"db"`
	TLS      bool   `json:"tls,omitempty"`
	// Mode 连接模式：standalone（默认）/ sentinel / cluster。
	Mode string `json:"mode,omitempty"`
	// MasterName 哨兵模式下的主节点名称。
	MasterName string `json:"masterName,omitempty"`
	// Nodes 哨兵地址或集群种子节点（host:port）。
	Nodes []string `json:"nodes,omitempty"`
	// TimeoutSec 连接与读写超时（秒），0 表示默认 6 秒。
	TimeoutSec int `json:"timeoutSec,omitempty"`
	// HasPassword 仅用于接口响应，告知前端已保存密码（密码本身永不回显）。
	HasPassword bool `json:"hasPassword,omitempty"`
}

// DockerConn 是一条远程 Docker 连接配置。
//   - mode = "ssh"：SSH 登录远程主机，再通过 /var/run/docker.sock 访问 Docker（推荐，无需暴露 TCP 端口）；
//   - mode = "tcp"：直接访问远程 Docker Engine HTTP API（2375 / TLS 2376）。
type DockerConn struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Mode            string `json:"mode"` // ssh | tcp
	Host            string `json:"host"`
	Port            int    `json:"port"`
	TLS             bool   `json:"tls,omitempty"` // tcp 模式下使用 https
	User            string `json:"user,omitempty"`
	Password        string `json:"password,omitempty"`        // ssh 密码（加密存储，不返回前端）
	KeyPath         string `json:"keyPath,omitempty"`         // ssh 私钥文件路径（本机路径，可选）
	KeyPassphrase   string `json:"keyPassphrase,omitempty"`   // ssh 私钥口令（可选，加密存储，不返回前端）
	Socket          string `json:"socket,omitempty"`          // ssh 模式下 Docker socket，默认 /var/run/docker.sock
	HostFingerprint string `json:"hostFingerprint,omitempty"` // ssh 主机公钥指纹（SHA256:…）；留空首次连接自动记录（TOFU）
	// tcp + TLS 扩展：自签 / 私有 CA 与客户端证书（mTLS）
	TLSCACert     string `json:"tlsCaCert,omitempty"`     // 服务端 CA 证书 PEM（可选；提供后默认校验服务端证书）
	TLSClientCert string `json:"tlsClientCert,omitempty"` // 客户端证书 PEM（mTLS，可选）
	TLSClientKey  string `json:"tlsClientKey,omitempty"`  // 客户端私钥 PEM（加密存储，不返回前端）
	TLSSkipVerify bool   `json:"tlsSkipVerify,omitempty"` // 仍跳过服务端证书校验（仅测试 / 自签场景）
	// HasPassword / HasKeyPassphrase / HasTLSClientKey 仅用于接口响应，告知前端已保存密钥（密钥本身永不回显）。
	HasPassword      bool `json:"hasPassword,omitempty"`
	HasKeyPassphrase bool `json:"hasKeyPassphrase,omitempty"`
	HasTLSClientKey  bool `json:"hasTlsClientKey,omitempty"`
}

// AppConfig 是落在用户配置目录下的全部设置。
type AppConfig struct {
	// LLM 是旧版单模型配置，仅用于读取历史配置并自动迁移到 LLMProfiles。
	LLM LLMConfig `json:"llm,omitempty"`
	// LLMProfiles 是「大模型管理」里配置的多个 OpenAI 兼容模型；DefaultLLMID 指定默认使用哪个。
	LLMProfiles  []LLMProfile `json:"llmProfiles,omitempty"`
	DefaultLLMID string       `json:"defaultLlmId,omitempty"`
	MySQLConns   []MySQLConn  `json:"mysqlConns"`
	RedisConns   []RedisConn  `json:"redisConns"`
	DockerConns  []DockerConn `json:"dockerConns,omitempty"`
	// MarketURL 是插件市场 registry.json 的地址。
	MarketURL string `json:"marketUrl"`
	// DisabledPlugins 是用户禁用的插件 id 列表。
	DisabledPlugins []string `json:"disabledPlugins,omitempty"`
	// ApprovedPlugins 记录插件权限授权结果：插件 id → 已批准的权限签名（排序后的权限列表），
	// 或 "deny" 表示用户拒绝。缺失表示尚未询问。
	ApprovedPlugins map[string]string `json:"approvedPlugins,omitempty"`
	// TrustedKeys 是插件市场发布者的 Ed25519 公钥（base64），用于校验市场包签名。
	TrustedKeys []string `json:"trustedKeys,omitempty"`
	// Shortcut 是用户自定义的全局快捷键；空表示按默认候选顺序自动选择。
	Shortcut string `json:"shortcut,omitempty"`
	// DevPlugins 是本地开发模式的目录映射：插件 id → 本机源码目录（绝对路径）。
	DevPlugins map[string]string `json:"devPlugins,omitempty"`
	// Pinned 是启动器首页「已固定」的命令 id 列表（app:<id> / plugin:<插件>:<命令> / 内置命令 id）。
	Pinned []string `json:"pinned,omitempty"`
	// LauncherOpacity 是启动器窗口不透明度（0.3–1，缺省 1）。
	LauncherOpacity float64 `json:"launcherOpacity,omitempty"`
	// LauncherWallpaper 是启动器壁纸：空串为默认，或预设 id / "custom"。
	LauncherWallpaper string `json:"launcherWallpaper,omitempty"`
	// LauncherTheme 是启动器主题：空串 / "auto" 跟随系统，"light" / "dark" 强制浅色 / 深色。
	LauncherTheme string `json:"launcherTheme,omitempty"`
	// LauncherWallpaperBlur 是壁纸模糊半径（像素，0–24，缺省 0 不模糊）。
	LauncherWallpaperBlur float64 `json:"launcherWallpaperBlur,omitempty"`
	// LauncherWallpaperDim 是壁纸压暗强度（0–0.8，缺省 0.44）；指针用于区分「未设置」与显式 0。
	LauncherWallpaperDim *float64 `json:"launcherWallpaperDim,omitempty"`
	// LauncherLanguage 是界面语言："zh-CN"（缺省）或 "en"。
	LauncherLanguage string `json:"launcherLanguage,omitempty"`
	// UpdateFeed 是自定义更新源地址（如 http://host:8090/api/updates）；空则使用发布构建内置的更新源。
	UpdateFeed string `json:"updateFeed,omitempty"`
	// ScheduleMaxConcurrent 是每个插件同时执行的后台任务上限（缺省 1，范围 1–32）。
	ScheduleMaxConcurrent int `json:"scheduleMaxConcurrent,omitempty"`
	// CommandCommonThreshold / CommandCommonDays 是补全列表「常用档」的阈值与最近使用窗口。
	CommandCommonThreshold int `json:"commandCommonThreshold,omitempty"`
	CommandCommonDays      int `json:"commandCommonDays,omitempty"`
	// EverythingHost / EverythingPort 是 Everything HTTP 服务器地址（端口 0 表示自动探测常见端口）。
	EverythingHost string `json:"everythingHost,omitempty"`
	EverythingPort int    `json:"everythingPort,omitempty"`
	// EsPath 是 Everything CLI（es.exe）路径；留空时从 PATH 查找。
	EsPath string `json:"esPath,omitempty"`
	// FileSearchRoots 是宿主自建最小文件索引的搜索根目录（Everything/es 不可用时的降级）。
	FileSearchRoots []string `json:"fileSearchRoots,omitempty"`
	// Agent 全局配置（对所有插件生效）：上下文窗口（tokens）、压缩触发比例（%）、单次运行最大步数、工具结果最大字符数。
	AgentContextWindow      int `json:"agentContextWindow,omitempty"`
	AgentCompressAt         int `json:"agentCompressAt,omitempty"`
	AgentMaxSteps           int `json:"agentMaxSteps,omitempty"`
	AgentMaxToolResultChars int `json:"agentMaxToolResultChars,omitempty"`
	// QuickLaunches 是启动器「快捷启动」列表：已安装应用或可执行文件的快捷入口。
	QuickLaunches []QuickLaunchEntry `json:"quickLaunches,omitempty"`
}

var (
	cfgMu   sync.Mutex
	cfgPath string
)

// sanitizeMySQLConn 返回可安全发给前端的连接信息：去掉密码，仅保留是否已保存的标记。
func sanitizeMySQLConn(c MySQLConn) MySQLConn {
	c.HasPassword = c.Password != ""
	c.Password = ""
	c.HasSSHPassword = c.SSHPassword != ""
	c.SSHPassword = ""
	return c
}

func sanitizeMySQLConns(list []MySQLConn) []MySQLConn {
	out := make([]MySQLConn, len(list))
	for i, c := range list {
		out[i] = sanitizeMySQLConn(c)
	}
	return out
}

func sanitizeRedisConn(c RedisConn) RedisConn {
	c.HasPassword = c.Password != ""
	c.Password = ""
	return c
}

func sanitizeRedisConns(list []RedisConn) []RedisConn {
	out := make([]RedisConn, len(list))
	for i, c := range list {
		out[i] = sanitizeRedisConn(c)
	}
	return out
}

func sanitizeDockerConn(c DockerConn) DockerConn {
	c.HasPassword = c.Password != ""
	c.Password = ""
	c.HasKeyPassphrase = c.KeyPassphrase != ""
	c.KeyPassphrase = ""
	c.HasTLSClientKey = c.TLSClientKey != ""
	c.TLSClientKey = ""
	return c
}

func sanitizeDockerConns(list []DockerConn) []DockerConn {
	out := make([]DockerConn, len(list))
	for i, c := range list {
		out[i] = sanitizeDockerConn(c)
	}
	return out
}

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
	if c.ApprovedPlugins == nil {
		c.ApprovedPlugins = map[string]string{}
	}
	return decryptConfigFromDisk(c)
}

// updateConfig 在写锁内读取、修改并写回配置。
func updateConfig(fn func(c *AppConfig)) (AppConfig, error) {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	c := readConfigLocked()
	fn(&c)
	// 敏感字段加密后写入磁盘；返回值仍是明文供内存使用。
	disk, err := encryptConfigForDisk(c)
	if err != nil {
		return c, err
	}
	b, err := json.MarshalIndent(disk, "", "  ")
	if err != nil {
		return c, err
	}
	if err := os.WriteFile(cfgPath, b, 0o600); err != nil {
		return c, err
	}
	return c, nil
}

// secretNeedsEncrypt 报告一个存储值是否还是历史明文。
func secretNeedsEncrypt(v string) bool {
	return v != "" && !strings.HasPrefix(v, secretPrefix)
}

// migrateConfigSecrets 首次启动新版本时把历史明文密码 / API Key 就地加密。
// 已是密文或文件不存在时不做任何事。
func migrateConfigSecrets() {
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		return
	}
	var raw AppConfig
	if json.Unmarshal(b, &raw) != nil {
		return
	}
	needs := secretNeedsEncrypt(raw.LLM.APIKey)
	for _, p := range raw.LLMProfiles {
		needs = needs || secretNeedsEncrypt(p.APIKey)
	}
	for _, c := range raw.MySQLConns {
		needs = needs || secretNeedsEncrypt(c.Password) || secretNeedsEncrypt(c.SSHPassword)
	}
	for _, c := range raw.RedisConns {
		needs = needs || secretNeedsEncrypt(c.Password)
	}
	for _, c := range raw.DockerConns {
		needs = needs || secretNeedsEncrypt(c.Password)
	}
	legacy := len(raw.LLMProfiles) == 0 && legacyLLMConfigured(raw.LLM)
	if !needs && !legacy {
		return
	}
	if _, err := updateConfig(func(c *AppConfig) { ensureLLMProfiles(c) }); err != nil {
		log.Printf("kite: migrate plaintext secrets failed: %v", err)
		return
	}
	log.Printf("kite: plaintext secrets in config.json encrypted at rest")
}
