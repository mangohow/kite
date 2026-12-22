package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type dockerReq struct {
	ConnID  string   `json:"connId"`
	ID      string   `json:"id"`
	Action  string   `json:"action"`
	Force   bool     `json:"force"`
	Tail    int      `json:"tail"`
	Command string   `json:"command"`
	Image   string   `json:"image"`
	Name    string   `json:"name"`
	Driver  string   `json:"driver"`
	Env     []string `json:"env"`
	Ports   []string `json:"ports"`
	// AutoStart 为空时默认 true（创建后立即启动）
	AutoStart *bool `json:"autoStart,omitempty"`

	// 以下字段仅用于 /api/docker/test 的表单提交
	Mode     string `json:"mode"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	TLS      bool   `json:"tls"`
	User     string `json:"user"`
	Password string `json:"password"`
	KeyPath  string `json:"keyPath"`
	Socket   string `json:"socket"`

	// 连接增强（仅 /api/docker/conns 与 /api/docker/test 表单使用）
	KeyPassphrase   string `json:"keyPassphrase,omitempty"`
	HostFingerprint string `json:"hostFingerprint,omitempty"`
	TLSCACert       string `json:"tlsCaCert,omitempty"`
	TLSClientCert   string `json:"tlsClientCert,omitempty"`
	TLSClientKey    string `json:"tlsClientKey,omitempty"`
	TLSSkipVerify   bool   `json:"tlsSkipVerify,omitempty"`

	// 日志过滤 / 流式
	Since      string `json:"since,omitempty"`
	Until      string `json:"until,omitempty"`
	Timestamps bool   `json:"timestamps,omitempty"`
	Follow     bool   `json:"follow,omitempty"`
	Filter     string `json:"filter,omitempty"`

	// 镜像工作流
	Repo          string             `json:"repo,omitempty"`
	Tag           string             `json:"tag,omitempty"`
	Dockerfile    string             `json:"dockerfile,omitempty"`
	BuildArgs     []string           `json:"buildArgs,omitempty"`
	NoCache       bool               `json:"noCache,omitempty"`
	Pull          bool               `json:"pull,omitempty"`
	Platform      string             `json:"platform,omitempty"`
	Username      string             `json:"username,omitempty"`
	ServerAddress string             `json:"serverAddress,omitempty"`
	Files         []dockerUploadFile `json:"files,omitempty"`

	// 容器文件管理
	Path       string `json:"path,omitempty"`
	Dir        string `json:"dir,omitempty"`
	Filename   string `json:"filename,omitempty"`
	DataBase64 string `json:"dataBase64,omitempty"`

	// 清理
	Targets    []string `json:"targets,omitempty"`
	All        bool     `json:"all,omitempty"`
	ImagesAll  bool     `json:"imagesAll,omitempty"`
	VolumesAll bool     `json:"volumesAll,omitempty"`

	// 运行容器扩展参数
	Binds          []string `json:"binds,omitempty"`
	NetworkMode    string   `json:"networkMode,omitempty"`
	RestartPolicy  string   `json:"restartPolicy,omitempty"`
	RunUser        string   `json:"runUser,omitempty"`
	WorkingDir     string   `json:"workingDir,omitempty"`
	Hostname       string   `json:"hostname,omitempty"`
	Labels         []string `json:"labels,omitempty"`
	MemoryMB       int64    `json:"memoryMB,omitempty"`
	CPUs           float64  `json:"cpus,omitempty"`
	Privileged     bool     `json:"privileged,omitempty"`
	ReadOnlyRootfs bool     `json:"readOnlyRootfs,omitempty"`
	AutoRemove     bool     `json:"autoRemove,omitempty"`
	Tty            bool     `json:"tty,omitempty"`
	Init           bool     `json:"init,omitempty"`
}

// dockerUploadFile 是上传到容器内的一个文件（Base64 编码，单文件上限见 handler）。
type dockerUploadFile struct {
	Name       string `json:"name"`
	DataBase64 string `json:"dataBase64"`
}

func registerDockerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/docker/conns", handleDockerConns)
	mux.HandleFunc("/api/docker/test", handleDockerTest)
	mux.HandleFunc("/api/docker/overview", handleDockerOverview)
	mux.HandleFunc("/api/docker/containers", handleDockerContainers)
	mux.HandleFunc("/api/docker/container", handleDockerContainerInspect)
	mux.HandleFunc("/api/docker/container/action", handleDockerContainerAction)
	mux.HandleFunc("/api/docker/container/remove", handleDockerContainerRemove)
	mux.HandleFunc("/api/docker/container/logs", handleDockerContainerLogs)
	mux.HandleFunc("/api/docker/container/stats", handleDockerContainerStats)
	mux.HandleFunc("/api/docker/container/exec", handleDockerContainerExec)
	mux.HandleFunc("/api/docker/exec/ws", handleDockerExecWSHTTP)
	mux.HandleFunc("/api/docker/container/run", handleDockerContainerRun)
	mux.HandleFunc("/api/docker/images", handleDockerImages)
	mux.HandleFunc("/api/docker/image/pull", handleDockerImagePull)
	mux.HandleFunc("/api/docker/image/remove", handleDockerImageRemove)
	mux.HandleFunc("/api/docker/image/prune", handleDockerImagePrune)
	mux.HandleFunc("/api/docker/volumes", handleDockerVolumes)
	mux.HandleFunc("/api/docker/volume/create", handleDockerVolumeCreate)
	mux.HandleFunc("/api/docker/volume/remove", handleDockerVolumeRemove)
	mux.HandleFunc("/api/docker/networks", handleDockerNetworks)
	mux.HandleFunc("/api/docker/network/create", handleDockerNetworkCreate)
	mux.HandleFunc("/api/docker/network/remove", handleDockerNetworkRemove)

	// 流式日志 / 事件 / 镜像工作流
	mux.HandleFunc("/api/docker/container/logs/stream", handleDockerLogsStream)
	mux.HandleFunc("/api/docker/container/logs/download", handleDockerLogsDownload)
	mux.HandleFunc("/api/docker/events/stream", handleDockerEventsStream)
	mux.HandleFunc("/api/docker/image/pull/stream", handleDockerImagePullStream)
	mux.HandleFunc("/api/docker/image/push/stream", handleDockerImagePushStream)
	mux.HandleFunc("/api/docker/image/build/stream", handleDockerImageBuildStream)
	mux.HandleFunc("/api/docker/image/tag", handleDockerImageTag)
	mux.HandleFunc("/api/docker/image/history", handleDockerImageHistory)
	mux.HandleFunc("/api/docker/image/export", handleDockerImageExport)
	mux.HandleFunc("/api/docker/image/import", handleDockerImageImport)
	mux.HandleFunc("/api/docker/prune", handleDockerPrune)

	// 容器文件管理
	mux.HandleFunc("/api/docker/container/files", handleDockerFilesList)
	mux.HandleFunc("/api/docker/container/file/download", handleDockerFileDownload)
	mux.HandleFunc("/api/docker/container/file/upload", handleDockerFileUpload)
	mux.HandleFunc("/api/docker/container/file/mkdir", handleDockerFileMkdir)
	mux.HandleFunc("/api/docker/container/file/delete", handleDockerFileDelete)
}

// ---------- 连接管理 ----------

func handleDockerConns(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"conns": sanitizeDockerConns(loadConfig().DockerConns)})
	case http.MethodPost:
		var in DockerConn
		if err := decodeBody(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if strings.TrimSpace(in.Name) == "" {
			writeErr(w, http.StatusBadRequest, errors.New("请填写连接名称"))
			return
		}
		in.Name = strings.TrimSpace(in.Name)
		in = normalizeDockerConn(in)
		in.HasPassword, in.HasKeyPassphrase, in.HasTLSClientKey = false, false, false
		var saved DockerConn
		_, err := updateConfig(func(c *AppConfig) {
			if in.ID != "" {
				for i := range c.DockerConns {
					if c.DockerConns[i].ID == in.ID {
						// 密钥留空表示保持已保存的密钥不变
						if in.Password == "" {
							in.Password = c.DockerConns[i].Password
						}
						if in.KeyPassphrase == "" {
							in.KeyPassphrase = c.DockerConns[i].KeyPassphrase
						}
						if in.TLSClientKey == "" {
							in.TLSClientKey = c.DockerConns[i].TLSClientKey
						}
						c.DockerConns[i] = in
						saved = in
						return
					}
				}
			}
			in.ID = newID()
			c.DockerConns = append(c.DockerConns, in)
			saved = in
		})
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		closeDockerClients()
		writeJSON(w, http.StatusOK, map[string]any{"conn": sanitizeDockerConn(saved)})
	case http.MethodDelete:
		id := r.URL.Query().Get("id")
		if _, err := updateConfig(func(c *AppConfig) {
			kept := make([]DockerConn, 0, len(c.DockerConns))
			for _, x := range c.DockerConns {
				if x.ID != id {
					kept = append(kept, x)
				}
			}
			c.DockerConns = kept
		}); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		closeDockerClients()
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	default:
		writeErr(w, http.StatusMethodNotAllowed, errors.New("不支持的请求方法"))
	}
}

// resolveConn 取已保存的连接（所有操作接口都要求 connId）。
func (req dockerReq) resolveConn() (DockerConn, error) {
	if req.ConnID == "" {
		return DockerConn{}, errors.New("请先选择左侧的连接")
	}
	for _, c := range loadConfig().DockerConns {
		if c.ID == req.ConnID {
			return normalizeDockerConn(c), nil
		}
	}
	return DockerConn{}, errors.New("找不到连接，请重新选择")
}

// resolveTestConn 解析测试连接表单：密码留空且指定了已保存连接时复用已保存密码。
func (req dockerReq) resolveTestConn() DockerConn {
	c := DockerConn{
		Mode: req.Mode, Host: req.Host, Port: req.Port, TLS: req.TLS,
		User: req.User, Password: req.Password, KeyPath: req.KeyPath, Socket: req.Socket,
		KeyPassphrase: req.KeyPassphrase, HostFingerprint: req.HostFingerprint,
		TLSCACert: req.TLSCACert, TLSClientCert: req.TLSClientCert, TLSClientKey: req.TLSClientKey, TLSSkipVerify: req.TLSSkipVerify,
	}
	if req.ConnID != "" {
		for _, saved := range loadConfig().DockerConns {
			if saved.ID != req.ConnID {
				continue
			}
			if c.Password == "" {
				c.Password = saved.Password
			}
			if c.KeyPassphrase == "" {
				c.KeyPassphrase = saved.KeyPassphrase
			}
			if c.TLSClientKey == "" {
				c.TLSClientKey = saved.TLSClientKey
			}
			// 表单没带主机指纹时（老前端 / 自动化调用），沿用已保存的指纹
			if strings.TrimSpace(c.HostFingerprint) == "" && saved.Host == strings.TrimSpace(c.Host) && saved.Port == c.Port {
				c.HostFingerprint = saved.HostFingerprint
			}
			break
		}
	}
	return normalizeDockerConn(c)
}

func handleDockerTest(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req dockerReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	c := req.resolveTestConn()
	c.ID = "" // 测试连接使用一次性客户端
	var ver dockerVersion
	if err := dockerAPICall(c, 15*time.Second, http.MethodGet, "/version", nil, nil, &ver); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("连接失败：%w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"version":    ver.Version,
		"apiVersion": ver.APIVersion,
		"os":         ver.Os,
		"arch":       ver.Arch,
		"endpoint":   dockerEndpointLabel(c),
	})
}

// ---------- 通用小工具 ----------

type dockerVersion struct {
	Version       string `json:"Version"`
	APIVersion    string `json:"ApiVersion"`
	MinAPIVersion string `json:"MinAPIVersion"`
	Os            string `json:"Os"`
	Arch          string `json:"Arch"`
	KernelVersion string `json:"KernelVersion"`
	GoVersion     string `json:"GoVersion"`
	GitCommit     string `json:"GitCommit"`
	BuildTime     string `json:"BuildTime"`
}

func dockerRawCall(conn DockerConn, timeout time.Duration, method, path string, query url.Values, body any) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	data, status, err := dockerDo(ctx, conn, method, path, query, body)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("请求 Docker 超时（%s）", timeout)
		}
		return nil, fmt.Errorf("无法连接 Docker：%w", err)
	}
	if status < 200 || status >= 300 {
		if status == http.StatusNotModified {
			return nil, nil
		}
		return nil, fmt.Errorf("Docker 返回错误（%d）：%s", status, dockerErrMessage(data, status))
	}
	return data, nil
}

func dockerPathID(id string) string {
	return url.PathEscape(strings.TrimSpace(id))
}

// ---------- 概览 ----------

type dockerInfo struct {
	Containers        int    `json:"Containers"`
	ContainersRunning int    `json:"ContainersRunning"`
	ContainersPaused  int    `json:"ContainersPaused"`
	ContainersStopped int    `json:"ContainersStopped"`
	Images            int    `json:"Images"`
	Driver            string `json:"Driver"`
	LoggingDriver     string `json:"LoggingDriver"`
	CgroupDriver      string `json:"CgroupDriver"`
	CgroupVersion     string `json:"CgroupVersion"`
	KernelVersion     string `json:"KernelVersion"`
	OperatingSystem   string `json:"OperatingSystem"`
	OSVersion         string `json:"OSVersion"`
	OSType            string `json:"OSType"`
	Architecture      string `json:"Architecture"`
	NCPU              int    `json:"NCPU"`
	MemTotal          int64  `json:"MemTotal"`
	DockerRootDir     string `json:"DockerRootDir"`
	Name              string `json:"Name"`
	ServerVersion     string `json:"ServerVersion"`
	DefaultRuntime    string `json:"DefaultRuntime"`
	LiveRestore       bool   `json:"LiveRestoreEnabled"`
	NEventsListener   int    `json:"NEventsListener"`
}

func handleDockerOverview(w http.ResponseWriter, r *http.Request) {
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
	var ver dockerVersion
	if err := dockerAPICall(conn, 12*time.Second, http.MethodGet, "/version", nil, nil, &ver); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var info dockerInfo
	if err := dockerAPICall(conn, 15*time.Second, http.MethodGet, "/info", nil, nil, &info); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	// 磁盘占用：失败不影响概览
	df := map[string]any{"available": false}
	var rawDF struct {
		LayersSize int64 `json:"LayersSize"`
		Containers []struct {
			SizeRw int64 `json:"SizeRw"`
		} `json:"Containers"`
		Volumes []struct {
			UsageData *struct {
				Size  int64 `json:"Size"`
				Count int64 `json:"RefCount"`
			} `json:"UsageData"`
		} `json:"Volumes"`
		BuildCache []struct {
			Size int64 `json:"Size"`
		} `json:"BuildCache"`
	}
	if err := dockerAPICall(conn, 25*time.Second, http.MethodGet, "/system/df", nil, nil, &rawDF); err == nil {
		var containersSize, volumesSize, buildCacheSize, volumesCount int64
		for _, c := range rawDF.Containers {
			containersSize += c.SizeRw
		}
		for _, v := range rawDF.Volumes {
			volumesCount++
			if v.UsageData != nil {
				volumesSize += v.UsageData.Size
			}
		}
		for _, b := range rawDF.BuildCache {
			buildCacheSize += b.Size
		}
		total := rawDF.LayersSize + containersSize + volumesSize + buildCacheSize
		df = map[string]any{
			"available":       true,
			"imagesSize":      rawDF.LayersSize,
			"containersSize":  containersSize,
			"volumesSize":     volumesSize,
			"buildCacheSize":  buildCacheSize,
			"totalSize":       total,
			"volumesCount":    volumesCount,
			"containersCount": len(rawDF.Containers),
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"version":  ver,
		"info":     info,
		"df":       df,
		"endpoint": dockerEndpointLabel(conn),
	})
}

// ---------- 容器 ----------

type dockerPortBinding struct {
	HostIP   string `json:"HostIp,omitempty"`
	HostPort string `json:"HostPort,omitempty"`
}

type dockerRawContainer struct {
	ID      string            `json:"Id"`
	Names   []string          `json:"Names"`
	Image   string            `json:"Image"`
	ImageID string            `json:"ImageID"`
	Command string            `json:"Command"`
	Created int64             `json:"Created"`
	Ports   []dockerRawPort   `json:"Ports"`
	Labels  map[string]string `json:"Labels"`
	State   string            `json:"State"`
	Status  string            `json:"Status"`
}

type dockerRawPort struct {
	IP          string `json:"IP,omitempty"`
	PrivatePort int    `json:"PrivatePort"`
	PublicPort  int    `json:"PublicPort,omitempty"`
	Type        string `json:"Type"`
}

type dockerContainerView struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Image   string            `json:"image"`
	ImageID string            `json:"imageId"`
	Command string            `json:"command"`
	Created int64             `json:"created"`
	State   string            `json:"state"`
	Status  string            `json:"status"`
	Ports   []dockerRawPort   `json:"ports"`
	Labels  map[string]string `json:"labels"`
}

func handleDockerContainers(w http.ResponseWriter, r *http.Request) {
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
	var raw []dockerRawContainer
	q := url.Values{"all": {"1"}}
	if err := dockerAPICall(conn, 20*time.Second, http.MethodGet, "/containers/json", q, nil, &raw); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	out := make([]dockerContainerView, 0, len(raw))
	running, stopped, paused := 0, 0, 0
	for _, c := range raw {
		name := strings.TrimPrefix(strings.TrimPrefix(strings.Join(c.Names, ", "), "/"), "/")
		if name == "" {
			name = shortID(c.ID)
		}
		labels := c.Labels
		if labels == nil {
			labels = map[string]string{}
		}
		// 同一端口在 IPv4 / IPv6 上各报一条（IP 为 "" / 0.0.0.0 / ::），合并为一条展示
		ports := make([]dockerRawPort, 0, len(c.Ports))
		seenPort := map[string]bool{}
		for _, pt := range c.Ports {
			ip := pt.IP
			if ip == "0.0.0.0" || ip == "::" {
				ip = ""
			}
			key := fmt.Sprintf("%s|%d|%d|%s", ip, pt.PublicPort, pt.PrivatePort, pt.Type)
			if seenPort[key] {
				continue
			}
			seenPort[key] = true
			pt.IP = ip
			ports = append(ports, pt)
		}
		out = append(out, dockerContainerView{
			ID: c.ID, Name: name, Image: c.Image, ImageID: c.ImageID, Command: c.Command,
			Created: c.Created, State: c.State, Status: c.Status, Ports: ports, Labels: labels,
		})
		switch c.State {
		case "running":
			running++
		case "paused":
			paused++
		default:
			stopped++
		}
	}
	// 运行中的排前面，其次按名称排序，列表稳定易扫
	sort.SliceStable(out, func(i, j int) bool {
		ri := out[i].State == "running" || out[i].State == "paused"
		rj := out[j].State == "running" || out[j].State == "paused"
		if ri != rj {
			return ri
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"containers": out,
		"counts":     map[string]int{"total": len(out), "running": running, "stopped": stopped, "paused": paused},
	})
}

func shortID(id string) string {
	id = strings.TrimPrefix(id, "sha256:")
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func handleDockerContainerInspect(w http.ResponseWriter, r *http.Request) {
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
	detail, err := inspectDockerContainer(conn, req.ID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

type dockerInspectRaw struct {
	ID      string   `json:"Id"`
	Name    string   `json:"Name"`
	Created string   `json:"Created"`
	Path    string   `json:"Path"`
	Args    []string `json:"Args"`
	Image   string   `json:"Image"`
	State   struct {
		Status     string `json:"Status"`
		Running    bool   `json:"Running"`
		Paused     bool   `json:"Paused"`
		Restarting bool   `json:"Restarting"`
		OOMKilled  bool   `json:"OOMKilled"`
		Dead       bool   `json:"Dead"`
		Pid        int    `json:"Pid"`
		ExitCode   int    `json:"ExitCode"`
		Error      string `json:"Error"`
		StartedAt  string `json:"StartedAt"`
		FinishedAt string `json:"FinishedAt"`
	} `json:"State"`
	Config struct {
		Image      string            `json:"Image"`
		Cmd        []string          `json:"Cmd"`
		Entrypoint []string          `json:"Entrypoint"`
		Env        []string          `json:"Env"`
		Hostname   string            `json:"Hostname"`
		User       string            `json:"User"`
		WorkingDir string            `json:"WorkingDir"`
		Tty        bool              `json:"Tty"`
		OpenStdin  bool              `json:"OpenStdin"`
		Init       bool              `json:"Init"`
		Labels     map[string]string `json:"Labels"`
	} `json:"Config"`
	HostConfig struct {
		RestartPolicy struct {
			Name              string `json:"Name"`
			MaximumRetryCount int    `json:"MaximumRetryCount"`
		} `json:"RestartPolicy"`
		Binds          []string                       `json:"Binds"`
		NetworkMode    string                         `json:"NetworkMode"`
		AutoRemove     bool                           `json:"AutoRemove"`
		Privileged     bool                           `json:"Privileged"`
		ReadonlyRootfs bool                           `json:"ReadonlyRootfs"`
		Init           bool                           `json:"Init"`
		Memory         int64                          `json:"Memory"`
		NanoCpus       int64                          `json:"NanoCpus"`
		PortBindings   map[string][]dockerPortBinding `json:"PortBindings"`
	} `json:"HostConfig"`
	Mounts []struct {
		Type        string `json:"Type"`
		Name        string `json:"Name"`
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
		Mode        string `json:"Mode"`
		RW          bool   `json:"RW"`
	} `json:"Mounts"`
	NetworkSettings struct {
		IPAddress string                         `json:"IPAddress"`
		Ports     map[string][]dockerPortBinding `json:"Ports"`
		Networks  map[string]dockerNetworkAttach `json:"Networks"`
	} `json:"NetworkSettings"`
}

type dockerNetworkAttach struct {
	NetworkID  string `json:"NetworkID"`
	IPAddress  string `json:"IPAddress"`
	Gateway    string `json:"Gateway"`
	MacAddress string `json:"MacAddress"`
}

func inspectDockerContainer(conn DockerConn, id string) (map[string]any, error) {
	var raw dockerInspectRaw
	if err := dockerAPICall(conn, 15*time.Second, http.MethodGet, "/containers/"+dockerPathID(id)+"/json", nil, nil, &raw); err != nil {
		return nil, err
	}
	cfg := map[string]any{
		"image": raw.Config.Image, "cmd": raw.Config.Cmd, "entrypoint": raw.Config.Entrypoint,
		"env": raw.Config.Env, "workingDir": raw.Config.WorkingDir, "tty": raw.Config.Tty,
		"openStdin": raw.Config.OpenStdin, "labels": raw.Config.Labels,
		"hostname": raw.Config.Hostname, "user": raw.Config.User, "init": raw.Config.Init,
	}
	hc := map[string]any{
		"restartPolicy": map[string]any{
			"name":              raw.HostConfig.RestartPolicy.Name,
			"maximumRetryCount": raw.HostConfig.RestartPolicy.MaximumRetryCount,
		},
		"binds":       raw.HostConfig.Binds,
		"networkMode": raw.HostConfig.NetworkMode, "autoRemove": raw.HostConfig.AutoRemove,
		"privileged": raw.HostConfig.Privileged, "portBindings": raw.HostConfig.PortBindings,
		"readonlyRootfs": raw.HostConfig.ReadonlyRootfs, "init": raw.HostConfig.Init,
		"memory": raw.HostConfig.Memory, "nanoCpus": raw.HostConfig.NanoCpus,
	}
	mounts := make([]map[string]any, 0, len(raw.Mounts))
	for _, m := range raw.Mounts {
		mounts = append(mounts, map[string]any{
			"type": m.Type, "name": m.Name, "source": m.Source, "destination": m.Destination,
			"mode": m.Mode, "rw": m.RW,
		})
	}
	networks := map[string]any{}
	for name, n := range raw.NetworkSettings.Networks {
		networks[name] = map[string]any{"networkId": n.NetworkID, "ipAddress": n.IPAddress, "gateway": n.Gateway, "macAddress": n.MacAddress}
	}
	return map[string]any{
		"id": raw.ID, "name": strings.TrimPrefix(raw.Name, "/"), "created": raw.Created,
		"path": raw.Path, "args": raw.Args, "imageId": raw.Image,
		"state": map[string]any{
			"status": raw.State.Status, "running": raw.State.Running, "paused": raw.State.Paused,
			"restarting": raw.State.Restarting, "oomKilled": raw.State.OOMKilled, "dead": raw.State.Dead,
			"pid": raw.State.Pid, "exitCode": raw.State.ExitCode, "error": raw.State.Error,
			"startedAt": raw.State.StartedAt, "finishedAt": raw.State.FinishedAt,
		},
		"config":     cfg,
		"hostConfig": hc,
		"mounts":     mounts,
		"networkSettings": map[string]any{
			"ipAddress": raw.NetworkSettings.IPAddress,
			"ports":     raw.NetworkSettings.Ports,
			"networks":  networks,
		},
	}, nil
}

func handleDockerContainerAction(w http.ResponseWriter, r *http.Request) {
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
	action := strings.ToLower(strings.TrimSpace(req.Action))
	allowed := map[string]string{
		"start": "/start", "stop": "/stop", "restart": "/restart",
		"kill": "/kill", "pause": "/pause", "unpause": "/unpause",
	}
	path, ok := allowed[action]
	if !ok {
		writeErr(w, http.StatusBadRequest, errors.New("不支持的操作"))
		return
	}
	timeout := 20 * time.Second
	if action == "stop" || action == "restart" || action == "kill" {
		timeout = 40 * time.Second
	}
	if err := dockerAPICall(conn, timeout, http.MethodPost, "/containers/"+dockerPathID(req.ID)+path, nil, nil, nil); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "action": action})
}

func handleDockerContainerRemove(w http.ResponseWriter, r *http.Request) {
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
	q := url.Values{}
	if req.Force {
		q.Set("force", "1")
	}
	if err := dockerAPICall(conn, 40*time.Second, http.MethodDelete, "/containers/"+dockerPathID(req.ID), q, nil, nil); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func handleDockerContainerLogs(w http.ResponseWriter, r *http.Request) {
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
	tail := req.Tail
	if tail <= 0 {
		tail = 200
	}
	if tail > 5000 {
		tail = 5000
	}
	// 先查 Tty 以决定是否需要解复用
	var meta struct {
		Config struct {
			Tty bool `json:"Tty"`
		} `json:"Config"`
	}
	if err := dockerAPICall(conn, 12*time.Second, http.MethodGet, "/containers/"+dockerPathID(req.ID)+"/json", nil, nil, &meta); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	q := url.Values{
		"stdout": {"1"}, "stderr": {"1"}, "timestamps": {"0"},
		"tail": {strconv.Itoa(tail)},
	}
	if req.Timestamps {
		q.Set("timestamps", "1")
	}
	if s := strings.TrimSpace(req.Since); s != "" {
		q.Set("since", s)
	}
	if s := strings.TrimSpace(req.Until); s != "" {
		q.Set("until", s)
	}
	data, err := dockerRawCall(conn, 25*time.Second, http.MethodGet, "/containers/"+dockerPathID(req.ID)+"/logs", q, nil)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	text := demuxDockerStream(data, meta.Config.Tty)
	writeJSON(w, http.StatusOK, map[string]any{"logs": text, "tail": tail, "tty": meta.Config.Tty})
}

func handleDockerContainerStats(w http.ResponseWriter, r *http.Request) {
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
	type cpuStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemCPUUsage uint64 `json:"system_cpu_usage"`
		OnlineCPUs     uint32 `json:"online_cpus"`
	}
	var st struct {
		CPUStats    cpuStats `json:"cpu_stats"`
		PreCPUStats cpuStats `json:"precpu_stats"`
		MemoryStats struct {
			Usage uint64            `json:"usage"`
			Limit uint64            `json:"limit"`
			Stats map[string]uint64 `json:"stats"`
		} `json:"memory_stats"`
		Networks map[string]struct {
			RxBytes uint64 `json:"rx_bytes"`
			TxBytes uint64 `json:"tx_bytes"`
		} `json:"networks"`
		PidsStats struct {
			Current uint64 `json:"current"`
		} `json:"pids_stats"`
		BlkioStats struct {
			IoServiceBytesRecursive []struct {
				Op    string `json:"op"`
				Value uint64 `json:"value"`
			} `json:"io_service_bytes_recursive"`
		} `json:"blkio_stats"`
	}
	q := url.Values{"stream": {"0"}}
	if err := dockerAPICall(conn, 12*time.Second, http.MethodGet, "/containers/"+dockerPathID(req.ID)+"/stats", q, nil, &st); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	cpuPercent := 0.0
	if st.CPUStats.SystemCPUUsage > st.PreCPUStats.SystemCPUUsage && st.CPUStats.CPUUsage.TotalUsage >= st.PreCPUStats.CPUUsage.TotalUsage {
		cpuDelta := float64(st.CPUStats.CPUUsage.TotalUsage - st.PreCPUStats.CPUUsage.TotalUsage)
		sysDelta := float64(st.CPUStats.SystemCPUUsage - st.PreCPUStats.SystemCPUUsage)
		cpus := float64(st.CPUStats.OnlineCPUs)
		if cpus <= 0 {
			cpus = 1
		}
		if sysDelta > 0 {
			cpuPercent = (cpuDelta / sysDelta) * cpus * 100.0
		}
	}
	memUsage := st.MemoryStats.Usage
	cache := st.MemoryStats.Stats["total_inactive_file"]
	if cache == 0 {
		cache = st.MemoryStats.Stats["inactive_file"]
	}
	if cache == 0 {
		cache = st.MemoryStats.Stats["cache"]
	}
	if cache < memUsage {
		memUsage -= cache
	}
	memPercent := 0.0
	if st.MemoryStats.Limit > 0 {
		memPercent = float64(memUsage) / float64(st.MemoryStats.Limit) * 100.0
	}
	var rx, tx uint64
	for _, n := range st.Networks {
		rx += n.RxBytes
		tx += n.TxBytes
	}
	var blockRead, blockWrite uint64
	for _, b := range st.BlkioStats.IoServiceBytesRecursive {
		switch strings.ToLower(b.Op) {
		case "read":
			blockRead += b.Value
		case "write":
			blockWrite += b.Value
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"cpuPercent": cpuPercent,
		"memUsage":   memUsage,
		"memLimit":   st.MemoryStats.Limit,
		"memPercent": memPercent,
		"netRx":      rx,
		"netTx":      tx,
		"pids":       st.PidsStats.Current,
		"blockRead":  blockRead,
		"blockWrite": blockWrite,
	})
}

func handleDockerContainerExec(w http.ResponseWriter, r *http.Request) {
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
	argv := dockerExecArgv(req.Command)
	if len(argv) == 0 {
		writeErr(w, http.StatusBadRequest, errors.New("请输入要执行的命令，例如 ls -la /"))
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var created struct {
		ID string `json:"Id"`
	}
	body := map[string]any{"AttachStdout": true, "AttachStderr": true, "Tty": false, "Cmd": argv}
	if err := dockerAPICall(conn, 15*time.Second, http.MethodPost, "/containers/"+dockerPathID(req.ID)+"/exec", nil, body, &created); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if created.ID == "" {
		writeErr(w, http.StatusBadRequest, errors.New("Docker 未返回 exec ID"))
		return
	}
	start := time.Now()
	outData, err := dockerRawCall(conn, 60*time.Second, http.MethodPost, "/exec/"+dockerPathID(created.ID)+"/start", nil,
		map[string]any{"Detach": false, "Tty": false})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	output := demuxDockerStream(outData, false)
	var insp struct {
		ExitCode int  `json:"ExitCode"`
		Running  bool `json:"Running"`
	}
	_ = dockerAPICall(conn, 10*time.Second, http.MethodGet, "/exec/"+dockerPathID(created.ID)+"/json", nil, nil, &insp)
	writeJSON(w, http.StatusOK, map[string]any{
		"output":     output,
		"exitCode":   insp.ExitCode,
		"running":    insp.Running,
		"durationMs": time.Since(start).Milliseconds(),
	})
}

var dockerNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)
var dockerHostnameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]{0,252}$`)

