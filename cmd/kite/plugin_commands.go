package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	pinyin "github.com/mozillazg/go-pinyin"
)

// ---------- 命令与补全子系统（design.md §3） ----------
//
// 三种触发形态共享同一张命令表：
//   1. 显式命名空间：>file:简历（输入 > 后进入 CommandComplete，带命名空间与分隔符进入 CommandArgs）
//   2. 关键词 + 空格：file 简历（首词命中 Keywords → CommandArgs）
//   3. 内容感知：MatchRule 命中当前输入（如粘贴/拖入的文件路径）→ 作为候选推出
//
// 命令解析、补全筛选与排序都是纯内存逻辑；使用频率持久化在宿主 SQLite 的
// command_usage 表，仅执行成功后累加。

type MatchRule struct {
	Type      string   `json:"type"` // regex | over | img | files | window
	Pattern   string   `json:"pattern,omitempty"`
	Exclude   string   `json:"exclude,omitempty"`
	MinLength int      `json:"minLength,omitempty"`
	MaxLength int      `json:"maxLength,omitempty"`
	FileType  []string `json:"fileType,omitempty"`
}

type CommandResult struct {
	Title        string `json:"title,omitempty"`
	Text         string `json:"text"`
	AuthRequired string `json:"authRequired,omitempty"`
	AuthExpired  bool   `json:"authExpired,omitempty"`
}

type RegistryHandler interface {
	Execute(ctx context.Context, query string) (CommandResult, error)
}

type funcCommandHandler func(ctx context.Context, query string) (CommandResult, error)

func (f funcCommandHandler) Execute(ctx context.Context, query string) (CommandResult, error) {
	return f(ctx, query)
}

// RegistryCommand 是命令注册表中的一项（design.md 的 Command 模型；避免与启动器
// 现有 Command 列表条目重名而加 Registry 前缀，行为语义与字段保持一致）。
type RegistryCommand struct {
	Namespace   string          `json:"namespace"`
	Keywords    []string        `json:"keywords,omitempty"`
	AlphaKey    string          `json:"alphaKey"`
	Label       string          `json:"label"`
	Hint        string          `json:"hint"`
	Match       *MatchRule      `json:"match,omitempty"`
	Source      string          `json:"source"` // builtin | plugin:<id>
	AuthService string          `json:"authService,omitempty"`
	handler     RegistryHandler `json:"-"`
}

type InputMode int

const (
	InputNormal InputMode = iota
	InputCommandComplete
	InputCommandArgs
)

type ParsedInput struct {
	Mode      InputMode
	Namespace string
	Query     string
	Raw       string
}

type CommandCandidate struct {
	Namespace   string `json:"namespace"`
	Label       string `json:"label"`
	Hint        string `json:"hint"`
	Group       string `json:"group"` // common | all
	UsageCount  int    `json:"usageCount"`
	AlphaKey    string `json:"alphaKey"`
	Source      string `json:"source"`
	Kind        string `json:"kind,omitempty"` // command | auth
	AuthService string `json:"authService,omitempty"`
}

type ResolveResult struct {
	Mode         string             `json:"mode"` // normal | complete | args | content
	Namespace    string             `json:"namespace,omitempty"`
	Query        string             `json:"query,omitempty"`
	Hint         string             `json:"hint,omitempty"`
	Message      string             `json:"message,omitempty"`
	AuthRequired string             `json:"authRequired,omitempty"`
	AuthExpired  bool               `json:"authExpired,omitempty"`
	Candidates   []CommandCandidate `json:"candidates"`
}

type commandUsage struct {
	count int
	last  int64 // Unix 毫秒
}

type commandSystem struct {
	mu          sync.RWMutex
	initialized bool
	byNS        map[string]*RegistryCommand
}

var cmdSys = &commandSystem{byNS: map[string]*RegistryCommand{}}

var commandNamespaceRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)

func initCommandSubsystem() {
	if _, err := ensureHostDB(); err != nil {
		log.Printf("kite: command db: %v", err)
		return
	}
	cmdSys.mu.Lock()
	if cmdSys.initialized {
		cmdSys.mu.Unlock()
		return
	}
	cmdSys.initialized = true
	if cmdSys.byNS == nil {
		cmdSys.byNS = map[string]*RegistryCommand{}
	}
	// 内置命令
	registerBuiltinCommandsLocked()
	// 从宿主数据库恢复插件命令声明（页面重启后会重新 registerCommand 更新 handler）
	loadPluginCommandsLocked()
	cmdSys.mu.Unlock()
	// 同步插件清单里声明的 registryCommands（首次启动 / 重启后保持可用）
	syncPluginRegistryCommands()
}

func commandRegistryInitialized() bool {
	cmdSys.mu.RLock()
	ok := cmdSys.initialized
	cmdSys.mu.RUnlock()
	return ok
}

// resetCommandSubsystemForTest 清空内存注册表（测试切换临时数据目录时使用）。
func resetCommandSubsystemForTest() {
	cmdSys.mu.Lock()
	cmdSys.byNS = map[string]*RegistryCommand{}
	cmdSys.initialized = false
	cmdSys.mu.Unlock()
}

func ensureCommandRegistry() {
	cmdSys.mu.RLock()
	ok := cmdSys.initialized
	cmdSys.mu.RUnlock()
	if !ok {
		initCommandSubsystem()
	}
}

