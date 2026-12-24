package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/hub"
	"douyin/internal/media"
	"douyin/internal/plugin"
	"douyin/internal/tiktok"
)

type fakeEmbyInteractCall struct {
	WorkID string
	Action string
	On     bool
}

type fakeEmbyActionCall struct {
	ActionID string
	Payload  map[string]string
}

type fakeEmbyDesktopPlugin struct {
	plugin.BaseInstance
	mu sync.Mutex

	configured bool
	hasSecret  bool
	serverURL  string
	username   string
	libs       []struct {
		id      string
		title   string
		enabled bool
	}

	actionCalls   []fakeEmbyActionCall
	browseCalls   []plugin.BrowseQuery
	interactCalls []fakeEmbyInteractCall
	progressEvs   []plugin.PlayProgressEvent
	resolveCalls  []pluginResolveCall

	detail   plugin.WorkDetail
	episodes []plugin.EpisodeItem
	stream   plugin.ResolvedStream
	mediaCli *http.Client
}

func newFakeEmbyDesktopPlugin() *fakeEmbyDesktopPlugin {
	return &fakeEmbyDesktopPlugin{
		mediaCli: &http.Client{Timeout: 5 * time.Second},
		libs: []struct {
			id      string
			title   string
			enabled bool
		}{
			{id: "movies", title: "电影库", enabled: true},
			{id: "tvshows", title: "剧集库", enabled: true},
		},
	}
}

func (f *fakeEmbyDesktopPlugin) MediaClient() *http.Client {
	return f.mediaCli
}

func (f *fakeEmbyDesktopPlugin) buildSchemaLocked() plugin.SettingsSchema {
	status := "未配置 Emby 服务器，请填写后连接"
	tone := "warn"
	if f.configured {
		status = "已连接：MyNAS · " + f.username
		tone = "ok"
	}
	badge := ""
	if f.hasSecret {
		badge = "已保存"
	}
	return plugin.SettingsSchema{
		Title:      "MyEmby 设置",
		Status:     status,
		StatusTone: tone,
		Sections: []plugin.SettingsSection{
			{
				ID:    "connection",
				Title: "服务器连接",
				Fields: []plugin.SettingField{
					{
						Key:         "server_url",
						Kind:        plugin.SettingKindText,
						Label:       "服务器地址",
						Placeholder: "http://192.168.1.5:8096",
						Value:       f.serverURL,
						ActionID:    "set_server_url",
					},
					{
						Key:         "username",
						Kind:        plugin.SettingKindText,
						Label:       "用户名",
						Placeholder: "请输入用户名",
						Value:       f.username,
						ActionID:    "set_username",
					},
					{
						Key:       "password",
						Kind:      plugin.SettingKindPassword,
						Label:     "密码",
						Value:     "never-should-leak",
						HasSecret: f.hasSecret,
						Badge:     badge,
						ActionID:  "set_password",
					},
					{
						Key:         "test_and_save",
						Kind:        plugin.SettingKindButton,
						Label:       "连接验证",
						ButtonLabel: "测试并保存连接",
						ActionID:    "test_and_save",
					},
				},
			},
		},
	}
}

func (f *fakeEmbyDesktopPlugin) SettingsSchema(context.Context) (plugin.SettingsSchema, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.buildSchemaLocked(), nil
}

func (f *fakeEmbyDesktopPlugin) CallAction(_ context.Context, actionID string, payload map[string]string) (plugin.ActionResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := make(map[string]string, len(payload))
	for k, v := range payload {
		cp[k] = v
	}
	f.actionCalls = append(f.actionCalls, fakeEmbyActionCall{ActionID: actionID, Payload: cp})

	switch actionID {
	case "test_and_save":
		if u := strings.TrimSpace(payload["server_url"]); u != "" {
			f.serverURL = u
		}
		if user := strings.TrimSpace(payload["username"]); user != "" {
			f.username = user
		}
		if pwd := payload["password"]; pwd != "" {
			f.hasSecret = true
		}
		f.configured = true
		sc := f.buildSchemaLocked()
		return plugin.ActionResult{
			Message: "连接成功",
			Reload:  true,
			Schema:  &sc,
		}, nil
	case "toggle_lib":
		target := payload["item_id"]
		for i := range f.libs {
			if f.libs[i].id == target {
				f.libs[i].enabled = payload["enabled"] == "true"
			}
		}
		sc := f.buildSchemaLocked()
		return plugin.ActionResult{
			Message: "已更新媒体库",
			Reload:  true,
			Schema:  &sc,
		}, nil
	default:
		sc := f.buildSchemaLocked()
		return plugin.ActionResult{Message: "ok", Schema: &sc}, nil
	}
}

