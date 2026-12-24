package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"douyin/internal/bili"
	"douyin/internal/dy"
	"douyin/internal/fq"
	"douyin/internal/hg"
	livepkg "douyin/internal/live"
	"douyin/internal/rr"
	"douyin/internal/tvbox"
	"douyin/internal/xm"
	"douyin/internal/yt"
)

func newTestBrowserApp() (*app, *stubBiliService, *stubYTService) {
	bSvc := &stubBiliService{
		searchFn: func(_ context.Context, keyword string, _ int) ([]bili.Video, bool, error) {
			return []bili.Video{{BVID: "BV_" + keyword, Title: "Bili " + keyword}}, false, nil
		},
		recommendFn: func(_ context.Context, _ int) ([]bili.Video, error) {
			return []bili.Video{{BVID: "BV_HOME", Title: "Bili Home"}}, nil
		},
	}
	ySvc := &stubYTService{
		searchFn: func(_ context.Context, query, _ string) (yt.FeedPage, error) {
			return yt.FeedPage{Items: []yt.Video{{ID: "YT_" + query, Title: "YT " + query}}}, nil
		},
		homeFn: func(_ context.Context, _ string) (yt.FeedPage, error) {
			return yt.FeedPage{Items: []yt.Video{{ID: "YT_HOME", Title: "YT Home"}}}, nil
		},
	}
	home := &page{title: "引力场", grid: true}
	feed := &page{title: "推荐"}
	picks := &page{title: "精选", grid: true}
	a := &app{
		mode:     modeDouyin,
		posted:   make(chan func(), 128),
		home:     home,
		feed:     feed,
		picks:    picks,
		pages:    []*page{home},
		stacks:   map[*page][]*page{},
		tabPages: map[int]*page{0: picks},
		newBiliService: func(bili.Config) bili.Service {
			return bSvc
		},
		newYTService: func(yt.Config) yt.Service {
			return ySvc
		},
	}
	return a, bSvc, ySvc
}

func TestBrowserTabsMultiInstanceBiliAndDouyinIsolation(t *testing.T) {
	t.Parallel()
	a, _, _ := newTestBrowserApp()
	a.setBrowserMode(true)
	if !a.browser.on || len(a.browser.tabs) != 1 {
		t.Fatalf("expected 1 initial tab, got on=%v len=%d", a.browser.on, len(a.browser.tabs))
	}
	dy1 := a.browser.tabs[0]
	dy1Search := &page{title: "搜索：猫猫", grid: true, query: "猫猫"}
	a.pages = append(a.pages, dy1Search)
	a.query = "猫猫"

	// Open a second Douyin tab and verify completely independent pages/roots/query.
	dy2 := a.openModeBrowserTab(modeDouyin, false)
	if dy2.short == nil || dy1.short == nil {
		t.Fatal("expected both Douyin tabs to own shortTabSession")
	}
	if dy2.short == dy1.short || dy2.short.home == dy1.short.home || dy2.short.feed == dy1.short.feed {
		t.Fatal("expected independent shortTabSession and root pages across sibling Douyin tabs")
	}
	dy2Search := &page{title: "搜索：狗狗", grid: true, query: "狗狗"}
	a.pages = append(a.pages, dy2Search)
	a.query = "狗狗"

	a.activateBrowserTab(dy1.id)
	if a.query != "猫猫" || a.cur().query != "猫猫" {
		t.Fatalf("dy1 state clobbered: query=%q cur.query=%q", a.query, a.cur().query)
	}
	a.activateBrowserTab(dy2.id)
	if a.query != "狗狗" || a.cur().query != "狗狗" {
		t.Fatalf("dy2 state clobbered: query=%q cur.query=%q", a.query, a.cur().query)
	}

	// Open two Bilibili tabs sharing svc/img while keeping isolated stacks and searches.
	b1 := a.openModeBrowserTab(modeBili, false)
	a.biliSearch("golang")
	drain(t, a, func() bool {
		top := a.bili.top()
		return top != nil && top.results != nil && top.results.loaded
	})

	b2 := a.openModeBrowserTab(modeBili, false)
	if b1.bili == nil || b2.bili == nil {
		t.Fatal("expected both Bilibili tabs to have *biliApp instances")
	}
	if b1.bili == b2.bili {
		t.Fatal("expected sibling Bilibili tabs to have distinct *biliApp instances")
	}
	if b1.bili.svc != b2.bili.svc {
		t.Fatal("expected sibling Bilibili tabs to share canonical bili.Service")
	}
	if b1.bili.img == nil || b1.bili.img != b2.bili.img {
		t.Fatal("expected sibling Bilibili tabs to share canonical cover cache")
	}

	a.biliSearch("rust")
	drain(t, a, func() bool {
		top := a.bili.top()
		return top != nil && top.results != nil && top.results.loaded
	})

	if got := a.browserTabTitle(b1); !strings.Contains(got, "golang") {
		t.Fatalf("expected b1 title to contain golang, got %q", got)
	}
	if got := a.browserTabTitle(b2); !strings.Contains(got, "rust") {
		t.Fatalf("expected b2 title to contain rust, got %q", got)
	}

	// Switching back to b1 restores its own stack and results without touching b2.
	a.activateBrowserTab(b1.id)
	if a.bili != b1.bili || a.bili.top() == nil || a.bili.top().query != "golang" {
		t.Fatalf("expected b1 mounted with query golang, got top=%+v", a.bili.top())
	}
	if len(b1.bili.top().results.items) != 1 || b1.bili.top().results.items[0].BVID != "BV_golang" {
		t.Fatalf("unexpected b1 results: %+v", b1.bili.top().results.items)
	}
	if b2.bili.top() == nil || b2.bili.top().query != "rust" || len(b2.bili.top().results.items) != 1 {
		t.Fatalf("b2 state corrupted after switching to b1: %+v", b2.bili.top())
	}
}

