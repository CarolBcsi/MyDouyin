package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
)

// biliSummaryState holds lazy-loaded AI video summary / chapter-subtitle digest
// state for the active MyBili video part (#1297).
type biliSummaryState struct {
	bvid      string
	cid       int64
	gen       int
	loading   bool
	loaded    bool
	err       string
	data      *bili.VideoSummary
	collapsed map[int]bool
	scroll    ui.ScrollState
}

func (s *biliSummaryState) reset() {
	s.gen++
	s.bvid = ""
	s.cid = 0
	s.loading = false
	s.loaded = false
	s.err = ""
	s.data = nil
	s.collapsed = nil
	s.scroll = ui.ScrollState{}
}

// biliDrawerTabButton renders one underline tab in the Bili player right drawer,
// tightening font size and padding on narrow panels so 5-6 tabs plus 收起侧栏
// stay on one line without wrapping or overflowing (#295, #540, #1297).
func (a *app) biliDrawerTabButton(c *ui.Context, key, label string, active, compact, tight bool) bool {
	if !compact && !tight {
		return a.biliUnderlineTab(c, key, label, active)
	}
	padX := float32(3)
	fontSize := float32(13.5)
	barW := float32(18)
	if tight {
		padX, fontSize, barW = 2, 12.5, 16
	}
	btn := ui.ButtonBase(c.Key(key)).Column().Height(38).PaddingX(padX).Shrink(0).
		Justify(ui.Center).AlignItems(ui.Center).Gap(5).FocusRing(false).Label(tl(label))
	tc := pal.muted
	if active {
		tc = pal.accent
	} else if btn.Hovered() {
		tc = pal.text
	}
	btn.Children(func() {
		ui.Text(c, tl(label)).FontSize(fontSize).FontWeight(boldWeight(onOff(active, 600, 500))).TextColor(tc).SingleLine()
		bar := ui.Box(c).Width(barW).Height(2.5).Radius(2)
		if active {
			bar.Background(pal.accent)
		}
	})
	return btn.Clicked()
}

// biliPickBestSubtitleTrack selects the most suitable subtitle track for
// building a structured summary fallback (preferring Chinese tracks).
func biliPickBestSubtitleTrack(tracks []bili.SubtitleTrack) (bili.SubtitleTrack, bool) {
	if len(tracks) == 0 {
		return bili.SubtitleTrack{}, false
	}
	var best bili.SubtitleTrack
	bestScore := -1
	for _, tr := range tracks {
		if strings.TrimSpace(tr.URL) == "" {
			continue
		}
		lang := strings.ToLower(strings.TrimSpace(tr.Lang))
		label := strings.ToLower(strings.TrimSpace(tr.Label))
		score := 1
		switch {
		case lang == "zh-cn" || lang == "zh-hans":
			score = 10
		case lang == "ai-zh":
			score = 9
		case strings.HasPrefix(lang, "zh") || strings.Contains(label, "中文"):
			score = 8
		case strings.HasPrefix(lang, "en"):
			score = 4
		}
		if score > bestScore {
			best = tr
			bestScore = score
		}
	}
	return best, bestScore > 0
}

