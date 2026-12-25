// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

const (
	fqAutoReadDefaultWPM         = 120
	fqAutoReadMinWPM             = 50
	fqAutoReadMaxWPM             = 2000
	fqAutoReadStepWPM            = 10
	fqAutoReadSlowWPM            = 100
	fqAutoReadMediumWPM          = 200
	fqAutoReadFastWPM            = 450
	fqAutoReadTurboWPM           = 900
	fqAutoReadMinPageSecs        = 0.35
	fqAutoReadMaxDtSecs          = 5.0
	fqAutoReadChapterEndHoldSecs = 0.8
)

var (
	fqIconAutoRead = strokeIcon(`<path d="M5 4.5v15l11-7.5-11-7.5Z"/><path d="M19 5v14"/>`)

	fqAutoReadPresets = []struct {
		label string
		wpm   int
	}{
		{"慢", fqAutoReadSlowWPM},
		{"中", fqAutoReadMediumWPM},
		{"快", fqAutoReadFastWPM},
		{"极速", fqAutoReadTurboWPM},
	}
)

// fqAutoReadState holds session-only auto-reading state inside fqReaderState.
// Its active state is never persisted to disk so reopening the app or a book
// never starts scrolling unexpectedly (#388).
type fqAutoReadState struct {
	active      bool
	paused      bool
	panelOpen   bool
	wpm         int  // 0 => default (120 字/分)
	autoNextOff bool // inverted so zero-value defaults to auto-advance enabled

	lastTickAt     time.Time
	scrollFrac     float64
	lastScrollY    float32
	pageElapsed    float64
	pageDuration   float64
	pageTrackItem  string
	pageTrackIdx   int
	waitingChapter bool
	chapterEndHold float64
}

func clampFQAutoReadWPM(v int) int {
	if v <= 0 {
		return fqAutoReadDefaultWPM
	}
	return max(fqAutoReadMinWPM, min(fqAutoReadMaxWPM, v))
}

// fqAutoReadStepWPMDelta steps WPM up (dir > 0) or down (dir < 0) using
// adaptive increments: 10 for <200, 25 for 200..500, 50 for 500..1000, and
// 100 for >=1000, snapping cleanly onto band boundaries.
func fqAutoReadStepWPMDelta(wpm, dir int) int {
	cur := clampFQAutoReadWPM(wpm)
	if dir == 0 {
		return cur
	}
	var step int
	if dir > 0 {
		switch {
		case cur < 200:
			step = 10
		case cur < 500:
			step = 25
		case cur < 1000:
			step = 50
		default:
			step = 100
		}
		return clampFQAutoReadWPM(((cur / step) + 1) * step)
	}
	switch {
	case cur <= 200:
		step = 10
	case cur <= 500:
		step = 25
	case cur <= 1000:
		step = 50
	default:
		step = 100
	}
	return clampFQAutoReadWPM(((cur - 1) / step) * step)
}

func fqAutoReadPageDuration(words float64, wpm int) float64 {
	return max(fqAutoReadMinPageSecs, max(1, words)/(float64(clampFQAutoReadWPM(wpm))/60.0))
}

func (ar *fqAutoReadState) speedWPM() int {
	if ar == nil {
		return fqAutoReadDefaultWPM
	}
	return clampFQAutoReadWPM(ar.wpm)
}

func (ar *fqAutoReadState) autoNextEnabled() bool {
	if ar == nil {
		return true
	}
	return !ar.autoNextOff
}

