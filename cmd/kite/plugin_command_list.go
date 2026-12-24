package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ---------- > 命令结果列表与动作（0.15.0） ----------
//
// 输入 `>namespace:query`（或 `namespace query`）后，启动器防抖 140ms 再调用
// Launcher.ListCommand → 宿主 commandList：
//   - 内置 file / dir：搜索文件 / 文件夹，每项带图标、标题、路径小字与右侧按钮；
//   - 插件命令：Eval 插件页（活跃页优先，否则隐藏页）里的 onCommand handler，
//     handler 可返回 { items: [...] }（列表协议）或旧的 { title, text } / 字符串（Legacy）。
//
// 列表项被鼠标单击与按 Enter 是同一个事件：触发默认动作（item.defaultAction，缺省 "default"）；
// 右侧按钮点击触发各自按钮 id 对应的动作。两者都走 Launcher.RunCommandAction → commandAct：
// 内置命令由 Go 执行（打开文件 / 文件夹、在文件管理器中显示、复制路径），
// 插件命令 Eval 插件注册的 onCommandAction handler。

type CommandItemButton struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Icon    string `json:"icon,omitempty"`
	Primary bool   `json:"primary,omitempty"`
	Danger  bool   `json:"danger,omitempty"`
}

type CommandItem struct {
	ID            string              `json:"id"`
	Icon          string              `json:"icon,omitempty"`
	Title         string              `json:"title"`
	Subtitle      string              `json:"subtitle,omitempty"`
	DefaultAction string              `json:"defaultAction,omitempty"`
	Buttons       []CommandItemButton `json:"buttons,omitempty"`
}

type CommandListResult struct {
	OK           bool   `json:"ok"`
	Error        string `json:"error,omitempty"`
	Namespace    string `json:"namespace,omitempty"`
	Query        string `json:"query,omitempty"`
	Hint         string `json:"hint,omitempty"`
	Message      string `json:"message,omitempty"`
	AuthRequired string `json:"authRequired,omitempty"`
	AuthExpired  bool   `json:"authExpired,omitempty"`
	// Legacy 为 true 表示这是旧协议命令返回的纯文本结果（{title,text} / 字符串），
	// 启动器会显示文本并在回车时回退到 ExecuteCommand。
	Legacy bool          `json:"legacy,omitempty"`
	Title  string        `json:"title,omitempty"`
	Text   string        `json:"text,omitempty"`
	Items  []CommandItem `json:"items"`
}

type CommandActionResult struct {
	OK           bool   `json:"ok"`
	Error        string `json:"error,omitempty"`
	AuthRequired string `json:"authRequired,omitempty"`
	AuthExpired  bool   `json:"authExpired,omitempty"`
	Title        string `json:"title,omitempty"`
	Text         string `json:"text,omitempty"`
	Copied       bool   `json:"copied,omitempty"`
	KeepOpen     bool   `json:"keepOpen,omitempty"`
	// RefreshList 为 true 时启动器在动作完成后重新拉取当前命令列表（如删除剪贴板记录）。
	RefreshList bool `json:"refreshList,omitempty"`
	// Copy 是动作要求宿主写入剪贴板的内容，由宿主执行后清空，不回传前端。
	Copy string `json:"-"`
}

type commandLister interface {
	List(ctx context.Context, query string) (CommandListResult, error)
}

type commandActor interface {
	Act(ctx context.Context, query, itemID, action string) (CommandActionResult, error)
}

var (
	commandListTimeout  = 12 * time.Second
	commandActTimeout   = 30 * time.Second
	commandListMaxItems = 200
	commandListMaxBtns  = 8

	systemOpenPathFunc   = openPathWithSystem
	systemRevealPathFunc = revealPathInFileManager
	systemRunAsAdminFunc = defaultRunAsAdmin
)

func emptyCommandListResult() CommandListResult {
	return CommandListResult{Items: []CommandItem{}}
}

