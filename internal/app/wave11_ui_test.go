// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"fmt"
	"image/color"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
	"douyin/internal/fq"
	"douyin/internal/hg"
)

func isDarkCorner(px color.RGBA) bool {
	return px.R < 20 && px.G < 20 && px.B < 20
}

// #436: Theater/fullscreen mode in Light Theme must square all outer stage
// corners (radius = 0) instead of clipping rounded corners to expose white
// window background across Douyin, Hongguo, and Bilibili stages.
func TestWave11TheaterNoWhiteRoundedCorners(t *testing.T) {
	t.Parallel()
	t.Run("douyin", func(t *testing.T) {
		p := stub("推荐", 1)
		p.list[0].v.Duration = 60 * time.Second
		a := withRoots(&app{pages: []*page{p}})
		a.orbit.theme = "light"
		tt := newTester(a)

		// Non-theater Light Theme shows light background at (0, 0).
		tt.Frame()
		nonTheater := tt.Image().RGBAAt(0, 0)
		if nonTheater.R < 200 || nonTheater.G < 200 || nonTheater.B < 200 {
			t.Fatalf("expected light theme background at (0,0) outside theater, got %+v", nonTheater)
		}

		// Theater / fullscreen fills all 4 outer corners with black stage, no white corners.
		a.theater = true
		tt.Frame()
		img := tt.Image()
		w, h := img.Rect.Dx(), img.Rect.Dy()
		corners := [][2]int{{0, 0}, {w - 1, 0}, {0, h - 1}, {w - 1, h - 1}}
		for _, pt := range corners {
			px := img.RGBAAt(pt[0], pt[1])
			if !isDarkCorner(px) {
				t.Fatalf("douyin theater corner (%d,%d) exposed non-black pixel %+v", pt[0], pt[1], px)
			}
		}
	})

	t.Run("hongguo-drawer-open", func(t *testing.T) {
		svc := &playerStubHGService{
			resolveFn: func(_ context.Context, epID string) (hg.Playback, error) {
				return hg.Playback{
					EpisodeID: epID,
					Duration:  2 * time.Minute,
					Streams:   []hg.Stream{{Definition: "720p", Codec: "h264", URL: "https://cdn.example/" + epID + ".mp4"}},
				}, nil
			},
		}
		a, tt, _, _ := newHGPlayerTestEnv(t, svc, 2*time.Minute)
		a.orbit.theme = "light"
		a.switchMode(modeHongguo)
		a.hgOpenPlayer(hg.Series{ID: "s1", Title: "测试短剧", EpisodeCount: 1}, []hg.Episode{{ID: "ep1", Index: 1}}, 0)
		waitUntil(t, a, tt, "hg player", func() bool { return a.hg != nil && a.hg.player != nil && a.hg.player.pl.vp != nil })

		a.theater = true
		a.hg.player.drawerOpen = true
		tt.Frame()
		img := tt.Image()
		h := img.Rect.Dy()
		for _, pt := range [][2]int{{0, 0}, {0, h - 1}} {
			px := img.RGBAAt(pt[0], pt[1])
			if !isDarkCorner(px) {
				t.Fatalf("hongguo theater corner (%d,%d) with drawer open exposed non-black pixel %+v", pt[0], pt[1], px)
			}
		}
	})

	t.Run("bilibili-drawer-open", func(t *testing.T) {
		svc := &stubBiliService{}
		a, tt := newBiliPlayingApp(t, svc)
		a.orbit.theme = "light"
		waitUntil(t, a, tt, "bili stream", func() bool { return a.bili != nil && a.bili.player != nil && a.bili.player.pl.vp != nil })

		a.theater = true
		a.clear = true
		a.bili.player.drawerOpen = true
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
		img := tt.Image()
		h := img.Rect.Dy()
		for _, pt := range [][2]int{{0, 0}, {0, h - 1}} {
			px := img.RGBAAt(pt[0], pt[1])
			if !isDarkCorner(px) {
				t.Fatalf("bilibili theater corner (%d,%d) with drawer open exposed non-black pixel %+v", pt[0], pt[1], px)
			}
		}
	})
}

