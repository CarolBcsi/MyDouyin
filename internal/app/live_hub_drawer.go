package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	livepkg "douyin/internal/live"
)

// 快速换台 (#1105): in 全屏 and 网页全屏, where the follow list is hidden, the
// pointer resting at the stage's right edge slides the followed rooms out
// over the picture, rooms on air first; a click plays one in the cell on
// screen, staying full screen, and the list slides back once the pointer has
// left it. The left edge stays the mode switcher's (edgeDock); the rest
// asked for keeps a pointer crossing to 互动 from calling it.

const (
	liveDrawerWidth  = 288
	liveDrawerEdge   = 6                      // the strip at the stage's right edge that calls it
	liveDrawerTop    = 56                     // below the floating cell header
	liveDrawerBottom = liveCellBarHeight + 12 // above the cell bar
	liveDrawerDwell  = dockDwell
	liveDrawerLinger = 400 * time.Millisecond
)

type liveDrawer struct {
	open   bool
	edgeAt time.Time // when the pointer came to the edge; zero away from it
	leftAt time.Time // when the pointer left the open drawer; zero while on it
	list   ui.ListState
}

// track opens the drawer for the pointer resting liveDrawerDwell at the right
// edge, between the header and the bar, of a stage w by h, and closes it
// liveDrawerLinger after the pointer leaves it. It returns how long until it
// opens or closes, if it is to.
func (d *liveDrawer) track(now time.Time, px, py, w, h float32, over bool) time.Duration {
	if !d.open {
		if !over || px < w-liveDrawerEdge || py <= liveDrawerTop || py >= h-liveDrawerBottom {
			d.edgeAt = time.Time{}
			return 0
		}
		if d.edgeAt.IsZero() {
			d.edgeAt = now
		}
		if rest := now.Sub(d.edgeAt); rest < liveDrawerDwell {
			return liveDrawerDwell - rest
		}
		d.open, d.edgeAt, d.leftAt = true, time.Time{}, time.Time{}
		return 0
	}
	if over && px >= w-liveDrawerWidth {
		d.leftAt = time.Time{}
		return 0
	}
	if d.leftAt.IsZero() {
		d.leftAt = now
	}
	if gone := now.Sub(d.leftAt); gone < liveDrawerLinger {
		return liveDrawerLinger - gone
	}
	d.open = false
	return 0
}

// drawerChannels are the followed rooms, local and the accounts', on air
// first, then pinned, then in the list's order; the sidebar's filters,
// hidden with it, don't apply.
func (l *liveApp) drawerChannels() []livepkg.Channel {
	if l.follows == nil {
		return nil
	}
	all := slices.DeleteFunc(append(l.follows.List(), l.accountChannels()...), func(ch livepkg.Channel) bool {
		return !livepkg.IsLivePlatform(ch.Platform)
	})
	slices.SortStableFunc(all, func(a, b livepkg.Channel) int {
		stA, _ := l.roomStatus(a)
		stB, _ := l.roomStatus(b)
		if r := liveStateRank(stA.State) - liveStateRank(stB.State); r != 0 {
			return r
		}
		switch {
		case a.Pinned == b.Pinned:
			return 0
		case a.Pinned:
			return -1
		}
		return 1
	})
	return all
}

// drawerSlot is the cell the drawer switches: the one full screen, else
// the one in focus.
func (l *liveApp) drawerSlot() int {
	if l.maximizedSlot >= 0 && l.maximizedSlot < l.layout.visibleCount() {
		return l.maximizedSlot
	}
	return l.focusedPlaySlot()
}