func (f *fakeEmbyDesktopPlugin) Channels(context.Context) ([]plugin.ChannelSpec, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []plugin.ChannelSpec{{ID: "home", Title: "首页", Kind: "shelves"}}
	if !f.configured {
		return out, nil
	}
	for _, lib := range f.libs {
		if !lib.enabled {
			continue
		}
		out = append(out, plugin.ChannelSpec{
			ID:         "lib:" + lib.id,
			Title:      lib.title,
			Kind:       "grid",
			CardAspect: "2:3",
			Filters: []plugin.FilterGroup{
				{
					Key:   "sort",
					Label: "排序",
					Options: []plugin.FilterOption{
						{Value: "date_added", Label: "最近添加"},
						{Value: "rating", Label: "评分最高"},
					},
				},
			},
		})
	}
	out = append(out, plugin.ChannelSpec{
		ID:         "favorites",
		Title:      "我的收藏",
		Kind:       "grid",
		CardAspect: "2:3",
	})
	return out, nil
}

func (f *fakeEmbyDesktopPlugin) HomeFeed(context.Context, string) (plugin.HomeFeed, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.configured {
		return plugin.HomeFeed{}, nil
	}
	return plugin.HomeFeed{
		Sections: []plugin.FeedSection{
			{
				ID:    "resume",
				Title: "继续观看",
				Cards: []plugin.CatalogCard{
					{
						ID:              "work-1",
						Title:           "星际穿越",
						ContentKind:     "movie",
						ProgressPercent: 45,
						Score:           "9.4",
						Playable:        true,
					},
					{
						ID:          "work-2",
						Title:       "盗梦空间",
						ContentKind: "movie",
						Watched:     true,
						Score:       "9.3",
						Playable:    true,
					},
				},
			},
		},
	}, nil
}

func (f *fakeEmbyDesktopPlugin) BrowseCatalog(_ context.Context, q plugin.BrowseQuery) (plugin.BrowsePage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.browseCalls = append(f.browseCalls, q)
	if !f.configured {
		return plugin.BrowsePage{}, nil
	}
	switch q.Kind {
	case "lib:tvshows":
		return plugin.BrowsePage{
			Page: 1,
			Cards: []plugin.CatalogCard{
				{ID: "series-1", Title: "三体剧集", ContentKind: "series", Playable: true},
			},
		}, nil
	case "favorites":
		return plugin.BrowsePage{
			Page: 1,
			Cards: []plugin.CatalogCard{
				{ID: "fav-1", Title: "收藏影片", ContentKind: "movie", Watched: true, Playable: true},
			},
		}, nil
	default:
		return plugin.BrowsePage{
			Page: 1,
			Cards: []plugin.CatalogCard{
				{ID: "movie-1", Title: "沙丘 2", ContentKind: "movie", ProgressPercent: 60, Playable: true},
			},
		}, nil
	}
}

func (f *fakeEmbyDesktopPlugin) Detail(_ context.Context, variantID string) (plugin.WorkDetail, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.detail.Card.ID != "" {
		return f.detail, nil
	}
	return plugin.WorkDetail{
		Card: plugin.CatalogCard{
			ID:          variantID,
			Title:       "星际穿越",
			ContentKind: "series",
			Playable:    true,
		},
		Social: &plugin.NoteSocial{Collected: false, Liked: false},
	}, nil
}

func (f *fakeEmbyDesktopPlugin) Episodes(_ context.Context, _ string, offset, limit int) (plugin.EpisodePage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.episodes) == 0 {
		return plugin.EpisodePage{}, nil
	}
	end := min(len(f.episodes), offset+limit)
	if offset >= len(f.episodes) {
		return plugin.EpisodePage{TotalCount: len(f.episodes)}, nil
	}
	return plugin.EpisodePage{
		Episodes:   slices.Clone(f.episodes[offset:end]),
		Offset:     offset,
		Limit:      limit,
		TotalCount: len(f.episodes),
		HasMore:    end < len(f.episodes),
	}, nil
}

func (f *fakeEmbyDesktopPlugin) AllEpisodes(_ context.Context, _ string) ([]plugin.EpisodeItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.episodes), nil
}

func (f *fakeEmbyDesktopPlugin) ResolvePlayable(_ context.Context, tok, pref string) (plugin.ResolvedStream, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resolveCalls = append(f.resolveCalls, pluginResolveCall{Token: tok, ProviderID: pref})
	st := f.stream
	if st.EpisodeID == "" {
		st.EpisodeID = tok
	}
	if st.EpisodeToken == "" {
		st.EpisodeToken = tok
	}
	if pref != "" && strings.HasPrefix(pref, "audio:") {
		st.StreamURL = "http://emby.local/hls/" + tok + "/" + pref + "/master.m3u8"
		st.URLKind = "hls"
	}
	return st, nil
}

func (f *fakeEmbyDesktopPlugin) Interact(_ context.Context, workID, action string, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.interactCalls = append(f.interactCalls, fakeEmbyInteractCall{WorkID: workID, Action: action, On: on})
	return nil
}

func (f *fakeEmbyDesktopPlugin) ReportPlayProgress(_ context.Context, ev plugin.PlayProgressEvent) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.progressEvs = append(f.progressEvs, ev)
	return nil
}

