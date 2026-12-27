package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// 运行时外部 HTTP/HTTPS 能力（scope: http）。
//
//	ANY  /api/http/proxy?url=...     流式代理（bridge kite.http.fetch 使用；X-Kite-Fetch 携带配置）
//	POST /api/http/request           JSON 便捷请求（非流式，受 maxBytes 限制）
//	POST /api/http/download          流式下载到插件 data/ 目录
//
// 安全约束：仅 http/https；不转发插件 token；不转发逐跳头；重定向逐跳校验 scheme 并在跨源时
// 去掉 Authorization/Cookie；响应头过滤逐跳头与 Content-Length（Go 可能已自动解压）。

const (
	defaultHTTPFetchTimeout = 120 * time.Second
	maxHTTPFetchTimeout     = 10 * time.Minute
	defaultHTTPMaxBytes     = 4 << 20
	maxHTTPMaxBytes         = 32 << 20
	defaultHTTPDownloadMax  = 512 << 20
	maxHTTPDownloadMax      = 2 << 30
	defaultHTTPMaxRedirects = 5
	maxHTTPMaxRedirects     = 20
)

type httpFetchMeta struct {
	URL                string            `json:"url"`
	Method             string            `json:"method,omitempty"`
	Headers            map[string]string `json:"headers,omitempty"`
	BodyBase64         string            `json:"bodyBase64,omitempty"`
	TimeoutMs          int               `json:"timeoutMs,omitempty"`
	MaxRedirects       int               `json:"maxRedirects,omitempty"`
	InsecureSkipVerify bool              `json:"insecureSkipVerify,omitempty"`
	// Auth 支持 "oauth:<provider>"：由 runtime 服务端解析并注入 Authorization: Bearer，
	// 原始令牌不会下发到插件页面（仅声明 oauth 权限的插件可用）。
	Auth string `json:"auth,omitempty"`
}

func registerHTTPRuntimeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/http/proxy", handleHTTPProxy)
	mux.HandleFunc("/api/http/request", handleHTTPRequest)
	mux.HandleFunc("/api/http/download", handleHTTPDownload)
}

func pluginRuntimeAllows(pluginID, scope string) bool {
	if pluginID == "" {
		return true
	}
	p := findPlugin(pluginID)
	if p == nil {
		return false
	}
	if pluginConsentState(*p) != "approved" {
		return false
	}
	for _, perm := range p.Permissions {
		if perm == scope || perm == "*" {
			return true
		}
	}
	return false
}

func validateHTTPURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("缺少 url")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("URL 不合法：%w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("仅支持 http / https 协议（当前 %q）", u.Scheme)
	}
	if u.Host == "" {
		return nil, errors.New("URL 缺少主机名")
	}
	return u, nil
}

var forbiddenUpstreamHeaders = map[string]bool{
	"host": true, "connection": true, "keep-alive": true, "proxy-authenticate": true,
	"proxy-authorization": true, "te": true, "trailer": true, "transfer-encoding": true,
	"upgrade": true, "content-length": true, "x-kite-token": true, "x-kite-site": true,
	"x-kite-fetch": true,
}

func applyUpstreamHeaders(req *http.Request, headers map[string]string) {
	req.Header.Set("User-Agent", "Kite-Plugin/1.0")
	for k, v := range headers {
		k = strings.TrimSpace(k)
		if k == "" || strings.ContainsAny(k, "\r\n:") || forbiddenUpstreamHeaders[strings.ToLower(k)] {
			continue
		}
		if strings.ContainsAny(v, "\r\n") {
			continue
		}
		if strings.EqualFold(k, "user-agent") {
			req.Header.Set("User-Agent", v)
			continue
		}
		req.Header.Set(k, v)
	}
}

func runtimeHTTPClient(timeout time.Duration, insecure bool, maxRedirects int, initial *url.URL) *http.Client {
	if timeout <= 0 {
		timeout = defaultHTTPFetchTimeout
	}
	if timeout > maxHTTPFetchTimeout {
		timeout = maxHTTPFetchTimeout
	}
	if maxRedirects <= 0 {
		maxRedirects = defaultHTTPMaxRedirects
	}
	if maxRedirects > maxHTTPMaxRedirects {
		maxRedirects = maxHTTPMaxRedirects
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if insecure {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // 插件显式选择
	}
	tr.ResponseHeaderTimeout = 60 * time.Second
	client := &http.Client{Transport: tr, Timeout: timeout}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return fmt.Errorf("重定向次数超过上限（%d）", maxRedirects)
		}
		if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return fmt.Errorf("重定向到不支持的协议：%s", req.URL.Scheme)
		}
		if initial != nil && !sameOrigin(initial, req.URL) {
			req.Header.Del("Authorization")
			req.Header.Del("Cookie")
		}
		// 每次跳转都重新过滤内部头。
		for k := range req.Header {
			if forbiddenUpstreamHeaders[strings.ToLower(k)] {
				req.Header.Del(k)
			}
		}
		return nil
	}
	return client
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

func isHopByHopHeader(k string) bool {
	switch strings.ToLower(strings.TrimSpace(k)) {
	case "connection", "keep-alive", "proxy-authenticate", "proxy-authorization", "te", "trailer", "transfer-encoding", "upgrade":
		return true
	}
	return false
}