// parseDockerRestartPolicy 解析 no / always / unless-stopped / on-failure[:N]。
func parseDockerRestartPolicy(s string) (name string, maxRetry int, err error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || s == "no" || s == "false" {
		return "no", 0, nil
	}
	retries := 0
	name = s
	if i := strings.Index(s, ":"); i >= 0 {
		name = s[:i]
		r := strings.TrimSpace(s[i+1:])
		n, aerr := strconv.Atoi(r)
		if aerr != nil || n < 0 || n > 1000 {
			return "", 0, fmt.Errorf("重启次数无效：%q", r)
		}
		retries = n
	}
	switch name {
	case "always", "unless-stopped":
		return name, 0, nil
	case "on-failure":
		return name, retries, nil
	default:
		return "", 0, fmt.Errorf("不支持的重启策略：%s（可选 no / always / unless-stopped / on-failure[:次数]）", s)
	}
}

// parsePortSpec 解析 "8080:80" / "127.0.0.1:8080:80/udp" 形式的端口映射。
func parsePortSpec(spec string) (containerPort string, binding dockerPortBinding, err error) {
	s := strings.TrimSpace(spec)
	if s == "" {
		return "", binding, errors.New("端口映射不能为空")
	}
	proto := "tcp"
	if i := strings.LastIndex(s, "/"); i >= 0 {
		proto = strings.ToLower(strings.TrimSpace(s[i+1:]))
		s = s[:i]
	}
	if proto != "tcp" && proto != "udp" && proto != "sctp" {
		return "", binding, fmt.Errorf("端口协议不支持：%s", proto)
	}
	parts := strings.Split(s, ":")
	var hostIP, hostPort, containerPortStr string
	switch len(parts) {
	case 2:
		hostPort, containerPortStr = parts[0], parts[1]
	case 3:
		hostIP, hostPort, containerPortStr = parts[0], parts[1], parts[2]
	default:
		return "", binding, fmt.Errorf("端口映射格式应为 宿主端口:容器端口 或 IP:宿主端口:容器端口：%q", spec)
	}
	cp, err := strconv.Atoi(strings.TrimSpace(containerPortStr))
	if err != nil || cp < 1 || cp > 65535 {
		return "", binding, fmt.Errorf("容器端口无效：%q", containerPortStr)
	}
	if hostPort == "" {
		// 只写 ":80" 表示随机宿主端口
	} else {
		hp, err := strconv.Atoi(strings.TrimSpace(hostPort))
		if err != nil || hp < 1 || hp > 65535 {
			return "", binding, fmt.Errorf("宿主端口无效：%q", hostPort)
		}
	}
	return fmt.Sprintf("%d/%s", cp, proto), dockerPortBinding{HostIP: strings.TrimSpace(hostIP), HostPort: strings.TrimSpace(hostPort)}, nil
}

