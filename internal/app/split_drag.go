package app

import "github.com/egoist/mygo/ui"

// modeDrag is a mode dragged out of the brand menu or the edge dock to go
// beside the main pane: dropped on the side pane while 分屏 shows it, or on
// the window's right side while it does not.
type modeDrag struct{ mode appMode }

// modeDragTrack follows a modeDrag across frames. Its source goes as the
// drag starts, the menu closing, so the drag is known by the elements
// taking it: the window's root takes it anywhere (watch), as a drop doing
// nothing, so that one of them sees it each frame it lasts over the window.
type modeDragTrack struct {
	on   bool     // a mode was dragged over the window last frame
	cur  modeDrag // which
	seen bool     // this frame's, settled into on and cur
	next modeDrag
}

func (t *modeDragTrack) see(v modeDrag, over bool) {
	if over {
		t.seen, t.next = true, v
	}
}

// watch has the window's root take the modes dragged anywhere over it,
// dropping them to no effect, and see them there.
func (t *modeDragTrack) watch(root ui.Element) {
	t.see(ui.DragOver[modeDrag](root))
	ui.Drop[modeDrag](root)
}

// settle makes what this frame saw the drag and reports whether it changed,
// for the drop zone to show or go in the next frame.
func (t *modeDragTrack) settle() bool {
	changed := t.on != t.seen || t.cur != t.next
	t.on, t.cur, t.seen, t.next = t.seen, t.next, false, modeDrag{}
	return changed
}

// sideDrop is what dropping a mode beside the main pane does.
type sideDrop uint8

const (
	dropBeside sideDrop = iota // the mode goes in the side pane, the main pane as it is
	dropPin                    // the main pane's mode, playing, moves beside: 固定到分屏
	dropSwap                   // 抖音 or TikTok takes the main pane, whose long-video mode moves beside
	dropKeep                   // the mode is where it would go already
	dropRefuse                 // the mode cannot go there
)

// sideDropOf is what dropping m beside the main pane does, and what the
// drop target says of it. 抖音 and TikTok share one short-video state
// (swapVideoState), so they play in the main pane only, and never both.
func (a *app) sideDropOf(m appMode) (sideDrop, string) {
	title := a.modeTitle(m)
	mainTitle := a.modeTitle(a.mode)
	switch {
	case a.split.on && m == a.split.side:
		return dropKeep, title + " 已在副栏"
	case m == a.mode && !sideable(m):
		return dropKeep, title + " 已在主栏"
	case m == a.mode:
		if a.movable(m) {
			return dropPin, onOff(m == modeFanqie, "把主栏的 "+title+" 放到副栏", "把主栏在播的 "+title+" 挪到副栏")
		}
		return dropRefuse, title + " 现在没有在播：先在主栏打开视频"
	case sideable(m) && a.split.on:
		return dropBeside, "副栏换成 " + title
	case sideable(m):
		return dropBeside, title + " 放副栏，主栏不变"
	case sideable(a.mode):
		return dropSwap, title + " 放主栏，" + mainTitle + " 移入副栏"
	case (m == modeDouyin && a.mode == modeTikTok) || (m == modeTikTok && a.mode == modeDouyin):
		return dropRefuse, "抖音与 TikTok 共用短视频引擎，暂不能同时分屏"
	}
	return dropRefuse, title + " 仅支持在主栏使用，暂不能与 " + mainTitle + " 同时分屏"
}

// dropMode does what sideDropOf says of m, dropped beside the main pane.
func (a *app) dropMode(m appMode) {
	act, say := a.sideDropOf(m)
	switch act {
	case dropBeside, dropPin:
		if !a.split.on { // splitOpen would choose the side itself, and leaves MyFanqie in the main pane
			a.split.on, a.split.zoomed, a.split.sideMuted, a.split.sideVolumeSet = true, false, false, false
			a.split.setSide(modeNone)
		}
		if act == dropPin {
			a.splitPin()
		} else {
			a.splitSetSide(m)
		}
	case dropSwap:
		a.splitSwapIn(m)
	case dropRefuse:
		a.toast = say
	}
}

// splitSwapIn puts m, 抖音 or TikTok, in the main pane, and the long-video
// mode there beside it, playing on as 固定到分屏 moves it.
func (a *app) splitSwapIn(m appMode) {
	if m == modeTikTok && a.ensureTikTokClient() == nil {
		return // its toast says why; switchMode would leave the main pane's mode on both sides
	}
	out := a.mode
	if out == modeLive {
		a.liveDetachCellSurfaces()
	}
	if !a.split.on {
		a.split.on, a.split.zoomed = true, false
		a.split.setSide(modeNone)
	}
	leftYT := false
	if old := a.split.side; old != modeNone {
		a.suspendMode(old)
		leftYT = old == modeYouTube
	}
	a.split.setSide(out) // as loud as it played in the main pane
	a.split.sideMuted, a.split.sideVolumeSet, a.split.picker.open = a.muted, false, false
	if leftYT {
		a.ytWeb.touch()
	}
	a.switchMode(m) // leaves out alone: it is the side now
	a.syncSplitWindowTitle()
}

// modeDropZone, while a mode is dragged over the window with 分屏 off (or
// popped out into the detached secondary window), is the window's right side
// taking it, to open 分屏 or update the secondary window with it there.
func (a *app) modeDropZone(c *ui.Context) {
	if !a.dragTrack.on || (a.split.on && !a.split.detached) {
		return
	}
	w, _ := c.Size()
	zone := ui.Box(c.Key("mode-drop-zone")).Absolute().Top(0).Bottom(0).Right(0).Width(w * 0.38).ZIndex(80).Label(tl("分屏放置区"))
	v, over := ui.DragOver[modeDrag](zone)
	a.dragTrack.see(v, over)
	if v, ok := ui.Drop[modeDrag](zone); ok {
		a.dropMode(v.mode)
		return
	}
	zone.Children(func() { a.dropHint(c, a.dragTrack.cur.mode, pal, over) })
}

// dropHint covers a drop target with what dropping m there does, in the
// colors t of what it covers: brighter while m is over it.
func (a *app) dropHint(c *ui.Context, m appMode, t palette, over bool) {
	act, say := a.sideDropOf(m)
	takes := act != dropKeep && act != dropRefuse
	title := a.modeTitle(m)
	head := "拖到这里开启分屏 · " + title
	if a.split.on {
		if a.split.detached {
			head = "放到副屏窗口 · " + title
		} else {
			head = "放到副栏 · " + title
		}
	}
	ink := onOff(takes, t.accent, t.muted)
	fill, edge := float32(0.78), float32(0.45)
	if over {
		fill, edge = 0.95, 0.95
	}
	ui.Box(c.Key("mode-drop-hint")).Absolute().Top(0).Left(0).Right(0).Bottom(0).Padding(12).PassThrough().Children(func() {
		ui.Column(c).Fill().Center().Gap(10).Padding(20).Radius(16).Background(t.bg.Alpha(fill)).Border(2, ink.Alpha(edge)).Children(func() {
			ui.Image(c, a.modeLogo(m)).Size(44, 44).Opacity(onOff[float32](takes, 1, 0.5))
			ui.Text(c, tl(head)).FontSize(15).FontWeight(boldWeight(700)).TextColor(t.strong).TextAlign(ui.Center)
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, onOff(takes, iconLayers, iconClose)).Size(14, 14).TextColor(ink)
				ui.Text(c, tl(say)).FontSize(12.5).TextColor(onOff(takes, t.text, t.muted)).TextAlign(ui.Center).Shrink(1)
			})
		})
	})
}