func copyUpstreamResponseHeaders(w http.ResponseWriter, resp *http.Response) {
	for k, vals := range resp.Header {
		if isHopByHopHeader(k) {
			continue
		}
		if strings.EqualFold(k, "Content-Length") {
			continue
		}
		if resp.Uncompressed && strings.EqualFold(k, "Content-Encoding") {
			continue
		}
		if strings.EqualFold(k, "Set-Cookie") {
			continue // 不把上游 Cookie 暴露给个人设置
		}
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.Header().Set("X-Kite-Final-URL", resp.Request.URL.String())
}

func handleHTTPProxy(w http.ResponseWriter, r *http.Request) {
	meta := httpFetchMeta{}
	if raw := strings.TrimSpace(r.Header.Get("X-Kite-Fetch")); raw != "" {
		b, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			writeErr(w, http.StatusBadRequest, errors.New("X-Kite-Fetch 编码无效"))
			return
		}
		if err := json.Unmarshal(b, &meta); err != nil {
			writeErr(w, http.StatusBadRequest, errors.New("X-Kite-Fetch 配置无效"))
			return
		}
	}
	if meta.URL == "" {
		meta.URL = r.URL.Query().Get("url")
	}
	if meta.URL == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少 url"))
		return
	}
	u, err := validateHTTPURL(meta.URL)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	method := strings.ToUpper(strings.TrimSpace(meta.Method))
	if method == "" {
		method = r.Method
	}
	timeout := time.Duration(meta.TimeoutMs) * time.Millisecond
	if meta.TimeoutMs <= 0 {
		timeout = defaultHTTPFetchTimeout
	}
	client := runtimeHTTPClient(timeout, meta.InsecureSkipVerify, meta.MaxRedirects, u)

	var body io.Reader
	if meta.BodyBase64 != "" {
		raw, err := base64.StdEncoding.DecodeString(meta.BodyBase64)
		if err != nil {
			writeErr(w, http.StatusBadRequest, errors.New("bodyBase64 无效"))
			return
		}
		body = bytes.NewReader(raw)
	} else if method != http.MethodGet && method != http.MethodHead {
		body = r.Body
	}
	req, err := http.NewRequestWithContext(r.Context(), method, u.String(), body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	applyUpstreamHeaders(req, meta.Headers)
	owner, _ := pluginOwner(r)
	if _, err := pluginHTTPApplyOAuth(owner, &meta, u, req); err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	resp, err := client.Do(req)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		writeErr(w, http.StatusBadGateway, fmt.Errorf("请求失败：%w", err))
		return
	}
	defer resp.Body.Close()
	copyUpstreamResponseHeaders(w, resp)
	w.WriteHeader(resp.StatusCode)
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 32*1024)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr != nil {
			return
		}
	}
}

type httpRequestInput struct {
	httpFetchMeta
	BodyText   string `json:"bodyText,omitempty"`
	MaxBytes   int64  `json:"maxBytes,omitempty"`
	Body       string `json:"body,omitempty"`
	NoRedirect bool   `json:"noRedirect,omitempty"`
}

func handleHTTPRequest(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var in httpRequestInput
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	u, err := validateHTTPURL(in.URL)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	timeout := time.Duration(in.TimeoutMs) * time.Millisecond
	if in.TimeoutMs <= 0 {
		timeout = defaultHTTPFetchTimeout
	}
	redirects := in.MaxRedirects
	if in.NoRedirect || redirects < 0 {
		redirects = 1
	}
	client := runtimeHTTPClient(timeout, in.InsecureSkipVerify, redirects, u)
	if in.NoRedirect || in.MaxRedirects < 0 {
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }
	}
	method := strings.ToUpper(strings.TrimSpace(in.Method))
	if method == "" {
		method = http.MethodGet
	}
	var bodyBytes []byte
	if in.BodyBase64 != "" {
		raw, err := base64.StdEncoding.DecodeString(in.BodyBase64)
		if err != nil {
			writeErr(w, http.StatusBadRequest, errors.New("bodyBase64 无效"))
			return
		}
		bodyBytes = raw
	} else if in.BodyText != "" {
		bodyBytes = []byte(in.BodyText)
	} else if in.Body != "" {
		bodyBytes = []byte(in.Body)
	}
	buildReq := func() (*http.Request, error) {
		var body io.Reader
		if bodyBytes != nil {
			body = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequestWithContext(r.Context(), method, u.String(), body)
		if err != nil {
			return nil, err
		}
		applyUpstreamHeaders(req, in.Headers)
		return req, nil
	}
	req, err := buildReq()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	owner, _ := pluginOwner(r)
	refresh, err := pluginHTTPApplyOAuth(owner, &in.httpFetchMeta, u, req)
	if err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	resp, err := client.Do(req)
	if err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("请求失败：%w", err))
		return
	}
	// 401 时用刷新后的令牌重试一次（仅 oauth 注入场景）。
	if resp.StatusCode == http.StatusUnauthorized && refresh != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		if newTok, rerr := refresh(); rerr == nil {
			if req2, berr := buildReq(); berr == nil {
				req2.Header.Set("Authorization", "Bearer "+newTok)
				if resp2, derr := client.Do(req2); derr == nil {
					resp = resp2
				}
			}
		} else {
			writeErr(w, http.StatusBadGateway, rerr)
			return
		}
	}
	defer resp.Body.Close()
	maxBytes := in.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultHTTPMaxBytes
	}
	if maxBytes > maxHTTPMaxBytes {
		maxBytes = maxHTTPMaxBytes
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("读取响应失败：%w", err))
		return
	}
	truncated := int64(len(raw)) > maxBytes
	if truncated {
		raw = raw[:maxBytes]
	}
	headers := map[string]string{}
	for k, vals := range resp.Header {
		if isHopByHopHeader(k) || strings.EqualFold(k, "Set-Cookie") {
			continue
		}
		headers[k] = strings.Join(vals, ", ")
	}
	out := map[string]any{
		"status":    resp.StatusCode,
		"headers":   headers,
		"finalUrl":  resp.Request.URL.String(),
		"truncated": truncated,
		"size":      len(raw),
	}
	if utf8.Valid(raw) {
		out["bodyText"] = string(raw)
	} else {
		out["bodyBase64"] = base64.StdEncoding.EncodeToString(raw)
	}
	writeJSON(w, http.StatusOK, out)
}