func registerBuiltinCommandsLocked() {
	now := time.Now().UnixMilli()
	_ = now
	fileCmd := &RegistryCommand{
		Namespace: "file", Keywords: []string{"file"}, Label: "搜索文件", Hint: "输入文件名关键词（如 >file:简历 或 file 简历）",
		AlphaKey: commandAlphaKey("搜索文件"), Source: "builtin",
		Match:   &MatchRule{Type: "files", FileType: []string{"file"}},
		handler: fileCommandHandler{kind: FileKindFile, label: "文件"},
	}
	dirCmd := &RegistryCommand{
		Namespace: "dir", Keywords: []string{"dir", "folder"}, Label: "搜索文件夹", Hint: "输入文件夹名关键词（如 >dir:项目）",
		AlphaKey: commandAlphaKey("搜索文件夹"), Source: "builtin",
		Match:   &MatchRule{Type: "files", FileType: []string{"dir"}},
		handler: fileCommandHandler{kind: FileKindDir, label: "文件夹"},
	}
	clipCmd := &RegistryCommand{
		Namespace: "clip", Keywords: []string{"clip", "clipboard", "剪贴板", "历史"}, Label: "剪贴板历史", Hint: "输入关键词筛选（如 >clip:会议），回车复制到剪贴板",
		AlphaKey: commandAlphaKey("剪贴板历史"), Source: "builtin",
		handler: clipboardCommandHandler{},
	}
	winCmd := &RegistryCommand{
		Namespace: "win", Keywords: []string{"win", "window", "窗口", "切换"}, Label: "切换窗口", Hint: "输入标题或进程筛选（如 >win:浏览器），回车切换窗口",
		AlphaKey: commandAlphaKey("切换窗口"), Source: "builtin",
		handler: windowCommandHandler{},
	}
	for _, c := range []*RegistryCommand{fileCmd, dirCmd, clipCmd, winCmd} {
		cmdSys.byNS[c.Namespace] = c
		upsertCommandUsageRow(c.Namespace, c.AlphaKey)
	}
}

func loadPluginCommandsLocked() {
	db, err := ensureHostDB()
	if err != nil {
		return
	}
	type row struct{ pluginID, ns, label, hint, keywords string }
	var parsed []row
	rows, err := db.Query("SELECT plugin_id, namespace, label, hint, keywords FROM plugin_commands ORDER BY plugin_id, namespace")
	if err != nil {
		return
	}
	for rows.Next() {
		var r row
		if rows.Scan(&r.pluginID, &r.ns, &r.label, &r.hint, &r.keywords) == nil {
			parsed = append(parsed, r)
		}
	}
	_ = rows.Close()
	for _, r := range parsed {
		if !commandNamespaceRe.MatchString(r.ns) || !pluginIDValid(r.pluginID) {
			continue
		}
		if _, exists := cmdSys.byNS[r.ns]; exists {
			continue
		}
		var kws []string
		for _, k := range strings.Split(r.keywords, ",") {
			if k = strings.TrimSpace(k); k != "" {
				kws = append(kws, k)
			}
		}
		if len(kws) == 0 {
			kws = []string{r.ns}
		}
		cmd := &RegistryCommand{
			Namespace: r.ns, Keywords: kws, Label: r.label, Hint: r.hint, AlphaKey: commandAlphaKey(r.label),
			Source: "plugin:" + r.pluginID, handler: &pluginCommandHandler{pluginID: r.pluginID, namespace: r.ns},
		}
		cmdSys.byNS[r.ns] = cmd
		upsertCommandUsageRow(r.ns, cmd.AlphaKey)
	}
}

// ---------- 插件清单声明的 registryCommands 同步 ----------

var (
	manifestCmdMu sync.Mutex
	manifestCmdNS = map[string]string{} // namespace -> 声明它的插件 id
)

func pluginHasPermission(p PluginManifest, scope string) bool {
	for _, x := range p.Permissions {
		if x == scope || x == "*" {
			return true
		}
	}
	return false
}

// syncPluginRegistryCommands 把各插件 plugin.json 里 registryCommands 声明的命令
// 同步进命令注册表：新增 / 更新 / 移除（插件卸载、禁用、删除声明后）。
func syncPluginRegistryCommands() {
	ensureCommandRegistry()
	pluginMu.RLock()
	list := make([]PluginManifest, len(pluginList))
	copy(list, pluginList)
	disabled := make(map[string]bool, len(disabledPlugins))
	for k, v := range disabledPlugins {
		disabled[k] = v
	}
	pluginMu.RUnlock()

	type declared struct {
		pluginID string
		rc       PluginRegistryCommand
	}
	desired := map[string]declared{}
	for _, p := range list {
		if disabled[p.ID] || pluginIncompatible(p) || !pluginHasPermission(p, "commands") {
			continue
		}
		for _, rc := range p.RegistryCommands {
			ns := strings.ToLower(strings.TrimSpace(rc.Namespace))
			if ns == "" || !commandNamespaceRe.MatchString(ns) {
				log.Printf("kite: plugin %s registryCommand invalid namespace %q", p.ID, rc.Namespace)
				continue
			}
			if prev, ok := desired[ns]; ok {
				if prev.pluginID != p.ID {
					log.Printf("kite: plugin %s registryCommand %s conflicts with plugin %s", p.ID, ns, prev.pluginID)
				}
				continue
			}
			desired[ns] = declared{pluginID: p.ID, rc: rc}
		}
	}

	// 新增 / 更新
	for ns, d := range desired {
		rc := d.rc
		label := strings.TrimSpace(rc.Label)
		if label == "" {
			label = ns
		}
		hint := strings.TrimSpace(rc.Hint)
		kws := make([]string, 0, len(rc.Keywords))
		seen := map[string]bool{}
		for _, k := range rc.Keywords {
			k = strings.ToLower(strings.TrimSpace(k))
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			kws = append(kws, k)
		}
		if len(kws) == 0 {
			kws = []string{ns}
		}
		cmd := &RegistryCommand{
			Namespace: ns, Keywords: kws, Label: label, Hint: hint,
			AlphaKey: commandAlphaKey(label), Source: "plugin:" + d.pluginID,
			AuthService: strings.TrimSpace(rc.AuthService), Match: rc.Match,
			handler: &pluginCommandHandler{pluginID: d.pluginID, namespace: ns},
		}
		if err := registerCommandInternal(cmd); err != nil {
			log.Printf("kite: plugin %s registryCommand %s: %v", d.pluginID, ns, err)
		}
	}

	// 移除已不再声明的清单命令
	manifestCmdMu.Lock()
	defer manifestCmdMu.Unlock()
	for ns, pid := range manifestCmdNS {
		if d, ok := desired[ns]; ok && d.pluginID == pid {
			continue
		}
		cmdSys.mu.Lock()
		c := cmdSys.byNS[ns]
		removed := false
		if c != nil && c.Source == "plugin:"+pid {
			delete(cmdSys.byNS, ns)
			removed = true
		}
		cmdSys.mu.Unlock()
		if removed {
			if db, err := ensureHostDB(); err == nil {
				_, _ = db.Exec("DELETE FROM command_usage WHERE namespace = ?", ns)
				_, _ = db.Exec("DELETE FROM plugin_commands WHERE plugin_id = ? AND namespace = ?", pid, ns)
			}
		}
		delete(manifestCmdNS, ns)
	}
	for ns, d := range desired {
		cmdSys.mu.RLock()
		c := cmdSys.byNS[ns]
		ok := c != nil && c.Source == "plugin:"+d.pluginID
		cmdSys.mu.RUnlock()
		if ok {
			manifestCmdNS[ns] = d.pluginID
		}
	}
}

