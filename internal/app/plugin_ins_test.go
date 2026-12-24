package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"douyin/internal/media"
	"douyin/internal/plugin"
)

func installInsAppPlugin(t *testing.T, a *app, baseURL string) *pluginApp {
	t.Helper()
	reg := a.ensurePluginRegistry()
	bundle, ok := plugin.BuiltinBundle("ins")
	if !ok {
		t.Fatal("missing builtin ins bundle")
	}
	if _, err := reg.Install(bundle); err != nil {
		t.Fatalf("Install(ins): %v", err)
	}
	inst, err := reg.Open("ins")
	if err != nil {
		t.Fatalf("Open(ins): %v", err)
	}
	if err := inst.Reconfigure(plugin.RuntimeConfig{
		BaseURL:    baseURL,
		ProfileDir: t.TempDir(),
		Direct:     true,
	}); err != nil {
		t.Fatalf("Reconfigure(ins): %v", err)
	}
	m := inst.Manifest()
	internPluginManifest(m)
	p := a.ensurePlugin("ins")
	if p == nil {
		t.Fatal("ensurePlugin(ins) returned nil")
	}
	// A page still loading as the test ends saves the plugin's state once more,
	// into ProfileDir as it is removed: it ends first.
	t.Cleanup(func() {
		loading := func() bool {
			if p.authLoading || p.wf.chansBusy {
				return true
			}
			for _, l := range p.wf.lists {
				if l.loading {
					return true
				}
			}
			return false
		}
		drainPostedUntil(t, a, giveUp, func() bool { return !loading() })
	})
	return p
}

func TestPluginInsPastedPhotoURLTransitionsToGallery(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	const shortcode = "DC1a2b3c4d5"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/graphql/query" {
			http.NotFound(w, r)
			return
		}
		var vars struct {
			Shortcode string `json:"shortcode"`
		}
		_ = json.Unmarshal([]byte(r.URL.Query().Get("variables")), &vars)
		if vars.Shortcode != shortcode {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"xdt_shortcode_media": map[string]any{
					"__typename":  "GraphSidecar",
					"shortcode":   shortcode,
					"dimensions":  map[string]any{"width": 1080, "height": 1350},
					"display_url": "https://scontent.cdninstagram.com/p/cover.jpg",
					"edge_media_to_caption": map[string]any{
						"edges": []map[string]any{
							{"node": map[string]any{"text": "Alpine sunrise carousel #photography"}},
						},
					},
					"edge_media_preview_like": map[string]any{"count": 1280},
					"owner": map[string]any{
						"id":              "1001",
						"username":        "natgeo",
						"full_name":       "National Geographic",
						"profile_pic_url": "https://scontent.cdninstagram.com/avatar/natgeo.jpg",
					},
					"edge_sidecar_to_children": map[string]any{
						"edges": []map[string]any{
							{
								"node": map[string]any{
									"__typename":  "GraphImage",
									"display_url": "https://scontent.cdninstagram.com/p/slide-1.jpg",
									"dimensions":  map[string]any{"width": 1080, "height": 1350},
								},
							},
							{
								"node": map[string]any{
									"__typename":  "GraphImage",
									"display_url": "https://scontent.cdninstagram.com/p/slide-2.jpg",
									"dimensions":  map[string]any{"width": 1080, "height": 1350},
								},
							},
						},
					},
				},
			},
		})
	}))
	defer srv.Close()

	env := newPluginTestEnv(t)
	a := env.a
	p := installInsAppPlugin(t, a, srv.URL)
	a.mode = p.mode()

	a.pluginSearchFor(p, "https://www.instagram.com/p/"+shortcode+"/?igsh=xyz")

	drainPostedUntil(t, a, 5*time.Second, func() bool {
		top := p.top()
		return top != nil && (top.kind == pluginPageGallery || (top.kind == pluginPagePlayer && top.player != nil && top.player.errMsg != ""))
	})

	top := p.top()
	if top == nil || top.kind != pluginPageGallery {
		errMsg := ""
		if top != nil && top.player != nil {
			errMsg = top.player.errMsg
		}
		t.Fatalf("expected transition to pluginPageGallery, got page=%+v playerErr=%q", top, errMsg)
	}
	if p.player != nil {
		t.Fatal("expected p.player to be cleared after transitioning to gallery")
	}
	if top.gallery == nil || top.gallery.err != "" {
		t.Fatalf("unexpected gallery state: %+v", top.gallery)
	}
	if len(top.gallery.images) != 2 {
		t.Fatalf("gallery images = %d, want 2: %+v", len(top.gallery.images), top.gallery.images)
	}
	if top.gallery.images[0].URL != "https://scontent.cdninstagram.com/p/slide-1.jpg" ||
		top.gallery.images[1].URL != "https://scontent.cdninstagram.com/p/slide-2.jpg" {
		t.Fatalf("unexpected gallery image URLs: %+v", top.gallery.images)
	}
	if top.gallery.detail == nil || top.gallery.detail.Card.ContentKind != plugin.ContentKindGallery {
		t.Fatalf("unexpected gallery detail: %+v", top.gallery.detail)
	}
	if top.gallery.detail.Social == nil || top.gallery.detail.Social.AuthorName != "National Geographic" {
		t.Fatalf("unexpected gallery detail social: %+v", top.gallery.detail.Social)
	}
}