// liveSwitchDrawer is 快速换台 over wrap, the stage the cells fill.
func (a *app) liveSwitchDrawer(c *ui.Context, l *liveApp, wrap ui.Element) {
	d := &l.drawer
	px, py, over := wrap.PointerPosition()
	bounds := wrap.Bounds()
	if wait := d.track(c.Now(), px, py, bounds.W, bounds.H, over && !l.drag.on); wait > 0 {
		c.After(wait)
	}
	hidden := float32(-liveDrawerWidth - 16)
	x := wrap.AnimateTo("live-drawer-x", onOff(d.open, float32(0), hidden), ui.Animation{Duration: 180 * time.Millisecond})
	if !d.open && x <= hidden+1 {
		return
	}
	slot := l.drawerSlot()
	cur := l.cells[slot]
	channels := l.drawerChannels()
	onAir := 0
	for _, ch := range channels {
		if st, _ := l.roomStatus(ch); st.State == livepkg.StateLive {
			onAir++
		}
	}
	panel := ui.Column(c.Key("live-drawer")).Absolute().Right(x).Top(liveDrawerTop).Bottom(liveDrawerBottom).Width(liveDrawerWidth).
		Radius(10).Clip().Background(ui.RGBA(14, 16, 22, 0.9)).Border(1, ui.RGBA(255, 255, 255, 0.1))
	if !d.open {
		panel.PassThrough()
	}
	panel.Children(func() {
		ui.Row(c).Height(40).PaddingX(14).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, tl("快速换台")).FontSize(13.5).FontWeight(boldWeight(700)).TextColor(white).SingleLine().Grow(1)
			if onAir > 0 {
				ui.Box(c).Size(6, 6).Radius(3).Background(ui.Hex("#10b981"))
				ui.Text(c, tl(fmt.Sprintf("%d 个直播中", onAir))).FontSize(11.5).TextColor(ui.RGBA(255, 255, 255, 0.7)).SingleLine()
			}
		})
		ui.Box(c).Height(1).Background(ui.RGBA(255, 255, 255, 0.08))
		if len(channels) == 0 {
			ui.Text(c, tl("还没有关注主播")).FontSize(12).TextColor(ui.RGBA(255, 255, 255, 0.6)).Padding(16, 14)
			return
		}
		ui.List(c.Key("live-drawer-list"), &d.list, len(channels), func(i int) {
			a.liveDrawerRow(c, l, slot, cur, channels[i])
		}).Grow(1).Padding(6)
	})
}

func (a *app) liveDrawerRow(c *ui.Context, l *liveApp, slot int, cur *liveCell, ch livepkg.Channel) {
	st, _ := l.roomStatus(ch)
	current := cur.hasRoom() && cur.platform == ch.Platform && livepkg.SameRoomID(ch.Platform, cur.roomID, ch.RoomID)
	isLive := st.State == livepkg.StateLive
	b := ui.ButtonBase(c.Key("live-drawer-room:" + ch.ID)).Row().Height(52).PaddingX(8).Gap(10).Radius(8).
		AlignItems(ui.Center).FocusRing(false).Label(rawStr(ch.Name))
	switch {
	case current:
		b.Background(pal.accent.Alpha(0.22)).Border(1, pal.accent.Alpha(0.6))
	case b.Hovered():
		b.Background(ui.RGBA(255, 255, 255, 0.1))
	}
	b.Children(func() {
		ui.Box(c).Size(34, 34).Shrink(0).Children(func() {
			var face *ui.Bitmap
			if st.Avatar != "" && l.img != nil {
				face = l.img.getSized(st.Avatar, avatarEdge)
			}
			if face != nil {
				ui.Image(c, face).Size(34, 34).Radius(17).Fit(ui.Cover).Opacity(onOff(isLive || current, float32(1), 0.6))
				livePlatformBadge(c, ch.Platform, 14).Absolute().Right(-2).Bottom(-2)
			} else {
				ui.Image(c, livePlatformLogo(ch.Platform)).Size(34, 34).Fit(ui.Contain).Opacity(onOff(isLive || current, float32(1), 0.6))
			}
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			rawText(c, firstNonEmptyStr(ch.Name, st.Anchor, "#"+ch.RoomID)).FontSize(12.5).FontWeight(boldWeight(600)).
				TextColor(onOff(isLive || current, white, ui.RGBA(255, 255, 255, 0.6))).SingleLine()
			sub := strings.TrimSpace(st.Title)
			if st.Category != "" {
				sub = strings.TrimSpace(st.Category + " · " + sub)
			}
			rawText(c, firstNonEmptyStr(sub, livePlatformLabel(ch.Platform))).FontSize(11).
				TextColor(ui.RGBA(255, 255, 255, 0.5)).SingleLine()
		})
		switch {
		case current:
			ui.Text(c, tl("正在看")).FontSize(10.5).FontWeight(boldWeight(700)).TextColor(pal.accent).SingleLine().Shrink(0)
		case isLive:
			ui.Row(c).Gap(4).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Box(c).Size(6, 6).Radius(3).Background(ui.Hex("#10b981"))
				ui.Text(c, tl("直播中")).FontSize(10.5).TextColor(ui.Hex("#34d399")).SingleLine()
			})
		case st.State == livepkg.StateReplay:
			ui.Text(c, tl("轮播")).FontSize(10.5).TextColor(ui.Hex("#f59e0b")).SingleLine().Shrink(0)
		case st.State == livepkg.StateOffline:
			ui.Text(c, tl("未开播")).FontSize(10.5).TextColor(ui.RGBA(255, 255, 255, 0.4)).SingleLine().Shrink(0)
		}
	})
	if b.Clicked() && !current {
		a.liveOpenVideoInSlot(slot, l.channelDrag(ch))
	}
}
