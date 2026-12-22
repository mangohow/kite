package main

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------- Docker 流式请求基础设施 ----------
//
// 日志跟随、events、镜像 pull/push/build 进度都通过「HTTP 流式代理」实现：
// 后端用原始 HTTP 客户端直接读 Docker Engine 的 chunked 流，再以 NDJSON
// （每行一个 JSON 对象）逐条写回浏览器；浏览器用 fetch + ReadableStream 解析。
// 这样既有实时性，又不需要额外 WebSocket 路由（鉴权沿用 X-Kite-Token 请求头）。

type dockerStreamBody struct {
	io.ReadCloser
	dc   *dockerClient
	once sync.Once
}

func (b *dockerStreamBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(func() {
		if b.dc != nil && b.dc.close != nil {
			b.dc.close()
		}
	})
	return err
}

type dockerHTTPStatusError struct {
	Status int
	Msg    string
}

func (e *dockerHTTPStatusError) Error() string {
	return fmt.Sprintf("Docker 返回错误（%d）：%s", e.Status, e.Msg)
}

// dockerOpenStream 发起一次 Docker API 请求并返回流式响应体（调用方负责 Close）。
// body 会整体缓存在内存里以支持连接失效时重试一次；日志 / events 等 GET 传 nil。
func dockerOpenStream(ctx context.Context, conn DockerConn, method, path string, query url.Values, body []byte, contentType string, headers map[string]string) (*http.Response, error) {
	target := path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		dc, cached, err := getDockerClient(conn)
		if err != nil {
			return nil, err
		}
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, dc.base+target, rd)
		if err != nil {
			if !cached {
				dc.close()
			}
			return nil, err
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		} else {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Accept", "*/*")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := dc.httpc.Do(req)
		if err != nil {
			if cached {
				dropDockerClient(conn, dc)
			} else if dc != nil && dc.close != nil {
				dc.close()
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			lastErr = fmt.Errorf("无法连接 Docker：%w", err)
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
			if !cached && dc.close != nil {
				dc.close()
			}
			if resp.StatusCode == http.StatusNotModified {
				return resp, nil
			}
			return nil, &dockerHTTPStatusError{Status: resp.StatusCode, Msg: dockerErrMessage(data, resp.StatusCode)}
		}
		if !cached {
			resp.Body = &dockerStreamBody{ReadCloser: resp.Body, dc: dc}
		}
		return resp, nil
	}
	if lastErr == nil {
		lastErr = errors.New("请求 Docker 失败")
	}
	return nil, lastErr
}

// dockerOpenStreamReader 与 dockerOpenStream 类似，但请求体直接从 reader 流式发送
// （用于镜像导入这类大文件，不能整体读入内存）。
func dockerOpenStreamReader(ctx context.Context, conn DockerConn, method, path string, query url.Values, body io.Reader, contentLength int64, contentType string, headers map[string]string) (*http.Response, error) {
	target := path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	dc, cached, err := getDockerClient(conn)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, dc.base+target, body)
	if err != nil {
		if !cached && dc.close != nil {
			dc.close()
		}
		return nil, err
	}
	if contentLength >= 0 {
		req.ContentLength = contentLength
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", "*/*")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := dc.httpc.Do(req)
	if err != nil {
		if cached {
			dropDockerClient(conn, dc)
		} else if dc != nil && dc.close != nil {
			dc.close()
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("无法连接 Docker：%w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		if !cached && dc.close != nil {
			dc.close()
		}
		return nil, &dockerHTTPStatusError{Status: resp.StatusCode, Msg: dockerErrMessage(data, resp.StatusCode)}
	}
	if !cached {
		resp.Body = &dockerStreamBody{ReadCloser: resp.Body, dc: dc}
	}
	return resp, nil
}

// dockerNDJSON 逐条向浏览器写 NDJSON 事件并立即 Flush。
type dockerNDJSON struct {
	w   http.ResponseWriter
	fl  http.Flusher
	enc *json.Encoder
}

func newDockerNDJSON(w http.ResponseWriter) *dockerNDJSON {
	h := w.Header()
	h.Set("Content-Type", "application/x-ndjson; charset=utf-8")
	h.Set("Cache-Control", "no-cache, no-transform")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fl, _ := w.(http.Flusher)
	n := &dockerNDJSON{w: w, fl: fl, enc: json.NewEncoder(w)}
	if fl != nil {
		fl.Flush()
	}
	return n
}

func (n *dockerNDJSON) send(v any) error {
	if err := n.enc.Encode(v); err != nil {
		return err
	}
	if n.fl != nil {
		n.fl.Flush()
	}
	return nil
}

func dockerStreamHTTPError(w http.ResponseWriter, r *http.Request, err error) bool {
	if err == nil {
		return false
	}
	if r.Context().Err() != nil {
		return true
	}
	writeErr(w, http.StatusBadRequest, err)
	return true
}

// ---------- 容器日志：跟随流 + 下载 ----------

// atoiClamp 解析整数字符串并夹在 [min, max] 内，空/非法时返回 def。
func atoiClamp(s string, def, min, max int) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		n = def
	}
	if n < min {
		n = min
	}
	if n > max {
		n = max
	}
	return n
}

