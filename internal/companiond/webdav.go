package companiond

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	webdavSettingsName     = "mydouyin-settings.json"
	webdavTVBoxStateName   = "mydouyin-tvbox-state.json"
	webdavFQShelfName      = "mydouyin-fanqie-shelf.json"
	webdavFQSourcesName    = "mydouyin-fanqie-sources.json"
	webdavLiveFollowsName  = "mydouyin-live-follows.json"
	webdavXMSubsName       = "mydouyin-ximalaya-subs.json"
	webdavPluginsIndexName = "mydouyin-plugins-index.json"
	webdavProbeName        = "mydouyin-test.json"
	webdavTimeout          = 30 * time.Second
	webdavMaxFileBytes     = 8 << 20
	webdavPropfindBody     = `<?xml version="1.0" encoding="utf-8"?><d:propfind xmlns:d="DAV:"><d:prop><d:resourcetype/></d:prop></d:propfind>`
)

var errWebDAVNoBackup = errors.New("云端还没有备份，请先在一台设备上点击「上传到云端」")

// WebDAVConfig is persisted in <dataDir>/Douyin/webdav.json using the same
// schema as the desktop client.
type WebDAVConfig struct {
	URL      string `json:"url"`
	Dir      string `json:"dir,omitempty"`
	User     string `json:"user"`
	Password string `json:"password"`
}

// WebDAVConfigView is the public JSON view returned by GET/PUT /admin/api/webdav.
type WebDAVConfigView struct {
	URL         string `json:"url"`
	Dir         string `json:"dir"`
	User        string `json:"user"`
	PasswordSet bool   `json:"passwordSet"`
}

type webdavPatch struct {
	URL      *string `json:"url"`
	Dir      *string `json:"dir"`
	User     *string `json:"user"`
	Password *string `json:"password"`
}

func (s *Server) webdavConfigPath() string {
	return filepath.Join(s.douyinDir(), "webdav.json")
}

func (s *Server) loadWebDAVConfig() WebDAVConfig {
	var cfg WebDAVConfig
	if raw, err := os.ReadFile(s.webdavConfigPath()); err == nil {
		_ = json.Unmarshal(raw, &cfg)
	}
	return cfg
}

func (s *Server) saveWebDAVConfig(cfg WebDAVConfig) error {
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic0600(s.webdavConfigPath(), raw)
}

func webdavConfigView(cfg WebDAVConfig) WebDAVConfigView {
	return WebDAVConfigView{
		URL:         strings.TrimSpace(cfg.URL),
		Dir:         strings.TrimSpace(cfg.Dir),
		User:        strings.TrimSpace(cfg.User),
		PasswordSet: strings.TrimSpace(cfg.Password) != "",
	}
}

func applyWebDAVPatch(base WebDAVConfig, patch webdavPatch) (WebDAVConfig, error) {
	next := base
	if patch.URL != nil {
		next.URL = strings.TrimSpace(*patch.URL)
	}
	if patch.Dir != nil {
		next.Dir = strings.TrimSpace(*patch.Dir)
	}
	if patch.User != nil {
		next.User = strings.TrimSpace(*patch.User)
	}
	if patch.Password != nil {
		p := *patch.Password
		switch {
		case strings.TrimSpace(p) == clearSecretSentinel:
			next.Password = ""
		case p != "":
			next.Password = p
		}
	}
	if next.Dir != "" {
		if _, err := davDirSegments(next.Dir); err != nil {
			return WebDAVConfig{}, errBadInput(err.Error())
		}
	}
	if next.URL != "" {
		u, err := url.Parse(next.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return WebDAVConfig{}, errBadInput("WebDAV 地址必须以 http:// 或 https:// 开头")
		}
	}
	return next, nil
}

func (s *Server) handleGetWebDAV(w http.ResponseWriter, _ *http.Request) {
	writeAdminJSON(w, http.StatusOK, webdavConfigView(s.loadWebDAVConfig()))
}