// #426, #335: a VOD renders a subtle pass-through bottom progress bar while
// full controls are faded out, 清屏 or not, as bilibili.com's, cross-fades
// cleanly when controls reveal, and stays hidden for live, album, or
// zero-duration videos.
func TestWave11ClearScreenMiniProgressBar(t *testing.T) {
	t.Parallel()
	p := stub("推荐", 1)
	s := p.list[0]
	s.v.Duration = 60 * time.Second
	s.resume = 30 * time.Second
	ready(t, s)
	a := withRoots(&app{pages: []*page{p}})
	tt := newTester(a)

	settle := func(d time.Duration) {
		tt.Advance(d)
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
	}

	// Non-clear mode: hiding controls shows the mini progress bar too.
	tt.Frame()
	bar, ok := tt.Find("进度")
	if !ok {
		t.Fatal("initial controls bar missing")
	}
	videoX, videoY := bar.X+bar.W/2, bar.Y-200
	tt.Move(videoX, videoY)
	settle(controlsHideAfter + 300*time.Millisecond)
	if _, ok := tt.Find("进度"); ok {
		t.Fatal("controls did not hide in non-clear mode")
	}
	if _, ok := tt.Find("迷你进度条"); !ok {
		t.Fatal("mini progress bar should show once the controls hide, without 清屏")
	}

	// Enable clear-screen mode: with controls hidden, the 3 DIP mini progress bar stays at the bottom edge.
	a.setClear(true)
	settle(300 * time.Millisecond)
	if _, ok := tt.Find("进度"); ok {
		t.Fatal("full controls should stay hidden in clear-screen idle")
	}
	mini, ok := tt.Find("迷你进度条")
	if !ok {
		t.Fatal("expected clear-screen mini progress bar when controls are faded")
	}
	if mini.H < 2 || mini.H > 3 {
		t.Fatalf("unexpected mini progress bar height: %v (want 3)", mini.H)
	}

	// Verify rendered pixels: played left portion (at 50%) is visibly brighter than unplayed right portion.
	img := tt.Image()
	scaleX := float32(img.Rect.Dx()) / 1100
	scaleY := float32(img.Rect.Dy()) / 760
	sampleY := min(img.Rect.Dy()-1, int((mini.Y+mini.H/2)*scaleY))
	leftPx := img.RGBAAt(int((mini.X+mini.W*0.25)*scaleX), sampleY)
	rightPx := img.RGBAAt(int((mini.X+mini.W*0.75)*scaleX), sampleY)
	if leftPx.R <= rightPx.R+40 {
		t.Fatalf("expected played fill to be brighter than unplayed track: left=%+v right=%+v", leftPx, rightPx)
	}

	// PassThrough check: clicking on the mini progress bar passes through to picture (toggles pause after doubleClickWait).
	if a.paused {
		t.Fatal("expected playing before click")
	}
	tt.ClickAt(mini.X+mini.W*0.5, mini.Y+mini.H*0.5)
	tt.Advance(doubleClickWait + 20*time.Millisecond)
	tt.Frame()
	if !a.paused {
		t.Fatal("click on mini progress bar was intercepted instead of passing through to pause video")
	}
	// Pausing reveals full controls (alpha -> 1), hiding the mini progress bar.
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("进度"); !ok {
		t.Fatal("full controls should appear when paused")
	}
	if _, ok := tt.Find("迷你进度条"); ok {
		t.Fatal("mini progress bar should hide once full controls are visible")
	}

	// Negative cases in clear-screen with controls hidden: live, album, zero duration.
	a.paused = false
	tt.Move(10, 10)
	settle(300 * time.Millisecond)
	if _, ok := tt.Find("迷你进度条"); !ok {
		t.Fatal("mini progress bar did not return after unpausing")
	}

	s.v.Live = &dy.Live{RoomID: "live1", Viewers: "100"}
	tt.Frame()
	if _, ok := tt.Find("迷你进度条"); ok {
		t.Fatal("mini progress bar must not show for live videos")
	}
	s.v.Live = nil

	s.v.Album = &dy.PhotoAlbum{Photos: []dy.Photo{{URL: "https://example.com/1.jpg"}}}
	tt.Frame()
	if _, ok := tt.Find("迷你进度条"); ok {
		t.Fatal("mini progress bar must not show for album posts")
	}
	s.v.Album = nil

	s.v.Duration = 0
	tt.Frame()
	if _, ok := tt.Find("迷你进度条"); ok {
		t.Fatal("mini progress bar must not show when duration is 0")
	}
}

