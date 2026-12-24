package app

import (
	"testing"
	"time"

	"douyin/internal/bili"
	"douyin/internal/dy"
	"douyin/internal/fq"
	"douyin/internal/hg"
	"douyin/internal/yt"
	"github.com/egoist/mygo/ui"
)

func TestSpaceDouble1179DisabledIsImmediatePlayPause(t *testing.T) {
	t.Parallel()
	p := stub("推荐", 1)
	p.list[0].v = dy.Video{ID: "v1179", Author: "作者"}
	ready(t, p.list[0])
	a := withRoots(&app{pages: []*page{p}, posted: make(chan func(), 4), doubleSpaceLikeConfigured: true, doubleSpaceLike: false})
	tt := newTester(a)
	tt.Frame()
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if !a.paused {
		t.Fatal("first Space did not pause immediately")
	}
	tt.Advance(20 * time.Millisecond)
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if a.paused || p.list[0].v.Liked || a.likeHeartSeq != 0 {
		t.Fatalf("disabled double Space changed like state: paused=%v liked=%v hearts=%d", a.paused, p.list[0].v.Liked, a.likeHeartSeq)
	}
}

func TestGroup10SettingsPersist(t *testing.T) {
	t.Parallel()
	a := settingsApp(t, `{}`)
	if !a.doubleSpaceLike || a.refreshSavesProgress || a.escapeRefresh || a.defaultVideoPanel != "" {
		t.Fatalf("defaults: double-space=%v progress=%v esc=%v panel=%q", a.doubleSpaceLike, a.refreshSavesProgress, a.escapeRefresh, a.defaultVideoPanel)
	}
	a.doubleSpaceLikeConfigured = true
	a.doubleSpaceLike = false
	a.refreshSavesProgress = true
	a.escapeRefresh = true
	a.defaultVideoPanel = "author"
	flushTestSettings(t, a)
	b := &app{}
	b.loadSettings(a.settingsFile)
	if b.doubleSpaceLike || !b.refreshSavesProgress || !b.escapeRefresh || b.defaultVideoPanel != "author" {
		t.Fatalf("persisted values: double-space=%v progress=%v esc=%v panel=%q", b.doubleSpaceLike, b.refreshSavesProgress, b.escapeRefresh, b.defaultVideoPanel)
	}
}

func TestRefreshHistory1181RestoresPositionAndCaps(t *testing.T) {
	t.Parallel()
	p := &page{title: "推荐"}
	a := withRoots(&app{pages: []*page{p}, refreshSavesProgress: true})
	for i := 0; i < maxRefreshSnapshots+1; i++ {
		p.list = []*slot{{v: dy.Video{ID: string(rune('a' + i))}}}
		p.idx = i
		a.pushRefreshSnapshot(p)
	}
	if len(p.refreshBack) != maxRefreshSnapshots {
		t.Fatalf("snapshot count=%d, want %d", len(p.refreshBack), maxRefreshSnapshots)
	}
	old := p.refreshBack[len(p.refreshBack)-1]
	p.list = []*slot{{v: dy.Video{ID: "new"}}}
	p.idx = 0
	a.restoreRefreshSnapshot(p, old)
	if p.idx != old.idx || p.list[0].v.ID != old.list[0].v.ID {
		t.Fatalf("restore idx=%d/%d id=%q/%q", p.idx, old.idx, p.list[0].v.ID, old.list[0].v.ID)
	}
	a.refreshSavesProgress = false
	a.clearRefreshHistories()
	if len(p.refreshBack) != 0 || len(p.refreshForward) != 0 {
		t.Fatal("disabled refresh history was retained")
	}
}

