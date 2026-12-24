package companiond

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"douyin/internal/comic"
	"douyin/internal/plugin"
)

const pluginActionTimeout = 45 * time.Second

// PluginSettingsView is a plugin's settings as the WebUI draws them. Neither
// part carries a stored password, key or cookie, only that there is one.
type PluginSettingsView struct {
	Message string                 `json:"message,omitempty"`
	Schema  *plugin.SettingsSchema `json:"schema,omitempty"` // plugins with the settings capability
	Comic   *ComicSourcesView      `json:"comic,omitempty"`  // plugins with the comic_sources one
}

type ComicSourcesView struct {
	Repos   []comic.RepoSubscription `json:"repos"`
	Sources []ComicSourceView        `json:"sources"`
}

type ComicSourceView struct {
	Key            string             `json:"key"`
	Name           string             `json:"name"`
	Version        string             `json:"version"`
	Enabled        bool               `json:"enabled"`
	SupportsLogin  bool               `json:"supportsLogin"`
	SupportsCookie bool               `json:"supportsCookie"`
	SignedIn       bool               `json:"signedIn"`
	Settings       []ComicSettingView `json:"settings"`
}

type ComicSettingView struct {
	comic.SettingField
	Value     any  `json:"value,omitempty"`
	Secret    bool `json:"secret,omitempty"`
	HasSecret bool `json:"hasSecret,omitempty"`
}

// PluginSettingsRequest is POST /admin/api/plugins/{id}/settings: an action of
// the plugin's settings schema with its payload, or with Comic set an
// operation of comicOps.
type PluginSettingsRequest struct {
	Action  string            `json:"action"`
	Payload map[string]string `json:"payload"`
	Comic   string            `json:"comic"`
}

func pluginConfigurable(m plugin.Manifest) bool {
	return m.HasCapability(plugin.CapSettings) || m.HasCapability(plugin.CapComicSources)
}

func (s *Server) handlePluginSettings(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), pluginActionTimeout)
	defer cancel()
	inst, err := s.plugins.Open(strings.TrimSpace(r.PathValue("id")))
	if err != nil {
		writeAdminError(w, http.StatusNotFound, "未知插件")
		return
	}
	var out PluginSettingsView
	if r.Method == http.MethodPost {
		var req PluginSettingsRequest
		if err = decodeAdminJSON(r, &req); err == nil {
			out, err = runPluginSetting(ctx, inst, req)
		}
	}
	if err == nil {
		err = fillPluginSettings(ctx, inst, &out)
	}
	if err != nil {
		writeAdminError(w, http.StatusBadRequest, plugin.ScrubSecrets(inst, err.Error()))
		return
	}
	writeAdminJSON(w, http.StatusOK, out)
}

func comicManager(inst plugin.Instance) *comic.Manager {
	if p, ok := inst.(comic.ManagerProvider); ok {
		return p.ComicManager()
	}
	return nil
}

func runPluginSetting(ctx context.Context, inst plugin.Instance, req PluginSettingsRequest) (PluginSettingsView, error) {
	if req.Comic != "" {
		op, mgr := comicOps[req.Comic], comicManager(inst)
		if op == nil || mgr == nil {
			return PluginSettingsView{}, errors.New("未知操作：" + req.Comic)
		}
		msg, err := op(ctx, mgr, req.Payload)
		return PluginSettingsView{Message: msg}, err
	}
	cfg, ok := inst.(plugin.Configurable)
	if !ok {
		return PluginSettingsView{}, plugin.ErrUnsupported
	}
	res, err := cfg.CallAction(ctx, strings.TrimSpace(req.Action), req.Payload)
	return PluginSettingsView{Message: res.Message, Schema: res.Schema}, err
}

func fillPluginSettings(ctx context.Context, inst plugin.Instance, out *PluginSettingsView) error {
	m := inst.Manifest()
	if cfg, ok := inst.(plugin.Configurable); ok && out.Schema == nil && m.HasCapability(plugin.CapSettings) {
		schema, err := cfg.SettingsSchema(ctx)
		if err != nil {
			return err
		}
		out.Schema = &schema
	}
	if mgr := comicManager(inst); mgr != nil && m.HasCapability(plugin.CapComicSources) {
		out.Comic = comicSourcesView(mgr)
	}
	if out.Schema == nil && out.Comic == nil {
		return errors.New("这个插件没有可以在这里改的设置")
	}
	return nil
}

