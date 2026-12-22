package main

import (
	"archive/tar"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"
)

// ---------- 容器内文件管理（Docker archive API + exec 辅助） ----------

// dockerCleanContainerPath 规范化容器内绝对路径；allowRoot 决定是否允许 "/"。
func dockerCleanContainerPath(raw string, allowRoot bool) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = "/"
	}
	if !strings.HasPrefix(raw, "/") {
		return "", fmt.Errorf("容器内路径必须以 / 开头：%q", raw)
	}
	if len(raw) > 4096 || strings.ContainsAny(raw, "\x00\r\n") {
		return "", errors.New("容器内路径包含非法字符")
	}
	clean := path.Clean(raw)
	if clean == "." {
		clean = "/"
	}
	if !allowRoot && (clean == "/" || clean == ".") {
		return "", errors.New("请指定具体的文件或目录路径（不能是根目录 /）")
	}
	return clean, nil
}

// shellSingleQuote 把任意字符串包成安全的 shell 单引号参数。
func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// dockerExecSimple 在容器内一次性执行 argv（不开 TTY），返回输出与退出码。
func dockerExecSimple(conn DockerConn, container string, argv []string) (string, int, error) {
	body := map[string]any{"AttachStdout": true, "AttachStderr": true, "Tty": false, "Cmd": argv}
	var created struct {
		ID string `json:"Id"`
	}
	if err := dockerAPICall(conn, 15*time.Second, http.MethodPost, "/containers/"+dockerPathID(container)+"/exec", nil, body, &created); err != nil {
		return "", -1, err
	}
	if created.ID == "" {
		return "", -1, errors.New("Docker 未返回 exec ID")
	}
	outData, err := dockerRawCall(conn, 60*time.Second, http.MethodPost, "/exec/"+dockerPathID(created.ID)+"/start", nil,
		map[string]any{"Detach": false, "Tty": false})
	if err != nil {
		return "", -1, err
	}
	output := demuxDockerStream(outData, false)
	var insp struct {
		ExitCode int  `json:"ExitCode"`
		Running  bool `json:"Running"`
	}
	_ = dockerAPICall(conn, 8*time.Second, http.MethodGet, "/exec/"+dockerPathID(created.ID)+"/json", nil, nil, &insp)
	return output, insp.ExitCode, nil
}

type dockerFileEntry struct {
	Name  string `json:"name"`
	Type  string `json:"type"` // dir | file | symlink | other
	Size  int64  `json:"size"`
	Mode  string `json:"mode"`
	Mtime int64  `json:"mtime"`
	Link  string `json:"link,omitempty"`
}

var errDockerArchiveTooLarge = errors.New("容器目录归档过大")

type dockerLimitedReader struct {
	r     io.Reader
	n     int64
	limit int64
}

func (l *dockerLimitedReader) Read(p []byte) (int, error) {
	if l.n >= l.limit {
		return 0, errDockerArchiveTooLarge
	}
	if int64(len(p)) > l.limit-l.n {
		p = p[:l.limit-l.n]
	}
	n, err := l.r.Read(p)
	l.n += int64(n)
	return n, err
}

