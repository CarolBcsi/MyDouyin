// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"douyin/internal/fq"
)

func fqAutoReadTestServer(t *testing.T, bookID string, chapters map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if body, ok := chapters[r.URL.Path]; ok {
			fmt.Fprint(w, body)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFQAutoReadScrollSpeedPauseResumeAndManualScroll(t *testing.T) {
	t.Parallel()
	const bookID = "7300000000000000001"
	const ch1ID = "7300000000000000101"
	paras := makeFQParagraphs(40, "滚动正文")
	srv := fqAutoReadTestServer(t, bookID, map[string]string{
		"/reader/" + ch1ID: fqReaderHTMLChapter(bookID, ch1ID, "清风录", "墨客", "第一章 起风", "", "", paras, nil),
	})

	a, tt := newFQTestApp(t, srv)
	tt.SetSize(960, 640)
	a.switchMode(modeFanqie)
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch1ID, 1)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil }, "chapter 1 load")
	tt.Frame()
	tt.Frame()

	rd := &a.fq.reader
	if rd.scroll.MaxY <= 300 {
		t.Fatalf("expected scrollable chapter, got MaxY=%v", rd.scroll.MaxY)
	}
	if rd.autoRead.active {
		t.Fatal("auto-read must default to off on open")
	}

	// Click toolbar button to start auto-read at default 120 字/分.
	if err := tt.Click("自动阅读"); err != nil {
		t.Fatalf("click 自动阅读: %v", err)
	}
	tt.Frame()
	if !rd.autoRead.active || rd.autoRead.paused || rd.autoRead.speedWPM() != fqAutoReadDefaultWPM {
		t.Fatalf("unexpected initial auto-read state: active=%v paused=%v wpm=%d",
			rd.autoRead.active, rd.autoRead.paused, rd.autoRead.speedWPM())
	}

	// Advance 2 seconds in 200ms slices at 120 字/分 -> scroll.Y moves forward smoothly.
	y0 := rd.scroll.Y
	for range 10 {
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
	}
	delta120 := rd.scroll.Y - y0
	if delta120 <= 1 {
		t.Fatalf("expected scroll progress at 120 字/分, got delta=%v", delta120)
	}

	// Switch to 快 (200 字/分) via preset button: scroll position must NOT reset,
	// and subsequent 2 seconds must travel farther than at 120 字/分.
	beforeSpeedY := rd.scroll.Y
	if err := tt.Click("快"); err != nil {
		t.Fatalf("click 快 preset: %v", err)
	}
	tt.Frame()
	if rd.autoRead.speedWPM() != fqAutoReadFastWPM {
		t.Fatalf("wpm after 快 preset = %d, want %d", rd.autoRead.speedWPM(), fqAutoReadFastWPM)
	}
	if rd.scroll.Y < beforeSpeedY-0.5 {
		t.Fatalf("changing speed reset scroll position: before=%v after=%v", beforeSpeedY, rd.scroll.Y)
	}
	y1 := rd.scroll.Y
	for range 10 {
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
	}
	delta200 := rd.scroll.Y - y1
	if delta200 <= delta120*1.25 {
		t.Fatalf("expected faster scroll at 200 字/分 than 120 字/分: delta120=%v delta200=%v", delta120, delta200)
	}

	// Hide control panel so body center is completely unobstructed, then click body to pause.
	if err := tt.Click("收起"); err != nil {
		t.Fatalf("click 收起: %v", err)
	}
	tt.Frame()
	tt.ClickAt(480, 340)
	tt.Frame()
	if !rd.autoRead.paused {
		t.Fatal("clicking reader body should pause auto-read")
	}
	pausedY := rd.scroll.Y
	for range 5 {
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
	}
	if math.Abs(float64(rd.scroll.Y-pausedY)) > 0.1 {
		t.Fatalf("scroll moved while paused: %v -> %v", pausedY, rd.scroll.Y)
	}

	// Click reader body again to resume without resetting scroll.Y.
	tt.ClickAt(480, 340)
	tt.Frame()
	if rd.autoRead.paused {
		t.Fatal("clicking reader body again should resume auto-read")
	}
	if math.Abs(float64(rd.scroll.Y-pausedY)) > 1.0 {
		t.Fatalf("resuming reset scroll position: paused=%v resumed=%v", pausedY, rd.scroll.Y)
	}

	// Manual scroll to a further position updates baseline and never snaps back.
	manualY := min(rd.scroll.MaxY-80, rd.scroll.Y+240)
	rd.scroll.Y = manualY
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if rd.scroll.Y < manualY {
		t.Fatalf("auto-read snapped back after manual scroll: manual=%v now=%v", manualY, rd.scroll.Y)
	}
}

