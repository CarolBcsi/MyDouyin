package companiond

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"douyin/internal/hub"
	"douyin/internal/plugin"
)

const maxPluginBundleBytes = 8 << 20 // 8 MiB

// PluginView is one plugin summary entry returned by GET /admin/api/plugins.
type PluginView struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Label        string   `json:"label"`
	Version      string   `json:"version"`
	Group        string   `json:"group"`
	AccentColor  string   `json:"accentColor"`
	Builtin      bool     `json:"builtin"`
	Capabilities []string `json:"capabilities"`
	Configurable bool     `json:"configurable"` // has settings GET /admin/api/plugins/{id}/settings shows
}

func toPluginView(m plugin.Manifest) PluginView {
	caps := slices.Clone(m.Capabilities)
	if caps == nil {
		caps = []string{}
	}
	name := strings.TrimSpace(m.Name)
	label := strings.TrimSpace(m.Label)
	if name == "" {
		name = label
	}
	if label == "" {
		label = name
	}
	return PluginView{
		ID:           m.ID,
		Name:         name,
		Label:        label,
		Version:      m.Version,
		Group:        m.EffectiveGroup(),
		AccentColor:  m.EffectiveAccent(),
		Builtin:      m.Builtin,
		Capabilities: caps,
		Configurable: pluginConfigurable(m),
	}
}

func (s *Server) handleListPlugins(w http.ResponseWriter, _ *http.Request) {
	var list []PluginView
	if s.plugins != nil {
		for _, m := range s.plugins.Manifests() {
			list = append(list, toPluginView(m))
		}
	}
	if list == nil {
		list = []PluginView{}
	}
	writeAdminJSON(w, http.StatusOK, map[string]any{"plugins": list})
}

func (s *Server) handleInstallPlugin(w http.ResponseWriter, r *http.Request) {
	if s.plugins == nil {
		writeAdminError(w, http.StatusServiceUnavailable, "插件注册表未就绪")
		return
	}
	if r.Body == nil {
		writeAdminError(w, http.StatusBadRequest, "缺少请求内容")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxPluginBundleBytes))
	if err != nil {
		writeAdminError(w, http.StatusBadRequest, "读取插件包失败："+err.Error())
		return
	}
	var bundle plugin.Bundle
	if rawURL := extractPluginInstallURL(raw); rawURL != "" {
		bundle, err = plugin.PullBundleFromURL(r.Context(), s.httpClient, rawURL)
		if err != nil {
			writeAdminError(w, http.StatusBadGateway, "下载或解析插件包失败："+err.Error())
			return
		}
	} else {
		bundle, err = decodeAdminPluginBundle(raw)
		if err != nil {
			writeAdminError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	m, err := s.plugins.Install(bundle)
	if err != nil {
		writeAdminError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.syncPluginSources()
	writeAdminJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"plugin": toPluginView(m),
	})
}

func extractPluginInstallURL(raw []byte) string {
	var body struct {
		URL          string          `json:"url"`
		ManifestJSON json.RawMessage `json:"manifestJson"`
		Manifest     json.RawMessage `json:"manifest"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return ""
	}
	if len(bytes.TrimSpace(body.ManifestJSON)) > 0 || len(bytes.TrimSpace(body.Manifest)) > 0 {
		return ""
	}
	return strings.TrimSpace(body.URL)
}

func (s *Server) handleDeletePlugin(w http.ResponseWriter, r *http.Request) {
	if s.plugins == nil {
		writeAdminError(w, http.StatusServiceUnavailable, "插件注册表未就绪")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeAdminError(w, http.StatusBadRequest, "缺少插件 ID")
		return
	}
	m, ok := s.plugins.Manifest(id)
	if !ok {
		writeAdminError(w, http.StatusNotFound, "未知插件："+id)
		return
	}
	if m.Builtin {
		writeAdminError(w, http.StatusBadRequest, "内置插件不可删除")
		return
	}
	if err := s.plugins.Remove(id); err != nil {
		writeAdminError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, stillExists := s.plugins.Manifest(id); !stillExists {
		hub.UnregisterSource(hub.Source(id))
	} else {
		s.syncPluginSources()
	}
	writeAdminJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleVerifyPlugin(w http.ResponseWriter, r *http.Request) {
	if s.plugins == nil {
		writeAdminError(w, http.StatusServiceUnavailable, "插件注册表未就绪")
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeAdminError(w, http.StatusBadRequest, "缺少插件 ID")
		return
	}
	probeNetwork := r.URL.Query().Get("probeNetwork") == "true"
	var body struct {
		ProbeNetwork *bool `json:"probeNetwork"`
	}
	if err := decodeAdminJSONOptional(r, &body); err != nil {
		writeAdminError(w, http.StatusBadRequest, "请求格式错误："+err.Error())
		return
	}
	if body.ProbeNetwork != nil {
		probeNetwork = *body.ProbeNetwork
	}
	inst, err := s.plugins.Open(id)
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "未知插件："+id)
		return
	}
	rep := plugin.Verify(r.Context(), inst, probeNetwork)
	writeAdminJSON(w, http.StatusOK, rep)
}

func decodeAdminPluginBundle(raw []byte) (plugin.Bundle, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return plugin.Bundle{}, errors.New("空插件包")
	}
	var b plugin.Bundle
	if err := json.Unmarshal(raw, &b); err == nil && len(bytes.TrimSpace(b.ManifestJSON)) > 0 && json.Valid(b.ManifestJSON) {
		return b, nil
	}
	var flex struct {
		ID           string                     `json:"id"`
		ManifestJSON json.RawMessage            `json:"manifestJson"`
		Manifest     json.RawMessage            `json:"manifest"`
		Files        map[string]json.RawMessage `json:"files"`
	}
	if err := json.Unmarshal(raw, &flex); err != nil {
		return plugin.Bundle{}, fmt.Errorf("插件包 JSON 格式错误：%w", err)
	}
	mraw := bytes.TrimSpace(flex.ManifestJSON)
	if len(mraw) == 0 {
		mraw = bytes.TrimSpace(flex.Manifest)
	}
	if len(mraw) == 0 {
		return plugin.Bundle{}, errors.New("缺少 manifestJson")
	}
	var manifestBytes []byte
	if mraw[0] == '{' {
		manifestBytes = mraw
	} else {
		var s string
		if err := json.Unmarshal(mraw, &s); err != nil {
			return plugin.Bundle{}, errors.New("manifestJson 格式无效")
		}
		trimmed := strings.TrimSpace(s)
		if strings.HasPrefix(trimmed, "{") {
			manifestBytes = []byte(trimmed)
		} else if dec, err := base64.StdEncoding.DecodeString(trimmed); err == nil && json.Valid(dec) {
			manifestBytes = dec
		} else {
			return plugin.Bundle{}, errors.New("manifestJson 不是合法的 JSON")
		}
	}
	files := make(map[string][]byte, len(flex.Files))
	for name, val := range flex.Files {
		var b64 []byte
		if json.Unmarshal(val, &b64) == nil {
			files[name] = b64
			continue
		}
		var s string
		if err := json.Unmarshal(val, &s); err != nil {
			return plugin.Bundle{}, fmt.Errorf("文件 %q 内容格式错误", name)
		}
		files[name] = []byte(s)
	}
	return plugin.Bundle{
		ID:           strings.TrimSpace(flex.ID),
		ManifestJSON: manifestBytes,
		Files:        files,
	}, nil
}