// lookupCommandForUse 查找命令并做可用性校验（插件存在 / 未禁用 / 版本兼容 / 已授权）。
func lookupCommandForUse(namespace string) (*RegistryCommand, error) {
	ensureCommandRegistry()
	ns := strings.ToLower(strings.TrimSpace(namespace))
	if ns == "" {
		return nil, errors.New("缺少命令名")
	}
	cmdSys.mu.RLock()
	cmd := cmdSys.byNS[ns]
	cmdSys.mu.RUnlock()
	if cmd == nil {
		return nil, errors.New("未知命令：" + namespace)
	}
	if cmd.Source != "builtin" {
		pluginID := strings.TrimPrefix(cmd.Source, "plugin:")
		pl := findPlugin(pluginID)
		if pl == nil || pluginDisabled(pluginID) || pluginIncompatible(*pl) || pluginConsentState(*pl) != "approved" {
			return nil, errors.New("插件命令不可用：插件未安装、已禁用、版本不兼容或未授权")
		}
	}
	return cmd, nil
}

// commandAuthGate 判断命令是否需要先完成 OAuth 授权。
func commandAuthGate(cmd *RegistryCommand) (required, expired bool, service, message string) {
	if cmd == nil || cmd.AuthService == "" {
		return false, false, "", ""
	}
	authorized, exp, _ := oauthStatusFor(cmd.AuthService)
	if authorized && !exp {
		return false, false, "", ""
	}
	name := cmd.AuthService
	if svc, err := oauthServiceFor(cmd.AuthService); err == nil {
		name = svc.Name
	}
	if exp {
		return true, true, cmd.AuthService, "授权已过期，按回车重新授权 " + name
	}
	return true, false, cmd.AuthService, "尚未授权 " + name + "，按回车授权"
}

// commandFailureText 把命令 / 动作错误转换成给用户看的文案。
func commandFailureText(err error) string {
	if err == nil {
		return ""
	}
	var authErr *authRequiredCommandError
	if errors.As(err, &authErr) {
		return authErr.Message
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "命令执行超时"
	}
	if errors.Is(err, errNoHeadlessWindow) {
		return "插件未打开窗口，且无界面模式下无法拉起隐藏页面"
	}
	return err.Error()
}

// ---------- 宿主入口：列表 / 动作 ----------

// commandList 返回某条命令在当前关键词下的结果列表（供启动器下拉渲染）。
func commandList(namespace, query string) CommandListResult {
	cmd, err := lookupCommandForUse(namespace)
	if err != nil {
		res := emptyCommandListResult()
		res.Error = err.Error()
		return res
	}
	res := emptyCommandListResult()
	res.OK = true
	res.Namespace = cmd.Namespace
	res.Query = query
	res.Hint = cmd.Hint
	if required, expired, svc, msg := commandAuthGate(cmd); required {
		res.AuthRequired, res.AuthExpired, res.Message = svc, expired, msg
		return res
	}

	ctx, cancel := context.WithTimeout(context.Background(), commandListTimeout)
	defer cancel()

	var out CommandListResult
	var lerr error
	if lister, ok := cmd.handler.(commandLister); ok {
		out, lerr = lister.List(ctx, query)
	} else {
		// 没有列表能力的命令：退回旧的文本执行协议。
		var cr CommandResult
		cr, lerr = executeRegistryCommand(ctx, cmd, query)
		out = CommandListResult{Legacy: true, Title: cr.Title, Text: cr.Text}
	}
	if lerr != nil {
		fail := emptyCommandListResult()
		fail.Error = commandFailureText(lerr)
		fail.Namespace, fail.Query, fail.Hint = cmd.Namespace, query, cmd.Hint
		return fail
	}
	out.OK = true
	out.Namespace, out.Query, out.Hint = cmd.Namespace, query, cmd.Hint
	if out.Items == nil {
		out.Items = []CommandItem{}
	}
	return out
}