func registerFakeEmbyDesktop(a *app, fake *fakeEmbyDesktopPlugin) plugin.Manifest {
	m := plugin.Manifest{
		ID:          "emby_test",
		Version:     "0.1.0",
		Name:        "MyEmby",
		Label:       "Emby",
		Group:       plugin.GroupVODDrama,
		AccentColor: "#52B54B",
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
	reg := a.ensurePluginRegistry()
	reg.RegisterCustom(m, func(man plugin.Manifest, _ plugin.RuntimeConfig, hist *plugin.HistoryStore) (plugin.Instance, error) {
		fake.M = man
		fake.Hist = hist
		return fake, nil
	})
	internPluginManifest(m)
	return m
}

func TestPluginEmbySubtitleParsersSRTVTTAndASS(t *testing.T) {
	t.Parallel()
	srtRaw := "1\r\n00:00:01,500 --> 00:00:04,250\r\n<i>第一行字幕</i>\r\n第二行 &amp; 文本\r\n\r\n2\r\n00:00:05,000 --> 00:00:08,000\r\nSecond cue\r\n"
	srtCues := parsePluginSubtitle(srtRaw, "srt")
	if len(srtCues) != 2 {
		t.Fatalf("SRT cues len = %d, want 2: %+v", len(srtCues), srtCues)
	}
	if got := tiktok.ActiveSubtitle(srtCues, 2*time.Second); got != "第一行字幕\n第二行 & 文本" {
		t.Fatalf("SRT active(2s) = %q", got)
	}

	vttRaw := "WEBVTT\n\n00:01.000 --> 00:03.500 align:center\nHello WebVTT\n"
	vttCues := parsePluginSubtitle(vttRaw, "vtt")
	if len(vttCues) != 1 || tiktok.ActiveSubtitle(vttCues, 2*time.Second) != "Hello WebVTT" {
		t.Fatalf("VTT cues = %+v", vttCues)
	}

	assRaw := "\uFEFF[Script Info]\nTitle: Test\n\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\nDialogue: 0,0:00:02.50,0:00:06.00,Default,,0,0,0,,{\\an8\\pos(320,40)}你好, 世界\\N第二行{\\i1}斜体{\\i0}\nDialogue: 0,0:00:10.00,0:00:12.25,Default,,0,0,0,,Line A\\nLine B\\hSpace\n"
	assCues := parsePluginSubtitle(assRaw, "ass")
	if len(assCues) != 2 {
		t.Fatalf("ASS cues len = %d, want 2: %+v", len(assCues), assCues)
	}
	if assCues[0].Start != 2500*time.Millisecond || assCues[0].End != 6*time.Second {
		t.Fatalf("ASS cue[0] timing = [%v, %v]", assCues[0].Start, assCues[0].End)
	}
	if got := tiktok.ActiveSubtitle(assCues, 3*time.Second); got != "你好, 世界\n第二行斜体" {
		t.Fatalf("ASS active(3s) = %q, want %q", got, "你好, 世界\n第二行斜体")
	}
	if got := tiktok.ActiveSubtitle(assCues, 11*time.Second); got != "Line A\nLine B Space" {
		t.Fatalf("ASS active(11s) = %q, want %q", got, "Line A\nLine B Space")
	}
}

func TestPluginEmbySettingsPasswordFullDraftAndEmptyState(t *testing.T) {
	t.Parallel()
	env := newPluginTestEnv(t)
	fake := newFakeEmbyDesktopPlugin()
	registerFakeEmbyDesktop(env.a, fake)

	env.a.switchMode(pluginMode("emby_test"))
	env.wait(t, "unconfigured empty-state onboarding card", func() bool {
		return env.tt.HasText("打开插件设置")
	})

	// Empty state in catalog view also renders 打开插件设置.
	env.a.pluginSelectRoot(pluginRootCatalog)
	env.wait(t, "unconfigured catalog empty-state onboarding card", func() bool {
		return env.tt.HasText("打开插件设置")
	})
	env.a.pluginSelectRoot(pluginRootHome)
	env.wait(t, "unconfigured home empty-state onboarding card", func() bool {
		return env.tt.HasText("打开插件设置")
	})

	// Empty state button launches settings drawer and renders status banner + masked password field.
	if err := env.tt.Click("打开插件设置"); err != nil {
		t.Fatalf("click 打开插件设置: %v", err)
	}
	env.wait(t, "settings drawer loaded with status banner", func() bool {
		joined := strings.Join(env.tt.Texts(), "\n")
		return strings.Contains(joined, "MyEmby 设置") &&
			strings.Contains(joined, "未配置 Emby 服务器，请填写后连接") &&
			strings.Contains(joined, "测试并保存连接")
	})

	// Password input must be masked (Password == true) and draft cleared by applySchema.
	pwdField, ok := env.tt.AccessByRole(ui.RoleTextField, "密码")
	if !ok || !pwdField.Password {
		t.Fatalf("password field missing or not masked: ok=%v field=%+v", ok, pwdField)
	}
	p := env.a.activePlugin()
	if p.settings.drafts["password"] != "" {
		t.Fatalf("applySchema leaked password draft: %q", p.settings.drafts["password"])
	}

	// Fill server_url, username, password in drafts and submit in ONE click via button.
	p.settings.drafts["server_url"] = "http://10.0.0.8:8096"
	p.settings.drafts["username"] = "alice"
	p.settings.drafts["password"] = "s3cr3t-pwd"
	env.tt.Frame()

	if err := env.tt.Click("测试并保存连接"); err != nil {
		t.Fatalf("click 测试并保存连接: %v", err)
	}
	env.wait(t, "test_and_save applied and reloaded home feed", func() bool {
		fake.mu.Lock()
		n := len(fake.actionCalls)
		fake.mu.Unlock()
		return n >= 1 &&
			p.settings.schema.StatusTone == "ok" &&
			strings.Contains(p.settings.schema.Status, "已连接：MyNAS · alice") &&
			len(p.homeSections) > 0
	})

	fake.mu.Lock()
	firstCall := fake.actionCalls[0]
	fake.mu.Unlock()
	if firstCall.ActionID != "test_and_save" ||
		firstCall.Payload["key"] != "test_and_save" ||
		firstCall.Payload["server_url"] != "http://10.0.0.8:8096" ||
		firstCall.Payload["username"] != "alice" ||
		firstCall.Payload["password"] != "s3cr3t-pwd" {
		t.Fatalf("full-draft button submission payload = %+v", firstCall)
	}

	// After applySchema with HasSecret=true, password draft is wiped, Badge "已保存" shows,
	// and clicking button again omits password (preserving HasSecret).
	if p.settings.drafts["password"] != "" {
		t.Fatalf("password draft must be cleared after applySchema, got %q", p.settings.drafts["password"])
	}
	env.tt.Frame()
	if !env.tt.HasText("已保存") {
		t.Fatalf("expected HasSecret badge 已保存 in settings dialog; texts=%q", env.tt.Texts())
	}
	if err := env.tt.Click("测试并保存连接"); err != nil {
		t.Fatalf("second click 测试并保存连接: %v", err)
	}
	env.wait(t, "second test_and_save call", func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.actionCalls) >= 2
	})
	fake.mu.Lock()
	secondCall := fake.actionCalls[1]
	fake.mu.Unlock()
	if _, sentPwd := secondCall.Payload["password"]; sentPwd {
		t.Fatalf("empty password draft should not overwrite saved secret; payload=%+v", secondCall.Payload)
	}

	// Close settings dialog and verify watched badge on poster card.
	p.settings.open = false
	env.tt.Frame()
	if !env.tt.HasText("已看") || !env.tt.HasText("星际穿越") {
		t.Fatalf("expected watched badge and home cards after reload; texts=%q", env.tt.Texts())
	}
}

