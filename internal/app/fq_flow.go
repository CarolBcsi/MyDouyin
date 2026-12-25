// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/fq"
)

// Reading on from one chapter into the next (#1534). The scrolled text goes on
// below a chapter's end, and the two-page spread on the right page when the
// chapter ends on the left one. The neighbour is an fqReaderState of its own,
// rd.next or rd.prev, with only the chapter in it: read past the line between
// them, it and the open chapter change places and nothing on screen moves.

const (
	// A chapter is the open one once its top is this near the view's.
	fqFlowProbe = float32(24)
	// Scrolled back, the chapter before opens again once this much more of it
	// shows: its closing row, whose buttons are about it.
	fqFlowBack = float32(48)

	fqSeamH   = float32(48)
	fqOnwardH = float32(84) // fqReaderOnward's, at its tallest
)

// fqFlowStyle is what the height of a laid out chapter depends on.
type fqFlowStyle struct {
	bodyW, sidePad, fontSize, lineH float32
	font                            string
	noIndent, bubblesOff            bool
}

// takeChapter moves the chapter from holds, as prepared and laid out, into rd.
func (rd *fqReaderState) takeChapter(from *fqReaderState) {
	rd.itemID, rd.order, rd.chapter = from.itemID, from.order, from.chapter
	rd.preparedItemID, rd.preparedParaLen = from.preparedItemID, from.preparedParaLen
	rd.trimmedParas, rd.indentedParas, rd.inlineAt = from.trimmedParas, from.indentedParas, from.inlineAt
	rd.chapterWordCount, rd.chapterWordLabel = from.chapterWordCount, from.chapterWordLabel
	rd.paraY, rd.paraMeasured, rd.paraYMonotonic = from.paraY, from.paraMeasured, from.paraYMonotonic
	rd.chapterBox, rd.bookLayout = from.chapterBox, from.bookLayout
	rd.bookmarkedParas = from.bookmarkedParas
}

// neighbour readies n, rd.next or rd.prev, to be drawn beside the open chapter.
func (rd *fqReaderState) neighbour(n *fqReaderState) *fqReaderState {
	n.sourceID, n.bookID, n.toc = rd.sourceID, rd.bookID, rd.toc
	n.noIndent, n.viewportH, n.pageStep, n.prevScrollY = rd.noIndent, rd.viewportH, rd.pageStep, rd.prevScrollY
	return n
}

// fqReaderFlows tells whether the text runs on into the next chapter. While
// the open one is read aloud it does not: 听书 turns the chapters itself, and
// scrolling ahead must not stop it.
func (a *app) fqReaderFlows(f *fqApp, rd *fqReaderState) bool {
	flows := func(ch *fq.ChapterContent) bool { return ch != nil && !ch.Locked && !ch.FontUnmapped }
	return f != nil && rd == &f.reader && rd.next != nil && flows(rd.chapter) && flows(rd.next.chapter) &&
		!a.fqTTSActiveForReader(f, rd)
}

// fqReaderFlowTo makes to, which is rd.next or rd.prev, the open chapter in
// place of the one that is, which becomes its neighbour. place then says where
// in it the reader is.
func (a *app) fqReaderFlowTo(f *fqApp, to *fqReaderState, place func()) {
	rd := &f.reader
	a.fqReaderCheckpoint()
	st := &f.progressSync
	st.banner = fqCloudProgressBanner{}
	st.openBaselineValid, st.openReopenedUnchanged, st.pendingAutoJump, st.idleDirty = false, false, false, false
	a.fqTTSOnChapterChanging(rd.sourceID, rd.bookID, to.itemID)
	rd.comments.onChapterChanging(true, false)

	left := &fqReaderState{prev: rd.prev}
	left.takeChapter(rd)
	forward := to == rd.next
	rd.takeChapter(to)
	if forward {
		if left.prev != nil {
			left.prev.prev = nil // two chapters back are enough
		}
		rd.prev, rd.next = left, nil
	} else {
		rd.prev, rd.next = to.prev, left
	}
	rd.gen++
	rd.matches, rd.paraMatchRange, rd.matchQuery, rd.matchItemID, rd.matchIdx = nil, nil, "", "", 0
	rd.midTap, rd.paraBoxes = fqMidTap{}, nil
	rd.dualAnchorPara = -1
	place()

	if rd.order <= 0 {
		rd.order = fqLookupChapterOrder(f, rd, rd.itemID)
	}
	rd.maxReadOrder = max(rd.maxReadOrder, rd.order)
	if f.svc != nil {
		rd.reloadBookmarks(f.svc)
	}
	if ar := &rd.autoRead; ar.active {
		ar.pageElapsed, ar.pageDuration, ar.chapterEndHold = 0, 0, 0
		ar.pageTrackItem, ar.pageTrackIdx, ar.lastScrollY = rd.itemID, rd.pageIdx, rd.scroll.Y
	}

	para, ratio := rd.currentParagraphIndex(), rd.currentScrollRatio()
	if a.fqRecordHistoryEnabled() && rd.bookID != "" {
		a.fqRecordReadProgressOnOpen(rd.sourceID, rd.bookID, rd.itemID, rd.chapter.Title, rd.order, para, ratio, false)
	}
	rd.lastSavedPara, rd.lastSavedRatio, rd.dirtyProgress = para, ratio, false
	rd.lastObservedY, rd.lastObservedPage, rd.lastMoveAt = rd.scroll.Y, rd.pageIdx, time.Time{}
	a.fqProgressUploadCurrent(f, rd)
	a.fqReaderPrefetchNext(f, rd.chapter)
	a.fqReaderOnChapterLoadedComments(f, rd)
}