func TestRefreshHistoryOtherRoots1181(t *testing.T) {
	t.Parallel()
	a := &app{refreshSavesProgress: true, mode: modeBili}
	b := newBiliApp(bili.Config{})
	a.bili = b
	b.homeList(0).items = []bili.Video{{BVID: "old"}}
	b.homeList(0).list.KeepOffset = true
	a.pushBiliRefreshSnapshot(b)
	b.homeList(0).items = []bili.Video{{BVID: "new"}}
	if !a.biliRefreshHistoryGoBack() || b.homeList(0).items[0].BVID != "old" || !b.homeList(0).list.KeepOffset {
		t.Fatalf("Bilibili refresh back did not restore list state: %+v", b.homeList(0))
	}
	if !a.biliRefreshHistoryGoForward() || b.homeList(0).items[0].BVID != "new" {
		t.Fatalf("Bilibili refresh forward did not restore new list: %+v", b.homeList(0))
	}

	y := newYTApp(yt.Config{})
	a.mode, a.yt = modeYouTube, y
	y.home.items = []yt.Video{{ID: "old"}}
	y.home.list.KeepOffset = true
	a.pushYTRefreshSnapshot(y)
	y.home.items = []yt.Video{{ID: "new"}}
	if !a.ytRefreshHistoryGoBack() || y.home.items[0].ID != "old" || !y.home.list.KeepOffset {
		t.Fatalf("YouTube refresh back did not restore list state: %+v", y.home)
	}
	if !a.ytRefreshHistoryGoForward() || y.home.items[0].ID != "new" {
		t.Fatalf("YouTube refresh forward did not restore new list: %+v", y.home)
	}

	h := newHGApp(hg.Config{})
	h.root = hgRootDiscover
	a.mode, a.hg = modeHongguo, h
	h.discoverList(h.discChannel).items = []hg.Series{{ID: "old"}}
	h.discoverList(h.discChannel).list.KeepOffset = true
	a.pushHGRefreshSnapshot(h)
	h.discoverList(h.discChannel).items = []hg.Series{{ID: "new"}}
	if !a.hgRefreshHistoryGoBack() || h.discoverList(h.discChannel).items[0].ID != "old" || !h.discoverList(h.discChannel).list.KeepOffset {
		t.Fatalf("Hongguo refresh back did not restore list state: %+v", h.discoverList(h.discChannel))
	}
	if !a.hgRefreshHistoryGoForward() || h.discoverList(h.discChannel).items[0].ID != "new" {
		t.Fatalf("Hongguo refresh forward did not restore new list: %+v", h.discoverList(h.discChannel))
	}

	a.refreshSavesProgress = false
	a.clearRefreshHistories()
	if len(b.refreshBack) != 0 || len(y.refreshBack) != 0 || len(h.refreshBack) != 0 {
		t.Fatal("disabling refresh history left a platform snapshot behind")
	}
}

func TestEscapeRefresh1182OtherRootModes(t *testing.T) {
	t.Parallel()
	setups := []struct {
		mode  appMode
		setup func(*app)
	}{
		{modeBili, func(a *app) { a.bili = &biliApp{} }},
		{modeYouTube, func(a *app) { a.yt = &ytApp{} }},
		{modeHongguo, func(a *app) { a.hg = &hgApp{} }},
		{modeFanqie, func(a *app) { a.fq = newFQApp(fq.Config{}) }},
		{modeRenren, func(a *app) { a.rr = &rrApp{} }},
		{modeTVBox, func(a *app) { a.tv = &tvApp{} }},
		{modeXimalaya, func(a *app) { a.xm = &xmApp{} }},
		{modeLive, func(a *app) { a.ml = &liveApp{} }},
	}
	for _, tc := range setups {
		a := &app{mode: tc.mode, escapeRefresh: true}
		tc.setup(a)
		if !a.refreshAtEscapeRoot() {
			t.Fatalf("mode %v did not refresh at its root", tc.mode)
		}
	}
}

func TestEscapeRefresh1182OnlyAtRoot(t *testing.T) {
	t.Parallel()
	calls := 0
	p := &page{title: "推荐", restart: func() dy.Pager[dy.Video] {
		calls++
		return nil
	}}
	a := withRoots(&app{pages: []*page{p}, mode: modeDouyin, escapeRefresh: true})
	if !a.refreshAtEscapeRoot() || calls != 1 {
		t.Fatalf("root Esc refresh=%v calls=%d", calls > 0, calls)
	}
	p2 := &page{title: "子页", restart: func() dy.Pager[dy.Video] {
		calls++
		return nil
	}}
	a.pages = []*page{p, p2}
	if a.refreshAtEscapeRoot() || calls != 1 {
		t.Fatalf("child Esc refresh calls=%d", calls)
	}
}

