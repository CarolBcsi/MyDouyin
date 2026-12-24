package app

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
	"douyin/internal/dy"
	"douyin/internal/tvbox"
	"douyin/internal/yt"
)

func settleDockFrames(tt *ui.Tester) {
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	tt.Frame()
}

// dockPillRect estimates the rendered left dock pill bounds from its visible
// accessible dock buttons (plus the dock's vertical padding and border) so
// geometry assertions verify real rendered elements rather than internal state.
func dockPillRect(t *testing.T, tt *ui.Tester, labels []string) ui.Rect {
	t.Helper()
	var top, bottom float32
	found := false
	for _, in := range tt.AccessAll() {
		if in.Bounds.W <= 0 || in.Bounds.H < 8 { // out of sight, or an edge of the next row of a dock that scrolls
			continue
		}
		if in.Bounds.X < dockLeft || in.Bounds.X > dockLeft+dockCollapsedW {
			continue
		}
		matched := false
		for _, want := range labels {
			if in.Name == want {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		if !found {
			top = in.Bounds.Y
			bottom = in.Bounds.Y + in.Bounds.H
			found = true
		} else {
			if in.Bounds.Y < top {
				top = in.Bounds.Y
			}
			if b := in.Bounds.Y + in.Bounds.H; b > bottom {
				bottom = b
			}
		}
	}
	if !found {
		t.Fatalf("no dock items found among %q", labels)
	}
	// dockFrame leaves at least 8 around its children.
	y := top - 8
	h := (bottom + 8) - y
	return ui.Rect{X: dockLeft, Y: y, W: dockCollapsedW, H: h}
}

func assertBackToTopBelowDock(t *testing.T, btn, dock ui.Rect, winH float32) {
	t.Helper()
	wantLeft := dockLeft + (dockCollapsedW-dockBackToTopSize)/2
	if btn.X != wantLeft || btn.W != dockBackToTopSize || btn.H != dockBackToTopSize {
		t.Fatalf("back-to-top rect = %+v, want X=%v size=%vx%v", btn, wantLeft, dockBackToTopSize, dockBackToTopSize)
	}
	if btn.Y < dock.Y+dock.H+8 {
		t.Fatalf("back-to-top overlaps or sits too close to dock: btn=%+v dock=%+v (gap=%v, want >= 8)", btn, dock, btn.Y-(dock.Y+dock.H))
	}
	if btn.Y+btn.H > winH-dockBottomClear+0.5 {
		t.Fatalf("back-to-top clips bottom of window: btn=%+v winH=%v", btn, winH)
	}
}

func TestDockBackToTopDouyinGridAndRecommend(t *testing.T) {
	t.Parallel()

	a := fullDouyinDockApp(t, false)
	a.c = nil
	a.picks.list = nil
	for i := range 48 {
		a.picks.list = append(a.picks.list, &slot{
			v: dy.Video{
				ID:     fmt.Sprintf("pick-%d", i),
				Desc:   fmt.Sprintf("精选视频 %d", i+1),
				Author: fmt.Sprintf("作者%d", i+1),
			},
		})
	}
	a.picks.done = true
	a.pages = []*page{a.picks}

	tt := newTester(a)
	settleDockFrames(tt)

	// At top of 精选 grid: button is absent.
	if info, ok := tt.Access("回到顶部"); ok {
		t.Fatalf("expected no back-to-top button at top of grid, got %+v", info.Bounds)
	}

	// Scroll down past row 0 via real mouse wheel over the grid canvas.
	for range 12 {
		tt.Wheel(600, 400, 0, 120)
		tt.Frame()
	}
	settleDockFrames(tt)

	first, last := a.picks.gridList.Visible()
	if !(last >= first && first > 0) {
		t.Fatalf("expected 精选 grid scrolled past row 0, got visible=(%d,%d)", first, last)
	}

	btn, ok := tt.Access("回到顶部")
	if !ok {
		t.Fatalf("expected 回到顶部 button after scrolling 精选 grid; access=%v", tt.Texts())
	}
	dock := dockPillRect(t, tt, []string{"历史", "下载列表", "引力场", "精选", "推荐", "关注", "朋友", "直播", "短剧", "本地"})
	assertBackToTopBelowDock(t, btn.Bounds, dock, 760)

	// Clicking returns list to row 0 and hides the button.
	if err := tt.Click("回到顶部"); err != nil {
		t.Fatalf("click 回到顶部: %v", err)
	}
	settleDockFrames(tt)

	first, _ = a.picks.gridList.Visible()
	if first != 0 {
		t.Fatalf("expected 精选 grid back at row 0 after clicking 回到顶部, got first=%d", first)
	}
	if info, ok := tt.Access("回到顶部"); ok {
		t.Fatalf("expected 回到顶部 hidden after returning to top, got %+v", info.Bounds)
	}

	// Douyin 推荐 (non-grid vertical player): button never appears.
	a.root(a.feed)
	settleDockFrames(tt)
	if info, ok := tt.Access("回到顶部"); ok {
		t.Fatalf("expected no back-to-top button on 推荐 feed, got %+v", info.Bounds)
	}
	a.step(1)
	settleDockFrames(tt)
	if info, ok := tt.Access("回到顶部"); ok {
		t.Fatalf("expected no back-to-top button on 推荐 feed after stepping, got %+v", info.Bounds)
	}
}

func TestDockBackToTopBiliAndYouTubeGrids(t *testing.T) {
	t.Parallel()

	t.Run("MyBili", func(t *testing.T) {
		t.Parallel()
		videos := make([]bili.Video, 36)
		for i := range videos {
			videos[i] = bili.Video{
				AID:      int64(i + 1),
				BVID:     fmt.Sprintf("BV1top%06d", i+1),
				CID:      int64(100 + i),
				Title:    fmt.Sprintf("B站测试视频 %d", i+1),
				Duration: 3 * time.Minute,
				Owner:    bili.Author{MID: int64(i + 1), Name: fmt.Sprintf("UP%d", i+1)},
			}
		}
		svc := &stubBiliService{
			recommendFn: func(context.Context, int) ([]bili.Video, error) {
				return videos, nil
			},
		}
		a, tt, _ := newBiliTestApp(t, svc)
		a.switchMode(modeBili)
		waitUntil(t, a, tt, "bili home loaded", func() bool {
			return a.bili != nil && a.bili.homeList(0).loaded && len(a.bili.homeList(0).items) == len(videos)
		})
		settleDockFrames(tt)

		if info, ok := tt.Access("回到顶部"); ok {
			t.Fatalf("expected no back-to-top at top of Bili home, got %+v", info.Bounds)
		}

		hl := a.bili.homeList(0)
		hl.list.ScrollTo(5, ui.Start)
		settleDockFrames(tt)

		btn, ok := tt.Access("回到顶部")
		if !ok {
			t.Fatalf("expected 回到顶部 on scrolled Bili home grid; visible=%v", func() [2]int {
				f, l := hl.list.Visible()
				return [2]int{f, l}
			}())
		}
		dock := dockPillRect(t, tt, []string{"历史", "稍后再看", "下载列表", "首页", "动态", "热门", "排行榜", "番剧", "直播", "我的"})
		assertBackToTopBelowDock(t, btn.Bounds, dock, 760)

		if err := tt.Click("回到顶部"); err != nil {
			t.Fatalf("click 回到顶部 on Bili: %v", err)
		}
		settleDockFrames(tt)

		first, _ := hl.list.Visible()
		if first != 0 {
			t.Fatalf("expected Bili home grid at row 0 after click, got first=%d", first)
		}
		if info, ok := tt.Access("回到顶部"); ok {
			t.Fatalf("expected Bili 回到顶部 hidden at top, got %+v", info.Bounds)
		}
	})

	t.Run("MyYouTube", func(t *testing.T) {
		t.Parallel()
		videos := make([]yt.Video, 36)
		for i := range videos {
			videos[i] = yt.Video{
				ID:     fmt.Sprintf("yt-top-%04d", i+1),
				Title:  fmt.Sprintf("YouTube Video %d", i+1),
				Author: fmt.Sprintf("Channel %d", i+1),
			}
		}
		svc := &stubYTService{
			homeFn: func(context.Context, string) (yt.FeedPage, error) {
				return yt.FeedPage{Items: videos}, nil
			},
		}
		a := withRoots(&app{
			pages:        []*page{stub("推荐", 1)},
			posted:       make(chan func(), 128),
			settingsFile: filepath.Join(t.TempDir(), "settings.json"),
			newYTService: func(yt.Config) yt.Service { return svc },
		})
		tt := newTester(a)
		t.Cleanup(func() { a.ytClose() })
		a.switchMode(modeYouTube)
		waitYTPost(t, a, tt, func() bool { return a.yt != nil && len(a.yt.home.items) == len(videos) })
		settleDockFrames(tt)

		if info, ok := tt.Access("回到顶部"); ok {
			t.Fatalf("expected no back-to-top at top of YouTube home, got %+v", info.Bounds)
		}

		a.yt.home.list.ScrollTo(5, ui.Start)
		settleDockFrames(tt)

		btn, ok := tt.Access("回到顶部")
		if !ok {
			t.Fatal("expected 回到顶部 on scrolled YouTube home grid")
		}
		dock := dockPillRect(t, tt, []string{"历史", "下载列表", "首页", "探索", "订阅", "直播", "我的"})
		assertBackToTopBelowDock(t, btn.Bounds, dock, 760)

		if err := tt.Click("回到顶部"); err != nil {
			t.Fatalf("click 回到顶部 on YouTube: %v", err)
		}
		settleDockFrames(tt)

		first, _ := a.yt.home.list.Visible()
		if first != 0 {
			t.Fatalf("expected YouTube home grid at row 0 after click, got first=%d", first)
		}
		if info, ok := tt.Access("回到顶部"); ok {
			t.Fatalf("expected YouTube 回到顶部 hidden at top, got %+v", info.Bounds)
		}
	})

	t.Run("MyTVMineScroll", func(t *testing.T) {
		t.Parallel()
		a, tt, _ := newTVTestApp(t, &fakeTVService{})
		a.switchMode(modeTVBox)
		tv := a.ensureTV()
		tv.root = tvRootMine
		for i := range 24 {
			_ = tv.store.SaveHistory(tvbox.HistoryEntry{
				SiteKey:   "site1",
				VodID:     fmt.Sprintf("vod-%d", i+1),
				Title:     fmt.Sprintf("影片 %d", i+1),
				UpdatedAt: time.Now().Add(-time.Duration(i) * time.Minute),
			})
		}
		settleDockFrames(tt)

		if info, ok := tt.Access("回到顶部"); ok {
			t.Fatalf("expected no back-to-top at top of MyTV mine scroll, got %+v", info.Bounds)
		}

		tv.mineScroll.Y = 360
		settleDockFrames(tt)

		btn, ok := tt.Access("回到顶部")
		if !ok {
			t.Fatalf("expected 回到顶部 on scrolled MyTV mine view (Y=%v)", tv.mineScroll.Y)
		}
		dock := dockPillRect(t, tt, []string{"历史", "点播", "发现", "网盘", "直播", "我的", "片源"})
		assertBackToTopBelowDock(t, btn.Bounds, dock, 760)

		if err := tt.Click("回到顶部"); err != nil {
			t.Fatalf("click 回到顶部 on MyTV mine: %v", err)
		}
		for range 12 {
			tt.Advance(100 * time.Millisecond)
			tt.Frame()
		}

		if tv.mineScroll.Y > 1 {
			t.Fatalf("expected MyTV mine scroll back at top after click, got Y=%v", tv.mineScroll.Y)
		}
		if info, ok := tt.Access("回到顶部"); ok {
			t.Fatalf("expected MyTV 回到顶部 hidden at top, got %+v", info.Bounds)
		}
	})
}

func TestDockBackToTopCrampedWindowStackedDock(t *testing.T) {
	t.Parallel()

	a := fullDouyinDockApp(t, false)
	a.c = nil
	a.dockLabels = true
	a.picks.list = nil
	for i := range 48 {
		a.picks.list = append(a.picks.list, &slot{
			v: dy.Video{
				ID:     fmt.Sprintf("cramp-%d", i),
				Desc:   fmt.Sprintf("紧凑窗口视频 %d", i+1),
				Author: "作者",
			},
		})
	}
	a.picks.done = true
	a.pages = []*page{a.picks}

	const winH = 700
	tt := newTesterSized(a, 1100, winH)
	settleDockFrames(tt)

	a.picks.gridList.ScrollTo(4, ui.Start)
	settleDockFrames(tt)

	btn, ok := tt.Access("回到顶部")
	if !ok {
		t.Fatal("expected 回到顶部 visible in cramped window")
	}
	if !a.dockFrameRect.shown {
		t.Fatal("expected dockFrameRect recorded")
	}
	// Verify both against the capped dockFrameRect AND against every visible
	// dock row's rendered bounds so there is no overlap or bottom clipping.
	dock := ui.Rect{
		X: dockLeft,
		Y: a.dockFrameRect.top,
		W: dockCollapsedW,
		H: a.dockFrameRect.bottom - a.dockFrameRect.top,
	}
	assertBackToTopBelowDock(t, btn.Bounds, dock, winH)
	for _, in := range tt.AccessAll() {
		if in.Name == "回到顶部" || in.Bounds.W <= 0 || in.Bounds.H <= 0 {
			continue
		}
		if in.Bounds.X >= dockLeft && in.Bounds.X <= dockLeft+dockCollapsedW && in.Bounds.Y >= dockMinTop-2 {
			if in.Bounds.Y+in.Bounds.H > btn.Bounds.Y-4 {
				t.Fatalf("dock child %q (%+v) overlaps/crowds back-to-top button (%+v)", in.Name, in.Bounds, btn.Bounds)
			}
		}
	}

	// Switching to 引力场 (orbit home) hides the button and clears stale reserve state.
	a.root(a.home)
	settleDockFrames(tt)
	if info, ok := tt.Access("回到顶部"); ok {
		t.Fatalf("expected 回到顶部 hidden on 引力场, got %+v", info.Bounds)
	}
	if a.dockBackToTopVisible {
		t.Fatal("expected dockBackToTopVisible cleared after leaving grid for 引力场")
	}
}