func commandIdentifiers(c *RegistryCommand) []string {
	out := []string{strings.ToLower(c.Namespace)}
	for _, k := range c.Keywords {
		out = append(out, strings.ToLower(k))
	}
	return out
}

func identifiersConflict(a, b *RegistryCommand) bool {
	if a == nil || b == nil || a.Namespace == b.Namespace {
		return false
	}
	set := map[string]bool{}
	for _, id := range commandIdentifiers(b) {
		set[id] = true
	}
	for _, id := range commandIdentifiers(a) {
		if set[id] {
			return true
		}
	}
	return false
}

func validateRegistryCommand(c *RegistryCommand) error {
	c.Namespace = strings.ToLower(strings.TrimSpace(c.Namespace))
	if !commandNamespaceRe.MatchString(c.Namespace) {
		return errors.New("namespace 只能是小写字母/数字开头，可含 . _ -，最长 32")
	}
	c.Label = strings.TrimSpace(c.Label)
	if c.Label == "" {
		c.Label = c.Namespace
	}
	c.Hint = strings.TrimSpace(c.Hint)
	if len(c.Keywords) == 0 {
		c.Keywords = []string{c.Namespace}
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(c.Keywords))
	for _, k := range c.Keywords {
		k = strings.ToLower(strings.TrimSpace(k))
		if k == "" || len(k) > 32 || strings.ContainsAny(k, " \t\r\n:") {
			return fmt.Errorf("无效关键词：%q", k)
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, k)
	}
	c.Keywords = out
	if c.AlphaKey == "" {
		c.AlphaKey = commandAlphaKey(c.Label)
	}
	if c.Match != nil {
		if err := validateMatchRule(c.Match); err != nil {
			return err
		}
	}
	return nil
}

// registerCommandInternal 注册或更新命令（同一来源同一 namespace 允许更新；冲突拒绝）。
func registerCommandInternal(c *RegistryCommand) error {
	ensureCommandRegistry()
	if c.Source == "" {
		return errors.New("命令缺少来源")
	}
	nsKey := strings.ToLower(strings.TrimSpace(c.Namespace))
	rawLabel := strings.TrimSpace(c.Label)
	rawHint := strings.TrimSpace(c.Hint)
	cmdSys.mu.RLock()
	var prev *RegistryCommand
	if p, ok := cmdSys.byNS[nsKey]; ok && p.Source == c.Source {
		cp := *p
		prev = &cp
	}
	cmdSys.mu.RUnlock()
	if prev != nil {
		if rawLabel == "" {
			c.Label = prev.Label
		}
		if rawHint == "" {
			c.Hint = prev.Hint
		}
	}
	if err := validateRegistryCommand(c); err != nil {
		return err
	}
	cmdSys.mu.Lock()
	defer cmdSys.mu.Unlock()
	key := c.Namespace
	if old, ok := cmdSys.byNS[key]; ok && old.Source != c.Source {
		return fmt.Errorf("namespace 已被 %s 占用", old.Source)
	}
	for k, other := range cmdSys.byNS {
		if k == key {
			continue
		}
		if identifiersConflict(c, other) {
			return fmt.Errorf("标识符与 %s 的命令 %s 冲突", other.Source, other.Namespace)
		}
	}
	if old, ok := cmdSys.byNS[key]; ok && old.handler != nil && c.handler == nil {
		c.handler = old.handler
	}
	cmdSys.byNS[key] = c
	upsertCommandUsageRow(c.Namespace, c.AlphaKey)
	if strings.HasPrefix(c.Source, "plugin:") {
		pluginID := strings.TrimPrefix(c.Source, "plugin:")
		if db, err := ensureHostDB(); err == nil {
			_, _ = db.Exec(`INSERT INTO plugin_commands(plugin_id, namespace, label, hint, keywords, created_at) VALUES (?,?,?,?,?,?)
				ON CONFLICT(plugin_id, namespace) DO UPDATE SET label = excluded.label, hint = excluded.hint, keywords = excluded.keywords`,
				pluginID, c.Namespace, c.Label, c.Hint, strings.Join(c.Keywords, ","), time.Now().UnixMilli())
		}
	}
	return nil
}