// biliEnsureSummary loads Bilibili's official WBI AI video conclusion for bp's
// active (bvid, cid), automatically falling back to chapters (view_points)
// and/or CC subtitles when the official conclusion is unavailable (#1297).
func (a *app) biliEnsureSummary(bp *biliPlayer, force bool) {
	b := a.bili
	if b == nil || b.svc == nil || bp == nil {
		return
	}
	bvid := strings.TrimSpace(bp.video.BVID)
	cid := bp.currentCID()
	if !strings.HasPrefix(bvid, "BV") || cid <= 0 {
		return
	}
	s := &bp.summary
	sameTarget := s.bvid == bvid && s.cid == cid
	if !sameTarget {
		s.reset()
		s.bvid = bvid
		s.cid = cid
	}
	if !force && (s.loading || s.loaded) {
		return
	}

	s.gen++
	s.loading = true
	s.err = ""
	if force {
		s.loaded = false
	}
	gen := s.gen
	svc := b.svc
	upMid := bp.video.Owner.MID
	if upMid <= 0 {
		upMid = bp.detail.Owner.MID
	}
	cachedChapters := append([]bili.Chapter(nil), bp.chapters...)
	cachedSubtitles := append([]bili.SubtitleTrack(nil), bp.subtitles...)
	cachedCues := append([]bili.SubtitleCue(nil), bp.subCues...)
	infoLoaded := bp.infoLoaded

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), biliRequestTimeout)
		defer cancel()

		var (
			result *bili.VideoSummary
			apiErr error
		)
		if cs, ok := svc.(bili.ConclusionService); ok {
			res, err := cs.VideoConclusion(ctx, bvid, cid, upMid)
			if err != nil {
				apiErr = err
			} else if res != nil && res.HasContent() {
				result = res
			}
		}

		// Automatic fallback: synthesize structured outline from chapters and/or CC subtitles.
		if result == nil || !result.HasContent() {
			chapters := cachedChapters
			subtitles := cachedSubtitles
			cues := cachedCues
			if !infoLoaded || (len(chapters) == 0 && len(subtitles) == 0) {
				if info, ierr := svc.PlayerInfo(ctx, bvid, cid); ierr == nil {
					if len(info.Chapters) > 0 {
						chapters = info.Chapters
					}
					if len(info.Subtitles) > 0 {
						subtitles = info.Subtitles
					}
				}
			}
			if len(cues) == 0 {
				if tr, ok := biliPickBestSubtitleTrack(subtitles); ok {
					if fetched, ferr := svc.FetchSubtitle(ctx, tr.URL); ferr == nil && len(fetched) > 0 {
						cues = fetched
					}
				}
			}
			if fb := bili.BuildFallbackVideoSummary(bvid, cid, chapters, cues); fb != nil && fb.HasContent() {
				result = fb
				apiErr = nil
			}
		}

		a.postTab(b, func() {
			if a.bili != b || !b.ownsPlayer(bp) || bp.summary.gen != gen {
				return
			}
			bp.summary.loading = false
			bp.summary.loaded = true
			bp.summary.data = result
			if result == nil && apiErr != nil {
				bp.summary.err = apiErr.Error()
			} else {
				bp.summary.err = ""
			}
		})
	}()
}

// biliSummaryActiveIndices returns the active section index and active point
// index within that section for playback position at.
func biliSummaryActiveIndices(sections []bili.VideoSummarySection, at time.Duration) (secIdx, ptIdx int) {
	secIdx, ptIdx = -1, -1
	if len(sections) == 0 || at < 0 {
		return -1, -1
	}
	for i, sec := range sections {
		if sec.At <= at {
			secIdx = i
		} else if i > 0 {
			break
		}
	}
	if secIdx < 0 {
		return -1, -1
	}
	pts := sections[secIdx].Points
	for j, pt := range pts {
		if pt.At <= at {
			ptIdx = j
		} else {
			break
		}
	}
	return secIdx, ptIdx
}