// dockerLogQuery 根据请求构造 Docker /logs 的查询参数（含 since / until / timestamps）。
func dockerLogQuery(q url.Values, tail int) url.Values {
	out := url.Values{
		"stdout": {"1"}, "stderr": {"1"}, "timestamps": {"0"},
		"tail": {strconv.Itoa(tail)},
	}
	if v := strings.TrimSpace(q.Get("since")); v != "" && len(v) <= 64 && !strings.ContainsAny(v, "\r\n\x00") {
		out.Set("since", v)
	}
	if v := strings.TrimSpace(q.Get("until")); v != "" && len(v) <= 64 && !strings.ContainsAny(v, "\r\n\x00") {
		out.Set("until", v)
	}
	if q.Get("timestamps") == "1" || q.Get("timestamps") == "true" {
		out.Set("timestamps", "1")
	}
	return out
}

// streamDockerLogLines 读取 Docker /logs 的流式响应并逐行回调。
// 非 TTY 容器的日志是 8 字节头（streamType + 3 字节 0 + 4 字节大端长度）的多路复用帧，
// 需要跨 Read 拼接帧并再按行切分；TTY 容器则直接是原始文本。
func streamDockerLogLines(body io.Reader, tty bool, onLine func(string) bool) {
	buf := make([]byte, 32*1024)
	var line []byte
	var frameBuf []byte

	emitChunk := func(chunk []byte) bool {
		line = append(line, chunk...)
		for {
			i := bytes.IndexByte(line, '\n')
			if i < 0 {
				break
			}
			text := strings.TrimRight(string(line[:i]), "\r")
			rest := append([]byte(nil), line[i+1:]...)
			line = rest
			if !onLine(text) {
				return false
			}
		}
		if len(line) > 64*1024 {
			text := string(line)
			line = line[:0]
			if !onLine(text) {
				return false
			}
		}
		return true
	}

	for {
		n, err := body.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if tty {
				if !emitChunk(chunk) {
					return
				}
			} else {
				frameBuf = append(frameBuf, chunk...)
				for len(frameBuf) >= 8 {
					if frameBuf[0] > 2 || frameBuf[1] != 0 || frameBuf[2] != 0 || frameBuf[3] != 0 {
						// 不符合多路复用格式：当作原始文本输出
						raw := frameBuf
						frameBuf = nil
						if !emitChunk(raw) {
							return
						}
						break
					}
					size := int(binary.BigEndian.Uint32(frameBuf[4:8]))
					if size < 0 || size > 32<<20 {
						frameBuf = nil
						break
					}
					if len(frameBuf) < 8+size {
						break
					}
					payload := frameBuf[8 : 8+size]
					rest := append([]byte(nil), frameBuf[8+size:]...)
					frameBuf = rest
					if !emitChunk(payload) {
						return
					}
				}
			}
		}
		if err != nil {
			break
		}
	}
	if len(line) > 0 {
		onLine(strings.TrimRight(string(line), "\r"))
	}
}

func dockerContainerTTY(conn DockerConn, id string) (bool, error) {
	var meta struct {
		Config struct {
			Tty bool `json:"Tty"`
		} `json:"Config"`
	}
	if err := dockerAPICall(conn, 12*time.Second, http.MethodGet, "/containers/"+dockerPathID(id)+"/json", nil, nil, &meta); err != nil {
		return false, err
	}
	return meta.Config.Tty, nil
}