// --- The scrolled text ---

// chapterSpan is how far the text is scrolled where the open chapter starts,
// and where its end comes into view.
func (rd *fqReaderState) chapterSpan() (top, end float32) {
	if rd.chapterH <= 0 {
		return 0, rd.scroll.MaxY
	}
	return rd.above, rd.above + max(0, rd.chapterH-rd.viewportH)
}

// trimAbove takes h off what is above the open chapter, leaving what shows
// where it is.
func (rd *fqReaderState) trimAbove(h float32) {
	if h <= 0 {
		return
	}
	rd.above -= h
	rd.abovePad = max(0, rd.abovePad-h)
	rd.scroll.Y = max(0, rd.scroll.Y-h)
	rd.scroll.MaxY = max(0, rd.scroll.MaxY-h)
	rd.prevScrollY -= h
	rd.lastObservedY -= h
	rd.autoRead.lastScrollY -= h
	for _, r := range []*fqReaderState{rd, rd.next, rd.prev} {
		if r == nil {
			continue
		}
		for i, y := range r.paraY {
			if y >= 0 {
				r.paraY[i] = max(0, y-h)
			}
		}
	}
}

// dropAbove leaves the open chapter the first of the text.
func (rd *fqReaderState) dropAbove() {
	rd.trimAbove(rd.above)
	rd.prev = nil
}

// fqReaderFlowScroll opens the chapter the text is scrolled to. Going down it
// leaves how far the text is scrolled alone, as setting that would stop a
// wheel's glide: the room of a chapter two back is kept until the text rests
// or is scrolled up.
func (a *app) fqReaderFlowScroll(c *ui.Context, f *fqApp, rd *fqReaderState, style fqFlowStyle) {
	if style != rd.flowStyle {
		rd.flowStyle = style
		rd.dropAbove()
	}
	rd.chapterH = 0
	if rd.chapter == nil {
		return
	}
	rd.chapterH = rd.chapterBox.Bounds(c).H
	if rd.autoRead.active || rd.scroll.Y <= rd.prevScrollY {
		rd.trimAbove(rd.abovePad)
	}
	if rd.chapterH <= 0 || !rd.layoutDone || rd.pendingPara >= 0 || rd.pendingRestoreRatio >= 0 || a.fqTTSActiveForReader(f, rd) {
		return
	}
	at, nextTop := rd.scroll.Y+fqFlowProbe, rd.above+rd.chapterH
	switch {
	case rd.prev != nil && at < rd.above-fqFlowBack:
		a.fqReaderFlowTo(f, rd.prev, func() {
			rd.above, rd.abovePad, rd.prev = 0, 0, nil
			rd.chapterH = rd.chapterBox.Bounds(c).H
		})
	case a.fqReaderFlows(f, rd) && at >= nextTop:
		a.fqReaderFlowTo(f, rd.next, func() {
			rd.above, rd.abovePad = nextTop, rd.above
			rd.chapterH = rd.chapterBox.Bounds(c).H
		})
	}
}

// --- The two-page spread ---

// leadPages is how many of the layout's pages are the chapter before's: its
// last one, on the left of the page this chapter starts on, or none.
func (l *fqBookLayout) leadPages() int {
	if l != nil && l.key.lead {
		return 1
	}
	return 0
}

// besides is the key of any chapter laid out in the same pages.
func (k fqBookLayoutKey) besides() fqBookLayoutKey {
	return fqBookLayoutKey{
		cols: k.cols, colWHalfPx: k.colWHalfPx, colHHalfPx: k.colHHalfPx, fontSize: k.fontSize, linePct: k.linePct,
		noIndent: k.noIndent, bubblesOn: k.bubblesOn, fontFamily: k.fontFamily, ttsOpen: k.ttsOpen, langEn: k.langEn, boldMax: k.boldMax,
	}
}

