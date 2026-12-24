package core

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/hub"
	"douyin/internal/plugin"
)

type fakeEmbyInstance struct {
	plugin.BaseInstance
	mu               sync.Mutex
	cdnBase          string
	configuredOrigs  map[string]bool
	signedIn         bool
	account          string
	schema           plugin.SettingsSchema
	actionErr        error
	lastActionID     string
	lastPayload      map[string]string
	lastPrefProvider string
	interactions     []struct {
		workID string
		action string
		on     bool
	}
	progressEvents []plugin.PlayProgressEvent
	progressCh     chan plugin.PlayProgressEvent
	detailCard     plugin.CatalogCard
	detailSocial   *plugin.NoteSocial
	episodes       []plugin.EpisodeItem
	resolved       plugin.ResolvedStream
}

func (f *fakeEmbyInstance) IsConfiguredOrigin(u *url.URL) bool {
	if u == nil {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	orig := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
	return f.configuredOrigs[orig]
}

func (f *fakeEmbyInstance) SettingsSchema(context.Context) (plugin.SettingsSchema, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.schema, nil
}

func (f *fakeEmbyInstance) CallAction(_ context.Context, actionID string, payload map[string]string) (plugin.ActionResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastActionID = actionID
	f.lastPayload = map[string]string{}
	for k, v := range payload {
		f.lastPayload[k] = v
	}
	if f.actionErr != nil {
		return plugin.ActionResult{}, f.actionErr
	}
	if actionID == "save_server" {
		f.signedIn = true
		f.account = "alice"
		return plugin.ActionResult{
			Message: "已连接 Home Emby",
			Reload:  true,
			Schema:  &f.schema,
		}, nil
	}
	return plugin.ActionResult{Message: "ok"}, nil
}

func (f *fakeEmbyInstance) AuthStatus(context.Context) (plugin.AuthInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return plugin.AuthInfo{SignedIn: f.signedIn, Nickname: f.account}, nil
}

func (f *fakeEmbyInstance) HomeFeed(context.Context, string) (plugin.HomeFeed, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return plugin.HomeFeed{
		Sections: []plugin.FeedSection{
			{
				ID:    "continue",
				Title: "继续观看",
				Cards: []plugin.CatalogCard{
					{
						ID:              "m1",
						Title:           "星际穿越",
						PosterURL:       "https://cdn.example/m1.jpg",
						PositionSec:     1200,
						DurationSec:     3600,
						ProgressPercent: 33.3,
					},
					{
						ID:              "m2",
						Title:           "盗梦空间",
						PosterURL:       "https://cdn.example/m2.jpg",
						ProgressPercent: 45.5,
					},
					{
						ID:        "m3",
						Title:     "信条",
						PosterURL: "https://cdn.example/m3.jpg",
						Watched:   true,
					},
				},
			},
		},
	}, nil
}

func (f *fakeEmbyInstance) Detail(_ context.Context, variantID string) (plugin.WorkDetail, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	card := f.detailCard
	if card.ID == "" {
		card.ID = variantID
	}
	return plugin.WorkDetail{
		Card:        card,
		Description: "Emby detail",
		Social:      f.detailSocial,
	}, nil
}

func (f *fakeEmbyInstance) AllEpisodes(context.Context, string) ([]plugin.EpisodeItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]plugin.EpisodeItem(nil), f.episodes...), nil
}

func (f *fakeEmbyInstance) ResolvePlayable(_ context.Context, _ string, preferredProviderID string) (plugin.ResolvedStream, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastPrefProvider = preferredProviderID
	return f.resolved, nil
}

func (f *fakeEmbyInstance) Interact(_ context.Context, workID, action string, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.interactions = append(f.interactions, struct {
		workID string
		action string
		on     bool
	}{workID: workID, action: action, on: on})
	return nil
}

func (f *fakeEmbyInstance) ReportPlayProgress(_ context.Context, ev plugin.PlayProgressEvent) error {
	f.mu.Lock()
	f.progressEvents = append(f.progressEvents, ev)
	ch := f.progressCh
	f.mu.Unlock()
	if ch != nil {
		select {
		case ch <- ev:
		default:
		}
	}
	return nil
}

func embyTestManifest() plugin.Manifest {
	return plugin.Manifest{
		ID:          "emby_test",
		Name:        "EmbyTest",
		Label:       "Emby 测试",
		Group:       plugin.GroupVODDrama,
		AccentColor: "#52B54B",
		Network: plugin.NetworkPolicy{
			ProxyPolicy:            "direct",
			AllowConfiguredOrigins: true,
		},
		Capabilities: []string{
			plugin.CapHome,
			plugin.CapCatalog,
			plugin.CapDetail,
			plugin.CapSearch,
			plugin.CapInteract,
			plugin.CapSettings,
			plugin.CapPlayProgress,
		},
		Channels: []plugin.ChannelSpec{
			{ID: "home", Title: "首页", Kind: "shelves"},
		},
	}
}

