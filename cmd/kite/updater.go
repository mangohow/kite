package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"path"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

// ---------- 自动更新（mygo.Updater） ----------
//
// 发布构建会内置更新公钥与更新源（mygo.config.ts 的 updates）；开发构建 / 普通本地构建未启用时
// Check 返回 enabled=false。可选配置 updateFeed（如 http://192.0.2.10:8090/api/updates）作为
// 自定义 UpdateSource，以从 Kite 官网后端读取签名更新清单：
//
//	GET <feed>/update-<GOOS>-<GOARCH>.json
//	GET <feed>/<更新包 / delta 文件名>
//
// 更新包仍由 MyGo 按内置公钥做 Ed25519 验签后才安装；官网只负责托管 signed 文件。

type updateFeedSource struct {
	base   string
	client *http.Client
}

func (f *updateFeedSource) get(ctx context.Context, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("更新源返回 HTTP %d", resp.StatusCode)
	}
	return resp.Body, nil
}

func (f *updateFeedSource) Manifest(ctx context.Context, prereleases bool) (io.ReadCloser, error) {
	name := fmt.Sprintf("update-%s-%s.json", runtime.GOOS, runtime.GOARCH)
	return f.get(ctx, strings.TrimRight(f.base, "/")+"/"+name)
}

func (f *updateFeedSource) Open(ctx context.Context, rawurl string) (io.ReadCloser, error) {
	// 清单里的下载地址可能是发布时配置的占位域名（https://kite.example.com/updates/xxx）；
	// 统一按文件名从当前配置的更新源读取，避免改源后仍去访问旧地址。
	clean := strings.SplitN(rawurl, "?", 2)[0]
	base := path.Base(strings.TrimRight(clean, "/"))
	if base == "" || base == "." || base == "/" || strings.ContainsAny(base, `/\`) {
		return nil, errors.New("无效的更新包文件名")
	}
	return f.get(ctx, strings.TrimRight(f.base, "/")+"/"+base)
}

func syncUpdateSource() {
	feed := strings.TrimSpace(loadConfig().UpdateFeed)
	if feed != "" {
		mygo.Updater.SetSource(&updateFeedSource{
			base:   feed,
			client: &http.Client{Timeout: 15 * time.Minute},
		})
	} else {
		mygo.Updater.SetSource(nil)
	}
}

var (
	pendingUpdateMu sync.Mutex
	pendingUpdate   *mygo.Update
)

type updateCheckResult struct {
	OK        bool   `json:"ok"`
	Enabled   bool   `json:"enabled"`
	Current   string `json:"current"`
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
	Notes     string `json:"notes,omitempty"`
	Date      string `json:"date,omitempty"`
	Error     string `json:"error,omitempty"`
}

func checkForUpdate() updateCheckResult {
	res := updateCheckResult{Current: appVersion, Enabled: mygo.Updater.Enabled()}
	if !res.Enabled {
		res.OK = true
		res.Error = "当前构建未启用自动更新（需使用包含更新公钥的发布安装包 / 可执行文件）"
		return res
	}
	syncUpdateSource()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	up, err := mygo.Updater.Check(ctx)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	res.OK = true
	if up == nil {
		return res
	}
	pendingUpdateMu.Lock()
	pendingUpdate = up
	pendingUpdateMu.Unlock()
	res.Available = true
	res.Version = up.Version
	res.Notes = up.Notes
	if !up.Date.IsZero() {
		res.Date = up.Date.Format("2006-01-02 15:04:05")
	}
	return res
}

type updateInstallResult struct {
	OK          bool   `json:"ok"`
	Version     string `json:"version,omitempty"`
	Relaunching bool   `json:"relaunching,omitempty"`
	Error       string `json:"error,omitempty"`
}

func installPendingUpdate() updateInstallResult {
	pendingUpdateMu.Lock()
	up := pendingUpdate
	pendingUpdate = nil
	pendingUpdateMu.Unlock()
	if up == nil {
		return updateInstallResult{Error: "没有待安装的更新，请先检查更新"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	if err := up.Install(ctx, nil); err != nil {
		log.Printf("kite: install update %s failed: %v", up.Version, err)
		return updateInstallResult{Error: err.Error()}
	}
	log.Printf("kite: update %s installed, relaunching", up.Version)
	// 延迟重启，让 HTTP / 前端先收到成功响应。
	time.AfterFunc(700*time.Millisecond, func() {
		mygo.App.Relaunch()
	})
	return updateInstallResult{OK: true, Version: up.Version, Relaunching: true}
}

func registerUpdaterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/update/check", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, errors.New("不支持的请求方法"))
			return
		}
		writeJSON(w, http.StatusOK, checkForUpdate())
	})
	mux.HandleFunc("/api/update/install", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, errors.New("不支持的请求方法"))
			return
		}
		writeJSON(w, http.StatusOK, installPendingUpdate())
	})
}

// CheckUpdate 供启动器前端（可选）直接检查更新。
func (Launcher) CheckUpdate() string {
	b, _ := json.Marshal(checkForUpdate())
	return string(b)
}

// UpdateFeed 返回当前配置的自定义更新源（设置页展示用）。
func (Launcher) UpdateFeed() string { return strings.TrimSpace(loadConfig().UpdateFeed) }