// commandAct 执行列表项上的动作：action 为 "default" / 空表示鼠标单击或 Enter 的默认动作。
func commandAct(namespace, query, itemID, action string) CommandActionResult {
	cmd, err := lookupCommandForUse(namespace)
	if err != nil {
		return CommandActionResult{OK: false, Error: err.Error()}
	}
	if required, expired, svc, msg := commandAuthGate(cmd); required {
		return CommandActionResult{OK: false, Error: msg, AuthRequired: svc, AuthExpired: expired}
	}
	actor, ok := cmd.handler.(commandActor)
	if !ok {
		return CommandActionResult{OK: false, Error: "该命令不支持列表动作"}
	}

	ctx, cancel := context.WithTimeout(context.Background(), commandActTimeout)
	defer cancel()
	out, aerr := actor.Act(ctx, query, itemID, action)
	if aerr != nil {
		return CommandActionResult{OK: false, Error: commandFailureText(aerr)}
	}
	if !out.OK {
		// 插件动作显式返回 {ok:false, error}：保留失败结果，不累加使用频率。
		if strings.TrimSpace(out.Error) == "" {
			out.Error = "操作失败"
		}
		return out
	}
	if out.Copy != "" {
		copied := out.Copy
		out.Copy = ""
		if clipboardWriteFunc != nil {
			clipboardWriteFunc(copied)
		}
		out.Copied = true
	}
	recordCommandUsage(cmd.Namespace)
	return out
}

// ---------- 内置 file / dir：文件列表与动作 ----------

func (h fileCommandHandler) List(ctx context.Context, query string) (CommandListResult, error) {
	q := strings.TrimSpace(query)
	res := CommandListResult{Items: []CommandItem{}}
	if q == "" {
		example := "简历"
		if h.kind == FileKindDir {
			example = "项目"
		}
		res.Message = fmt.Sprintf("输入关键词开始搜索%s（例如 %s）", h.label, example)
		return res, nil
	}
	results, err := searchFiles(ctx, q, h.kind, 30)
	if err != nil {
		return CommandListResult{}, err
	}
	if len(results) == 0 {
		hint := ""
		if h.kind == FileKindDir {
			hint = "（dir 只检索文件夹，查找文件请用 >file:）"
		}
		res.Message = "没有找到匹配的" + h.label + hint + "；" + fileSearchScopeHint()
		return res, nil
	}
	for _, r := range results {
		res.Items = append(res.Items, buildFileCommandItem(r))
	}
	res.Message = fmt.Sprintf("共 %d 个%s", len(results), h.label)
	return res, nil
}

// Act 执行文件 / 文件夹列表项动作：itemID 即目标路径。
// fileSearchScopeHint 在无结果时说明内置索引的覆盖范围，避免用户误以为搜索失效：
// 列出当前生效的索引位置（固定磁盘或额外目录），并提示首次全盘索引可能需要几十秒。
func fileSearchScopeHint() string {
	folders := bundledEverythingFolders()
	if len(folders) == 0 {
		return "当前没有可用的索引目录，请在「设置 → 文件搜索」添加索引目录"
	}
	shown := make([]string, 0, 5)
	for i, f := range folders {
		if i >= 4 {
			shown = append(shown, "…")
			break
		}
		shown = append(shown, f)
	}
	return "当前索引 " + strings.Join(shown, "、") + "；若内置 Everything 首次建立索引尚未完成请稍候，也可在「设置 → 文件搜索」调整索引目录"
}

func (h fileCommandHandler) Act(ctx context.Context, query, itemID, action string) (CommandActionResult, error) {
	path := strings.TrimSpace(itemID)
	if path == "" {
		return CommandActionResult{}, errors.New("缺少目标路径")
	}
	info, err := os.Stat(path)
	if err != nil {
		return CommandActionResult{}, fmt.Errorf("目标不存在或已被移动：%s", path)
	}
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "copy":
		if clipboardWriteFunc != nil {
			clipboardWriteFunc(path)
		}
		return CommandActionResult{OK: true, KeepOpen: true, Copied: true, Text: "已复制路径：" + path}, nil
	case "reveal":
		if err := systemRevealPathFunc(path); err != nil {
			return CommandActionResult{}, fmt.Errorf("无法在文件管理器中显示：%w", err)
		}
		return CommandActionResult{OK: true}, nil
	case "runas":
		if info.IsDir() || !isExecutableFile(path) {
			return CommandActionResult{}, errors.New("只有可执行文件可以以管理员身份运行")
		}
		if err := systemRunAsAdminFunc(path); err != nil {
			return CommandActionResult{}, err
		}
		return CommandActionResult{OK: true}, nil
	case "", "default", "run", "open":
		if err := systemOpenPathFunc(path, info.IsDir()); err != nil {
			return CommandActionResult{}, fmt.Errorf("无法打开：%w", err)
		}
		return CommandActionResult{OK: true}, nil
	default:
		return CommandActionResult{}, fmt.Errorf("不支持的操作：%s", action)
	}
}