func registerFakeEmby(t *testing.T, c *Core, m plugin.Manifest, fake *fakeEmbyInstance) {
	t.Helper()
	t.Cleanup(func() { hub.UnregisterSource(hub.Source(m.ID)) })
	c.Plugins().RegisterCustom(m, func(m plugin.Manifest, _ plugin.RuntimeConfig, h *plugin.HistoryStore) (plugin.Instance, error) {
		fake.M = m
		fake.Hist = h
		return fake, nil
	})
}

func remoteJSON(t *testing.T, c *Core, method, path string, body any, withKey bool) (*http.Response, []byte) {
	t.Helper()
	u, err := url.Parse(c.Info().RemoteWebURL)
	if err != nil {
		t.Fatalf("parse remoteWebUrl: %v", err)
	}
	base := "http://" + u.Host
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, base+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	if withKey {
		req.Header.Set("X-Remote-Key", u.Query().Get("k"))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, data
}

func TestEmbyPluginSettingsEndpointsAndEvents(t *testing.T) {
	t.Parallel()
	c := startCore(t, Config{EnableRemoteWeb: true})
	fake := &fakeEmbyInstance{
		schema: plugin.SettingsSchema{
			Title:      "Emby 设置",
			Status:     "未连接",
			StatusTone: "warn",
			Sections: []plugin.SettingsSection{
				{
					ID:    "conn",
					Title: "服务器",
					Fields: []plugin.SettingField{
						{Key: "server_url", Kind: plugin.SettingKindText, Label: "地址", Value: "http://192.168.1.50:8096"},
						{Key: "password", Kind: plugin.SettingKindPassword, Label: "密码", Value: "must-be-scrubbed", HasSecret: false},
					},
				},
				{
					ID:     "empty_sec",
					Title:  "空分组",
					Fields: nil,
				},
			},
		},
	}
	registerFakeEmby(t, c, embyTestManifest(), fake)

	// 1. GET /api/v1/modes/{mode}/settings scrubs password Value and preserves HasSecret, and serializes empty slices as [].
	req, _ := http.NewRequest(http.MethodGet, c.Info().APIBaseURL+"/api/v1/modes/emby_test/settings", nil)
	req.Header.Set("Authorization", "Bearer "+c.Info().Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET settings status = %d body=%s", resp.StatusCode, raw)
	}
	if strings.Contains(string(raw), "must-be-scrubbed") {
		t.Fatalf("password leaked in settings JSON: %s", raw)
	}
	if strings.Contains(string(raw), `"fields":null`) || strings.Contains(string(raw), `"sections":null`) {
		t.Fatalf("empty slices serialized as null: %s", raw)
	}
	var got PluginSettingsWire
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal settings: %v", err)
	}
	if got.Title != "Emby 设置" || len(got.Sections) != 2 || len(got.Sections[0].Fields) != 2 {
		t.Fatalf("unexpected settings wire: %+v", got)
	}
	pwField := got.Sections[0].Fields[1]
	if pwField.Value != "" || !pwField.HasSecret {
		t.Fatalf("password field = %+v, want Value=\"\" HasSecret=true", pwField)
	}

	// 2. Non-configurable mode returns 501 unsupported.
	wantUnsupported(t, c, http.MethodGet, "/api/v1/modes/weread/settings", nil)
	wantUnsupported(t, c, http.MethodPost, "/api/v1/modes/weread/settings/action", PluginSettingActionRequest{ActionID: "save"})

	// 3. Auth reports CanImport=false when Capabilities excludes cookie_auth.
	var authResp struct {
		Modes map[Mode]AuthState `json:"modes"`
	}
	if st := call(t, c, http.MethodGet, "/api/v1/auth/status", nil, &authResp); st != http.StatusOK {
		t.Fatalf("auth status = %d", st)
	}
	if authResp.Modes["emby_test"].CanImport {
		t.Fatalf("emby_test CanImport = true, want false")
	}

	// 4. POST /api/v1/modes/{mode}/settings/action with Reload:true emits EvPluginSettingsUpdated and EvAuthUpdated.
	ws := dialWS(t, c, "/api/v1/events")
	var actionRes PluginSettingActionResultWire
	if st := call(t, c, http.MethodPost, "/api/v1/modes/emby_test/settings/action", PluginSettingActionRequest{
		ActionID: "save_server",
		Payload:  map[string]string{"server_url": "http://192.168.1.50:8096"},
	}, &actionRes); st != http.StatusOK {
		t.Fatalf("POST settings/action status = %d", st)
	}
	if !actionRes.Reload || actionRes.Message != "已连接 Home Emby" || actionRes.Schema == nil {
		t.Fatalf("action result = %+v", actionRes)
	}
	evSettings := readEvent(t, ws, EvPluginSettingsUpdated)
	if evSettings["mode"] != "emby_test" || evSettings["reload"] != true {
		t.Fatalf("EvPluginSettingsUpdated = %+v", evSettings)
	}
	evAuth := readEvent(t, ws, EvAuthUpdated)
	if evAuth["mode"] != "emby_test" || evAuth["signedIn"] != true || evAuth["account"] != "alice" {
		t.Fatalf("EvAuthUpdated = %+v", evAuth)
	}

	// 5. Detail with CapInteract and nil Social still sets CanCollect=true; Interact accepts "watched".
	fake.detailCard = plugin.CatalogCard{ID: "mv-1", Title: "Movie 1"}
	fake.detailSocial = nil
	var det Detail
	if st := call(t, c, http.MethodGet, "/api/v1/modes/emby_test/detail?id=mv-1", nil, &det); st != http.StatusOK {
		t.Fatalf("detail status = %d", st)
	}
	if !det.CanCollect || det.Collected {
		t.Fatalf("detail collect flags = %v/%v, want true/false", det.CanCollect, det.Collected)
	}
	var act PlayActions
	if st := call(t, c, http.MethodPost, "/api/v1/play/interact", Interaction{
		Source: "emby_test", ID: "mv-1", Action: plugin.InteractWatched, On: true,
	}, &act); st != http.StatusOK {
		t.Fatalf("interact watched status = %d", st)
	}
	fake.mu.Lock()
	gotInt := fake.interactions
	fake.mu.Unlock()
	if len(gotInt) != 1 || gotInt[0].workID != "mv-1" || gotInt[0].action != plugin.InteractWatched || !gotInt[0].on {
		t.Fatalf("interactions = %+v", gotInt)
	}
}