// fqReaderFlowPage turns the spread past the open chapter's end (dir 1) or
// start (-1) into the chapter laid out there, if one is.
func (a *app) fqReaderFlowPage(f *fqApp, dir int) bool {
	rd := &f.reader
	to, shared := rd.prev, rd.bookLayout.leadPages() > 0
	if dir > 0 {
		if !a.fqReaderFlows(f, rd) {
			return false
		}
		to, shared = rd.next, rd.next.bookLayout.leadPages() > 0
	}
	if to == nil || to.bookLayout == nil {
		return false
	}
	a.fqReaderFlowTo(f, to, func() {
		rd.totalPages = len(rd.bookLayout.pages)
		rd.pageIdx = onOff(dir > 0, 0, (rd.totalPages-1)/2*2)
	})
	if shared { // both chapters are on the spread that shows: turn on from it
		a.fqReaderStepPage(dir)
	} else {
		rd.turnID++
		rd.turnDir = dir
	}
	return true
}

// --- The end of a chapter ---

// fqReaderSeam is the thin row a chapter closes with.
func (a *app) fqReaderSeam(c *ui.Context, rd *fqReaderState, rp fqReaderPalette, nb fqNeighborInfo) {
	link := func(key, text, label string) bool {
		b := ui.ButtonBase(c.Key(key)).Height(26).PaddingX(7).Radius(7).Center().FocusRing(false).Shrink(0).
			Label(tl(label)).HandleInput(fqShieldPointer)
		if b.Hovered() {
			b.Background(rp.hover)
		}
		b.Children(func() {
			ui.Text(c, tl(text)).FontSize(12).TextColor(onOff(b.Hovered(), rp.text, rp.muted)).SingleLine()
		})
		return b.Clicked()
	}
	ui.Row(c.Key("fq-rd-seam")).Height(fqSeamH).Shrink(0).Gap(5).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Height(1).Grow(1).Margin(0, 7, 0, 0).Background(rp.hairline)
		ui.Text(c, tl("本章完")).FontSize(12).TextColor(rp.faint).SingleLine().Shrink(0)
		if nb.prevID != "" && link("fq-prev-ch", "上一章", "上一章") {
			a.fqOpenChapter(rd.sourceID, rd.bookID, nb.prevID, nb.prevOrder)
		}
		if link("fq-toc-back", "返回目录", "返回目录") {
			a.fqReaderOpenTOC()
		}
		if fqNormSource(rd.sourceID) == fq.BuiltinSourceID && link("fq-end-comments", "本章评论", "查看本章评论") {
			open := &a.fq.reader
			if rd != open {
				// The neighbour's own: turn to where its row is.
				a.fqOpenChapterAt(rd.sourceID, rd.bookID, rd.itemID, rd.order, max(0, len(rd.trimmedParas)-1), false, false)
			}
			open.comments.open = true
			a.fqReaderSelectCommentScope(fqCommentScopeChapter)
		}
		ui.Box(c).Height(1).Grow(1).Margin(0, 0, 0, 7).Background(rp.hairline)
	})
}

// fqReaderOnward follows the seam where the text does not run on: what comes
// next, or why nothing does.
func (a *app) fqReaderOnward(c *ui.Context, rd *fqReaderState, rp fqReaderPalette, nb fqNeighborInfo) {
	note := func(s string) { ui.Text(c, tl(s)).FontSize(12.5).TextColor(rp.muted).SingleLine() }
	ui.Column(c.Key("fq-rd-onward")).Padding(8, 0, 8, 0).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
		next := rd.next
		switch {
		case nb.nextID == "":
			note("已是最新章节")
			return
		case next != nil && next.err != "":
			note("下一章加载失败")
			if fqReaderSmallBtn(c.Key("fq-next-retry"), rp, "重试", false).HandleInput(fqShieldPointer).Clicked() {
				rd.next = nil
				a.fqReaderPrefetchNext(a.fq, rd.chapter)
			}
			return
		case next != nil && next.loading && !a.fqIsPagedMode():
			note("正在加载下一章…")
			return
		case nb.nextKnownPaid || next != nil && next.chapter != nil && next.chapter.Locked:
			note("下一章未解锁")
		}
		b := ui.ButtonBase(c.Key("fq-next-ch")).Row().Height(34).PaddingX(14).Gap(6).Radius(9).MaxWidth(360).
			Center().FocusRing(false).Border(1, rp.hairline).Label(tl("下一章")).HandleInput(fqShieldPointer)
		if b.Hovered() {
			b.Background(rp.hover)
		}
		b.Children(func() {
			ui.Text(c, tl("下一章")).FontSize(12.5).FontWeight(500).TextColor(rp.text).SingleLine().Shrink(0)
			if title := strings.TrimSpace(nb.nextTitle); title != "" {
				rawText(c, title).FontSize(12.5).TextColor(rp.muted).SingleLine().Shrink(1).MinWidth(0)
			}
			ui.Icon(c, iconNext).Size(12, 12).TextColor(rp.muted).Shrink(0)
		})
		if b.Clicked() {
			a.fqOpenChapter(rd.sourceID, rd.bookID, nb.nextID, nb.nextOrder)
		}
	})
}