func TestBrowserTabsInstantSuspendAndResume(t *testing.T) {
	t.Parallel()
	a, _, _ := newTestBrowserApp()
	a.setBrowserMode(true)

	// Switching tabs preserves live simultaneous background playback (does NOT
	// close decoders or disrupt outgoing pages), while sleepBrowserTab and
	// closeBrowserTab DO release hardware decoders and preserve resume timestamps.
	b1 := a.openModeBrowserTab(modeBili, false)
	biliFP := &fakeHGVideoPlayer{playing: true, pos: 42 * time.Second, dur: 120 * time.Second}
	b1.bili.player = &biliPlayer{
		video: bili.Video{BVID: "BV1TEST", Title: "Bili Test Video"},
		pl:    players{vp: biliFP},
	}
	b1.bili.stack = []*biliPage{{kind: biliPagePlayer, video: b1.bili.player.video}}
	b1.bili.img.m["https://example.com/cover.jpg"] = &picture{}

	if !a.browserTabPlaying(b1) {
		t.Fatal("expected active playing Bilibili tab to report playing=true")
	}

	b2 := a.openModeBrowserTab(modeBili, false)
	if biliFP.closed || b1.bili.player.pl.vp != biliFP {
		t.Fatal("switching tabs must keep outgoing Bilibili tab's decoder alive for simultaneous background playback")
	}
	if !a.browserTabPlaying(b1) {
		t.Fatal("expected live playing background Bilibili tab to still report playing=true")
	}
	if b2.bili == nil || a.bili != b2.bili {
		t.Fatal("expected b2 to be active")
	}

	// Sleeping b1 DOES release its hardware decoder while preserving resume=42s and shared cover cache.
	a.sleepBrowserTab(b1.id)
	if !b1.sleeping {
		t.Fatal("expected b1.sleeping=true after sleepBrowserTab")
	}
	if !biliFP.closed || b1.bili.player.pl.vp != nil {
		t.Fatal("expected sleeping Bilibili tab's hardware player to be closed")
	}
	if b1.bili.player.resume != 42*time.Second {
		t.Fatalf("expected sleeping Bilibili tab resume=42s, got %v", b1.bili.player.resume)
	}
	if len(b1.bili.img.m) == 0 {
		t.Fatal("expected shared Bilibili cover cache to survive when sibling Bili tab exists")
	}
	if a.browserTabPlaying(b1) {
		t.Fatal("expected sleeping Bilibili tab to report playing=false")
	}

	// YouTube: switching tabs keeps decoder alive; closing releases decoder and preserves resume.
	y1 := a.openModeBrowserTab(modeYouTube, false)
	ytFP := &fakeHGVideoPlayer{playing: true, pos: 95 * time.Second, dur: 300 * time.Second}
	y1.yt.player = &ytPlayer{
		video: yt.Video{ID: "YT1", Title: "YT Video"},
		pl:    players{vp: ytFP},
	}
	y1.yt.stack = []*ytPage{{kind: ytPagePlayer, video: y1.yt.player.video}}
	y1.yt.img.m["https://i.ytimg.com/vi/YT1/hqdefault.jpg"] = &picture{}

	_ = a.openModeBrowserTab(modeYouTube, false)
	if ytFP.closed || y1.yt.player.pl.vp != ytFP {
		t.Fatal("switching tabs must keep outgoing YouTube tab's decoder alive")
	}
	if !a.browserTabPlaying(y1) {
		t.Fatal("expected live background YouTube tab to report playing=true")
	}
	a.closeBrowserTab(y1.id)
	if !ytFP.closed || y1.yt.player.pl.vp != nil {
		t.Fatal("expected closed YouTube tab's decoder to be closed")
	}
	if y1.yt.player.resume != 95*time.Second {
		t.Fatalf("expected closed YouTube tab resume=95s, got %v", y1.yt.player.resume)
	}
	if len(y1.yt.img.m) == 0 {
		t.Fatal("expected shared YouTube cover cache to survive when sibling YT tab exists")
	}

	// Douyin: switching tabs keeps slot & held decoders alive; sleeping releases them while preserving pages & resume.
	dy1 := a.browser.tabs[0]
	a.activateBrowserTab(dy1.id)
	dyFP := &fakeHGVideoPlayer{playing: true, pos: 15 * time.Second}
	heldFP := &fakeHGVideoPlayer{playing: false, pos: 8 * time.Second}
	feedSlot := &slot{v: dy.Video{ID: "v1", Desc: "测试抖音视频"}, players: players{vp: dyFP}, resume: 15 * time.Second}
	heldSlot := &slot{v: dy.Video{ID: "v2", Desc: "后台视频"}, players: players{vp: heldFP}, resume: 8 * time.Second}
	a.feed.list = []*slot{feedSlot}
	a.feed.idx = 0
	a.pages = []*page{a.feed}
	a.held = heldSlot

	if !a.browserTabPlaying(dy1) {
		t.Fatal("expected active Douyin tab to report playing=true")
	}
	_ = a.openModeBrowserTab(modeDouyin, false)
	if dyFP.closed || feedSlot.vp != dyFP {
		t.Fatal("switching tabs must keep outgoing Douyin tab's slot player alive")
	}
	if !a.browserTabPlaying(dy1) {
		t.Fatal("expected live background Douyin tab to report playing=true")
	}
	a.sleepBrowserTab(dy1.id)
	if !dyFP.closed || feedSlot.vp != nil {
		t.Fatal("expected sleeping Douyin tab's slot player to be closed")
	}
	if !heldFP.closed || heldSlot.vp != nil {
		t.Fatal("expected sleeping Douyin tab's held player to be closed")
	}
	if dy1.short == nil || len(dy1.short.pages) != 1 || len(dy1.short.pages[0].list) != 1 {
		t.Fatal("expected sleeping Douyin tab's page stack and list to remain intact")
	}
}