func TestPluginSettingsErrorScrubsSecretsFromResponseAndDiagnostics(t *testing.T) {
	t.Parallel()
	c := startCore(t, Config{})
	manifestJSON := []byte(`{
		"id": "secret_scrub_test",
		"name": "SecretScrub",
		"label": "脱敏测试",
		"entry": "index.js",
		"capabilities": ["settings"]
	}`)
	script := []byte(`
		const SECRET_VAL = "emby-super-secret-pass-98765";
		function settingsSchema() {
			host.secretSet("api_key", SECRET_VAL);
			return { title: "Secret Test", sections: [] };
		}
		function callAction(actionId) {
			host.secretSet("api_key", SECRET_VAL);
			throw new Error("login rejected for credential " + SECRET_VAL);
		}
		export default { settingsSchema, callAction };
	`)
	if _, err := c.Plugins().Install(plugin.Bundle{
		ID:           "secret_scrub_test",
		ManifestJSON: manifestJSON,
		Files:        map[string][]byte{"index.js": script},
	}); err != nil {
		t.Fatalf("install script plugin: %v", err)
	}
	t.Cleanup(func() { hub.UnregisterSource("secret_scrub_test") })

	var env struct {
		Error Error `json:"error"`
	}
	st := call(t, c, http.MethodPost, "/api/v1/modes/secret_scrub_test/settings/action", PluginSettingActionRequest{
		ActionID: "test_login",
	}, &env)
	if st < 400 {
		t.Fatalf("expected error status, got %d", st)
	}
	if strings.Contains(env.Error.Message, "emby-super-secret-pass-98765") {
		t.Fatalf("secret leaked in HTTP error: %q", env.Error.Message)
	}
	if !strings.Contains(env.Error.Message, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] in error message, got %q", env.Error.Message)
	}
	for _, ev := range c.recentDiagEvents() {
		if strings.Contains(ev.Summary, "emby-super-secret-pass-98765") {
			t.Fatalf("secret leaked in diagnostics event: %+v", ev)
		}
	}
}

func TestRemoteWebPluginSettingsAndAction(t *testing.T) {
	t.Parallel()
	c := startCore(t, Config{EnableRemoteWeb: true})
	fake := &fakeEmbyInstance{
		schema: plugin.SettingsSchema{
			Title:  "Emby 远程配置",
			Status: "等待配置",
			Sections: []plugin.SettingsSection{
				{
					ID:    "s1",
					Title: "连接",
					Fields: []plugin.SettingField{
						{Key: "server_url", Kind: plugin.SettingKindText, Label: "服务器", Value: "http://192.168.1.50:8096"},
						{Key: "save", Kind: plugin.SettingKindButton, Label: "保存", ActionID: "save_server", ButtonLabel: "连接并保存"},
					},
				},
			},
		},
	}
	registerFakeEmby(t, c, embyTestManifest(), fake)

	// Unauthenticated requests rejected with 403.
	resp, _ := remoteJSON(t, c, http.MethodGet, "/remote/api/plugin/settings?mode=emby_test", nil, false)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("unauth GET /remote/api/plugin/settings = %d, want 403", resp.StatusCode)
	}

	// Remote HTML page includes 插件设置 tab and endpoints.
	u, _ := url.Parse(c.Info().RemoteWebURL)
	htmlResp, err := http.Get(c.Info().RemoteWebURL)
	if err != nil {
		t.Fatal(err)
	}
	htmlBody, _ := io.ReadAll(htmlResp.Body)
	htmlResp.Body.Close()
	if htmlResp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d", u, htmlResp.StatusCode)
	}
	for _, want := range []string{`data-t="plugin"`, "插件设置", "/remote/api/modes", "plugin/settings", "plugin/action"} {
		if !strings.Contains(string(htmlBody), want) {
			t.Fatalf("remote.html missing %q", want)
		}
	}

	// GET /remote/api/plugin/settings returns wire schema.
	resp, data := remoteJSON(t, c, http.MethodGet, "/remote/api/plugin/settings?mode=emby_test", nil, true)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /remote/api/plugin/settings = %d %s", resp.StatusCode, data)
	}
	var wire PluginSettingsWire
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatalf("unmarshal remote settings: %v", err)
	}
	if wire.Title != "Emby 远程配置" || len(wire.Sections) != 1 {
		t.Fatalf("remote settings = %+v", wire)
	}

	// POST /remote/api/plugin/action emits EvPluginSettingsUpdated and EvToast on Reload:true.
	ws := dialWS(t, c, "/api/v1/events")
	resp, data = remoteJSON(t, c, http.MethodPost, "/remote/api/plugin/action", map[string]any{
		"mode":     "emby_test",
		"actionId": "save_server",
		"payload":  map[string]string{"server_url": "http://192.168.1.50:8096", "username": "alice"},
	}, true)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /remote/api/plugin/action = %d %s", resp.StatusCode, data)
	}
	evUpd := readEvent(t, ws, EvPluginSettingsUpdated)
	if evUpd["mode"] != "emby_test" || evUpd["reload"] != true {
		t.Fatalf("EvPluginSettingsUpdated = %+v", evUpd)
	}
	evToast := readEvent(t, ws, EvToast)
	if msg, _ := evToast["message"].(string); !strings.Contains(msg, "已连接 Home Emby") {
		t.Fatalf("EvToast = %+v", evToast)
	}
}