func removePluginCommandsForPlugin(pluginID string) {
	source := "plugin:" + pluginID
	cmdSys.mu.Lock()
	defer cmdSys.mu.Unlock()
	for ns, c := range cmdSys.byNS {
		if c.Source != source {
			continue
		}
		delete(cmdSys.byNS, ns)
		if db, err := ensureHostDB(); err == nil {
			_, _ = db.Exec("DELETE FROM command_usage WHERE namespace = ?", ns)
		}
	}
	if db, err := ensureHostDB(); err == nil {
		_, _ = db.Exec("DELETE FROM plugin_commands WHERE plugin_id = ?", pluginID)
	}
	manifestCmdMu.Lock()
	for ns, pid := range manifestCmdNS {
		if pid == pluginID {
			delete(manifestCmdNS, ns)
		}
	}
	manifestCmdMu.Unlock()
}

func upsertCommandUsageRow(namespace, alphaKey string) {
	db, err := ensureHostDB()
	if err != nil {
		return
	}
	_, _ = db.Exec(`INSERT INTO command_usage(namespace, usage_count, last_used_at, alpha_key) VALUES (?, 0, 0, ?)
		ON CONFLICT(namespace) DO UPDATE SET alpha_key = excluded.alpha_key`, namespace, alphaKey)
}

func recordCommandUsage(namespace string) {
	db, err := ensureHostDB()
	if err != nil {
		return
	}
	_, _ = db.Exec(`INSERT INTO command_usage(namespace, usage_count, last_used_at, alpha_key) VALUES (?, 1, ?, '')
		ON CONFLICT(namespace) DO UPDATE SET usage_count = usage_count + 1, last_used_at = excluded.last_used_at`,
		namespace, time.Now().UnixMilli())
}

func loadCommandUsage() map[string]commandUsage {
	out := map[string]commandUsage{}
	db, err := ensureHostDB()
	if err != nil {
		return out
	}
	rows, err := db.Query("SELECT namespace, usage_count, last_used_at FROM command_usage")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var ns string
		var u commandUsage
		if rows.Scan(&ns, &u.count, &u.last) == nil {
			out[ns] = u
		}
	}
	return out
}

// ---------- 拼音 / 排序 / 筛选（纯函数） ----------

var cmdPinyinOnce sync.Once
var cmdPinyinArgs pinyin.Args

func cmdPinyinPrepare() {
	cmdPinyinOnce.Do(func() {
		cmdPinyinArgs = pinyin.NewArgs()
		cmdPinyinArgs.Fallback = func(r rune, _ pinyin.Args) []string { return []string{string(r)} }
	})
}

// commandAlphaKey：英文数字按小写 ASCII；中文取拼音首字母序列（搜索文件 → sswj）。
func commandAlphaKey(label string) string {
	cmdPinyinPrepare()
	var sb strings.Builder
	for _, r := range label {
		if unicode.Is(unicode.Han, r) {
			if syl := pinyin.Pinyin(string(r), cmdPinyinArgs); len(syl) > 0 && len(syl[0]) > 0 && syl[0][0] != "" {
				rs := []rune(strings.ToLower(syl[0][0]))
				if len(rs) > 0 {
					sb.WriteRune(rs[0])
				}
			}
			continue
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			sb.WriteRune(unicode.ToLower(r))
		}
	}
	return sb.String()
}

// commandFullPinyin：中文转完整拼音（用于「拼音匹配」的拼音全拼命中，如 fanyi → 翻译）。
func commandFullPinyin(label string) string {
	cmdPinyinPrepare()
	var sb strings.Builder
	for _, r := range label {
		if unicode.Is(unicode.Han, r) {
			if syl := pinyin.Pinyin(string(r), cmdPinyinArgs); len(syl) > 0 && len(syl[0]) > 0 {
				sb.WriteString(strings.ToLower(syl[0][0]))
			}
			continue
		}
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			sb.WriteRune(unicode.ToLower(r))
		}
	}
	return sb.String()
}

func isSubsequence(needle, hay string) bool {
	if needle == "" {
		return true
	}
	nr := []rune(needle)
	i := 0
	for _, r := range hay {
		if r == nr[i] {
			i++
			if i == len(nr) {
				return true
			}
		}
	}
	return false
}

// commandMatchConfidence 按 design.md §3.5 分层返回首个命中的置信度层级（1 最高），0 表示不匹配。
func commandMatchConfidence(cmd *RegistryCommand, input string) int {
	q := strings.ToLower(strings.TrimSpace(input))
	if q == "" {
		return 1
	}
	ids := commandIdentifiers(cmd)
	label := strings.ToLower(cmd.Label)
	alpha := strings.ToLower(cmd.AlphaKey)
	fullPy := commandFullPinyin(cmd.Label)
	// 1. 前缀匹配
	for _, id := range ids {
		if strings.HasPrefix(id, q) {
			return 1
		}
	}
	if strings.HasPrefix(label, q) {
		return 1
	}
	// 2. 子序列匹配（namespace / keywords）
	for _, id := range ids {
		if isSubsequence(q, id) {
			return 2
		}
	}
	// 3. 拼音匹配（AlphaKey 首字母或拼音全拼）
	if alpha != "" && (strings.HasPrefix(alpha, q) || isSubsequence(q, alpha)) {
		return 3
	}
	if fullPy != "" && strings.HasPrefix(fullPy, q) {
		return 3
	}
	// 4. Label 匹配（子串 / 子序列）
	if strings.Contains(label, q) || isSubsequence(q, label) {
		return 4
	}
	return 0
}