func (a *app) biliSummaryDrawerBody(c *ui.Context, _ *biliApp, bp *biliPlayer) {
	if bp == nil {
		return
	}
	bvid := strings.TrimSpace(bp.video.BVID)
	cid := bp.currentCID()
	if strings.HasPrefix(bvid, "BV") && cid > 0 {
		if bp.summary.bvid != bvid || bp.summary.cid != cid || (!bp.summary.loaded && !bp.summary.loading) {
			a.biliEnsureSummary(bp, false)
		}
	}

	s := &bp.summary
	data := s.data
	hasContent := data != nil && data.HasContent()

	// Header bar: source badge, Copy Summary button, Refresh button.
	ui.Row(c.Key("bili-sum-head")).Padding(10, 12, 8, 14).Gap(8).AlignItems(ui.Center).Children(func() {
		badgeText := "视频总结"
		isAI := false
		if hasContent {
			if data.Source == bili.VideoSummarySourceAI {
				badgeText = "AI 视频总结"
				isAI = true
			} else {
				badgeText = "字幕与章节脉络"
			}
		}
		ui.Row(c.Key("bili-sum-badge")).Height(24).PaddingX(8).Gap(5).Radius(12).AlignItems(ui.Center).
			Background(onOff(isAI, pal.accent.Alpha(0.14), pal.pillBg)).
			Border(1, onOff(isAI, pal.accent.Alpha(0.36), pal.pillBorder)).Children(func() {
			if isAI {
				ui.Icon(c, iconSpark).Size(12, 12).TextColor(pal.accent)
			}
			ui.Text(c, tl(badgeText)).FontSize(11.5).FontWeight(boldWeight(600)).
				TextColor(onOff(isAI, pal.accent, pal.muted)).SingleLine()
		})

		ui.Spacer(c)

		copyBtn := ui.ButtonBase(c.Key("bili-sum-copy")).Height(26).PaddingX(9).Gap(4).Radius(6).
			Center().FocusRing(false).Disabled(!hasContent).Label(tl("复制总结"))
		switch {
		case !hasContent:
			copyBtn.Background(pal.pillBg).Opacity(0.45)
		case copyBtn.Hovered():
			copyBtn.Background(pal.pillHoverBg).Border(1, pal.accent.Alpha(0.45))
		default:
			copyBtn.Background(pal.pillBg).Border(1, pal.pillBorder)
		}
		copyBtn.Children(func() {
			col := onOff(copyBtn.Hovered() && hasContent, pal.accent, pal.text)
			ui.Icon(c, iconCopy).Size(12, 12).TextColor(col)
			ui.Text(c, tl("复制总结")).FontSize(11.5).FontWeight(500).TextColor(col).SingleLine()
		})
		if copyBtn.Clicked() && hasContent {
			title := biliFirstNonEmpty(bp.video.Title, bp.video.BVID)
			md := bili.FormatVideoSummaryMarkdown(title, data)
			if md != "" {
				a.biliCopyFor(bp, md, "已复制视频总结")
			}
		}

		refBtn := ui.ButtonBase(c.Key("bili-sum-refresh")).Size(26, 26).Radius(6).Center().
			FocusRing(false).Disabled(s.loading).Label(tl("刷新")).Tooltip(tl("重新获取"))
		if refBtn.Hovered() && !s.loading {
			refBtn.Background(pal.pillHoverBg)
		} else {
			refBtn.Background(pal.pillBg)
		}
		refBtn.Children(func() {
			spinningRefresh(c, refBtn, iconRefresh, 13).TextColor(onOff(refBtn.Hovered(), pal.accent, pal.muted))
		})
		if refBtn.Clicked() {
			a.biliEnsureSummary(bp, true)
		}
	})
	ui.Box(c).FillWidth().Height(1).Background(pal.hairline)

	if s.loading && !hasContent {
		ui.Column(c.Key("bili-sum-loading")).Grow(1).Center().Padding(24).Gap(8).Children(func() {
			ui.Text(c, tl("正在获取视频总结…")).FontSize(12.5).TextColor(pal.faint)
		})
		return
	}

	if !hasContent {
		ui.Column(c.Key("bili-sum-empty")).Grow(1).Center().Padding(24).Gap(10).Children(func() {
			ui.Text(c, tl("该视频暂无 AI 总结与可用字幕")).FontSize(13).FontWeight(500).TextColor(pal.muted).TextAlign(ui.Center)
			if s.err != "" {
				ui.Text(c, tl(s.err)).FontSize(11.5).TextColor(pal.faint).TextAlign(ui.Center).MaxLines(2)
			}
			retry := ui.ButtonBase(c.Key("bili-sum-retry")).Height(30).PaddingX(14).Radius(8).
				Center().FocusRing(false).Label(tl("重新获取"))
			retry.Background(onOff(retry.Hovered(), pal.accent.Alpha(0.88), pal.accent))
			retry.Children(func() {
				ui.Text(c, tl("重新获取")).FontSize(12).FontWeight(boldWeight(600)).TextColor(white).SingleLine()
			})
			if retry.Clicked() {
				a.biliEnsureSummary(bp, true)
			}
		})
		return
	}

	at := bp.currentPos()
	activeSec, activePt := biliSummaryActiveIndices(data.Outline, at)

	ui.Scroll(c.Key(fmt.Sprintf("bili-sum-scroll:%s:%d", bvid, cid))).Grow(1).MinHeight(0).FillWidth().
		AlignItems(ui.Stretch).Padding(12, 14, 18, 14).Gap(12).TrackScroll(&s.scroll).Children(func() {
		if strings.TrimSpace(data.Summary) != "" {
			ui.Column(c.Key("bili-sum-overview")).Padding(12, 14).Gap(6).Radius(10).
				Background(pal.pillBg).Border(1, pal.cardBorder).AlignItems(ui.Stretch).Children(func() {
				ui.Text(c, tl("内容摘要")).FontSize(11.5).FontWeight(boldWeight(600)).TextColor(pal.faint).SingleLine()
				ui.Text(c, tl(data.Summary)).FontSize(13).LineHeight(1.52).TextColor(pal.text).Selectable()
			})
		}

		if len(data.Outline) > 0 {
			ui.Column(c.Key("bili-sum-outline")).Gap(8).AlignItems(ui.Stretch).Children(func() {
				ui.Text(c, tl("分段要点")).FontSize(12).FontWeight(boldWeight(600)).TextColor(pal.faint).SingleLine()
				for i, sec := range data.Outline {
					a.biliSummarySectionCard(c, bp, s, "out", i, sec, i == activeSec, onOff(i == activeSec, activePt, -1))
				}
			})
		}

		if len(data.Subtitle) > 0 {
			subSec, subPt := biliSummaryActiveIndices(data.Subtitle, at)
			ui.Column(c.Key("bili-sum-sub-outline")).Gap(8).AlignItems(ui.Stretch).Children(func() {
				ui.Text(c, tl("字幕要点")).FontSize(12).FontWeight(boldWeight(600)).TextColor(pal.faint).SingleLine()
				for i, sec := range data.Subtitle {
					a.biliSummarySectionCard(c, bp, s, "sub", i, sec, i == subSec, onOff(i == subSec, subPt, -1))
				}
			})
		}
	})
}