func TestImageConfiguredOriginZeroSSRF(t *testing.T) {
	t.Cleanup(func() {
		_ = imageProxy.Set("")
		closeIdleImageConnections()
	})
	c := startCore(t, Config{})

	unconfiguredLAN, unconfiguredHits := countingCDN(t, nil)
	var embyHits atomic.Int32
	embySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		embyHits.Add(1)
		switch r.URL.Path {
		case "/cover.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = io.WriteString(w, "\x89PNG\r\n\x1a\nemby-cover")
		case "/redir-metadata":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		case "/redir-unconfigured-lan":
			http.Redirect(w, r, unconfiguredLAN.URL+"/secret.png", http.StatusFound)
		case "/redir-self":
			http.Redirect(w, r, "/cover.png", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(embySrv.Close)

	var proxyHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = io.WriteString(w, "\x89PNG\r\n\x1a\nvia-proxy")
	}))
	t.Cleanup(proxySrv.Close)

	m := embyTestManifest()
	m.Network.ProxyPolicy = "proxy"
	embyU, _ := url.Parse(embySrv.URL)
	fake := &fakeEmbyInstance{
		configuredOrigs: map[string]bool{
			strings.ToLower(embyU.Scheme + "://" + embyU.Host):                                   true,
			"http://emby-external.example":                                                       true,
			"http://rebind-meta.example" + embySrv.URL[strings.LastIndexByte(embySrv.URL, ':'):]: true,
		},
	}
	registerFakeEmby(t, c, m, fake)
	// Ensure plugin instance is loaded so Registry.IsConfiguredOrigin queries fake.
	if _, err := c.Plugins().Open(m.ID); err != nil {
		t.Fatal(err)
	}

	var st Settings
	if code := call(t, c, http.MethodPut, "/api/v1/settings", map[string]any{"proxyUrl": proxySrv.URL}, &st); code != http.StatusOK {
		t.Fatalf("PUT settings proxyUrl: %d", code)
	}

	// 1. Configured LAN/loopback origin succeeds AND bypasses overseas proxy!
	code, body := imageStatus(t, c, Mode(m.ID), embySrv.URL+"/cover.png")
	if code != http.StatusOK || !strings.Contains(body, "emby-cover") {
		t.Fatalf("configured LAN cover: %d %q", code, body)
	}
	if proxyHits.Load() != 0 {
		t.Fatalf("LAN configured origin unexpectedly hit overseas proxy (%d times)", proxyHits.Load())
	}

	// 2. Redirect within same configured origin succeeds.
	code, body = imageStatus(t, c, Mode(m.ID), embySrv.URL+"/redir-self")
	if code != http.StatusOK || !strings.Contains(body, "emby-cover") {
		t.Fatalf("configured origin self-redirect: %d %q", code, body)
	}

	// 3. Unconfigured LAN host is blocked even for the same plugin.
	wantImageBlocked(t, c, Mode(m.ID), unconfiguredLAN.URL+"/secret.png")
	wantImageBlocked(t, c, Mode(m.ID), "http://192.168.1.99:8096/cover.png")
	wantImageBlocked(t, c, Mode(m.ID), "http://100.88.1.99:8096/cover.png")

	// 4. Redirects from configured origin to cloud metadata or unconfigured LAN are blocked.
	wantImageBlocked(t, c, Mode(m.ID), embySrv.URL+"/redir-metadata")
	wantImageBlocked(t, c, Mode(m.ID), embySrv.URL+"/redir-unconfigured-lan")
	if unconfiguredHits.Load() != 0 {
		t.Fatalf("unconfigured LAN server received %d hits", unconfiguredHits.Load())
	}

	// 5. Configured origin hostname that DNS-rebinds to cloud metadata is blocked at dial time.
	fakeImageDNS(t, "100.88.1.2", "169.254.169.254")
	rebindURL := "http://rebind-meta.example" + embySrv.URL[strings.LastIndexByte(embySrv.URL, ':'):] + "/cover.png"
	wantImageBlocked(t, c, Mode(m.ID), rebindURL)

	// 6. Configured external domain honors overseas proxy when ProxyPolicy == "proxy".
	swap(t, &imageLookup, func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
	})
	code, body = imageStatus(t, c, Mode(m.ID), "http://emby-external.example/cover.png")
	if code != http.StatusOK || !strings.Contains(body, "via-proxy") || proxyHits.Load() != 1 {
		t.Fatalf("external configured origin via proxy: %d %q proxyHits=%d", code, body, proxyHits.Load())
	}
}

