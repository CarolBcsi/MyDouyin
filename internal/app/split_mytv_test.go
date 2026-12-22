package app

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/tvbox"
)

type splitLiveService struct {
	*fakeTVService
	bySource map[string][]tvbox.LiveGroup
}

func (s *splitLiveService) LoadLive(ctx context.Context, src tvbox.LiveSource) ([]tvbox.LiveGroup, error) {
	if gs, ok := s.bySource[src.URL]; ok {
		return gs, nil
	}
	return s.fakeTVService.LoadLive(ctx, src)
}

// newSplitMyTVEnv sets up Douyin playing in the main pane and MyTV in the
// secondary split pane, with VOD sites, multiple live sources/groups, history,
// and favorites ready.
func newSplitMyTVEnv(t *testing.T) (*app, *ui.Tester, *splitLiveService, *tvOpened, func() bool) {
	t.Helper()
	base := newFakeTVService()
	base.cfg = &tvbox.LoadedConfig{
		SourceURL: "http://nas/sub.json",
		Sites: []tvbox.Site{
			{Key: "alist", Name: "Alist T4", Type: tvbox.SiteT4, API: "http://nas/t4", Searchable: 1},
		},
		Lives: []tvbox.LiveSource{
			{Name: "央视高清", URL: "http://nas/cctv.m3u"},
			{Name: "地方卫视", URL: "http://nas/local.m3u"},
		},
	}
	base.home = &tvbox.HomeResult{
		Items: []tvbox.Vod{
			{SiteKey: "alist", SiteName: "Alist T4", ID: "v-home", Title: "流浪地球2", Remarks: "4K"},
		},
	}
	base.hits = []tvbox.SearchHit{
		{
			SiteKey:  "alist",
			SiteName: "Alist T4",
			Items: []tvbox.Vod{
				{SiteKey: "alist", SiteName: "Alist T4", ID: "v-vod-cctv5", Title: "CCTV5 世界杯纪录片", Remarks: "1080P"},
			},
		},
	}
	svc := &splitLiveService{
		fakeTVService: base,
		bySource: map[string][]tvbox.LiveGroup{
			"http://nas/cctv.m3u": {
				{
					Name: "央视频道",
					Channels: []tvbox.LiveChannel{
						{Name: "CCTV-1", Group: "央视频道", URLs: []string{"http://live/cctv1.m3u8"}},
						{Name: "CCTV-5", Group: "央视频道", URLs: []string{"http://live/cctv5-1.m3u8", "http://live/cctv5-2.m3u8"}},
						{Name: "CCTV5+", Group: "央视频道", URLs: []string{"http://live/cctv5p.m3u8"}},
					},
				},
				{
					Name: "体育频道",
					Channels: []tvbox.LiveChannel{
						{Name: "广东体育", Group: "体育频道", URLs: []string{"http://live/gdty.m3u8"}},
					},
				},
			},
			"http://nas/local.m3u": {
				{
					Name: "地方卫视",
					Channels: []tvbox.LiveChannel{
						{Name: "浙江卫视", Group: "地方卫视", URLs: []string{"http://live/zj.m3u8"}},
					},
				},
			},
		},
	}

	a, tt, opened := newTVTestApp(t, svc)
	tv := a.ensureTV()
	sub, st, err := tv.store.AddSubscription("我的片源", "http://nas/sub.json")
	if err != nil {
		t.Fatalf("AddSubscription: %v", err)
	}
	tv.state = st
	tv.activeSub, tv.activeSubID = sub, sub.ID
	_ = tv.store.SaveHistory(tvbox.HistoryEntry{
		SiteKey:     "alist",
		SiteName:    "Alist T4",
		VodID:       "v1",
		Title:       "漫长的季节",
		RouteFlag:   "115直连",
		EpisodeIdx:  1,
		EpisodeName: "第2集",
		Position:    5 * time.Minute,
		Duration:    40 * time.Minute,
		UpdatedAt:   time.Now(),
	})
	_, _ = tv.store.ToggleFavorite(tvbox.FavoriteEntry{
		SiteKey:  "alist",
		SiteName: "Alist T4",
		VodID:    "v-fav",
		Title:    "三体",
		Remarks:  "全30集",
	})

	canceled := false
	a.pages[0].list[0].cancel = func() { canceled = true }

	tt.Frame()
	a.splitOpen()
	a.splitSetSide(modeTVBox)
	tt.Frame()
	if !a.split.on || a.split.side != modeTVBox || a.mode != modeDouyin {
		t.Fatalf("setup failed: split.on=%v side=%v main=%v", a.split.on, a.split.side, a.mode)
	}
	return a, tt, svc, opened, func() bool { return canceled }
}