func TestFQAutoReadChapterEndAutoNextLockedAndDisabled(t *testing.T) {
	t.Parallel()
	const bookID = "7300000000000000002"
	const ch1ID = "7300000000000000201"
	const ch2ID = "7300000000000000202"
	const ch3ID = "7300000000000000203"
	paras1 := makeFQParagraphs(25, "第一章")
	paras2 := makeFQParagraphs(25, "第二章")

	srv := fqAutoReadTestServer(t, bookID, map[string]string{
		"/reader/" + ch1ID: fqReaderHTMLChapter(bookID, ch1ID, "逐光", "墨客", "第一章 启程", "", ch2ID, paras1, nil),
		"/reader/" + ch2ID: fqReaderHTMLChapter(bookID, ch2ID, "逐光", "墨客", "第二章 前行", ch1ID, ch3ID, paras2, nil),
		"/reader/" + ch3ID: fqReaderHTMLChapter(bookID, ch3ID, "逐光", "墨客", "第三章 付费章", ch2ID, "", []string{"付费试读"}, map[string]any{"needPay": 1, "isPaidStory": true}),
	})

	a, tt := newFQTestApp(t, srv)
	tt.SetSize(960, 640)
	a.switchMode(modeFanqie)
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch1ID, 1)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil }, "chapter 1 load")
	tt.Frame()
	tt.Frame()

	rd := &a.fq.reader
	a.fqAutoReadStart()
	tt.Frame()

	// Disable 章末自动下一章 first: reaching chapter end pauses at bottom without advancing.
	rd.autoRead.autoNextOff = true
	rd.scroll.Y = rd.scroll.MaxY
	tt.Frame()
	tt.Advance(1 * time.Second)
	tt.Frame()
	if rd.itemID != ch1ID || !rd.autoRead.paused {
		t.Fatalf("with autoNext disabled: itemID=%q paused=%v, want ch1 paused", rd.itemID, rd.autoRead.paused)
	}

	// Enable 章末自动下一章 and resume: chapter 1 advances automatically into chapter 2.
	rd.autoRead.autoNextOff = false
	a.fqAutoReadTogglePause()
	a.fqAutoReadSetWPM(2000)
	waitFQ(t, a, tt, func() bool { return rd.next != nil && !rd.next.loading }, "chapter 2 prefetched")
	for range 600 {
		if rd.itemID == ch2ID {
			break
		}
		tt.Advance(200 * time.Millisecond)
	}
	if rd.itemID != ch2ID || rd.chapter == nil {
		t.Fatalf("auto-advanced to %q", rd.itemID)
	}
	tt.Frame()
	if !rd.autoRead.active || rd.autoRead.paused {
		t.Fatalf("expected auto-read to continue in chapter 2: active=%v paused=%v", rd.autoRead.active, rd.autoRead.paused)
	}

	// Reach end of chapter 2 -> chapter 3 is locked -> auto-read must stop gracefully.
	waitFQ(t, a, tt, func() bool { return rd.next != nil && !rd.next.loading }, "chapter 3 prefetched")
	rd.scroll.Y = rd.scroll.MaxY
	tt.Frame()
	tt.Advance(1 * time.Second)
	tt.Frame()
	waitFQ(t, a, tt, func() bool { return rd.itemID == ch3ID && rd.chapter != nil }, "load locked chapter 3")
	tt.Frame()
	if rd.autoRead.active {
		t.Fatal("expected auto-read to stop when next chapter is locked")
	}
}

