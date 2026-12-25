package app

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

// browser_tabs_quick.go owns 快速打开频道 (#1346), the panel a right click on
// the tab bar's + opens: a channel in one click, the pinned and the most used
// in front, the others under 更多频道.

// quickChannelCount is how many channels show before 更多频道.
const quickChannelCount = 5

type browserQuickPanel struct {
	open   bool
	more   bool      // 更多频道 is unfolded
	at     ui.Rect   // the + it opened from
	ranked []appMode // quickChannelsByUse as it opened, so that rows stay put
}

func (a *app) openBrowserQuickPanel(at ui.Rect) {
	a.closeBrowserTabSwitcher()
	a.browser.hoverPreviewID = 0
	a.browser.hoverPreviewSince = time.Time{}
	a.browser.quick = browserQuickPanel{open: true, at: at, ranked: a.quickChannelsByUse()}
	a.redraw()
}

func (a *app) closeBrowserQuickPanel() {
	a.browser.quick = browserQuickPanel{}
	a.redraw()
}

// browserQuickChannels are the panel's channels: every pinned one, in the
// order pinned, with the most used up to quickChannelCount, then the rest.
func (a *app) browserQuickChannels() (first, rest []appMode) {
	ranked := a.browser.quick.ranked
	for _, id := range a.browser.quickPins {
		if i := slices.IndexFunc(ranked, func(m appMode) bool { return m.String() == id }); i >= 0 {
			first = append(first, ranked[i])
		}
	}
	pinned := len(first)
	for _, m := range ranked {
		switch {
		case slices.Contains(first[:pinned], m):
		case len(first) < quickChannelCount:
			first = append(first, m)
		default:
			rest = append(rest, m)
		}
	}
	return first, rest
}

func (a *app) toggleBrowserQuickPin(id string) {
	pins := slices.Clone(a.browser.quickPins)
	if i := slices.Index(pins, id); i >= 0 {
		pins = slices.Delete(pins, i, i+1)
	} else {
		pins = append(pins, id)
	}
	a.browser.quickPins = pins
	a.saveSettings()
	a.redraw()
}

func (a *app) browserQuickPanelOverlay(c *ui.Context) {
	q := &a.browser.quick
	if !q.open {
		return
	}
	backdrop := ui.Box(c.Key("browser-quick-backdrop")).Absolute().Fill().ZIndex(94)
	backdrop.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputPointerDown {
			a.closeBrowserQuickPanel()
			return true
		}
		return false
	})

	first, rest := a.browserQuickChannels()
	const (
		edge  float32 = 8
		headH float32 = 32
		rowH  float32 = 36
		footH float32 = 42
		padH  float32 = 8
	)
	// Below the +, moved in from the window's edges, and lower than its
	// channels need where the window is: they scroll then.
	h := headH + float32(len(first))*rowH + padH
	if q.more {
		h += float32(len(rest))*rowH + 9
	}
	if len(rest) > 0 {
		h += footH
	}
	winW, winH := c.Size()
	w := min(250, winW-2*edge)
	h = min(h, 600, winH-2*edge)
	left := max(edge, min(q.at.X, winW-w-edge))
	top := max(edge, min(q.at.Y+q.at.H+6, winH-h-edge))

	panel := ui.Column(c.Key("browser-quick-panel")).Absolute().
		Top(top).Left(left).Size(w, h).ZIndex(95).
		Background(pal.popover).Radius(12).Border(1, pal.hairline).
		Shadow(0, 14, 34, -8, pal.cardShadow).Clip().Label(tl("快速打开频道"))
	if panel.OverlayShortcut(0, ui.KeyEscape) {
		a.closeBrowserQuickPanel()
		return
	}
	panel.Children(func() {
		ui.Row(c.Key("browser-quick-head")).Height(headH).Shrink(0).Padding(4, 14, 0, 14).AlignItems(ui.Center).Children(func() {
			ui.Text(c, tl("快速打开频道")).FontSize(11.5).FontWeight(boldWeight(600)).TextColor(pal.muted).SingleLine()
		})
		ui.Scroll(c.Key("browser-quick-list")).Grow(1).Shrink(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c.Key("browser-quick-rows")).FillWidth().Padding(0, 6, padH, 6).Children(func() {
				for _, m := range first {
					a.browserQuickRow(c, m, rowH)
				}
				if q.more {
					ui.Box(c).Height(1).Margin(4, 8, 4, 8).Background(pal.hairline).Shrink(0)
					for _, m := range rest {
						a.browserQuickRow(c, m, rowH)
					}
				}
			})
		})
		if len(rest) == 0 {
			return
		}
		ui.Box(c.Key("browser-quick-foot")).FillWidth().Height(footH).Shrink(0).Padding(5, 6).
			BorderWidth(1, 0, 0, 0).BorderColor(pal.hairline).Children(func() {
			label := onOff(q.more, "收起", "更多频道")
			b := ui.ButtonBase(c.Key("browser-quick-more")).Row().FillWidth().FillHeight().Gap(5).Radius(8).
				Center().FocusRing(false).Label(tl(label))
			if b.Hovered() {
				b.Background(pal.hover)
			}
			b.Children(func() {
				ui.Text(c, tl(label)).FontSize(12.5).FontWeight(500).TextColor(pal.text).SingleLine()
				ui.Icon(c, onOff(q.more, iconChevronUp, iconChevronDown)).Size(12, 12).TextColor(pal.muted)
			})
			if b.Clicked() {
				q.more = !q.more
				a.redraw()
			}
		})
	})
}

// browserQuickRow is channel m in the panel: a click opens it in a new tab,
// its pin keeps it in front.
func (a *app) browserQuickRow(c *ui.Context, m appMode, height float32) {
	id := m.String()
	name := a.modeAboutOf(m).short
	row := ui.Row(c.Key("browser-quick-"+id)).FillWidth().Height(height).Shrink(0).
		Padding(0, 5, 0, 8).Gap(4).Radius(8).AlignItems(ui.Center)
	if row.Hovered() {
		row.Background(pal.hover)
	}
	row.Children(func() {
		open := ui.ButtonBase(c.Key("browser-quick-open-" + id)).Row().Grow(1).Shrink(1).MinWidth(0).FillHeight().
			Gap(10).AlignItems(ui.Center).FocusRing(false).Label(tl("在新标签页打开" + name))
		open.Children(func() {
			if bmp := a.modeLogo(m); bmp != nil {
				ui.Image(c, bmp).Size(20, 20).Radius(5).Fit(ui.Contain).Shrink(0)
			} else {
				ui.Icon(c, iconCompass).Size(18, 18).TextColor(pal.muted).Shrink(0)
			}
			ui.Text(c, tl(name)).FontSize(13).FontWeight(500).TextColor(pal.strong).
				SingleLine().Grow(1).Shrink(1).MinWidth(0)
		})
		if open.Clicked() {
			a.closeBrowserQuickPanel()
			a.quickOpenMode(m)
			return
		}
		pinned := slices.Contains(a.browser.quickPins, id)
		label := onOff(pinned, "取消固定"+name, "把"+name+"固定在前面")
		if iconButton(c.Key("browser-quick-pin-"+id), onOff(pinned, iconPinFilled, iconPin), 13,
			onOff(pinned, pal.accent, pal.faint), label).Tooltip(tl(label)).Clicked() {
			a.toggleBrowserQuickPin(id)
		}
	})
}