// sideAccess finds the rightmost accessible node named label (the secondary pane
// sits to the right of the main pane in horizontal split, avoiding clashes with
// main-pane dock items such as 直播).
func sideAccess(t *testing.T, tt *ui.Tester, label string, minX float32) (ui.Rect, bool) {
	t.Helper()
	var best ui.Rect
	found := false
	for _, in := range tt.AccessAll() {
		if in.Name == label && in.Bounds.X >= minX && (!found || in.Bounds.X > best.X) {
			best, found = in.Bounds, true
		}
	}
	return best, found
}

func clickSideLabel(t *testing.T, tt *ui.Tester, label string, minX float32) {
	t.Helper()
	r, ok := sideAccess(t, tt, label, minX)
	if !ok || r.W <= 0 || r.H <= 0 {
		t.Fatalf("no visible %q with X >= %v; texts=%q", label, minX, tt.Texts())
	}
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
}

// #508: Switching between 点播 / 直播 / 我的 in the secondary pane works directly
// without disturbing Douyin in the main pane, and clicking a live channel or
// history/favorite entry plays it in the secondary pane.
func TestSplitMyTVMenuTabsLiveAndMine(t *testing.T) {
	t.Parallel()
	a, tt, _, opened, dyCanceled := newSplitMyTVEnv(t)
	waitUntil(t, a, tt, "MyTV VOD home in secondary pane", func() bool { return tt.HasText("流浪地球2") })

	stage, ok := tt.Find("副栏画面")
	if !ok {
		t.Fatalf("no 副栏画面: %q", tt.Texts())
	}
	sideX := stage.X

	// All three MyTV dock entries are visible while browsing.
	for _, lbl := range []string{"点播", "直播", "我的"} {
		r, ok := sideAccess(t, tt, lbl, sideX)
		if !ok || r.W <= 0 {
			t.Fatalf("browsing: expected %q visible in secondary dock (X>=%v), got %+v ok=%v", lbl, sideX, r, ok)
		}
	}

	// Switch to 直播: loads live groups, allows switching live sources & groups, and plays a channel in the side pane.
	clickSideLabel(t, tt, "直播", sideX)
	waitUntil(t, a, tt, "live channels loaded in secondary pane", func() bool {
		return tt.HasText("CCTV-5") && tt.HasText("央视频道 3")
	})

	// Switch group pill to 体育频道.
	click(t, tt, "体育频道 1")
	if !tt.HasText("广东体育") {
		t.Fatalf("expected 广东体育 after group switch: %q", tt.Texts())
	}

	// Switch live source to 地方卫视.
	click(t, tt, "地方卫视")
	waitUntil(t, a, tt, "second live source loaded", func() bool { return tt.HasText("浙江卫视") })

	// Play 浙江卫视 directly in the secondary pane.
	click(t, tt, "浙江卫视")
	waitUntil(t, a, tt, "live channel playing in secondary pane", func() bool {
		return a.tv != nil && a.tv.player != nil && a.tv.player.live && a.tv.player.pl.vp != nil
	})
	tt.Frame()

	if a.mode != modeDouyin || a.split.side != modeTVBox || dyCanceled() {
		t.Fatalf("playing live in secondary pane disturbed main pane: main=%v side=%v dyCanceled=%v", a.mode, a.split.side, dyCanceled())
	}
	url, _, _, _ := opened.last()
	if url != "http://live/zj.m3u8" || !tt.HasText("浙江卫视") {
		t.Fatalf("live playback in secondary pane: url=%q texts=%q", url, tt.Texts())
	}

	// Switch to 我的 (history + favorites) and resume a history item in the secondary pane.
	a.splitSelectTVTab(splitTVMine)
	tt.Frame()
	if !tt.HasText("继续观看") || !tt.HasText("漫长的季节") || !tt.HasText("我的收藏") || !tt.HasText("三体") {
		t.Fatalf("我的 tab missing history/favorites: %q", tt.Texts())
	}
	a.incognito = true // hides what was watched, not the favorites (#1151)
	tt.Frame()
	if tt.HasText("漫长的季节") || !tt.HasText("三体") {
		t.Fatalf("我的 tab in 无痕模式: %q", tt.Texts())
	}
	a.incognito = false
	tt.Frame()
	click(t, tt, "漫长的季节")
	waitUntil(t, a, tt, "resumed VOD in secondary pane", func() bool {
		return a.tv != nil && a.tv.player != nil && !a.tv.player.live && a.tv.player.vod.ID == "v1" && a.tv.player.pl.vp != nil
	})
	if a.mode != modeDouyin || a.split.side != modeTVBox || dyCanceled() {
		t.Fatalf("resuming VOD from 我的 disturbed main pane: main=%v side=%v dyCanceled=%v", a.mode, a.split.side, dyCanceled())
	}
	if tp := a.tv.player; tp.epIdx != 1 || tp.routeIdx != 1 {
		t.Fatalf("expected resumed episode 2 / route 1, got ep=%d route=%d", tp.epIdx, tp.routeIdx)
	}
	_, _, _, fp := opened.last()
	if len(fp.seeks) == 0 || fp.seeks[0] != 5*time.Minute {
		t.Fatalf("expected resume seek to 5m, got %v", fp.seeks)
	}

	// Open a favorite from 我的 directly in the secondary pane as well.
	a.splitSelectTVTab(splitTVMine)
	tt.Frame()
	click(t, tt, "三体")
	waitUntil(t, a, tt, "favorite opened in secondary pane", func() bool {
		return a.tv != nil && a.tv.player != nil && !a.tv.player.live && a.tv.player.epIdx == 0 && a.tv.player.pl.vp != nil
	})
	if a.mode != modeDouyin || a.split.side != modeTVBox || dyCanceled() {
		t.Fatalf("opening favorite disturbed main pane: main=%v side=%v dyCanceled=%v", a.mode, a.split.side, dyCanceled())
	}
}

