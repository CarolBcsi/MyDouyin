package app

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// browser_tabs_chrome.go owns the top horizontal browser tab bar, the left
// vertical Arc-style collapsible and auto-hiding tab sidebar, window keyboard
// shortcuts, the top-right Browser Mode toggle button, tab groups UI,
// drag-to-reorder & tear-out detection, and layout insets.

var (
	iconBrowserTabs     = strokeIcon(`<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 9h18"/><path d="M9 4v5"/><path d="M15 4v5"/>`)
	iconBrowserSidebar  = strokeIcon(`<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M9 4v16"/><path d="M5.5 8.5h1.5"/><path d="M5.5 12h1.5"/>`)
	iconBrowserTopbar   = strokeIcon(`<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 9h18"/><path d="M8 4v5"/>`)
	iconBrowserCollapse = strokeIcon(`<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M9 4v16"/><path d="m16 9-3 3 3 3"/>`)
	iconBrowserExpand   = strokeIcon(`<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M9 4v16"/><path d="m13 9 3 3-3 3"/>`)
	iconBrowserExit     = strokeIcon(`<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 9h18"/><path d="m10 12.5 4 4"/><path d="m14 12.5-4 4"/>`)
	iconBrowserGo       = strokeIcon(`<path d="M5 12h14"/><path d="m13 6 6 6-6 6"/>`)
)

func (a *app) browserChromeAutoHidden() bool {
	if !a.browser.on {
		return true
	}
	if a.browserActiveIsNewTab() {
		return false
	}
	full := a.winFS
	if a.win != nil && a.win.IsFullScreen() {
		full = true
	}
	// Not 清屏 (#1374): it takes the captions and bullet comments off the video
	// alone, and stays on across pages and launches.
	return full || a.theater
}

func (a *app) toggleBrowserSideCollapsed() {
	a.browser.sideCollapsed = !a.browser.sideCollapsed
	if !a.browser.sideCollapsed {
		a.browser.sidePeek = false
	}
	a.saveSettings()
	a.redraw()
}

func (a *app) browserTopBarVisible(_ *ui.Context) bool {
	return a.browser.on && a.browserLayout() == browserTabsTop && !a.browserChromeAutoHidden()
}

func (a *app) browserSideBarDocked(_ *ui.Context) bool {
	return a.browser.on && a.browserLayout() == browserTabsSide &&
		!a.browser.sideCollapsed && !a.browserChromeAutoHidden()
}

func (a *app) browserChromeInset(c *ui.Context) (w, h float32) {
	if !a.browser.on {
		return 0, 0
	}
	if a.browserTopBarVisible(c) {
		return 0, browserTopBarH(c)
	}
	if a.browserSideBarDocked(c) {
		return browserSideBarWidth, 0
	}
	return 0, 0
}

// browserTopBarH is the top tab strip's height. Where the window's own
// buttons sit at its top-right (Windows, Linux), the strip is never lower
// than the title bar they fill, so tabs, its buttons and theirs share one
// center line and theirs end where the strip does (#1159);
// syncTitleBarHeight brings that bar down to the strip's 42.
func browserTopBarH(c *ui.Context) float32 {
	if bar := c.TitleBar(); bar.Right > 0 && bar.Height > browserTopBarHeight {
		return bar.Height
	}
	return browserTopBarHeight
}

// syncTitleBarHeight fits the window's own buttons (Windows, Linux) to the
// bar they sit in: the top tab strip while tabs run along the top, as low as
// on macOS, and the top bar otherwise. The window takes DIPs, which zoom
// scales the view's units by.
func (a *app) syncTitleBarHeight(zoom float32) {
	h := topBarHeight
	if a.browser.on && a.browserLayout() == browserTabsTop {
		h = int(browserTopBarHeight*zoom + 0.5)
	}
	if a.titleBarH == h {
		return
	}
	a.titleBarH = h
	if a.win != nil {
		a.win.SetTitleBarHeight(h)
	}
}

func (a *app) browserAbsorbsWindowCaption(c *ui.Context) bool {
	return a.browserTopBarVisible(c)
}

func (a *app) browserTopRightButton(c *ui.Context) {
	active := a.browser.on
	label := onOff(active, "退出标签页模式", "开启标签页模式")
	btn := iconButton(c.Key("browser-mode-toggle"), iconBrowserTabs, 16, onOff(active, pal.accent, pal.muted), label).
		Tooltip(tl(label))
	btn.ContextMenu(func(m *ui.Menu) {
		if m.Item(tl(label)).Chosen() {
			a.toggleBrowserMode()
		}
		m.Separator()
		if m.Item(tl("顶部水平标签栏")).Radio(a.browserLayout() == browserTabsTop).Chosen() {
			a.setBrowserTabLayout(browserTabsTop)
			if !a.browser.on {
				a.setBrowserMode(true)
			}
		}
		if m.Item(tl("左侧竖向标签栏")).Radio(a.browserLayout() == browserTabsSide).Chosen() {
			a.setBrowserTabLayout(browserTabsSide)
			if !a.browser.on {
				a.setBrowserMode(true)
			}
		}
		if active {
			m.Separator()
			if m.Item(tl("新建标签页")).Shortcut(ui.Cmd, ui.KeyT).Chosen() {
				a.openNewBrowserTab()
			}
			if a.browserLayout() == browserTabsSide {
				if m.Item(tl(onOff(a.browser.sideCollapsed, "展开侧边标签栏", "收起侧边标签栏"))).Shortcut(ui.Cmd, ui.KeyBackslash).Chosen() {
					a.toggleBrowserSideCollapsed()
				}
			}
		}
	})
	if btn.Clicked() {
		a.toggleBrowserMode()
	}
}

func (a *app) browserFocusOrOpenOmnibox(c *ui.Context) {
	if cur := a.browserActiveTab(); cur != nil && cur.kind == browserTabNew {
		cur.focusOmni = true
		c.Resolve(cur.omniboxBox).Focus()
		a.redraw()
		return
	}
	a.openNewBrowserTab()
}

// browserActionKeys runs fn on a press of id's keys, on the window. A key
// without Ctrl, Alt or ⌘ waits while text is typed (#1209).
func (a *app) browserActionKeys(c *ui.Context, id keyActionID, typing bool, fn func()) {
	for _, k := range a.bound(id).combos {
		if typing && k.mods&(ui.Ctrl|ui.Alt|ui.Super) == 0 {
			continue
		}
		c.OnWindowShortcut(k.mods, k.key, func() {
			if !c.ShortcutRepeated() {
				fn()
			}
		})
	}
}

func (a *app) browserWindowKeys(c *ui.Context, modalOpen, textFocused bool) {
	a.browserActionKeys(c, actBrowserMode, textFocused, a.toggleBrowserMode)
	if !a.browser.on || modalOpen || a.browser.groupRenameID != 0 {
		return
	}
	a.browserActionKeys(c, actBrowserNewTab, textFocused, func() { a.openNewBrowserTab() })
	a.browserActionKeys(c, actBrowserCloseTab, textFocused, func() { a.browserHandleCloseShortcut(a.win) })
	a.browserActionKeys(c, actBrowserReopenTab, textFocused, func() { a.reopenClosedBrowserTab() })
	a.browserActionKeys(c, actBrowserSwitcher, textFocused, a.toggleBrowserTabSwitcher)
	a.browserActionKeys(c, actBrowserOmnibox, textFocused, func() { a.browserFocusOrOpenOmnibox(c) })
	a.browserActionKeys(c, actBrowserSidebar, textFocused, func() {
		if a.browserLayout() == browserTabsSide {
			a.toggleBrowserSideCollapsed()
		}
	})
	inputFocused := textFocused || c.Focused(a.browser.switcherBox) || c.Focused(a.browser.groupRenameBox)
	if !inputFocused {
		c.OnWindowShortcut(ui.Cmd, ui.KeyBracketLeft, func() {
			if !c.ShortcutRepeated() {
				a.browserTabGoBack()
			}
		})
		c.OnWindowShortcut(ui.Cmd, ui.KeyBracketRight, func() {
			if !c.ShortcutRepeated() {
				a.browserTabGoForward()
			}
		})
		if a.sideNavigationEnabled() {
			c.OnWindowShortcut(0, ui.KeyForward, func() {
				if !c.ShortcutRepeated() {
					a.browserTabGoForward()
				}
			})
		}
		a.browserActionKeys(c, actBrowserReload, false, func() { a.browserReloadActiveTab() })
	}
}

func (a *app) browserTabKeys(c *ui.Context, textFocused bool) {
	if !a.browser.on || a.browser.groupRenameID != 0 {
		return
	}
	for idx := range 9 {
		i := idx
		c.OnShortcut(ui.Cmd, ui.Key1+ui.Key(i), func() {
			if !c.ShortcutRepeated() {
				a.jumpBrowserTabIndex(i)
			}
		})
	}
	if !textFocused && !c.Focused(a.browser.switcherBox) && !c.Focused(a.browser.groupRenameBox) {
		c.OnShortcut(ui.Cmd, ui.KeyBracketLeft, func() {
			if !c.ShortcutRepeated() {
				a.browserTabGoBack()
			}
		})
		c.OnShortcut(ui.Cmd, ui.KeyBracketRight, func() {
			if !c.ShortcutRepeated() {
				a.browserTabGoForward()
			}
		})
		if a.sideNavigationEnabled() {
			c.OnShortcut(0, ui.KeyForward, func() {
				if !c.ShortcutRepeated() {
					a.browserTabGoForward()
				}
			})
		}
	}
}