// handleDockerFilesList GET /api/docker/container/files?connId=&id=&path=/
// 通过 archive API 读取目录 tar 流，只收集直接子项的元数据（不保留文件内容）。
// 对特别大的目录限制最多读取 32 MB / 20000 条，超出时返回 truncated=true。
func handleDockerFilesList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, errors.New("文件列表仅支持 GET"))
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
	clean, err := dockerCleanContainerPath(q.Get("path"), true)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	resp, err := dockerOpenStream(r.Context(), conn, http.MethodGet, "/containers/"+dockerPathID(id)+"/archive", url.Values{"path": {clean}}, nil, "", nil)
	if dockerStreamHTTPError(w, r, err) {
		return
	}
	defer resp.Body.Close()

	type rawEntry struct {
		name string
		typ  byte
		size int64
		mode int64
		mt   int64
		link string
	}
	raws := make([]rawEntry, 0, 64)
	lr := &dockerLimitedReader{r: resp.Body, limit: 32 << 20}
	tr := tar.NewReader(lr)
	truncated := false
	for {
		hdr, terr := tr.Next()
		if terr == io.EOF {
			break
		}
		if terr != nil {
			if errors.Is(terr, errDockerArchiveTooLarge) || len(raws) > 0 {
				truncated = true
				break
			}
			writeErr(w, http.StatusBadRequest, fmt.Errorf("读取目录归档失败：%w", terr))
			return
		}
		raws = append(raws, rawEntry{name: hdr.Name, typ: hdr.Typeflag, size: hdr.Size, mode: hdr.Mode, mt: hdr.ModTime.Unix(), link: hdr.Linkname})
		if len(raws) >= 20000 {
			truncated = true
			break
		}
	}

	// 判断 tar 内路径是否带目录名前缀（Docker 的 archive 通常带 base 前缀，如 etc/passwd）
	base := path.Base(clean)
	stripPrefix := false
	if clean != "/" {
		for _, re := range raws {
			n := strings.TrimPrefix(strings.TrimPrefix(re.name, "./"), "/")
			if n == base || strings.HasPrefix(n, base+"/") {
				stripPrefix = true
				break
			}
		}
	}
	entries := map[string]*dockerFileEntry{}
	for _, re := range raws {
		n := strings.ReplaceAll(re.name, "\\", "/")
		n = strings.TrimPrefix(n, "./")
		n = strings.TrimPrefix(n, "/")
		n = path.Clean(n)
		if n == "." || n == "" {
			continue
		}
		if stripPrefix {
			if n == base {
				continue
			}
			if !strings.HasPrefix(n, base+"/") {
				continue
			}
			n = strings.TrimPrefix(n, base+"/")
			if n == "" {
				continue
			}
		}
		idx := strings.IndexByte(n, '/')
		if idx < 0 {
			if _, exists := entries[n]; exists {
				continue
			}
			ft := "other"
			switch re.typ {
			case tar.TypeDir:
				ft = "dir"
			case tar.TypeReg, tar.TypeRegA, tar.TypeLink:
				ft = "file"
			case tar.TypeSymlink:
				ft = "symlink"
			}
			e := &dockerFileEntry{Name: n, Type: ft, Size: re.size, Mode: fmt.Sprintf("%04o", re.mode&0o7777), Mtime: re.mt, Link: re.link}
			if ft == "dir" {
				e.Size = 0
			}
			entries[n] = e
		} else {
			top := n[:idx]
			if _, exists := entries[top]; !exists {
				entries[top] = &dockerFileEntry{Name: top, Type: "dir"}
			}
		}
	}
	out := make([]dockerFileEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool {
		di, dj := out[i].Type == "dir", out[j].Type == "dir"
		if di != dj {
			return di
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	parent := path.Dir(clean)
	if clean == "/" {
		parent = "/"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "path": clean, "parent": parent, "entries": out, "truncated": truncated,
	})
}

// handleDockerFileDownload GET /api/docker/container/file/download?connId=&id=&path=/etc/hosts
// 从容器 archive 流中提取单个文件并作为附件返回（也供前端做小文本预览）。
func handleDockerFileDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, errors.New("文件下载仅支持 GET"))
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
	clean, err := dockerCleanContainerPath(q.Get("path"), false)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	resp, err := dockerOpenStream(r.Context(), conn, http.MethodGet, "/containers/"+dockerPathID(id)+"/archive", url.Values{"path": {clean}}, nil, "", nil)
	if dockerStreamHTTPError(w, r, err) {
		return
	}
	defer resp.Body.Close()
	tr := tar.NewReader(resp.Body)
	for {
		hdr, terr := tr.Next()
		if terr == io.EOF {
			writeErr(w, http.StatusBadRequest, errors.New("容器归档中没有找到该文件"))
			return
		}
		if terr != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("读取容器文件失败：%w", terr))
			return
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			writeErr(w, http.StatusBadRequest, errors.New("该路径是目录，只能下载文件"))
			return
		case tar.TypeSymlink:
			writeErr(w, http.StatusBadRequest, fmt.Errorf("不支持直接下载符号链接（%s → %s），请进入其指向的路径下载", hdr.Name, hdr.Linkname))
			return
		case tar.TypeReg, tar.TypeRegA, tar.TypeLink:
		default:
			writeErr(w, http.StatusBadRequest, errors.New("该路径不是普通文件（可能是设备 / 管道等特殊文件）"))
			return
		}
		name := path.Base(clean)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		w.Header().Set("X-Kite-File-Size", fmt.Sprintf("%d", hdr.Size))
		w.WriteHeader(http.StatusOK)
		_, _ = io.CopyN(w, tr, hdr.Size)
		return
	}
}