func TestEmbySubtitlesAudioTracksResumeAndPlayProgressLifecycle(t *testing.T) {
	t.Parallel()
	var (
		subMu          sync.Mutex
		subAuthHeaders = map[string]string{}
		streamMu       sync.Mutex
		streamPaths    []string
	)
	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/video-zh.mp4", "/video-en.mp4":
			streamMu.Lock()
			streamPaths = append(streamPaths, r.URL.Path)
			streamMu.Unlock()
			http.ServeContent(w, r, "video.mp4", time.Time{}, strings.NewReader("FAKE-MP4-BYTES"))
		case "/subs/zh.ass":
			subMu.Lock()
			subAuthHeaders["ass"] = r.Header.Get("X-Emby-Token") + "|" + r.Header.Get("X-Sub-Extra")
			subMu.Unlock()
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = io.WriteString(w, "\uFEFF[Script Info]\r\nTitle: Demo\r\n\r\n[Events]\r\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\r\nDialogue: 0,0:00:01.25,0:00:04.50,Default,,0,0,0,,{\\an8\\pos(320,50)}你好，世界\\N第二行\\h结束\r\nDialogue: 0,1:02:03.05,1:02:05.00,Default,,0,0,0,,{\\i1}Comma, kept{\\i0}\r\n")
		case "/subs/en.srt":
			subMu.Lock()
			subAuthHeaders["srt"] = r.Header.Get("X-Emby-Token")
			subMu.Unlock()
			w.Header().Set("Content-Type", "application/x-subrip; charset=utf-8")
			_, _ = io.WriteString(w, "1\n00:00:01,000 --> 00:00:03,000\nHello world\n")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mediaSrv.Close)

	c := startCore(t, Config{})
	progCh := make(chan plugin.PlayProgressEvent, 16)
	fake := &fakeEmbyInstance{
		cdnBase:    mediaSrv.URL,
		progressCh: progCh,
		detailCard: plugin.CatalogCard{
			ID:          "series-1",
			Title:       "三体",
			PosterURL:   "https://cdn.example/santi.jpg",
			PositionSec: 0,
			DurationSec: 2700,
		},
		episodes: []plugin.EpisodeItem{
			{ID: "ep-1", Number: 1, Title: "第1集", Token: "tok-1", DurationSec: 2700, Watched: true},
			{ID: "ep-2", Number: 2, Title: "第2集", Token: "tok-2", DurationSec: 2700, PositionSec: 420, ProgressPercent: 15.5, Watched: false},
		},
		resolved: plugin.ResolvedStream{
			StreamURL:         mediaSrv.URL + "/video-zh.mp4",
			URLKind:           "mp4",
			Headers:           map[string]string{"X-Emby-Token": "tok-abc"},
			DurationSec:       2700,
			ResumePositionSec: 420,
			PlaySessionID:     "ps-emby-1",
			MediaSourceID:     "ms-emby-1",
			AudioTracks: []plugin.AudioTrack{
				{ID: "aud-zh", Index: 1, Label: "中文原声", Lang: "zh", StreamURL: mediaSrv.URL + "/video-zh.mp4", Default: true},
				{ID: "aud-en", Index: 2, Label: "English", Lang: "en", StreamURL: mediaSrv.URL + "/video-en.mp4"},
			},
			Subtitles: []plugin.SubtitleTrack{
				{ID: "en-srt", Label: "English SRT", Lang: "en", Format: "srt", URL: mediaSrv.URL + "/subs/en.srt"},
				{ID: "zh-ass", Label: "简体中文 ASS", Lang: "zh", Format: "ass", URL: mediaSrv.URL + "/subs/zh.ass", Headers: map[string]string{"X-Sub-Extra": "yes"}, Default: true},
			},
		},
	}
	registerFakeEmby(t, c, embyTestManifest(), fake)

	// 1. Feed cards carry DurationSec, ProgressSec, progressPercent, and watched.
	var feed FeedPage
	if st := call(t, c, http.MethodGet, "/api/v1/modes/emby_test/feed", nil, &feed); st != http.StatusOK {
		t.Fatalf("feed status = %d", st)
	}
	items := feed.Shelves[0].Items
	if items[0].DurationSec != 3600 || items[0].ProgressSec != 1200 || items[0].Extra["progressPercent"] != 33.3 {
		t.Fatalf("card[0] progress = %+v", items[0])
	}
	if items[1].DurationSec != 1000 || items[1].ProgressSec != 455 {
		t.Fatalf("card[1] percent fallback = %+v", items[1])
	}
	if items[2].Extra["watched"] != true {
		t.Fatalf("card[2] watched = %+v", items[2])
	}

	// 2. Detail picks up episode DurationSec, Watched, positionSec and server resume fallback.
	var det Detail
	if st := call(t, c, http.MethodGet, "/api/v1/modes/emby_test/detail?id=series-1", nil, &det); st != http.StatusOK {
		t.Fatalf("detail status = %d", st)
	}
	if det.ResumeEpisodeIndex != 1 || det.ResumePositionSec != 420 {
		t.Fatalf("detail server resume = ep:%d pos:%d, want 1/420", det.ResumeEpisodeIndex, det.ResumePositionSec)
	}
	eps := det.Routes[0].Episodes
	if !eps[0].Watched || eps[0].DurationSec != 2700 || eps[1].Watched || eps[1].Extra["positionSec"] != float64(420) {
		t.Fatalf("episodes = %+v", eps)
	}

	waitEvent := func(wantKind string) plugin.PlayProgressEvent {
		t.Helper()
		select {
		case ev := <-progCh:
			if ev.Event != wantKind {
				t.Fatalf("progress event = %+v, want %q", ev, wantKind)
			}
			return ev
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for progress event %q", wantKind)
			return plugin.PlayProgressEvent{}
		}
	}

	// 3. Play returns server ResumePositionSec, DurationSec, default-first Subtitles, AudioTracks, and emits PlayEventStart.
	var sess PlaySession
	if st := call(t, c, http.MethodPost, "/api/v1/play", PlayRequest{
		Source:       "emby_test",
		ID:           "series-1",
		EpisodeIndex: 1,
	}, &sess); st != http.StatusOK {
		t.Fatalf("play status = %d", st)
	}
	if sess.DurationSec != 2700 || sess.ResumePositionSec != 420 {
		t.Fatalf("session timing = dur:%d resume:%d, want 2700/420", sess.DurationSec, sess.ResumePositionSec)
	}
	if len(sess.AudioTracks) != 2 || !sess.AudioTracks[0].Active || sess.AudioTracks[0].ID != "aud-zh" || sess.AudioTracks[1].Active {
		t.Fatalf("default audio tracks = %+v", sess.AudioTracks)
	}
	if len(sess.Subtitles) != 2 || sess.Subtitles[0].ID != "zh-ass" || sess.Subtitles[0].Format != "vtt" || sess.Subtitles[1].ID != "en-srt" || sess.Subtitles[1].Format != "srt" {
		t.Fatalf("subtitles = %+v", sess.Subtitles)
	}

	// Fetch converted ASS -> VTT subtitle via /api/v1/subtitle.
	subResp, err := http.Get(sess.Subtitles[0].URL)
	if err != nil {
		t.Fatal(err)
	}
	vttBytes, _ := io.ReadAll(subResp.Body)
	subResp.Body.Close()
	if subResp.StatusCode != http.StatusOK || !strings.Contains(subResp.Header.Get("Content-Type"), "text/vtt") {
		t.Fatalf("ASS->VTT response: %d %q %s", subResp.StatusCode, subResp.Header.Get("Content-Type"), vttBytes)
	}
	vtt := string(vttBytes)
	for _, want := range []string{
		"WEBVTT\n\n",
		"00:00:01.250 --> 00:00:04.500\n你好，世界\n第二行 结束",
		"01:02:03.050 --> 01:02:05.000\nComma, kept",
	} {
		if !strings.Contains(vtt, want) {
			t.Fatalf("converted VTT missing %q:\n%s", want, vtt)
		}
	}
	if strings.Contains(vtt, `\an8`) || strings.Contains(vtt, `\i1`) {
		t.Fatalf("ASS override tags not stripped:\n%s", vtt)
	}

	// Fetch SRT subtitle via /api/v1/subtitle.
	srtResp, err := http.Get(sess.Subtitles[1].URL)
	if err != nil {
		t.Fatal(err)
	}
	srtBytes, _ := io.ReadAll(srtResp.Body)
	srtResp.Body.Close()
	if srtResp.StatusCode != http.StatusOK || !strings.Contains(srtResp.Header.Get("Content-Type"), "application/x-subrip") || !strings.Contains(string(srtBytes), "Hello world") {
		t.Fatalf("SRT response: %d %q %s", srtResp.StatusCode, srtResp.Header.Get("Content-Type"), srtBytes)
	}
	subMu.Lock()
	if subAuthHeaders["ass"] != "tok-abc|yes" || subAuthHeaders["srt"] != "tok-abc" {
		t.Fatalf("subtitle upstream headers = %+v", subAuthHeaders)
	}
	subMu.Unlock()

	// Verify PlayEventStart -> PlayEventProgress -> PlayEventStop (on DELETE /api/v1/play/{id}).
	evStart := waitEvent(plugin.PlayEventStart)
	if evStart.WorkID != "series-1" || evStart.EpisodeID != "ep-2" || evStart.PlaySessionID != "ps-emby-1" || evStart.MediaSourceID != "ms-emby-1" || evStart.PositionSec != 420 {
		t.Fatalf("start event = %+v", evStart)
	}
	if st := call(t, c, http.MethodPost, "/api/v1/play/progress", ProgressReport{
		SessionID:    sess.SessionID,
		Source:       "emby_test",
		ID:           "series-1",
		EpisodeIndex: 1,
		PositionSec:  615,
		DurationSec:  2700,
	}, nil); st != http.StatusOK {
		t.Fatalf("progress status = %d", st)
	}
	evProg := waitEvent(plugin.PlayEventProgress)
	if evProg.PositionSec != 615 || evProg.DurationSec != 2700 || evProg.PlaySessionID != "ps-emby-1" {
		t.Fatalf("progress event = %+v", evProg)
	}
	if st := call(t, c, http.MethodDelete, "/api/v1/play/"+sess.SessionID, nil, nil); st != http.StatusOK {
		t.Fatalf("close play status = %d", st)
	}
	evStop := waitEvent(plugin.PlayEventStop)
	if evStop.PositionSec != 615 || evStop.DurationSec != 2700 || evStop.PlaySessionID != "ps-emby-1" {
		t.Fatalf("stop event = %+v", evStop)
	}

	// 4. AudioTrack switch opens track's StreamURL and marks aud-en active; Finished:true emits PlayEventStop once (not duplicated on DELETE).
	var sess2 PlaySession
	if st := call(t, c, http.MethodPost, "/api/v1/play", PlayRequest{
		Source:       "emby_test",
		ID:           "series-1",
		EpisodeIndex: 1,
		AudioTrack:   "aud-en",
	}, &sess2); st != http.StatusOK {
		t.Fatalf("play audio track status = %d", st)
	}
	if len(sess2.AudioTracks) != 2 || sess2.AudioTracks[0].Active || !sess2.AudioTracks[1].Active || sess2.AudioTracks[1].ID != "aud-en" {
		t.Fatalf("switched audio tracks = %+v", sess2.AudioTracks)
	}
	// Trigger a fetch on the exposed stream URL so we verify /video-en.mp4 was opened.
	sResp, err := http.Get(sess2.StreamURL)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(sResp.Body)
	sResp.Body.Close()
	streamMu.Lock()
	lastPath := streamPaths[len(streamPaths)-1]
	streamMu.Unlock()
	if lastPath != "/video-en.mp4" {
		t.Fatalf("audio track switch opened %q, want /video-en.mp4", lastPath)
	}
	_ = waitEvent(plugin.PlayEventStart)
	if st := call(t, c, http.MethodPost, "/api/v1/play/progress", ProgressReport{
		SessionID:    sess2.SessionID,
		Source:       "emby_test",
		ID:           "series-1",
		EpisodeIndex: 1,
		PositionSec:  2690,
		DurationSec:  2700,
		Finished:     true,
	}, nil); st != http.StatusOK {
		t.Fatalf("finished progress status = %d", st)
	}
	evDone := waitEvent(plugin.PlayEventStop)
	if evDone.PositionSec != 2690 {
		t.Fatalf("finished stop event = %+v", evDone)
	}
	if st := call(t, c, http.MethodDelete, "/api/v1/play/"+sess2.SessionID, nil, nil); st != http.StatusOK {
		t.Fatalf("close play 2 status = %d", st)
	}
	select {
	case dup := <-progCh:
		t.Fatalf("unexpected duplicate stop event after Finished: %+v", dup)
	case <-time.After(150 * time.Millisecond):
	}

	// 5. Incognito mode suppresses CapPlayProgress hooks.
	var stCfg Settings
	if st := call(t, c, http.MethodPut, "/api/v1/settings", map[string]any{"incognito": true}, &stCfg); st != http.StatusOK {
		t.Fatalf("PUT incognito status = %d", st)
	}
	var sess3 PlaySession
	if st := call(t, c, http.MethodPost, "/api/v1/play", PlayRequest{Source: "emby_test", ID: "series-1", EpisodeIndex: 1}, &sess3); st != http.StatusOK {
		t.Fatalf("incognito play status = %d", st)
	}
	_ = call(t, c, http.MethodDelete, "/api/v1/play/"+sess3.SessionID, nil, nil)
	select {
	case leaked := <-progCh:
		t.Fatalf("incognito emitted progress event: %+v", leaked)
	case <-time.After(150 * time.Millisecond):
	}
}