func TestPluginEmbyDynamicChannelsAndCatalogReload(t *testing.T) {
	t.Parallel()
	env := newPluginTestEnv(t)
	fake := newFakeEmbyDesktopPlugin()
	fake.configured = true
	fake.serverURL = "http://10.0.0.8:8096"
	fake.username = "alice"
	registerFakeEmbyDesktop(env.a, fake)

	env.a.switchMode(pluginMode("emby_test"))
	env.a.pluginSelectRoot(pluginRootCatalog)

	env.wait(t, "dynamic channels and initial movie library loaded", func() bool {
		joined := strings.Join(env.tt.Texts(), "\n")
		return strings.Contains(joined, "电影库") &&
			strings.Contains(joined, "剧集库") &&
			strings.Contains(joined, "我的收藏") &&
			strings.Contains(joined, "沙丘 2")
	})

	fake.mu.Lock()
	gotFirstKind := ""
	if len(fake.browseCalls) > 0 {
		gotFirstKind = fake.browseCalls[0].Kind
	}
	fake.mu.Unlock()
	if gotFirstKind != "lib:movies" {
		t.Fatalf("first BrowseCatalog Kind = %q, want lib:movies", gotFirstKind)
	}

	// Click "剧集库" channel pill -> BrowseCatalog called with Kind="lib:tvshows".
	if err := env.tt.Click("剧集库"); err != nil {
		t.Fatalf("click 剧集库: %v", err)
	}
	env.wait(t, "tvshows channel loaded", func() bool {
		return env.tt.HasText("三体剧集")
	})

	// Disable movies library via settings action with Reload: true -> movies pill disappears.
	p := env.a.activePlugin()
	env.a.pluginCallSettingAction(p, "toggle_lib", map[string]string{
		"item_id": "movies",
		"enabled": "false",
	})
	env.wait(t, "movies library hidden after reload", func() bool {
		return p.dynChannelsLoaded && !p.dynChannelsLoading && !env.tt.HasText("电影库") && env.tt.HasText("剧集库")
	})
}