func TestPluginInsReelPlaybackFailoverAndPreload(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	const (
		reelA = "DC2reelVidA"
		reelB = "DC2reelVidB"
		galC  = "DC2galleryC"
	)

	var mu sync.Mutex
	var fetchedCodes, opened []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/graphql/query" {
			http.NotFound(w, r)
			return
		}
		var vars struct {
			Shortcode string `json:"shortcode"`
		}
		_ = json.Unmarshal([]byte(r.URL.Query().Get("variables")), &vars)
		mu.Lock()
		fetchedCodes = append(fetchedCodes, vars.Shortcode)
		mu.Unlock()

		tag := "a"
		if vars.Shortcode == reelB {
			tag = "b"
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"data":{"xdt_shortcode_media":{
			"__typename":"GraphVideo",
			"shortcode":%[1]q,
			"is_video":true,
			"video_duration":30,
			"dimensions":{"width":1080,"height":1920},
			"display_url":"https://scontent.cdninstagram.com/p/%[2]s.jpg",
			"edge_media_to_caption":{"edges":[{"node":{"text":"Reel %[2]s"}}]},
			"owner":{"id":"1001","username":"natgeo","full_name":"National Geographic"},
			"video_versions":[
				{"width":720,"height":1280,"url":"https://ok/%[2]s/720.mp4"},
				{"width":1080,"height":1920,"url":"https://bad/%[2]s/1080-main.mp4"},
				{"width":1080,"height":1920,"url":"https://ok/%[2]s/1080-backup.mp4"}
			]
		}}}`, vars.Shortcode, tag)
	}))
	defer srv.Close()

	env := newPluginTestEnv(t)
	a := env.a
	p := installInsAppPlugin(t, a, srv.URL)
	if !pluginIsWaterfall(p) {
		t.Fatal("expected ins plugin to be recognized as waterfall")
	}
	a.mode = p.mode()
	a.volume, a.muted = 0.7, false
	a.openPluginStream = func(_ context.Context, url string, opts media.StreamOptions, _ bool) (players, error) {
		mu.Lock()
		opened = append(opened, url)
		mu.Unlock()
		if opts.Headers["Referer"] != "https://www.instagram.com/" {
			t.Errorf("missing Instagram playback Referer header for %s: %+v", url, opts.Headers)
		}
		if strings.HasPrefix(url, "https://bad/") || url == "https://ok/b/1080-backup.mp4" {
			return players{}, errors.New("stream unavailable")
		}
		vp := newFakePluginClockVideo(time.Minute)
		vp.SetMuted(true)
		return players{vp: vp}, nil
	}

	p.wf.seq = &pluginCardList{
		items: []plugin.CatalogCard{
			{ID: "ins:" + reelA, Title: "Reel A", Playable: true},
			{ID: "ins:" + reelB, Title: "Reel B", Playable: true},
			{ID: "ins:" + galC, Title: "Gallery C", ContentKind: plugin.ContentKindGallery},
		},
	}

	waitVideo := func(wantURL string) {
		t.Helper()
		drainPostedUntil(t, a, 5*time.Second, func() bool {
			return p.player != nil && p.player.detailLoaded && !p.player.loading && (p.player.pl.vp != nil || p.player.errMsg != "")
		})
		pl := p.player
		if pl.stream.StreamURL != wantURL || len(pl.lines) != 2 {
			t.Fatalf("stream = %q, lines=%d err=%q, want %q", pl.stream.StreamURL, len(pl.lines), pl.errMsg, wantURL)
		}
		v := pl.pl.vp.(*fakePluginClockVideo)
		if !v.Playing() || v.muted || v.vol != a.volume {
			t.Fatalf("playing=%v muted=%v vol=%v", v.Playing(), v.muted, v.vol)
		}
	}

	a.pluginOpenCardFor(p, p.wf.seq.items[0])
	waitVideo("https://ok/a/1080-backup.mp4")

	for range 3 {
		a.pluginTick(p, p.player, 2*time.Second, time.Minute)
	}
	drainPostedUntil(t, a, 5*time.Second, func() bool { return !p.preloadingNote })

	mu.Lock()
	afterPreload := slices.Clone(fetchedCodes)
	mu.Unlock()
	if !slices.Contains(afterPreload, reelA) || !slices.Contains(afterPreload, reelB) {
		t.Fatalf("expected reelA and preloaded reelB to be fetched, got %v", afterPreload)
	}

	a.pluginNoteStep(p, "ins:"+reelA, 1)
	waitVideo("https://ok/b/720.mp4")

	a.pluginTick(p, p.player, 2*time.Second, time.Minute)
	if p.preloadingNote {
		t.Fatal("must not preload a gallery card")
	}

	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(opened, []string{
		"https://bad/a/1080-main.mp4",
		"https://ok/a/1080-backup.mp4",
		"https://bad/b/1080-main.mp4",
		"https://ok/b/1080-backup.mp4",
		"https://ok/b/720.mp4",
	}) {
		t.Fatalf("unexpected opened stream sequence: %v", opened)
	}
}

func TestPluginInsClipboardAndOmniboxRouting(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	clipCases := []struct {
		raw      string
		wantCand string
		wantPlat string
		wantOK   bool
	}{
		{
			raw:      "https://www.instagram.com/reel/DC1a2b3c4d5/",
			wantCand: "https://www.instagram.com/reel/DC1a2b3c4d5/",
			wantPlat: "Instagram",
			wantOK:   true,
		},
		{
			raw:      "Check this post https://instagr.am/p/DC1a2b3c4d5/",
			wantCand: "https://instagr.am/p/DC1a2b3c4d5/",
			wantPlat: "Instagram",
			wantOK:   true,
		},
		{
			raw:      "www.instagram.com/p/DC1a2b3c4d5/",
			wantCand: "https://www.instagram.com/p/DC1a2b3c4d5/",
			wantPlat: "Instagram",
			wantOK:   true,
		},
	}
	for _, tc := range clipCases {
		cand, plat, ok := browserMatchClipboardURL(tc.raw)
		if ok != tc.wantOK || cand != tc.wantCand || plat != tc.wantPlat {
			t.Errorf("browserMatchClipboardURL(%q) = (%q, %q, %v), want (%q, %q, %v)",
				tc.raw, cand, plat, ok, tc.wantCand, tc.wantPlat, tc.wantOK)
		}
	}

	const shortcode = "DC1a2b3c4d5"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/graphql/query" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"xdt_shortcode_media": map[string]any{
					"__typename":  "GraphImage",
					"shortcode":   shortcode,
					"display_url": "https://scontent.cdninstagram.com/p/omnibox.jpg",
					"dimensions":  map[string]any{"width": 1080, "height": 1080},
					"owner":       map[string]any{"id": "1001", "username": "natgeo", "full_name": "National Geographic"},
				},
			},
		})
	}))
	defer srv.Close()

	env := newPluginTestEnv(t)
	a := env.a
	a.setBrowserMode(true)
	_ = installInsAppPlugin(t, a, srv.URL)

	nt := a.openNewBrowserTab()
	if !a.browserOpenOmnibox("https://www.instagram.com/p/"+shortcode+"/", false) {
		t.Fatal("browserOpenOmnibox returned false for Instagram URL")
	}

	if nt.kind != browserTabMode || nt.mode != pluginMode("ins") {
		t.Fatalf("expected tab routed to ins plugin mode, got kind=%v mode=%v", nt.kind, nt.mode)
	}
	if nt.customTitle != "Instagram" {
		t.Fatalf("tab customTitle = %q, want Instagram", nt.customTitle)
	}

	drainPostedUntil(t, a, 5*time.Second, func() bool {
		ap := a.plugins["ins"]
		if ap == nil {
			return false
		}
		top := ap.top()
		return top != nil && top.kind == pluginPageGallery && top.gallery != nil && len(top.gallery.images) == 1
	})
}

func newInsWebSignFixtureServer(t *testing.T) *httptest.Server {
	t.Helper()
	hasSession := func(r *http.Request) bool {
		ck, err := r.Cookie("sessionid")
		return err == nil && strings.TrimSpace(ck.Value) != ""
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		signedIn := hasSession(r)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/accounts/current_user/":
			if !signedIn {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"message":"login_required","require_login":true,"status":"fail"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"user": map[string]any{
					"pk":        "9001",
					"username":  "ig_tester",
					"full_name": "IG Tester",
				},
			})

		case "/api/v1/feed/timeline/":
			if !signedIn {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"message":"login_required","require_login":true,"status":"fail"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"feed_items": []map[string]any{
					{
						"media_or_ad": map[string]any{
							"pk":         "6001",
							"code":       "DC6followT1",
							"media_type": 1,
							"like_count": 777,
							"caption":    map[string]any{"text": "Following timeline post"},
							"user": map[string]any{
								"pk":        "1001",
								"username":  "natgeo",
								"full_name": "National Geographic",
							},
							"image_versions2": map[string]any{
								"candidates": []map[string]any{
									{"url": "https://scontent.cdninstagram.com/p/follow-1.jpg", "width": 1080, "height": 1080},
								},
							},
						},
					},
				},
				"more_available": false,
			})

		case "/api/v1/discover/web/explore_grid/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sectional_items": []map[string]any{
					{
						"layout_content": map[string]any{
							"medias": []map[string]any{
								{
									"media": map[string]any{
										"pk":         "7001",
										"code":       "DC7explore1",
										"media_type": 1,
										"like_count": 120,
										"caption":    map[string]any{"text": "Explore post"},
										"user": map[string]any{
											"pk":        "1001",
											"username":  "natgeo",
											"full_name": "National Geographic",
										},
										"image_versions2": map[string]any{
											"candidates": []map[string]any{
												{"url": "https://scontent.cdninstagram.com/p/explore-1.jpg", "width": 1080, "height": 1080},
											},
										},
									},
								},
							},
						},
					},
				},
				"more_available": false,
			})

		case "/api/v1/users/web_profile_info/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"user": map[string]any{
						"id":        "1001",
						"username":  "natgeo",
						"full_name": "National Geographic",
						"edge_owner_to_timeline_media": map[string]any{
							"page_info": map[string]any{"has_next_page": false, "end_cursor": ""},
							"edges": []map[string]any{
								{
									"node": map[string]any{
										"__typename":  "GraphImage",
										"id":          "7001",
										"shortcode":   "DC7explore1",
										"dimensions":  map[string]any{"width": 1080, "height": 1080},
										"display_url": "https://scontent.cdninstagram.com/p/explore-1.jpg",
										"edge_media_to_caption": map[string]any{
											"edges": []map[string]any{
												{"node": map[string]any{"text": "Guest explore post"}},
											},
										},
										"edge_media_preview_like": map[string]any{"count": 120},
										"owner": map[string]any{
											"id":        "1001",
											"username":  "natgeo",
											"full_name": "National Geographic",
										},
									},
								},
							},
						},
					},
				},
			})

		default:
			http.NotFound(w, r)
		}
	}))
}

func stubPluginWebSignHooks(
	t *testing.T,
	available bool,
	headless bool,
	pollInterval time.Duration,
	readFn func(*mygo.Session, string) ([]mygo.Cookie, error),
) {
	t.Helper()
	oldAvail := pluginWebSignAvailableFn
	oldHeadless := pluginWebSignHeadlessPoll
	oldPoll := pluginWebSignPollInterval
	oldRead := pluginWebSignReadCookiesFn
	t.Cleanup(func() {
		pluginWebSignAvailableFn = oldAvail
		pluginWebSignHeadlessPoll = oldHeadless
		pluginWebSignPollInterval = oldPoll
		pluginWebSignReadCookiesFn = oldRead
	})
	pluginWebSignAvailableFn = func() bool { return available }
	pluginWebSignHeadlessPoll = headless
	pluginWebSignPollInterval = pollInterval
	if readFn != nil {
		pluginWebSignReadCookiesFn = readFn
	}
}

func hasChannelID(chans []plugin.ChannelSpec, id string) bool {
	for _, ch := range chans {
		if ch.ID == id {
			return true
		}
	}
	return false
}

func TestPluginInsWebSignDialogDefaultsAndSettingsRow(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	srv := newInsWebSignFixtureServer(t)
	defer srv.Close()

	stubPluginWebSignHooks(t, true, true, time.Hour, func(*mygo.Session, string) ([]mygo.Cookie, error) {
		return nil, nil
	})

	env := newPluginTestEnv(t)
	a, tt := env.a, env.tt
	t.Cleanup(a.pluginsClose)
	p := installInsAppPlugin(t, a, srv.URL)
	a.mode = p.mode()

	a.settingsOpen = true
	a.settingsPage = settingsChannels
	tt.Frame()
	for _, want := range []string{"Instagram账号", "未登录", "登录Instagram"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("settings account row missing %q; texts=%q", want, tt.Texts())
		}
	}

	if err := tt.Click("登录Instagram"); err != nil {
		t.Fatalf("click 登录Instagram: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if a.settingsOpen || !p.authOpen || p.authByCookie {
		t.Fatalf("expected 网页登录 dialog open from settings, settingsOpen=%v authOpen=%v authByCookie=%v",
			a.settingsOpen, p.authOpen, p.authByCookie)
	}
	for _, want := range []string{"登录Instagram", "网页登录", "导入 Cookie"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("dialog missing %q; texts=%q", want, tt.Texts())
		}
	}
	if _, hasOld := tt.Find("Instagram会话与额度"); hasOld {
		t.Fatalf("unexpected legacy 会话与额度 dialog; texts=%q", tt.Texts())
	}

	if err := tt.Click("导入 Cookie"); err != nil {
		t.Fatalf("click 导入 Cookie: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if !p.authByCookie || p.webSign.cancel != nil {
		t.Fatalf("expected 导入 Cookie tab to stop webSign, authByCookie=%v cancel=%v", p.authByCookie, p.webSign.cancel != nil)
	}
	if _, ok := tt.Find("保存会话"); !ok {
		t.Fatalf("导入 Cookie tab missing 保存会话; texts=%q", tt.Texts())
	}

	if err := tt.Click("网页登录"); err != nil {
		t.Fatalf("click 网页登录: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if p.authByCookie || p.webSign.cancel == nil {
		t.Fatalf("expected switching back to 网页登录 to restart poller, authByCookie=%v cancel=%v", p.authByCookie, p.webSign.cancel != nil)
	}

	p.authOpen = false
	tt.Frame()
	if p.webSign.cancel != nil {
		t.Fatal("closing dialog must stop webSign")
	}

	if err := tt.Click("登录"); err != nil {
		t.Fatalf("click top-right 登录 pill: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if !p.authOpen || p.authByCookie {
		t.Fatalf("top-right 登录 pill did not open 网页登录 default, authOpen=%v authByCookie=%v", p.authOpen, p.authByCookie)
	}
	for _, want := range []string{"登录Instagram", "网页登录", "导入 Cookie"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("dialog from pill missing %q; texts=%q", want, tt.Texts())
		}
	}
	if _, hasOld := tt.Find("Instagram会话与额度"); hasOld {
		t.Fatalf("unexpected legacy 会话与额度 dialog from pill; texts=%q", tt.Texts())
	}
}

func TestPluginInsWebSignAutoHarvestAndWaterfallRefresh(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	srv := newInsWebSignFixtureServer(t)
	defer srv.Close()

	var (
		cookieMu   sync.Mutex
		phase      int
		guestPolls atomic.Int32
	)
	stubPluginWebSignHooks(t, true, true, 15*time.Millisecond, func(_ *mygo.Session, domain string) ([]mygo.Cookie, error) {
		if domain != "instagram.com" {
			t.Errorf("unexpected webSign cookie domain %q", domain)
		}
		cookieMu.Lock()
		p := phase
		cookieMu.Unlock()
		switch p {
		case 0:
			return nil, nil
		case 1:
			guestPolls.Add(1)
			return []mygo.Cookie{
				{Name: "csrftoken", Value: "g1"},
				{Name: "mid", Value: "m1"},
			}, nil
		default:
			return []mygo.Cookie{
				{Name: "csrftoken", Value: "c2"},
				{Name: "mid", Value: "m1"},
				{Name: "ds_user_id", Value: "9001"},
				{Name: "sessionid", Value: "9001%3Asecret"},
			}, nil
		}
	})

	env := newPluginTestEnv(t)
	a, tt := env.a, env.tt
	t.Cleanup(a.pluginsClose)
	p := installInsAppPlugin(t, a, srv.URL)
	a.mode = p.mode()

	p.wf.chanID = "explore"
	p.wf.tab = map[string]string{"explore": "following"}
	a.pluginEnsureLoadedFor(p)
	env.wait(t, "guest following error", func() bool {
		if !p.authChecked {
			return false
		}
		a.pluginEnsureLoadedFor(p)
		l := p.wf.lists["explore\x00following"]
		return l != nil && !l.loading && l.err != "" && !p.wf.chansBusy && p.wf.chansAuth == 1
	})
	if hasChannelID(p.wf.chans, "me") {
		t.Fatalf("guest channels unexpectedly include me: %+v", p.wf.chans)
	}

	a.pluginOpenAuth(p)
	env.wait(t, "webSign ready", func() bool {
		return p.webSign.cancel != nil && p.webSign.status != "正在准备网页登录…"
	})

	cookieMu.Lock()
	phase = 1
	cookieMu.Unlock()
	env.wait(t, "guest cookie polls", func() bool {
		return guestPolls.Load() >= 2
	})
	tt.Frame()
	if !p.authOpen || p.authInfo.SignedIn || p.webSign.err != "" || p.webSign.cancel == nil {
		t.Fatalf("guest cookies must be silently ignored: authOpen=%v signedIn=%v err=%q cancel=%v",
			p.authOpen, p.authInfo.SignedIn, p.webSign.err, p.webSign.cancel != nil)
	}

	cookieMu.Lock()
	phase = 2
	cookieMu.Unlock()
	env.wait(t, "auto-harvest sign-in", func() bool {
		return !p.authOpen && p.authInfo.SignedIn
	})
	if p.authInfo.Nickname != "ig_tester" || p.authInfo.UserID != "9001" {
		t.Fatalf("unexpected signed-in AuthInfo: %+v", p.authInfo)
	}
	if p.webSign.cancel != nil || p.webSign.view != nil {
		t.Fatal("webSign must stop after completing sign-in")
	}
	if _, ok := tt.Find("已登录Instagram：ig_tester"); !ok {
		t.Fatalf("missing signed-in toast; texts=%q", tt.Texts())
	}

	env.wait(t, "signed-in waterfall refresh", func() bool {
		l := p.wf.lists["explore\x00following"]
		return !p.wf.chansBusy && p.wf.chansAuth == 2 && hasChannelID(p.wf.chans, "me") &&
			l != nil && !l.loading && l.err == "" && len(l.items) == 1
	})
	if got := p.wf.lists["explore\x00following"].items[0].ID; got != "ins:DC6followT1" {
		t.Fatalf("reloaded following item = %q, want ins:DC6followT1", got)
	}
}

func TestPluginInsWebSignManualCheckFallbackAndLogout(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	srv := newInsWebSignFixtureServer(t)
	defer srv.Close()

	stubPluginWebSignHooks(t, true, true, time.Hour, func(*mygo.Session, string) ([]mygo.Cookie, error) {
		return []mygo.Cookie{
			{Name: "csrftoken", Value: "g1"},
			{Name: "mid", Value: "m1"},
		}, nil
	})

	env := newPluginTestEnv(t)
	a, tt := env.a, env.tt
	t.Cleanup(a.pluginsClose)
	p := installInsAppPlugin(t, a, srv.URL)
	a.mode = p.mode()

	a.pluginOpenAuth(p)
	env.wait(t, "manual check dialog ready", func() bool {
		return p.webSign.cancel != nil && p.webSign.status != "正在准备网页登录…"
	})
	tt.Frame()

	if err := tt.Click("检查登录"); err != nil {
		t.Fatalf("click 检查登录: %v; texts=%q", err, tt.Texts())
	}
	env.wait(t, "manual check missing session", func() bool {
		return !p.webSign.busy && p.webSign.status == "尚未检测到登录态，请先在下方页面完成登录"
	})
	tt.Frame()
	if !p.authOpen || p.authInfo.SignedIn {
		t.Fatalf("manual check without sessionid should keep dialog open, authOpen=%v signedIn=%v", p.authOpen, p.authInfo.SignedIn)
	}
	if _, ok := tt.Find("尚未检测到登录态，请先在下方页面完成登录"); !ok {
		t.Fatalf("missing manual check guidance; texts=%q", tt.Texts())
	}

	p.authOpen = false
	tt.Frame()

	pluginWebSignAvailableFn = func() bool { return false }
	pluginWebSignHeadlessPoll = false
	a.pluginOpenAuth(p)
	tt.Frame()
	if _, ok := tt.Find("当前环境不支持内置网页登录，请切换至导入 Cookie 或在浏览器登录"); !ok {
		t.Fatalf("missing unavailable WebView fallback guidance; texts=%q", tt.Texts())
	}
	if p.webSign.cancel != nil {
		t.Fatal("unavailable WebView must not start poller")
	}

	if err := tt.Click("导入 Cookie"); err != nil {
		t.Fatalf("switch to 导入 Cookie: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	p.cookieDraft = "csrftoken=c2; ds_user_id=9001; sessionid=9001%3Asecret"
	if err := tt.Click("保存会话"); err != nil {
		t.Fatalf("click 保存会话: %v; texts=%q", err, tt.Texts())
	}
	env.wait(t, "cookie import sign-in", func() bool {
		return !p.authOpen && p.authInfo.SignedIn && !p.wf.chansBusy && p.wf.chansAuth == 2 && hasChannelID(p.wf.chans, "me")
	})
	if _, ok := tt.Find("已登录Instagram：ig_tester"); !ok {
		t.Fatalf("missing cookie import signed-in toast; texts=%q", tt.Texts())
	}

	oldRead, oldDel := overseasCookies, deleteOverseasCookie
	t.Cleanup(func() { overseasCookies, deleteOverseasCookie = oldRead, oldDel })
	var (
		clearMu      sync.Mutex
		queriedSites []string
		deletedNames []string
	)
	overseasCookies = func(_ *mygo.Session, site string) ([]mygo.Cookie, error) {
		clearMu.Lock()
		queriedSites = append(queriedSites, site)
		clearMu.Unlock()
		return []mygo.Cookie{
			{Name: "sessionid", Value: "9001%3Asecret", Domain: ".instagram.com"},
			{Name: "csrftoken", Value: "c2", Domain: ".instagram.com"},
		}, nil
	}
	deleteOverseasCookie = func(_ mygo.CookiesModule, ck mygo.Cookie) error {
		clearMu.Lock()
		deletedNames = append(deletedNames, ck.Name)
		clearMu.Unlock()
		return nil
	}

	p.wf.chanID = "me"
	a.pluginLogoutFor(p)
	env.wait(t, "logout and channel reset", func() bool {
		return !p.logoutBusy && !p.authInfo.SignedIn && !p.wf.chansBusy && p.wf.chansAuth == 1
	})
	if p.wf.chanID == "me" {
		t.Fatal("logout must reset waterfall chanID away from me")
	}
	if hasChannelID(p.wf.chans, "me") {
		t.Fatalf("logout must drop me channel, got %+v", p.wf.chans)
	}

	clearMu.Lock()
	sites := slices.Clone(queriedSites)
	deleted := slices.Clone(deletedNames)
	clearMu.Unlock()
	if !slices.Contains(sites, "instagram.com") {
		t.Fatalf("logout did not clear instagram.com cookies; queried=%v", sites)
	}
	if !slices.Contains(deleted, "sessionid") {
		t.Fatalf("logout did not delete sessionid cookie; deleted=%v", deleted)
	}
}

func TestPluginInsWebSignIgnoresVolatileCookieChurn(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	var authCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/accounts/current_user/":
			authCalls.Add(1)
			ck, err := r.Cookie("sessionid")
			if err != nil || ck.Value != "9001%3Agood" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"message":"login_required","require_login":true,"status":"fail"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"user": map[string]any{
					"pk":        "9001",
					"username":  "ig_tester",
					"full_name": "IG Tester",
				},
			})

		case "/api/v1/feed/timeline/":
			_ = json.NewEncoder(w).Encode(map[string]any{"feed_items": []any{}, "more_available": false})

		case "/api/v1/discover/topical_explore/", "/api/v1/discover/web/explore_grid/":
			_ = json.NewEncoder(w).Encode(map[string]any{"sectional_items": []any{}, "more_available": false})

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var (
		phase         atomic.Int32
		volatilePolls atomic.Int32
		churnPolls    atomic.Int32
	)
	stubPluginWebSignHooks(t, true, true, 15*time.Millisecond, func(_ *mygo.Session, _ string) ([]mygo.Cookie, error) {
		switch phase.Load() {
		case 0:
			n := volatilePolls.Add(1)
			wd, rur := "960x720", "RVA"
			if n%2 == 0 {
				wd, rur = "1024x768", "EAG"
			}
			return []mygo.Cookie{
				{Name: "wd", Value: wd},
				{Name: "dpr", Value: "2"},
				{Name: "rur", Value: rur},
			}, nil
		case 1:
			n := churnPolls.Add(1)
			wd, rur := "960x720", "RVA"
			if n%2 == 0 {
				wd, rur = "1024x768", "EAG"
			}
			return []mygo.Cookie{
				{Name: "csrftoken", Value: "c1"},
				{Name: "ds_user_id", Value: "9001"},
				{Name: "sessionid", Value: "bad_1"},
				{Name: "wd", Value: wd},
				{Name: "dpr", Value: "2"},
				{Name: "rur", Value: rur},
			}, nil
		default:
			return []mygo.Cookie{
				{Name: "csrftoken", Value: "c2"},
				{Name: "ds_user_id", Value: "9001"},
				{Name: "sessionid", Value: "9001%3Agood"},
				{Name: "wd", Value: "1024x768"},
				{Name: "dpr", Value: "2"},
				{Name: "rur", Value: "EAG"},
			}, nil
		}
	})

	env := newPluginTestEnv(t)
	a, tt := env.a, env.tt
	t.Cleanup(a.pluginsClose)
	p := installInsAppPlugin(t, a, srv.URL)
	a.mode = p.mode()

	a.pluginOpenAuth(p)
	env.wait(t, "volatile-only cookie polls", func() bool {
		return p.webSign.cancel != nil && volatilePolls.Load() >= 4
	})
	if got := authCalls.Load(); got != 0 {
		t.Fatalf("purely volatile cookies triggered AuthStatus %d times, want 0", got)
	}

	phase.Store(1)
	env.wait(t, "first failed AuthStatus for bad_1", func() bool {
		return authCalls.Load() == 1 && !p.webSign.busy && p.webSign.status == "登录状态尚未就绪，请继续在页面内完成验证"
	})
	afterFirstFail := churnPolls.Load()
	env.wait(t, "additional volatile churn polls with unchanged bad_1", func() bool {
		return churnPolls.Load() >= afterFirstFail+5
	})
	tt.Frame()
	if got := authCalls.Load(); got != 1 {
		t.Fatalf("volatile wd/rur churn re-triggered AuthStatus: got %d calls, want 1", got)
	}
	if !p.authOpen || p.authInfo.SignedIn {
		t.Fatalf("expected dialog still open after bad_1, authOpen=%v signedIn=%v", p.authOpen, p.authInfo.SignedIn)
	}

	phase.Store(2)
	env.wait(t, "valid sessionid completes sign-in", func() bool {
		return !p.authOpen && p.authInfo.SignedIn
	})
	if got := authCalls.Load(); got != 2 {
		t.Fatalf("AuthStatus call count after valid sessionid = %d, want 2", got)
	}
	if p.authInfo.UserID != "9001" || p.authInfo.Nickname != "ig_tester" {
		t.Fatalf("unexpected signed-in AuthInfo: %+v", p.authInfo)
	}
}

func insTestShortcodePK(code string) string {
	const alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	var id uint64
	for i := 0; i < len(code); i++ {
		idx := strings.IndexByte(alpha, code[i])
		if idx < 0 {
			return ""
		}
		id = id*64 + uint64(idx)
	}
	return fmt.Sprintf("%d", id)
}

func TestPluginInsWebAlignedPagesAndHashtagMentionNavigation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	const (
		homeCode  = "DC8homeGal1"
		hashCode  = "DC8hashPht1"
		reel1Code = "DC8reelVid1"
		reel2Code = "DC8reelVid2"
		caption   = "Alpine sunrise over Zermatt #photography @natgeo"
	)
	homePK := insTestShortcodePK(homeCode)
	hashPK := insTestShortcodePK(hashCode)
	reel1PK := insTestShortcodePK(reel1Code)
	reel2PK := insTestShortcodePK(reel2Code)

	homeMedia := map[string]any{
		"pk":            homePK,
		"code":          homeCode,
		"media_type":    8,
		"taken_at":      1797500000,
		"like_count":    4210,
		"comment_count": 88,
		"caption":       map[string]any{"text": caption},
		"location":      map[string]any{"name": "Zermatt"},
		"user": map[string]any{
			"pk":              "1001",
			"username":        "natgeo",
			"full_name":       "National Geographic",
			"profile_pic_url": "https://scontent.cdninstagram.com/avatar/natgeo.jpg",
		},
		"image_versions2": map[string]any{
			"candidates": []map[string]any{
				{"url": "https://scontent.cdninstagram.com/p/home-cover.jpg", "width": 1080, "height": 1350},
			},
		},
		"carousel_media": []map[string]any{
			{
				"media_type": 1,
				"image_versions2": map[string]any{
					"candidates": []map[string]any{
						{"url": "https://scontent.cdninstagram.com/p/home-1.jpg", "width": 1080, "height": 1350},
					},
				},
			},
			{
				"media_type": 1,
				"image_versions2": map[string]any{
					"candidates": []map[string]any{
						{"url": "https://scontent.cdninstagram.com/p/home-2.jpg", "width": 1080, "height": 1350},
					},
				},
			},
		},
	}

	hashMedia := map[string]any{
		"pk":            hashPK,
		"code":          hashCode,
		"media_type":    1,
		"taken_at":      1797500050,
		"like_count":    510,
		"comment_count": 9,
		"caption":       map[string]any{"text": "Hashtag search hit #photography"},
		"user": map[string]any{
			"pk":        "1001",
			"username":  "natgeo",
			"full_name": "National Geographic",
		},
		"image_versions2": map[string]any{
			"candidates": []map[string]any{
				{"url": "https://scontent.cdninstagram.com/p/hash-1.jpg", "width": 1080, "height": 1080},
			},
		},
	}

	makeReel := func(pk, code, capText, videoURL string) map[string]any {
		return map[string]any{
			"pk":             pk,
			"code":           code,
			"media_type":     2,
			"taken_at":       1797500100,
			"like_count":     9800,
			"comment_count":  120,
			"video_duration": 22.0,
			"caption":        map[string]any{"text": capText},
			"user": map[string]any{
				"pk":        "1001",
				"username":  "natgeo",
				"full_name": "National Geographic",
			},
			"image_versions2": map[string]any{
				"candidates": []map[string]any{
					{"url": "https://scontent.cdninstagram.com/p/" + code + ".jpg", "width": 1080, "height": 1920},
				},
			},
			"video_versions": []map[string]any{
				{"url": videoURL, "width": 1080, "height": 1920},
			},
		}
	}
	reel1Media := makeReel(reel1PK, reel1Code, "Glacier reel one #nature", "https://ok/reel1-1080.mp4")
	reel2Media := makeReel(reel2PK, reel2Code, "Glacier reel two #nature", "https://ok/reel2-1080.mp4")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/accounts/current_user/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"user": map[string]any{
					"pk":        "9001",
					"username":  "ig_tester",
					"full_name": "IG Tester",
				},
			})

		case "/api/v1/feed/timeline/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"feed_items":     []map[string]any{{"media_or_ad": homeMedia}},
				"more_available": false,
			})

		case "/api/v1/media/" + homePK + "/info/":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{homeMedia}})

		case "/api/v1/media/" + reel1PK + "/info/":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{reel1Media}})

		case "/api/v1/media/" + reel2PK + "/info/":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []map[string]any{reel2Media}})

		case "/api/v1/media/" + homePK + "/comments/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"comments": []map[string]any{
					{
						"pk":                 "cm_1",
						"text":               "Great light on the ridge",
						"created_at_utc":     1797500200,
						"comment_like_count": 7,
						"user": map[string]any{
							"pk":        "5001",
							"username":  "alice",
							"full_name": "Alice",
						},
					},
				},
				"has_more_comments": false,
			})

		case "/api/v1/fbsearch/web/top_serp/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"media_grid": map[string]any{
					"sections": []map[string]any{
						{
							"layout_content": map[string]any{
								"medias": []map[string]any{{"media": hashMedia}},
							},
						},
					},
					"has_more": false,
				},
			})

		case "/api/v1/users/web_profile_info/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"user": map[string]any{
						"id":                 "1001",
						"username":           "natgeo",
						"full_name":          "National Geographic",
						"biography":          "Stories from around the globe.",
						"profile_pic_url_hd": "https://scontent.cdninstagram.com/avatar/natgeo-hd.jpg",
						"edge_follow":        map[string]any{"count": 165},
						"edge_followed_by":   map[string]any{"count": 280000},
						"edge_owner_to_timeline_media": map[string]any{
							"count":     32000,
							"page_info": map[string]any{"has_next_page": false, "end_cursor": ""},
							"edges":     []any{},
						},
					},
				},
			})

		case "/api/v1/feed/user/natgeo/username/", "/api/v1/feed/user/1001/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items":          []map[string]any{homeMedia, reel1Media},
				"more_available": false,
			})

		case "/api/v1/clips/home/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items":       []map[string]any{{"media": reel1Media}, {"media": reel2Media}},
				"paging_info": map[string]any{"more_available": false},
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	env := newPluginTestEnv(t)
	a, tt := env.a, env.tt
	tt.SetSize(1440, 900)
	t.Cleanup(a.pluginsClose)
	p := installInsAppPlugin(t, a, srv.URL)
	if err := p.inst.ImportCookie("sessionid=9001%3Agood; csrftoken=c2; ds_user_id=9001"); err != nil {
		t.Fatalf("ImportCookie: %v", err)
	}
	a.mode = p.mode()
	a.pluginEnsureLoadedFor(p)

	env.wait(t, "signed-in ins home feed", func() bool {
		l := p.wf.lists["home\x00for_you"]
		return p.authChecked && p.authInfo.SignedIn && !p.wf.chansBusy && p.wf.chansAuth == 2 &&
			l != nil && l.loaded && len(l.items) == 1
	})

	for _, dockLabel := range []string{"首页", "探索", "Reels", "主页"} {
		if _, ok := tt.Find(dockLabel); !ok {
			t.Fatalf("left dock missing %q; texts=%q", dockLabel, tt.Texts())
		}
	}
	for _, homeText := range []string{"为你推荐", "已关注", "natgeo", "查看全部 88 条评论"} {
		if _, ok := tt.Find(homeText); !ok {
			t.Fatalf("home feed missing %q; texts=%q", homeText, tt.Texts())
		}
	}

	if err := tt.Click("查看全部 88 条评论"); err != nil {
		t.Fatalf("click 查看全部 88 条评论: %v; texts=%q", err, tt.Texts())
	}
	env.wait(t, "post modal loaded", func() bool {
		top := p.top()
		return top != nil && (top.kind == pluginPageGallery || top.kind == pluginPagePlayer) &&
			top.gallery != nil && top.gallery.detail != nil &&
			top.gallery.comments != nil && top.gallery.comments.loaded
	})

	cmInput, ok := tt.Access("评论输入框")
	if !ok || cmInput.Placeholder != "添加评论…" || cmInput.Bounds.H <= 0 {
		t.Fatalf("post modal inline comment input = (%+v, ok=%v), want Placeholder=添加评论…", cmInput, ok)
	}
	if _, ok := tt.Find("发布"); ok {
		t.Fatalf("post modal should keep footer compact without 发布 before focusing input; texts=%q", tt.Texts())
	}
	likeBtn, ok := tt.Access("赞")
	if !ok || likeBtn.Bounds.H <= 0 {
		t.Fatalf("post modal default footer missing 赞 button")
	}
	cmBtn, ok := tt.Access("评论")
	if !ok || cmBtn.Bounds.H <= 0 {
		t.Fatalf("post modal default footer missing 评论 button")
	}
	saveBtn, ok := tt.Access("收藏")
	if !ok || saveBtn.Bounds.H <= 0 {
		t.Fatalf("post modal default footer missing 收藏 button")
	}
	cmMidY := cmInput.Bounds.Y + cmInput.Bounds.H/2
	for _, btn := range []struct {
		name string
		b    float32
		h    float32
	}{
		{"赞", likeBtn.Bounds.Y, likeBtn.Bounds.H},
		{"评论", cmBtn.Bounds.Y, cmBtn.Bounds.H},
		{"收藏", saveBtn.Bounds.Y, saveBtn.Bounds.H},
	} {
		btnMidY := btn.b + btn.h/2
		if diff := btnMidY - cmMidY; diff < -8 || diff > 8 {
			t.Fatalf("default footer not single-row: %s midY=%.1f vs input midY=%.1f", btn.name, btnMidY, cmMidY)
		}
	}
	if err := tt.Click("评论输入框"); err != nil {
		t.Fatalf("focus post modal comment input: %v", err)
	}
	if _, ok := tt.Find("发布"); !ok {
		t.Fatalf("focused post modal composer missing 发布; texts=%q", tt.Texts())
	}
	focusedInput, ok := tt.Access("评论输入框")
	if !ok || focusedInput.Bounds.W <= cmInput.Bounds.W {
		t.Fatalf("composing input should expand wider than default: default=%.1f focused=%.1f", cmInput.Bounds.W, focusedInput.Bounds.W)
	}
	captionHits := 0
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "Alpine sunrise over Zermatt") {
			captionHits++
		}
	}
	if captionHits != 1 {
		t.Fatalf("caption occurrence count = %d, want 1 (must not duplicate); texts=%q", captionHits, tt.Texts())
	}
	authorBtnCount := 0
	for _, info := range tt.AccessAll() {
		if info.Name == "natgeo" && info.Bounds.H > 0 {
			authorBtnCount++
		}
	}
	if authorBtnCount != 1 {
		t.Fatalf("author button count in post modal = %d, want 1 (header and caption author merged); texts=%q", authorBtnCount, tt.Texts())
	}

	if err := tt.Click("#photography"); err != nil {
		t.Fatalf("click #photography: %v; texts=%q", err, tt.Texts())
	}
	env.wait(t, "hashtag search page loaded", func() bool {
		top := p.top()
		return top != nil && top.kind == pluginPageSearch && top.query == "photography" &&
			top.search != nil && top.search.loaded
	})

	a.pluginPopFor(p)
	tt.Frame()
	if p.top() != nil {
		t.Fatalf("expected pop back to home feed after hashtag search, got %+v", p.top())
	}

	if err := tt.Click("查看全部 88 条评论"); err != nil {
		t.Fatalf("reopen post modal via 查看全部 88 条评论: %v; texts=%q", err, tt.Texts())
	}
	env.wait(t, "post modal reopened", func() bool {
		top := p.top()
		return top != nil && top.kind == pluginPageGallery && top.gallery != nil && top.gallery.detail != nil
	})

	if err := tt.Click("@natgeo"); err != nil {
		t.Fatalf("click @natgeo: %v; texts=%q", err, tt.Texts())
	}
	env.wait(t, "@natgeo creator profile page loaded", func() bool {
		top := p.top()
		return top != nil && top.user != nil && top.user.prof != nil &&
			top.search != nil && top.search.loaded
	})
	for _, profText := range []string{"帖子", "粉丝", "关注"} {
		if _, ok := tt.Find(profText); !ok {
			t.Fatalf("creator profile missing %q; texts=%q", profText, tt.Texts())
		}
	}
	reelsTabCount := 0
	for _, info := range tt.AccessAll() {
		if info.Name == "Reels" && info.Bounds.H > 0 {
			reelsTabCount++
		}
	}
	if reelsTabCount < 2 {
		t.Fatalf("creator profile missing Reels tab alongside dock Reels (count=%d); texts=%q", reelsTabCount, tt.Texts())
	}
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "小红书号：") {
			t.Fatalf("Instagram creator profile must never show 小红书号：; texts=%q", tt.Texts())
		}
	}

	a.pluginPopFor(p)
	tt.Frame()
	if top := p.top(); top == nil || top.kind != pluginPageGallery {
		t.Fatalf("expected pop from creator profile back to post modal, got %+v", top)
	}
	for len(p.stack) > 0 {
		a.pluginPopFor(p)
	}
	tt.Frame()

	if err := tt.Click("Reels"); err != nil {
		t.Fatalf("click Reels in dock: %v; texts=%q", err, tt.Texts())
	}
	env.wait(t, "Reels channel loaded", func() bool {
		l := p.wf.lists["video\x00"]
		return p.wf.chanID == "video" && l != nil && l.loaded && len(l.items) == 2 && tt.HasText("连续播放")
	})

	if err := tt.Click("连续播放"); err != nil {
		t.Fatalf("click 连续播放: %v; texts=%q", err, tt.Texts())
	}
	env.wait(t, "Reel player opened from 连续播放", func() bool {
		top := p.top()
		return top != nil && top.kind == pluginPagePlayer && p.player != nil && p.player.pl.vp != nil
	})
	if p.wf.seq == nil || len(p.wf.seq.items) != 2 || p.wf.seq.items[0].ID != "ins:"+reel1Code {
		t.Fatalf("expected p.wf.seq populated with 2 reels, got %+v", p.wf.seq)
	}
}

func TestInsCoverCacheKeyNormalizesRotatingSignatures(t *testing.T) {
	t.Parallel()
	u1 := "https://scontent-lax3-1.cdninstagram.com/v/t51.2885-15/456789012_n.jpg?stp=dst-jpg_e35_p480x480_tt6&_nc_ht=scontent-lax3-1.cdninstagram.com&_nc_cat=101&ccb=7-5&oh=00_AY_aaa111&oe=69000001"
	u2 := "https://scontent-sjc3-1.cdninstagram.com/v/t51.2885-15/456789012_n.jpg?stp=dst-jpg_e35_p480x480_tt6&_nc_ht=scontent-sjc3-1.cdninstagram.com&_nc_cat=108&ccb=7-6&oh=00_AY_bbb222&oe=69009999"
	uFB := "https://instagram.fsjc1-3.fna.fbcdn.net/v/t51.2885-15/456789012_n.jpg?stp=dst-jpg_e35_p480x480_tt6&_nc_ht=instagram.fsjc1-3.fna.fbcdn.net&_nc_cat=104&ccb=7-5&oh=00_AY_ccc333&oe=6900AAAA"

	k1 := insCoverCacheKey(u1)
	k2 := insCoverCacheKey(u2)
	kFB := insCoverCacheKey(uFB)
	if k1 != k2 {
		t.Fatalf("cdninstagram rotating query params produced different keys: %q vs %q", k1, k2)
	}
	if k1 != kFB {
		t.Fatalf("cdninstagram and fbcdn.net same path+stp produced different keys: %q vs %q", k1, kFB)
	}

	uDiffStp := "https://scontent-lax3-1.cdninstagram.com/v/t51.2885-15/456789012_n.jpg?stp=dst-jpg_e35_p1080x1080_tt6&_nc_ht=scontent-lax3-1.cdninstagram.com&_nc_cat=101&ccb=7-5&oh=00_AY_aaa111&oe=69000001"
	if kDiffStp := insCoverCacheKey(uDiffStp); kDiffStp == k1 {
		t.Fatalf("different stp must produce distinct key, both got %q", k1)
	}

	uDiffPath := "https://scontent-lax3-1.cdninstagram.com/v/t51.2885-15/999999999_n.jpg?stp=dst-jpg_e35_p480x480_tt6&_nc_ht=scontent-lax3-1.cdninstagram.com&_nc_cat=101&ccb=7-5&oh=00_AY_aaa111&oe=69000001"
	if kDiffPath := insCoverCacheKey(uDiffPath); kDiffPath == k1 {
		t.Fatalf("different path must produce distinct key, both got %q", k1)
	}

	nonIG := "https://example.com/images/cover.jpg?stp=dst-jpg_e35_p480x480_tt6&oh=123&oe=456"
	if got := insCoverCacheKey(nonIG); got != nonIG {
		t.Fatalf("non-Instagram URL mutated: got %q, want %q", got, nonIG)
	}
}

type fakeInsWaterfallPlugin struct {
	emptyPluginInstance
	mu         sync.Mutex
	queries    []plugin.BrowseQuery
	posted     []plugin.CommentPostInput
	batch      int
	signedIn   bool
	commentSeq int
}

func (f *fakeInsWaterfallPlugin) AuthStatus(context.Context) (plugin.AuthInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return plugin.AuthInfo{SignedIn: f.signedIn, UserID: "9001", Nickname: "ig_tester"}, nil
}

func (f *fakeInsWaterfallPlugin) Channels(context.Context) ([]plugin.ChannelSpec, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]plugin.ChannelSpec(nil), f.M.Channels...), nil
}

func (f *fakeInsWaterfallPlugin) BrowseCatalog(_ context.Context, q plugin.BrowseQuery) (plugin.BrowsePage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	copied := q
	if q.Filters != nil {
		copied.Filters = map[string]string{}
		for k, v := range q.Filters {
			copied.Filters[k] = v
		}
	}
	f.queries = append(f.queries, copied)
	if q.Filters["refresh"] == "1" {
		f.batch++
	}
	b := f.batch
	cards := []plugin.CatalogCard{
		{
			ID:           fmt.Sprintf("ins:b%d_tall", b),
			Title:        fmt.Sprintf("Batch%dTall", b),
			Description:  fmt.Sprintf("Batch%dTall caption over mountains", b),
			Actors:       []string{"natgeo"},
			AuthorID:     "1001",
			Area:         "Zermatt",
			Score:        "5",
			HeatValue:    1200,
			ReadAt:       time.Now().Add(-2 * time.Hour).UnixMilli(),
			PosterURL:    fmt.Sprintf("https://scontent.cdninstagram.com/p/b%d-tall.jpg", b),
			PosterAspect: 0.75,
			ContentKind:  plugin.ContentKindGallery,
		},
		{
			ID:           fmt.Sprintf("ins:b%d_wide", b),
			Title:        fmt.Sprintf("Batch%dWide", b),
			Description:  fmt.Sprintf("Batch%dWide landscape view", b),
			Actors:       []string{"natgeo"},
			AuthorID:     "1001",
			Area:         "Kyoto",
			Score:        "2",
			HeatValue:    840,
			ReadAt:       time.Now().Add(-3 * time.Hour).UnixMilli(),
			PosterURL:    fmt.Sprintf("https://scontent.cdninstagram.com/p/b%d-wide.jpg", b),
			PosterAspect: 1.33,
			ContentKind:  plugin.ContentKindGallery,
		},
	}
	return plugin.BrowsePage{Cards: cards, Page: q.Page, HasMore: false}, nil
}

func (f *fakeInsWaterfallPlugin) Detail(_ context.Context, id string) (plugin.WorkDetail, error) {
	return plugin.WorkDetail{
		Card: plugin.CatalogCard{
			ID:          id,
			Title:       "Opened post " + id,
			Description: "Detailed post body for " + id,
			ContentKind: plugin.ContentKindGallery,
		},
		Description: "Detailed post body for " + id,
		Images:      []plugin.GalleryImage{{URL: "https://scontent.cdninstagram.com/p/detail.jpg", Width: 1080, Height: 1440}},
		Social: &plugin.NoteSocial{
			AuthorID:   "1001",
			AuthorName: "natgeo",
			Likes:      1200,
			Comments:   5,
			TimeText:   "2小时",
			Location:   "Zermatt",
		},
	}, nil
}

func (f *fakeInsWaterfallPlugin) Comments(context.Context, string, string, string, string) (plugin.CommentsPage, error) {
	return plugin.CommentsPage{
		Comments: []plugin.CommentItem{
			{ID: "c1", Author: "alice", Text: "First comment", TimeText: "1小时", LikeCount: 3},
		},
		HasMore: false,
	}, nil
}

func (f *fakeInsWaterfallPlugin) PostComment(_ context.Context, in plugin.CommentPostInput) (plugin.CommentItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.posted = append(f.posted, in)
	f.commentSeq++
	return plugin.CommentItem{
		ID:       fmt.Sprintf("posted_%d", f.commentSeq),
		Author:   "ig_tester",
		Text:     in.Text,
		TimeText: "刚刚",
	}, nil
}

func TestPluginInsWaterfallMasonryRefreshAndPostComment(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	b, ok := plugin.BuiltinBundle("ins")
	if !ok {
		t.Fatal("missing builtin ins bundle")
	}
	var m plugin.Manifest
	if err := json.Unmarshal(b.ManifestJSON, &m); err != nil {
		t.Fatal(err)
	}
	fake := &fakeInsWaterfallPlugin{signedIn: true}

	env := newPluginTestEnv(t)
	a, tt := env.a, env.tt
	t.Cleanup(a.pluginsClose)
	tt.SetSize(1440, 960)

	reg := a.ensurePluginRegistry()
	reg.RegisterCustom(m, func(man plugin.Manifest, _ plugin.RuntimeConfig, hist *plugin.HistoryStore) (plugin.Instance, error) {
		fake.BaseInstance = plugin.BaseInstance{M: man, Hist: hist}
		return fake, nil
	})
	internPluginManifest(m)

	a.setBrowserMode(true)
	a.switchMode(pluginMode("ins"))
	p := a.activePlugin()
	if p == nil {
		t.Fatal("activePlugin returned nil for ins")
	}

	env.wait(t, "initial batch 0 loaded", func() bool {
		return tt.HasText("Batch0Tall caption over mountains") && tt.HasText("Batch0Wide landscape view")
	})

	fake.mu.Lock()
	if len(fake.queries) == 0 || fake.queries[0].Filters["refresh"] != "" {
		t.Fatalf("initial BrowseCatalog must not set refresh filter, got %+v", fake.queries)
	}
	fake.mu.Unlock()

	tall, okTall := tt.Find("Batch0Tall")
	wide, okWide := tt.Find("Batch0Wide")
	tabRect, okTab := tt.Find("为你推荐")
	if !okTall || !okWide || !okTab {
		t.Fatalf("could not find masonry elements tall=%v wide=%v tab=%v; texts=%q", okTall, okWide, okTab, tt.Texts())
	}
	if tall.W != wide.W || tall.H <= wide.H+tall.W*0.4 {
		t.Fatalf("masonry did not preserve aspect ratio at desktop width: tall=%+v wide=%+v", tall, wide)
	}
	if !(tall.X+tall.W <= wide.X || wide.X+wide.W <= tall.X) || tall.Y < tabRect.Y+tabRect.H {
		t.Fatalf("desktop masonry columns overlapped or covered tabs: tall=%+v wide=%+v tab=%+v", tall, wide, tabRect)
	}

	tt.SetSize(820, 900)
	tt.Frame()
	ntall, nokTall := tt.Find("Batch0Tall")
	nwide, nokWide := tt.Find("Batch0Wide")
	ntab, nokTab := tt.Find("为你推荐")
	if !nokTall || !nokWide || !nokTab || ntall.W <= 0 || nwide.W <= 0 {
		t.Fatalf("narrow width render missing cards: tall=%+v wide=%+v", ntall, nwide)
	}
	if !(ntall.X+ntall.W <= nwide.X || nwide.X+nwide.W <= ntall.X) || ntall.Y < ntab.Y+ntab.H {
		t.Fatalf("narrow masonry columns overlapped or covered tabs: tall=%+v wide=%+v tab=%+v", ntall, nwide, ntab)
	}
	tt.SetSize(1440, 960)
	tt.Frame()

	assertRefresh := func(step string, wantBatch int, trigger func()) {
		t.Helper()
		fake.mu.Lock()
		prevQueries := len(fake.queries)
		fake.mu.Unlock()

		trigger()
		wantTall := fmt.Sprintf("Batch%dTall caption over mountains", wantBatch)
		oldTall := fmt.Sprintf("Batch%dTall caption over mountains", wantBatch-1)
		env.wait(t, step, func() bool {
			return tt.HasText(wantTall) && !tt.HasText(oldTall)
		})

		fake.mu.Lock()
		defer fake.mu.Unlock()
		if len(fake.queries) <= prevQueries {
			t.Fatalf("%s: expected new BrowseCatalog query", step)
		}
		last := fake.queries[len(fake.queries)-1]
		if last.Filters["refresh"] != "1" {
			t.Fatalf("%s: expected Filters[refresh]=1, got %+v", step, last.Filters)
		}
	}

	assertRefresh("dock 首页 click refresh", 1, func() {
		if err := tt.Click("首页"); err != nil {
			t.Fatalf("click 首页: %v", err)
		}
	})

	assertRefresh("toolbar 刷新 button", 2, func() {
		if err := tt.Click("刷新"); err != nil {
			t.Fatalf("click 刷新: %v", err)
		}
	})

	assertRefresh("browserReloadActiveTab", 3, func() {
		if !a.browserReloadActiveTab() {
			t.Fatal("browserReloadActiveTab returned false")
		}
	})

	assertRefresh("refreshFunc (F5/Cmd+R)", 4, func() {
		fn := a.refreshFunc()
		if fn == nil {
			t.Fatal("refreshFunc returned nil")
		}
		fn()
	})

	if err := tt.Click("查看全部 5 条评论"); err != nil {
		t.Fatalf("click 查看全部 5 条评论: %v; texts=%q", err, tt.Texts())
	}
	env.wait(t, "post modal opened", func() bool {
		top := p.top()
		return top != nil && top.kind == pluginPageGallery && top.gallery != nil &&
			top.gallery.detail != nil && top.gallery.comments != nil && top.gallery.comments.loaded &&
			tt.HasText("First comment")
	})

	defaultInput, ok := tt.Access("评论输入框")
	if !ok || defaultInput.Bounds.H <= 0 {
		t.Fatalf("post modal default footer missing 评论输入框")
	}
	if _, ok := tt.Find("发布"); ok {
		t.Fatalf("post modal default footer should hide 发布 before focus; texts=%q", tt.Texts())
	}
	likeBtn, ok := tt.Access("赞")
	if !ok {
		t.Fatal("post modal default footer missing 赞")
	}
	saveBtn, ok := tt.Access("收藏")
	if !ok {
		t.Fatal("post modal default footer missing 收藏")
	}
	// Single-row compact footer: input and action icons share one horizontal row (~56-58px bar).
	minTop := min(defaultInput.Bounds.Y, min(likeBtn.Bounds.Y, saveBtn.Bounds.Y))
	maxBottom := max(defaultInput.Bounds.Y+defaultInput.Bounds.H, max(likeBtn.Bounds.Y+likeBtn.Bounds.H, saveBtn.Bounds.Y+saveBtn.Bounds.H))
	if span := maxBottom - minTop; span > 40 {
		t.Fatalf("default footer controls span %.1fpx vertically (want <= 40px single row): input=%+v like=%+v save=%+v",
			span, defaultInput.Bounds, likeBtn.Bounds, saveBtn.Bounds)
	}
	// Date text stays in the caption/scroll area, never duplicated or clipped in the footer.
	timeHits := 0
	for _, txt := range tt.Texts() {
		if txt == "2小时" {
			timeHits++
		}
	}
	if timeHits != 1 {
		t.Fatalf("timeText occurrence count = %d, want 1 (caption only, not footer); texts=%q", timeHits, tt.Texts())
	}
	timeBox, ok := tt.Find("2小时")
	if !ok || timeBox.Y+timeBox.H >= minTop-20 {
		t.Fatalf("timeText bounds = (%+v, ok=%v), want cleanly above footer row top %.1f", timeBox, ok, minTop)
	}

	if err := tt.Click("评论输入框"); err != nil {
		t.Fatalf("click 评论输入框: %v", err)
	}
	expandedInput, ok := tt.Access("评论输入框")
	if !ok || expandedInput.Bounds.W <= defaultInput.Bounds.W {
		t.Fatalf("focused composer input width = %.1f, want > default %.1f", expandedInput.Bounds.W, defaultInput.Bounds.W)
	}
	if _, ok := tt.Access("赞"); ok {
		t.Fatal("composing footer should collapse 赞 action to give composer full width")
	}
	if _, ok := tt.Find("发布"); !ok {
		t.Fatalf("composing footer missing 发布 button; texts=%q", tt.Texts())
	}
	tt.Type("Awesome alpine shot")
	tt.Frame()
	if err := tt.Click("发布"); err != nil {
		t.Fatalf("click 发布: %v; texts=%q", err, tt.Texts())
	}

	env.wait(t, "posted comment rendered and count incremented", func() bool {
		return tt.HasText("Awesome alpine shot") && tt.HasText("共 6 条评论")
	})

	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.posted) != 1 || fake.posted[0].Text != "Awesome alpine shot" || fake.posted[0].WorkID != "ins:b4_tall" {
		t.Fatalf("unexpected PostComment calls: %+v", fake.posted)
	}
	if st := p.wf.notes["ins:b4_tall"]; st == nil || st.social.Comments != 6 {
		t.Fatalf("expected note state comments=6, got %+v", st)
	}
}

func TestPluginInsWaterfallEarlySeamlessPrefetch(t *testing.T) {
	t.Parallel()
	m := plugin.Manifest{
		ID:     "ins",
		Name:   "MyIns",
		Label:  "Instagram",
		Layout: plugin.LayoutWaterfall,
		Capabilities: []string{
			plugin.CapHome,
			plugin.CapCatalog,
			plugin.CapDetail,
			plugin.CapCookieAuth,
		},
		Channels: []plugin.ChannelSpec{
			{
				ID:    "home",
				Title: "首页",
				Kind:  "grid",
				Filters: []plugin.FilterGroup{{
					Key:   "feed",
					Label: "动态",
					Options: []plugin.FilterOption{
						{Value: "for_you", Label: "为你推荐"},
					},
				}},
			},
		},
	}

	var (
		mu    sync.Mutex
		pages []int
	)
	fake := &fakeInsPrefetchPlugin{
		onBrowse: func(q plugin.BrowseQuery) plugin.BrowsePage {
			mu.Lock()
			pages = append(pages, q.Page)
			mu.Unlock()
			cards := make([]plugin.CatalogCard, 0, 12)
			for i := 0; i < 12; i++ {
				id := fmt.Sprintf("ins:p%d_%d", q.Page, i)
				cards = append(cards, plugin.CatalogCard{
					ID:           id,
					Title:        fmt.Sprintf("Page%d Card%d", q.Page, i),
					ContentKind:  plugin.ContentKindGallery,
					PosterAspect: 0.8,
					Actors:       []string{fmt.Sprintf("creator_%d_%d", q.Page, i)},
					AuthorID:     fmt.Sprintf("creator_%d_%d", q.Page, i),
				})
			}
			return plugin.BrowsePage{Cards: cards, Page: q.Page, HasMore: q.Page < 2}
		},
	}

	env := newPluginTestEnv(t)
	a, tt := env.a, env.tt
	t.Cleanup(a.pluginsClose)
	tt.SetSize(1280, 720)

	reg := a.ensurePluginRegistry()
	reg.RegisterCustom(m, func(man plugin.Manifest, _ plugin.RuntimeConfig, hist *plugin.HistoryStore) (plugin.Instance, error) {
		fake.BaseInstance = plugin.BaseInstance{M: man, Hist: hist}
		return fake, nil
	})
	internPluginManifest(m)

	a.switchMode(pluginMode("ins"))
	env.wait(t, "page 1 loaded", func() bool {
		return tt.HasText("Page1 Card0")
	})

	// 12 cards in 4 cols = 3 rows (~1400 DIPs tall in a 720px window), so the
	// footer is ~700 DIPs below the fold (far outside the old 160 DIP margin)
	// yet within pluginWaterfallPrefetchMargin (1400 DIPs).
	tt.Advance(pluginWaterfallPrefetchDwell + 20*time.Millisecond)
	env.wait(t, "page 2 prefetched early before reaching bottom", func() bool {
		return tt.HasText("Page2 Card0")
	})

	mu.Lock()
	gotPages := append([]int(nil), pages...)
	mu.Unlock()
	if len(gotPages) < 2 || gotPages[0] != 1 || gotPages[1] != 2 {
		t.Fatalf("BrowseCatalog pages = %v, want [1 2] via early prefetch", gotPages)
	}
}

// The waterfall keeps two pages below the window, so that a page, 2-3 s to
// come and its covers 1.5 s more, is in before a reader scrolls to it: at
// the top nothing past page 3 is asked for, and a page scrolled asks one
// more.
func TestPluginWaterfallKeepsTwoPagesAhead(t *testing.T) {
	t.Parallel()
	m := plugin.Manifest{
		ID: "ins", Name: "MyIns", Label: "Instagram", Layout: plugin.LayoutWaterfall,
		Capabilities: []string{plugin.CapHome, plugin.CapCatalog, plugin.CapDetail, plugin.CapCookieAuth},
		Channels: []plugin.ChannelSpec{{ID: "home", Title: "首页", Kind: "grid",
			Filters: []plugin.FilterGroup{{Key: "feed", Label: "动态", Options: []plugin.FilterOption{{Value: "for_you", Label: "为你推荐"}}}}}},
	}
	var (
		mu    sync.Mutex
		pages []int
	)
	asked := func() []int {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(pages)
	}
	fake := &fakeInsPrefetchPlugin{onBrowse: func(q plugin.BrowseQuery) plugin.BrowsePage {
		mu.Lock()
		pages = append(pages, q.Page)
		mu.Unlock()
		var cards []plugin.CatalogCard
		for i := range 12 {
			cards = append(cards, plugin.CatalogCard{ID: fmt.Sprintf("ins:p%d_%d", q.Page, i), Title: fmt.Sprintf("Page%d Card%d", q.Page, i),
				ContentKind: plugin.ContentKindGallery, PosterAspect: 0.8, Actors: []string{"creator"}, AuthorID: "creator"})
		}
		return plugin.BrowsePage{Cards: cards, Page: q.Page, HasMore: true}
	}}
	env := newPluginTestEnv(t)
	a, tt := env.a, env.tt
	t.Cleanup(a.pluginsClose)
	tt.SetSize(1280, 720)
	reg := a.ensurePluginRegistry()
	reg.RegisterCustom(m, func(man plugin.Manifest, _ plugin.RuntimeConfig, hist *plugin.HistoryStore) (plugin.Instance, error) {
		fake.BaseInstance = plugin.BaseInstance{M: man, Hist: hist}
		return fake, nil
	})
	internPluginManifest(m)

	a.switchMode(pluginMode("ins"))
	settle := func() {
		for range 20 {
			tt.Advance(pluginWaterfallPrefetchDwell + 20*time.Millisecond)
			tt.Frame()
		}
	}
	env.wait(t, "page 3 below the window", func() bool { settle(); return tt.HasText("Page3 Card0") })
	settle()
	if got := asked(); !slices.Equal(got, []int{1, 2, 3}) {
		t.Fatalf("pages asked at the top = %v, want [1 2 3]", got)
	}

	for range 12 {
		tt.Scroll(640, 400, 0, 120)
		tt.Frame()
	}
	env.wait(t, "page 4 once a page is scrolled", func() bool { settle(); return tt.HasText("Page4 Card0") })
}

type fakeInsPrefetchPlugin struct {
	plugin.BaseInstance
	onBrowse func(plugin.BrowseQuery) plugin.BrowsePage
}

func (f *fakeInsPrefetchPlugin) AuthStatus(context.Context) (plugin.AuthInfo, error) {
	return plugin.AuthInfo{SignedIn: true, UserID: "42", Nickname: "margbug"}, nil
}

func (f *fakeInsPrefetchPlugin) Channels(context.Context) ([]plugin.ChannelSpec, error) {
	return f.M.Channels, nil
}

func (f *fakeInsPrefetchPlugin) BrowseCatalog(_ context.Context, q plugin.BrowseQuery) (plugin.BrowsePage, error) {
	return f.onBrowse(q), nil
}

func TestPluginInsStageReusesCachedWaterfallCoverAndKeepsOpaqueUntilReady(t *testing.T) {
	t.Parallel()
	const coverURL = "https://scontent.cdninstagram.com/v/t51.2885-15/reel-cover.jpg?stp=dst-jpg_e35_p480x480"
	const detailURL = "https://scontent.cdninstagram.com/v/t51.2885-15/reel-cover.jpg?stp=dst-jpg_e35_p1080x1080"

	// Minimal valid 1x1 opaque black PNG.
	tinyPNG := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d,
		0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53, 0xde, 0x00, 0x00, 0x00,
		0x0c, 0x49, 0x44, 0x41, 0x54, 0x08, 0xd7, 0x63, 0x60, 0x60, 0x60, 0x00,
		0x00, 0x00, 0x04, 0x00, 0x01, 0x27, 0x34, 0x27, 0x0a, 0x00, 0x00, 0x00,
		0x00, 0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
	}

	var fetchCalls atomic.Int32
	posted := make(chan func(), 8)
	im := newImages(func(raw string) ([]byte, error) {
		fetchCalls.Add(1)
		return tinyPNG, nil
	}, func(fn func()) { posted <- fn })

	// Seed the waterfall cache key just as pluginInsMasonry does.
	if bmp := im.getKeyed(insCoverCacheKey(coverURL), coverURL, insGridCoverEdge); bmp == nil {
		// Wait briefly for the async decode callback if needed.
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case fn := <-posted:
				fn()
			case <-time.After(5 * time.Millisecond):
			}
			if bmp = im.getKeyed(insCoverCacheKey(coverURL), coverURL, insGridCoverEdge); bmp != nil {
				break
			}
		}
		if bmp == nil {
			t.Fatal("failed to warm ins waterfall cover cache")
		}
	}
	warmCalls := fetchCalls.Load()

	p := &pluginApp{id: "ins", img: im}
	pl := &pluginPlayer{
		card:   plugin.CatalogCard{ID: "ins:reel1", PosterURL: coverURL},
		detail: plugin.WorkDetail{Card: plugin.CatalogCard{ID: "ins:reel1", PosterURL: detailURL}},
	}
	if bmp := pluginStagePosterBitmap(p, pl, detailURL); bmp == nil {
		t.Fatal("pluginStagePosterBitmap returned nil, want instant hit from waterfall insCoverCacheKey")
	}
	if got := fetchCalls.Load(); got != warmCalls {
		t.Fatalf("pluginStagePosterBitmap triggered %d extra fetches, want 0", got-warmCalls)
	}

	unreadyNative := &streamPlayer{native: true, layer: &media.Layer{}}
	if !nativePlayer(unreadyNative) {
		t.Fatal("expected unreadyNative to satisfy nativePlayer")
	}
	if nativeVideoReady(unreadyNative) {
		t.Fatal("unready native player must not report nativeVideoReady=true before frame 1 is ready")
	}
}