var secretSetting = regexp.MustCompile(`(?i)pass|pwd|token|secret|cookie|api_?key|密码|密钥|口令`)

func comicSourcesView(mgr *comic.Manager) *ComicSourcesView {
	v := &ComicSourcesView{Repos: mgr.Repos(), Sources: []ComicSourceView{}}
	if v.Repos == nil {
		v.Repos = []comic.RepoSubscription{}
	}
	for _, src := range mgr.Sources() {
		sv := ComicSourceView{
			Key: src.Key, Name: firstNonEmpty(src.Name, src.Key), Version: src.Version, Enabled: src.Enabled,
			SupportsLogin: src.HasAccountLogin, SupportsCookie: src.HasCookieLogin || src.HasWebLogin, SignedIn: src.SignedIn,
			Settings: []ComicSettingView{},
		}
		for _, f := range src.SettingsSchema {
			if f.Type == "callback" { // it may ask through a dialog this page has not
				continue
			}
			val, set := src.Settings[f.Key]
			if !set {
				val = f.Default
			}
			fv := ComicSettingView{SettingField: f, Value: val}
			if f.Type == "input" && (secretSetting.MatchString(f.Key) || secretSetting.MatchString(f.Title)) {
				fv.Secret, fv.HasSecret = true, set && fmt.Sprint(val) != ""
				fv.Value, fv.Default = nil, nil
			}
			sv.Settings = append(sv.Settings, fv)
		}
		v.Sources = append(v.Sources, sv)
	}
	return v
}

type comicOp func(ctx context.Context, mgr *comic.Manager, in map[string]string) (string, error)

var comicOps = map[string]comicOp{
	"addRepo": func(ctx context.Context, mgr *comic.Manager, in map[string]string) (string, error) {
		sub, err := mgr.AddRepo(ctx, strings.TrimSpace(in["url"]))
		return fmt.Sprintf("已添加漫源仓库（发现 %d 个漫源）", len(sub.Sources)), err
	},
	"refreshRepo": func(ctx context.Context, mgr *comic.Manager, in map[string]string) (string, error) {
		sub, err := mgr.RefreshRepo(ctx, in["url"])
		return fmt.Sprintf("仓库已刷新（%d 个漫源）", len(sub.Sources)), err
	},
	"removeRepo": func(_ context.Context, mgr *comic.Manager, in map[string]string) (string, error) {
		return "已删除漫源仓库", mgr.RemoveRepo(in["url"])
	},
	"install": func(ctx context.Context, mgr *comic.Manager, in map[string]string) (string, error) {
		meta, err := mgr.InstallSourceFromURL(ctx, strings.TrimSpace(in["url"]), in["repoUrl"], false)
		return "已安装漫源：" + firstNonEmpty(meta.Name, meta.Key), err
	},
	"remove": func(_ context.Context, mgr *comic.Manager, in map[string]string) (string, error) {
		return "已卸载漫源", mgr.RemoveSource(in["key"])
	},
	"enable": func(_ context.Context, mgr *comic.Manager, in map[string]string) (string, error) {
		on := in["value"] == "true"
		msg := "已停用漫源"
		if on {
			msg = "已启用漫源"
		}
		return msg, mgr.SetSourceEnabled(in["key"], on)
	},
	"setting": func(_ context.Context, mgr *comic.Manager, in map[string]string) (string, error) {
		for _, src := range mgr.Sources() {
			if src.Key != in["key"] {
				continue
			}
			for _, f := range src.SettingsSchema {
				if f.Key != in["setting"] {
					continue
				}
				var val any = in["value"]
				if f.Type == "switch" {
					val = in["value"] == "true"
				}
				return "已保存漫源设置", mgr.SetSourceSetting(src.Key, f.Key, val)
			}
		}
		return "", errors.New("找不到这项漫源设置")
	},
	"login": func(ctx context.Context, mgr *comic.Manager, in map[string]string) (string, error) {
		return "已登录漫源", mgr.SourceLogin(ctx, in["key"], in["account"], in["password"])
	},
	"cookie": func(ctx context.Context, mgr *comic.Manager, in map[string]string) (string, error) {
		return "已导入 Cookie", mgr.SourceImportCookies(ctx, in["key"], in["cookie"])
	},
	"logout": func(ctx context.Context, mgr *comic.Manager, in map[string]string) (string, error) {
		return "已退出漫源账号", mgr.SourceLogout(ctx, in["key"])
	},
}