// fqAutoReadStart turns on auto-reading for the active reader chapter.
// It stops TTS first so the two automatic pagers never conflict.
func (a *app) fqAutoReadStart() {
	f := a.fq
	if f == nil || f.reader.chapter == nil {
		a.toast = "暂无可自动阅读的正文"
		return
	}
	rd := &f.reader
	if rd.chapter.Locked {
		a.toast = "当前章节未解锁，无法自动阅读"
		return
	}
	if fqAutoReadChapterWords(rd) == 0 {
		a.toast = "暂无可自动阅读的正文"
		return
	}
	// Mutually exclusive with TTS.
	a.fqTTSStop()

	rd.tocOpen = false
	rd.bookmarksOpen = false
	rd.typoOpen = false
	rd.searchOpen = false
	rd.searchBox.CancelFocus()

	ar := &rd.autoRead
	ar.wpm = ar.speedWPM()
	ar.active = true
	ar.paused = false
	ar.panelOpen = true
	ar.waitingChapter = false
	ar.lastTickAt = time.Time{}
	ar.scrollFrac = 0
	ar.lastScrollY = rd.scroll.Y
	ar.pageElapsed = 0
	ar.pageDuration = 0
	ar.pageTrackItem = rd.itemID
	ar.pageTrackIdx = rd.pageIdx
	ar.chapterEndHold = 0
}

// fqAutoReadStop exits auto-reading cleanly while preserving speed/autoNext
// preferences for the current session.
func (a *app) fqAutoReadStop() {
	if a.fq == nil {
		return
	}
	ar := &a.fq.reader.autoRead
	ar.active = false
	ar.paused = false
	ar.panelOpen = false
	ar.waitingChapter = false
	ar.lastTickAt = time.Time{}
	ar.scrollFrac = 0
	ar.pageElapsed = 0
	ar.pageDuration = 0
	ar.chapterEndHold = 0
}

// fqAutoReadTogglePause pauses or resumes an active auto-read session without
// resetting the current scroll offset or page index.
func (a *app) fqAutoReadTogglePause() {
	if a.fq == nil {
		return
	}
	rd := &a.fq.reader
	ar := &rd.autoRead
	if !ar.active {
		return
	}
	ar.paused = !ar.paused
	ar.lastTickAt = time.Time{}
	ar.scrollFrac = 0
	ar.lastScrollY = rd.scroll.Y
	ar.chapterEndHold = 0
}

// fqAutoReadSetWPM updates the reading speed (50..2000 字/分) in place without
// resetting the current scroll position or page index.
func (a *app) fqAutoReadSetWPM(wpm int) {
	if a.fq == nil {
		return
	}
	rd := &a.fq.reader
	ar := &rd.autoRead
	clamped := clampFQAutoReadWPM(wpm)
	oldWPM := ar.speedWPM()
	ar.wpm = clamped
	if ar.pageDuration > 0 && oldWPM > 0 && clamped != oldWPM {
		ratio := min(1, max(0, ar.pageElapsed/ar.pageDuration))
		newDur := fqAutoReadPageDuration(fqAutoReadPageWords(rd), clamped)
		ar.pageDuration = newDur
		ar.pageElapsed = ratio * newDur
	}
}

func fqAutoReadChapterWords(rd *fqReaderState) int {
	if rd == nil {
		return 0
	}
	if rd.chapterWordCount > 0 {
		return rd.chapterWordCount
	}
	total := 0
	for _, p := range rd.trimmedParas {
		for _, r := range p {
			if r > ' ' && r != '\u3000' {
				total++
			}
		}
	}
	return total
}

func fqRuneCountNoSpace(s string) int {
	n := 0
	for _, r := range s {
		if r > ' ' && r != '\u3000' {
			n++
		}
	}
	if n == 0 {
		return utf8.RuneCountInString(strings.TrimSpace(s))
	}
	return n
}

// fqAutoReadScrollSpeedPxPerSec converts words-per-minute into vertical scroll
// pixels per second based on the chapter's rendered height and word count.
func fqAutoReadScrollSpeedPxPerSec(rd *fqReaderState, wpm int) float64 {
	words := max(1, fqAutoReadChapterWords(rd))
	viewportH := max(float32(120), rd.viewportH)
	totalH := float64(rd.scroll.MaxY + viewportH)
	if rd.chapterH > 0 {
		totalH = float64(max(rd.chapterH, viewportH))
	}
	totalSecs := float64(words) / (float64(clampFQAutoReadWPM(wpm)) / 60.0)
	if totalSecs <= 0 {
		return 24
	}
	return max(0.5, totalH/totalSecs)
}