func TestPluginEmbyMultiSeasonDrawerAndHeaderInteract(t *testing.T) {
	t.Parallel()
	env := newPluginTestEnv(t)
	fake := newFakeEmbyDesktopPlugin()
	fake.configured = true
	fake.episodes = []plugin.EpisodeItem{
		{ID: "ep-s1-1", Number: 1, Track: "第 1 季", Title: "S1E01", Token: "tok-s1-1"},
		{ID: "ep-s1-2", Number: 2, Track: "第 1 季", Title: "S1E02", Token: "tok-s1-2"},
		{ID: "ep-s2-1", Number: 1, Track: "第 2 季", Title: "S2E01", Token: "tok-s2-1"},
		{ID: "ep-s2-2", Number: 2, Track: "第 2 季", Title: "S2E02", Token: "tok-s2-2"},
		{ID: "ep-sp-1", Number: 1, Track: "特别篇", Title: "SP01", Token: "tok-sp-1"},
	}
	fake.stream = plugin.ResolvedStream{
		StreamURL: "http://emby.local/direct.mp4",
		URLKind:   "mp4",
	}
	registerFakeEmbyDesktop(env.a, fake)
	env.a.switchMode(pluginMode("emby_test"))

	p := env.a.activePlugin()
	env.a.pluginOpenCardFor(p, plugin.CatalogCard{ID: "series-1", Title: "多季测试剧", ContentKind: "series"})
	env.wait(t, "player opened with multi-season drawer", func() bool {
		return p.player != nil && len(p.player.episodes) == 5 && env.tt.HasText("第 1 季") && env.tt.HasText("第 2 季") && env.tt.HasText("特别篇")
	})

	// Initially defaults to Season 1; S2E02 should not be shown until switching to 第 2 季.
	if env.tt.HasText("S2E02") {
		t.Fatal("Season 2 episode should be filtered out while Season 1 is selected")
	}

	if err := env.tt.Click("第 2 季"); err != nil {
		t.Fatalf("click 第 2 季: %v", err)
	}
	env.tt.Frame()
	if !env.tt.HasText("S2E01") || !env.tt.HasText("S2E02") || env.tt.HasText("S1E02") {
		t.Fatalf("Season 2 tab filter failed; texts=%q", env.tt.Texts())
	}

	// Clicking S2E02 plays real index 3 in pl.episodes!
	if err := env.tt.Click("S2E02"); err != nil {
		t.Fatalf("click S2E02: %v", err)
	}
	env.wait(t, "S2E02 playing at real index 3", func() bool {
		return p.player.epIdx == 3 && p.player.currentEpisodeToken() == "tok-s2-2"
	})

	// Header Favorite ("收藏") and Watched ("标记已看") interactions update Social state.
	if err := env.tt.Click("收藏"); err != nil {
		t.Fatalf("click 收藏: %v", err)
	}
	env.wait(t, "favorite toggled on", func() bool {
		return p.player.detail.Social != nil && p.player.detail.Social.Collected && env.tt.HasText("已收藏")
	})
	if err := env.tt.Click("标记已看"); err != nil {
		t.Fatalf("click 标记已看: %v", err)
	}
	env.wait(t, "watched toggled on", func() bool {
		return p.player.detail.Card.Watched && env.tt.HasText("已看")
	})

	fake.mu.Lock()
	calls := slices.Clone(fake.interactCalls)
	fake.mu.Unlock()
	if len(calls) != 2 || calls[0].Action != plugin.InteractCollect || !calls[0].On || calls[1].Action != plugin.InteractWatched || !calls[1].On {
		t.Fatalf("interact calls = %+v", calls)
	}
}