func TestConvertASSToVTTEdgeCases(t *testing.T) {
	t.Parallel()
	raw := `[Script Info]
Title: Edge
[V4+ Styles]
Format: Name, Fontname
Style: Default,Arial
[Events]
Format: Marked, Start, End, Text
Dialogue: 0,0:00:00.5,0:00:02.125,{\fad(100,100)}Line 1\nLine 2\hEnd
Dialogue: 0,0:00:03.00,0:00:04.00,{\p1}
`
	got := convertASSToVTT(raw)
	want := "WEBVTT\n\n00:00:00.500 --> 00:00:02.125\nLine 1\nLine 2 End\n\n"
	if got != want {
		t.Fatalf("convertASSToVTT =\n%q\nwant:\n%q", got, want)
	}
	if empty := convertASSToVTT(""); empty != "WEBVTT\n\n" {
		t.Fatalf("empty ASS = %q", empty)
	}
}

// A 继续观看 card is one episode, listed with its whole series: detail and play
// start at that episode, whatever season it is in (#1358).
func TestEmbyEpisodeCardStartsAtItsEpisode(t *testing.T) {
	t.Parallel()
	mediaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "video.mp4", time.Time{}, strings.NewReader("FAKE-MP4-BYTES"))
	}))
	t.Cleanup(mediaSrv.Close)
	c := startCore(t, Config{})
	fake := &fakeEmbyInstance{
		detailCard: plugin.CatalogCard{ID: "s2e2", Title: "三体", ContentKind: plugin.ContentKindEpisode},
		episodes: []plugin.EpisodeItem{
			{ID: "s1e1", Token: "s1e1", Number: 1, Track: "第 1 季", DurationSec: 2700, PositionSec: 900},
			{ID: "s1e2", Token: "s1e2", Number: 2, Track: "第 1 季", DurationSec: 2700},
			{ID: "s2e1", Token: "s2e1", Number: 1, Track: "第 2 季", DurationSec: 2700},
			{ID: "s2e2", Token: "s2e2", Number: 2, Track: "第 2 季", DurationSec: 2700, PositionSec: 420},
		},
		resolved: plugin.ResolvedStream{StreamURL: mediaSrv.URL + "/v.mp4", URLKind: "mp4"},
	}
	registerFakeEmby(t, c, embyTestManifest(), fake)

	var det Detail
	if st := call(t, c, http.MethodGet, "/api/v1/modes/emby_test/detail?id=s2e2", nil, &det); st != http.StatusOK {
		t.Fatalf("detail status = %d", st)
	}
	if len(det.Routes) != 2 || det.ResumeRouteID != det.Routes[1].ID || det.ResumeEpisodeIndex != 1 || det.ResumePositionSec != 420 {
		t.Fatalf("detail resume = route %q ep %d pos %d of %d routes, want the second season's ep 1 at 420",
			det.ResumeRouteID, det.ResumeEpisodeIndex, det.ResumePositionSec, len(det.Routes))
	}
	var sess PlaySession
	if st := call(t, c, http.MethodPost, "/api/v1/play", PlayRequest{Source: "emby_test", ID: "s2e2"}, &sess); st != http.StatusOK {
		t.Fatalf("play status = %d", st)
	}
	if sess.CurrentEpisodeIndex != 3 {
		t.Fatalf("played episode index = %d, want 3", sess.CurrentEpisodeIndex)
	}
}

