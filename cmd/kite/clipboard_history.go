package main

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
)

// ---------- 剪贴板历史（是否启用由宿主在 App.WhenReady 中调用 startClipboardWatcher） ----------
//
// 历史记录保存在 <configDir>/clipboard-history.json（最多 100 条），每条上限 256 KB；
// 新内容插到最前，重复内容置顶去重；通过内置命令 `>clip:` 搜索并回车复制回剪贴板。
// 读取系统剪贴板由 MyGo 的 Clipboard.OnChanged / ReadText 提供（仅在真实 GUI 进程启用）。

const (
	clipboardHistoryMaxItems = 100
	clipboardHistoryMaxBytes = 256 << 10
	clipboardHistoryFile     = "clipboard-history.json"
)

type clipboardEntry struct {
	ID        string `json:"id"`
	Text      string `json:"text"`
	CreatedAt int64  `json:"createdAt"`
}

var clipboardMu sync.Mutex
var clipboardPathLoaded string
var clipboardEntries []clipboardEntry
var clipboardWatcherStarted bool

func clipboardHistoryPath() string { return filepath.Join(configDir(), clipboardHistoryFile) }

// loadClipboardHistoryLocked 读取当前数据目录下的历史文件（数据目录切换时自动重载）。
func loadClipboardHistoryLocked() {
	p := clipboardHistoryPath()
	if clipboardPathLoaded == p {
		return
	}
	clipboardPathLoaded = p
	clipboardEntries = nil
	raw, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var saved []clipboardEntry
	if json.Unmarshal(raw, &saved) != nil {
		return
	}
	clipboardEntries = saved
}

func saveClipboardHistoryLocked() {
	p := clipboardHistoryPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return
	}
	b, err := json.MarshalIndent(clipboardEntries, "", "  ")
	if err != nil {
		return
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, p)
}

func clipboardEntryID(text string, seq int) string {
	sum := sha1.Sum([]byte(text))
	return hex.EncodeToString(sum[:8])
}

// recordClipboardText 记录一段剪贴板文本（忽略空白；与最近一条相同则不重复）。返回是否写入。
func recordClipboardText(text string) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	if len(text) > clipboardHistoryMaxBytes {
		text = strings.ToValidUTF8(text[:clipboardHistoryMaxBytes], "")
		// 截断可能落在多字节字符中间，再裁到合法 UTF-8 边界。
		for len(text) > 0 && !utf8.ValidString(text) {
			text = text[:len(text)-1]
		}
		text = strings.TrimRight(text, "\x00")
	}
	clipboardMu.Lock()
	defer clipboardMu.Unlock()
	loadClipboardHistoryLocked()
	if len(clipboardEntries) > 0 && clipboardEntries[0].Text == text {
		return false
	}
	id := clipboardEntryID(text, len(clipboardEntries))
	out := make([]clipboardEntry, 0, min(len(clipboardEntries)+1, clipboardHistoryMaxItems))
	out = append(out, clipboardEntry{ID: id, Text: text, CreatedAt: time.Now().UnixMilli()})
	for _, e := range clipboardEntries {
		if e.Text == text {
			continue
		}
		if len(out) >= clipboardHistoryMaxItems {
			break
		}
		out = append(out, e)
	}
	clipboardEntries = out
	saveClipboardHistoryLocked()
	return true
}

// clipboardHistorySnapshot 返回按时间倒序的历史副本。
func clipboardHistorySnapshot(query string) []clipboardEntry {
	q := strings.ToLower(strings.TrimSpace(query))
	clipboardMu.Lock()
	defer clipboardMu.Unlock()
	loadClipboardHistoryLocked()
	out := make([]clipboardEntry, 0, len(clipboardEntries))
	for _, e := range clipboardEntries {
		if q != "" && !strings.Contains(strings.ToLower(e.Text), q) {
			continue
		}
		out = append(out, e)
	}
	return out
}

func deleteClipboardEntry(id string) bool {
	clipboardMu.Lock()
	defer clipboardMu.Unlock()
	loadClipboardHistoryLocked()
	for i, e := range clipboardEntries {
		if e.ID == id {
			clipboardEntries = append(clipboardEntries[:i], clipboardEntries[i+1:]...)
			saveClipboardHistoryLocked()
			return true
		}
	}
	return false
}

func clearClipboardHistory() {
	clipboardMu.Lock()
	defer clipboardMu.Unlock()
	loadClipboardHistoryLocked()
	clipboardEntries = nil
	saveClipboardHistoryLocked()
}

// resetClipboardHistoryForTest 清空内存缓存并强制下次重读文件（测试隔离用）。
func resetClipboardHistoryForTest() {
	clipboardMu.Lock()
	clipboardPathLoaded = ""
	clipboardEntries = nil
	clipboardMu.Unlock()
}