func TestFQAutoReadPagedModeAdvancesByPageWordCount(t *testing.T) {
	t.Parallel()
	const bookID = "7300000000000000003"
	const ch1ID = "7300000000000000301"
	const ch2ID = "7300000000000000302"
	paras1 := makeFQParagraphs(24, "翻页章一")
	paras2 := makeFQParagraphs(12, "翻页章二")

	srv := fqAutoReadTestServer(t, bookID, map[string]string{
		"/reader/" + ch1ID: fqReaderHTMLChapter(bookID, ch1ID, "流光", "墨客", "第一章 翻页", "", ch2ID, paras1, nil),
		"/reader/" + ch2ID: fqReaderHTMLChapter(bookID, ch2ID, "流光", "墨客", "第二章 续读", ch1ID, "", paras2, nil),
	})

	a, tt := newFQTestApp(t, srv)
	a.fqPageMode = "paged"
	tt.SetSize(960, 640)
	a.switchMode(modeFanqie)
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch1ID, 1)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil }, "paged chapter 1 load")
	tt.Frame()
	tt.Frame()

	rd := &a.fq.reader
	if rd.totalPages < 2 {
		t.Fatalf("expected multi-page chapter, got totalPages=%d", rd.totalPages)
	}

	a.fqAutoReadStart()
	a.fqAutoReadSetWPM(fqAutoReadMaxWPM) // 2000 字/分
	tt.Frame()
	if rd.autoRead.pageDuration < fqAutoReadMinPageSecs {
		t.Fatalf("pageDuration = %v, want >= %v", rd.autoRead.pageDuration, fqAutoReadMinPageSecs)
	}

	// Advance just enough to turn from page 0 to page 1.
	dur := rd.autoRead.pageDuration
	for elapsed := 0.0; elapsed < dur+0.5 && rd.pageIdx == 0; elapsed += 1.0 {
		tt.Advance(1 * time.Second)
		tt.Frame()
	}
	if rd.pageIdx != 1 {
		t.Fatalf("expected paged auto-read to flip to page 1, got pageIdx=%d (dur=%.2fs)", rd.pageIdx, dur)
	}

	// Jump to last page and let paged auto-read advance into chapter 2.
	rd.pageIdx = rd.totalPages - 1
	rd.pageSnap = true
	tt.Frame()
	tt.Frame()
	lastDur := rd.autoRead.pageDuration
	for elapsed := 0.0; elapsed < lastDur+1.0 && rd.itemID == ch1ID; elapsed += 1.0 {
		tt.Advance(1 * time.Second)
		tt.Frame()
	}
	waitFQ(t, a, tt, func() bool { return rd.itemID == ch2ID && rd.chapter != nil }, "paged auto-advance to chapter 2")
	tt.Frame()
	if !rd.autoRead.active {
		t.Fatal("expected paged auto-read to remain active in chapter 2")
	}
}