func (s *Server) handlePutWebDAV(w http.ResponseWriter, r *http.Request) {
	var patch webdavPatch
	if err := decodeAdminJSON(r, &patch); err != nil {
		writeAdminError(w, http.StatusBadRequest, "WebDAV 配置格式错误："+err.Error())
		return
	}
	next, err := applyWebDAVPatch(s.loadWebDAVConfig(), patch)
	if err != nil {
		writeAdminErr(w, err)
		return
	}
	if err := s.saveWebDAVConfig(next); err != nil {
		writeAdminError(w, http.StatusInternalServerError, "保存 WebDAV 配置失败："+err.Error())
		return
	}
	writeAdminJSON(w, http.StatusOK, webdavConfigView(next))
}

func (s *Server) resolveWebDAVForRequest(r *http.Request) (WebDAVConfig, error) {
	cfg := s.loadWebDAVConfig()
	var patch webdavPatch
	if err := decodeAdminJSONOptional(r, &patch); err != nil {
		return WebDAVConfig{}, errBadInput("请求格式错误：" + err.Error())
	}
	if patch.URL != nil || patch.Dir != nil || patch.User != nil || patch.Password != nil {
		var err error
		cfg, err = applyWebDAVPatch(cfg, patch)
		if err != nil {
			return WebDAVConfig{}, err
		}
	}
	return cfg, nil
}

func (s *Server) handleWebDAVTest(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.resolveWebDAVForRequest(r)
	if err != nil {
		writeAdminErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), webdavTimeout)
	defer cancel()
	client := davClient{cfg: cfg, http: s.httpClient}
	if err := client.check(ctx); err != nil {
		writeAdminErr(w, err)
		return
	}
	writeAdminJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "WebDAV 连接正常",
	})
}

func (s *Server) handleWebDAVPush(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.resolveWebDAVForRequest(r)
	if err != nil {
		writeAdminErr(w, err)
		return
	}
	now := time.Now().UTC()
	settingsEnv, err := s.settingsEnvelopeJSON(now)
	if err != nil {
		writeAdminErr(w, err)
		return
	}
	tvState, err := s.tvboxStateBackupPayload()
	if err != nil {
		writeAdminErr(w, err)
		return
	}
	fqShelf, fqSources, err := s.fanqieBackupPayloads()
	if err != nil {
		writeAdminErr(w, err)
		return
	}
	liveFollows, err := s.liveFollowsBackupPayload()
	if err != nil {
		writeAdminErr(w, err)
		return
	}
	xmSubs, err := s.ximalayaBackupPayload()
	if err != nil {
		writeAdminErr(w, err)
		return
	}
	pluginIndex, pluginHists, pluginSess, err := s.pluginBackupPayloads()
	if err != nil {
		writeAdminErr(w, err)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), webdavTimeout)
	defer cancel()
	client := davClient{cfg: cfg, http: s.httpClient}
	dir, err := client.collection(ctx, true)
	if err != nil {
		writeAdminErr(w, err)
		return
	}

	var uploaded []string
	putFile := func(name string, data []byte) error {
		if len(data) == 0 {
			return nil
		}
		if err := client.put(ctx, dir.JoinPath(name), data); err != nil {
			return err
		}
		uploaded = append(uploaded, name)
		return nil
	}
	if err := putFile(webdavSettingsName, settingsEnv); err != nil {
		writeAdminErr(w, err)
		return
	}
	if err := putFile(webdavTVBoxStateName, tvState); err != nil {
		writeAdminErr(w, err)
		return
	}
	if err := putFile(webdavFQShelfName, fqShelf); err != nil {
		writeAdminErr(w, err)
		return
	}
	if err := putFile(webdavFQSourcesName, fqSources); err != nil {
		writeAdminErr(w, err)
		return
	}
	if err := putFile(webdavLiveFollowsName, liveFollows); err != nil {
		writeAdminErr(w, err)
		return
	}
	if err := putFile(webdavXMSubsName, xmSubs); err != nil {
		writeAdminErr(w, err)
		return
	}
	for _, id := range pluginIndex {
		if err := putFile("mydouyin-"+id+"-history.json", pluginHists[id]); err != nil {
			writeAdminErr(w, err)
			return
		}
		if err := putFile("mydouyin-"+id+"-session.json", pluginSess[id]); err != nil {
			writeAdminErr(w, err)
			return
		}
	}
	if len(pluginIndex) > 0 {
		if idxRaw, err := json.Marshal(pluginIndex); err == nil {
			if err := putFile(webdavPluginsIndexName, idxRaw); err != nil {
				writeAdminErr(w, err)
				return
			}
		}
	}

	writeAdminJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"files": uploaded,
	})
}