func TestPluginEmbySubtitlesAudioResumeAndPlayProgress(t *testing.T) {
	var subHeaderMu sync.Mutex
	seenAuthHeader := ""
	subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		subHeaderMu.Lock()
		seenAuthHeader = r.Header.Get("X-Emby-Token")
		subHeaderMu.Unlock()
		switch r.URL.Path {
		case "/sub.srt":
			_, _ = w.Write([]byte("1\n00:03:00,000 --> 00:03:10,000\n外挂 SRT 中文字幕\n"))
		case "/sub.ass":
			_, _ = w.Write([]byte("[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\nDialogue: 0,0:03:00.00,0:03:10.00,Default,,0,0,0,,{\\b1}外挂 ASS 特效字幕{\\b0}\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer subSrv.Close()

	env := newPluginTestEnv(t)
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	env.a.now = func() time.Time { return now }

	fake := newFakeEmbyDesktopPlugin()
	fake.configured = true
	fake.episodes = []plugin.EpisodeItem{
		{ID: "ep-1", Number: 1, Title: "正片", Token: "tok-ep-1"},
		{ID: "ep-2", Number: 2, Title: "花絮", Token: "tok-ep-2"},
	}
	fake.stream = plugin.ResolvedStream{
		StreamURL:         "http://emby.local/videos/ep-1/stream.mp4",
		URLKind:           "mp4",
		Headers:           map[string]string{"X-Emby-Token": "tok-xyz"},
		ResumePositionSec: 185, // 3m05s -> inside subtitle cue window 3:00-3:10
		DurationSec:       1440,
		PlaySessionID:     "sess-99",
		MediaSourceID:     "ms-1",
		Subtitles: []plugin.SubtitleTrack{
			{ID: "sub-zh-srt", Label: "简体中文 · SRT", Lang: "zh-Hans", Format: "srt", URL: subSrv.URL + "/sub.srt", Default: true},
			{ID: "sub-zh-ass", Label: "特效字幕 · ASS", Lang: "zh-Hant", Format: "ass", URL: subSrv.URL + "/sub.ass"},
		},
		AudioTracks: []plugin.AudioTrack{
			{ID: "audio:1", Index: 1, Label: "国语 AAC 2.0", Lang: "chi", StreamURL: "http://emby.local/hls/audio1.m3u8", Default: true},
			{ID: "audio:2", Index: 2, Label: "English AC3 5.1", Lang: "eng", StreamURL: "http://emby.local/hls/audio2.m3u8"},
		},
	}
	registerFakeEmbyDesktop(env.a, fake)
	env.a.switchMode(pluginMode("emby_test"))

	p := env.a.activePlugin()
	env.a.pluginOpenCardFor(p, plugin.CatalogCard{ID: "movie-1", Title: "字幕音轨测试片", ContentKind: "movie"})
	env.wait(t, "stream opened with server resume and auto-selected SRT subtitle", func() bool {
		return p.player != nil &&
			p.player.pl.vp != nil &&
			len(p.player.subCues) == 1 &&
			env.tt.HasText("外挂 SRT 中文字幕")
	})

	// 1. Server ResumePositionSec fallback sought to 185s.
	vp := env.lastVideo()
	if vp == nil || vp.Position() != 185*time.Second {
		t.Fatalf("server resume position = %v, want 185s", vp.Position())
	}
	subHeaderMu.Lock()
	gotHdr := seenAuthHeader
	subHeaderMu.Unlock()
	if gotHdr != "tok-xyz" {
		t.Fatalf("subtitle fetch X-Emby-Token = %q, want tok-xyz", gotHdr)
	}

	// 2. Switch to ASS subtitle track via subtitle menu.
	p.player.subtitleOpen = true
	env.tt.Frame()
	if err := env.tt.Click("特效字幕 · ASS"); err != nil {
		t.Fatalf("click ASS subtitle track: %v; texts=%q", err, env.tt.Texts())
	}
	env.wait(t, "ASS subtitle rendered on stage", func() bool {
		return env.tt.HasText("外挂 ASS 特效字幕")
	})

	// 3. Switch plugin audio track via 音轨 menu at current position preserving pause state.
	p.player.audioMenuOpen = true
	env.tt.Frame()
	if err := env.tt.Click("English AC3 5.1"); err != nil {
		t.Fatalf("click audio track English AC3 5.1: %v; texts=%q", err, env.tt.Texts())
	}
	env.wait(t, "switched to audio:2 stream", func() bool {
		return p.player.activeAudioID == "audio:2" && env.lastStreamURL() == "http://emby.local/hls/audio2.m3u8"
	})
	if env.lastVideo().Position() != 185*time.Second {
		t.Fatalf("audio switch position = %v, want 185s", env.lastVideo().Position())
	}

	// 4. Async PlayProgressReporter lifecycle: start -> throttled progress (12s) -> pause -> progress -> stop.
	hasEvent := func(want string) bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		for _, ev := range fake.progressEvs {
			if ev.Event == want {
				return true
			}
		}
		return false
	}
	env.wait(t, "start play progress event", func() bool { return hasEvent(plugin.PlayEventStart) })

	// Advance clock by 5s (< 12s) -> should NOT emit progress yet.
	now = now.Add(5 * time.Second)
	env.tt.Frame()
	if hasEvent(plugin.PlayEventProgress) {
		t.Fatal("progress event emitted before 12s throttle interval")
	}

	// Advance clock past 12s -> emits throttled progress.
	now = now.Add(10 * time.Second)
	env.tt.Frame()
	env.wait(t, "throttled progress event", func() bool { return hasEvent(plugin.PlayEventProgress) })

	// Pause -> emits pause event with Paused=true.
	env.a.pluginTogglePlayFor(p)
	env.wait(t, "pause event", func() bool { return hasEvent(plugin.PlayEventPause) })

	// Stop player -> emits stop event.
	env.a.pluginStopPlayerFor(p)
	env.wait(t, "stop event", func() bool { return hasEvent(plugin.PlayEventStop) })

	fake.mu.Lock()
	evs := slices.Clone(fake.progressEvs)
	fake.mu.Unlock()
	if evs[0].PlaySessionID != "sess-99" || evs[0].MediaSourceID != "ms-1" || evs[0].WorkID != "movie-1" {
		t.Fatalf("start event metadata = %+v", evs[0])
	}

	// Incognito mode must suppress PlayProgressReporter calls.
	countBefore := len(evs)
	env.a.incognito = true
	env.a.pluginEmitPlayProgress(p, &pluginPlayer{card: plugin.CatalogCard{ID: "movie-1"}}, plugin.PlayEventProgress, 10*time.Second, 60*time.Second, false)
	time.Sleep(20 * time.Millisecond)
	fake.mu.Lock()
	countAfter := len(fake.progressEvs)
	fake.mu.Unlock()
	if countAfter != countBefore {
		t.Fatalf("incognito mode emitted play progress: before=%d after=%d", countBefore, countAfter)
	}
}

func TestPluginEmbyMKVDirectPlayAudioAndEmbeddedSubtitles(t *testing.T) {
	env := newPluginTestEnv(t)
	var optMu sync.Mutex
	var gotAudioOpts []uint64
	env.a.openPluginStream = func(_ context.Context, rawURL string, opts media.StreamOptions, _ bool) (players, error) {
		optMu.Lock()
		gotAudioOpts = append(gotAudioOpts, opts.AudioTrack)
		optMu.Unlock()
		activeAudio := uint64(2)
		if opts.AudioTrack != 0 {
			activeAudio = opts.AudioTrack
		}
		fp := &fakeMKVPlayer{
			fakeHGVideoPlayer: &fakeHGVideoPlayer{url: rawURL, opts: opts, dur: 20 * time.Minute, pos: 5 * time.Second, volume: 1, speed: 1},
			audioTracks: []media.AudioTrack{
				{TrackNum: 2, Codec: "AAC", Language: "chi", Label: "国语 · AAC 2.0", Default: true},
				{TrackNum: 3, Codec: "EAC3", Language: "eng", Label: "English · EAC3 5.1"},
			},
			activeAudio: activeAudio,
			subTracks: []media.SubtitleTrack{
				{TrackNum: 4, Codec: "S_TEXT/UTF8", Language: "zh-Hans", Label: "简中内嵌", Default: true},
			},
			cues: map[uint64][]media.SubtitleCue{
				4: {{Start: 0, End: 20 * time.Second, Text: "MKV 内嵌中文字幕"}},
			},
		}
		return players{vp: fp}, nil
	}

	fake := newFakeEmbyDesktopPlugin()
	fake.configured = true
	fake.episodes = []plugin.EpisodeItem{{ID: "mkv-1", Number: 1, Title: "原盘", Token: "tok-mkv"}}
	fake.stream = plugin.ResolvedStream{StreamURL: "http://emby.local/videos/mkv-1/stream.mkv", URLKind: "mkv"}
	registerFakeEmbyDesktop(env.a, fake)
	env.a.switchMode(pluginMode("emby_test"))

	p := env.a.activePlugin()
	env.a.pluginOpenCardFor(p, plugin.CatalogCard{ID: "mkv-work", Title: "MKV 测试片", ContentKind: "movie"})
	env.wait(t, "MKV direct play opened with embedded subtitle", func() bool {
		return p.player != nil &&
			p.player.mkvAudioNum == 2 &&
			p.player.embedSubNum == 4 &&
			env.tt.HasText("MKV 内嵌中文字幕")
	})

	// Switch DirectPlay MKV audio track to TrackNum 3.
	p.player.audioMenuOpen = true
	env.tt.Frame()
	if err := env.tt.Click("English · EAC3 5.1"); err != nil {
		t.Fatalf("click MKV audio track: %v; texts=%q", err, env.tt.Texts())
	}
	env.wait(t, "MKV audio track switched to 3", func() bool {
		optMu.Lock()
		defer optMu.Unlock()
		return p.player.mkvAudioNum == 3 && len(gotAudioOpts) >= 2 && gotAudioOpts[len(gotAudioOpts)-1] == 3
	})
}

// Opening a 继续观看 card plays the card's own episode, also when it is past the
// first page of its series' list (#1358).
func TestPluginEmbyEpisodeCardPlaysItsEpisode(t *testing.T) {
	t.Parallel()
	env := newPluginTestEnv(t)
	fake := newFakeEmbyDesktopPlugin()
	fake.configured = true
	for i := range 60 {
		id := fmt.Sprintf("ep-%d", i+1)
		fake.episodes = append(fake.episodes, plugin.EpisodeItem{ID: id, Token: id, Number: i + 1, Title: id})
	}
	card := plugin.CatalogCard{ID: "ep-55", Title: "长剧", ContentKind: plugin.ContentKindEpisode}
	fake.detail = plugin.WorkDetail{Card: card}
	fake.stream = plugin.ResolvedStream{StreamURL: "http://emby.local/direct.mp4", URLKind: "mp4"}
	registerFakeEmbyDesktop(env.a, fake)
	env.a.switchMode(pluginMode("emby_test"))

	p := env.a.activePlugin()
	env.a.pluginOpenCardFor(p, card)
	env.wait(t, "the whole series is listed at the card's episode", func() bool {
		return p.player != nil && len(p.player.episodes) == 60 && p.player.epIdx == 54
	})
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.resolveCalls) != 1 || fake.resolveCalls[0].Token != "ep-55" {
		t.Fatalf("resolve calls = %+v, want only ep-55", fake.resolveCalls)
	}
}

// History from before #1351 reads like today's, and a film has no episode.
func TestPluginEmbyContinueRailEpisodeTitles(t *testing.T) {
	t.Parallel()
	env := newPluginTestEnv(t)
	fake := newFakeEmbyDesktopPlugin()
	fake.configured = true
	registerFakeEmbyDesktop(env.a, fake)
	env.a.switchMode(pluginMode("emby_test"))
	p := env.a.activePlugin()
	for _, e := range []plugin.HistoryEntry{
		{VariantID: "e1", Title: "兰香如故", ContentKind: "episode", EpisodeNum: 1, EpisodeTitle: "E01 第 1 集 · 35%", PositionSec: 65},
		{VariantID: "e3", EpisodeID: "e3", Title: "择日飞升", ContentKind: "episode", EpisodeNum: 1, EpisodeTitle: "E01 第 1 集", Remarks: "S02E01 · 第 1 集 · 35%", PositionSec: 68},
		{VariantID: "e2", Title: "漫长的季节", ContentKind: "episode", EpisodeNum: 1, EpisodeTitle: "第1季 第1集 事故", PositionSec: 66},
		{VariantID: "m1", Title: "舒马赫1994", ContentKind: "movie", EpisodeNum: 1, EpisodeTitle: "舒马赫1994 · 35%", PositionSec: 67},
	} {
		p.hist.Put(e)
	}
	env.wait(t, "the 继续观看 rail", func() bool { return env.tt.HasText("继续观看") })
	for _, want := range []string{"第1集 · 01:05", "第1季 第1集 事故 · 01:06", "01:07", "第2季 第1集 · 01:08"} {
		if !slices.Contains(env.tt.Texts(), want) {
			t.Errorf("rail lacks %q: %q", want, env.tt.Texts())
		}
	}
}

// The player says season and episode; the drawer's cells, under their season,
// say the episode alone.
func TestPluginEmbyPlayerEpisodeTitles(t *testing.T) {
	t.Parallel()
	env := newPluginTestEnv(t)
	fake := newFakeEmbyDesktopPlugin()
	fake.configured = true
	fake.episodes = []plugin.EpisodeItem{
		{ID: "a", Number: 1, Track: "第 1 季", Title: "第1季 第1集 事故", Token: "a"},
		{ID: "b", Number: 2, Track: "第 1 季", Title: "第1季 第2集 一个很长很长的集名", Token: "b"},
		{ID: "c", Number: 1, Track: "第 2 季", Title: "第2季 第1集", Token: "c"},
	}
	fake.stream = plugin.ResolvedStream{StreamURL: "http://emby.local/direct.mp4", URLKind: "mp4"}
	registerFakeEmbyDesktop(env.a, fake)
	env.a.switchMode(pluginMode("emby_test"))
	env.a.pluginOpenCardFor(env.a.activePlugin(), plugin.CatalogCard{ID: "s", Title: "漫长的季节", ContentKind: "series"})
	env.wait(t, "the player", func() bool { return env.tt.HasText("第1季 第1集 事故") })
	texts := env.tt.Texts()
	if !slices.Contains(texts, "第1集") || !slices.Contains(texts, "第2集") {
		t.Fatalf("drawer cells: %q", texts)
	}
}

func TestHubPluginEpisodeLine(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		it   hub.Item
		want string
	}{
		{hub.Item{Source: "emby", Title: "兰香如故", Author: "共 30 集", Episode: 1, EpisodeTitle: "第2季 第1集 事故"}, "共 30 集 · 第2季 第1集 事故"},
		{hub.Item{Source: "emby", Title: "兰香如故", Author: "S02E01 · 第 1 集 · 35%", Episode: 1}, "第2季 第1集"},
		{hub.Item{Source: "emby", Title: "舒马赫1994", Author: "4K HDR", Episode: 1, ContentKind: "movie"}, "4K HDR"},
	} {
		if got := hubItemSub(tc.it); got != tc.want {
			t.Errorf("hubItemSub(%+v) = %q, want %q", tc.it, got, tc.want)
		}
	}
}