// fqAutoReadPageWords estimates the character count visible on the current page
// in paged mode using measured paragraph Y coordinates, falling back to an even
// share of the chapter's word count before layout completes.
func fqAutoReadPageWords(rd *fqReaderState) float64 {
	if rd == nil {
		return 1
	}
	if rd.dualActive() && rd.bookLayout != nil && len(rd.bookLayout.pages) > 0 {
		cols := max(1, rd.dualEffectiveCols())
		start := max(0, min(len(rd.bookLayout.pages)-1, (max(0, rd.pageIdx)/cols)*cols))
		end := min(len(rd.bookLayout.pages), start+cols)
		sum := 0
		for p := start; p < end; p++ {
			sum += rd.bookLayout.pages[p].wordCount
		}
		if next := rd.next; end-start < cols && next != nil && next.bookLayout.leadPages() > 0 && len(next.bookLayout.pages) > 1 {
			sum += next.bookLayout.pages[1].wordCount // on the right page (#1534)
		}
		if sum > 0 {
			return float64(sum)
		}
		return 1
	}
	totalWords := max(1, fqAutoReadChapterWords(rd))
	totalPages := max(1, rd.totalPages)
	if !rd.paraMeasured || len(rd.paraY) != len(rd.trimmedParas) || rd.pageStep <= 0 {
		return float64(totalWords) / float64(totalPages)
	}
	pageStart := float32(rd.pageIdx) * rd.pageStep
	pageEnd := pageStart + rd.pageStep
	if rd.pageIdx+1 >= totalPages {
		pageEnd = max(pageEnd, rd.scroll.MaxY+max(float32(120), rd.viewportH))
	}
	docEnd := rd.scroll.MaxY + max(float32(120), rd.viewportH)
	var sum float64
	for i, p := range rd.trimmedParas {
		if p == "" {
			continue
		}
		y0 := rd.paraY[i]
		if y0 < 0 {
			continue
		}
		y1 := docEnd
		for j := i + 1; j < len(rd.paraY); j++ {
			if rd.paraY[j] > y0 {
				y1 = rd.paraY[j]
				break
			}
		}
		if y1 <= y0 {
			y1 = y0 + max(float32(20), rd.pageStep*0.15)
		}
		ovStart := max(y0, pageStart)
		ovEnd := min(y1, pageEnd)
		if ovEnd <= ovStart {
			continue
		}
		frac := float64(ovEnd-ovStart) / float64(y1-y0)
		sum += float64(fqRuneCountNoSpace(p)) * frac
	}
	if sum < 1 {
		return float64(totalWords) / float64(totalPages)
	}
	return sum
}

