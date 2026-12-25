package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// browser_tabs_switcher.go owns the searchable All-Tabs Switcher popover
// (Cmd+Shift+A / '⌄') and the non-interactive Tab Hover Preview floating card.

func (a *app) openBrowserTabSwitcher() {
	if !a.browser.on {
		return
	}
	a.browser.switcherOpen = true
	a.browser.switcherQuery = ""
	a.browser.switcherFocus = true
	a.browser.hoverPreviewID = 0
	a.browser.hoverPreviewSince = time.Time{}
	a.browser.hoverPreviewRect = ui.Rect{}
	a.redraw()
}

func (a *app) closeBrowserTabSwitcher() {
	if !a.browser.switcherOpen {
		return
	}
	a.browser.switcherOpen = false
	a.browser.switcherQuery = ""
	a.browser.switcherFocus = false
	a.redraw()
}

func (a *app) toggleBrowserTabSwitcher() {
	if a.browser.switcherOpen {
		a.closeBrowserTabSwitcher()
	} else {
		a.openBrowserTabSwitcher()
	}
}

func (a *app) browserUpdateHoverPreview(c *ui.Context, hoveredID uint64, rect ui.Rect) {
	if hoveredID == 0 || a.browser.dragActive || a.browser.switcherOpen {
		a.browser.hoverPreviewID = 0
		a.browser.hoverPreviewSince = time.Time{}
		a.browser.hoverPreviewRect = ui.Rect{}
		return
	}
	now := c.Now()
	if a.browser.hoverPreviewID != hoveredID {
		a.browser.hoverPreviewID = hoveredID
		a.browser.hoverPreviewSince = now
	}
	if rect.W > 0 && rect.H > 0 {
		a.browser.hoverPreviewRect = rect
	}
	left := browserHoverPreviewDelay - now.Sub(a.browser.hoverPreviewSince)
	if left > 0 {
		c.After(left)
	}
}

func (a *app) browserTabMatchesQuery(t *browserTab, q string) bool {
	if t == nil {
		return false
	}
	if q == "" {
		return true
	}
	if strings.Contains(strings.ToLower(a.browserTabTitle(t)), q) {
		return true
	}
	if t.kind == browserTabMode {
		if strings.Contains(strings.ToLower(tl(a.modeTitle(t.mode))), q) ||
			strings.Contains(strings.ToLower(a.modeTitle(t.mode)), q) {
			return true
		}
	}
	if g := a.browserLookupGroup(t.groupID); g != nil {
		if strings.Contains(strings.ToLower(g.name), q) {
			return true
		}
	}
	return false
}