func buildFileCommandItem(r FileResult) CommandItem {
	if r.IsDir {
		return CommandItem{
			ID: r.Path, Icon: "folder", Title: r.Name, Subtitle: r.Path, DefaultAction: "open",
			Buttons: []CommandItemButton{
				{ID: "open", Label: "打开", Icon: "folder", Primary: true},
				{ID: "reveal", Label: "在文件夹中打开", Icon: "external"},
				{ID: "copy", Label: "复制路径", Icon: "copy"},
			},
		}
	}
	label := "打开"
	btnIcon := "file"
	if isExecutableFile(r.Path) {
		label = "运行"
		btnIcon = "run"
	}
	subtitle := r.Path
	if r.Size > 0 {
		subtitle += " · " + formatFileSize(r.Size)
	}
	buttons := []CommandItemButton{
		{ID: "run", Label: label, Icon: btnIcon, Primary: true},
	}
	if runtime.GOOS == "windows" && isExecutableFile(r.Path) {
		buttons = append(buttons, CommandItemButton{ID: "runas", Label: "以管理员身份运行", Icon: "shield"})
	}
	buttons = append(buttons,
		CommandItemButton{ID: "reveal", Label: "在文件夹中打开", Icon: "external"},
		CommandItemButton{ID: "copy", Label: "复制路径", Icon: "copy"},
	)
	return CommandItem{
		ID: r.Path, Icon: fileCommandIcon(r.Path), Title: r.Name, Subtitle: subtitle, DefaultAction: "run",
		Buttons: buttons,
	}
}

func isExecutableFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".exe", ".msi", ".bat", ".cmd", ".com", ".ps1", ".lnk":
		return true
	}
	return false
}

func fileCommandIcon(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".exe", ".msi", ".bat", ".cmd", ".com", ".ps1", ".lnk", ".app":
		return "app"
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".svg", ".ico", ".heic":
		return "image"
	case ".pdf", ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".txt", ".md", ".rtf", ".csv", ".wps":
		return "doc"
	case ".zip", ".rar", ".7z", ".tar", ".gz", ".bz2", ".xz":
		return "archive"
	case ".go", ".js", ".mjs", ".cjs", ".ts", ".tsx", ".jsx", ".py", ".java", ".c", ".h", ".cpp", ".hpp",
		".cs", ".rs", ".rb", ".php", ".swift", ".kt", ".sh", ".sql", ".json", ".yaml", ".yml", ".toml",
		".xml", ".html", ".css", ".scss", ".vue":
		return "code"
	}
	return "file"
}

// openPathWithSystem 用系统默认方式打开文件或文件夹。
func openPathWithSystem(path string, isDir bool) error {
	switch runtime.GOOS {
	case "windows":
		if isDir {
			return exec.Command("explorer.exe", path).Start()
		}
		return exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", path).Start()
	case "darwin":
		return exec.Command("open", path).Start()
	default:
		return exec.Command("xdg-open", path).Start()
	}
}

// revealPathInFileManager 在系统文件管理器中定位并选中目标。
func revealPathInFileManager(path string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("explorer.exe", "/select,", path).Start()
	case "darwin":
		return exec.Command("open", "-R", path).Start()
	default:
		return exec.Command("xdg-open", filepath.Dir(path)).Start()
	}
}

// ---------- 插件命令：列表与动作 ----------

func (h *pluginCommandHandler) pluginReady() error {
	p := findPlugin(h.pluginID)
	if p == nil {
		return errors.New("插件不存在或已被卸载")
	}
	if pluginDisabled(h.pluginID) {
		return errors.New("插件已被禁用")
	}
	if pluginIncompatible(*p) {
		return fmt.Errorf("插件需要 Kite %s 及以上版本", p.MinAppVersion)
	}
	if pluginConsentState(*p) != "approved" {
		return errors.New("插件尚未获得权限授权")
	}
	return nil
}