func (s *Server) handleWebDAVPull(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.resolveWebDAVForRequest(r)
	if err != nil {
		writeAdminErr(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), webdavTimeout)
	defer cancel()
	client := davClient{cfg: cfg, http: s.httpClient}
	dir, err := client.collection(ctx, false)
	if err != nil {
		writeAdminErr(w, err)
		return
	}

	settingsRaw, exists, err := client.getOptional(ctx, dir.JoinPath(webdavSettingsName), 2<<20)
	if err != nil {
		writeAdminErr(w, err)
		return
	}
	if !exists {
		writeAdminError(w, http.StatusNotFound, errWebDAVNoBackup.Error())
		return
	}
	env, err := parseSettingsEnvelope(settingsRaw)
	if err != nil {
		writeAdminError(w, http.StatusBadRequest, err.Error())
		return
	}

	ar := BackupArchive{
		Format:     env.Format,
		Version:    env.Version,
		ExportedAt: env.ExportedAt,
		Platform:   env.Platform,
		AppVersion: env.AppVersion,
		Settings:   env.Settings,
	}

	if b, ok, err := client.getOptional(ctx, dir.JoinPath(webdavTVBoxStateName), webdavMaxFileBytes); err != nil {
		writeAdminErr(w, err)
		return
	} else if ok {
		ar.TVBoxState = json.RawMessage(b)
	}
	if b, ok, err := client.getOptional(ctx, dir.JoinPath(webdavFQShelfName), webdavMaxFileBytes); err != nil {
		writeAdminErr(w, err)
		return
	} else if ok {
		ar.FanqieShelf = json.RawMessage(b)
	}
	if b, ok, err := client.getOptional(ctx, dir.JoinPath(webdavFQSourcesName), webdavMaxFileBytes); err != nil {
		writeAdminErr(w, err)
		return
	} else if ok {
		ar.FanqieSources = json.RawMessage(b)
	}
	if b, ok, err := client.getOptional(ctx, dir.JoinPath(webdavLiveFollowsName), webdavMaxFileBytes); err != nil {
		writeAdminErr(w, err)
		return
	} else if ok {
		ar.LiveFollows = json.RawMessage(b)
	}
	if b, ok, err := client.getOptional(ctx, dir.JoinPath(webdavXMSubsName), webdavMaxFileBytes); err != nil {
		writeAdminErr(w, err)
		return
	} else if ok {
		ar.XimalayaSubs = json.RawMessage(b)
	}

	pluginIDs := slices.Clone(s.knownPluginIDs())
	if idxRaw, ok, err := client.getOptional(ctx, dir.JoinPath(webdavPluginsIndexName), 64<<10); err != nil {
		writeAdminErr(w, err)
		return
	} else if ok {
		var remoteIDs []string
		if json.Unmarshal(idxRaw, &remoteIDs) == nil {
			for _, id := range remoteIDs {
				id = sanitizeBackupPluginID(id)
				if id != "" && !slices.Contains(pluginIDs, id) {
					pluginIDs = append(pluginIDs, id)
				}
			}
		}
	}
	slices.Sort(pluginIDs)
	for _, id := range pluginIDs {
		if hRaw, ok, err := client.getOptional(ctx, dir.JoinPath("mydouyin-"+id+"-history.json"), webdavMaxFileBytes); err != nil {
			writeAdminErr(w, err)
			return
		} else if ok {
			if ar.PluginHistories == nil {
				ar.PluginHistories = map[string]json.RawMessage{}
			}
			ar.PluginHistories[id] = json.RawMessage(hRaw)
		}
		if sRaw, ok, err := client.getOptional(ctx, dir.JoinPath("mydouyin-"+id+"-session.json"), 2<<20); err != nil {
			writeAdminErr(w, err)
			return
		} else if ok {
			if ar.PluginSessions == nil {
				ar.PluginSessions = map[string]json.RawMessage{}
			}
			ar.PluginSessions[id] = json.RawMessage(sRaw)
		}
	}

	s.importMu.Lock()
	restored, err := s.applyBackupArchive(ar)
	s.importMu.Unlock()
	if err != nil {
		writeAdminErr(w, err)
		return
	}
	writeAdminJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"restored":   restored,
		"exportedAt": env.ExportedAt,
		"platform":   env.Platform,
	})
}