func (a *app) browserSwitcherRow(c *ui.Context, keyPrefix string, t *browserTab, showBadges bool) {
	if t == nil {
		return
	}
	active := t.id == a.browser.activeID
	playing := a.browserTabPlaying(t)
	title := a.browserTabTitle(t)
	g := a.browserLookupGroup(t.groupID)

	row := ui.Row(c.Key(fmt.Sprintf("%s-%d", keyPrefix, t.id))).FillWidth().Height(34).
		Padding(0, 6, 0, 8).Gap(6).Radius(8).AlignItems(ui.Center).
		Cursor(ui.CursorPointer)
	hovered := row.Hovered()
	switch {
	case active:
		row.Background(pal.accent.Alpha(0.12))
	case hovered:
		row.Background(pal.hover)
	default:
		row.Background(ui.Transparent)
	}

	row.Children(func() {
		act := ui.ButtonBase(c.Key(fmt.Sprintf("%s-act-%d", keyPrefix, t.id))).Row().
			Grow(1).Shrink(1).MinWidth(0).FillHeight().AlignItems(ui.Center).Gap(7).
			FocusRing(false).Label(rawStr(title))
		act.Children(func() {
			iconBox := ui.Box(c).Shrink(0)
			if t.sleeping {
				iconBox.Opacity(0.55)
			}
			iconBox.Children(func() {
				a.browserTabIcon(c, t, 15, active)
			})
			ui.Text(c, rawStr(title)).FontSize(12.5).
				FontWeight(boldWeight(onOff(active, 600, 500))).
				TextColor(onOff(t.sleeping, pal.faint, onOff(active, pal.strong, pal.text))).
				SingleLine().Grow(1).Shrink(1).MinWidth(0)

			if showBadges && g != nil {
				gc := browserGroupColor(g)
				gName := browserGroupDisplayName(g)
				ui.Row(c).Height(18).Padding(0, 6).Radius(999).Gap(4).AlignItems(ui.Center).Shrink(0).
					Background(gc.Alpha(0.16)).Children(func() {
					ui.Box(c).Size(6, 6).Radius(3).Background(gc).Shrink(0)
					ui.Text(c, rawStr(gName)).FontSize(10.5).FontWeight(boldWeight(600)).TextColor(gc).SingleLine()
				})
			}
			if showBadges && t.sleeping {
				ui.Row(c).Height(18).Padding(0, 5).Radius(999).Gap(3).AlignItems(ui.Center).Shrink(0).
					Background(pal.hover).Children(func() {
					ui.Icon(c, iconMoon).Size(10, 10).TextColor(pal.faint).Shrink(0)
					ui.Text(c, tl("休眠")).FontSize(10.5).TextColor(pal.faint).SingleLine()
				})
			}
		})
		if act.Clicked() {
			a.activateBrowserTab(t.id)
			a.closeBrowserTabSwitcher()
		}

		if playing || t.muted {
			muteLabel := onOff(t.muted, "取消静音标签页", "静音标签页")
			mb := ui.ButtonBase(c.Key(fmt.Sprintf("%s-mute-%d", keyPrefix, t.id))).Size(22, 22).Center().Radius(11).
				Shrink(0).FocusRing(false).Label(tl(muteLabel)).Tooltip(tl(muteLabel))
			if mb.Hovered() {
				mb.Background(pal.press)
			} else if playing && !t.muted {
				mb.Background(pal.accent.Alpha(0.12))
			}
			mb.Children(func() {
				ui.Icon(c, onOff(t.muted, iconMuted, iconVolume)).Size(13.5, 13.5).
					TextColor(onOff(t.muted, pal.muted, pal.accent))
			})
			if mb.Clicked() {
				a.toggleMuteBrowserTab(t.id)
			}
		}

		cb := ui.ButtonBase(c.Key(fmt.Sprintf("%s-close-%d", keyPrefix, t.id))).Size(22, 22).Center().Radius(11).
			Shrink(0).Disabled(t.pinned).FocusRing(false).Label(tl("关闭标签页")).Tooltip(tl("关闭标签页"))
		if cb.Hovered() && !t.pinned {
			cb.Background(pal.press)
		}
		cb.Children(func() {
			ui.Icon(c, iconClose).Size(13.5, 13.5).
				TextColor(onOff(t.pinned, pal.faint.Alpha(0.4), onOff(cb.Hovered(), pal.strong, pal.muted)))
		})
		if cb.Clicked() {
			a.closeBrowserTab(t.id)
		}
	})
}