// handleDockerLogsStream GET /api/docker/container/logs/stream?connId=&id=&tail=&since=&until=&timestamps=
// 输出 NDJSON：{"t":"start"} → {"t":"line","text":"…"} × N → {"t":"end"}（或 {"t":"error","message":"…"}）。
func handleDockerLogsStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, errors.New("日志流仅支持 GET"))
		return
	}
	q := r.URL.Query()
	conn, err := (dockerReq{ConnID: strings.TrimSpace(q.Get("connId"))}).resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	id := strings.TrimSpace(q.Get("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少容器 ID"))
		return
	}
	tty, err := dockerContainerTTY(conn, id)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	query := dockerLogQuery(q, atoiClamp(q.Get("tail"), 300, 1, 5000))
	if q.Get("follow") != "0" {
		query.Set("follow", "1")
	}
	resp, err := dockerOpenStream(r.Context(), conn, http.MethodGet, "/containers/"+dockerPathID(id)+"/logs", query, nil, "", nil)
	if dockerStreamHTTPError(w, r, err) {
		return
	}
	defer resp.Body.Close()
	nd := newDockerNDJSON(w)
	_ = nd.send(map[string]any{"t": "start", "tty": tty})
	streamDockerLogLines(resp.Body, tty, func(line string) bool {
		return nd.send(map[string]any{"t": "line", "text": line}) == nil
	})
	if r.Context().Err() == nil {
		_ = nd.send(map[string]any{"t": "end"})
	}
}

// handleDockerLogsDownload GET /api/docker/container/logs/download?connId=&id=&tail=&since=&until=&timestamps=&filter=
// 返回纯文本附件；filter 为关键字（不区分大小写，仅保留包含关键字的行）。
func handleDockerLogsDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, errors.New("日志下载仅支持 GET"))
		return
	}
	q := r.URL.Query()
	conn, err := (dockerReq{ConnID: strings.TrimSpace(q.Get("connId"))}).resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	id := strings.TrimSpace(q.Get("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少容器 ID"))
		return
	}
	tty, err := dockerContainerTTY(conn, id)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	query := dockerLogQuery(q, atoiClamp(q.Get("tail"), 500, 1, 5000))
	filter := strings.ToLower(strings.TrimSpace(q.Get("filter")))
	resp, err := dockerOpenStream(r.Context(), conn, http.MethodGet, "/containers/"+dockerPathID(id)+"/logs", query, nil, "", nil)
	if dockerStreamHTTPError(w, r, err) {
		return
	}
	defer resp.Body.Close()
	var sb strings.Builder
	const maxBytes = 16 << 20
	truncated := false
	streamDockerLogLines(resp.Body, tty, func(line string) bool {
		if filter != "" && !strings.Contains(strings.ToLower(line), filter) {
			return true
		}
		if sb.Len()+len(line)+1 > maxBytes {
			truncated = true
			return false
		}
		sb.WriteString(line)
		sb.WriteByte('\n')
		return true
	})
	if truncated {
		sb.WriteString("\n…（日志超过 16 MB，已截断）\n")
	}
	name := "container-" + shortID(id) + "-logs.txt"
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, sb.String())
}

// ---------- Docker events 事件流 ----------