// #433: Standalone MyFanqie allows shrinking the window down to fqMinWinW (500)
// without snapping back to 960, renders shelf & reader cleanly at 500x620, and
// supports widening the text column up to fqMaxPageWidth (1800).
func TestWave11MyFanqieNarrowWindowAndMaxPageWidth(t *testing.T) {
	t.Parallel()
	const bookID = "7200000000000011001"
	const ch1ID = "7200000000000011101"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/reader/"+ch1ID {
			fmt.Fprint(w, fqReaderHTMLChapter(bookID, ch1ID, "窄窗书", "作者", "第一章 窄窗测试", "", "", makeFQParagraphs(8, "窄窗"), nil))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	a, tt := newFQTestApp(t, srv)

	// Verify modeMinSize across modes and split state.
	if w, h := a.modeMinSize(); w != minWinW || h != minWinH {
		t.Fatalf("douyin modeMinSize = (%d,%d), want (%d,%d)", w, h, minWinW, minWinH)
	}
	a.switchMode(modeFanqie)
	if w, h := a.modeMinSize(); w != fqMinWinW || h != minWinH {
		t.Fatalf("fanqie modeMinSize = (%d,%d), want (%d,%d)", w, h, fqMinWinW, minWinH)
	}
	a.split.on = true
	if w, h := a.modeMinSize(); w != minWinW || h != minWinH {
		t.Fatalf("split fanqie modeMinSize = (%d,%d), want (%d,%d)", w, h, minWinW, minWinH)
	}
	a.split.on = false

	// Shrink window to 500x620 in MyFanqie bookshelf: must NOT be treated as too small.
	tt.SetSize(fqMinWinW, minWinH)
	tt.Frame()
	if a.wasSmall {
		t.Fatalf("MyFanqie at %dx%d should not be flagged as small", fqMinWinW, minWinH)
	}
	if a.regularSize != [2]int{fqMinWinW, minWinH} {
		t.Fatalf("MyFanqie regularSize = %v, want [%d %d]", a.regularSize, fqMinWinW, minWinH)
	}

	// Open reader at 500x620 and verify critical controls fit cleanly within [0, 500] with no overlap.
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch1ID, 1)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil }, "narrow reader chapter load")
	tt.Frame()

	var prevRight float32
	for _, label := range []string{"返回", "目录", "查找", "书签", "排版"} {
		box, ok := tt.Find(label)
		if !ok {
			t.Fatalf("narrow reader (500px) missing control %q", label)
		}
		if box.X < 0 || box.X+box.W > fqMinWinW+0.5 {
			t.Fatalf("narrow reader control %q out of bounds: %+v", label, box)
		}
		if prevRight > 0 && box.X < prevRight-0.5 {
			t.Fatalf("narrow reader control %q overlaps previous control: %+v (prevRight=%v)", label, box, prevRight)
		}
		prevRight = box.X + box.W
	}

	// Verify raised fqMaxPageWidth = 1800 and clamping.
	if fqMaxPageWidth != 1800 {
		t.Fatalf("fqMaxPageWidth = %d, want 1800", fqMaxPageWidth)
	}
	if got := clampFQPageWidth(1600); got != 1600 {
		t.Fatalf("clampFQPageWidth(1600) = %d, want 1600", got)
	}
	if got := clampFQPageWidth(1800); got != 1800 {
		t.Fatalf("clampFQPageWidth(1800) = %d, want 1800", got)
	}
	if got := clampFQPageWidth(2400); got != 1800 {
		t.Fatalf("clampFQPageWidth(2400) = %d, want 1800", got)
	}

	// Switching from a narrow MyFanqie window (500px) back to Douyin (min 960px)
	// must NOT falsely trigger autoTheater ("shrunk just now").
	a.switchMode(modeDouyin)
	tt.Frame()
	if a.theater || a.autoTheater {
		t.Fatalf("switching from narrow MyFanqie to Douyin falsely entered theater=%v autoTheater=%v", a.theater, a.autoTheater)
	}
}