func handleDockerContainerRun(w http.ResponseWriter, r *http.Request) {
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
		writeErr(w, http.StatusBadRequest, errors.New("请填写镜像，例如 nginx:latest"))
		return
	}
	name := strings.TrimSpace(req.Name)
	if name != "" && !dockerNameRe.MatchString(name) {
		writeErr(w, http.StatusBadRequest, errors.New("容器名称只能包含字母、数字、下划线、点和连字符，且以字母或数字开头"))
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}

	env := make([]string, 0, len(req.Env))
	for _, e := range req.Env {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		if !strings.Contains(e, "=") {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("环境变量格式应为 KEY=VALUE：%q", e))
			return
		}
		env = append(env, e)
	}
	exposed := map[string]struct{}{}
	bindings := map[string][]dockerPortBinding{}
	for _, spec := range req.Ports {
		if strings.TrimSpace(spec) == "" {
			continue
		}
		cp, b, err := parsePortSpec(spec)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		exposed[cp] = struct{}{}
		bindings[cp] = append(bindings[cp], b)
	}
	hostCfg := map[string]any{}
	payload := map[string]any{"Image": image}
	if cmd := strings.TrimSpace(req.Command); cmd != "" {
		payload["Cmd"] = splitCommand(cmd)
	}
	if len(env) > 0 {
		payload["Env"] = env
	}
	if len(exposed) > 0 {
		payload["ExposedPorts"] = exposed
		hostCfg["PortBindings"] = bindings
	}
	// 数据卷挂载：宿主路径或卷名:容器路径[:ro|rw]
	binds := make([]string, 0, len(req.Binds))
	for _, b := range req.Binds {
		b = strings.TrimSpace(b)
		if b == "" {
			continue
		}
		if len(b) > 4096 || strings.ContainsAny(b, "\r\n\x00") || strings.Count(b, ":") < 1 || strings.HasPrefix(b, ":") {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("挂载格式应为 源:容器路径[:ro|rw]，例如 mysql-data:/var/lib/mysql：%q", b))
			return
		}
		binds = append(binds, b)
	}
	if len(binds) > 0 {
		hostCfg["Binds"] = binds
	}
	// 网络：内置名或自定义网络名
	networkMode := strings.TrimSpace(req.NetworkMode)
	if networkMode != "" {
		if len(networkMode) > 128 || strings.ContainsAny(networkMode, " \t\r\n\x00") {
			writeErr(w, http.StatusBadRequest, errors.New("网络名称无效"))
			return
		}
		hostCfg["NetworkMode"] = networkMode
		builtinNet := networkMode == "bridge" || networkMode == "default" || networkMode == "host" || networkMode == "none" || strings.HasPrefix(networkMode, "container:")
		if !builtinNet {
			payload["NetworkingConfig"] = map[string]any{
				"EndpointsConfig": map[string]any{networkMode: map[string]any{}},
			}
		}
	}
	// 重启策略
	if rp := strings.TrimSpace(req.RestartPolicy); rp != "" {
		name, maxRetry, err := parseDockerRestartPolicy(rp)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		policy := map[string]any{"Name": name}
		if maxRetry > 0 {
			policy["MaximumRetryCount"] = maxRetry
		}
		hostCfg["RestartPolicy"] = policy
	}
	if req.Privileged {
		hostCfg["Privileged"] = true
	}
	if req.ReadOnlyRootfs {
		hostCfg["ReadonlyRootfs"] = true
	}
	if req.AutoRemove {
		hostCfg["AutoRemove"] = true
	}
	if req.Init {
		hostCfg["Init"] = true
	}
	if req.MemoryMB < 0 {
		writeErr(w, http.StatusBadRequest, errors.New("内存限制不能为负数"))
		return
	}
	if req.MemoryMB > 0 {
		if req.MemoryMB < 6 {
			writeErr(w, http.StatusBadRequest, errors.New("内存限制至少 6 MB"))
			return
		}
		hostCfg["Memory"] = req.MemoryMB * 1024 * 1024
	}
	if req.CPUs < 0 || req.CPUs > 1024 {
		writeErr(w, http.StatusBadRequest, errors.New("CPU 核数应在 0–1024 之间（0 表示不限制）"))
		return
	}
	if req.CPUs > 0 {
		hostCfg["NanoCpus"] = int64(req.CPUs * 1e9)
	}
	if u := strings.TrimSpace(req.RunUser); u != "" {
		if len(u) > 64 || strings.ContainsAny(u, " \t\r\n\x00") {
			writeErr(w, http.StatusBadRequest, errors.New("运行用户格式无效（例如 root、1000 或 1000:1000）"))
			return
		}
		payload["User"] = u
	}
	if wd := strings.TrimSpace(req.WorkingDir); wd != "" {
		if !strings.HasPrefix(wd, "/") || len(wd) > 1024 || strings.ContainsAny(wd, "\r\n\x00") {
			writeErr(w, http.StatusBadRequest, errors.New("工作目录必须是容器内的绝对路径，例如 /app"))
			return
		}
		payload["WorkingDir"] = wd
	}
	if hn := strings.TrimSpace(req.Hostname); hn != "" {
		if !dockerHostnameRe.MatchString(hn) {
			writeErr(w, http.StatusBadRequest, errors.New("主机名只能包含字母、数字和连字符，且以字母或数字开头（最长 253）"))
			return
		}
		payload["Hostname"] = hn
	}
	labelMap := map[string]string{}
	for _, l := range req.Labels {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		i := strings.Index(l, "=")
		if i <= 0 {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("标签格式应为 KEY=VALUE：%q", l))
			return
		}
		labelMap[l[:i]] = l[i+1:]
	}
	if len(labelMap) > 0 {
		payload["Labels"] = labelMap
	}
	if req.Tty {
		payload["Tty"] = true
		payload["OpenStdin"] = true
	}
	if len(hostCfg) > 0 {
		payload["HostConfig"] = hostCfg
	}
	q := url.Values{}
	if name != "" {
		q.Set("name", name)
	}
	var created struct {
		ID       string   `json:"Id"`
		Warnings []string `json:"Warnings"`
	}
	if err := dockerAPICall(conn, 30*time.Second, http.MethodPost, "/containers/create", q, payload, &created); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("创建容器失败：%w", err))
		return
	}
	autoStart := true
	if req.AutoStart != nil {
		autoStart = *req.AutoStart
	}
	started := false
	if autoStart {
		if err := dockerAPICall(conn, 30*time.Second, http.MethodPost, "/containers/"+dockerPathID(created.ID)+"/start", nil, nil, nil); err != nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": false, "id": created.ID, "name": name, "started": false,
				"error": "容器已创建，但启动失败：" + err.Error(),
			})
			return
		}
		started = true
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "id": created.ID, "name": name, "started": started, "warnings": created.Warnings,
	})
}

