package app

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	chapterBarWideNeed    float32 = 224
	chapterBarMediumNeed  float32 = 176
	chapterBarCompactNeed float32 = 134
	chapterMediumBelow    float32 = 960
	chapterCompactBelow   float32 = 700
)

// chapterItem is a normalized video chapter entry shared by Douyin and Bilibili.
type chapterItem struct {
	at    time.Duration
	title string
}

type chapterMenuConfig struct {
	keyPrefix string
	btnKey    string
	menuKey   string
	listKey   string
	items     []chapterItem
	at        time.Duration
	barW      float32
	clockFn   func(time.Duration) string
	open      *bool
	reveal    *bool
	onToggle  func()
	onSeek    func(time.Duration)
}

func chapterBarNeed(w float32) float32 {
	switch {
	case w > 0 && w < chapterCompactBelow:
		return chapterBarCompactNeed
	case w > 0 && w < chapterMediumBelow:
		return chapterBarMediumNeed
	default:
		return chapterBarWideNeed
	}
}

// chapterItemIndexAt returns the index of the chapter playing at t, or -1
// before the first chapter or when items is empty.
func chapterItemIndexAt(items []chapterItem, t time.Duration) int {
	i := sort.Search(len(items), func(i int) bool { return items[i].at > t })
	return i - 1
}

func truncateChapterTitle(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	if maxRunes <= 0 || s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "…"
}

func chapterPillLabel(items []chapterItem, activeIdx int, maxTitleRunes int) (label, activeTitle string) {
	if activeIdx < 0 || activeIdx >= len(items) {
		return tl("章节"), ""
	}
	activeTitle = strings.Join(strings.Fields(items[activeIdx].title), " ")
	if maxTitleRunes <= 0 || activeTitle == "" {
		return tl(fmt.Sprintf("第%d章", activeIdx+1)), activeTitle
	}
	short := truncateChapterTitle(activeTitle, maxTitleRunes)
	return tl(fmt.Sprintf("第%d章：", activeIdx+1)) + short, activeTitle
}