type httpDownloadInput struct {
	URL                string            `json:"url"`
	Dest               string            `json:"dest"`
	Method             string            `json:"method,omitempty"`
	Headers            map[string]string `json:"headers,omitempty"`
	TimeoutMs          int               `json:"timeoutMs,omitempty"`
	MaxBytes           int64             `json:"maxBytes,omitempty"`
	MaxRedirects       int               `json:"maxRedirects,omitempty"`
	InsecureSkipVerify bool              `json:"insecureSkipVerify,omitempty"`
	Auth               string            `json:"auth,omitempty"`
}

func handleHTTPDownload(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	owner, err := pluginOwner(r)
	if err != nil || owner == "" {
		writeErr(w, http.StatusForbidden, errors.New("仅插件可调用"))
		return
	}
	var in httpDownloadInput
	if err := decodeBody(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	u, err := validateHTTPURL(in.URL)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	dataDir, _, _ := pluginStorageDirs(owner)
	destPath, err := safeJoin(dataDir, in.Dest)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(destPath), 0o700); err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Errorf("创建目录失败：%w", err))
		return
	}
	timeout := time.Duration(in.TimeoutMs) * time.Millisecond
	if in.TimeoutMs <= 0 {
		timeout = 5 * time.Minute
	}
	client := runtimeHTTPClient(timeout, in.InsecureSkipVerify, in.MaxRedirects, u)
	method := strings.ToUpper(strings.TrimSpace(in.Method))
	if method == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(r.Context(), method, u.String(), nil)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	applyUpstreamHeaders(req, in.Headers)
	if _, err := pluginHTTPApplyOAuth(owner, &httpFetchMeta{Auth: in.Auth}, u, req); err != nil {
		writeErr(w, http.StatusForbidden, err)
		return
	}
	resp, err := client.Do(req)
	if err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("请求失败：%w", err))
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("下载失败：HTTP %d", resp.StatusCode))
		return
	}
	maxBytes := in.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultHTTPDownloadMax
	}
	if maxBytes > maxHTTPDownloadMax {
		maxBytes = maxHTTPDownloadMax
	}
	tmp, err := os.CreateTemp(filepath.Dir(destPath), ".kite-dl-*")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, fmt.Errorf("创建临时文件失败：%w", err))
		return
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		writeErr(w, http.StatusBadGateway, fmt.Errorf("下载中断：%w", err))
		return
	}
	if n > maxBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, fmt.Errorf("下载超过大小上限（%d 字节）", maxBytes))
		return
	}
	if err := tmp.Sync(); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := tmp.Close(); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if err := os.Rename(tmpName, destPath); err != nil {
		// Windows 上目标存在时 Rename 可能失败，先删除再重试。
		_ = os.Remove(destPath)
		if err2 := os.Rename(tmpName, destPath); err2 != nil {
			writeErr(w, http.StatusInternalServerError, fmt.Errorf("保存文件失败：%w", err))
			return
		}
	}
	cleanup = false
	writeJSON(w, http.StatusOK, map[string]any{
		"path":        strings.ReplaceAll(filepath.ToSlash(in.Dest), "\\", "/"),
		"size":        n,
		"sha256":      hex.EncodeToString(h.Sum(nil)),
		"status":      resp.StatusCode,
		"contentType": resp.Header.Get("Content-Type"),
		"finalUrl":    resp.Request.URL.String(),
	})
}

// pluginRuntimePermission 用于内部判断（如 stream 通道 open 时按具体 scope 二次鉴权）。
func pluginRuntimePermission(owner string, scopes ...string) bool {
	for _, s := range scopes {
		if pluginRuntimeAllows(owner, s) {
			return true
		}
	}
	return false
}

func runtimeCtxWithCancel(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithCancel(parent)
}