func davDirSegments(dir string) ([]string, error) {
	var segs []string
	for _, s := range strings.FieldsFunc(strings.TrimSpace(dir), func(r rune) bool { return r == '/' || r == '\\' }) {
		switch s = strings.TrimSpace(s); s {
		case "", ".":
		case "..":
			return nil, errors.New("WebDAV 目录里不能包含 ..")
		default:
			segs = append(segs, s)
		}
	}
	return segs, nil
}

type davClient struct {
	cfg  WebDAVConfig
	http *http.Client
}

func (d davClient) folder() (*url.URL, []string, error) {
	raw := strings.TrimSpace(d.cfg.URL)
	if raw == "" {
		return nil, nil, errBadInput("请先填写 WebDAV 地址")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, nil, errBadInput("WebDAV 地址必须以 http:// 或 https:// 开头")
	}
	segs, err := davDirSegments(d.cfg.Dir)
	if err != nil {
		return nil, nil, errBadInput(err.Error())
	}
	if !strings.HasSuffix(u.EscapedPath(), "/") {
		u.Path += "/"
		if u.RawPath != "" {
			u.RawPath += "/"
		}
	}
	// Jianguoyun root /dav/ accepts directories only; default to /dav/MyDouyin/ matching PC desktop.
	if len(segs) == 0 && strings.EqualFold(u.Hostname(), "dav.jianguoyun.com") && u.EscapedPath() == "/dav/" {
		u.Path, u.RawPath = "/dav/MyDouyin/", ""
	}
	return u, segs, nil
}

func (d davClient) do(ctx context.Context, method string, u *url.URL, body []byte, header http.Header) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if d.cfg.User != "" || d.cfg.Password != "" {
		req.SetBasicAuth(d.cfg.User, d.cfg.Password)
	}
	client := d.http
	if client == nil {
		client = http.DefaultClient
	}
	if method != http.MethodGet {
		dav := *client
		dav.CheckRedirect = func(next *http.Request, via []*http.Request) error {
			from := via[0].URL
			if !strings.EqualFold(from.Host, next.URL.Host) || (from.Scheme != next.URL.Scheme && next.URL.Scheme != "https") {
				return errors.New("WebDAV 重定向到其他站点，请直接填写目标文件夹地址")
			}
			if len(via) >= 10 {
				return errors.New("WebDAV 重定向次数过多")
			}
			if next.Response.StatusCode == http.StatusSeeOther {
				return http.ErrUseLastResponse
			}
			next.Method = req.Method
			if next.Body == nil || next.Body == http.NoBody {
				next.Body, _ = req.GetBody()
				next.GetBody, next.ContentLength = req.GetBody, req.ContentLength
			}
			return nil
		}
		client = &dav
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连接 WebDAV 失败：%w", err)
	}
	return resp, nil
}