func browserSideExpandTop() float32 {
	return onOff(runtime.GOOS == "darwin", float32(44), 62)
}

func (a *app) browserUpdateEdgePeek(c *ui.Context, px, py float32, over, canTopPeek, canSidePeek, showSideExpand bool) {
	now := c.Now()
	linger := func(at *time.Time) bool {
		if at.IsZero() {
			*at = now
		}
		left := browserEdgePeekLinger - now.Sub(*at)
		if left > 0 {
			c.After(left)
			return true
		}
		return false
	}

	if !canTopPeek {
		a.browser.topPeek = false
		a.browser.topPeekAt = time.Time{}
	} else {
		switch {
		case over && py >= 0 && py < browserEdgePeekZone:
			a.browser.topPeek = true
			a.browser.topPeekAt = time.Time{}
		case a.browser.topPeek && over && py >= 0 && py <= browserTopBarH(c)+8:
			a.browser.topPeekAt = time.Time{}
		case a.browser.topPeek:
			if !linger(&a.browser.topPeekAt) {
				a.browser.topPeek = false
				a.browser.topPeekAt = time.Time{}
			}
		}
	}

	if !canSidePeek {
		a.browser.sidePeek = false
		a.browser.sidePeekAt = time.Time{}
	} else {
		expandTop := browserSideExpandTop()
		overExpandBtn := showSideExpand && px >= 0 && px <= 54 && py >= expandTop-6 && py <= expandTop+38
		switch {
		case over && px >= 0 && px < browserEdgePeekZone && !overExpandBtn:
			a.browser.sidePeek = true
			a.browser.sidePeekAt = time.Time{}
		case a.browser.sidePeek && over && px >= 0 && px <= browserSideBarWidth+8:
			a.browser.sidePeekAt = time.Time{}
		case a.browser.sidePeek:
			if !linger(&a.browser.sidePeekAt) {
				a.browser.sidePeek = false
				a.browser.sidePeekAt = time.Time{}
			}
		}
	}
}

func (a *app) browserWrapContent(c *ui.Context, inner func()) {
	a.browser.panelTabsActive = false
	if !a.browser.on {
		inner()
		return
	}
	if len(a.browser.tabs) == 0 {
		a.browserBootstrapInitialTab()
	}

	topDocked := a.browserTopBarVisible(c)
	sideDocked := a.browserSideBarDocked(c)
	layout := a.browserLayout()
	canTopPeek := layout == browserTabsTop && !topDocked
	canSidePeek := layout == browserTabsSide && !sideDocked
	showSideExpand := canSidePeek && a.browser.sideCollapsed && !a.browserChromeAutoHidden()

	shell := ui.Box(c.Key("browser-shell")).Fill()
	px, py, over := shell.PointerPosition()
	a.browserUpdateEdgePeek(c, px, py, over, canTopPeek, canSidePeek, showSideExpand)

	shell.Children(func() {
		switch {
		case topDocked:
			ui.Column(c.Key("browser-shell-top")).Fill().Children(func() {
				a.browserTopTabBar(c, false)
				stageKey := fmt.Sprintf("browser-stage-%d", a.browser.activeID)
				ui.Box(c.Key(stageKey)).Grow(1).MinWidth(0).MinHeight(0).Clip().Children(inner)
			})
		case sideDocked:
			ui.Row(c.Key("browser-shell-side")).Fill().AlignItems(ui.Stretch).Children(func() {
				a.browserSideTabBar(c, false)
				stageKey := fmt.Sprintf("browser-stage-%d", a.browser.activeID)
				ui.Box(c.Key(stageKey)).Grow(1).MinWidth(0).MinHeight(0).Clip().Children(inner)
			})
		default:
			stageKey := fmt.Sprintf("browser-stage-%d", a.browser.activeID)
			ui.Box(c.Key(stageKey)).Fill().Clip().Children(inner)
		}

		if showSideExpand && !a.browser.sidePeek {
			expandBtn := ui.ButtonBase(c.Key("browser-side-expand")).Absolute().
				Top(browserSideExpandTop()).Left(16).Size(32, 32).Radius(10).Center().ZIndex(84).
				FocusRing(false).Label(tl("展开侧边标签栏")).Tooltip(tl("展开侧边标签栏")).
				Border(1, pal.hairline).Shadow(0, 4, 14, -4, pal.cardShadow)
			expandBtn.Background(onOff(expandBtn.Hovered(), pal.pillHoverBg, pal.popover))
			expandBtn.Children(func() {
				ui.Icon(c, iconBrowserExpand).Size(15, 15).TextColor(onOff(expandBtn.Hovered(), pal.accent, pal.strong))
			})
			if expandBtn.Clicked() {
				a.toggleBrowserSideCollapsed()
			}
		}

		if canTopPeek && a.browser.topPeek {
			ui.Box(c.Key("browser-top-peek")).Absolute().Top(0).Left(0).Right(0).ZIndex(85).
				Shadow(0, 8, 24, -6, pal.cardShadow).Children(func() {
				a.browserTopTabBar(c, true)
			})
		}
		if canSidePeek && a.browser.sidePeek {
			ui.Box(c.Key("browser-side-peek")).Absolute().Top(0).Bottom(0).Left(0).ZIndex(85).
				Shadow(8, 0, 28, -6, pal.cardShadow).Children(func() {
				a.browserSideTabBar(c, true)
			})
		}

		a.browserDropMark(c)
		a.browserTabHoverPreviewOverlay(c)
		a.browserTabSwitcherOverlay(c)
		a.browserQuickPanelOverlay(c)
		a.browserGroupRenameOverlay(c)
	})

	if a.browser.on && len(a.browser.tabs) > 1 && !a.browser.switcherOpen && a.browser.groupRenameID == 0 && !a.settingsOpen {
		// Here, after the content, where a side panel has said whether it
		// shows its tabs: a key they share is theirs then (#1171).
		for id, d := range map[keyActionID]int{actBrowserNextTab: 1, actBrowserPrevTab: -1} {
			for _, k := range a.bound(id).combos {
				if a.browser.panelTabsActive && (a.panelTabShortcutBound(actPanelTabNext, k.mods, k.key) || a.panelTabShortcutBound(actPanelTabPrev, k.mods, k.key)) ||
					k.mods&(ui.Ctrl|ui.Alt|ui.Super) == 0 && c.FocusTakesText() {
					continue
				}
				c.OnWindowShortcut(k.mods, k.key, func() {
					if !c.ShortcutRepeated() {
						a.cycleBrowserTab(d)
					}
				})
			}
		}
	}
}

func (a *app) browserTabIcon(c *ui.Context, t *browserTab, size float32, active bool) {
	if t != nil && t.kind == browserTabMode {
		if bmp := a.modeLogo(t.mode); bmp != nil {
			ui.Image(c, bmp).Size(size, size).Radius(4).Fit(ui.Contain).Shrink(0)
			return
		}
	}
	ui.Icon(c, iconCompass).Size(size, size).TextColor(onOff(active, pal.accent, pal.muted)).Shrink(0)
}

func (a *app) browserTabIndex(id uint64) int {
	for i, tab := range a.browser.tabs {
		if tab != nil && tab.id == id {
			return i
		}
	}
	return -1
}

func (a *app) browserLookupGroup(id uint64) *browserTabGroup {
	if id == 0 {
		return nil
	}
	if g := a.browserGroupByID(id); g != nil {
		return g
	}
	for _, g := range a.browser.groups {
		if g != nil && g.id == id {
			return g
		}
	}
	return nil
}

func browserGroupColor(g *browserTabGroup) ui.Color {
	hex := browserGroupColorPresets[0].hex
	if g != nil && strings.TrimSpace(g.colorHex) != "" {
		hex = strings.TrimSpace(g.colorHex)
	}
	return ui.Hex(hex)
}

func browserGroupDisplayName(g *browserTabGroup) string {
	if g != nil {
		if name := strings.TrimSpace(g.name); name != "" {
			return name
		}
	}
	return tl("分组")
}

func (a *app) browserToggleGroupCollapsed(g *browserTabGroup) {
	if g == nil {
		return
	}
	was := g.collapsed
	a.toggleBrowserTabGroupCollapsed(g.id)
	if g.collapsed == was {
		g.collapsed = !was
		a.redraw()
	}
}

func (a *app) openBrowserGroupRename(groupID uint64) {
	if !a.browser.on {
		return
	}
	g := a.browserLookupGroup(groupID)
	if g == nil {
		return
	}
	a.browser.groupRenameID = g.id
	a.browser.groupRenameText = g.name
	a.browser.groupRenameFocus = true
	a.browser.switcherOpen = false
	a.browser.switcherQuery = ""
	a.browser.switcherFocus = false
	a.browser.hoverPreviewID = 0
	a.browser.hoverPreviewSince = time.Time{}
	a.browser.hoverPreviewRect = ui.Rect{}
	a.redraw()
}

func (a *app) closeBrowserGroupRename() {
	if a.browser.groupRenameID == 0 {
		return
	}
	a.browser.groupRenameID = 0
	a.browser.groupRenameText = ""
	a.browser.groupRenameFocus = false
	a.redraw()
}

func (a *app) submitBrowserGroupRename() {
	if a.browser.groupRenameID == 0 {
		return
	}
	id := a.browser.groupRenameID
	name := strings.TrimSpace(a.browser.groupRenameText)
	if name != "" {
		a.renameBrowserTabGroup(id, name)
	}
	a.closeBrowserGroupRename()
}