func TestDefaultVideoPanel1185MapsAndSkips(t *testing.T) {
	t.Parallel()
	p := stub("推荐", 1)
	p.list[0].v = dy.Video{ID: "v1185", AuthorID: "author"}
	a := withRoots(&app{pages: []*page{p}, mode: modeDouyin, defaultVideoPanel: "comments"})
	a.applyDefaultVideoPanel(p.list[0])
	if a.sheet == nil || a.sheet.tab != sheetTabComments {
		t.Fatalf("comments panel=%v", a.sheet)
	}
	a.sheet = nil
	a.defaultVideoPanel = "related"
	a.applyDefaultVideoPanel(p.list[0])
	if a.sheet == nil || a.sheet.tab != sheetTabRelated {
		t.Fatalf("related panel=%v", a.sheet)
	}
	p.list[0].v.Live = &dy.Live{RoomID: "live"}
	a.sheet = nil
	a.applyDefaultVideoPanel(p.list[0])
	if a.sheet != nil {
		t.Fatal("live video opened a default side panel")
	}
}

func TestRefreshHistoryAndEscapeGridAndCrossModeGuards(t *testing.T) {
	t.Parallel()
	// 1. Esc while playing a Douyin grid video must exit playback without refreshing the grid.
	refreshes := 0
	p := stub("推荐", 2)
	p.grid, p.playing, p.idx = true, true, 1
	p.restart = func() dy.Pager[dy.Video] {
		refreshes++
		return func() ([]dy.Video, error) { return nil, nil }
	}
	a := withRoots(&app{pages: []*page{p}, mode: modeDouyin, escapeRefresh: true, refreshSavesProgress: true})
	a.escape()
	if p.playing || refreshes != 0 {
		t.Fatalf("first Esc on grid video: playing=%v refreshes=%d; want false, 0", p.playing, refreshes)
	}
	a.escape()
	if refreshes != 1 {
		t.Fatalf("second Esc at exhausted grid root: refreshes=%d; want 1", refreshes)
	}

	// 2. Back while playing a grid video exits the video first before restoring a refresh snapshot;
	// and Back in Bilibili must never hijack Douyin's refresh history.
	p2 := stub("推荐", 2)
	p2.grid = true
	p2.refreshBack = []pageRefreshSnapshot{{list: stub("旧", 1).list, idx: 0}}
	p2.playing, p2.idx = true, 1
	a2 := withRoots(&app{
		pages:                []*page{p2},
		mode:                 modeDouyin,
		refreshSavesProgress: true,
		bili:                 &biliApp{stack: []*biliPage{{kind: biliPageSearch}}},
	})
	if !a2.navigationGoBack() || p2.playing || len(p2.refreshBack) != 1 {
		t.Fatalf("Back on playing grid video should exit video first: playing=%v refreshBack=%d", p2.playing, len(p2.refreshBack))
	}
	a2.mode = modeBili
	if !a2.navigationGoBack() || len(a2.bili.stack) != 0 || len(p2.refreshBack) != 1 {
		t.Fatalf("Back in Bili should pop Bili stack without touching Douyin refreshBack: biliStack=%d dyBack=%d", len(a2.bili.stack), len(p2.refreshBack))
	}
	if a2.navigationGoBack() || len(p2.refreshBack) != 1 {
		t.Fatalf("Back at Bili root must not hijack Douyin refreshBack: dyBack=%d", len(p2.refreshBack))
	}

	// 3. In three-column mode on a root feed (comments kept open), Esc at root still refreshes (#1182).
	threeRefreshes := 0
	p3 := stub("推荐", 1)
	p3.restart = func() dy.Pager[dy.Video] {
		threeRefreshes++
		return func() ([]dy.Video, error) { return nil, nil }
	}
	a3 := withRoots(&app{
		pages:         []*page{p3},
		mode:          modeDouyin,
		escapeRefresh: true,
		threeColOn:    true,
		sheet:         &sheet{tab: sheetTabComments},
	})
	a3.escape()
	if threeRefreshes != 1 {
		t.Fatalf("Esc at three-column feed root: refreshes=%d; want 1", threeRefreshes)
	}
}
