package main

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sort"
	"strings"
)

// ---------- 窗口切换（内置命令 >win:） ----------
//
// Windows 通过 EnumWindows 列出可见、有标题、非工具窗口的顶层窗口（按 Z 序，排除自身进程），
// 回车切换（还原最小化并置前）、按钮最小化。其它平台没有实现，返回明确提示。

type switchWindow struct {
	ID        string
	Title     string
	Process   string
	Minimized bool
}

var (
	windowListFunc     = listWindowsNative
	windowFocusFunc    = focusWindowNative
	windowMinimizeFunc = minimizeWindowNative
)

type windowCommandHandler struct{}

func windowListMatches(wins []switchWindow, query string) []switchWindow {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]switchWindow, 0, len(wins))
	for _, w := range wins {
		if q != "" && !strings.Contains(strings.ToLower(w.Title), q) && !strings.Contains(strings.ToLower(w.Process), q) {
			continue
		}
		out = append(out, w)
		if len(out) >= 60 {
			break
		}
	}
	return out
}

func buildWindowCommandItem(w switchWindow) CommandItem {
	sub := strings.TrimSpace(w.Process)
	if sub == "" {
		sub = "窗口"
	}
	if w.Minimized {
		sub += " · 已最小化"
	}
	return CommandItem{
		ID: w.ID, Icon: "window", Title: w.Title, Subtitle: sub, DefaultAction: "focus",
		Buttons: []CommandItemButton{
			{ID: "focus", Label: "切换", Icon: "window", Primary: true},
			{ID: "minimize", Label: "最小化", Icon: "minimize"},
		},
	}
}

func (windowCommandHandler) Execute(ctx context.Context, query string) (CommandResult, error) {
	wins := windowListMatches(windowListFunc(), query)
	if len(wins) == 0 {
		if runtime.GOOS != "windows" {
			return CommandResult{Title: "窗口切换", Text: "窗口切换目前仅支持 Windows"}, nil
		}
		return CommandResult{Title: "窗口切换", Text: "没有找到匹配的窗口"}, nil
	}
	lines := make([]string, 0, len(wins))
	for _, w := range wins {
		line := w.Title
		if w.Process != "" {
			line += " — " + w.Process
		}
		if w.Minimized {
			line += "（已最小化）"
		}
		lines = append(lines, line)
	}
	return CommandResult{Title: fmt.Sprintf("打开的窗口（%d 个）", len(wins)), Text: strings.Join(lines, "\n")}, nil
}

func (windowCommandHandler) List(ctx context.Context, query string) (CommandListResult, error) {
	res := CommandListResult{Items: []CommandItem{}}
	if runtime.GOOS != "windows" {
		res.Message = "窗口切换目前仅支持 Windows"
		return res, nil
	}
	wins := windowListMatches(windowListFunc(), query)
	if len(wins) == 0 {
		if strings.TrimSpace(query) != "" {
			res.Message = "没有找到标题或进程包含「" + strings.TrimSpace(query) + "」的窗口"
		} else {
			res.Message = "当前没有可切换的窗口"
		}
		return res, nil
	}
	for _, w := range wins {
		res.Items = append(res.Items, buildWindowCommandItem(w))
	}
	res.Message = fmt.Sprintf("共 %d 个窗口 · 回车切换，Tab 可选最小化", len(wins))
	return res, nil
}

func (windowCommandHandler) Act(ctx context.Context, query, itemID, action string) (CommandActionResult, error) {
	id := strings.TrimSpace(itemID)
	if id == "" {
		return CommandActionResult{}, errors.New("缺少目标窗口")
	}
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "", "default", "focus", "switch":
		if err := windowFocusFunc(id); err != nil {
			return CommandActionResult{}, fmt.Errorf("切换窗口失败：%w", err)
		}
		return CommandActionResult{OK: true}, nil
	case "minimize", "min":
		if err := windowMinimizeFunc(id); err != nil {
			return CommandActionResult{}, fmt.Errorf("最小化窗口失败：%w", err)
		}
		return CommandActionResult{OK: true}, nil
	default:
		return CommandActionResult{}, fmt.Errorf("不支持的操作：%s", action)
	}
}

// sortWindowsStable 是给测试与其它平台的稳定排序辅助（保持输入顺序）。
func sortWindowsStable(wins []switchWindow) []switchWindow {
	sort.SliceStable(wins, func(i, j int) bool { return false })
	return wins
}