func commandCommonSettings() (threshold int, windowMs int64) {
	cfg := loadConfig()
	threshold = cfg.CommandCommonThreshold
	if threshold <= 0 {
		threshold = 3
	}
	days := cfg.CommandCommonDays
	if days <= 0 {
		days = 7
	}
	return threshold, int64(days) * 24 * 3600 * 1000
}

func buildCommandCandidates(cmds []*RegistryCommand, usage map[string]commandUsage, nowMs int64) []CommandCandidate {
	threshold, windowMs := commandCommonSettings()
	out := make([]CommandCandidate, 0, len(cmds))
	for _, c := range cmds {
		u := usage[c.Namespace]
		group := "all"
		if u.count >= threshold || (u.last > 0 && nowMs-u.last <= windowMs) {
			group = "common"
		}
		out = append(out, CommandCandidate{
			Namespace: c.Namespace, Label: c.Label, Hint: c.Hint, Group: group,
			UsageCount: u.count, AlphaKey: c.AlphaKey, Source: c.Source, Kind: "command",
			AuthService: c.AuthService,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Group != b.Group {
			return a.Group == "common"
		}
		if a.Group == "common" {
			if a.UsageCount != b.UsageCount {
				return a.UsageCount > b.UsageCount
			}
			if a.AlphaKey != b.AlphaKey {
				return a.AlphaKey < b.AlphaKey
			}
			return a.Label < b.Label
		}
		if a.AlphaKey != b.AlphaKey {
			return a.AlphaKey < b.AlphaKey
		}
		if a.Namespace != b.Namespace {
			return a.Namespace < b.Namespace
		}
		return a.Label < b.Label
	})
	return out
}

// ParseInput 是输入解析纯函数（design.md §3.3）。
func ParseInput(raw string, cmds []RegistryCommand) ParsedInput {
	if !strings.HasPrefix(raw, ">") {
		if ns, q, ok := matchKeywordPrefix(raw, cmds); ok {
			return ParsedInput{Mode: InputCommandArgs, Namespace: ns, Query: q, Raw: raw}
		}
		return ParsedInput{Mode: InputNormal, Raw: raw}
	}
	rest := strings.TrimPrefix(raw, ">")
	if idx := strings.IndexAny(rest, ": "); idx >= 0 {
		ns := strings.ToLower(strings.TrimSpace(rest[:idx]))
		q := strings.TrimSpace(rest[idx+1:])
		if findByNamespace(cmds, ns) != nil {
			return ParsedInput{Mode: InputCommandArgs, Namespace: ns, Query: q, Raw: raw}
		}
	}
	return ParsedInput{Mode: InputCommandComplete, Query: rest, Raw: raw}
}

func findByNamespace(cmds []RegistryCommand, ns string) *RegistryCommand {
	for i := range cmds {
		if strings.EqualFold(cmds[i].Namespace, ns) {
			return &cmds[i]
		}
	}
	return nil
}

func matchKeywordPrefix(raw string, cmds []RegistryCommand) (ns, query string, ok bool) {
	s := strings.TrimLeft(raw, " \t")
	if s == "" || strings.HasPrefix(s, ">") {
		return "", "", false
	}
	word := s
	rest := ""
	if i := strings.IndexAny(s, " \t"); i >= 0 {
		word = s[:i]
		rest = strings.TrimSpace(s[i:])
	}
	word = strings.ToLower(word)
	for i := range cmds {
		for _, kw := range cmds[i].Keywords {
			if strings.ToLower(kw) == word {
				return cmds[i].Namespace, rest, true
			}
		}
	}
	return "", "", false
}

// commandAvailable 判断命令当前是否可用：插件命令要求所属插件已安装、未禁用、
// 版本兼容且已通过权限授权；内置命令始终可用。
func commandAvailable(c *RegistryCommand) bool {
	if c == nil {
		return false
	}
	if c.Source == "builtin" {
		return true
	}
	if id := strings.TrimPrefix(c.Source, "plugin:"); id != c.Source {
		p := findPlugin(id)
		if p == nil || pluginDisabled(id) || pluginIncompatible(*p) {
			return false
		}
		return pluginConsentState(*p) == "approved"
	}
	return true
}

func commandSnapshot() []RegistryCommand {
	cmdSys.mu.RLock()
	defer cmdSys.mu.RUnlock()
	out := make([]RegistryCommand, 0, len(cmdSys.byNS))
	for _, c := range cmdSys.byNS {
		if !commandAvailable(c) {
			continue
		}
		cp := *c
		cp.handler = nil
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Namespace < out[j].Namespace })
	return out
}

func registryCommands() []*RegistryCommand {
	cmdSys.mu.RLock()
	defer cmdSys.mu.RUnlock()
	out := make([]*RegistryCommand, 0, len(cmdSys.byNS))
	for _, c := range cmdSys.byNS {
		if !commandAvailable(c) {
			continue
		}
		out = append(out, c)
	}
	return out
}

func validateMatchRule(rule *MatchRule) error {
	if rule == nil {
		return nil
	}
	t := strings.ToLower(strings.TrimSpace(rule.Type))
	switch t {
	case "regex", "over":
		pat := strings.TrimSpace(rule.Pattern)
		if pat == "" {
			return errors.New("MatchRule 为 " + t + " 时必须填写 pattern")
		}
		re, err := regexp.Compile(pat)
		if err != nil {
			return fmt.Errorf("MatchRule pattern 无效：%w", err)
		}
		if re.MatchString("") && re.MatchString("a") && re.MatchString("测试文本123") && re.MatchString("- _/.") {
			return errors.New("MatchRule 正则过于宽泛（会匹配任意内容），已拒绝")
		}
		if strings.TrimSpace(rule.Exclude) != "" {
			if _, err := regexp.Compile(rule.Exclude); err != nil {
				return fmt.Errorf("MatchRule exclude 无效：%w", err)
			}
		}
	case "files", "img", "window":
	default:
		return fmt.Errorf("不支持的 MatchRule 类型：%s", rule.Type)
	}
	if rule.MinLength < 0 || rule.MaxLength < 0 || (rule.MaxLength > 0 && rule.MinLength > rule.MaxLength) {
		return errors.New("MatchRule 长度范围无效")
	}
	return nil
}