// #508 + #331: While MyTV is playing in the secondary pane, the left menu tucks
// off the secondary pane's left edge, slides out on left-edge hover, and hides
// again when the pointer leaves—in both in-window split and detached window.
func TestSplitMyTVDockAutoHideAndEdgeReveal(t *testing.T) {
	t.Parallel()
	a, tt, _, _, _ := newSplitMyTVEnv(t)
	settle := func(tester *ui.Tester) {
		tester.Frame()
		tester.Advance(time.Second)
		tester.Frame()
	}
	waitUntil(t, a, tt, "MyTV VOD home", func() bool { return tt.HasText("流浪地球2") })
	stage, ok := tt.Find("副栏画面")
	if !ok {
		t.Fatalf("no 副栏画面: %q", tt.Texts())
	}
	sideX := stage.X

	// Browsing (not playing): dock is visible.
	settle(tt)
	if r, ok := sideAccess(t, tt, "点播", sideX); !ok || r.W <= 0 || r.X < sideX+dockLeft-1 {
		t.Fatalf("browsing: expected dock visible, got %+v ok=%v (sideX=%v)", r, ok, sideX)
	}

	// Start playing a live channel in the secondary pane.
	clickSideLabel(t, tt, "直播", sideX)
	waitUntil(t, a, tt, "live loaded", func() bool { return tt.HasText("CCTV-5") })
	click(t, tt, "CCTV-5")
	waitUntil(t, a, tt, "CCTV-5 playing", func() bool {
		return a.tv != nil && a.tv.player != nil && a.tv.player.live && a.tv.player.pl.vp != nil
	})
	settle(tt)

	// Playing: dock is tucked off the secondary pane's left edge.
	if r, ok := sideAccess(t, tt, "点播", sideX); ok && r.W > 0 {
		t.Fatalf("playing: expected dock tucked away, got %+v", r)
	}

	// Hover near the secondary pane's left edge: dock slides into view.
	edgeX, edgeY := stage.X+4, stage.Y+stage.H/2
	tt.Move(edgeX, edgeY)
	settle(tt)
	tt.Move(edgeX, edgeY)
	settle(tt)
	if r, ok := sideAccess(t, tt, "点播", sideX); !ok || r.W <= 0 || r.X < sideX+dockLeft-1 {
		t.Fatalf("hovering secondary left edge: expected dock revealed, got %+v ok=%v (sideX=%v)", r, ok, sideX)
	}

	// Move pointer away into the video: dock tucks away again.
	tt.Move(stage.X+stage.W*0.7, edgeY)
	settle(tt)
	if r, ok := sideAccess(t, tt, "点播", sideX); ok && r.W > 0 {
		t.Fatalf("pointer left secondary dock: expected dock tucked again, got %+v", r)
	}

	// Hover edge again and click 我的: opens 我的 over playback with 返回播放,
	// then 返回播放 hides the picker and tucks the dock back off-edge.
	tt.Move(edgeX, edgeY)
	settle(tt)
	tt.Move(edgeX, edgeY)
	settle(tt)
	clickSideLabel(t, tt, "我的", sideX)
	if !tt.HasText("继续观看") || !tt.HasText("返回播放") {
		t.Fatalf("clicking revealed 我的 did not open picker over playback: %q", tt.Texts())
	}
	click(t, tt, "返回播放")
	tt.Move(stage.X+stage.W*0.7, edgeY)
	settle(tt)
	if r, ok := sideAccess(t, tt, "点播", sideX); ok && r.W > 0 {
		t.Fatalf("after 返回播放: expected dock tucked again, got %+v", r)
	}

	// Verify the same auto-hide + left-edge hover reveal in a detached secondary window.
	a.detachSplitWindow()
	wt := ui.NewTester(a.splitWindowView, 1024, 640)
	settle(wt)

	wStage, ok := wt.Find("副栏画面")
	if !ok {
		t.Fatalf("detached window lacks 副栏画面: %q", wt.Texts())
	}
	if r, ok := sideAccess(t, wt, "点播", wStage.X); ok && r.W > 0 {
		t.Fatalf("detached playing: expected dock tucked away, got %+v", r)
	}
	wt.Move(wStage.X+4, wStage.Y+wStage.H/2)
	settle(wt)
	wt.Move(wStage.X+4, wStage.Y+wStage.H/2)
	settle(wt)
	if r, ok := sideAccess(t, wt, "点播", wStage.X); !ok || r.W <= 0 || r.X < wStage.X+dockLeft-1 {
		t.Fatalf("detached left-edge hover: expected dock revealed, got %+v ok=%v", r, ok)
	}
	wt.Move(wStage.X+wStage.W*0.7, wStage.Y+wStage.H/2)
	settle(wt)
	if r, ok := sideAccess(t, wt, "点播", wStage.X); ok && r.W > 0 {
		t.Fatalf("detached pointer left: expected dock tucked again, got %+v", r)
	}
}

