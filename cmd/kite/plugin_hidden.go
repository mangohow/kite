package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

// 隐藏插件页面：供「后台任务 launch / both 模式」与「插件命令路由」在插件没有
// 活跃窗口时按需拉起一个隐藏 WebView 执行 Eval，执行完立即销毁。
//
// 关键配置（design.md §1.4）：
//   - Untrusted: true               插件不能调用 mygo.Bind 绑定的 Go 方法；
//   - BackgroundThrottling: ThrottlingOff  关闭后台节流，隐藏页定时器 / Promise 照常推进；
//   - PreloadScript: hostBridgeScript(id)  注入 window.utools 桥接层。

var (
	hiddenPluginWinsMu sync.Mutex
	hiddenPluginWins   = map[string]*mygo.Window{}
)

// destroyHiddenPluginWindows 在插件被禁用 / 卸载时销毁该插件所有隐藏执行窗口。
func destroyHiddenPluginWindows(pluginID string) {
	hiddenPluginWinsMu.Lock()
	var wins []*mygo.Window
	for k, w := range hiddenPluginWins {
		if strings.HasPrefix(k, pluginID+"\x00") {
			wins = append(wins, w)
			delete(hiddenPluginWins, k)
		}
	}
	hiddenPluginWinsMu.Unlock()
	for _, w := range wins {
		if w != nil && !w.IsDestroyed() {
			w.Destroy()
		}
	}
}

var (
	hiddenScheduleWinsMu sync.Mutex
	hiddenScheduleWins   = map[string]*mygo.Window{}
)

var errNoHeadlessWindow = errors.New("无界面模式（--serve）下无法拉起隐藏插件页面")

func createHiddenPluginWindow(pluginID string) (*mygo.Window, *mygo.Page, string, error) {
	p := findPlugin(pluginID)
	if p == nil {
		return nil, nil, "", errors.New("插件不存在或已被卸载")
	}
	origin := pluginOriginBase(pluginID)
	if origin == "" {
		origin = apiBase
	}
	if origin == "" {
		return nil, nil, "", errors.New("插件服务未启动")
	}
	target := fmt.Sprintf("%s/plugins/%s/index.html#token=%s&hidden=1&v=%d", origin, pluginID, pluginToken(pluginID), time.Now().UnixMilli())
	w := mygo.NewWindow(mygo.WindowOptions{
		Title:       p.Name,
		Width:       960,
		Height:      640,
		Hidden:      true,
		SkipTaskbar: true,
		URL:         target,
		Page: mygo.PageOptions{
			Untrusted:            true,
			BackgroundThrottling: mygo.ThrottlingOff,
			PreloadScript:        hostBridgeScript(pluginID),
		},
	})
	if w == nil {
		return nil, nil, "", errors.New("创建隐藏插件窗口失败")
	}
	pg := w.Page()
	if pg == nil {
		if !w.IsDestroyed() {
			w.Destroy()
		}
		return nil, nil, "", errors.New("隐藏插件窗口没有页面")
	}
	return w, pg, target, nil
}

// evalInHiddenPluginPage 创建隐藏插件窗口 → 等待页面加载与 readyExpr 为真 → 执行 script。
// 调用方传入 ctx 控制 Eval 超时；返回 Eval 值或错误。
func evalInHiddenPluginPage(ctx context.Context, pluginID, readyExpr, script string, readyTimeout time.Duration) (any, error) {
	if headlessMode {
		return nil, errNoHeadlessWindow
	}
	w, pg, _, err := createHiddenPluginWindow(pluginID)
	if err != nil {
		return nil, err
	}
	winKey := pluginID + "\x00" + randomHex(6)
	hiddenPluginWinsMu.Lock()
	hiddenPluginWins[winKey] = w
	hiddenPluginWinsMu.Unlock()
	defer func() {
		hiddenPluginWinsMu.Lock()
		delete(hiddenPluginWins, winKey)
		hiddenPluginWinsMu.Unlock()
		if w != nil && !w.IsDestroyed() {
			w.Destroy()
		}
	}()

	// 等待目标页面就绪：URL 已切到插件页、document 完成加载且 PreloadScript 注入的
	// window.utools 已存在。用轮询 Eval 而不是依赖 OnDidFinishLoad，避免窗口创建与
	// 加载完成事件竞争（本地页面可能很快加载完成）。
	loadDeadline := time.Now().Add(15 * time.Second)
	readyJS := fmt.Sprintf(`document.readyState === "complete" && location.href.indexOf("/plugins/%s/") >= 0 && !!window.utools`, pluginID)
	for {
		if ctx.Err() != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, context.DeadlineExceeded
			}
			return nil, ctx.Err()
		}
		if v, evErr := pg.Eval(readyJS); evErr == nil && v == true {
			break
		}
		if time.Now().After(loadDeadline) {
			return nil, errors.New("加载隐藏插件页面超时")
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, context.DeadlineExceeded
			}
			return nil, ctx.Err()
		case <-time.After(80 * time.Millisecond):
		}
	}

	// 等待桥接层与插件已注册对应回调（onScheduleTrigger / onCommand）
	if readyTimeout <= 0 {
		readyTimeout = 3 * time.Second
	}
	deadline := time.Now().Add(readyTimeout)
	for {
		v, evErr := pg.Eval(readyExpr)
		if evErr == nil && v == true {
			break
		}
		if time.Now().After(deadline) {
			return nil, errors.New("插件未注册对应回调（等待超时）")
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(80 * time.Millisecond):
		}
	}
	return pg.EvalContext(ctx, script)
}