func regexMatch(pattern, s string) bool {
	if strings.TrimSpace(pattern) == "" {
		return false
	}
	ok, err := regexp.MatchString(pattern, s)
	return err == nil && ok
}

// matchContentRule 实现内容感知匹配（design.md §3.1 MatchRule）。
func matchContentRule(rule *MatchRule, raw string) bool {
	if rule == nil {
		return false
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	n := len([]rune(s))
	if rule.MinLength > 0 && n < rule.MinLength {
		return false
	}
	if rule.MaxLength > 0 && n > rule.MaxLength {
		return false
	}
	switch strings.ToLower(rule.Type) {
	case "regex":
		return regexMatch(rule.Pattern, s)
	case "over":
		if !regexMatch(rule.Pattern, s) {
			return false
		}
		if strings.TrimSpace(rule.Exclude) != "" && regexMatch(rule.Exclude, s) {
			return false
		}
		return true
	case "files":
		return matchFilesRule(rule, s)
	case "img":
		lower := strings.ToLower(s)
		if strings.HasPrefix(lower, "data:image/") {
			return true
		}
		ext := strings.ToLower(filepath.Ext(s))
		for _, want := range rule.FileType {
			if strings.TrimPrefix(strings.ToLower(want), ".") == strings.TrimPrefix(ext, ".") {
				return true
			}
		}
		return false
	case "window":
		return false
	default:
		return false
	}
}

func matchFilesRule(rule *MatchRule, raw string) bool {
	path := strings.TrimSpace(strings.Trim(raw, `"`))
	if path == "" || len(path) > 4096 || strings.ContainsAny(path, "\r\n\x00") {
		return false
	}
	st, err := os.Stat(path)
	if err != nil {
		return false
	}
	for _, want := range rule.FileType {
		switch strings.ToLower(strings.TrimSpace(want)) {
		case "file":
			if st.IsDir() {
				return false
			}
		case "dir", "folder":
			if !st.IsDir() {
				return false
			}
		default:
			ext := strings.ToLower(filepath.Ext(path))
			if !strings.EqualFold(strings.TrimPrefix(want, "."), strings.TrimPrefix(ext, ".")) {
				return false
			}
		}
	}
	return true
}

// ---------- 解析入口 ----------

func decorateAuthCandidates(cands []CommandCandidate, res *ResolveResult) {
	for i := range cands {
		svc := cands[i].AuthService
		if svc == "" {
			continue
		}
		authorized, expired, _ := oauthStatusFor(svc)
		if authorized && !expired {
			continue
		}
		svcInfo, err := oauthServiceFor(svc)
		name := svc
		if err == nil {
			name = svcInfo.Name
		}
		cands[i].Kind = "auth"
		if expired {
			cands[i].Label = "重新授权 " + name + "（授权已过期）"
			cands[i].Hint = "按回车重新连接 " + name
			res.AuthExpired = true
		} else {
			cands[i].Label = "授权 " + name
			cands[i].Hint = "按回车打开浏览器授权 " + name
		}
		res.AuthRequired = svc
	}
}

// resolveCommandInput 实现 Resolve 的核心逻辑，返回前端可直接渲染的结构。
func resolveCommandInput(raw string) ResolveResult {
	ensureCommandRegistry()
	cmds := commandSnapshot()
	parsed := ParseInput(raw, cmds)
	nowMs := time.Now().UnixMilli()
	usage := loadCommandUsage()

	switch parsed.Mode {
	case InputCommandComplete:
		q := strings.TrimSpace(parsed.Query)
		var matched []*RegistryCommand
		for _, c := range registryCommands() {
			if commandMatchConfidence(c, q) > 0 {
				matched = append(matched, c)
			}
		}
		msg := ""
		if len(matched) == 0 && q != "" {
			// design.md §3.3：>foo 且 foo 不是已注册 namespace：仍处于 CommandComplete，
			// 展示所有命令 + 轻提示，不自动回退普通搜索。
			for _, c := range registryCommands() {
				matched = append(matched, c)
			}
			msg = fmt.Sprintf("没有名为 %q 的命令，按回车作为普通搜索", q)
		}
		res := ResolveResult{Mode: "complete", Query: q, Message: msg, Candidates: buildCommandCandidates(matched, usage, nowMs)}
		decorateAuthCandidates(res.Candidates, &res)
		return res
	case InputCommandArgs:
		c := findByNamespace(cmds, parsed.Namespace)
		if c == nil {
			return ResolveResult{Mode: "normal"}
		}
		res := ResolveResult{Mode: "args", Namespace: c.Namespace, Query: parsed.Query, Hint: c.Hint, Candidates: []CommandCandidate{}}
		if c.AuthService != "" {
			authorized, expired, _ := oauthStatusFor(c.AuthService)
			if !authorized || expired {
				svcInfo, err := oauthServiceFor(c.AuthService)
				name := c.AuthService
				if err == nil {
					name = svcInfo.Name
				}
				cand := CommandCandidate{
					Namespace: c.Namespace, Label: "授权 " + name, Hint: "按回车打开浏览器授权 " + name,
					Group: "common", AlphaKey: c.AlphaKey, Source: c.Source, Kind: "auth",
					AuthService: c.AuthService,
				}
				if expired {
					cand.Label = "重新授权 " + name + "（授权已过期）"
					cand.Hint = "按回车重新连接 " + name
					res.AuthExpired = true
				}
				res.AuthRequired = c.AuthService
				res.Hint = cand.Label
				res.Message = "尚未授权 " + name + "，按回车授权"
				if expired {
					res.Message = "授权已过期，按回车重新授权 " + name
				}
				res.Candidates = append(res.Candidates, cand)
			}
		}
		return res
	default:
		// 内容感知匹配（普通输入）
		var matched []*RegistryCommand
		for _, c := range registryCommands() {
			if c.Match != nil && matchContentRule(c.Match, raw) {
				matched = append(matched, c)
			}
		}
		if len(matched) > 0 {
			res := ResolveResult{Mode: "content", Candidates: buildCommandCandidates(matched, usage, nowMs)}
			decorateAuthCandidates(res.Candidates, &res)
			return res
		}
		return ResolveResult{Mode: "normal", Candidates: []CommandCandidate{}}
	}
}

// ---------- 执行 ----------

type authRequiredCommandError struct {
	Service string
	Expired bool
	Message string
}

func (e *authRequiredCommandError) Error() string { return e.Message }

func executeRegistryCommand(ctx context.Context, cmd *RegistryCommand, query string) (CommandResult, error) {
	if cmd == nil || cmd.handler == nil {
		return CommandResult{}, errors.New("命令没有可用的处理器")
	}
	return cmd.handler.Execute(ctx, query)
}

func commandErrorEnvelope(msg string, auth *authRequiredCommandError) map[string]any {
	m := map[string]any{"ok": false, "error": msg}
	if auth != nil {
		m["authRequired"] = auth.Service
		m["authExpired"] = auth.Expired
	}
	return m
}

func launcherResolveJSON(raw string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			b, _ := json.Marshal(ResolveResult{Mode: "normal", Candidates: []CommandCandidate{}, Message: fmt.Sprintf("命令解析失败：%v", r)})
			out = string(b)
		}
	}()
	b, err := json.Marshal(resolveCommandInput(raw))
	if err != nil {
		return `{"mode":"normal","candidates":[]}`
	}
	return string(b)
}