func TestBrowserTabsRunInBackgroundTabNonDisruptive(t *testing.T) {
	t.Parallel()
	a, _, _ := newTestBrowserApp()
	a.setBrowserMode(true)
	fg := a.browser.tabs[0]

	fgPlayer := &fakeHGVideoPlayer{playing: true, pos: 12 * time.Second}
	fgSlot := &slot{v: dy.Video{ID: "fg1", Desc: "正在播放的抖音"}, players: players{vp: fgPlayer}}
	a.feed.list = []*slot{fgSlot}
	a.feed.idx = 0
	a.pages = []*page{a.feed}
	a.query = "foreground-query"

	bgBili := a.openModeBrowserTab(modeBili, true)
	bgYT := a.openModeBrowserTab(modeYouTube, true)
	bgDY := a.openModeBrowserTab(modeDouyin, true)

	if a.browser.activeID != fg.id || a.mode != modeDouyin {
		t.Fatalf("background tab creation must not change active tab: active=%d mode=%v", a.browser.activeID, a.mode)
	}

	// Run Bili search + open a fake player inside background Bili tab; player must be suspended immediately
	// while async search results still land via ownsBili.
	bgBiliFP := &fakeHGVideoPlayer{playing: true, pos: 5 * time.Second}
	a.browserRunInTab(bgBili, func() {
		a.biliSearch("background-bili")
		a.bili.player = &biliPlayer{
			video: bili.Video{BVID: "BV_BG", Title: "BG Video"},
			pl:    players{vp: bgBiliFP},
		}
	})

	if !bgBiliFP.closed || bgBili.bili.player.pl.vp != nil {
		t.Fatal("expected browserRunInTab to suspend any decoder opened on a background tab")
	}
	if bgBili.bili.player.resume != 5*time.Second {
		t.Fatalf("expected background bili resume=5s, got %v", bgBili.bili.player.resume)
	}

	// Run YouTube search in background YT tab and verify async results populate via ownsYT.
	a.browserRunInTab(bgYT, func() {
		a.ytSearch("background-yt")
	})

	// Run Douyin navigation in background Douyin tab and verify foreground Douyin is completely untouched.
	bgDYFP := &fakeHGVideoPlayer{playing: true}
	a.browserRunInTab(bgDY, func() {
		a.query = "bg-douyin"
		p := &page{
			title: "搜索：bg-douyin",
			grid:  true,
			query: "bg-douyin",
			list:  []*slot{{v: dy.Video{ID: "bg-v"}, players: players{vp: bgDYFP}}},
		}
		a.pages = append(a.pages, p)
	})

	if !bgDYFP.closed {
		t.Fatal("expected background Douyin decoder opened inside browserRunInTab to be closed")
	}
	if a.browser.activeID != fg.id || a.mode != modeDouyin {
		t.Fatalf("foreground tab changed after browserRunInTab: active=%d mode=%v", a.browser.activeID, a.mode)
	}
	if fgPlayer.closed || fgSlot.vp != fgPlayer {
		t.Fatal("foreground active video player must NOT be closed or touched by browserRunInTab")
	}
	if a.query != "foreground-query" || a.cur() != a.feed {
		t.Fatalf("foreground Douyin state clobbered: query=%q cur=%v", a.query, a.cur())
	}
	if bgDY.short == nil || bgDY.short.query != "bg-douyin" || len(bgDY.short.pages) != 2 {
		t.Fatalf("background Douyin tab state not captured: %+v", bgDY.short)
	}

	// Drain posted async callbacks: BOTH background Bili and background YT searches must populate
	// even though Douyin fg tab is active!
	drain(t, a, func() bool {
		bTop := bgBili.bili.top()
		yTop := bgYT.yt.top()
		return bTop != nil && bTop.results.loaded && yTop != nil && yTop.results.loaded
	})
	if got := bgBili.bili.top().results.items; len(got) != 1 || got[0].BVID != "BV_background-bili" {
		t.Fatalf("background Bili async search did not land: %+v", got)
	}
	if got := bgYT.yt.top().results.items; len(got) != 1 || got[0].ID != "YT_background-yt" {
		t.Fatalf("background YT async search did not land: %+v", got)
	}
}