func (a *app) browserTabSwitcherOverlay(c *ui.Context) {
	if !a.browser.on || !a.browser.switcherOpen {
		return
	}
	winW, _ := c.Size()
	const popW float32 = 360
	left := brandBarLeft()
	if winW > popW+16 && left+popW > winW-8 {
		left = max(8, winW-popW-8)
	}

	// Click-outside backdrop closes the popover cleanly.
	backdrop := ui.Box(c.Key("browser-switcher-backdrop")).Absolute().Fill().ZIndex(94)
	backdrop.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputPointerDown {
			a.closeBrowserTabSwitcher()
			return true
		}
		return false
	})

	panel := ui.Column(c.Key("browser-switcher-panel")).Absolute().
		Top(browserTopBarH(c)+6).Left(left).Width(popW).MaxHeight(460).ZIndex(95).
		Background(pal.popover).Radius(12).Border(1, pal.hairline).
		Shadow(0, 14, 34, -8, pal.cardShadow).Clip()

	if panel.OverlayShortcut(0, ui.KeyEscape) {
		a.closeBrowserTabSwitcher()
		return
	}

	q := strings.ToLower(strings.TrimSpace(a.browser.switcherQuery))
	tabsSnap := append([]*browserTab(nil), a.browser.tabs...)
	var playingTabs, matchingTabs []*browserTab
	for _, t := range tabsSnap {
		if t == nil {
			continue
		}
		if !a.browserTabMatchesQuery(t, q) {
			continue
		}
		matchingTabs = append(matchingTabs, t)
		if a.browserTabPlaying(t) || t.muted {
			playingTabs = append(playingTabs, t)
		}
	}

	panel.Children(func() {
		// Search header
		ui.Box(c.Key("browser-switcher-head")).FillWidth().Padding(10, 10, 8, 10).
			BorderWidth(0, 0, 1, 0).BorderColor(pal.hairline).Children(func() {
			focused := c.Focused(a.browser.switcherBox)
			ui.Row(c.Key("browser-switcher-search-row")).FillWidth().Height(34).
				Padding(0, 8, 0, 10).Gap(7).Radius(9).AlignItems(ui.Center).
				Background(onOff(focused, pal.searchFocus, pal.searchTint)).
				Border(1, onOff(focused, pal.focusBorder, pal.searchBorder)).Children(func() {
				ui.Icon(c, iconSearch).Size(14, 14).TextColor(onOff(focused, pal.accent, pal.faint)).Shrink(0)
				in := ui.TextInputBase(c.Key("browser-switcher-search"), &a.browser.switcherQuery).
					Bind(&a.browser.switcherBox).
					Grow(1).Shrink(1).MinWidth(0).FontSize(13).
					TextColor(pal.text).PlaceholderColor(pal.faint).
					Placeholder(tl("搜索已打开的标签页")).Label(tl("搜索已打开的标签页"))
				if a.browser.switcherFocus {
					a.browser.switcherFocus = false
					in.Focus()
				}
				if in.Submitted() && len(matchingTabs) > 0 {
					a.activateBrowserTab(matchingTabs[0].id)
					a.closeBrowserTabSwitcher()
				}
				if a.browser.switcherQuery != "" {
					if iconButton(c.Key("browser-switcher-clear"), iconClose, 12, pal.muted, "清空搜索").Tooltip(tl("清空搜索")).Clicked() {
						a.browser.switcherQuery = ""
						in.Focus()
					}
				}
			})
		})

		// Scrollable sections
		ui.Scroll(c.Key("browser-switcher-scroll")).Grow(1).Shrink(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c.Key("browser-switcher-body")).FillWidth().Padding(6, 8, 8, 8).Gap(8).Children(func() {
				if len(playingTabs) > 0 {
					ui.Column(c.Key("browser-switcher-playing")).FillWidth().Gap(2).Children(func() {
						ui.Text(c, tl("正在播放声音")).FontSize(11).FontWeight(boldWeight(600)).
							TextColor(pal.muted).Padding(2, 8, 4, 8)
						for _, t := range playingTabs {
							a.browserSwitcherRow(c, "bsw-play", t, false)
						}
					})
				}

				ui.Column(c.Key("browser-switcher-all")).FillWidth().Gap(2).Children(func() {
					ui.Text(c, tl("全部标签页")).FontSize(11).FontWeight(boldWeight(600)).
						TextColor(pal.muted).Padding(2, 8, 4, 8)
					if len(matchingTabs) == 0 {
						ui.Box(c).FillWidth().Padding(16, 8).Center().Children(func() {
							ui.Text(c, tl("未找到匹配的标签页")).FontSize(12.5).TextColor(pal.faint)
						})
					} else {
						for _, t := range matchingTabs {
							a.browserSwitcherRow(c, "bsw-all", t, true)
						}
					}
				})

				if q == "" && len(a.browser.closed) > 0 {
					lastClosed := a.browser.closed[len(a.browser.closed)-1]
					ui.Column(c.Key("browser-switcher-closed")).FillWidth().Gap(2).Children(func() {
						ui.Text(c, tl("最近关闭")).FontSize(11).FontWeight(boldWeight(600)).
							TextColor(pal.muted).Padding(2, 8, 4, 8)
						closedTitle := a.browserTabTitle(lastClosed)
						btn := ui.ButtonBase(c.Key("browser-switcher-reopen")).Row().FillWidth().Height(32).
							Padding(0, 8).Gap(7).Radius(8).AlignItems(ui.Center).
							FocusRing(false).Label(tl("恢复刚关闭的标签页"))
						if btn.Hovered() {
							btn.Background(pal.hover)
						}
						btn.Children(func() {
							a.browserTabIcon(c, lastClosed, 14, false)
							ui.Text(c, rawStr(closedTitle)).FontSize(12.5).TextColor(pal.text).
								SingleLine().Grow(1).Shrink(1).MinWidth(0)
							ui.Text(c, tl("恢复刚关闭的标签页")).FontSize(11).TextColor(pal.accent).SingleLine().Shrink(0)
						})
						if btn.Clicked() {
							a.reopenClosedBrowserTab()
							a.closeBrowserTabSwitcher()
						}
					})
				}
			})
		})

		// Bottom quick actions
		ui.Row(c.Key("browser-switcher-foot")).FillWidth().Wrap().Padding(8, 8).Gap(6).
			AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(pal.hairline).Children(func() {
			actionBtn := func(key string, icon *ui.SVG, label string, accent bool) bool {
				b := ui.ButtonBase(c.Key(key)).Row().Height(28).Padding(0, 8).Gap(5).Radius(7).
					AlignItems(ui.Center).FocusRing(false).Label(tl(label)).Tooltip(tl(label))
				if b.Hovered() {
					b.Background(pal.hover)
				}
				b.Children(func() {
					ui.Icon(c, icon).Size(13, 13).TextColor(onOff(accent, pal.accent, pal.muted)).Shrink(0)
					ui.Text(c, tl(label)).FontSize(11.5).FontWeight(500).
						TextColor(onOff(accent, pal.accent, pal.text)).SingleLine()
				})
				return b.Clicked()
			}
			if actionBtn("bsw-new-tab", iconPlus, "新建标签页", true) {
				a.closeBrowserTabSwitcher()
				a.openNewBrowserTab()
			}
			layoutLabel := onOff(a.browserLayout() == browserTabsSide, "切换顶部水平标签栏", "切换左侧竖向标签栏")
			layoutIcon := onOff(a.browserLayout() == browserTabsSide, iconBrowserTopbar, iconBrowserSidebar)
			if actionBtn("bsw-layout", layoutIcon, layoutLabel, false) {
				if a.browserLayout() == browserTabsSide {
					a.setBrowserTabLayout(browserTabsTop)
				} else {
					a.setBrowserTabLayout(browserTabsSide)
				}
				a.closeBrowserTabSwitcher()
			}
			if actionBtn("bsw-exit", iconBrowserExit, "退出标签页模式", false) {
				a.closeBrowserTabSwitcher()
				a.setBrowserMode(false)
			}
		})
	})
}