func launcherExecuteCommandJSON(namespace, query string) (out string) {
	ensureCommandRegistry()
	marshal := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	defer func() {
		if r := recover(); r != nil {
			out = marshal(commandErrorEnvelope(fmt.Sprintf("命令执行失败：%v", r), nil))
		}
	}()
	cmdSys.mu.RLock()
	cmd := cmdSys.byNS[strings.ToLower(strings.TrimSpace(namespace))]
	cmdSys.mu.RUnlock()
	if cmd == nil {
		return marshal(commandErrorEnvelope("未知命令："+namespace, nil))
	}
	if cmd.Source != "builtin" {
		pluginID := strings.TrimPrefix(cmd.Source, "plugin:")
		pl := findPlugin(pluginID)
		if pl == nil || pluginDisabled(pluginID) || pluginIncompatible(*pl) || pluginConsentState(*pl) != "approved" {
			return marshal(commandErrorEnvelope("插件命令不可用：插件未安装、已禁用、版本不兼容或未授权", nil))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandExecTimeout)
	defer cancel()
	res, err := executeRegistryCommand(ctx, cmd, query)
	if err != nil {
		var authErr *authRequiredCommandError
		if errors.As(err, &authErr) {
			return marshal(commandErrorEnvelope(authErr.Message, authErr))
		}
		msg := err.Error()
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			msg = fmt.Sprintf("命令执行超时（%s）", commandExecTimeout)
		}
		return marshal(commandErrorEnvelope(msg, nil))
	}
	recordCommandUsage(cmd.Namespace)
	return marshal(map[string]any{"ok": true, "result": res})
}

var (
	commandExecTimeout  = 45 * time.Second
	commandEvalInHidden = evalInHiddenPluginPage
)

func launcherStartAuthJSON(service string) string {
	marshal := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	if strings.TrimSpace(service) == "" {
		service = "gitlab"
	}
	if err := oauthStart(context.Background(), service); err != nil {
		return marshal(map[string]any{"ok": false, "error": err.Error()})
	}
	svc, _ := oauthServiceFor(service)
	if svc == nil {
		return marshal(map[string]any{"ok": true})
	}
	authorized, expired, account := oauthStatusFor(svc.Service)
	return marshal(map[string]any{"ok": true, "service": svc.Service, "authorized": authorized, "expired": expired, "account": account})
}

// ---------- 内置命令处理器 ----------

type fileCommandHandler struct {
	kind  FileKind
	label string
}

func (h fileCommandHandler) Execute(ctx context.Context, query string) (CommandResult, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return CommandResult{Title: h.label + "搜索", Text: fmt.Sprintf("请输入要搜索的%s关键词（例如 %s）", h.label, "简历")}, nil
	}
	results, err := searchFiles(ctx, q, h.kind, 30)
	if err != nil {
		return CommandResult{}, err
	}
	if len(results) == 0 {
		return CommandResult{Title: fmt.Sprintf("%s：%s", h.label, q), Text: "没有找到匹配的" + h.label}, nil
	}
	lines := make([]string, 0, len(results))
	for _, r := range results {
		if r.IsDir {
			lines = append(lines, "[文件夹] "+r.Path)
		} else {
			lines = append(lines, "[文件] "+r.Path+"  ("+formatFileSize(r.Size)+")")
		}
	}
	return CommandResult{Title: fmt.Sprintf("找到 %d 个%s", len(results), h.label), Text: strings.Join(lines, "\n")}, nil
}

// ---------- 插件命令 ----------

type pluginCommandHandler struct {
	pluginID  string
	namespace string
}

