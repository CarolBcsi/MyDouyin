package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"douyin/internal/bili"
	"douyin/internal/dy"
	"douyin/internal/plugin"
	"github.com/egoist/mygo/ui"
)

// linkTestApp is a Bilibili player with a comment that holds link.
func linkTestApp(t *testing.T, link string) (*app, *ui.Tester, *[]string) {
	t.Helper()
	svc := &stubBiliService{}
	svc.commentsFn = func(context.Context, int64, string, int) (bili.CommentPage, error) {
		return bili.CommentPage{Items: []bili.Comment{{RPID: 1, MID: 9, Author: "甲", Content: "看 " + link}}}, nil
	}
	a, tt := newBiliPlayingApp(t, svc)
	stubOfflineServices(a)
	opened := &[]string{}
	a.openExternalURL = func(u string) error { *opened = append(*opened, u); return nil }
	a.bili.player.drawerTab = biliDrawerTabComments
	tt.Frame()
	return a, tt, opened
}

const linkTestYT = "https://www.youtube.com/watch?v=dQw4w9WgXcQ"

func ytPlaying(a *app) string {
	if a.mode != modeYouTube || a.yt == nil || a.yt.top() == nil {
		return ""
	}
	return a.yt.top().video.ID
}

func TestLinkToAnotherChannelOpensThere(t *testing.T) {
	t.Parallel()
	t.Run("classic", func(t *testing.T) {
		a, tt, opened := linkTestApp(t, linkTestYT)
		if err := tt.Click(linkTestYT); err != nil {
			t.Fatal(err)
		}
		if ytPlaying(a) != "dQw4w9WgXcQ" || a.browser.on || len(*opened) != 0 {
			t.Fatalf("mode %v, browser mode %v, opened %q", a.mode, a.browser.on, *opened)
		}
	})
	for _, pos := range []browserTabOpenPosition{browserTabsAfterActive, browserTabsEnd} {
		t.Run("tabs "+string(pos), func(t *testing.T) {
			a, tt, opened := linkTestApp(t, linkTestYT)
			a.setBrowserMode(true)
			a.setBrowserTabOpenPosition(pos)
			a.openModeBrowserTab(modeRenren, true)
			from := a.browserActiveTab()
			tt.Frame()
			if err := tt.Click(linkTestYT); err != nil {
				t.Fatal(err)
			}
			if ytPlaying(a) != "dQw4w9WgXcQ" || len(*opened) != 0 || len(a.browser.tabs) != 3 {
				t.Fatalf("mode %v, %d tabs, opened %q", a.mode, len(a.browser.tabs), *opened)
			}
			want := onOff(pos == browserTabsEnd, 2, 1)
			if got := a.browserActiveIndex(); got != want || a.browser.tabs[0] != from {
				t.Fatalf("new tab at %d, want %d", got, want)
			}
		})
	}
}

func TestLinkLeavesForTheBrowser(t *testing.T) {
	t.Parallel()
	check := func(t *testing.T, a *app, opened []string) {
		t.Helper()
		if !slices.Equal(opened, []string{linkTestYT}) || a.mode != modeBili {
			t.Fatalf("opened %q, mode %v", opened, a.mode)
		}
	}
	t.Run("switched off", func(t *testing.T) {
		a, tt, opened := linkTestApp(t, linkTestYT)
		a.linksInBrowser = true
		if err := tt.Click(linkTestYT); err != nil {
			t.Fatal(err)
		}
		check(t, a, *opened)
		a.followLink(modeBili, "https://space.bilibili.com/777", 0)
		if top := a.bili.top(); top == nil || top.kind != biliPageSpace || len(*opened) != 1 {
			t.Fatalf("Bilibili's own link left the app: %q", *opened)
		}
	})
	t.Run("alt click", func(t *testing.T) {
		a, tt, opened := linkTestApp(t, linkTestYT)
		r, ok := tt.Find(linkTestYT)
		if !ok {
			t.Fatal("no link")
		}
		tt.ClickAtWith(ui.Alt, r.X+r.W/2, r.Y+r.H/2)
		check(t, a, *opened)
	})
	t.Run("menu", func(t *testing.T) {
		a, tt, opened := linkTestApp(t, linkTestYT)
		if err := tt.RightClick(linkTestYT); err != nil {
			t.Fatal(err)
		}
		if err := tt.ChooseMenuItem("在外部浏览器打开"); err != nil {
			t.Fatalf("%v; menu %q", err, tt.Menu())
		}
		check(t, a, *opened)
	})
}