func (a *app) browserGroupRenameOverlay(c *ui.Context) {
	if !a.browser.on || a.browser.groupRenameID == 0 {
		return
	}
	g := a.browserLookupGroup(a.browser.groupRenameID)
	if g == nil {
		a.closeBrowserGroupRename()
		return
	}
	winW, _ := c.Size()
	const popW float32 = 300
	left := max(float32(8), (winW-popW)/2)

	backdrop := ui.Box(c.Key("browser-group-rename-backdrop")).Absolute().Fill().ZIndex(95)
	backdrop.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputPointerDown {
			a.closeBrowserGroupRename()
			return true
		}
		return false
	})

	panel := ui.Column(c.Key("browser-group-rename-panel")).Absolute().
		Top(browserTopBarH(c)+24).Left(left).Width(popW).ZIndex(96).
		Padding(14, 14).Gap(12).
		Background(pal.popover).Radius(12).Border(1, pal.hairline).
		Shadow(0, 14, 34, -8, pal.cardShadow)

	if panel.OverlayShortcut(0, ui.KeyEscape) {
		a.closeBrowserGroupRename()
		return
	}

	panel.Children(func() {
		ui.Text(c, tl("重命名标签分组")).FontSize(13.5).FontWeight(boldWeight(600)).TextColor(pal.strong).SingleLine()

		focused := c.Focused(a.browser.groupRenameBox)
		ui.Row(c.Key("browser-group-rename-input-row")).FillWidth().Height(34).
			Padding(0, 10).Radius(9).AlignItems(ui.Center).
			Background(onOff(focused, pal.searchFocus, pal.searchTint)).
			Border(1, onOff(focused, pal.focusBorder, pal.searchBorder)).Children(func() {
			in := ui.TextInputBase(c.Key("browser-group-rename-input"), &a.browser.groupRenameText).
				Bind(&a.browser.groupRenameBox).
				Grow(1).Shrink(1).MinWidth(0).FontSize(13).
				TextColor(pal.text).PlaceholderColor(pal.faint).
				Placeholder(tl("输入分组名称")).Label(tl("输入分组名称"))
			if a.browser.groupRenameFocus {
				a.browser.groupRenameFocus = false
				in.Focus()
			}
			if in.Submitted() {
				a.submitBrowserGroupRename()
			}
		})

		ui.Row(c.Key("browser-group-rename-colors")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			for _, preset := range browserGroupColorPresets {
				p := preset
				dotColor := ui.Hex(p.hex)
				selected := strings.EqualFold(strings.TrimSpace(g.colorHex), p.hex)
				sw := ui.ButtonBase(c.Key("browser-group-color-"+p.hex)).Size(26, 26).Radius(13).Center().
					FocusRing(false).Label(tl(p.label)).Tooltip(tl(p.label))
				if selected {
					sw.Border(2, dotColor)
				} else if sw.Hovered() {
					sw.Background(pal.hover)
				}
				sw.Children(func() {
					ui.Box(c).Size(16, 16).Radius(8).Background(dotColor)
				})
				if sw.Clicked() {
					a.recolorBrowserTabGroup(g.id, p.hex)
				}
			}
		})

		ui.Row(c.Key("browser-group-rename-actions")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Grow(1)
			cancelBtn := ui.ButtonBase(c.Key("browser-group-rename-cancel")).Height(30).
				Padding(0, 12).Radius(8).Center().FocusRing(false).
				Label(tl("取消")).Border(1, pal.hairline)
			cancelBtn.Background(onOff(cancelBtn.Hovered(), pal.hover, ui.Transparent))
			cancelBtn.Children(func() {
				ui.Text(c, tl("取消")).FontSize(12.5).FontWeight(500).TextColor(pal.text).SingleLine()
			})
			if cancelBtn.Clicked() {
				a.closeBrowserGroupRename()
			}

			canSave := strings.TrimSpace(a.browser.groupRenameText) != ""
			saveBtn := ui.ButtonBase(c.Key("browser-group-rename-save")).Height(30).
				Padding(0, 14).Radius(8).Center().FocusRing(false).
				Disabled(!canSave).Label(tl("保存")).
				Background(onOff(canSave, pal.accent, pal.hover))
			saveBtn.Children(func() {
				ui.Text(c, tl("保存")).FontSize(12.5).FontWeight(boldWeight(600)).
					TextColor(onOff(canSave, white, pal.faint)).SingleLine()
			})
			if saveBtn.Clicked() {
				a.submitBrowserGroupRename()
			}
		})
	})
}

func (a *app) browserGroupContextMenu(m *ui.Menu, g *browserTabGroup) {
	if g == nil {
		return
	}
	if m.Item(tl(onOff(g.collapsed, "展开分组", "折叠分组"))).Chosen() {
		a.browserToggleGroupCollapsed(g)
	}
	if m.Item(tl("重命名分组…")).Chosen() {
		a.openBrowserGroupRename(g.id)
	}
	m.Separator()
	for _, preset := range browserGroupColorPresets {
		p := preset
		if m.Item(tl(p.label)).Radio(strings.EqualFold(g.colorHex, p.hex)).Chosen() {
			a.recolorBrowserTabGroup(g.id, p.hex)
		}
	}
	m.Separator()
	if m.Item(tl("静音分组内标签")).Chosen() {
		a.muteBrowserTabGroup(g.id, true)
	}
	if m.Item(tl("取消静音分组")).Chosen() {
		a.muteBrowserTabGroup(g.id, false)
	}
	m.Separator()
	if m.Item(tl("解散分组")).Chosen() {
		a.ungroupBrowserTabGroup(g.id)
	}
	if m.Item(tl("关闭分组")).Chosen() {
		a.closeBrowserTabGroup(g.id)
	}
}

func (a *app) browserTabTooltip(t *browserTab, title string) string {
	if t != nil && t.sleeping {
		return title + " (" + tl("休眠") + ")"
	}
	return title
}

func browserTabMuteTooltip(t *browserTab) string {
	if t != nil && t.muted {
		return tl("取消静音标签页")
	}
	if scale := browserTabVolumeScale(t); scale < 0.999 {
		return fmt.Sprintf("%s (%d%%)", tl("静音标签页"), int(math.Round(scale*100)))
	}
	return tl("静音标签页")
}

func (a *app) browserTabContextMenu(m *ui.Menu, t *browserTab) {
	if t == nil {
		return
	}
	idx := a.browserTabIndex(t.id)
	if idx < 0 {
		return
	}
	if m.Item(tl("新建标签页")).Shortcut(ui.Cmd, ui.KeyT).Chosen() {
		a.openNewBrowserTab()
	}
	if m.Item(tl("复制标签页")).Chosen() {
		a.duplicateBrowserTab(t.id)
	}
	m.Separator()
	if m.Item(tl(onOff(t.pinned, "取消固定标签页", "固定标签页"))).Chosen() {
		a.togglePinBrowserTab(t.id)
	}
	if m.Item(tl(onOff(t.muted, "取消静音标签页", "静音标签页"))).Chosen() {
		a.toggleMuteBrowserTab(t.id)
	}
	if m.Item(tl("静音其他标签页")).Disabled(len(a.browser.tabs) <= 1).Chosen() {
		a.muteOtherBrowserTabs(t.id)
	}
	if t.kind == browserTabMode {
		curScale := browserTabVolumeScale(t)
		m.Submenu(tl("标签页音量"), func(sub *ui.Menu) {
			for _, preset := range browserTabVolumePresets {
				p := preset
				if sub.Item(rawStr(p.label)).Radio(!t.muted && math.Abs(curScale-p.scale) < 0.05).Chosen() {
					a.setBrowserTabVolumeScale(t.id, p.scale)
				}
			}
		})
	}
	sleepDisabled := t.id == a.browser.activeID || t.kind == browserTabNew
	if t.sleeping {
		if m.Item(tl("唤醒标签页")).Disabled(t.kind == browserTabNew).Chosen() {
			a.wakeBrowserTab(t.id)
		}
	} else {
		if m.Item(tl("休眠此标签页")).Disabled(sleepDisabled).Chosen() {
			a.sleepBrowserTab(t.id)
		}
	}
	if m.Item(tl("禁止自动休眠此标签页")).Checked(t.noAutoSleep).Disabled(t.kind == browserTabNew).Chosen() {
		t.noAutoSleep = !t.noAutoSleep
		a.saveSettings()
	}
	if m.Item(tl("移到独立窗口")).Disabled(len(a.browser.tabs) < 2).Chosen() {
		a.detachBrowserTabToWindow(t.id)
	}
	a.mergeWindowMenu(m, t)
	m.Separator()
	if t.groupID == 0 {
		if m.Item(tl("新建标签分组")).Chosen() {
			a.createBrowserTabGroup("", "", t.id)
		}
		for _, grp := range a.browser.groups {
			if grp == nil {
				continue
			}
			g := grp
			if m.Item(tl("加入分组：" + browserGroupDisplayName(g))).Chosen() {
				a.setBrowserTabGroup(t.id, g.id)
			}
		}
	} else {
		if m.Item(tl("移出标签分组")).Chosen() {
			a.setBrowserTabGroup(t.id, 0)
		}
	}
	m.Separator()
	canMoveLeft := idx > 0 && idx < len(a.browser.tabs) && a.browser.tabs[idx-1] != nil && a.browser.tabs[idx-1].pinned == t.pinned
	canMoveRight := idx >= 0 && idx+1 < len(a.browser.tabs) && a.browser.tabs[idx+1] != nil && a.browser.tabs[idx+1].pinned == t.pinned
	if m.Item(tl("向左移动")).Disabled(!canMoveLeft).Chosen() {
		a.moveBrowserTab(idx, idx-1)
	}
	if m.Item(tl("向右移动")).Disabled(!canMoveRight).Chosen() {
		a.moveBrowserTab(idx, idx+1)
	}
	m.Separator()
	if m.Item(tl("关闭标签页")).Disabled(t.pinned).Shortcut(ui.Cmd, ui.KeyW).Chosen() {
		a.closeBrowserTab(t.id)
	}
	hasOther, hasRight := false, false
	seen := false
	for _, other := range a.browser.tabs {
		if other == nil {
			continue
		}
		if other.id == t.id {
			seen = true
			continue
		}
		if !other.pinned {
			hasOther = true
			if seen {
				hasRight = true
			}
		}
	}
	if m.Item(tl("关闭其他标签页")).Disabled(!hasOther).Chosen() {
		a.closeOtherBrowserTabs(t.id)
	}
	if m.Item(tl("关闭右侧标签页")).Disabled(!hasRight).Chosen() {
		a.closeBrowserTabsToRight(t.id)
	}
	if m.Item(tl("恢复刚关闭的标签页")).Disabled(len(a.browser.closed) == 0).Shortcut(ui.Cmd|ui.Shift, ui.KeyT).Chosen() {
		a.reopenClosedBrowserTab()
	}
}