func TestFQAutoReadTTSMutualExclusionAndLifecycleStop(t *testing.T) {
	t.Parallel()
	const bookID = "7300000000000000004"
	const ch1ID = "7300000000000000401"
	paras := makeFQParagraphs(20, "生命周期")
	srv := fqAutoReadTestServer(t, bookID, map[string]string{
		"/reader/" + ch1ID: fqReaderHTMLChapter(bookID, ch1ID, "归途", "墨客", "第一章 归途", "", "", paras, nil),
	})

	a, tt := newFQTestApp(t, srv)
	tt.SetSize(960, 640)
	a.switchMode(modeFanqie)
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch1ID, 1)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil }, "chapter load")
	tt.Frame()

	rd := &a.fq.reader
	// 1. TTS active -> starting auto-read stops TTS.
	a.fq.tts.state.Active = true
	a.fqAutoReadStart()
	tt.Frame()
	if a.fq.tts.state.Active {
		t.Fatal("starting auto-read must stop active TTS")
	}
	if !rd.autoRead.active {
		t.Fatal("auto-read should be active")
	}

	// 2. Starting TTS while auto-read is running stops auto-read.
	a.fq.tts.state.Active = true
	tt.Frame()
	if rd.autoRead.active {
		t.Fatal("active TTS must stop auto-read")
	}
	a.fq.tts.state.Active = false

	// 3. Leaving reader back to shelf (fqPop) stops auto-read.
	a.fqAutoReadStart()
	tt.Frame()
	a.fqPop()
	tt.Frame()
	if rd.autoRead.active {
		t.Fatal("fqPop leaving reader must stop auto-read")
	}

	// 4. Reopening chapter never auto-starts auto-read.
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch1ID, 1)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil }, "chapter reopen")
	tt.Frame()
	if rd.autoRead.active {
		t.Fatal("reopening chapter must not auto-start auto-read")
	}

	// 5. Switching away from Fanqie mode stops auto-read.
	a.fqAutoReadStart()
	tt.Frame()
	if !rd.autoRead.active {
		t.Fatal("expected auto-read active before mode switch")
	}
	a.switchMode(modeDouyin)
	tt.Frame()
	if rd.autoRead.active {
		t.Fatal("switching out of modeFanqie must stop auto-read")
	}
}