func TestBrowserTabsPinMuteDuplicateCloseReopenModeSwitchAndRoundTrip(t *testing.T) {
	t.Parallel()
	a, _, _ := newTestBrowserApp()
	a.setBrowserMode(true)
	t1 := a.browser.tabs[0]
	t2 := a.openModeBrowserTab(modeBili, false)
	t3 := a.openModeBrowserTab(modeYouTube, false)

	// Pinning t3 moves it to the pinned prefix ahead of unpinned tabs.
	a.togglePinBrowserTab(t3.id)
	if a.browser.tabs[0].id != t3.id || !t3.pinned {
		t.Fatalf("expected pinned t3 at index 0, got order [%d, %d, %d]", a.browser.tabs[0].id, a.browser.tabs[1].id, a.browser.tabs[2].id)
	}
	// Opening a new unpinned tab while pinned t3 is active must place it AFTER pinned tabs.
	nt := a.openNewBrowserTab()
	if a.browser.tabs[0].id != t3.id || a.browser.tabs[1].id != nt.id {
		t.Fatalf("new unpinned tab broke pinned prefix: first=%d second=%d", a.browser.tabs[0].id, a.browser.tabs[1].id)
	}
	// Moving across pinned/unpinned boundary is rejected.
	a.moveBrowserTab(0, 1)
	if a.browser.tabs[0].id != t3.id {
		t.Fatal("moveBrowserTab must not cross pinned/unpinned boundary")
	}
	// Pinned tab cannot be closed.
	a.closeBrowserTab(t3.id)
	if a.browserTabByID(t3.id) == nil {
		t.Fatal("pinned tab must not be closed")
	}

	// Mode switch from New Tab Page converts active tab into a fresh YouTube session.
	a.activateBrowserTab(nt.id)
	a.changeMainMode(modeYouTube, false)
	if nt.kind != browserTabMode || nt.mode != modeYouTube || nt.yt == nil || nt.yt == t3.yt {
		t.Fatalf("expected New Tab converted to isolated YT tab: kind=%v mode=%v sameYT=%v", nt.kind, nt.mode, nt.yt == t3.yt)
	}

	// Mode switch inside an active mode tab converts only that tab without clobbering sibling Bili tab t2.
	a.activateBrowserTab(t2.id)
	a.biliSearch("keep-me")
	a.activateBrowserTab(t1.id)
	a.changeMainMode(modeBili, false)
	if t1.mode != modeBili || t1.bili == nil || t1.bili == t2.bili {
		t.Fatalf("expected t1 converted to fresh isolated Bili instance without touching t2")
	}
	if t2.bili.top() == nil || t2.bili.top().query != "keep-me" {
		t.Fatalf("sibling Bili tab t2 clobbered by mode switch on t1")
	}

	// Duplicate Bili tab clones search query into a separate *biliApp instance.
	dup := a.duplicateBrowserTab(t2.id)
	if dup == nil || dup.bili == nil || dup.bili == t2.bili {
		t.Fatal("duplicateBrowserTab must create a distinct *biliApp instance")
	}
	if dup.bili.top() == nil || dup.bili.top().query != "keep-me" {
		t.Fatalf("expected duplicated Bili tab to clone search query, got top=%+v", dup.bili.top())
	}

	// Per-tab mute applies directly to each tab's player without stomping global a.muted.
	a.volume = 0.8
	a.muted = false
	t2FP := &fakeHGVideoPlayer{playing: true, volume: 0.8}
	t2.bili.player = &biliPlayer{video: bili.Video{BVID: "BV_MUTE"}, pl: players{vp: t2FP}}
	a.activateBrowserTab(t2.id)
	a.toggleMuteBrowserTab(t2.id)
	if !t2.muted || a.muted {
		t.Fatalf("expected per-tab mute to keep global a.muted unchanged: tab=%v app=%v", t2.muted, a.muted)
	}
	if !t2FP.muted || t2FP.volume != 0 {
		t.Fatalf("expected muted tab player to receive muted=true volume=0, got muted=%v vol=%v", t2FP.muted, t2FP.volume)
	}
	a.activateBrowserTab(t1.id)
	if a.muted || !t2.muted {
		t.Fatalf("expected switching tabs to preserve global and per-tab mute: app=%v t2=%v", a.muted, t2.muted)
	}
	// Toggling mute on a background tab does not switch away from active t1.
	a.toggleMuteBrowserTab(t2.id)
	if a.browser.activeID != t1.id {
		t.Fatalf("toggling mute on background tab must not switch active tab: active=%d", a.browser.activeID)
	}
	if t2.muted || t2FP.muted || t2FP.volume != 0.8 {
		t.Fatalf("expected unmuting background tab to restore its volume: tab=%v fpMuted=%v fpVol=%v", t2.muted, t2FP.muted, t2FP.volume)
	}

	// Close & reopenClosedBrowserTab restores the closed tab and its state.
	a.closeBrowserTab(dup.id)
	if a.browserTabByID(dup.id) != nil {
		t.Fatal("expected dup tab removed after close")
	}
	reopened := a.reopenClosedBrowserTab()
	if reopened == nil || reopened.id != dup.id || a.browser.activeID != dup.id {
		t.Fatalf("expected reopened tab id=%d active, got %+v active=%d", dup.id, reopened, a.browser.activeID)
	}
	if reopened.bili == nil || reopened.bili.top() == nil || reopened.bili.top().query != "keep-me" {
		t.Fatal("expected reopened tab to preserve its isolated session and search page")
	}

	// Unpin t3, verify closeOtherBrowserTabs and closeBrowserTabsToRight respect pinned state.
	a.togglePinBrowserTab(t3.id)
	a.togglePinBrowserTab(t1.id) // pin t1 so it survives closeOtherBrowserTabs
	a.closeOtherBrowserTabs(t2.id)
	if len(a.browser.tabs) != 2 || a.browserTabByID(t1.id) == nil || a.browserTabByID(t2.id) == nil {
		t.Fatalf("expected only pinned t1 and kept t2 to survive, got %d tabs", len(a.browser.tabs))
	}

	// Teardown round-trip to classic mode leaves active mode cleanly mounted and suspends background tabs.
	a.activateBrowserTab(t2.id)
	a.setBrowserMode(false)
	if a.browser.on || len(a.browser.tabs) != 0 || a.browser.activeID != 0 {
		t.Fatalf("expected clean teardown to classic mode, got on=%v tabs=%d active=%d", a.browser.on, len(a.browser.tabs), a.browser.activeID)
	}
	if a.mode != modeBili || a.bili != t2.bili {
		t.Fatalf("expected classic mode to retain active tab's mode and instance, got mode=%v", a.mode)
	}
}

