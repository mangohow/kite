package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"kite/internal/pluginpkg"
)

// signManifest 用站点市场私钥对 "<id>\n<version>\n<sha256>" 做 Ed25519 签名（base64）。
// 与 Kite 客户端「插件市场」的验签规则、cmd/kitesign、cmd/marketbuild 完全一致。
func (s *Server) signManifest(id, version, sha256hex string) string {
	payload := []byte(id + "\n" + version + "\n" + sha256hex)
	return base64.StdEncoding.EncodeToString(ed25519.Sign(s.priv, payload))
}

func manifestName(raw json.RawMessage, fallback string) string {
	var m struct {
		Name string `json:"name"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &m) == nil && strings.TrimSpace(m.Name) != "" {
		return strings.TrimSpace(m.Name)
	}
	return fallback
}

// PublicVersion 是插件市场公开的某个已通过审核版本信息。
type PublicVersion struct {
	Version     string `json:"version"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	Changelog   string `json:"changelog,omitempty"`
	PublishedAt int64  `json:"publishedAt"`
	Downloads   int64  `json:"downloads"`
	DownloadURL string `json:"downloadUrl"`
}

// PublicPlugin 是插件市场列表中的插件（以最新通过审核的版本为公开版本）。
type PublicPlugin struct {
	ID            string          `json:"id"`
	Name          string          `json:"name"`
	Version       string          `json:"version"`
	Description   string          `json:"description"`
	Author        string          `json:"author"`
	Homepage      string          `json:"homepage,omitempty"`
	Category      string          `json:"category"`
	Permissions   []string        `json:"permissions"`
	MinAppVersion string          `json:"minAppVersion,omitempty"`
	Size          int64           `json:"size"`
	SHA256        string          `json:"sha256"`
	Signature     string          `json:"-"`
	Downloads     int64           `json:"downloads"`
	PublishedAt   int64           `json:"publishedAt"`
	UpdatedAt     int64           `json:"updatedAt"`
	VersionCount  int             `json:"versionCount"`
	HasIcon       bool            `json:"hasIcon"`
	IconURL       string          `json:"iconUrl,omitempty"`
	DownloadURL   string          `json:"downloadUrl"`
	Versions      []PublicVersion `json:"versions"`
}

// approvedPublicPlugins 汇总所有至少有一个 approved 版本的插件；每个插件取语义化版本最高的已通过版本为最新。
func (s *Server) approvedPublicPlugins() ([]PublicPlugin, error) {
	rows, err := s.loadPluginRows(0)
	if err != nil {
		return nil, err
	}
	out := make([]PublicPlugin, 0, len(rows))
	for _, p := range rows {
		var approved []PluginVersion
		for _, v := range p.Versions {
			if v.Status == "approved" {
				approved = append(approved, v)
			}
		}
		if len(approved) == 0 {
			continue
		}
		sort.Slice(approved, func(i, j int) bool {
			return pluginVersionGreater(approved[i].Version, approved[j].Version)
		})
		latest := approved[0]
		author := strings.TrimSpace(latest.Author)
		if author == "" {
			author = p.OwnerName
		}
		desc := strings.TrimSpace(latest.Description)
		if desc == "" {
			desc = p.Description
		}
		homepage := strings.TrimSpace(latest.Homepage)
		if homepage == "" {
			homepage = p.Homepage
		}
		category := strings.TrimSpace(latest.Category)
		if category == "" {
			category = strings.TrimSpace(p.Category)
		}
		if category == "" {
			category = "other"
		}
		pp := PublicPlugin{
			ID: p.ID, Name: manifestName(latest.Manifest, p.Name), Version: latest.Version,
			Description: desc, Author: author, Homepage: homepage, Category: category,
			Permissions: append([]string{}, latest.Permissions...), MinAppVersion: latest.MinAppVersion,
			Size: latest.Size, SHA256: latest.SHA256, Signature: latest.Signature,
			PublishedAt: latest.ReviewedAt, UpdatedAt: latest.ReviewedAt, HasIcon: latest.HasIcon,
			DownloadURL: "/api/market/plugins/" + p.ID + "/download",
			IconURL:     "",
		}
		if pp.PublishedAt == 0 {
			pp.PublishedAt = latest.CreatedAt
			pp.UpdatedAt = latest.CreatedAt
		}
		if pp.HasIcon {
			pp.IconURL = "/api/market/plugins/" + p.ID + "/icon"
		}
		pp.Versions = make([]PublicVersion, 0, len(approved))
		for _, v := range approved {
			pp.Downloads += v.Downloads
			pubAt := v.ReviewedAt
			if pubAt == 0 {
				pubAt = v.CreatedAt
			}
			if pubAt > pp.UpdatedAt {
				pp.UpdatedAt = pubAt
			}
			pp.Versions = append(pp.Versions, PublicVersion{
				Version: v.Version, Size: v.Size, SHA256: v.SHA256, Changelog: v.Changelog,
				PublishedAt: pubAt, Downloads: v.Downloads,
				DownloadURL: "/api/market/plugins/" + p.ID + "/versions/" + v.Version + "/download",
			})
		}
		pp.VersionCount = len(pp.Versions)
		out = append(out, pp)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt > out[j].UpdatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// pluginVersionGreater 比较语义化版本（与 internal/pluginpkg.CompareVersions 一致，避免循环 import）。
func pluginVersionGreater(a, b string) bool {
	// 复用 pluginpkg 的比较规则：这里直接内联调用其公开函数。
	return pluginpkg.CompareVersions(a, b) > 0
}

// GET /api/market/plugins?q=
func (s *Server) handleMarketPlugins(w http.ResponseWriter, r *http.Request) {
	list, err := s.approvedPublicPlugins()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if q != "" {
		filtered := make([]PublicPlugin, 0, len(list))
		for _, p := range list {
			hay := strings.ToLower(p.ID + " " + p.Name + " " + p.Description + " " + p.Author + " " + strings.Join(p.Permissions, " ") + " " + p.Category)
			if strings.Contains(hay, q) {
				filtered = append(filtered, p)
			}
		}
		list = filtered
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": list, "total": len(list)})
}

// GET /api/market/plugins/{id}
func (s *Server) handleMarketPlugin(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	list, err := s.approvedPublicPlugins()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	for _, p := range list {
		if p.ID == id {
			writeJSON(w, http.StatusOK, map[string]any{"plugin": p})
			return
		}
	}
	writeErr(w, http.StatusNotFound, errors.New("插件不存在或尚未通过审核"))
}

func (s *Server) approvedVersionForPlugin(id string) (*PluginRow, *PluginVersion, error) {
	p, err := s.loadPluginByID(id)
	if err != nil || p == nil {
		return nil, nil, err
	}
	var best *PluginVersion
	for i := range p.Versions {
		v := &p.Versions[i]
		if v.Status != "approved" {
			continue
		}
		if best == nil || pluginpkg.CompareVersions(v.Version, best.Version) > 0 {
			best = v
		}
	}
	return p, best, nil
}

// GET /api/market/plugins/{id}/download → 下载最新已通过审核版本
func (s *Server) handleMarketPluginDownload(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, v, err := s.approvedVersionForPlugin(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if v == nil {
		writeErr(w, http.StatusNotFound, errors.New("插件不存在或尚未通过审核"))
		return
	}
	s.servePluginZip(w, r, filepath.Join(s.dataDir, "plugins", id, filepath.Base(v.StorageName)), id+"-"+v.Version+".zip", v.ID)
}

// GET /api/market/plugins/{id}/versions/{version}/download → 下载指定已通过审核版本（供 Kite 市场更新）
func (s *Server) handleMarketPluginVersionDownload(w http.ResponseWriter, r *http.Request) {
	id, version := r.PathValue("id"), r.PathValue("version")
	v, err := s.loadVersionByPluginVersion(id, version)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if v == nil || v.Status != "approved" {
		writeErr(w, http.StatusNotFound, errors.New("插件版本不存在或未通过审核"))
		return
	}
	s.servePluginZip(w, r, filepath.Join(s.dataDir, "plugins", id, filepath.Base(v.StorageName)), id+"-"+version+".zip", v.ID)
}

// GET /api/market/plugins/{id}/icon → 最新已通过审核版本的站点图标（仅位图；无图标返回 404）
func (s *Server) handleMarketPluginIcon(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, v, err := s.approvedVersionForPlugin(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if v == nil || v.IconStorage == "" {
		writeErr(w, http.StatusNotFound, errors.New("该插件没有位图图标"))
		return
	}
	data, err := os.ReadFile(filepath.Join(s.dataDir, "icons", filepath.Base(v.IconStorage)))
	if err != nil {
		writeErr(w, http.StatusNotFound, errors.New("图标文件不存在"))
		return
	}
	w.Header().Set("Content-Type", v.IconMime)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}

// GET /api/market/registry.json → 可直接填入 Kite 客户端「插件市场」的签名 registry
func (s *Server) handleMarketRegistry(w http.ResponseWriter, r *http.Request) {
	list, err := s.approvedPublicPlugins()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	base := s.baseURL(r)
	entries := make([]map[string]any, 0, len(list))
	for _, p := range list {
		sig := p.Signature
		if sig == "" {
			sig = s.signManifest(p.ID, p.Version, p.SHA256)
		}
		perms := p.Permissions
		if perms == nil {
			perms = []string{}
		}
		e := map[string]any{
			"id": p.ID, "name": p.Name, "version": p.Version, "description": p.Description,
			"author": p.Author, "permissions": perms,
			"downloadUrl": base + "/api/market/plugins/" + p.ID + "/versions/" + p.Version + "/download",
			"sha256":      p.SHA256, "signature": sig,
		}
		if p.MinAppVersion != "" {
			e["minAppVersion"] = p.MinAppVersion
		}
		entries = append(entries, e)
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": entries})
}

// GET /api/market/public-key → 市场签名公钥与 registry 地址（填到 Kite 管理页即可使用官方市场）
func (s *Server) handleMarketPublicKey(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"algorithm":   "ed25519",
		"publicKey":   base64.StdEncoding.EncodeToString(s.pub),
		"registryUrl": s.baseURL(r) + "/api/market/registry.json",
	})
}