// evalCommandScript 在插件活跃页 Eval；没有活跃页时拉起隐藏页执行。
func (h *pluginCommandHandler) evalCommandScript(ctx context.Context, script string) (any, error) {
	if err := h.pluginReady(); err != nil {
		return nil, err
	}
	if pg := scheduleActivePage(h.pluginID); pg != nil {
		return pg.EvalContext(ctx, script)
	}
	ready := fmt.Sprintf(`!!(window.utools && typeof window.__utools_dispatchCommand === "function" && typeof window.utools.__commandHandlerReady === "function" && window.utools.__commandHandlerReady(%q))`, h.namespace)
	return commandEvalInHidden(ctx, h.pluginID, ready, script, 3*time.Second)
}

func (h *pluginCommandHandler) List(ctx context.Context, query string) (CommandListResult, error) {
	if err := h.pluginReady(); err != nil {
		return CommandListResult{}, err
	}
	script := fmt.Sprintf("window.__utools_dispatchCommand(%q, %q)", h.namespace, query)
	v, err := h.evalCommandScript(ctx, script)
	if err != nil {
		return CommandListResult{}, err
	}
	return commandListFromEval(v)
}

func (h *pluginCommandHandler) Act(ctx context.Context, query, itemID, action string) (CommandActionResult, error) {
	if err := h.pluginReady(); err != nil {
		return CommandActionResult{}, err
	}
	script := fmt.Sprintf("window.__utools_dispatchCommandAction(%q, %q, %q, %q)", h.namespace, query, itemID, action)
	v, err := h.evalCommandScript(ctx, script)
	if err != nil {
		return CommandActionResult{}, err
	}
	return commandActionFromEval(v)
}

// commandListFromEval 归一化插件 onCommand handler 的返回值：
// 新协议 { items: [...] }；旧协议 { title, text } / 字符串 → Legacy 文本结果；
// { authRequired, authExpired, text } → 授权提示。
func commandListFromEval(v any) (CommandListResult, error) {
	res := emptyCommandListResult()
	switch x := v.(type) {
	case nil:
		res.Legacy = true
		res.Text = "（插件命令没有返回内容）"
		return res, nil
	case string:
		res.Legacy = true
		res.Text = x
		return res, nil
	case map[string]any:
		if auth, _ := x["authRequired"].(string); auth != "" {
			res.AuthRequired = auth
			res.AuthExpired, _ = x["authExpired"].(bool)
			res.Message = mapString(x, "text")
			if strings.TrimSpace(res.Message) == "" {
				res.Message = "需要重新授权"
			}
			return res, nil
		}
		if rawItems, ok := x["items"]; ok {
			items, err := parseCommandItems(rawItems)
			if err != nil {
				return CommandListResult{}, err
			}
			res.Items = items
			res.Message = mapString(x, "message")
			res.Title = mapString(x, "title")
			res.Text = mapString(x, "text")
			return res, nil
		}
		cr, err := commandResultFromEval(x, nil)
		if err != nil {
			return CommandListResult{}, err
		}
		res.Legacy = true
		res.Title, res.Text = cr.Title, cr.Text
		return res, nil
	default:
		cr, err := commandResultFromEval(v, nil)
		if err != nil {
			return CommandListResult{}, err
		}
		res.Legacy = true
		res.Title, res.Text = cr.Title, cr.Text
		return res, nil
	}
}

// commandActionFromEval 归一化插件 onCommandAction handler 的返回值。
func commandActionFromEval(v any) (CommandActionResult, error) {
	switch x := v.(type) {
	case nil:
		return CommandActionResult{OK: true}, nil
	case string:
		// 返回字符串等价于 {ok:true, text, keepOpen:true}，便于插件给出操作反馈。
		return CommandActionResult{OK: true, Text: x, KeepOpen: x != ""}, nil
	case map[string]any:
		res := CommandActionResult{OK: true}
		if okv, ok := x["ok"].(bool); ok {
			res.OK = okv
		}
		res.Error = mapString(x, "error")
		res.Title = mapString(x, "title")
		res.Text = mapString(x, "text")
		res.Copy = mapString(x, "copy")
		res.KeepOpen = mapBool(x, "keepOpen") || mapBool(x, "keep_open")
		if !res.OK {
			if strings.TrimSpace(res.Error) == "" {
				res.Error = res.Text
			}
			if strings.TrimSpace(res.Error) == "" {
				res.Error = "操作失败"
			}
			res.Title, res.Text, res.Copy, res.KeepOpen = "", "", "", false
			return res, nil
		}
		return res, nil
	default:
		return CommandActionResult{OK: true, Text: fmt.Sprint(v), KeepOpen: true}, nil
	}
}