func (a *app) browserTabHoverPreviewOverlay(c *ui.Context) {
	if !a.browser.on || a.browser.switcherOpen || a.browser.dragActive || a.browser.hoverPreviewID == 0 {
		return
	}
	if a.browser.hoverPreviewSince.IsZero() || c.Now().Sub(a.browser.hoverPreviewSince) < browserHoverPreviewDelay {
		return
	}
	t := a.browserTabByID(a.browser.hoverPreviewID)
	if t == nil {
		return
	}
	info := a.browserTabPreview(t)
	title := strings.TrimSpace(info.title)
	if title == "" {
		title = a.browserTabTitle(t)
	}
	platform := strings.TrimSpace(info.platform)
	if platform == "" {
		if t.kind == browserTabMode {
			platform = tl(a.modeTitle(t.mode))
		} else {
			platform = tl("新标签页")
		}
	}

	statusKey := strings.TrimSpace(info.status)
	if statusKey == "" {
		switch {
		case info.sleeping || t.sleeping:
			statusKey = "已休眠"
		case info.muted || t.muted:
			statusKey = "已静音"
		case info.playing || a.browserTabPlaying(t):
			statusKey = "播放中"
		default:
			statusKey = "暂停"
		}
	}
	statusText := tl(statusKey)
	statusAccent := statusKey == "播放中"

	const cardW float32 = 260
	winW, winH := c.Size()
	anchor := a.browser.hoverPreviewRect

	var left, top float32
	if a.browserLayout() == browserTabsSide {
		left = browserSideBarWidth + 8
		top = anchor.Y
		if top < 8 {
			top = 8
		}
		if winH > 200 && top > winH-190 {
			top = max(8, winH-190)
		}
	} else {
		left = anchor.X
		top = browserTopBarH(c) + 6
	}
	if left < 8 {
		left = 8
	}
	if winW > cardW+16 && left+cardW > winW-8 {
		left = max(8, winW-cardW-8)
	}

	card := ui.Column(c.Key("browser-hover-preview")).Absolute().
		Top(top).Left(left).Width(cardW).ZIndex(90).
		HitTest(func(float32, float32, ui.Rect) bool { return false }).
		Background(pal.popover).Radius(12).Border(1, pal.hairline).
		Shadow(0, 10, 28, -8, pal.cardShadow).Clip()

	card.Children(func() {
		if info.coverImg != nil && info.coverURL != "" {
			if bmp := info.coverImg.get(info.coverURL); bmp != nil {
				ui.Image(c, bmp).FillWidth().Height(132).Fit(ui.Cover)
			}
		}

		ui.Column(c.Key("browser-hover-preview-body")).FillWidth().Padding(10, 12).Gap(6).Children(func() {
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				a.browserTabIcon(c, t, 14, true)
				ui.Text(c, rawStr(platform)).FontSize(11.5).FontWeight(boldWeight(600)).
					TextColor(pal.muted).SingleLine().Grow(1).Shrink(1).MinWidth(0)
				ui.Box(c).Padding(2, 7).Radius(999).Shrink(0).
					Background(onOff(statusAccent, pal.accent.Alpha(0.16), pal.hover)).Children(func() {
					ui.Text(c, rawStr(statusText)).FontSize(10.5).FontWeight(boldWeight(600)).
						TextColor(onOff(statusAccent, pal.accent, pal.muted)).SingleLine()
				})
			})

			ui.Text(c, rawStr(title)).FontSize(13).FontWeight(boldWeight(600)).
				TextColor(pal.strong).MaxLines(2)

			if info.hasProg && info.dur > 0 {
				ratio := float32(info.at) / float32(info.dur)
				if ratio < 0 {
					ratio = 0
				} else if ratio > 1 {
					ratio = 1
				}
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					ui.Box(c).FillWidth().Height(4).Radius(2).Background(pal.hover).Clip().Children(func() {
						ui.Box(c).FillHeight().WidthPercent(ratio * 100).Radius(2).Background(pal.accent)
					})
					ui.Text(c, rawStr(clock(info.at)+" / "+clock(info.dur))).
						FontSize(11).TextColor(pal.faint).SingleLine()
				})
			}
		})
	})
}