func (a *app) browserMiddleCloseHandler(tabID uint64) func(ui.InputEvent) bool {
	return func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputPointerDown && ev.Button == 2 {
			a.autoScroll.stop()
			a.closeBrowserTab(tabID)
			return true
		}
		return false
	}
}

func (a *app) browserRecordTabBounds(tabID uint64, r ui.Rect) {
	if tabID == 0 || r.W <= 0 || r.H <= 0 {
		return
	}
	if a.browser.dragBounds == nil {
		a.browser.dragBounds = map[uint64]ui.Rect{}
	}
	a.browser.dragBounds[tabID] = r
}

func (a *app) browserDragReorder(tabID uint64, cur float32, vertical bool) {
	if len(a.browser.dragBounds) == 0 {
		return
	}
	for range len(a.browser.tabs) {
		fromIdx := a.browserTabIndex(tabID)
		if fromIdx < 0 {
			return
		}
		tab := a.browser.tabs[fromIdx]
		if tab == nil {
			return
		}
		moved := false
		// Check moving forward (right in top bar, down in sidebar).
		for i := fromIdx + 1; i < len(a.browser.tabs); i++ {
			other := a.browser.tabs[i]
			if other == nil || other.pinned != tab.pinned {
				break
			}
			r, ok := a.browser.dragBounds[other.id]
			if !ok || r.W <= 0 || r.H <= 0 {
				continue
			}
			mid := r.X + r.W/2
			if vertical {
				mid = r.Y + r.H/2
			}
			if cur > mid {
				a.moveBrowserTab(fromIdx, i)
				a.browser.dragBounds[tab.id], a.browser.dragBounds[other.id] = r, a.browser.dragBounds[tab.id]
				moved = true
				break
			}
			break
		}
		if moved {
			continue
		}
		// Check moving backward (left in top bar, up in sidebar).
		for i := fromIdx - 1; i >= 0; i-- {
			other := a.browser.tabs[i]
			if other == nil || other.pinned != tab.pinned {
				break
			}
			r, ok := a.browser.dragBounds[other.id]
			if !ok || r.W <= 0 || r.H <= 0 {
				continue
			}
			mid := r.X + r.W/2
			if vertical {
				mid = r.Y + r.H/2
			}
			if cur < mid {
				a.moveBrowserTab(fromIdx, i)
				a.browser.dragBounds[tab.id], a.browser.dragBounds[other.id] = r, a.browser.dragBounds[tab.id]
				moved = true
				break
			}
			break
		}
		if !moved {
			return
		}
	}
}

func (a *app) browserTabDragHandler(tabID uint64, vertical bool, elBounds ui.Rect) func(ui.InputEvent) bool {
	return func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputPointerDown && ev.Button == 2 {
			a.autoScroll.stop()
			a.closeBrowserTab(tabID)
			return true
		}
		b := elBounds
		if b.W <= 0 && b.H <= 0 && a.browser.dragBounds != nil {
			b = a.browser.dragBounds[tabID]
		}
		wx, wy := b.X+ev.X, b.Y+ev.Y

		switch ev.Kind {
		case ui.InputPointerDown:
			if ev.Button != 0 {
				return false
			}
			a.browser.dragTabID = tabID
			a.browser.dragStartX, a.browser.dragStartY = wx, wy
			a.browser.dragCurX, a.browser.dragCurY = wx, wy
			a.browser.dragActive = false
			a.browser.dragVertical = vertical
			return true

		case ui.InputPointerMove:
			if a.browser.dragTabID != tabID {
				return false
			}
			a.browser.dragCurX, a.browser.dragCurY = wx, wy
			dx := wx - a.browser.dragStartX
			dy := wy - a.browser.dragStartY
			if !a.browser.dragActive && dx*dx+dy*dy >= 64 { // 8 DIP threshold
				a.browser.dragActive = true
				a.browser.hoverPreviewID = 0
				a.browser.hoverPreviewSince = time.Time{}
				a.redraw()
			}
			if a.browser.dragActive && !a.dragTabOver(a.dragPoint(wx, wy)) {
				cur := wx
				if vertical {
					cur = wy
				}
				a.browserDragReorder(tabID, cur, vertical)
			}
			return true

		case ui.InputPointerUp:
			if a.browser.dragTabID != tabID {
				return false
			}
			wasDrag := a.browser.dragActive
			dy := wy - a.browser.dragStartY
			a.browser.dragTabID = 0
			a.browser.dragActive = false
			if ev.Canceled {
				a.markDrop(nil, 0)
				a.redraw()
				return true
			}
			if !wasDrag {
				a.activateBrowserTab(tabID)
				return true
			}
			if t := a.browserTabByID(tabID); t != nil && !t.pinned {
				a.dropTab(tabID, a.dragPoint(wx, wy), (!vertical && dy > 72) || (vertical && wx > browserSideBarWidth+60))
			}
			a.redraw()
			return true
		}
		return false
	}
}

type chromeStripColors struct {
	stripBg      ui.Color
	activeFill   ui.Color
	hoverFill    ui.Color
	divider      ui.Color
	dropPillBg   ui.Color
	dropPillHov  ui.Color
	btnHover     ui.Color
	activeText   ui.Color
	inactiveText ui.Color
	iconMuted    ui.Color
	iconStrong   ui.Color
}

func (a *app) browserChromeStripColors(floating bool) chromeStripColors {
	activeFill := pal.bg
	if floating {
		activeFill = pal.popover
	}
	if !pal.dark {
		return chromeStripColors{
			stripBg:      ui.Hex("#d3e3fd"),
			activeFill:   activeFill,
			hoverFill:    ui.RGBA(255, 255, 255, 0.52),
			divider:      ui.RGBA(72, 118, 190, 0.36),
			dropPillBg:   ui.RGBA(255, 255, 255, 0.62),
			dropPillHov:  ui.RGBA(255, 255, 255, 0.88),
			btnHover:     ui.RGBA(15, 23, 42, 0.09),
			activeText:   ui.Hex("#1f1f1f"),
			inactiveText: ui.RGBA(31, 37, 50, 0.84),
			iconMuted:    ui.RGBA(31, 37, 50, 0.68),
			iconStrong:   ui.Hex("#1f1f1f"),
		}
	}
	return chromeStripColors{
		stripBg:      ui.Hex("#202534"),
		activeFill:   activeFill,
		hoverFill:    ui.RGBA(255, 255, 255, 0.085),
		divider:      ui.RGBA(168, 199, 250, 0.22),
		dropPillBg:   ui.RGBA(255, 255, 255, 0.085),
		dropPillHov:  ui.RGBA(255, 255, 255, 0.15),
		btnHover:     ui.RGBA(255, 255, 255, 0.10),
		activeText:   white,
		inactiveText: ui.RGBA(232, 236, 246, 0.78),
		iconMuted:    ui.RGBA(232, 236, 246, 0.62),
		iconStrong:   white,
	}
}

// drawChromeActiveTab draws Chrome CR2023's seamless active tab silhouette:
// convex top corners (topR) and concave outward bottom flares (flareR) flush
// with the content stage below so there is no border or horizontal seam.
func drawChromeActiveTab(p *ui.Painter, r ui.Rect, fill ui.Color) {
	if r.W <= 0 || r.H <= 0 {
		return
	}
	const (
		k            = 0.55228475
		topR float32 = 11
		flR  float32 = 9
	)
	tr := min(topR, min(r.W*0.4, r.H*0.5))
	fr := min(flR, r.H*0.45)
	x0, y0, x1, bot := r.X, r.Y, r.X+r.W, r.Y+r.H

	var path ui.Path
	path.MoveTo(x0-fr, bot)
	// Bottom-left outward concave quarter-circle swooping up into left edge.
	path.CubeTo(x0-fr*(1-k), bot, x0, bot-fr*(1-k), x0, bot-fr)
	path.LineTo(x0, y0+tr)
	// Top-left convex rounded corner.
	path.CubeTo(x0, y0+tr*(1-k), x0+tr*(1-k), y0, x0+tr, y0)
	path.LineTo(x1-tr, y0)
	// Top-right convex rounded corner.
	path.CubeTo(x1-tr*(1-k), y0, x1, y0+tr*(1-k), x1, y0+tr)
	path.LineTo(x1, bot-fr)
	// Bottom-right outward concave quarter-circle flaring into baseline.
	path.CubeTo(x1, bot-fr*(1-k), x1+fr*(1-k), bot, x1+fr, bot)
	// Overlap 1 DIP past baseline to eliminate any subpixel seam.
	path.LineTo(x1+fr, bot+1)
	path.LineTo(x0-fr, bot+1)
	path.Close()
	p.FillPath(&path, fill)
}