// ---------- 镜像 ----------

type dockerImageRaw struct {
	ID          string            `json:"Id"`
	RepoTags    []string          `json:"RepoTags"`
	RepoDigests []string          `json:"RepoDigests"`
	Created     int64             `json:"Created"`
	Size        int64             `json:"Size"`
	SharedSize  int64             `json:"SharedSize"`
	Containers  int64             `json:"Containers"`
	Labels      map[string]string `json:"Labels"`
}

type dockerImageView struct {
	ID         string   `json:"id"`
	ShortID    string   `json:"shortId"`
	Tags       []string `json:"tags"`
	Digests    []string `json:"digests"`
	Created    int64    `json:"created"`
	Size       int64    `json:"size"`
	Containers int64    `json:"containers"`
}

func handleDockerImages(w http.ResponseWriter, r *http.Request) {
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
	var raw []dockerImageRaw
	if err := dockerAPICall(conn, 20*time.Second, http.MethodGet, "/images/json", nil, nil, &raw); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	out := make([]dockerImageView, 0, len(raw))
	for _, im := range raw {
		tags := make([]string, 0, len(im.RepoTags))
		for _, t := range im.RepoTags {
			if t == "<none>:<none>" || t == "" {
				continue
			}
			tags = append(tags, t)
		}
		digests := make([]string, 0, len(im.RepoDigests))
		for _, d := range im.RepoDigests {
			if strings.Contains(d, "<none>") || d == "" {
				continue
			}
			digests = append(digests, d)
		}
		out = append(out, dockerImageView{
			ID: im.ID, ShortID: shortID(im.ID), Tags: tags, Digests: digests,
			Created: im.Created, Size: im.Size, Containers: im.Containers,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Created > out[j].Created })
	writeJSON(w, http.StatusOK, map[string]any{"images": out})
}

// splitImageRef 把 "nginx:1.25" / "registry:5000/team/app" 拆成 fromImage + tag。
func splitImageRef(ref string) (fromImage, tag string) {
	ref = strings.TrimSpace(ref)
	if strings.Contains(ref, "@") {
		return ref, ""
	}
	lastSlash := strings.LastIndex(ref, "/")
	lastColon := strings.LastIndex(ref, ":")
	if lastColon > lastSlash {
		return ref[:lastColon], ref[lastColon+1:]
	}
	return ref, "latest"
}

func handleDockerImagePull(w http.ResponseWriter, r *http.Request) {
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
	data, err := dockerRawCall(conn, 10*time.Minute, http.MethodPost, "/images/create", q, nil)
	if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("拉取镜像失败：%w", err))
		return
	}
	lastStatus := ""
	for _, line := range bytes.Split(data, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var ev struct {
			Status      string `json:"status"`
			Error       string `json:"error"`
			ErrorDetail struct {
				Message string `json:"message"`
			} `json:"errorDetail"`
		}
		if json.Unmarshal(line, &ev) != nil {
			continue
		}
		if ev.ErrorDetail.Message != "" {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("拉取镜像失败：%s", ev.ErrorDetail.Message))
			return
		}
		if ev.Error != "" {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("拉取镜像失败：%s", ev.Error))
			return
		}
		if ev.Status != "" {
			lastStatus = ev.Status
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "image": image, "status": lastStatus})
}