// The rail and the player show the plugin's type; history saved before it had
// one takes it from the home page. A film's drawer counts no episodes (#1352).
func TestPluginEmbyKindLabels(t *testing.T) {
	t.Parallel()
	env := newPluginTestEnv(t)
	fake := newFakeEmbyDesktopPlugin()
	fake.configured = true
	film := plugin.CatalogCard{ID: "f", Title: "舒马赫1994", ContentKind: "movie", KindLabel: "纪录片"}
	fake.detail = plugin.WorkDetail{Card: film}
	fake.episodes = []plugin.EpisodeItem{{ID: "f", Token: "f", Number: 1, Title: "正片"}}
	fake.stream = plugin.ResolvedStream{StreamURL: "http://emby.local/direct.mp4", URLKind: "mp4"}
	registerFakeEmbyDesktop(env.a, fake)
	env.a.switchMode(pluginMode("emby_test"))
	p := env.a.activePlugin()
	env.wait(t, "home", func() bool { return p.homeLoaded && !p.homeLoading })
	p.homeSections = []plugin.FeedSection{{ID: "x", Title: "x", Cards: []plugin.CatalogCard{{ID: "e", WorkID: "s", Title: "沧元图", ContentKind: "episode", KindLabel: "动漫"}}}}
	p.hist.Put(plugin.HistoryEntry{VariantID: "s", Title: "沧元图", ContentKind: "series", EpisodeNum: 1, PositionSec: 9})
	env.tt.Frame()
	if n := strings.Count(strings.Join(env.tt.Texts(), "\n"), "动漫"); n != 2 {
		t.Fatalf("动漫 shown %d times, want on the old entry and the card: %q", n, env.tt.Texts())
	}

	env.a.pluginOpenCardFor(p, film)
	env.wait(t, "the film", func() bool { return p.player != nil && len(p.player.episodes) == 1 && env.tt.HasText("纪录片") })
	if env.tt.HasText("共 1 集") {
		t.Fatalf("a film counts episodes: %q", env.tt.Texts())
	}
	env.a.pluginCheckpointFor(p, true)
	if e, _ := p.hist.Get("f"); e.KindLabel != "纪录片" {
		t.Fatalf("history entry = %+v, want its type kept", e)
	}
}
