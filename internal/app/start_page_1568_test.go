package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"douyin/internal/plugin"
)

// #1568: 启动页, chosen on a mode's card in 设置, is the page the mode opens on
// at the next launch. The mode in use stays where it is.
func TestStartPage1568(t *testing.T) {
	a, tt := allModesApp(t)
	file := filepath.Join(t.TempDir(), "settings.json")
	a.settingsFile = file
	dongpian := pluginMode("dongpian")
	for _, tc := range []struct {
		mode        appMode
		label, page string
	}{
		{modeHongguo, "追剧", "track"},
		{modeBili, "热门", "popular"},
		{modeYouTube, "订阅", "subs"},
		{modeRenren, "榜单", "rank"},
		{modeTVBox, "片库", "vod"},
		{modeFanqie, "书城", "mall"},
		{modeXimalaya, "历史", "hist"},
		{modeLive, "热门直播", "hot"},
		{modeTikTok, "关注", "tt-follow"},
		{dongpian, "影视库", "catalog"},
	} {
		a.settingsOpen = false
		a.switchMode(tc.mode)
		tt.Frame()
		a.openModeSettings(tc.mode)
		tt.Frame()
		if tc.mode == modeHongguo {
			shot(t, tt, "1568-settings.png")
		}
		clickScrolled(t, tt, "启动页选择")
		tt.Frame()
		if tc.mode == modeHongguo {
			shot(t, tt, "1568-choices.png")
		}
		item, ok := tt.AccessByRole(ui.RoleOption, tc.label)
		if !ok {
			t.Fatalf("%v offers no %s: %q", tc.mode, tc.label, tt.Texts())
		}
		tt.ClickAt(item.Bounds.X+item.Bounds.W/2, item.Bounds.Y+item.Bounds.H/2)
		tt.Frame()
		if got := a.startPages[tc.mode.String()]; got != tc.page {
			t.Fatalf("%v: chose %s, kept %q", tc.mode, tc.label, got)
		}
	}
	a.settingsOpen = false
	if err := a.flushSettings(); err != nil {
		t.Fatal(err)
	}

	next, tt := allModesApp(t)
	next.loadSettings(file)
	for m, page := range map[appMode]string{
		modeHongguo: "track", modeYouTube: "subs", modeRenren: "rank", modeTVBox: "vod", modeFanqie: "mall",
		modeXimalaya: "hist", modeLive: "hot", dongpian: "catalog",
	} {
		next.switchMode(m)
		tt.Frame()
		if got := dockPageAt(t, next, m); got != page {
			t.Errorf("%v opens on %s, want %s", m, got, page)
		}
	}
	next.switchMode(modeBili)
	tt.Frame()
	if next.bili.root != biliRootPopular {
		t.Errorf("B 站 opens on %s", next.bili.root.title())
	}
	next.switchMode(modeTikTok)
	if next.pages[0] != next.ttFollow {
		t.Errorf("TikTok opens on %s", next.pages[0].title)
	}
}

// A 启动页 the sidebar has since hidden, or no longer has, gives way to one it shows.
func TestStartPageHidden1568(t *testing.T) {
	a, tt := allModesApp(t)
	file := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(file, []byte(`{"startPages":{"hongguo":"track","renren":"gone","bili":"popular"},"hiddenDocks":{"hongguo":["track","orbit"]},"hiddenBiliDock":["popular"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	a.loadSettings(file)
	for m, page := range map[appMode]string{modeHongguo: "feed", modeRenren: "home"} {
		if m == modeHongguo {
			a.ensureHG()
		} else {
			a.ensureRR()
		}
		if got := dockPageAt(t, a, m); got != page {
			t.Errorf("%v opens on %s, want %s", m, got, page)
		}
	}
	a.switchMode(modeBili)
	tt.Frame()
	if a.bili.root != biliRootHome {
		t.Errorf("B 站 opens on %s", a.bili.root.title())
	}
}

// A plugin's channel there only signed in can be its 启动页: the plugin goes
// to it once it has named its channels.
func TestStartPagePluginChannel1568(t *testing.T) {
	t.Parallel()
	for _, layout := range []string{plugin.LayoutFeed, plugin.LayoutTimeline, plugin.LayoutWaterfall} {
		a := settingsApp(t, `{"startPages":{"chans":"ch:me"},"hiddenDocks":{"chans":["ch:a"]}}`)
		chans := []plugin.ChannelSpec{{ID: "a", Title: "甲"}, {ID: "b", Title: "乙"}}
		p := newPluginApp("chans", plugin.Manifest{ID: "chans", Name: "Chans", Layout: layout, Channels: chans}, nil, nil, "")
		a.plugins = map[string]*pluginApp{"chans": p}
		a.startInstance(p)
		p.feed.chans = append(chans, plugin.ChannelSpec{ID: "me", Title: "主页"})
		p.wf.chans = p.feed.chans
		a.pluginChannelsRead(p, p.feed.chans, "me")
		if got := dockPageAt(t, a, p.mode()); got != "ch:me" {
			t.Errorf("%s, signed in, opens on %s", layout, got)
		}
		p.feed.chans, p.wf.chans = chans, chans
		a.pluginChannelsRead(p, chans, "me")
		if got := dockPageAt(t, a, p.mode()); got != "ch:b" {
			t.Errorf("%s, signed out, opens on %s", layout, got)
		}
	}
}