// #432 / #408-item3: In MyFanqie scroll mode, a fresh non-momentum downward
// scroll when already at the bottom of a chapter auto-advances to the next
// chapter, while mid-chapter scrolls, upward scrolls, momentum coasting,
// loading state, last chapter, and paged mode do not misfire.
func TestWave11MyFanqieScrollModeChapterEndAutoAdvance(t *testing.T) {
	t.Parallel()
	const bookID = "7200000000000012001"
	const ch1ID = "7200000000000012101"
	const ch2ID = "7200000000000012102"

	ch1Paras := makeFQParagraphs(35, "第一章正文")
	ch2Paras := makeFQParagraphs(12, "第二章正文")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/reader/" + ch1ID:
			fmt.Fprint(w, fqReaderHTMLChapter(bookID, ch1ID, "滚动翻章", "作者", "第一章 起航", "", ch2ID, ch1Paras, map[string]any{"order": 1}))
		case "/reader/" + ch2ID:
			fmt.Fprint(w, fqReaderHTMLChapter(bookID, ch2ID, "滚动翻章", "作者", "第二章 彼岸", ch1ID, "", ch2Paras, map[string]any{"order": 2}))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a, tt := newFQTestApp(t, srv)
	tt.SetSize(960, 640)
	a.fqPageMode = "scroll"
	a.switchMode(modeFanqie)
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch1ID, 1)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil }, "chapter 1 load")
	tt.Frame()
	tt.Frame()

	rd := &a.fq.reader
	if rd.scroll.MaxY <= 200 {
		t.Fatalf("expected scrollable chapter 1, got MaxY=%v", rd.scroll.MaxY)
	}

	// Guard checks on fqShouldAutoAdvanceScroll: momentum, loading, modifiers, and position threshold.
	bottomRD := &fqReaderState{
		layoutDone:          true,
		pendingPara:         -1,
		pendingRestoreRatio: -1,
		scroll:              ui.ScrollState{Y: 500, MaxY: 500},
	}
	if fqShouldAutoAdvanceScroll(ui.InputEvent{Kind: ui.InputScroll, DY: 40, Momentum: true}, bottomRD, ch2ID) {
		t.Fatal("momentum scroll must not trigger chapter auto-advance")
	}
	if fqShouldAutoAdvanceScroll(ui.InputEvent{Kind: ui.InputScroll, DY: 40, Mods: ui.Shift}, bottomRD, ch2ID) {
		t.Fatal("shift-modified scroll must not trigger chapter auto-advance")
	}
	if fqShouldAutoAdvanceScroll(ui.InputEvent{Kind: ui.InputScroll, DY: -40}, bottomRD, ch2ID) {
		t.Fatal("upward scroll must not trigger chapter auto-advance")
	}
	bottomRD.loading = true
	if fqShouldAutoAdvanceScroll(ui.InputEvent{Kind: ui.InputScroll, DY: 40}, bottomRD, ch2ID) {
		t.Fatal("loading state must block duplicate chapter auto-advance")
	}
	bottomRD.loading = false
	bottomRD.scroll.Y = 497 // > 2px above bottom
	if fqShouldAutoAdvanceScroll(ui.InputEvent{Kind: ui.InputScroll, DY: 40}, bottomRD, ch2ID) {
		t.Fatal("scroll > 2px above bottom must not trigger chapter auto-advance")
	}
	bottomRD.scroll.Y = 498 // within 2px of bottom
	if !fqShouldAutoAdvanceScroll(ui.InputEvent{Kind: ui.InputScroll, DY: 40}, bottomRD, ch2ID) {
		t.Fatal("non-momentum downward scroll at bottom should trigger chapter auto-advance")
	}

	// End-to-end UI flow: scrolling from top all the way to the bottom in one gesture does NOT advance yet.
	cx, cy := float32(480), float32(320)
	tt.Move(cx, cy)
	tt.Scroll(cx, cy, 0, rd.scroll.MaxY+500)
	tt.Frame()
	if rd.itemID != ch1ID || rd.loading {
		t.Fatalf("reaching bottom from top should stay on ch1, got itemID=%q loading=%v", rd.itemID, rd.loading)
	}
	if rd.scroll.Y < rd.scroll.MaxY-2 {
		t.Fatalf("expected scroll to reach bottom, got Y=%v MaxY=%v", rd.scroll.Y, rd.scroll.MaxY)
	}

	// Scrolling UP at bottom does not advance.
	tt.Scroll(cx, cy, 0, -120)
	tt.Frame()
	if rd.itemID != ch1ID || rd.loading {
		t.Fatalf("upward scroll at bottom should stay on ch1, got itemID=%q loading=%v", rd.itemID, rd.loading)
	}

	// Chapter 2 follows below (#1534): scrolling on reaches it without a load.
	waitFQ(t, a, tt, func() bool { return rd.next != nil && !rd.next.loading }, "chapter 2 prefetched")
	for range 40 {
		tt.Scroll(cx, cy, 0, 120)
		tt.Frame()
		if rd.itemID == ch2ID {
			break
		}
	}
	if rd.itemID != ch2ID || rd.loading {
		t.Fatalf("scrolled on from ch1 to itemID=%q loading=%v", rd.itemID, rd.loading)
	}

	// On last chapter (nextID == ""), downward wheel at bottom stays on chapter 2.
	rd.scroll.Y = rd.scroll.MaxY
	tt.Frame()
	tt.Wheel(cx, cy, 0, 120)
	tt.Frame()
	if rd.itemID != ch2ID || rd.loading {
		t.Fatalf("last chapter downward wheel should not advance, got itemID=%q loading=%v", rd.itemID, rd.loading)
	}

	// In paged mode on chapter 1, downward wheel uses whole-page pagination
	// (#577): page 0 steps to page 1 (not chapter 2), and stepping past the
	// last page advances to chapter 2.
	a.fqPageMode = "paged"
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch1ID, 1)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.itemID == ch1ID && a.fq.reader.chapter != nil }, "reload ch1 in paged mode")
	tt.Frame()
	tt.Frame()
	tt.Wheel(cx, cy, 0, 120)
	tt.Frame()
	if rd.itemID != ch1ID || rd.loading || rd.pageIdx != 1 {
		t.Fatalf("paged mode downward wheel on page 0 should step to page 1, got itemID=%q loading=%v pageIdx=%d", rd.itemID, rd.loading, rd.pageIdx)
	}
	rd.pageIdx = rd.totalPages - 1
	rd.pageSnap = true
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Wheel(cx, cy, 0, 120)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.itemID == ch2ID && a.fq.reader.chapter != nil }, "paged mode wheel on last page turns to chapter 2")
}