func handleDockerImageRemove(w http.ResponseWriter, r *http.Request) {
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
	q := url.Values{}
	if req.Force {
		q.Set("force", "1")
	}
	data, err := dockerRawCall(conn, 40*time.Second, http.MethodDelete, "/images/"+dockerPathID(req.ID), q, nil)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var items []map[string]any
	_ = json.Unmarshal(data, &items)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": len(items)})
}

func handleDockerImagePrune(w http.ResponseWriter, r *http.Request) {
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
	var out struct {
		ImagesDeleted  []map[string]any `json:"ImagesDeleted"`
		SpaceReclaimed int64            `json:"SpaceReclaimed"`
	}
	if err := dockerAPICall(conn, 60*time.Second, http.MethodPost, "/images/prune", nil, nil, &out); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted": len(out.ImagesDeleted), "spaceReclaimed": out.SpaceReclaimed})
}

// ---------- 数据卷 ----------

func handleDockerVolumes(w http.ResponseWriter, r *http.Request) {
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
	var raw struct {
		Volumes []struct {
			Name       string            `json:"Name"`
			Driver     string            `json:"Driver"`
			Mountpoint string            `json:"Mountpoint"`
			CreatedAt  string            `json:"CreatedAt"`
			Scope      string            `json:"Scope"`
			Labels     map[string]string `json:"Labels"`
			UsageData  *struct {
				Size  int64 `json:"Size"`
				Count int64 `json:"RefCount"`
			} `json:"UsageData"`
		} `json:"Volumes"`
	}
	if err := dockerAPICall(conn, 15*time.Second, http.MethodGet, "/volumes", nil, nil, &raw); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	type volView struct {
		Name       string `json:"name"`
		Driver     string `json:"driver"`
		Mountpoint string `json:"mountpoint"`
		CreatedAt  string `json:"createdAt"`
		Scope      string `json:"scope"`
		Size       int64  `json:"size"`
		InUse      int64  `json:"inUse"`
	}
	out := make([]volView, 0, len(raw.Volumes))
	for _, v := range raw.Volumes {
		vw := volView{Name: v.Name, Driver: v.Driver, Mountpoint: v.Mountpoint, CreatedAt: v.CreatedAt, Scope: v.Scope}
		if v.UsageData != nil {
			vw.Size = v.UsageData.Size
			vw.InUse = v.UsageData.Count
		}
		out = append(out, vw)
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	writeJSON(w, http.StatusOK, map[string]any{"volumes": out})
}

func handleDockerVolumeCreate(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req dockerReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if !dockerNameRe.MatchString(name) {
		writeErr(w, http.StatusBadRequest, errors.New("卷名只能包含字母、数字、下划线、点和连字符，且以字母或数字开头"))
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	body := map[string]any{"Name": name}
	if d := strings.TrimSpace(req.Driver); d != "" {
		body["Driver"] = d
	}
	var out map[string]any
	if err := dockerAPICall(conn, 15*time.Second, http.MethodPost, "/volumes/create", nil, body, &out); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "volume": out})
}