// Top tab widths (#1206). As in Chrome, tabs narrow as more open, down to
// their icon at browserTabMinW, and scroll only past that; the active one
// stays wide enough for its close button beside its icon. From
// browserTabFullW up every tab shows its title and close button.
const (
	browserTabMaxW       float32 = 216
	browserTabFullW      float32 = 124
	browserTabMinW       float32 = 40
	browserTabActiveMinW float32 = 56
)

// browserTopDragGapW is the empty strip kept between the tabs and the
// bar's buttons, where the window is dragged however many tabs are open:
// the tabs' own strip is no handle once it scrolls.
const browserTopDragGapW float32 = 48

// browserTopTabWidths shares availW among n unpinned tabs, the active one
// among them if hasActive.
func browserTopTabWidths(availW float32, n int, hasActive bool) (tabW, activeW float32) {
	if n <= 0 {
		return 204, 204
	}
	w := availW / float32(n)
	if w < browserTabActiveMinW && hasActive && n > 1 {
		w = (availW - browserTabActiveMinW) / float32(n-1)
	}
	w = max(browserTabMinW, min(browserTabMaxW, w))
	return w, max(w, browserTabActiveMinW)
}

// browserTopTabShows is what an unpinned top tab w wide shows besides its
// icon and, with audio, its mute button: its close button on the active
// tab and on any browserTabFullW wide, and its title where that leaves room
// for a few characters rather than an ellipsis. A narrower tab with a title
// shows its close button while hovered if the title keeps that room; an
// icon alone never grows one under the pointer, which would take the click
// meant to switch to it.
func browserTopTabShows(w float32, active, hovered, audio bool) (title, closeBtn bool) {
	const iconAndPadding, button, text = 44, 28, 28
	room := w - iconAndPadding
	if audio {
		room -= button
	}
	closeBtn = active || w >= browserTabFullW
	if closeBtn {
		room -= button
	}
	title = w >= browserTabFullW || room >= text
	return title, closeBtn || hovered && room-button >= text
}

// browserTabIconOnly is a tab shown by its icon alone, pinned or too narrow
// for its title: its icon centered, a moon on it while it sleeps.
func (a *app) browserTabIconOnly(c *ui.Context, t *browserTab, active bool) {
	iconBox := ui.Box(c).Center()
	if t.sleeping {
		iconBox.Opacity(0.55)
	}
	iconBox.Children(func() {
		a.browserTabIcon(c, t, 16, active)
	})
	if t.sleeping {
		ui.Box(c).Absolute().Bottom(3).Left(3).Size(10, 10).Center().
			HitTest(func(float32, float32, ui.Rect) bool { return false }).Children(func() {
			ui.Icon(c, iconMoon).Size(9, 9).TextColor(pal.faint)
		})
	}
}

// browserTabMuteBadge is the corner button muting a playing or muted tab
// shown by its icon alone.
func (a *app) browserTabMuteBadge(c *ui.Context, key string, t *browserTab, cs chromeStripColors) {
	muteLabel := onOff(t.muted, "取消静音标签页", "静音标签页")
	mb := ui.ButtonBase(c.Key(key)).Absolute().
		Top(1).Right(1).Size(18, 18).Radius(9).Center().ZIndex(2).
		FocusRing(false).Label(tl(muteLabel)).Tooltip(rawStr(browserTabMuteTooltip(t))).
		Border(1, pal.hairline)
	mb.Background(onOff(mb.Hovered(), cs.dropPillHov, pal.popover))
	mb.Children(func() {
		ui.Icon(c, onOff(t.muted, iconMuted, iconVolume)).Size(11, 11).
			TextColor(onOff(t.muted, cs.iconMuted, pal.accent))
	})
	if mb.Clicked() {
		a.toggleMuteBrowserTab(t.id)
	}
}

// browserTopStripWheel scrolls the top tab strip sideways when the plain
// wheel turns over it while its tabs overflow (#1207), down to the right,
// so a mouse with only a vertical wheel needs no Shift. Sideways
// touchpad swipes, Shift and the other modifiers keep what they did.
func (a *app) browserTopStripWheel(ev ui.InputEvent) bool {
	st := &a.browser.topScroll
	if ev.Kind != ui.InputScroll || ev.Mods != 0 || ev.DY == 0 || math.Abs(float64(ev.DX)) >= math.Abs(float64(ev.DY)) || st.MaxX <= 0 {
		return false
	}
	if ev.Precise {
		st.X = max(0, min(st.MaxX, st.X+ev.DY))
		return true
	}
	from := st.X
	if st.Scrolling() {
		from = a.browser.topScrollTo // the notches before it are on their way
	}
	a.browser.topScrollTo = max(0, min(st.MaxX, from+ev.DY))
	st.ScrollTo(a.browser.topScrollTo, 0, ui.Smooth)
	return true
}