func TestBrowserTabsTitlesAcrossModes(t *testing.T) {
	t.Parallel()
	a, _, _ := newTestBrowserApp()
	a.setBrowserMode(true)

	nt := &browserTab{id: 100, kind: browserTabNew}
	if got := a.browserTabTitle(nt); got != tl("新标签页") {
		t.Fatalf("new tab title = %q", got)
	}

	biliVideoTab := &browserTab{
		id: 101, kind: browserTabMode, mode: modeBili,
		bili: &biliApp{
			stack:  []*biliPage{{kind: biliPagePlayer}},
			player: &biliPlayer{video: bili.Video{Title: "Go 并发实战"}},
		},
	}
	if got := a.browserTabTitle(biliVideoTab); got != "Go 并发实战" {
		t.Fatalf("bili video title = %q", got)
	}

	biliSpaceTab := &browserTab{
		id: 102, kind: browserTabMode, mode: modeBili,
		bili: &biliApp{
			stack: []*biliPage{{kind: biliPageSpace, space: &biliSpaceState{fallbackName: "影视飓风"}}},
		},
	}
	if got := a.browserTabTitle(biliSpaceTab); got != "影视飓风" {
		t.Fatalf("bili space title = %q", got)
	}

	ytTab := &browserTab{
		id: 103, kind: browserTabMode, mode: modeYouTube,
		yt: &ytApp{
			stack:  []*ytPage{{kind: ytPagePlayer}},
			player: &ytPlayer{video: yt.Video{Title: "System Design Deep Dive"}},
		},
	}
	if got := a.browserTabTitle(ytTab); got != "System Design Deep Dive" {
		t.Fatalf("yt video title = %q", got)
	}

	dySnippetTab := &browserTab{
		id: 104, kind: browserTabMode, mode: modeDouyin,
		short: &shortTabSession{
			mode: modeDouyin,
			pages: []*page{{
				title: "推荐",
				idx:   0,
				list:  []*slot{{v: dy.Video{Desc: "这是一条非常非常非常非常非常长的抖音短视频文案标题超过二十四个字符"}}},
			}},
		},
	}
	if got := a.browserTabTitle(dySnippetTab); !strings.HasSuffix(got, "…") || len([]rune(got)) != 25 {
		t.Fatalf("douyin snippet title = %q (runes=%d)", got, len([]rune(got)))
	}

	hgTab := &browserTab{
		id: 105, kind: browserTabMode, mode: modeHongguo,
		hg: &hgApp{player: &hgPlayer{series: hg.Series{Title: "霸总短剧"}}},
	}
	if got := a.browserTabTitle(hgTab); got != "霸总短剧" {
		t.Fatalf("hongguo title = %q", got)
	}

	fqTab := &browserTab{
		id: 106, kind: browserTabMode, mode: modeFanqie,
		fq: &fqApp{stack: []*fqPage{{kind: fqPageDetail, detail: &fqDetailState{summary: fq.BookSummary{Title: "诡秘之主"}}}}},
	}
	if got := a.browserTabTitle(fqTab); got != "诡秘之主" {
		t.Fatalf("fanqie title = %q", got)
	}

	rrTab := &browserTab{
		id: 107, kind: browserTabMode, mode: modeRenren,
		rr: &rrApp{player: &rrPlayer{drama: rr.Drama{Title: "绝命毒师"}}},
	}
	if got := a.browserTabTitle(rrTab); got != "绝命毒师" {
		t.Fatalf("renren title = %q", got)
	}

	tvTab := &browserTab{
		id: 108, kind: browserTabMode, mode: modeTVBox,
		tv: &tvApp{player: &tvPlayer{vod: tvbox.Vod{Title: "星际穿越"}}},
	}
	if got := a.browserTabTitle(tvTab); got != "星际穿越" {
		t.Fatalf("tvbox title = %q", got)
	}

	liveTab := &browserTab{
		id: 109, kind: browserTabMode, mode: modeLive,
		ml: &liveApp{
			focusedSlot: 0,
			cells: [4]*liveCell{
				{platform: livepkg.PlatformBili, roomID: "123", title: "英雄联盟总决赛"},
			},
		},
	}
	if got := a.browserTabTitle(liveTab); got != "英雄联盟总决赛" {
		t.Fatalf("live title = %q", got)
	}

	xmTab := &browserTab{
		id: 110, kind: browserTabMode, mode: modeXimalaya,
		xm: &xmApp{player: xmPlayerState{active: true, track: xm.Track{Title: "三体有声书 第1集"}}},
	}
	if got := a.browserTabTitle(xmTab); got != "三体有声书 第1集" {
		t.Fatalf("ximalaya title = %q", got)
	}

	customTab := &browserTab{id: 111, kind: browserTabMode, mode: modeHongguo, customTitle: "自定义标签"}
	if got := a.browserTabTitle(customTab); got != "自定义标签" {
		t.Fatalf("custom title = %q", got)
	}
}