// fqAutoReadTick advances scroll or paged auto-reading each frame and enforces
// TTS mutual exclusion and chapter-end transitions.
func (a *app) fqAutoReadTick(c *ui.Context, f *fqApp, rd *fqReaderState, nb fqNeighborInfo, paged bool) {
	if f == nil || rd == nil {
		return
	}
	ar := &rd.autoRead
	// Starting TTS from any entry point immediately stops auto-read.
	if f.tts.state.Active {
		if ar.active {
			a.fqAutoReadStop()
		}
		return
	}
	if !ar.active {
		return
	}

	now := c.Now()
	if now.IsZero() {
		now = time.Now()
	}

	if rd.loading {
		ar.lastTickAt = now
		return
	}
	if ar.waitingChapter {
		if rd.err != "" {
			a.fqAutoReadStop()
			a.toast = "章节加载失败，已停止自动阅读"
			return
		}
		if rd.chapter == nil || rd.chapter.Locked {
			a.fqAutoReadStop()
			a.toast = "下一章未解锁，已停止自动阅读"
			return
		}
		if rd.itemID != ar.pageTrackItem {
			ar.waitingChapter = false
			ar.scrollFrac = 0
			ar.lastScrollY = rd.scroll.Y
			ar.pageElapsed = 0
			ar.pageDuration = 0
			ar.pageTrackItem = rd.itemID
			ar.pageTrackIdx = rd.pageIdx
			ar.chapterEndHold = 0
			ar.lastTickAt = now
			c.AnimationFrame()
			return
		}
	}

	if rd.chapter == nil || rd.chapter.Locked {
		a.fqAutoReadStop()
		return
	}

	// Pause progression while explicitly paused, restoring initial position, or
	// covered by a modal/drawer/search overlay. Keep running while the auto-read
	// speed popover itself is open so speed adjustments take effect live.
	if ar.paused || rd.pendingPara >= 0 || rd.pendingRestoreRatio >= 0 ||
		a.fqReaderModalBlocked() || rd.tocOpen || rd.bookmarksOpen || rd.searchOpen {
		ar.lastTickAt = now
		ar.lastScrollY = rd.scroll.Y
		return
	}

	if ar.lastTickAt.IsZero() {
		ar.lastTickAt = now
		ar.lastScrollY = rd.scroll.Y
		ar.pageTrackItem = rd.itemID
		ar.pageTrackIdx = rd.pageIdx
		if paged {
			ar.pageDuration = fqAutoReadPageDuration(fqAutoReadPageWords(rd), ar.speedWPM())
		}
		c.AnimationFrame()
		return
	}

	dt := now.Sub(ar.lastTickAt).Seconds()
	ar.lastTickAt = now
	if dt < 0 {
		dt = 0
	}
	if dt > fqAutoReadMaxDtSecs {
		dt = fqAutoReadMaxDtSecs
	}

	if paged {
		if ar.pageTrackItem != rd.itemID || ar.pageTrackIdx != rd.pageIdx {
			// User manually flipped pages or switched chapters: reset page timer on new page.
			ar.pageTrackItem = rd.itemID
			ar.pageTrackIdx = rd.pageIdx
			ar.pageElapsed = 0
		}
		ar.pageDuration = fqAutoReadPageDuration(fqAutoReadPageWords(rd), ar.speedWPM())
		ar.pageElapsed += dt
		if ar.pageElapsed >= ar.pageDuration {
			stepCols := 1
			if a.fqPageModeValue() == fqPageModeDouble {
				stepCols = max(1, rd.dualEffectiveCols())
			}
			if rd.pageIdx+stepCols < max(1, rd.totalPages) {
				a.fqReaderStepPage(1)
				ar.pageTrackIdx = rd.pageIdx
				ar.pageElapsed = 0
			} else {
				a.fqAutoReadHandleChapterEnd(rd, nb)
			}
		}
		if ar.active && !ar.paused {
			tick := 100 * time.Millisecond
			if ar.pageDuration < 1.5 {
				tick = 50 * time.Millisecond
			}
			c.After(tick)
		}
		return
	}

	// Scroll mode: if the user scrolled manually (wheel/keys/scrollbar), adopt
	// their new offset as the baseline without jumping back.
	if math.Abs(float64(rd.scroll.Y-ar.lastScrollY)) > 1.5 {
		ar.lastScrollY = rd.scroll.Y
		ar.scrollFrac = 0
		ar.chapterEndHold = 0
	}

	// The text ends where it scrolls no further, or, not to go on into the next
	// chapter, where the open one does.
	top, end := rd.chapterSpan()
	flows := a.fqReaderFlows(f, rd)
	if !flows || ar.autoNextEnabled() {
		end = rd.scroll.MaxY
	}
	if end-top <= 0.5 {
		// Entire chapter fits within a single viewport: time it like a single page.
		dur := fqAutoReadPageDuration(float64(max(1, fqAutoReadChapterWords(rd))), ar.speedWPM())
		ar.pageDuration = dur
		ar.pageElapsed += dt
		if ar.pageElapsed >= dur {
			ar.pageElapsed = 0
			a.fqAutoReadHandleChapterEnd(rd, nb)
		}
		if ar.active && !ar.paused {
			c.AnimationFrame()
		}
		return
	}

	if rd.scroll.Y < end-0.5 {
		ar.chapterEndHold = 0
		pxPerSec := fqAutoReadScrollSpeedPxPerSec(rd, ar.speedWPM())
		ar.scrollFrac += pxPerSec * dt
		if ar.scrollFrac >= 0.25 {
			step := float32(ar.scrollFrac)
			nextY := min(end, rd.scroll.Y+step)
			ar.scrollFrac -= float64(nextY - rd.scroll.Y)
			rd.scroll.Y = nextY
		}
		ar.lastScrollY = rd.scroll.Y
	} else {
		ar.lastScrollY = rd.scroll.Y
		if flows || !ar.autoNextEnabled() || rd.next == nil || !rd.next.loading {
			ar.chapterEndHold += dt
		}
		if ar.chapterEndHold >= fqAutoReadChapterEndHoldSecs {
			a.fqAutoReadHandleChapterEnd(rd, nb)
		}
	}

	if ar.active && !ar.paused {
		c.AnimationFrame()
	}
}