func (a *app) biliSummarySectionCard(c *ui.Context, bp *biliPlayer, s *biliSummaryState, prefix string, idx int, sec bili.VideoSummarySection, secActive bool, activePt int) {
	colKey := idx
	if prefix == "sub" {
		colKey = 10000 + idx
	}
	collapsed := s.collapsed != nil && s.collapsed[colKey]
	cardBg := onOff(secActive, pal.accent.Alpha(0.06), pal.raised)
	cardBd := onOff(secActive, pal.accent.Alpha(0.32), pal.cardBorder)

	ui.Column(c.Key(fmt.Sprintf("bsum-sec:%s:%d", prefix, idx))).Radius(10).Clip().
		Background(cardBg).Border(1, cardBd).AlignItems(ui.Stretch).Children(func() {
		// Section header row: clickable timestamp pill + title + optional collapse toggle
		ui.Row(c.Key(fmt.Sprintf("bsum-sh:%s:%d", prefix, idx))).Padding(9, 10).Gap(8).AlignItems(ui.Center).Children(func() {
			a.biliSummaryTimePill(c, bp, fmt.Sprintf("bsum-st:%s:%d", prefix, idx), sec.At, secActive)

			titleBtn := ui.ButtonBase(c.Key(fmt.Sprintf("bsum-stitle:%s:%d", prefix, idx))).Row().
				Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).
				Label(tl(biliFirstNonEmpty(sec.Title, biliClock(sec.At))))
			titleBtn.Children(func() {
				ui.Text(c, tl(biliFirstNonEmpty(sec.Title, biliClock(sec.At)))).FontSize(13).FontWeight(boldWeight(600)).
					LineHeight(1.35).TextColor(onOff(secActive || titleBtn.Hovered(), pal.accent, pal.strong)).MaxLines(2)
			})
			if titleBtn.Clicked() {
				a.biliSeek(bp, sec.At)
			}

			if len(sec.Points) > 0 {
				toggleLabel := onOff(collapsed, "展开分段", "收起分段")
				toggle := ui.ButtonBase(c.Key(fmt.Sprintf("bsum-tog:%s:%d", prefix, idx))).Size(22, 22).Radius(5).
					Center().Shrink(0).FocusRing(false).Label(tl(toggleLabel))
				if toggle.Hovered() {
					toggle.Background(pal.hover)
				}
				toggle.Children(func() {
					ui.Icon(c, onOff(collapsed, iconNext, iconChevronDown)).Size(11, 11).TextColor(pal.muted)
				})
				if toggle.Clicked() {
					if s.collapsed == nil {
						s.collapsed = map[int]bool{}
					}
					s.collapsed[colKey] = !collapsed
				}
			}
		})

		if !collapsed && len(sec.Points) > 0 {
			ui.Box(c).FillWidth().Height(1).Background(pal.hairline)
			ui.Column(c.Key(fmt.Sprintf("bsum-pts:%s:%d", prefix, idx))).Padding(6, 8, 8, 8).Gap(4).AlignItems(ui.Stretch).Children(func() {
				for j, pt := range sec.Points {
					ptActive := j == activePt
					row := ui.ButtonBase(c.Key(fmt.Sprintf("bsum-pt:%s:%d:%d", prefix, idx, j))).Row().
						FillWidth().Padding(5, 6).Gap(8).Radius(6).AlignItems(ui.Start).Justify(ui.Start).
						FocusRing(false).Label(fmt.Sprintf("%s %s", biliClock(pt.At), pt.Content))
					switch {
					case row.Hovered():
						row.Background(pal.hover)
					case ptActive:
						row.Background(pal.accent.Alpha(0.10))
					}
					row.Children(func() {
						a.biliSummaryTimeChipVisual(c, pt.At, ptActive)
						ui.Text(c, tl(pt.Content)).FontSize(12.2).LineHeight(1.45).
							TextColor(onOff(ptActive, pal.strong, pal.text)).Grow(1).Shrink(1).MinWidth(0)
					})
					if row.Clicked() {
						a.biliSeek(bp, pt.At)
					}
				}
			})
		}
	})
}