// #508: Searching "CCTV5" in the secondary pane's MyTV search box loads live
// groups on demand, lists matching live channels FIRST ahead of VOD results,
// and clicking a live channel plays it directly in the secondary pane.
func TestSplitMyTVSearchIncludesLiveChannelsFirst(t *testing.T) {
	t.Parallel()
	a, tt, _, opened, dyCanceled := newSplitMyTVEnv(t)
	waitUntil(t, a, tt, "MyTV config loaded", func() bool { return a.tv != nil && a.tv.loaded != nil })
	if a.tv.liveLoaded {
		t.Fatal("precondition: expected live groups not yet loaded before search")
	}

	click(t, tt, "副栏搜索")
	tt.Frame()
	if !tt.Focused("副栏搜索框") {
		t.Fatal("副栏搜索 did not focus 副栏搜索框")
	}
	tt.Type("CCTV5")
	tt.Key(0, ui.KeyEnter)
	waitUntil(t, a, tt, "live and VOD search results", func() bool {
		return tt.HasText("CCTV-5") && tt.HasText("CCTV5 世界杯纪录片")
	})

	// Live channels appear FIRST in results and visually above VOD results.
	if len(a.split.picker.results) < 2 || !a.split.picker.results[0].Live {
		t.Fatalf("expected live channel first in picker results, got %+v", a.split.picker.results)
	}
	liveRect, okL := tt.Find("CCTV-5")
	vodRect, okV := tt.Find("CCTV5 世界杯纪录片")
	if !okL || !okV || liveRect.Y >= vodRect.Y {
		t.Fatalf("expected live channel (%+v, ok=%v) above VOD result (%+v, ok=%v)", liveRect, okL, vodRect, okV)
	}

	// Clicking the live channel result plays it directly in the secondary pane.
	click(t, tt, "CCTV-5")
	waitUntil(t, a, tt, "CCTV-5 playing in secondary pane", func() bool {
		return a.tv != nil && a.tv.player != nil && a.tv.player.live && a.tv.player.channel.Name == "CCTV-5" && a.tv.player.pl.vp != nil
	})
	if a.mode != modeDouyin || a.split.side != modeTVBox || dyCanceled() {
		t.Fatalf("playing live from search disturbed main pane: main=%v side=%v dyCanceled=%v", a.mode, a.split.side, dyCanceled())
	}
	url, _, _, _ := opened.last()
	if url != "http://live/cctv5-1.m3u8" {
		t.Fatalf("expected CCTV-5 stream URL, got %q", url)
	}
}