func TestBareBVIDLeavesAsAnAddress(t *testing.T) {
	t.Parallel()
	a, tt, opened := linkTestApp(t, "BV1Lk0000009")
	r, ok := tt.Find("BV1Lk0000009")
	if !ok {
		t.Fatal("no link")
	}
	tt.ClickAtWith(ui.Alt, r.X+r.W/2, r.Y+r.H/2)
	if !slices.Equal(*opened, []string{"https://www.bilibili.com/video/BV1Lk0000009"}) {
		t.Fatalf("opened %q", *opened)
	}
	if err := tt.Click("BV1Lk0000009"); err != nil {
		t.Fatal(err)
	}
	if a.bili.player == nil || a.bili.player.video.BVID != "BV1Lk0000009" || len(*opened) != 1 {
		t.Fatalf("opened %q", *opened)
	}
}

func TestLinkCmdClickOpensBackgroundTab(t *testing.T) {
	t.Parallel()
	a, tt, opened := linkTestApp(t, linkTestYT)
	a.setBrowserMode(true)
	tt.Frame()
	r, ok := tt.Find(linkTestYT)
	if !ok {
		t.Fatal("no link")
	}
	tt.ClickAtWith(ui.Cmd, r.X+r.W/2, r.Y+r.H/2)
	if a.mode != modeBili || len(a.browser.tabs) != 2 || a.browser.tabs[1].mode != modeYouTube || len(*opened) != 0 {
		t.Fatalf("mode %v, %d tabs, opened %q", a.mode, len(a.browser.tabs), *opened)
	}
}

// A short link clicked in another channel is read first: one that leads to a
// page no channel shows goes to the browser with no channel opened for it.
func TestShortLinkIsReadBeforeItOpens(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, to, browser string }{
		{"video", "https://www.bilibili.com/video/BV1Lk0000009?share_source=copy", ""},
		{"help page", "https://www.bilibili.com/blackboard/help.html", "https://www.bilibili.com/blackboard/help.html"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &stubBiliService{resolveFn: func(context.Context, string) (string, error) { return tc.to, nil }}
			a, tt, _ := newBiliTestApp(t, svc)
			var opened []string
			a.openExternalURL = func(u string) error { opened = append(opened, u); return nil }
			a.followLink(modeDouyin, "https://b23.tv/AbCd12", 0)
			waitUntil(t, a, tt, "the short link to open", func() bool { return a.mode == modeBili || len(opened) > 0 })
			if tc.browser != "" {
				if a.mode != modeDouyin || opened[0] != tc.browser {
					t.Fatalf("mode %v, opened %q", a.mode, opened)
				}
				return
			}
			if top := a.bili.top(); top == nil || top.video.BVID != "BV1Lk0000009" || len(opened) != 0 {
				t.Fatalf("page %+v, opened %q", top, opened)
			}
		})
	}
}