// handleDockerFileUpload POST /api/docker/container/file/upload
// 请求 JSON：{connId,id,dir,files:[{name,dataBase64}]}（也兼容单文件 filename/dataBase64）。
// 后端把文件打成 tar 后 PUT /containers/{id}/archive?path=dir。
func handleDockerFileUpload(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req dockerReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(req.ID) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少容器 ID"))
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	dir, err := dockerCleanContainerPath(req.Dir, true)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	files := req.Files
	if len(files) == 0 && strings.TrimSpace(req.Filename) != "" {
		files = []dockerUploadFile{{Name: req.Filename, DataBase64: req.DataBase64}}
	}
	if len(files) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("请选择要上传的文件"))
		return
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	now := time.Now()
	names := make([]string, 0, len(files))
	total := 0
	for _, f := range files {
		name := strings.TrimSpace(f.Name)
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00\r\n") || len(name) > 255 {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("文件名无效：%q", f.Name))
			return
		}
		raw, derr := base64.StdEncoding.DecodeString(f.DataBase64)
		if derr != nil {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("文件 %s 内容编码无效", name))
			return
		}
		total += len(raw)
		if total > 64<<20 {
			writeErr(w, http.StatusBadRequest, errors.New("上传内容过大（单次上限 64 MB）"))
			return
		}
		hdr := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(raw)), ModTime: now, Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		if _, err := tw.Write(raw); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		names = append(names, name)
	}
	if err := tw.Close(); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	resp, err := dockerOpenStream(r.Context(), conn, http.MethodPut, "/containers/"+dockerPathID(req.ID)+"/archive", url.Values{"path": {dir}}, buf.Bytes(), "application/x-tar", nil)
	if dockerStreamHTTPError(w, r, err) {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "dir": dir, "uploaded": names})
}

// handleDockerFileMkdir POST /api/docker/container/file/mkdir {connId,id,path}
func handleDockerFileMkdir(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req dockerReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(req.ID) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少容器 ID"))
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	clean, err := dockerCleanContainerPath(req.Path, false)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	out, code, err := dockerExecSimple(conn, req.ID, []string{"/bin/sh", "-c", "mkdir -p -- " + shellSingleQuote(clean)})
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("新建目录失败：%w", err))
		return
	}
	if code != 0 {
		msg := strings.TrimSpace(out)
		if msg == "" {
			msg = fmt.Sprintf("退出码 %d", code)
		}
		writeErr(w, http.StatusBadRequest, fmt.Errorf("新建目录失败：%s", msg))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": clean})
}

// handleDockerFileDelete POST /api/docker/container/file/delete {connId,id,path}
func handleDockerFileDelete(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req dockerReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(req.ID) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少容器 ID"))
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	clean, err := dockerCleanContainerPath(req.Path, false)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	out, code, err := dockerExecSimple(conn, req.ID, []string{"/bin/sh", "-c", "rm -rf -- " + shellSingleQuote(clean)})
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("删除失败：%w", err))
		return
	}
	if code != 0 {
		msg := strings.TrimSpace(out)
		if msg == "" {
			msg = fmt.Sprintf("退出码 %d", code)
		}
		writeErr(w, http.StatusBadRequest, fmt.Errorf("删除失败：%s", msg))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": clean})
}