// clipboardPreview 生成列表标题：压缩换行、截断到 100 个字符。
func clipboardPreview(text string) string {
	line := strings.Join(strings.Fields(strings.ReplaceAll(text, "\r\n", "\n")), " ")
	if line == "" {
		line = "(空白)"
	}
	r := []rune(line)
	if len(r) > 100 {
		return string(r[:97]) + "…"
	}
	return line
}

func clipboardEntrySubtitle(e clipboardEntry) string {
	n := utf8.RuneCountInString(e.Text)
	t := time.UnixMilli(e.CreatedAt)
	return fmt.Sprintf("%s · %d 字符 · %d 字节", t.Format("01-02 15:04:05"), n, len(e.Text))
}

func buildClipboardCommandItem(e clipboardEntry) CommandItem {
	return CommandItem{
		ID: e.ID, Icon: "copy", Title: clipboardPreview(e.Text), Subtitle: clipboardEntrySubtitle(e), DefaultAction: "copy",
		Buttons: []CommandItemButton{
			{ID: "copy", Label: "复制", Icon: "copy", Primary: true},
			{ID: "delete", Label: "删除", Icon: "delete", Danger: true},
		},
	}
}

// clipboardCommandHandler 实现内置 `>clip:` 命令：列表、复制、删除。
type clipboardCommandHandler struct{}

func (clipboardCommandHandler) Execute(ctx context.Context, query string) (CommandResult, error) {
	entries := clipboardHistorySnapshot(query)
	if len(entries) == 0 {
		return CommandResult{Title: "剪贴板历史", Text: "还没有记录，按 Ctrl+C 复制任意文本后再来。"}, nil
	}
	var b strings.Builder
	for _, e := range entries {
		b.WriteString(clipboardPreview(e.Text))
		b.WriteByte('\n')
	}
	return CommandResult{Title: fmt.Sprintf("剪贴板历史（%d 条）", len(entries)), Text: strings.TrimSpace(b.String())}, nil
}

func (clipboardCommandHandler) List(ctx context.Context, query string) (CommandListResult, error) {
	entries := clipboardHistorySnapshot(query)
	res := CommandListResult{Items: []CommandItem{}}
	if len(entries) == 0 {
		if strings.TrimSpace(query) != "" {
			res.Message = "剪贴板历史里没有匹配「" + strings.TrimSpace(query) + "」的内容"
		} else {
			res.Message = "还没有剪贴板记录。复制一段文本（Ctrl+C）后，再回到这里输入 >clip:"
		}
		return res, nil
	}
	for _, e := range entries {
		res.Items = append(res.Items, buildClipboardCommandItem(e))
	}
	res.Message = fmt.Sprintf("共 %d 条剪贴板历史 · 回车复制到剪贴板", len(entries))
	return res, nil
}

func (clipboardCommandHandler) Act(ctx context.Context, query, itemID, action string) (CommandActionResult, error) {
	entries := clipboardHistorySnapshot("")
	var found *clipboardEntry
	for i := range entries {
		if entries[i].ID == itemID {
			found = &entries[i]
			break
		}
	}
	if found == nil {
		return CommandActionResult{}, errors.New("这条剪贴板记录已不存在")
	}
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "", "default", "copy", "paste":
		if clipboardWriteFunc != nil {
			clipboardWriteFunc(found.Text)
		}
		return CommandActionResult{OK: true, Copied: true, Title: "已复制到剪贴板", Text: clipboardPreview(found.Text)}, nil
	case "delete", "del", "remove":
		deleteClipboardEntry(itemID)
		return CommandActionResult{OK: true, KeepOpen: true, RefreshList: true, Title: "已删除这条剪贴板记录"}, nil
	default:
		return CommandActionResult{}, fmt.Errorf("不支持的操作：%s", action)
	}
}

// startClipboardWatcher 在真实 GUI 进程监听系统剪贴板变化并写入历史。
// 设置 KITE_DISABLE_CLIPBOARD_HISTORY=1 可关闭（e2e / 隐私敏感场景）。
func mygoClipboardOnChanged(fn func()) { mygo.Clipboard.OnChanged(fn) }
func mygoClipboardReadText() string    { return mygo.Clipboard.ReadText() }

func startClipboardWatcher() {
	if os.Getenv("KITE_DISABLE_CLIPBOARD_HISTORY") == "1" {
		return
	}
	clipboardMu.Lock()
	if clipboardWatcherStarted {
		clipboardMu.Unlock()
		return
	}
	clipboardWatcherStarted = true
	clipboardMu.Unlock()
	// 只记录启用之后的新复制；启动时已有的剪贴板内容不写入。
	mygoClipboardOnChanged(func() {
		text := mygoClipboardReadText()
		if strings.TrimSpace(text) == "" {
			return
		}
		// 磁盘写入放到后台，避免阻塞主线程剪贴板事件。
		go recordClipboardText(text)
	})
}