// handleDockerEventsStream GET /api/docker/events/stream?connId=&since=&until=
// 输出 NDJSON：{"t":"start"} → {"t":"event",...} × N → {"t":"end"}（或 error）。
func handleDockerEventsStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, errors.New("事件流仅支持 GET"))
		return
	}
	q := r.URL.Query()
	conn, err := (dockerReq{ConnID: strings.TrimSpace(q.Get("connId"))}).resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	query := url.Values{}
	if v := strings.TrimSpace(q.Get("since")); v != "" && len(v) <= 64 && !strings.ContainsAny(v, "\r\n\x00") {
		query.Set("since", v)
	}
	if v := strings.TrimSpace(q.Get("until")); v != "" && len(v) <= 64 && !strings.ContainsAny(v, "\r\n\x00") {
		query.Set("until", v)
	}
	resp, err := dockerOpenStream(r.Context(), conn, http.MethodGet, "/events", query, nil, "", nil)
	if dockerStreamHTTPError(w, r, err) {
		return
	}
	defer resp.Body.Close()
	nd := newDockerNDJSON(w)
	_ = nd.send(map[string]any{"t": "start"})
	reader := newDockerLineReader(resp.Body)
	for {
		raw, rerr := reader.Next()
		if len(raw) > 0 {
			var ev struct {
				Type   string `json:"Type"`
				Action string `json:"Action"`
				Actor  struct {
					ID         string            `json:"ID"`
					Attributes map[string]string `json:"Attributes"`
				} `json:"Actor"`
				Scope    string `json:"scope"`
				Time     int64  `json:"time"`
				TimeNano int64  `json:"timeNano"`
			}
			if json.Unmarshal(raw, &ev) == nil && ev.Type != "" {
				name := ev.Actor.Attributes["name"]
				if name == "" {
					name = ev.Actor.Attributes["image"]
				}
				if name == "" {
					// 网络 / 数据卷事件的 Actor.ID 就是资源名称
					name = ev.Actor.ID
				}
				_ = nd.send(map[string]any{
					"t": "event", "type": ev.Type, "action": ev.Action, "id": ev.Actor.ID,
					"name": name, "time": ev.Time, "timeNano": ev.TimeNano, "scope": ev.Scope,
					"attrs": ev.Actor.Attributes,
				})
			}
		}
		if rerr != nil {
			if rerr != io.EOF && r.Context().Err() == nil {
				_ = nd.send(map[string]any{"t": "error", "message": "事件流中断：" + rerr.Error()})
			}
			break
		}
	}
	if r.Context().Err() == nil {
		_ = nd.send(map[string]any{"t": "end"})
	}
}

// dockerLineReader 按行读取流式响应（不限制单行长度，忽略空行）。
type dockerLineReader struct {
	r   io.Reader
	buf []byte
	err error
}

func newDockerLineReader(r io.Reader) *dockerLineReader {
	return &dockerLineReader{r: r}
}

func (l *dockerLineReader) Next() ([]byte, error) {
	for {
		if i := bytes.IndexByte(l.buf, '\n'); i >= 0 {
			line := bytes.TrimSpace(l.buf[:i])
			l.buf = append([]byte(nil), l.buf[i+1:]...)
			if len(line) == 0 {
				continue
			}
			return line, nil
		}
		if l.err != nil {
			err := l.err
			line := bytes.TrimSpace(l.buf)
			l.buf = nil
			l.err = nil
			if len(line) > 0 {
				return line, err
			}
			return nil, err
		}
		tmp := make([]byte, 32*1024)
		n, err := l.r.Read(tmp)
		if n > 0 {
			l.buf = append(l.buf, tmp[:n]...)
			if len(l.buf) > 8<<20 {
				// 单行过大，直接丢弃已缓存内容，只保留最后 1 MB
				l.buf = l.buf[len(l.buf)-(1<<20):]
			}
		}
		if err != nil {
			// 保留 err，等缓冲区里的完整行先消费完再返回
			l.err = err
		}
	}
}

// ---------- 镜像 pull / push / build 进度流 ----------

type dockerProgressLine struct {
	Status      string `json:"status"`
	ID          string `json:"id"`
	Progress    string `json:"progress"`
	Stream      string `json:"stream"`
	Error       string `json:"error"`
	ErrorDetail struct {
		Message string `json:"message"`
	} `json:"errorDetail"`
	Aux struct {
		ID string `json:"ID"`
	} `json:"aux"`
}

// streamDockerProgress 把 Docker 的 JSON 行进度流转换成 NDJSON 发给浏览器。
func streamDockerProgress(w http.ResponseWriter, r *http.Request, resp *http.Response, done map[string]any) {
	nd := newDockerNDJSON(w)
	reader := newDockerLineReader(resp.Body)
	failed := false
	auxID := ""
	for {
		raw, rerr := reader.Next()
		if len(raw) > 0 {
			var ev dockerProgressLine
			if json.Unmarshal(raw, &ev) == nil {
				if ev.Aux.ID != "" {
					auxID = ev.Aux.ID
				}
				if msg := strings.TrimSpace(ev.ErrorDetail.Message); msg != "" {
					_ = nd.send(map[string]any{"t": "error", "message": msg})
					failed = true
					break
				}
				if msg := strings.TrimSpace(ev.Error); msg != "" {
					_ = nd.send(map[string]any{"t": "error", "message": msg})
					failed = true
					break
				}
				if ev.Stream != "" {
					_ = nd.send(map[string]any{"t": "log", "text": ev.Stream, "imageId": ev.Aux.ID})
					continue
				}
				if ev.Status != "" || ev.Progress != "" || ev.ID != "" || ev.Aux.ID != "" {
					_ = nd.send(map[string]any{"t": "progress", "status": ev.Status, "id": ev.ID, "progress": ev.Progress, "imageId": ev.Aux.ID})
				}
			}
		}
		if rerr != nil {
			if rerr != io.EOF && r.Context().Err() == nil {
				_ = nd.send(map[string]any{"t": "error", "message": "Docker 进度流中断：" + rerr.Error()})
				failed = true
			}
			break
		}
	}
	if !failed && r.Context().Err() == nil {
		if auxID != "" {
			if _, ok := done["imageId"]; !ok {
				done["imageId"] = auxID
			}
		}
		_ = nd.send(done)
	}
}