// Phones take an episode's wording from the core: in full, for a button and
// for a tile under its season, and on the history card (#1351).
func TestEmbyEpisodeWordingForPhones(t *testing.T) {
	t.Parallel()
	c := startCore(t, Config{})
	registerFakeEmby(t, c, embyTestManifest(), &fakeEmbyInstance{
		detailCard: plugin.CatalogCard{ID: "s", Title: "漫长的季节", ContentKind: "series", KindLabel: "电视剧", Year: 2023, Genres: []string{"悬疑"}},
		episodes: []plugin.EpisodeItem{
			{ID: "a", Token: "a", Number: 1, Track: "第 1 季", Title: "第1季 第1集 事故"},
			{ID: "b", Token: "b", Number: 1, Track: "第 2 季", Title: "第2季 第1集"},
		},
	})
	var det Detail
	if st := call(t, c, http.MethodGet, "/api/v1/modes/emby_test/detail?id=s", nil, &det); st != http.StatusOK {
		t.Fatalf("detail status = %d", st)
	}
	if det.Card.Subtitle != "电视剧 · 2023 · 悬疑" || !slices.Equal(det.Tags, []string{"电视剧", "悬疑"}) {
		t.Fatalf("detail subtitle %q tags %q", det.Card.Subtitle, det.Tags) // the type, #1352
	}
	ep := det.Routes[0].Episodes[0]
	if ep.Title != "第1季 第1集 事故" || ep.Extra["episodeLabel"] != "第1季 第1集" || ep.Extra["shortTitle"] != "第1集" {
		t.Fatalf("episode = %+v", ep)
	}
	for _, tc := range []struct {
		it   hub.Item
		want string
	}{
		{hub.Item{Episode: 2, EpisodeTitle: "第2季 第1集"}, "看到第2季 第1集"},
		{hub.Item{Episode: 1, EpisodeTitle: "E01 第 1 集 · 35%"}, "看到第 1 集"},
		{hub.Item{Episode: 1, EpisodeTitle: "正片", ContentKind: "movie"}, "Emby 测试"},
	} {
		tc.it.Source, tc.it.ID, tc.it.Title = "emby_test", "s", "漫长的季节"
		if got := c.itemCard(tc.it).Subtitle; got != tc.want {
			t.Errorf("history card %+v = %q, want %q", tc.it, got, tc.want)
		}
	}
}