func (a *app) browserTopTabBar(c *ui.Context, floating bool) {
	rightPad := windowTitleBarRight(c) + 10
	leftPad := brandBarLeft()
	cs := a.browserChromeStripColors(floating)

	var pinnedTabs, unpinnedTabs []*browserTab
	for _, tab := range a.browser.tabs {
		if tab == nil {
			continue
		}
		if tab.pinned {
			pinnedTabs = append(pinnedTabs, tab)
		} else {
			unpinnedTabs = append(unpinnedTabs, tab)
		}
	}

	visibleUnpinned := 0
	activeUnpinned := false
	groupCount := 0
	seenCountGroups := map[uint64]bool{}
	for _, tab := range unpinnedTabs {
		g := a.browserLookupGroup(tab.groupID)
		if g != nil && !seenCountGroups[g.id] {
			seenCountGroups[g.id] = true
			groupCount++
		}
		if g != nil && g.collapsed && tab.id != a.browser.activeID {
			continue
		}
		visibleUnpinned++
		activeUnpinned = activeUnpinned || tab.id == a.browser.activeID
	}

	winW, _ := c.Size()
	const (
		leadingDropW float32 = 34 + 80 // '⌄' switcher button + Back/Forward/Reload nav group
		plusBtnW     float32 = 38
		trailingW    float32 = 70
		flarePad     float32 = 9
	)
	pinnedW := float32(len(pinnedTabs)) * 38
	if len(pinnedTabs) > 0 && len(unpinnedTabs) > 0 {
		pinnedW += 10
	}
	availW := winW - leftPad - rightPad - leadingDropW - pinnedW - plusBtnW - trailingW - 2*flarePad - 12 -
		browserTopDragGapW - 4 - float32(groupCount)*76
	tabW, activeW := browserTopTabWidths(availW, visibleUnpinned, activeUnpinned)

	prevHover := a.browser.hoveredTabID
	var nextHover uint64
	var nextHoverRect ui.Rect
	seenBounds := make(map[uint64]bool, len(a.browser.tabs))
	// Tabs hang from the strip's bottom edge into the page below, 6 short of
	// its top. Its buttons sit on the line of the window's own: 6 lower on
	// macOS, as the traffic lights are, and on the center of the strip where
	// the window's buttons fill it (#1159).
	barH := browserTopBarH(c)
	tabRowH := barH - 6
	padTop := onOff(c.TitleBar().Right > 0, float32(0), 6)

	bar := ui.Row(c.Key("browser-topbar")).FillWidth().Height(barH).
		Padding(padTop, rightPad, 0, leftPad).Gap(4).
		AlignItems(ui.Center).
		Background(cs.stripBg).
		DragWindow().HandleInput(a.browserTabBarWheel)
	if floating {
		bar.BorderWidth(0, 0, 1, 0).BorderColor(pal.hairline)
	}

	bar.Children(func() {
		// 1. Chrome-style leading squircle button ("⌄" Searchable All-Tabs Switcher)
		drop := ui.ButtonBase(c.Key("browser-all-tabs")).Size(28, 28).Radius(9).Center().
			Shrink(0).FocusRing(false).Label(tl("全部标签页")).Tooltip(tl("全部标签页"))
		drop.Background(onOff(drop.Hovered() || a.browser.switcherOpen, cs.dropPillHov, cs.dropPillBg))
		drop.Children(func() {
			ui.Icon(c, iconChevronDown).Size(13, 13).TextColor(cs.iconStrong)
		})
		if drop.Clicked() {
			a.toggleBrowserTabSwitcher()
		}

		// 1b. Subtle Back / Forward / Reload navigation buttons
		curTab := a.browserActiveTab()
		canBack := a.browserTabCanGoBack(curTab)
		canFwd := a.browserTabCanGoForward(curTab)
		canReload := curTab != nil && curTab.kind == browserTabMode
		ui.Row(c.Key("browser-top-nav")).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
			navBtn := func(key string, icon *ui.SVG, label string, enabled bool, onClick func()) {
				b := ui.ButtonBase(c.Key(key)).Size(24, 24).Radius(8).Center().
					Shrink(0).Disabled(!enabled).FocusRing(false).
					Label(tl(label)).Tooltip(tl(label))
				if enabled {
					if b.Hovered() {
						b.Background(cs.btnHover)
					}
				} else {
					b.Opacity(0.35)
				}
				b.Children(func() {
					ui.Icon(c, icon).Size(13, 13).TextColor(onOff(enabled && b.Hovered(), cs.iconStrong, cs.iconMuted))
				})
				if b.Clicked() && enabled {
					onClick()
				}
			}
			navBtn("browser-nav-back", iconBack, "后退", canBack, func() { a.browserTabGoBack() })
			navBtn("browser-nav-fwd", iconNext, "前进", canFwd, func() { a.browserTabGoForward() })
			navBtn("browser-nav-reload", iconRefresh, "刷新", canReload, func() { a.browserReloadActiveTab() })
		})

		// 2. Optional Pinned Tabs (compact Chrome pinned tabs, flush bottom when active)
		if len(pinnedTabs) > 0 {
			ui.Row(c.Key("browser-top-pinned")).Height(tabRowH).AlignSelf(ui.End).Padding(0, 2, 0, 4).Gap(2).
				AlignItems(ui.Center).Shrink(0).Children(func() {
				for _, tab := range pinnedTabs {
					t := tab
					active := t.id == a.browser.activeID
					playing := a.browserTabPlaying(t)
					title := a.browserTabTitle(t)
					tooltip := a.browserTabTooltip(t, title)
					dragging := a.browser.dragActive && a.browser.dragTabID == t.id

					wrap := ui.Box(c.Key(fmt.Sprintf("btab-pin-wrap-%d", t.id))).Size(38, tabRowH).Shrink(0)
					wrapRect := wrap.Bounds()
					a.browserRecordTabBounds(t.id, wrapRect)
					seenBounds[t.id] = true
					if dragging {
						wrap.Opacity(0.85)
					}

					wrap.Children(func() {
						pill := ui.ButtonBase(c.Key(fmt.Sprintf("btab-pin-%d", t.id))).Fill().
							Center().FocusRing(false).
							Label(rawStr(title)).Tooltip(rawStr(tooltip))
						hovered := wrap.Hovered() || pill.Hovered()
						if hovered {
							nextHover = t.id
							nextHoverRect = wrapRect
						}
						pill.Draw(func(p *ui.Painter, r ui.Rect) {
							switch {
							case active:
								drawChromeActiveTab(p, r, cs.activeFill)
							case hovered:
								p.Fill(ui.Rect{X: r.X + 2, Y: r.Y + 3, W: max(0, r.W-4), H: max(0, r.H-6)}, cs.hoverFill, 10)
							}
							if dragging {
								p.Stroke(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: max(0, r.W-2), H: max(0, r.H-2)}, pal.accent.Alpha(0.55), 10, 1)
							}
						})
						pill.HandleInput(a.browserTabDragHandler(t.id, false, pill.Bounds()))
						pill.ContextMenu(func(m *ui.Menu) { a.browserTabContextMenu(m, t) })
						pill.Children(func() {
							a.browserTabIconOnly(c, t, active)
						})
						if pill.Clicked() {
							a.activateBrowserTab(t.id)
						}

						if playing || t.muted {
							a.browserTabMuteBadge(c, fmt.Sprintf("btab-pin-mute-%d", t.id), t, cs)
						}
					})
				}
			})
			if len(unpinnedTabs) > 0 && pinnedTabs[len(pinnedTabs)-1].id != a.browser.activeID && unpinnedTabs[0].id != a.browser.activeID {
				ui.Box(c).Width(2).Height(16).Radius(1).Background(cs.divider).Shrink(0)
			}
		}

		// 3. Unpinned Chrome Tab Strip + Tab Group Pills + immediate '+' New Tab button
		ui.ScrollHorizontal(c.Key("browser-top-scroll")).Grow(1).Shrink(1).MinWidth(0).Height(tabRowH).AlignSelf(ui.End).
			TrackScroll(&a.browser.topScroll).HandleInput(a.browserTopStripWheel).
			Padding(0, flarePad, 0, flarePad).Gap(0).AlignItems(ui.Center).Children(func() {
			seenGroups := map[uint64]bool{}
			var prevVisibleTab *browserTab

			for _, tab := range unpinnedTabs {
				t := tab
				g := a.browserLookupGroup(t.groupID)
				if g != nil && !seenGroups[g.id] {
					seenGroups[g.id] = true
					grp := g
					gc := browserGroupColor(grp)
					gName := browserGroupDisplayName(grp)
					gp := ui.ButtonBase(c.Key(fmt.Sprintf("btab-grp-%d", grp.id))).Row().
						Height(24).Padding(0, 8).Margin(0, 4, 0, 2).Radius(8).Gap(5).
						AlignItems(ui.Center).Shrink(0).FocusRing(false).
						Label(rawStr(gName)).Tooltip(rawStr(gName)).
						Border(1, gc.Alpha(0.45))
					gp.Background(onOff(gp.Hovered(), gc.Alpha(0.28), gc.Alpha(0.16)))
					gp.ContextMenu(func(m *ui.Menu) { a.browserGroupContextMenu(m, grp) })
					gp.Children(func() {
						ui.Box(c).Size(7, 7).Radius(4).Background(gc).Shrink(0)
						ui.Text(c, rawStr(gName)).FontSize(11.5).FontWeight(boldWeight(600)).
							TextColor(cs.activeText).SingleLine()
					})
					if gp.Clicked() {
						a.browserToggleGroupCollapsed(grp)
					}
					prevVisibleTab = nil
				}

				active := t.id == a.browser.activeID
				if g != nil && g.collapsed && !active {
					continue
				}

				playing := a.browserTabPlaying(t)
				title := a.browserTabTitle(t)
				tooltip := a.browserTabTooltip(t, title)
				dragging := a.browser.dragActive && a.browser.dragTabID == t.id

				showLeftDivider := false
				if prevVisibleTab != nil && !active {
					if prevVisibleTab.id != a.browser.activeID && prevVisibleTab.id != prevHover && t.id != prevHover {
						showLeftDivider = true
					}
				}
				prevVisibleTab = t

				w := onOff(active, activeW, tabW)
				pill := ui.Row(c.Key(fmt.Sprintf("btab-%d", t.id))).Width(w).Height(tabRowH).
					Gap(6).AlignItems(ui.Center).Shrink(0).
					Cursor(ui.CursorPointer)
				pillRect := pill.Bounds()
				a.browserRecordTabBounds(t.id, pillRect)
				seenBounds[t.id] = true
				if dragging {
					pill.Opacity(0.85)
				}
				hovered := pill.Hovered()
				if hovered {
					nextHover = t.id
					nextHoverRect = pillRect
				}
				showTitle, showClose := browserTopTabShows(w, active, hovered, playing || t.muted)
				if showTitle {
					pill.Padding(0, 8, 0, 12)
				} else {
					pill.Padding(0, 4, 0, 4).Gap(2)
				}
				var groupColor ui.Color
				hasGroup := g != nil
				if hasGroup {
					groupColor = browserGroupColor(g)
				}
				pill.Draw(func(p *ui.Painter, r ui.Rect) {
					switch {
					case active:
						drawChromeActiveTab(p, r, cs.activeFill)
					case hovered:
						p.Fill(ui.Rect{X: r.X + 3, Y: r.Y + 3, W: max(0, r.W-6), H: max(0, r.H-6)}, cs.hoverFill, 10)
					case showLeftDivider:
						divY := r.Y + (r.H-16)/2
						p.Fill(ui.Rect{X: r.X - 1, Y: divY, W: 2, H: 16}, cs.divider, 1)
					}
					if hasGroup {
						p.Fill(ui.Rect{X: r.X + 10, Y: r.Y + 1, W: max(0, r.W-20), H: 2}, groupColor, 1)
					}
					if dragging {
						p.Stroke(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: max(0, r.W-2), H: max(0, r.H-2)}, pal.accent.Alpha(0.55), 10, 1)
					}
				})

				pill.HandleInput(a.browserMiddleCloseHandler(t.id))
				pill.ContextMenu(func(m *ui.Menu) { a.browserTabContextMenu(m, t) })

				pill.Children(func() {
					act := ui.ButtonBase(c.Key(fmt.Sprintf("btab-act-%d", t.id))).Row().
						Grow(1).Shrink(1).MinWidth(0).FillHeight().AlignItems(ui.Center).Gap(8).
						FocusRing(false).Label(rawStr(title)).Tooltip(rawStr(tooltip))
					act.HandleInput(a.browserTabDragHandler(t.id, false, act.Bounds()))
					if !showTitle {
						act.Center()
					}
					act.Children(func() {
						if !showTitle {
							a.browserTabIconOnly(c, t, active)
							return
						}
						iconBox := ui.Box(c).Shrink(0)
						if t.sleeping {
							iconBox.Opacity(0.55)
						}
						iconBox.Children(func() {
							a.browserTabIcon(c, t, 16, active)
						})
						titleColor := onOff(active, cs.activeText, cs.inactiveText)
						if t.sleeping {
							titleColor = pal.faint
						}
						ui.Text(c, rawStr(title)).FontSize(12.5).
							FontWeight(boldWeight(onOff(active, 600, 500))).
							TextColor(titleColor).
							SingleLine().Grow(1).Shrink(1).MinWidth(0)
						if t.sleeping {
							ui.Icon(c, iconMoon).Size(11, 11).TextColor(pal.faint).Shrink(0)
						}
					})
					if act.Clicked() {
						a.activateBrowserTab(t.id)
					}

					if !showTitle && (playing || t.muted) {
						a.browserTabMuteBadge(c, fmt.Sprintf("btab-mute-%d", t.id), t, cs)
					} else if playing || t.muted {
						muteLabel := onOff(t.muted, "取消静音标签页", "静音标签页")
						mb := ui.ButtonBase(c.Key(fmt.Sprintf("btab-mute-%d", t.id))).Size(22, 22).Center().Radius(11).
							Shrink(0).FocusRing(false).Label(tl(muteLabel)).Tooltip(rawStr(browserTabMuteTooltip(t)))
						if mb.Hovered() {
							mb.Background(cs.btnHover)
						} else if playing && !t.muted {
							mb.Background(pal.accent.Alpha(0.12))
						}
						mb.Children(func() {
							ui.Icon(c, onOff(t.muted, iconMuted, iconVolume)).Size(13.5, 13.5).
								TextColor(onOff(t.muted, cs.iconMuted, pal.accent))
						})
						if mb.Clicked() {
							a.toggleMuteBrowserTab(t.id)
						}
					}

					if !showClose {
						return
					}
					cb := ui.ButtonBase(c.Key(fmt.Sprintf("btab-close-%d", t.id))).Size(22, 22).Center().Radius(11).
						Shrink(0).FocusRing(false).Label(tl("关闭标签页")).Tooltip(tl("关闭标签页"))
					if cb.Hovered() {
						cb.Background(cs.btnHover)
					}
					cb.Children(func() {
						ui.Icon(c, iconClose).Size(14, 14).
							TextColor(onOff(cb.Hovered() || active, cs.iconStrong, cs.iconMuted))
					})
					if cb.Clicked() {
						a.closeBrowserTab(t.id)
					}
				})
			}

			// Immediate Chrome '+' circular button hugging the rightmost tab
			plus := ui.ButtonBase(c.Key("browser-new-tab")).Size(28, 28).Radius(14).Center().
				Margin(0, 2, 0, 6).Shrink(0).FocusRing(false).
				Label(tl("新建标签页")).Tooltip(tl("新建标签页，右键快速打开频道"))
			if plus.Hovered() || a.browser.quick.open {
				plus.Background(cs.btnHover)
			}
			plus.Children(func() {
				ui.Icon(c, iconPlus).Size(15, 15).TextColor(cs.iconStrong)
			})
			if plus.Clicked() {
				a.openNewBrowserTab()
			}
			if plus.RightClicked() {
				a.openBrowserQuickPanel(plus.Bounds())
			}
		})
		ui.Box(c.Key("browser-top-drag")).Width(browserTopDragGapW).FillHeight().Shrink(0)

		// 4. Quiet right-edge layout & mode controls
		ui.Row(c.Key("browser-top-actions")).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
			sideBtn := ui.ButtonBase(c.Key("browser-switch-side")).Size(28, 28).Radius(9).Center().
				FocusRing(false).Label(tl("切换左侧竖向标签栏")).Tooltip(tl("切换左侧竖向标签栏"))
			if sideBtn.Hovered() {
				sideBtn.Background(cs.btnHover)
			}
			sideBtn.Children(func() {
				ui.Icon(c, iconBrowserSidebar).Size(14, 14).TextColor(cs.iconMuted)
			})
			if sideBtn.Clicked() {
				a.setBrowserTabLayout(browserTabsSide)
			}

			exitBtn := ui.ButtonBase(c.Key("browser-exit-mode")).Size(28, 28).Radius(9).Center().
				FocusRing(false).Label(tl("退出标签页模式")).Tooltip(tl("退出标签页模式"))
			if exitBtn.Hovered() {
				exitBtn.Background(cs.btnHover)
			}
			exitBtn.Children(func() {
				ui.Icon(c, iconBrowserExit).Size(14, 14).TextColor(cs.iconMuted)
			})
			if exitBtn.Clicked() {
				a.setBrowserMode(false)
			}
		})
	})

	if !a.browser.dragActive {
		for id := range a.browser.dragBounds {
			if !seenBounds[id] {
				delete(a.browser.dragBounds, id)
			}
		}
	}
	a.browser.hoveredTabID = nextHover
	a.browserUpdateHoverPreview(c, nextHover, nextHoverRect)
}