func handleDockerVolumeRemove(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req dockerReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少卷名"))
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	q := url.Values{}
	if req.Force {
		q.Set("force", "1")
	}
	if err := dockerAPICall(conn, 20*time.Second, http.MethodDelete, "/volumes/"+dockerPathID(name), q, nil, nil); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- 网络 ----------

func handleDockerNetworks(w http.ResponseWriter, r *http.Request) {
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
	var raw []struct {
		Name       string `json:"Name"`
		ID         string `json:"Id"`
		Created    string `json:"Created"`
		Scope      string `json:"Scope"`
		Driver     string `json:"Driver"`
		EnableIPv6 bool   `json:"EnableIPv6"`
		Internal   bool   `json:"Internal"`
		Containers map[string]struct {
			Name string `json:"Name"`
		} `json:"Containers"`
		Labels map[string]string `json:"Labels"`
	}
	if err := dockerAPICall(conn, 15*time.Second, http.MethodGet, "/networks", nil, nil, &raw); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	type netView struct {
		ID         string   `json:"id"`
		Name       string   `json:"name"`
		Driver     string   `json:"driver"`
		Scope      string   `json:"scope"`
		Created    string   `json:"created"`
		Internal   bool     `json:"internal"`
		Containers []string `json:"containers"`
		Builtin    bool     `json:"builtin"`
	}
	out := make([]netView, 0, len(raw))
	for _, n := range raw {
		names := make([]string, 0, len(n.Containers))
		for _, c := range n.Containers {
			names = append(names, c.Name)
		}
		sort.Strings(names)
		builtin := n.Name == "bridge" || n.Name == "host" || n.Name == "none"
		out = append(out, netView{
			ID: n.ID, Name: n.Name, Driver: n.Driver, Scope: n.Scope, Created: n.Created,
			Internal: n.Internal, Containers: names, Builtin: builtin,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Builtin != out[j].Builtin {
			return out[i].Builtin
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	writeJSON(w, http.StatusOK, map[string]any{"networks": out})
}

func handleDockerNetworkCreate(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req dockerReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	name := strings.TrimSpace(req.Name)
	if !dockerNameRe.MatchString(name) {
		writeErr(w, http.StatusBadRequest, errors.New("网络名称只能包含字母、数字、下划线、点和连字符，且以字母或数字开头"))
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	driver := defaultStr(req.Driver, "bridge")
	var out struct {
		ID      string `json:"Id"`
		Warning string `json:"Warning"`
	}
	body := map[string]any{"Name": name, "Driver": driver, "CheckDuplicate": true}
	if err := dockerAPICall(conn, 15*time.Second, http.MethodPost, "/networks/create", nil, body, &out); err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("创建网络失败：%w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "id": out.ID, "name": name, "warning": out.Warning})
}

func handleDockerNetworkRemove(w http.ResponseWriter, r *http.Request) {
	if !methodOnly(w, r, http.MethodPost) {
		return
	}
	var req dockerReq
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if strings.TrimSpace(req.ID) == "" {
		writeErr(w, http.StatusBadRequest, errors.New("缺少网络 ID"))
		return
	}
	conn, err := req.resolveConn()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if err := dockerAPICall(conn, 20*time.Second, http.MethodDelete, "/networks/"+dockerPathID(req.ID), nil, nil, nil); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