// drawChaptersControl renders the unified player-bar split pill
// ("第N章：标题 ｜ 下一章 ›") and its scrollable chapter list popover (#513).
func (a *app) drawChaptersControl(c *ui.Context, cfg chapterMenuConfig) {
	if len(cfg.items) == 0 || cfg.open == nil {
		return
	}
	activeIdx := chapterItemIndexAt(cfg.items, cfg.at)
	compact := cfg.barW > 0 && cfg.barW < chapterCompactBelow
	medium := !compact && cfg.barW > 0 && cfg.barW < chapterMediumBelow
	maxTitleRunes := 10
	switch {
	case compact:
		maxTitleRunes = 0
	case medium:
		maxTitleRunes = 6
	}
	leftLabel, activeTitle := chapterPillLabel(cfg.items, activeIdx, maxTitleRunes)

	tip := tl("章节要点 (O)")
	if activeTitle != "" {
		tip = rawStr(fmt.Sprintf("%s · %s (O)", tl("章节要点"), activeTitle))
	}

	nextIdx := activeIdx + 1
	hasNext := nextIdx >= 0 && nextIdx < len(cfg.items)
	nextTip := tl("已是最后一章")
	if hasNext {
		nextTitle := strings.Join(strings.Fields(cfg.items[nextIdx].title), " ")
		if nextTitle != "" {
			nextTip = rawStr(fmt.Sprintf("%s · %s", tl("下一章"), nextTitle))
		} else {
			nextTip = tl("下一章")
		}
	}

	pill := ui.Row(c.Key(cfg.keyPrefix + "-chapters-pill")).Height(28).Radius(8).Clip().
		AlignItems(ui.Center).
		Background(ui.RGBA(255, 255, 255, onOff(*cfg.open, float32(0.14), 0.10)))
	pill.Children(func() {
		leftBtn := ui.ButtonBase(c.Key(cfg.btnKey)).Height(28).
			Padding(0, 8, 0, 10).
			Row().Gap(0).AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).
			Label(tl("章节要点")).Tooltip(rawStr(tip))
		switch {
		case compact:
			leftBtn.PaddingX(8).MaxWidth(64)
		case medium:
			leftBtn.MaxWidth(108)
		default:
			leftBtn.MaxWidth(156)
		}
		if leftBtn.Hovered() || *cfg.open {
			leftBtn.Background(ui.RGBA(255, 255, 255, 0.10))
		}
		leftColor := ui.RGBA(255, 255, 255, 0.72)
		if *cfg.open || activeIdx >= 0 {
			leftColor = white
		}
		leftBtn.Children(func() {
			rawText(c, leftLabel).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(leftColor).
				SingleLine().Shrink(1).MinWidth(0)
		})
		if leftBtn.Clicked() {
			cfg.onToggle()
		}

		ui.Box(c).Width(1).Height(13).Background(ui.RGBA(255, 255, 255, 0.22)).Shrink(0)

		nextBtn := ui.ButtonBase(c.Key(cfg.keyPrefix+"-chapters-next")).Height(28).
			Padding(0, 6, 0, 8).
			Row().Gap(2).AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).
			Label(tl("下一章")).Tooltip(rawStr(nextTip)).Shrink(0)
		if !hasNext {
			nextBtn.Disabled(true)
		} else if nextBtn.Hovered() {
			nextBtn.Background(ui.RGBA(255, 255, 255, 0.10))
		}
		nextColor := onOff(hasNext, white, ui.RGBA(255, 255, 255, 0.35))
		nextBtn.Children(func() {
			ui.Text(c, tl("下一章")).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(nextColor).SingleLine().Shrink(0)
			ui.Icon(c, iconNext).Size(12, 12).TextColor(nextColor).Shrink(0)
		})
		if hasNext && nextBtn.Clicked() {
			if *cfg.open && cfg.reveal != nil {
				*cfg.reveal = true
			}
			cfg.onSeek(cfg.items[nextIdx].at)
		}
	})

	menuW := float32(280)
	if cfg.barW > 0 {
		menuW = min(menuW, max(200, cfg.barW-24))
	}
	a.barMenu(c, cfg.menuKey, pill, cfg.open, menuW, func() {
		ui.Row(c.Key(cfg.keyPrefix+"-chapters-head")).Padding(4, 4, 6, 8).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, tl("章节要点")).FontSize(12.5).FontWeight(boldWeight(700)).TextColor(white).SingleLine()
			ui.Text(c, tl(fmt.Sprintf("共 %d 章", len(cfg.items)))).FontSize(11.5).TextColor(vid.muted).SingleLine().Grow(1)
			closeBtn := ui.ButtonBase(c.Key(cfg.keyPrefix+"-chapters-close")).Size(24, 24).Radius(6).
				Center().FocusRing(false).Label(tl("关闭章节列表")).Tooltip(tl("关闭章节列表"))
			if closeBtn.Hovered() || closeBtn.FocusVisible() {
				closeBtn.Background(ui.RGBA(255, 255, 255, 0.12))
			}
			closeBtn.Children(func() {
				ui.Icon(c, iconClose).Size(13, 13).TextColor(onOff(closeBtn.Hovered(), white, vid.muted))
			})
			if closeBtn.Clicked() {
				*cfg.open = false
			}
		})
		ui.Box(c).FillWidth().Height(1).Background(ui.RGBA(255, 255, 255, 0.08)).Margin(0, 0, 4, 0)
		ui.Scroll(c.Key(cfg.listKey)).MaxHeight(288).Shrink(0).Gap(2).Children(func() {
			for i, ch := range cfg.items {
				active := i == activeIdx
				ts := cfg.clockFn(ch.at)
				title := strings.Join(strings.Fields(ch.title), " ")
				if title == "" {
					title = tl(fmt.Sprintf("第 %d 章", i+1))
				}
				row := ui.ButtonBase(c.Key(fmt.Sprintf("%s-ch:%d", cfg.keyPrefix, i))).
					Role(ui.RoleMenuItemRadio).Checked(active).Label(rawStr(ts+" · "+title)).
					MinHeight(32).Padding(6, 8).Gap(8).Radius(7).
					AlignItems(ui.Center).Justify(ui.Start).FocusRing(false)
				switch {
				case active:
					row.Background(vid.accent.Alpha(onOff(row.Hovered(), float32(0.22), 0.14)))
				case row.Hovered() || row.FocusVisible():
					row.Background(vid.press)
				}
				row.Children(func() {
					ui.Box(c).Size(5, 5).Radius(3).Background(onOff(active, vid.accent, ui.RGBA(255, 255, 255, 0.25))).Shrink(0)
					rawText(c, ts).FontSize(12).FontWeight(boldWeight(onOff(active, 700, 500))).FontFeatures(digitFeatures(c)).
						TextColor(onOff(active, vid.accent, vid.muted)).SingleLine().Shrink(0)
					rawText(c, title).FontSize(12.5).FontWeight(boldWeight(onOff(active, 600, 500))).
						TextColor(onOff(active, white, vid.text)).MaxLines(2).Grow(1).Shrink(1).MinWidth(0)
				})
				if active && cfg.reveal != nil && *cfg.reveal {
					row.ScrollIntoView()
					*cfg.reveal = false
				}
				if row.Clicked() {
					cfg.onSeek(ch.at)
				}
			}
		})
	})
}

func (a *app) toggleChaptersMenu() {
	a.chaptersOpen = !a.chaptersOpen
	if a.chaptersOpen {
		a.chaptersReveal = true
		a.qualityOpen, a.speedOpen, a.volumeOpen, a.dmSettingsOpen, a.subtitleOpen, a.scaleOpen = false, false, false, false, false, false
	}
}

// chaptersMenu draws the player-bar chapter split pill and its scrollable
// chapter list popover for Douyin videos that carry chapter_list metadata.
func (a *app) chaptersMenu(c *ui.Context, s *slot, at time.Duration, w float32) {
	if s == nil || s.v.Live != nil || s.v.IsAlbum() || len(s.v.Chapters) == 0 {
		return
	}
	pos := at
	if !a.dragging && s.seeking {
		pos = s.seekTarget
	}
	items := make([]chapterItem, len(s.v.Chapters))
	for i, ch := range s.v.Chapters {
		items[i] = chapterItem{at: ch.At, title: ch.Title}
	}
	a.drawChaptersControl(c, chapterMenuConfig{
		keyPrefix: "dy",
		btnKey:    "chapters",
		menuKey:   "chapters-menu",
		listKey:   "dy-chapters-list:" + s.v.ID,
		items:     items,
		at:        pos,
		barW:      w,
		clockFn:   clock,
		open:      &a.chaptersOpen,
		reveal:    &a.chaptersReveal,
		onToggle:  a.toggleChaptersMenu,
		onSeek:    func(target time.Duration) { a.seek(s, target) },
	})
}
