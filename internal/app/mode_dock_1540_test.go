package app

import (
	"encoding/json"
	"slices"
	"testing"

	"douyin/internal/plugin"
)

// dockPageAt is the entry id of the page m is at, as its sidebar marks it.
func dockPageAt(t *testing.T, a *app, m appMode) string {
	t.Helper()
	for _, it := range a.shownDock(m, a.modeDockCatalog(m), a.modeDockState(m)) {
		if it.isPage && it.on {
			return it.id
		}
	}
	t.Fatalf("%v is at no page its sidebar shows", m)
	return ""
}

// #1540: 设置 → 外观与窗口 lists the entries of the mode in use. One hidden
// leaves its sidebar and no other's; hiding the page shown opens the first one
// left; after a restart the mode opens there.
func TestSidebarEntriesHideByMode1540(t *testing.T) {
	a, tt := allModesApp(t)
	dongpian := pluginMode("dongpian")
	for _, tc := range []struct {
		mode    appMode
		pages   []string // hidden in turn, the first one shown first
		gone    []string
		at      string
		another string // stays
	}{
		{modeHongguo, []string{"引力场", "刷剧"}, []string{"orbit", "feed"}, "discover", "发现"},
		{modeYouTube, []string{"首页"}, []string{"home"}, "explore", "探索"},
		{modeRenren, []string{"首页"}, []string{"home"}, "filter", "分类"},
		{modeTVBox, []string{"发现"}, []string{"discover"}, "vod", "片库"},
		{modeFanqie, []string{"书架"}, []string{"shelf"}, "mall", "书城"},
		{modeXimalaya, []string{"推荐", "分类", "榜单", "我的"}, []string{"cat", "rank", "rec", "sub"}, "hist", "历史"},
		{modeLive, []string{"我的订阅", "虎牙"}, []string{"follows", "pf:huya"}, "hot", "斗鱼"},
		{dongpian, []string{"推荐"}, []string{"home"}, "catalog", "影视库"},
	} {
		a.settingsOpen, a.sidebarModeSet = false, false
		a.switchMode(tc.mode)
		tt.Frame()
		a.openSettings(settingsLook)
		tt.Frame()
		for _, label := range tc.pages {
			if tc.mode == modeHongguo && label == "刷剧" {
				a.hideDockEntry(tc.mode, a.modeDockCatalog(tc.mode), "feed", true) // off the player's page
				continue
			}
			clickScrolled(t, tt, "显示 "+label)
			tt.Frame()
		}
		if got := slices.Sorted(slices.Values(a.current().HiddenDocks[tc.mode.String()])); !slices.Equal(got, slices.Sorted(slices.Values(tc.gone))) {
			t.Fatalf("%v hides %v, want %v", tc.mode, got, tc.gone)
		}
		if tc.mode == modeHongguo {
			a.hgSelectRoot(hgRootDiscover)
		}
		if got := dockPageAt(t, a, tc.mode); got != tc.at {
			t.Fatalf("%v is at %s, want %s", tc.mode, got, tc.at)
		}
		a.settingsOpen = false
		tt.Frame()
		if !tt.HasText(tc.another) {
			t.Fatalf("%v lost %s: %q", tc.mode, tc.another, tt.Texts())
		}
	}
	if s := a.current(); s.HiddenDock != nil || s.HiddenBiliDock != nil || s.LocalFavDockOff {
		t.Fatalf("抖音, B 站 or 本地收藏 changed: %v %v %v", s.HiddenDock, s.HiddenBiliDock, s.LocalFavDockOff)
	}

	b, err := json.Marshal(a.current())
	if err != nil {
		t.Fatal(err)
	}
	var s settings
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	next, nt := allModesApp(t)
	next.applySettings(s, false, "")
	for m, want := range map[appMode]string{modeHongguo: "discover", modeYouTube: "explore", modeRenren: "filter", modeTVBox: "vod", modeFanqie: "mall", modeXimalaya: "hist", modeLive: "hot", dongpian: "catalog"} {
		next.switchMode(m)
		nt.Frame()
		if got := dockPageAt(t, next, m); got != want {
			t.Fatalf("after a restart %v opens at %s, want %s", m, got, want)
		}
	}
}