func davStatusError(op string, code int) error {
	switch code {
	case http.StatusUnauthorized:
		return errors.New("WebDAV 用户名或密码错误")
	case http.StatusForbidden:
		return errors.New("WebDAV 拒绝访问，请检查账号权限")
	case http.StatusConflict:
		return errors.New("WebDAV 上级目录不存在，请先在网盘创建")
	case http.StatusInsufficientStorage:
		return errors.New("WebDAV 空间不足")
	}
	return fmt.Errorf("WebDAV %s失败（HTTP %d）", op, code)
}

func (d davClient) probeFolder(ctx context.Context, dir *url.URL) (*url.URL, bool, error) {
	resp, err := d.do(ctx, "PROPFIND", dir, []byte(webdavPropfindBody), http.Header{
		"Depth":        {"0"},
		"Content-Type": {"application/xml; charset=utf-8"},
	})
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusMultiStatus:
		return resp.Request.URL, true, nil
	case http.StatusNotFound:
		return resp.Request.URL, false, nil
	case http.StatusOK:
		var dav struct {
			XMLName xml.Name `xml:"DAV: multistatus"`
		}
		if xml.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&dav) == nil {
			return resp.Request.URL, true, nil
		}
		return nil, false, errors.New("服务器未返回有效的 WebDAV 目录响应，请检查地址")
	default:
		return nil, false, davStatusError("连接", resp.StatusCode)
	}
}

func (d davClient) collection(ctx context.Context, create bool) (*url.URL, error) {
	dir, segs, err := d.folder()
	if err != nil {
		return nil, err
	}
	if dir, err = d.level(ctx, dir, create); err != nil {
		return nil, err
	}
	for _, seg := range segs {
		if dir, err = d.level(ctx, dir.JoinPath(seg+"/"), create); err != nil {
			return nil, err
		}
	}
	return dir, nil
}

func (d davClient) level(ctx context.Context, dir *url.URL, create bool) (*url.URL, error) {
	dir, exists, err := d.probeFolder(ctx, dir)
	if err != nil || exists {
		return dir, err
	}
	if !create {
		return nil, &apiError{status: http.StatusNotFound, msg: errWebDAVNoBackup.Error()}
	}
	resp, err := d.do(ctx, "MKCOL", dir, nil, nil)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusCreated:
		return resp.Request.URL, nil
	case http.StatusMethodNotAllowed:
		dir, exists, err = d.probeFolder(ctx, dir)
		if err != nil || exists {
			return dir, err
		}
	}
	return nil, davStatusError("创建目录", resp.StatusCode)
}

func (d davClient) put(ctx context.Context, u *url.URL, data []byte) error {
	resp, err := d.do(ctx, http.MethodPut, u, data, http.Header{"Content-Type": {"application/json"}})
	if err != nil {
		return err
	}
	resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated, http.StatusNoContent:
		return nil
	case http.StatusNotFound:
		return errors.New("该 WebDAV 文件夹无法写入文件，请填写子文件夹地址（如 …/MyDouyin/）")
	}
	return davStatusError("上传", resp.StatusCode)
}

func (d davClient) check(ctx context.Context) error {
	dir, err := d.collection(ctx, true)
	if err != nil {
		return err
	}
	probe := dir.JoinPath(webdavProbeName)
	if err := d.put(ctx, probe, []byte("{}")); err != nil {
		return err
	}
	if resp, err := d.do(ctx, http.MethodDelete, probe, nil, nil); err == nil {
		resp.Body.Close()
	}
	return nil
}

func (d davClient) getOptional(ctx context.Context, u *url.URL, maxBytes int64) ([]byte, bool, error) {
	resp, err := d.do(ctx, http.MethodGet, u, nil, nil)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, false, nil
	default:
		return nil, false, davStatusError("下载", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, false, fmt.Errorf("下载备份中断：%w", err)
	}
	if int64(len(b)) > maxBytes {
		return nil, false, fmt.Errorf("云端备份文件过大（超过 %d MiB）", maxBytes>>20)
	}
	return b, true, nil
}