func (a *app) browserSideTabBar(c *ui.Context, floating bool) {
	topPad := onOff(runtime.GOOS == "darwin", float32(38), 10)

	var pinnedTabs, unpinnedTabs []*browserTab
	for _, tab := range a.browser.tabs {
		if tab == nil {
			continue
		}
		if tab.pinned {
			pinnedTabs = append(pinnedTabs, tab)
		} else {
			unpinnedTabs = append(unpinnedTabs, tab)
		}
	}

	var nextHover uint64
	var nextHoverRect ui.Rect
	seenBounds := make(map[uint64]bool, len(a.browser.tabs))

	bar := ui.Column(c.Key("browser-sidebar")).Width(browserSideBarWidth).FillHeight().
		Padding(topPad, 10, 10, 10).Gap(8).
		Background(onOff(floating, pal.popover, pal.raised)).
		BorderWidth(0, 1, 0, 0).BorderColor(pal.hairline).
		HandleInput(a.browserTabBarWheel)

	bar.Children(func() {
		ui.Row(c.Key("browser-side-header")).Height(28).AlignItems(ui.Center).Gap(6).DragWindow().Children(func() {
			ui.Text(c, tl("标签页")).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(pal.strong)
			ui.Box(c).Padding(1, 6).Radius(999).Background(pal.hover).Center().Children(func() {
				ui.Text(c, fmt.Sprintf("%d", len(a.browser.tabs))).FontSize(11).FontWeight(boldWeight(600)).TextColor(pal.muted)
			})
			ui.Box(c).Grow(1)
			collapseLabel := onOff(a.browser.sideCollapsed, "展开侧边标签栏", "收起侧边标签栏")
			collapseIcon := onOff(a.browser.sideCollapsed, iconBrowserExpand, iconBrowserCollapse)
			if iconButton(c.Key("browser-side-collapse"), collapseIcon, 13, onOff(a.browser.sideCollapsed, pal.accent, pal.muted), collapseLabel).Tooltip(tl(collapseLabel)).Clicked() {
				a.toggleBrowserSideCollapsed()
			}
			if iconButton(c.Key("browser-switch-top"), iconBrowserTopbar, 13, pal.muted, "切换顶部水平标签栏").Tooltip(tl("切换顶部水平标签栏")).Clicked() {
				a.setBrowserTabLayout(browserTabsTop)
			}
			if iconButton(c.Key("browser-side-exit"), iconBrowserExit, 13, pal.muted, "退出标签页模式").Tooltip(tl("退出标签页模式")).Clicked() {
				a.setBrowserMode(false)
			}
		})

		if len(pinnedTabs) > 0 {
			ui.Row(c.Key("browser-side-pinned")).Wrap().Gap(6).Children(func() {
				for _, tab := range pinnedTabs {
					t := tab
					active := t.id == a.browser.activeID
					playing := a.browserTabPlaying(t)
					title := a.browserTabTitle(t)
					tooltip := a.browserTabTooltip(t, title)
					dragging := a.browser.dragActive && a.browser.dragTabID == t.id

					wrap := ui.Box(c.Key(fmt.Sprintf("bstab-pin-wrap-%d", t.id))).Size(44, 38).Shrink(0)
					wrapRect := wrap.Bounds()
					a.browserRecordTabBounds(t.id, wrapRect)
					seenBounds[t.id] = true
					if dragging {
						wrap.Opacity(0.85)
					}

					wrap.Children(func() {
						tile := ui.ButtonBase(c.Key(fmt.Sprintf("bstab-pin-%d", t.id))).Fill().Radius(10).Center().
							FocusRing(false).Label(rawStr(title)).Tooltip(rawStr(tooltip))
						hovered := wrap.Hovered() || tile.Hovered()
						if hovered {
							nextHover = t.id
							nextHoverRect = wrapRect
						}
						switch {
						case dragging:
							tile.Background(pal.bg).Border(1, pal.accent.Alpha(0.55))
						case active:
							tile.Background(pal.bg).Border(1, pal.hairline)
						case hovered:
							tile.Background(pal.press)
						default:
							tile.Background(pal.hover)
						}
						tile.HandleInput(a.browserTabDragHandler(t.id, false, tile.Bounds()))
						tile.ContextMenu(func(m *ui.Menu) { a.browserTabContextMenu(m, t) })
						tile.Children(func() {
							iconBox := ui.Box(c).Center()
							if t.sleeping {
								iconBox.Opacity(0.55)
							}
							iconBox.Children(func() {
								a.browserTabIcon(c, t, 18, active)
							})
							if active {
								ui.Box(c).Absolute().Bottom(3).Width(14).Height(2).Radius(1).Background(pal.accent).
									HitTest(func(float32, float32, ui.Rect) bool { return false })
							}
							if t.sleeping {
								ui.Box(c).Absolute().Bottom(3).Left(3).Size(10, 10).Center().
									HitTest(func(float32, float32, ui.Rect) bool { return false }).Children(func() {
									ui.Icon(c, iconMoon).Size(9, 9).TextColor(pal.faint)
								})
							}
						})
						if tile.Clicked() {
							a.activateBrowserTab(t.id)
						}

						if playing || t.muted {
							muteLabel := onOff(t.muted, "取消静音标签页", "静音标签页")
							mb := ui.ButtonBase(c.Key(fmt.Sprintf("bstab-pin-mute-%d", t.id))).Absolute().
								Top(1).Right(1).Size(18, 18).Radius(9).Center().ZIndex(2).
								FocusRing(false).Label(tl(muteLabel)).Tooltip(rawStr(browserTabMuteTooltip(t))).
								Border(1, pal.hairline)
							mb.Background(onOff(mb.Hovered(), pal.press, pal.popover))
							mb.Children(func() {
								ui.Icon(c, onOff(t.muted, iconMuted, iconVolume)).Size(11, 11).
									TextColor(onOff(t.muted, pal.muted, pal.accent))
							})
							if mb.Clicked() {
								a.toggleMuteBrowserTab(t.id)
							}
						}
					})
				}
			})
		}

		curTab := a.browserActiveTab()
		canBack := a.browserTabCanGoBack(curTab)
		canFwd := a.browserTabCanGoForward(curTab)
		canReload := curTab != nil && curTab.kind == browserTabMode
		ui.Row(c.Key("browser-side-nav")).FillWidth().Height(26).Gap(4).AlignItems(ui.Center).Children(func() {
			navBtn := func(key string, icon *ui.SVG, label string, enabled bool, onClick func()) {
				b := ui.ButtonBase(c.Key(key)).Size(26, 26).Radius(7).Center().
					Shrink(0).Disabled(!enabled).FocusRing(false).
					Label(tl(label)).Tooltip(tl(label))
				if enabled {
					if b.Hovered() {
						b.Background(pal.hover)
					}
				} else {
					b.Opacity(0.35)
				}
				b.Children(func() {
					ui.Icon(c, icon).Size(13, 13).TextColor(onOff(enabled && b.Hovered(), pal.strong, pal.muted))
				})
				if b.Clicked() && enabled {
					onClick()
				}
			}
			navBtn("browser-nav-back", iconBack, "后退", canBack, func() { a.browserTabGoBack() })
			navBtn("browser-nav-fwd", iconNext, "前进", canFwd, func() { a.browserTabGoForward() })
			navBtn("browser-nav-reload", iconRefresh, "刷新", canReload, func() { a.browserReloadActiveTab() })
		})

		newBtn := ui.ButtonBase(c.Key("browser-side-new")).Row().FillWidth().Height(34).
			Padding(0, 10).Gap(7).Radius(10).AlignItems(ui.Center).
			FocusRing(false).Label(tl("新建标签页")).Tooltip(tl("新建标签页，右键快速打开频道"))
		newBtn.Background(onOff(newBtn.Hovered() || a.browser.quick.open, pal.pillHoverBg, pal.bg)).Border(1, pal.hairline)
		newBtn.Children(func() {
			ui.Icon(c, iconPlus).Size(14, 14).TextColor(pal.accent).Shrink(0)
			ui.Text(c, tl("新建标签页 / 搜索")).FontSize(12.5).TextColor(pal.muted).SingleLine().Grow(1).Shrink(1).MinWidth(0)
			ui.Box(c).Padding(1, 5).Radius(5).Background(pal.hover).Shrink(0).Children(func() {
				ui.Text(c, rawStr(onOff(runtime.GOOS == "darwin", "⌘T", "Ctrl+T"))).FontSize(10.5).TextColor(pal.faint)
			})
		})
		if newBtn.Clicked() {
			a.openNewBrowserTab()
		}
		if newBtn.RightClicked() {
			a.openBrowserQuickPanel(newBtn.Bounds())
		}

		ui.Scroll(c.Key("browser-side-list")).Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).FillWidth().Gap(3).Children(func() {
				seenGroups := map[uint64]bool{}
				for _, tab := range unpinnedTabs {
					t := tab
					g := a.browserLookupGroup(t.groupID)
					if g != nil && !seenGroups[g.id] {
						seenGroups[g.id] = true
						grp := g
						gc := browserGroupColor(grp)
						gName := browserGroupDisplayName(grp)
						gp := ui.ButtonBase(c.Key(fmt.Sprintf("bstab-grp-%d", grp.id))).Row().
							FillWidth().Height(26).Padding(0, 8).Radius(7).Gap(6).
							AlignItems(ui.Center).FocusRing(false).
							Label(rawStr(gName)).Tooltip(rawStr(gName)).
							Border(1, gc.Alpha(0.35))
						gp.Background(onOff(gp.Hovered(), gc.Alpha(0.22), gc.Alpha(0.12)))
						gp.ContextMenu(func(m *ui.Menu) { a.browserGroupContextMenu(m, grp) })
						gp.Children(func() {
							ui.Box(c).Size(7, 7).Radius(4).Background(gc).Shrink(0)
							ui.Text(c, rawStr(gName)).FontSize(11.5).FontWeight(boldWeight(600)).
								TextColor(pal.strong).SingleLine().Grow(1).Shrink(1).MinWidth(0)
							ui.Icon(c, onOff(grp.collapsed, iconNext, iconChevronDown)).Size(11, 11).
								TextColor(pal.muted).Shrink(0)
						})
						if gp.Clicked() {
							a.browserToggleGroupCollapsed(grp)
						}
					}

					active := t.id == a.browser.activeID
					if g != nil && g.collapsed && !active {
						continue
					}

					playing := a.browserTabPlaying(t)
					title := a.browserTabTitle(t)
					tooltip := a.browserTabTooltip(t, title)
					dragging := a.browser.dragActive && a.browser.dragTabID == t.id

					row := ui.Row(c.Key(fmt.Sprintf("bstab-%d", t.id))).FillWidth().Height(34).
						Padding(0, 6, 0, 8).Gap(6).Radius(9).AlignItems(ui.Center).
						Cursor(ui.CursorPointer)
					rowRect := row.Bounds()
					a.browserRecordTabBounds(t.id, rowRect)
					seenBounds[t.id] = true
					if dragging {
						row.Opacity(0.85)
					}
					hovered := row.Hovered()
					if hovered {
						nextHover = t.id
						nextHoverRect = rowRect
					}
					switch {
					case dragging:
						row.Background(pal.bg).Border(1, pal.accent.Alpha(0.55))
					case active:
						row.Background(pal.bg).Border(1, pal.hairline)
					case hovered:
						row.Background(pal.hover)
					default:
						row.Background(ui.Transparent)
					}
					if g != nil {
						gc := browserGroupColor(g)
						row.DrawOver(func(p *ui.Painter, r ui.Rect) {
							p.Fill(ui.Rect{X: r.X + 8, Y: r.Y + r.H - 2, W: max(0, r.W-16), H: 2}, gc, 1)
						})
					}
					row.HandleInput(a.browserMiddleCloseHandler(t.id))
					row.ContextMenu(func(m *ui.Menu) { a.browserTabContextMenu(m, t) })

					row.Children(func() {
						if active {
							ui.Box(c).Width(3).Height(16).Radius(2).Background(pal.accent).Shrink(0)
						}
						act := ui.ButtonBase(c.Key(fmt.Sprintf("bstab-act-%d", t.id))).Row().
							Grow(1).Shrink(1).MinWidth(0).FillHeight().AlignItems(ui.Center).Gap(7).
							FocusRing(false).Label(rawStr(title)).Tooltip(rawStr(tooltip))
						act.HandleInput(a.browserTabDragHandler(t.id, true, act.Bounds()))
						act.Children(func() {
							iconBox := ui.Box(c).Shrink(0)
							if t.sleeping {
								iconBox.Opacity(0.55)
							}
							iconBox.Children(func() {
								a.browserTabIcon(c, t, 16, active)
							})
							titleColor := onOff(active, pal.strong, onOff(hovered, pal.text, pal.muted))
							if t.sleeping {
								titleColor = pal.faint
							}
							ui.Text(c, rawStr(title)).FontSize(13).
								FontWeight(boldWeight(onOff(active, 600, 500))).
								TextColor(titleColor).
								SingleLine().Grow(1).Shrink(1).MinWidth(0)
							if t.sleeping {
								ui.Icon(c, iconMoon).Size(11, 11).TextColor(pal.faint).Shrink(0)
							}
						})
						if act.Clicked() {
							a.activateBrowserTab(t.id)
						}

						if playing || t.muted {
							muteLabel := onOff(t.muted, "取消静音标签页", "静音标签页")
							mb := ui.ButtonBase(c.Key(fmt.Sprintf("bstab-mute-%d", t.id))).Size(22, 22).Center().Radius(11).
								Shrink(0).FocusRing(false).Label(tl(muteLabel)).Tooltip(rawStr(browserTabMuteTooltip(t)))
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

						cb := ui.ButtonBase(c.Key(fmt.Sprintf("bstab-close-%d", t.id))).Size(22, 22).Center().Radius(11).
							Shrink(0).FocusRing(false).Label(tl("关闭标签页")).Tooltip(tl("关闭标签页"))
						if cb.Hovered() {
							cb.Background(pal.press)
						}
						cb.Children(func() {
							ui.Icon(c, iconClose).Size(13.5, 13.5).
								TextColor(onOff(cb.Hovered(), pal.strong, onOff(active || hovered, pal.muted, pal.faint)))
						})
						if cb.Clicked() {
							a.closeBrowserTab(t.id)
						}
					})
				}
			})
		})
	})

	if !a.browser.dragActive {
		for id := range a.browser.dragBounds {
			if !seenBounds[id] {
				delete(a.browser.dragBounds, id)
			}
		}
	}
	a.browser.hoveredTabID = nextHover
	a.browserUpdateHoverPreview(c, nextHover, nextHoverRect)
}