func (h *pluginCommandHandler) Execute(ctx context.Context, query string) (CommandResult, error) {
	p := findPlugin(h.pluginID)
	if p == nil {
		return CommandResult{}, errors.New("插件不存在或已被卸载")
	}
	if pluginDisabled(h.pluginID) {
		return CommandResult{}, errors.New("插件已被禁用")
	}
	if pluginIncompatible(*p) {
		return CommandResult{}, fmt.Errorf("插件需要 Kite %s 及以上版本", p.MinAppVersion)
	}
	if pluginConsentState(*p) != "approved" {
		return CommandResult{}, errors.New("插件尚未获得权限授权")
	}
	script := fmt.Sprintf("window.__utools_dispatchCommand(%q, %q)", h.namespace, query)
	if pg := scheduleActivePage(h.pluginID); pg != nil {
		v, err := pg.EvalContext(ctx, script)
		return pluginCommandResult(v, err)
	}
	ready := fmt.Sprintf(`!!(window.utools && typeof window.__utools_dispatchCommand === "function" && typeof window.utools.__commandHandlerReady === "function" && window.utools.__commandHandlerReady(%q))`, h.namespace)
	v, err := commandEvalInHidden(ctx, h.pluginID, ready, script, 3*time.Second)
	return pluginCommandResult(v, err)
}

// pluginCommandResult 把插件命令的返回值归一化；插件返回 {authRequired, authExpired}
// 时转换为 authRequiredCommandError，让启动器展示重新授权提示且不累加使用频率。
func pluginCommandResult(v any, err error) (CommandResult, error) {
	res, err := commandResultFromEval(v, err)
	if err != nil {
		return CommandResult{}, err
	}
	if res.AuthRequired != "" {
		msg := strings.TrimSpace(res.Text)
		if msg == "" {
			msg = "需要重新授权"
		}
		return CommandResult{}, &authRequiredCommandError{Service: res.AuthRequired, Expired: res.AuthExpired, Message: msg}
	}
	return res, nil
}

func commandResultFromEval(v any, err error) (CommandResult, error) {
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return CommandResult{}, fmt.Errorf("插件命令执行超时（%s）", commandExecTimeout)
		}
		if errors.Is(err, errNoHeadlessWindow) {
			return CommandResult{}, errors.New("插件未打开窗口，且无界面模式下无法拉起隐藏页面")
		}
		return CommandResult{}, fmt.Errorf("插件命令失败：%w", err)
	}
	switch x := v.(type) {
	case nil:
		return CommandResult{Text: "（插件命令没有返回内容）"}, nil
	case string:
		return CommandResult{Text: x}, nil
	case map[string]any:
		res := CommandResult{}
		if t, ok := x["title"].(string); ok {
			res.Title = t
		}
		if t, ok := x["text"].(string); ok {
			res.Text = t
		} else if t, ok := x["error"].(string); ok {
			res.Text = t
		} else {
			b, _ := json.Marshal(x)
			res.Text = string(b)
		}
		if s, ok := x["authRequired"].(string); ok {
			res.AuthRequired = s
		}
		if b, ok := x["authExpired"].(bool); ok {
			res.AuthExpired = b
		}
		return res, nil
	default:
		b, _ := json.Marshal(x)
		return CommandResult{Text: string(b)}, nil
	}
}

// ---------- 插件命令注册 HTTP 接口 ----------

func registerCommandRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/commands/register", handleCommandRegister)
	mux.HandleFunc("/api/files/test", handleFilesTest)
}

func handleCommandRegister(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, err := pluginOwner(r)
	if err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	if owner == "" || !pluginIDValid(owner) {
		writeErr(w, http.StatusForbidden, errors.New("命令注册仅限插件调用"))
		return
	}
	var in struct {
		Namespace string `json:"namespace"`
		Label     string `json:"label"`
		Hint      string `json:"hint"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	ns := strings.ToLower(strings.TrimSpace(in.Namespace))
	if ns == "" {
		writeErr(w, http.StatusBadRequest, errors.New("namespace 不能为空"))
		return
	}
	cmd := &RegistryCommand{
		Namespace: ns, Label: in.Label, Hint: in.Hint, Source: "plugin:" + owner,
		handler: &pluginCommandHandler{pluginID: owner, namespace: ns},
	}
	if err := registerCommandInternal(cmd); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "namespace": cmd.Namespace})
}

// handleFilesTest 测试文件索引通道：Everything HTTP 是否可达、es.exe 是否存在、最小索引根目录。
func handleFilesTest(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodGet) {
		return
	}
	cfg := loadConfig()
	s := &fileSearchService{}
	evOK, evErr := s.probeEverything(r.Context())
	esPath := resolveEsPath(cfg)
	roots := normalizeSearchRoots(cfg.FileSearchRoots)
	writeJSON(w, http.StatusOK, map[string]any{
		"everything": map[string]any{"available": evOK, "error": errString(evErr)},
		"bundled":    bundledEverythingInfo(),
		"es":         map[string]any{"available": esPath != "", "path": esPath},
		"roots":      roots,
	})
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// ---------- 启动器绑定方法（mygo generate 生成前端类型化函数） ----------

// Resolve 解析命令输入并返回补全候选 / 模式（JSON 字符串）。
func (Launcher) Resolve(raw string) string { return launcherResolveJSON(raw) }

// ExecuteCommand 执行一条命令并返回 JSON 结果（成功时更新使用频率）。
func (Launcher) ExecuteCommand(namespace string, query string) string {
	return launcherExecuteCommandJSON(namespace, query)
}

// StartAuth 启动远程服务的 OAuth 授权流程（阻塞到回调完成或超时），返回 JSON 状态。
func (Launcher) StartAuth(service string) string { return launcherStartAuthJSON(service) }