func handleDockerImagePullStream(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req dockerReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	image := strings.TrimSpace(req.Image)
	if image == "" {
		writeErr(w, http.StatusBadRequest, errors.New("请填写要拉取的镜像，例如 nginx:latest"))
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	fromImage, tag := splitImageRef(image)
	q := url.Values{"fromImage": {fromImage}}
	if tag != "" {
		q.Set("tag", tag)
	}
	if p := strings.TrimSpace(req.Platform); p != "" && len(p) <= 64 && !strings.ContainsAny(p, "\r\n\x00") {
		q.Set("platform", p)
	}
	// 拉取大镜像可能需要很长时间，不设总超时；由浏览器 AbortController / 连接关闭取消。
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	resp, err := dockerOpenStream(ctx, conn, http.MethodPost, "/images/create", q, nil, "application/json", nil)
	if dockerStreamHTTPError(w, r, err) {
		return
	}
	defer resp.Body.Close()
	streamDockerProgress(w, r, resp, map[string]any{"t": "done", "image": image})
}

// registryAuthHeader 生成 Docker 推送 / 拉取需要的 X-Registry-Auth（base64 JSON）。
func registryAuthHeader(username, password, server string) (string, error) {
	payload := map[string]string{}
	if username != "" || password != "" {
		payload["username"] = username
		payload["password"] = password
	}
	if server != "" {
		payload["serveraddress"] = server
	}
	if len(payload) == 0 {
		payload["serveraddress"] = "https://index.docker.io/v1/"
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(b), nil
}

// registryServerForRepo 从镜像仓库地址推断认证服务器（仅当首段像域名 / 带端口 / localhost 时）。
func registryServerForRepo(repo string) string {
	first := repo
	if i := strings.Index(repo, "/"); i >= 0 {
		first = repo[:i]
	} else {
		return "https://index.docker.io/v1/"
	}
	if first == "localhost" || strings.Contains(first, ".") || strings.Contains(first, ":") {
		return first
	}
	return "https://index.docker.io/v1/"
}

func handleDockerImagePushStream(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req dockerReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	image := strings.TrimSpace(req.Image)
	if image == "" {
		writeErr(w, http.StatusBadRequest, errors.New("请填写要推送的镜像（例如 registry.example.com/team/app:v1）"))
		return
	}
	if strings.Contains(image, "@") {
		writeErr(w, http.StatusBadRequest, errors.New("不支持按摘要（@sha256:…）推送，请使用 仓库:标签"))
		return
	}
	if len(image) > 512 || strings.ContainsAny(image, " \t\r\n\x00") {
		writeErr(w, http.StatusBadRequest, errors.New("镜像引用格式无效"))
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	repo, tag := splitImageRef(image)
	if tag == "" {
		tag = "latest"
	}
	server := strings.TrimSpace(req.ServerAddress)
	if server == "" {
		server = registryServerForRepo(repo)
	}
	auth, err := registryAuthHeader(req.Username, req.Password, server)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	q := url.Values{"tag": {tag}}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	resp, err := dockerOpenStream(ctx, conn, http.MethodPost, "/images/"+dockerPathID(repo)+"/push", q, nil, "application/json", map[string]string{"X-Registry-Auth": auth})
	if dockerStreamHTTPError(w, r, err) {
		return
	}
	defer resp.Body.Close()
	streamDockerProgress(w, r, resp, map[string]any{"t": "done", "image": image})
}

// buildDockerContextTar 生成构建上下文 tar：Dockerfile + 附加文件（相对路径，限制总大小）。
func buildDockerContextTar(dockerfile string, files []dockerUploadFile) ([]byte, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	now := time.Now()
	writeFile := func(name, content string) error {
		hdr := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), ModTime: now, Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		_, err := tw.Write([]byte(content))
		return err
	}
	if err := writeFile("Dockerfile", dockerfile); err != nil {
		return nil, err
	}
	total := len(dockerfile)
	const maxContext = 64 << 20
	for _, f := range files {
		name := strings.TrimSpace(strings.ReplaceAll(f.Name, "\\", "/"))
		name = strings.TrimPrefix(name, "./")
		if name == "" || strings.HasPrefix(name, "/") || name == "Dockerfile" {
			return nil, fmt.Errorf("附加文件路径无效：%q", f.Name)
		}
		clean := path.Clean(name)
		if clean == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") {
			return nil, fmt.Errorf("附加文件路径无效：%q", f.Name)
		}
		raw, err := base64.StdEncoding.DecodeString(f.DataBase64)
		if err != nil {
			return nil, fmt.Errorf("附加文件 %s 内容编码无效", clean)
		}
		total += len(raw)
		if total > maxContext {
			return nil, errors.New("构建上下文过大（上限 64 MB）")
		}
		hdr := &tar.Header{Name: clean, Mode: 0o644, Size: int64(len(raw)), ModTime: now, Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, err
		}
		if _, err := tw.Write(raw); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func handleDockerImageBuildStream(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req dockerReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	tag := strings.TrimSpace(req.Tag)
	if tag == "" {
		writeErr(w, http.StatusBadRequest, errors.New("请填写要构建出的镜像标签，例如 myapp:latest"))
		return
	}
	if len(tag) > 512 || strings.ContainsAny(tag, " \t\r\n\x00") {
		writeErr(w, http.StatusBadRequest, errors.New("镜像标签格式无效"))
		return
	}
	dockerfile := req.Dockerfile
	if strings.TrimSpace(dockerfile) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("请填写 Dockerfile 内容"))
		return
	}
	if len(dockerfile) > 2<<20 {
		writeErr(w, http.StatusBadRequest, errors.New("Dockerfile 过大（上限 2 MB）"))
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	buildArgs := map[string]string{}
	for _, line := range req.BuildArgs {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		i := strings.Index(line, "=")
		if i <= 0 {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("构建参数格式应为 KEY=VALUE：%q", line))
			return
		}
		buildArgs[line[:i]] = line[i+1:]
	}
	contextTar, err := buildDockerContextTar(dockerfile, req.Files)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	q := url.Values{"t": {tag}, "dockerfile": {"Dockerfile"}, "rm": {"1"}, "forcerm": {"1"}}
	if req.NoCache {
		q.Set("nocache", "1")
	}
	if req.Pull {
		q.Set("pull", "1")
	}
	if len(buildArgs) > 0 {
		b, _ := json.Marshal(buildArgs)
		q.Set("buildargs", string(b))
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	resp, err := dockerOpenStream(ctx, conn, http.MethodPost, "/build", q, contextTar, "application/x-tar", nil)
	if dockerStreamHTTPError(w, r, err) {
		return
	}
	defer resp.Body.Close()
	streamDockerProgress(w, r, resp, map[string]any{"t": "done", "image": tag})
}

// ---------- 镜像打标签 / 历史 / 导出 / 导入 ----------

func handleDockerImageTag(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req dockerReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	source := strings.TrimSpace(req.ID)
	if source == "" {
		source = strings.TrimSpace(req.Image)
	}
	if source == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少镜像 ID 或引用"))
		return
	}
	repo := strings.TrimSpace(req.Repo)
	tag := strings.TrimSpace(req.Tag)
	if tag == "" {
		tag = "latest"
	}
	if repo == "" {
		writeErr(w, http.StatusBadRequest, errors.New("请填写目标仓库名，例如 myregistry:5000/team/app"))
		return
	}
	if len(repo) > 512 || len(tag) > 128 || strings.ContainsAny(repo+tag, " \t\r\n\x00") {
		writeErr(w, http.StatusBadRequest, errors.New("仓库名或标签格式无效"))
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	q := url.Values{"repo": {repo}, "tag": {tag}}
	if err := dockerAPICall(conn, 20*time.Second, http.MethodPost, "/images/"+dockerPathID(source)+"/tag", q, nil, nil); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("打标签失败：%w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ref": repo + ":" + tag})
}

func handleDockerImageHistory(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req dockerReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(req.ID) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少镜像 ID"))
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var raw []struct {
		ID        string   `json:"Id"`
		Created   int64    `json:"Created"`
		CreatedBy string   `json:"CreatedBy"`
		Tags      []string `json:"Tags"`
		Size      int64    `json:"Size"`
		Comment   string   `json:"Comment"`
	}
	if err := dockerAPICall(conn, 25*time.Second, http.MethodGet, "/images/"+dockerPathID(req.ID)+"/history", nil, nil, &raw); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("读取镜像历史失败：%w", err))
		return
	}
	type layerView struct {
		ID        string   `json:"id"`
		Created   int64    `json:"created"`
		CreatedBy string   `json:"createdBy"`
		Size      int64    `json:"size"`
		Comment   string   `json:"comment"`
		Tags      []string `json:"tags"`
	}
	out := make([]layerView, 0, len(raw))
	for _, h := range raw {
		tags := h.Tags
		if tags == nil {
			tags = []string{}
		}
		out = append(out, layerView{ID: h.ID, Created: h.Created, CreatedBy: h.CreatedBy, Size: h.Size, Comment: h.Comment, Tags: tags})
	}
	writeJSON(w, http.StatusOK, map[string]any{"history": out})
}

func handleDockerImageExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, errors.New("镜像导出仅支持 GET"))
		return
	}
	q := r.URL.Query()
	conn, err := (dockerReq{ConnID: strings.TrimSpace(q.Get("connId"))}).resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	id := strings.TrimSpace(q.Get("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少镜像 ID"))
		return
	}
	resp, err := dockerOpenStream(r.Context(), conn, http.MethodGet, "/images/"+dockerPathID(id)+"/get", nil, nil, "", nil)
	if dockerStreamHTTPError(w, r, err) {
		return
	}
	defer resp.Body.Close()
	safe := strings.NewReplacer("/", "_", ":", "_", "@", "_").Replace(id)
	if len(safe) > 80 {
		safe = safe[:80]
	}
	name := "image-" + safe + ".tar"
	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, resp.Body)
}

// handleDockerImageImport POST /api/docker/image/import?connId=  请求体为 docker save 生成的 tar 流。
func handleDockerImageImport(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	conn, err := (dockerReq{ConnID: strings.TrimSpace(r.URL.Query().Get("connId"))}).resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	body := http.MaxBytesReader(w, r.Body, 2<<30)
	resp, err := dockerOpenStreamReader(r.Context(), conn, http.MethodPost, "/images/load", url.Values{"quiet": {"0"}}, body, r.ContentLength, "application/x-tar", nil)
	if dockerStreamHTTPError(w, r, err) {
		return
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil && r.Context().Err() == nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("读取导入结果失败：%w", err))
		return
	}
	loaded := []string{}
	output := []string{}
	reader := newDockerLineReader(bytes.NewReader(data))
	for {
		raw, rerr := reader.Next()
		if len(raw) > 0 {
			var ev struct {
				Stream      string `json:"stream"`
				Error       string `json:"error"`
				ErrorDetail struct {
					Message string `json:"message"`
				} `json:"errorDetail"`
			}
			if json.Unmarshal(raw, &ev) == nil {
				msg := strings.TrimSpace(ev.ErrorDetail.Message)
				if msg == "" {
					msg = strings.TrimSpace(ev.Error)
				}
				if msg != "" {
					writeErr(w, http.StatusBadRequest, fmt.Errorf("导入镜像失败：%s", msg))
					return
				}
				if s := strings.TrimSpace(ev.Stream); s != "" {
					output = append(output, s)
					if strings.HasPrefix(s, "Loaded image:") || strings.HasPrefix(s, "Loaded image ID:") {
						loaded = append(loaded, strings.TrimSpace(strings.SplitN(s, ":", 2)[1]))
					}
				}
			}
		}
		if rerr != nil {
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "loaded": loaded, "output": strings.Join(output, "\n")})
}