func (a *app) fqAutoReadHandleChapterEnd(rd *fqReaderState, nb fqNeighborInfo) {
	ar := &rd.autoRead
	ar.chapterEndHold = 0
	ar.scrollFrac = 0
	ar.pageElapsed = 0
	if !ar.autoNextEnabled() {
		ar.paused = true
		a.toast = "已读完本章，自动阅读已暂停"
		return
	}
	if nb.nextID == "" {
		a.fqAutoReadStop()
		a.toast = "已读完全部章节"
		return
	}
	if a.fqPageModeValue() == fqPageModeDouble && a.fqReaderFlowPage(a.fq, 1) {
		return
	}
	ar.waitingChapter = true
	ar.pageTrackItem = rd.itemID
	a.fqOpenChapter(rd.sourceID, rd.bookID, nb.nextID, nb.nextOrder)
}

// fqAutoReadBarButton renders the 自动阅读 toolbar button in fqReaderTopBar.
func (a *app) fqAutoReadBarButton(c *ui.Context, _ *fqApp, rd *fqReaderState, rp fqReaderPalette, compact bool) {
	ar := &rd.autoRead
	active := ar.active
	wpm := ar.speedWPM()
	icon := fqIconAutoRead
	text := "自动阅读"
	tip := "自动阅读"
	if active {
		if ar.paused {
			icon = iconPlay
			text = "已暂停"
			tip = "继续自动阅读"
		} else {
			icon = iconPause
			text = fmt.Sprintf("%d 字/分", wpm)
			tip = fmt.Sprintf("自动阅读 · %d 字/分", wpm)
		}
	}
	b := ui.ButtonBase(c.Key("fq-rd-btn-autoread")).Row().Height(30).Radius(8).Center().FocusRing(false).
		AccessSelected(active).Label(tl("自动阅读")).Tooltip(tl(tip))
	if compact {
		b.Width(30)
	} else {
		b.PaddingX(10).Gap(5)
	}
	switch {
	case active:
		b.Background(rp.accent.Alpha(0.14)).Border(1, rp.accent.Alpha(0.36))
	case b.Hovered():
		b.Background(rp.hover).Border(1, rp.hairline)
	default:
		b.Border(1, ui.Transparent)
	}
	tc := onOff(active, rp.accent, onOff(b.Hovered(), rp.strong, rp.text))
	b.Children(func() {
		ui.Icon(c, icon).Size(13.5, 13.5).TextColor(tc)
		if !compact {
			ui.Text(c, tl(text)).FontSize(12).FontWeight(boldWeight(onOff(active, 600, 500))).TextColor(tc).SingleLine()
		}
	})
	if b.Clicked() {
		if !ar.active {
			a.fqAutoReadStart()
		} else {
			ar.panelOpen = !ar.panelOpen
			if ar.panelOpen {
				rd.tocOpen = false
				rd.bookmarksOpen = false
				rd.typoOpen = false
				rd.searchOpen = false
			}
		}
	}
}