func TestLinkNamesContent(t *testing.T) {
	t.Parallel()
	reg, err := plugin.NewRegistry(plugin.RegistryOptions{ProfileDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	a := &app{pluginReg: reg}
	for _, id := range []string{"twitter", "xhs", "ins"} {
		b, ok := plugin.BuiltinBundle(id)
		if !ok {
			t.Fatalf("no bundle %s", id)
		}
		var m plugin.Manifest
		if err := json.Unmarshal(b.ManifestJSON, &m); err != nil {
			t.Fatal(err)
		}
		reg.RegisterCustom(m, nil)
	}
	for link, want := range map[string]bool{
		"https://www.bilibili.com/video/BV1xx411c7mD":                         true,
		"https://www.bilibili.com/video/av170001":                             true,
		"https://www.bilibili.com/bangumi/play/ep123":                         true,
		"https://live.bilibili.com/21452505":                                  true,
		"https://www.bilibili.com/blackboard/help.html":                       false,
		"https://youtu.be/dQw4w9WgXcQ":                                        true,
		"https://www.youtube.com/premium":                                     false,
		"https://www.douyin.com/video/7300000000000000000":                    true,
		"https://live.douyin.com/123456789":                                   true,
		"https://www.douyin.com/hot":                                          false,
		"https://www.tiktok.com/@someone/video/7300000000000000000":           true,
		"https://www.tiktok.com/about":                                        false,
		"https://fanqienovel.com/page/7100000000000000000":                    true,
		"https://fanqienovel.com/writer":                                      false,
		"https://hongguoduanju.com/detail?series_id=7601365416262257726":      true,
		"https://x.com/someone/status/1869987654321098765":                    true,
		"https://x.com/i/article/1869987654321098765":                         false,
		"https://x.com/someone":                                               false,
		"https://www.xiaohongshu.com/explore/65f0a1b2c3d4e5f601234567":        true,
		"https://www.xiaohongshu.com/user/profile/65f0a1b2c3d4e5f601234567":   false,
		"https://www.instagram.com/p/Cabcdefghij/":                            true,
		"https://example.com/video/BV1xx411c7mD":                              false,
		"https://example.com/?next=https://www.bilibili.com/video/BV1xx411c7": false,
	} {
		if got := a.linkNamesContent(link); got != want {
			t.Errorf("%s: %v, want %v", link, got, want)
		}
	}
	a.pluginReg = nil
	if a.linkNamesContent("https://x.com/someone/status/1869987654321098765") {
		t.Error("a post opens in a plugin that is not installed")
	}
}

// A post's address opens in the installed plugin, and a preview card in the
// plugin's timeline opens in the channel it leads to.
func TestLinksIntoAndOutOfAPlugin(t *testing.T) {
	env := newPluginTestEnv(t)
	a := env.a
	var opened []string
	a.openExternalURL = func(u string) error { opened = append(opened, u); return nil }
	registerFakeTwitterPlugin(t, a, &fakeTwitterHostPlugin{details: map[string]plugin.WorkDetail{
		"1869987654321098765": {Card: plugin.CatalogCard{ID: "1869987654321098765", Title: "a post", ContentKind: plugin.ContentKindGallery}},
	}})
	a.followLink(modeDouyin, "https://x.com/elonmusk/status/1869987654321098765", 0)
	if a.mode != pluginMode("twitter") || a.activePlugin() == nil || a.activePlugin().top() == nil || a.browser.on {
		t.Fatalf("mode %v, browser mode %v, opened %q", a.mode, a.browser.on, opened)
	}
	p := a.activePlugin()
	card := &plugin.LinkCard{Title: "a video", URL: linkTestYT}
	tt := ui.NewTester(func(c *ui.Context) { a.pluginTimelineLinkCard(c, p, "card", card, 400, false) }, 480, 300)
	if err := tt.Click("a video"); err != nil {
		t.Fatal(err)
	}
	if ytPlaying(a) != "dQw4w9WgXcQ" || len(opened) != 0 {
		t.Fatalf("mode %v, opened %q", a.mode, opened)
	}
}

func TestCaptionWebLink(t *testing.T) {
	t.Parallel()
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	stubOfflineServices(a)
	var opened []string
	a.openExternalURL = func(u string) error { opened = append(opened, u); return nil }
	p := a.cur()
	p.list[0].v = dy.Video{ID: "v", Author: "甲", Desc: "教程 https://example.com/tool。完整版" + linkTestYT + "看这里 #教程"}
	tt := newTester(a)
	tt.Frame()
	if err := tt.Click("https://example.com/tool"); err != nil {
		t.Fatalf("%v; %q", err, tt.Texts())
	}
	if !slices.Equal(opened, []string{"https://example.com/tool"}) || p.playing {
		t.Fatalf("opened %q, playing %v", opened, p.playing)
	}
	if err := tt.Click(linkTestYT); err != nil {
		t.Fatalf("%v; %q", err, tt.Texts())
	}
	if ytPlaying(a) != "dQw4w9WgXcQ" || len(opened) != 1 {
		t.Fatalf("mode %v, opened %q", a.mode, opened)
	}
}

func TestTimelineTextWebLink(t *testing.T) {
	t.Parallel()
	segs := timelineSegs("read https://example.com/a#b, thanks @bob #go", nil)
	var got []string
	for _, s := range segs {
		if s.kind != noteSegText {
			got = append(got, s.text)
		}
	}
	if want := []string{"https://example.com/a#b", "@bob", "#go"}; !slices.Equal(got, want) {
		t.Fatalf("links %q, want %q", got, want)
	}
	var whole strings.Builder
	for _, s := range segs {
		whole.WriteString(s.text)
	}
	if whole.String() != "read https://example.com/a#b, thanks @bob #go" {
		t.Fatalf("text changed: %q", whole.String())
	}
}

func TestLinksInBrowserPersists(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	a := &app{}
	a.loadSettings(file)
	if a.linksInBrowser {
		t.Fatal("links should open in the app by default")
	}
	a.linksInBrowser = true
	flushTestSettings(t, a)
	again := &app{}
	again.loadSettings(file)
	if !again.linksInBrowser {
		t.Fatal("the switch was not saved")
	}
}