// ---------- 统一清理（prune） ----------

func handleDockerPrune(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req dockerReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	wanted := map[string]bool{}
	for _, t := range req.Targets {
		t = strings.ToLower(strings.TrimSpace(t))
		switch t {
		case "container", "containers":
			wanted["containers"] = true
		case "image", "images":
			wanted["images"] = true
		case "volume", "volumes":
			wanted["volumes"] = true
		case "network", "networks":
			wanted["networks"] = true
		case "builder", "build", "cache", "buildcache":
			wanted["builder"] = true
		}
	}
	if len(wanted) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("请选择至少一项要清理的内容"))
		return
	}
	type pruneResult struct {
		Target    string `json:"target"`
		OK        bool   `json:"ok"`
		Deleted   int    `json:"deleted"`
		Reclaimed int64  `json:"reclaimed"`
		Error     string `json:"error,omitempty"`
	}
	imagesAll := req.ImagesAll || req.All
	volumesAll := req.VolumesAll || req.All
	order := []string{"containers", "images", "volumes", "networks", "builder"}
	results := make([]pruneResult, 0, len(order))
	var totalDeleted int
	var totalReclaimed int64
	for _, target := range order {
		if !wanted[target] {
			continue
		}
		res := pruneResult{Target: target}
		run := func(path string, q url.Values, count func([]byte) (int, int64, error)) {
			data, err := dockerRawCall(conn, 3*time.Minute, http.MethodPost, path, q, nil)
			if err != nil {
				res.Error = err.Error()
				return
			}
			n, reclaimed, err := count(data)
			if err != nil {
				res.Error = "解析清理结果失败：" + err.Error()
				return
			}
			res.OK = true
			res.Deleted = n
			res.Reclaimed = reclaimed
		}
		switch target {
		case "containers":
			run("/containers/prune", nil, func(data []byte) (int, int64, error) {
				var out struct {
					ContainersDeleted []string `json:"ContainersDeleted"`
					SpaceReclaimed    int64    `json:"SpaceReclaimed"`
				}
				if err := json.Unmarshal(data, &out); err != nil {
					return 0, 0, err
				}
				return len(out.ContainersDeleted), out.SpaceReclaimed, nil
			})
		case "images":
			q := url.Values{}
			if imagesAll {
				// Docker /images/prune 默认只清理悬空镜像；全部未使用镜像需要 dangling=false
				q.Set("filters", `{"dangling":["false"]}`)
			}
			run("/images/prune", q, func(data []byte) (int, int64, error) {
				var out struct {
					ImagesDeleted  []map[string]any `json:"ImagesDeleted"`
					SpaceReclaimed int64            `json:"SpaceReclaimed"`
				}
				if err := json.Unmarshal(data, &out); err != nil {
					return 0, 0, err
				}
				return len(out.ImagesDeleted), out.SpaceReclaimed, nil
			})
		case "volumes":
			q := url.Values{}
			if volumesAll {
				// 「包括具名卷」通过 filters={"all":["true"]} 传递（与 docker volume prune --all 一致）
				q.Set("filters", `{"all":["true"]}`)
			}
			run("/volumes/prune", q, func(data []byte) (int, int64, error) {
				var out struct {
					VolumesDeleted []string `json:"VolumesDeleted"`
					SpaceReclaimed int64    `json:"SpaceReclaimed"`
				}
				if err := json.Unmarshal(data, &out); err != nil {
					return 0, 0, err
				}
				return len(out.VolumesDeleted), out.SpaceReclaimed, nil
			})
		case "networks":
			run("/networks/prune", nil, func(data []byte) (int, int64, error) {
				var out struct {
					NetworksDeleted []string `json:"NetworksDeleted"`
				}
				if err := json.Unmarshal(data, &out); err != nil {
					return 0, 0, err
				}
				return len(out.NetworksDeleted), 0, nil
			})
		case "builder":
			run("/build/prune", nil, func(data []byte) (int, int64, error) {
				var out struct {
					CachesDeleted  []string `json:"CachesDeleted"`
					SpaceReclaimed int64    `json:"SpaceReclaimed"`
				}
				if err := json.Unmarshal(data, &out); err != nil {
					return 0, 0, err
				}
				return len(out.CachesDeleted), out.SpaceReclaimed, nil
			})
		}
		if res.OK {
			totalDeleted += res.Deleted
			totalReclaimed += res.Reclaimed
		}
		results = append(results, res)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "results": results, "deleted": totalDeleted, "reclaimed": totalReclaimed,
	})
}