// fqReaderAutoReadPopover renders the lightweight auto-read control card below
// the reader toolbar so users can adjust speed live without blocking scrolling.
func (a *app) fqReaderAutoReadPopover(c *ui.Context, rd *fqReaderState, rp fqReaderPalette, winW, rightInset float32) {
	ar := &rd.autoRead
	wpm := ar.speedWPM()
	popW := min(float32(328), max(float32(256), winW-24))

	ui.Column(c.Key("fq-rd-autoread-pop")).Absolute().Top(topBarHeight+6).Right(rightInset).Width(popW).
		Padding(14, 16).Gap(12).Radius(14).ZIndex(50).
		Background(rp.popover).Border(1, rp.hairline).Shadow(0, 14, 34, -8, rp.shadow).Children(func() {
		// Header: title + pause/resume + stop + collapse
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, tl("自动阅读")).FontSize(14).FontWeight(boldWeight(700)).TextColor(rp.strong).Grow(1).SingleLine()

			pauseLbl := onOff(ar.paused, "继续", "暂停")
			pauseBtn := ui.ButtonBase(c.Key("fq-ar-pause")).Row().Height(26).PaddingX(10).Gap(4).Radius(7).Center().
				FocusRing(false).Background(rp.accent.Alpha(0.14)).Border(1, rp.accent.Alpha(0.32)).
				Label(tl(onOff(ar.paused, "继续自动阅读", "暂停自动阅读")))
			pauseBtn.Children(func() {
				ui.Icon(c, onOff(ar.paused, iconPlay, iconPause)).Size(12, 12).TextColor(rp.accent)
				ui.Text(c, tl(pauseLbl)).FontSize(12).FontWeight(boldWeight(600)).TextColor(rp.accent).SingleLine()
			})
			if pauseBtn.Clicked() {
				a.fqAutoReadTogglePause()
			}

			stopBtn := ui.ButtonBase(c.Key("fq-ar-stop")).Height(26).PaddingX(9).Radius(7).Center().
				FocusRing(false).Border(1, rp.hairline).Label(tl("关闭自动阅读"))
			stopBtn.Background(onOff(stopBtn.Hovered(), rp.hover, rp.chrome))
			stopBtn.Children(func() {
				ui.Text(c, tl("停止")).FontSize(12).FontWeight(500).TextColor(rp.text).SingleLine()
			})
			if stopBtn.Clicked() {
				a.fqAutoReadStop()
			}

			if fqReaderIconBtn(c.Key("fq-ar-hide"), rp, iconClose, 13, false, "收起").Clicked() {
				ar.panelOpen = false
			}
		})

		// Speed slider + adaptive +/- step buttons (50..2000 字/分)
		ui.Column(c).Gap(6).FillWidth().Children(func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Text(c, tl("阅读速度")).FontSize(12).TextColor(rp.muted).Grow(1).SingleLine()
				ui.Text(c, tl(fmt.Sprintf("%d 字/分", wpm))).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(rp.strong).SingleLine()
			})
			ui.Row(c).Gap(6).AlignItems(ui.Center).FillWidth().Children(func() {
				decBtn := ui.ButtonBase(c.Key("fq-ar-dec")).Size(26, 26).Radius(7).Center().FocusRing(false).
					Border(1, rp.hairline).Label(tl("减速")).Tooltip(tl("减速"))
				decBtn.Background(onOff(decBtn.Hovered(), rp.hover, rp.chrome))
				decBtn.Children(func() {
					rawText(c, "−").FontSize(14).FontWeight(boldWeight(600)).TextColor(onOff(wpm <= fqAutoReadMinWPM, rp.faint, rp.strong)).SingleLine()
				})
				if decBtn.Clicked() && wpm > fqAutoReadMinWPM {
					a.fqAutoReadSetWPM(fqAutoReadStepWPMDelta(wpm, -1))
				}

				speedF := float64(wpm)
				if ui.Slider(c.Key("fq-ar-speed"), &speedF, fqAutoReadMinWPM, fqAutoReadMaxWPM).
					Step(fqAutoReadStepWPM).Grow(1).Label(tl("自动阅读速度")).Changed() {
					a.fqAutoReadSetWPM(int(math.Round(speedF)))
				}

				incBtn := ui.ButtonBase(c.Key("fq-ar-inc")).Size(26, 26).Radius(7).Center().FocusRing(false).
					Border(1, rp.hairline).Label(tl("加速")).Tooltip(tl("加速"))
				incBtn.Background(onOff(incBtn.Hovered(), rp.hover, rp.chrome))
				incBtn.Children(func() {
					rawText(c, "+").FontSize(14).FontWeight(boldWeight(600)).TextColor(onOff(wpm >= fqAutoReadMaxWPM, rp.faint, rp.strong)).SingleLine()
				})
				if incBtn.Clicked() && wpm < fqAutoReadMaxWPM {
					a.fqAutoReadSetWPM(fqAutoReadStepWPMDelta(wpm, +1))
				}
			})
			// Presets: 慢 (100) / 中 (200) / 快 (450) / 极速 (900)
			ui.Row(c).Gap(6).FillWidth().Children(func() {
				for _, p := range fqAutoReadPresets {
					on := wpm == p.wpm
					pb := ui.ButtonBase(c.Key(fmt.Sprintf("fq-ar-preset-%d", p.wpm))).Grow(1).Height(28).Radius(7).Center().
						FocusRing(false).AccessSelected(on).Label(tl(p.label))
					switch {
					case on:
						pb.Background(rp.accent.Alpha(0.15)).Border(1, rp.accent.Alpha(0.45))
					case pb.Hovered():
						pb.Background(rp.hover).Border(1, rp.hairline)
					default:
						pb.Background(rp.chrome).Border(1, rp.hairline)
					}
					pb.Children(func() {
						ui.Text(c, fmt.Sprintf("%s %d", tl(p.label), p.wpm)).FontSize(11).
							FontWeight(boldWeight(onOff(on, 600, 500))).TextColor(onOff(on, rp.accent, rp.text)).SingleLine()
					})
					if pb.Clicked() {
						a.fqAutoReadSetWPM(p.wpm)
					}
				}
			})
		})

		ui.Box(c).Height(1).Background(rp.hairline)

		// Auto-next-chapter toggle (default ON)
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, tl("章末自动下一章")).FontSize(12.5).TextColor(rp.text).Grow(1).SingleLine()
			autoNext := ar.autoNextEnabled()
			if ui.Switch(c.Key("fq-ar-autonext"), &autoNext).Label(tl("章末自动下一章")).Changed() {
				ar.autoNextOff = !autoNext
			}
		})

		ui.Text(c, tl("点击正文空白处可暂停或继续")).FontSize(11).TextColor(rp.faint).SingleLine()
	})
}

// fqAutoReadPagedProgressBar draws a subtle 2px page-turn progress line along
// the top edge of the status strip while auto-reading in paged mode.
func fqAutoReadPagedProgressBar(c *ui.Context, rd *fqReaderState, rp fqReaderPalette, paged bool) {
	if rd == nil || !paged || !rd.autoRead.active || rd.autoRead.pageDuration <= 0 {
		return
	}
	frac := float32(min(1, max(0, rd.autoRead.pageElapsed/rd.autoRead.pageDuration)))
	ui.Box(c.Key("fq-ar-page-track")).Height(2).FillWidth().Background(rp.hairline).Children(func() {
		col := rp.accent
		if rd.autoRead.paused {
			col = rp.faint
		}
		ui.Box(c.Key("fq-ar-page-fill")).Height(2).WidthPercent(frac * 100).Background(col)
	})
}