func (a *app) biliSummaryTimePill(c *ui.Context, bp *biliPlayer, key string, at time.Duration, active bool) {
	clock := biliClock(at)
	btn := ui.ButtonBase(c.Key(key)).Height(22).PaddingX(7).Radius(11).Shrink(0).Center().
		FocusRing(false).Label(tl(clock)).Tooltip(tl("跳转至 " + clock))
	switch {
	case active:
		btn.Background(pal.accent)
	case btn.Hovered():
		btn.Background(pal.accent.Alpha(0.24)).Border(1, pal.accent.Alpha(0.5))
	default:
		btn.Background(pal.accent.Alpha(0.13)).Border(1, pal.accent.Alpha(0.28))
	}
	btn.Children(func() {
		ui.Text(c, tl(clock)).FontSize(11).FontWeight(boldWeight(600)).
			TextColor(onOff(active, white, pal.accent)).SingleLine()
	})
	if btn.Clicked() {
		a.biliSeek(bp, at)
	}
}

func (a *app) biliSummaryTimeChipVisual(c *ui.Context, at time.Duration, active bool) {
	clock := biliClock(at)
	ui.Row(c).Height(20).PaddingX(6).Radius(10).MarginTop(1).Shrink(0).AlignItems(ui.Center).
		Background(onOff(active, pal.accent, pal.accent.Alpha(0.12))).Children(func() {
		ui.Text(c, tl(clock)).FontSize(10.5).FontWeight(boldWeight(600)).
			TextColor(onOff(active, white, pal.accent)).SingleLine()
	})
}
