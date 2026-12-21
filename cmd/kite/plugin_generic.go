package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/egoist/mygo"
)

// 通用插件 API：剪贴板、系统通知、打开外部链接、文件选择对话框。
//
// 每个能力对应一个权限 scope（clipboard / notification / shell / dialog）：
// 只有 manifest.permissions 里声明了对应 scope（且用户已授权）的插件才能调用。
// 具体系统调用通过可变函数注入，便于单元测试在无桌面环境下验证请求校验与权限行为。

var (
	clipboardReadFunc  = func() string { return mygo.Clipboard.ReadText() }
	clipboardWriteFunc = func(text string) { mygo.Clipboard.WriteText(text) }
	openExternalFunc   = func(target string) error { return mygo.Shell.OpenExternal(target) }
	dialogOpenFunc     = func(opts mygo.OpenDialogOptions) ([]string, error) { return mygo.Dialog.Open(opts) }

	notifyMu          sync.Mutex
	liveNotifications []*mygo.Notification
	notifyShowFunc    = defaultNotifyShow
)

// defaultNotifyShow 显示系统通知，并保留最近的通知对象，避免被 GC 提前关闭。
func defaultNotifyShow(opts mygo.NotificationOptions) error {
	n := mygo.NewNotification(opts)
	notifyMu.Lock()
	liveNotifications = append(liveNotifications, n)
	if len(liveNotifications) > 20 {
		old := liveNotifications[0]
		liveNotifications = liveNotifications[1:]
		old.Close()
	}
	notifyMu.Unlock()
	return n.Show()
}

func registerGenericRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/clipboard", handleClipboard)
	mux.HandleFunc("/api/notification", handleNotification)
	mux.HandleFunc("/api/shell/open-external", handleOpenExternal)
	mux.HandleFunc("/api/dialog/open", handleDialogOpen)
}

// genericUnavailable 在 --serve 无界面模式下直接给出清晰错误（这些系统能力需要运行中的桌面应用）。
func genericUnavailable(w http.ResponseWriter) bool {
	if headlessMode {
		writeErr(w, http.StatusServiceUnavailable, errors.New("无界面模式（--serve）下不可用：剪贴板 / 通知 / 外部链接 / 文件对话框需要桌面应用运行"))
		return true
	}
	return false
}

// handleClipboard 读取（GET）或写入（POST {text}）系统剪贴板文本。
func handleClipboard(w http.ResponseWriter, r *http.Request) {
	if genericUnavailable(w) {
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"text": clipboardReadFunc()})
	case http.MethodPost, http.MethodPut:
		var in struct {
			Text string `json:"text"`
		}
		if err := decodeBody(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if len(in.Text) > 1<<20 {
			writeErr(w, http.StatusBadRequest, errors.New("剪贴板内容过大（上限 1MB）"))
			return
		}
		clipboardWriteFunc(in.Text)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		writeErr(w, http.StatusMethodNotAllowed, errors.New("不支持的请求方法"))
	}
}

// handleNotification 发送一条系统通知：POST {title, body, silent}。
func handleNotification(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	if genericUnavailable(w) {
		return
	}
	var in struct {
		Title  string `json:"title"`
		Body   string `json:"body"`
		Silent bool   `json:"silent"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" {
		writeErr(w, http.StatusBadRequest, errors.New("通知标题不能为空"))
		return
	}
	if utf8.RuneCountInString(in.Title) > 120 {
		in.Title = truncateStr(in.Title, 120)
	}
	if utf8.RuneCountInString(in.Body) > 2000 {
		in.Body = truncateStr(in.Body, 2000)
	}
	err := notifyShowFunc(mygo.NotificationOptions{
		Title:  in.Title,
		Body:   in.Body,
		Silent: in.Silent,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("发送通知失败：%w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleOpenExternal 用系统默认应用打开外部链接：POST {url}，仅允许 http / https / mailto。
func handleOpenExternal(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	if genericUnavailable(w) {
		return
	}
	var in struct {
		URL string `json:"url"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	raw := strings.TrimSpace(in.URL)
	if raw == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少 url"))
		return
	}
	if strings.ContainsAny(raw, "\r\n\t") {
		writeErr(w, http.StatusBadRequest, errors.New("链接不能包含控制字符"))
		return
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		writeErr(w, http.StatusBadRequest, errors.New("需要带协议的完整链接，例如 https://kite.run"))
		return
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "mailto":
	default:
		writeErr(w, http.StatusBadRequest, errors.New("只允许打开 http / https / mailto 链接"))
		return
	}
	if len(raw) > 4096 {
		writeErr(w, http.StatusBadRequest, errors.New("链接过长"))
		return
	}
	if err := openExternalFunc(raw); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("打开链接失败：%w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleDialogOpen 弹出系统文件选择框：POST {title, directory, multiple, filters:[{name, extensions}]} → {paths}。
func handleDialogOpen(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	if genericUnavailable(w) {
		return
	}
	var in struct {
		Title     string `json:"title"`
		Directory bool   `json:"directory"`
		Multiple  bool   `json:"multiple"`
		Filters   []struct {
			Name       string   `json:"name"`
			Extensions []string `json:"extensions"`
		} `json:"filters"`
	}
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	opts := mygo.OpenDialogOptions{
		Title:     truncateStr(strings.TrimSpace(in.Title), 80),
		Directory: in.Directory,
		Multiple:  in.Multiple,
	}
	if len(in.Filters) > 8 {
		writeErr(w, http.StatusBadRequest, errors.New("过滤器最多 8 项"))
		return
	}
	for _, f := range in.Filters {
		if len(f.Extensions) > 24 {
			writeErr(w, http.StatusBadRequest, errors.New("单个过滤器的扩展名最多 24 个"))
			return
		}
		ff := mygo.FileFilter{Name: truncateStr(strings.TrimSpace(f.Name), 40)}
		for _, e := range f.Extensions {
			e = strings.TrimSpace(e)
			if e == "" {
				continue
			}
			if strings.ContainsAny(e, "/\\\r\n\t") {
				writeErr(w, http.StatusBadRequest, errors.New("扩展名格式无效"))
				return
			}
			ff.Extensions = append(ff.Extensions, e)
		}
		opts.Filters = append(opts.Filters, ff)
	}
	paths, err := dialogOpenFunc(opts)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("打开文件选择框失败：%w", err))
		return
	}
	if paths == nil {
		paths = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"paths": paths})
}