func parseCommandItems(raw any) ([]CommandItem, error) {
	arr, ok := raw.([]any)
	if !ok {
		if raw == nil {
			return []CommandItem{}, nil
		}
		return nil, errors.New("插件命令返回的 items 不是数组")
	}
	items := make([]CommandItem, 0, len(arr))
	for i, e := range arr {
		if len(items) >= commandListMaxItems {
			break
		}
		m, ok := e.(map[string]any)
		if !ok {
			continue
		}
		it := CommandItem{
			ID:            strings.TrimSpace(mapString(m, "id")),
			Icon:          strings.TrimSpace(mapString(m, "icon")),
			Title:         mapString(m, "title"),
			Subtitle:      mapString(m, "subtitle"),
			DefaultAction: strings.TrimSpace(mapString(m, "defaultAction")),
		}
		if it.ID == "" {
			it.ID = fmt.Sprintf("item-%d", i)
		}
		if it.Title == "" {
			it.Title = it.ID
		}
		if braw, ok := m["buttons"]; ok && braw != nil {
			barr, _ := braw.([]any)
			for bi, be := range barr {
				if len(it.Buttons) >= commandListMaxBtns {
					break
				}
				bm, ok := be.(map[string]any)
				if !ok {
					continue
				}
				b := CommandItemButton{
					ID:      strings.TrimSpace(mapString(bm, "id")),
					Label:   mapString(bm, "label"),
					Icon:    strings.TrimSpace(mapString(bm, "icon")),
					Primary: mapBool(bm, "primary"),
					Danger:  mapBool(bm, "danger"),
				}
				if b.ID == "" {
					b.ID = fmt.Sprintf("btn-%d", bi)
				}
				if b.Label == "" {
					b.Label = b.ID
				}
				it.Buttons = append(it.Buttons, b)
			}
		}
		items = append(items, it)
	}
	return items, nil
}

func mapString(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return fmt.Sprint(x)
	case bool:
		return fmt.Sprint(x)
	}
	return ""
}

func mapBool(m map[string]any, key string) bool {
	v, _ := m[key].(bool)
	return v
}

// ---------- 启动器绑定与 JSON 包装 ----------

func launcherListCommandJSON(namespace, query string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			b, _ := json.Marshal(CommandListResult{OK: false, Error: fmt.Sprintf("命令列表加载失败：%v", r), Items: []CommandItem{}})
			out = string(b)
		}
	}()
	b, err := json.Marshal(commandList(namespace, query))
	if err != nil {
		return `{"ok":false,"error":"命令列表序列化失败","items":[]}`
	}
	return string(b)
}

func launcherRunCommandActionJSON(namespace, query, itemID, action string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			b, _ := json.Marshal(CommandActionResult{OK: false, Error: fmt.Sprintf("命令动作执行失败：%v", r)})
			out = string(b)
		}
	}()
	b, err := json.Marshal(commandAct(namespace, query, itemID, action))
	if err != nil {
		return `{"ok":false,"error":"命令动作序列化失败"}`
	}
	return string(b)
}

// ListCommand 加载命令在某关键词下的结果列表（JSON），供启动器下拉列表渲染。
func (Launcher) ListCommand(namespace string, query string) string {
	return launcherListCommandJSON(namespace, query)
}

// RunCommandAction 执行列表项动作（鼠标单击项目 / Enter 触发默认动作，或点击右侧按钮）。
func (Launcher) RunCommandAction(namespace string, query string, itemID string, action string) string {
	return launcherRunCommandActionJSON(namespace, query, itemID, action)
}