func TestFQAutoReadHighSpeedCeilingAndAdaptiveSteps(t *testing.T) {
	t.Parallel()
	// 1. Verify clamping up to 2000 WPM and smooth adaptive +/- step sizes across all bands.
	if got := clampFQAutoReadWPM(2000); got != 2000 {
		t.Fatalf("clampFQAutoReadWPM(2000) = %d, want 2000", got)
	}
	if got := clampFQAutoReadWPM(5000); got != 2000 {
		t.Fatalf("clampFQAutoReadWPM(5000) = %d, want 2000", got)
	}
	stepCases := []struct {
		start int
		dir   int
		want  int
	}{
		{120, +1, 130},  // <200: +10
		{190, +1, 200},  // <200 -> boundary 200
		{200, +1, 225},  // 200..500: +25
		{475, +1, 500},  // -> boundary 500
		{500, +1, 550},  // 500..1000: +50
		{950, +1, 1000}, // -> boundary 1000
		{1000, +1, 1100},
		{1900, +1, 2000},
		{2000, +1, 2000},
		{2000, -1, 1900}, // >1000: -100
		{1000, -1, 950},  // <=1000: -50
		{500, -1, 475},   // <=500: -25
		{200, -1, 190},   // <=200: -10
		{50, -1, 50},
	}
	for _, tc := range stepCases {
		if got := fqAutoReadStepWPMDelta(tc.start, tc.dir); got != tc.want {
			t.Errorf("fqAutoReadStepWPMDelta(%d, %d) = %d, want %d", tc.start, tc.dir, got, tc.want)
		}
	}

	// 2. Verify high-WPM scroll speed (up to 2000 WPM) and UI presets + adaptive +/- buttons.
	const bookID = "7300000000000000420"
	const ch1ID = "7300000000000420101"
	const shortID = "7300000000000420102"
	paras := makeFQParagraphs(80, "高速滚动")
	shortParas := []string{
		"短页测试第一段。", "短页测试第二段。", "短页测试第三段。", "短页测试第四段。",
		"短页测试第五段。", "短页测试第六段。", "短页测试第七段。", "短页测试第八段。",
	}
	srv := fqAutoReadTestServer(t, bookID, map[string]string{
		"/reader/" + ch1ID:   fqReaderHTMLChapter(bookID, ch1ID, "极速录", "墨客", "第一章 极速", "", shortID, paras, nil),
		"/reader/" + shortID: fqReaderHTMLChapter(bookID, shortID, "极速录", "墨客", "第二章 短页", ch1ID, "", shortParas, nil),
	})

	a, tt := newFQTestApp(t, srv)
	tt.SetSize(960, 640)
	a.switchMode(modeFanqie)
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch1ID, 1)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil }, "chapter load")
	tt.Frame()
	tt.Frame()

	rd := &a.fq.reader
	a.fqAutoReadStart()
	tt.Frame()

	// Click 极速 preset (900 WPM), then 加速 (+50 -> 950) and 减速 (-50 -> 900).
	if err := tt.Click("极速"); err != nil {
		t.Fatalf("click 极速 preset: %v", err)
	}
	tt.Frame()
	if rd.autoRead.speedWPM() != fqAutoReadTurboWPM {
		t.Fatalf("wpm after 极速 = %d, want %d", rd.autoRead.speedWPM(), fqAutoReadTurboWPM)
	}
	if err := tt.Click("加速"); err != nil {
		t.Fatalf("click 加速: %v", err)
	}
	tt.Frame()
	if rd.autoRead.speedWPM() != fqAutoReadTurboWPM+50 {
		t.Fatalf("wpm after 加速 = %d, want %d", rd.autoRead.speedWPM(), fqAutoReadTurboWPM+50)
	}
	if err := tt.Click("减速"); err != nil {
		t.Fatalf("click 减速: %v", err)
	}
	tt.Frame()
	if rd.autoRead.speedWPM() != fqAutoReadTurboWPM {
		t.Fatalf("wpm after 减速 = %d, want %d", rd.autoRead.speedWPM(), fqAutoReadTurboWPM)
	}

	// Scroll rate at 2000 WPM must be roughly 2x faster than at 900 WPM.
	y0 := rd.scroll.Y
	for range 5 {
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
	}
	delta900 := rd.scroll.Y - y0

	a.fqAutoReadSetWPM(2000)
	tt.Frame()
	if rd.autoRead.speedWPM() != 2000 {
		t.Fatalf("wpm = %d, want 2000", rd.autoRead.speedWPM())
	}
	y1 := rd.scroll.Y
	for range 5 {
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
	}
	delta2000 := rd.scroll.Y - y1
	if delta900 <= 1 || delta2000 <= delta900*1.8 {
		t.Fatalf("expected 2000 WPM scroll (~2.2x of 900 WPM): delta900=%v delta2000=%v", delta900, delta2000)
	}

	// 3. Paged mode at 2000 WPM must turn short pages faster than the old 1.5s cap.
	a.fqPageMode = "paged"
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, shortID, 2)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil && a.fq.reader.itemID == shortID }, "short chapter load")
	tt.SetSize(960, 260) // force multiple short pages
	tt.Frame()
	tt.Frame()
	if rd.totalPages < 2 {
		t.Fatalf("expected multi-page short chapter, got totalPages=%d", rd.totalPages)
	}
	a.fqAutoReadStart()
	a.fqAutoReadSetWPM(2000)
	tt.Frame()
	if rd.autoRead.pageDuration >= 1.2 || rd.autoRead.pageDuration < fqAutoReadMinPageSecs {
		t.Fatalf("pageDuration at 2000 WPM = %.3fs, want in [%.2f, 1.2)", rd.autoRead.pageDuration, fqAutoReadMinPageSecs)
	}
	// Turning page 0 -> page 1 completes within 1.2s (previously stalled at 1.5s).
	for range 12 {
		if rd.pageIdx >= 1 {
			break
		}
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}
	if rd.pageIdx < 1 {
		t.Fatalf("high-speed paged mode stalled at pageIdx=%d (dur=%.3fs)", rd.pageIdx, rd.autoRead.pageDuration)
	}
}