// The last page stays, and is the one shown should a file hide them all.
func TestSidebarKeepsAPage1540(t *testing.T) {
	t.Parallel()
	a := settingsApp(t, `{"hiddenDocks":{"renren":["home","filter","rank","mine","hist"],"gone-plugin":["home"]},"hiddenDock":["local-fav"]}`)
	cat := a.modeDockCatalog(modeRenren)
	if l := a.modeDockLayout(modeRenren, cat); l.isHidden("home", nil) || !l.isHidden("mine", nil) || !l.isHidden("hist", nil) {
		t.Fatalf("hidden %v", l.hidden)
	}
	a.hideDockEntry(modeRenren, cat, "rank", false)
	a.hideDockEntry(modeRenren, cat, "home", true)
	a.hideDockEntry(modeRenren, cat, "rank", true) // the last one: refused
	if l := a.modeDockLayout(modeRenren, cat); l.isHidden("rank", nil) || l.visiblePageCount(nil) != 1 {
		t.Fatalf("hidden %v", l.hidden)
	}
	if s := a.current(); !slices.Equal(s.HiddenDocks["gone-plugin"], []string{"home"}) || !slices.Equal(s.HiddenDock, []string{"local-fav"}) {
		t.Fatalf("saved %v, 抖音 %v", s.HiddenDocks, s.HiddenDock)
	}
}

// TikTok opens at the first page left, back from another mode too.
func TestSidebarTikTokPage1540(t *testing.T) {
	a, tt := allModesApp(t)
	a.switchMode(modeTikTok)
	tt.Frame()
	cat := a.modeDockCatalog(modeTikTok)
	a.hideDockEntry(modeTikTok, cat, "tt-feed", true)
	if a.pages[0] != a.ttFollow {
		t.Fatalf("at %q, want 关注", a.pages[0].title)
	}
	a.switchMode(modeRenren)
	a.hideDockEntry(modeTikTok, cat, "tt-follow", true)
	a.switchMode(modeTikTok)
	if a.pages[0] != a.ttLive {
		t.Fatalf("back at %q, want 直播", a.pages[0].title)
	}
}

// A plugin's channels hide one by one. Those it names only signed in stay
// hidden though its manifest does not list them.
func TestSidebarPluginChannels1540(t *testing.T) {
	t.Parallel()
	for _, layout := range []string{plugin.LayoutFeed, plugin.LayoutTimeline, plugin.LayoutWaterfall} {
		a := settingsApp(t, `{"hiddenDocks":{"chans":["ch:a","ch:me"]}}`)
		chans := []plugin.ChannelSpec{{ID: "a", Title: "甲"}, {ID: "b", Title: "乙"}, {ID: "c", Title: "丙"}}
		p := newPluginApp("chans", plugin.Manifest{ID: "chans", Name: "Chans", Layout: layout, Channels: chans}, nil, nil, "")
		a.plugins = map[string]*pluginApp{"chans": p}
		a.landInstance(p)
		m := p.mode()
		if got := dockPageAt(t, a, m); got != "ch:b" {
			t.Fatalf("%s opens at %s, want ch:b", layout, got)
		}
		a.mode, a.activePluginID = m, "chans"
		a.hideDockEntry(m, a.modeDockCatalog(m), "ch:b", true)
		if got := dockPageAt(t, a, m); got != "ch:c" {
			t.Fatalf("%s went to %s, want ch:c", layout, got)
		}
		if got := a.hiddenDocks["chans"]; !slices.Equal(got, []string{"ch:a", "ch:b", "ch:me"}) {
			t.Fatalf("%s hides %v", layout, got)
		}
		p.feed.chans = []plugin.ChannelSpec{{ID: "a"}, {ID: "d"}}
		p.wf.chans = p.feed.chans
		a.pluginChannelsRead(p, p.wf.chans, "c")
		if got := dockPageAt(t, a, m); got != "ch:d" {
			t.Fatalf("%s: its new channels leave it at %s, want ch:d", layout, got)
		}
	}
}
