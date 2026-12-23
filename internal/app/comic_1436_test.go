package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

var windowsBar1436 = ui.TitleBar{Height: 56, Right: 138, Bottom: 32}

// #1436: Windows' minimize, maximize and close lay over the toolbar's last
// buttons, 全屏 among them, and over the button that brings it back.
func TestComic1436ToolbarClearsWindowButtons(t *testing.T) {
	for _, mode := range []comicReadMode{comicReadWebtoon, comicReadSingle, comicReadDual} {
		for _, w := range []int{1280, 960} {
			t.Run(fmt.Sprintf("%d/%d", mode, w), func(t *testing.T) {
				a, r, tt := comicReaderApp(t, mode)
				tt.SetSize(w, 800)
				tt.SetTitleBar(windowsBar1436)
				tt.Frame()
				edge := float32(w) - windowsBar1436.Right
				at := edge
				for _, name := range []string{"收起工具栏", "全屏", "目录", "下一话", "上一话", "左开"} {
					b, ok := tt.Find(name)
					if !ok || b.X+b.W > at {
						t.Errorf("%s is at %+v, %v, want it left of %g", name, b, ok, at)
					}
					at = b.X
				}
				r.toolbarVisible = false
				tt.Frame()
				if b, ok := tt.Find("显示工具栏"); !ok || b.X+b.W > edge {
					t.Errorf("显示工具栏 is at %+v, %v, under the window's buttons", b, ok)
				}
				r.toolbarVisible = true
				a.setFullScreen(true) // which has none
				tt.SetTitleBar(ui.TitleBar{})
				tt.Move(float32(w)/2, 3)
				tt.Frame()
				if b, ok := tt.Find("退出全屏"); !ok || b.X+b.W < edge {
					t.Errorf("退出全屏 is at %+v, %v, still keeping clear of buttons not there", b, ok)
				}
			})
		}
	}
}

// #1436: moving over the pages of a full screen leaves the toolbar away; the
// top edge brings it up for as long as the pointer is on it.
func TestComic1436FullScreenToolbarAtTheEdge(t *testing.T) {
	for _, mode := range []comicReadMode{comicReadWebtoon, comicReadSingle, comicReadDual} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			a, _, tt := comicReaderApp(t, mode)
			a.setFullScreen(true)
			shown := func(x, y float32) bool {
				tt.Move(x, y)
				tt.Frame()
				_, ok := tt.Find("退出全屏")
				return ok
			}
			for _, y := range []float32{700, 400, 100, comicToolbarH - 4, comicBarEdge + 2} {
				if shown(640, y) {
					t.Errorf("the toolbar came up with the pointer at %g", y)
				}
			}
			if tt.Cursor() == ui.CursorNone {
				t.Error("the moving pointer is hidden")
			}
			if !shown(640, 2) || !shown(700, comicToolbarH-4) {
				t.Error("the toolbar is not up with the pointer on it")
			}
			tt.Advance(controlsHideAfter + time.Second)
			tt.Frame()
			if _, ok := tt.Find("退出全屏"); !ok {
				t.Error("the toolbar left the pointer resting on it")
			}
			if shown(700, comicToolbarH+10) {
				t.Error("the toolbar stayed as the pointer left")
			}
			tt.Advance(controlsHideAfter + time.Second)
			tt.Frame()
			if tt.Cursor() != ui.CursorNone {
				t.Error("the resting pointer shows")
			}
			if mode == comicReadWebtoon {
				return
			}
			tt.ClickAt(640, 500) // the middle, which a finger has instead of the edge
			tt.Advance(comicTapWait)
			tt.Frame()
			if _, ok := tt.Find("退出全屏"); !ok {
				t.Error("a click in the middle did not bring the toolbar up")
			}
		})
	}
}

func TestComic1436Keys(t *testing.T) {
	a, r, tt := comicReaderApp(t, comicReadSingle)
	for _, want := range []bool{true, false} {
		tt.Key(0, ui.KeyF11)
		tt.Frame()
		if a.fullScreen() != want {
			t.Fatalf("F11 left full screen %v", a.fullScreen())
		}
	}
	// Bound to 全屏 as well, it still acts once.
	a.bindKey(actFullscreen, 1, keyCombo{0, ui.KeyF11})
	tt.Key(0, ui.KeyF11)
	tt.Frame()
	if !a.fullScreen() {
		t.Error("F11 bound to 全屏 did not go to full screen")
	}

	p := a.activePlugin()
	detail := &pluginPage{kind: pluginPageComicDetail}
	p.stack = []*pluginPage{detail, {kind: pluginPageComicReader, comicReader: r}}
	p.settings.open = true // a dialog, whose fields take the key
	tt.Key(0, ui.KeyBackspace)
	if len(p.stack) != 2 {
		t.Fatal("Backspace closed the reader under a dialog")
	}
	p.settings.open = false
	tt.Frame()
	pop := ui.NewTester(func(c *ui.Context) {
		if top := p.top(); top.kind == pluginPageComicReader {
			a.pluginComicReaderView(c, p, top)
		}
	}, 1280, 800)
	pop.Frame()
	pop.Key(0, ui.KeyBackspace)
	pop.Frame()
	if len(p.stack) != 1 || p.top() != detail || a.fullScreen() {
		t.Errorf("Backspace left %d pages, full screen %v, want the comic's page", len(p.stack), a.fullScreen())
	}
}

// #1436: a press held still magnifies the page under the pointer, follows it,
// and puts the page back; it turns none.
func TestComic1436HoldMagnifies(t *testing.T) {
	for _, mode := range []comicReadMode{comicReadSingle, comicReadDual} {
		for _, x := range []float32{250, 640, 1000} { // each click zone
			t.Run(fmt.Sprintf("%d/%v", mode, x), func(t *testing.T) {
				_, r, tt := comicReaderApp(t, mode)
				r.pageIdx = 2
				tt.Frame()
				fit := tt.Image()
				pageAt := func(x, y int) bool { return nearColor(tt.Image().At(x, y), fit.At(x, y)) }
				tt.Press(x, 500)
				tt.Frame()
				tt.Advance(comicHoldWait - 20*time.Millisecond)
				tt.Frame()
				if r.zoom.pagePct > 100 {
					t.Fatal("it zoomed before the wait")
				}
				tt.Advance(40 * time.Millisecond)
				tt.Frame()
				tt.Advance(comicZoomEase / 3)
				tt.Frame()
				if z := r.zoom.shown.z; z <= 1 || z >= 2 {
					t.Errorf("a third into the zoom the page is at %g, want it on the way", z)
				}
				tt.Advance(comicZoomEase)
				tt.Frame()
				if r.zoom.shown.z != 2 || !pageAt(int(x), 500) {
					t.Fatalf("held: at %+v, or the point pressed moved", r.zoom.shown)
				}
				tt.Move(x+90, 420)
				tt.Frame()
				tt.Frame()
				if !pageAt(int(x)+90, 420) {
					t.Error("the page did not follow the pointer")
				}
				tt.Release(x+90, 420)
				tt.Frame()
				tt.Advance(time.Second)
				tt.Frame()
				if r.zoom.shown != (comicPose{z: 1}) || r.pageIdx != 2 || !r.toolbarVisible {
					t.Errorf("let go: at %+v, page %d, toolbar %v", r.zoom.shown, r.pageIdx, r.toolbarVisible)
				}
			})
		}
	}
}

// #1436: a drag is no hold, and a page zoomed by a double click still pans.
func TestComic1436DragIsNoHold(t *testing.T) {
	_, r, tt := comicReaderApp(t, comicReadSingle)
	r.pageIdx = 2
	tt.Press(640, 500)
	tt.Frame()
	tt.Move(660, 500)
	tt.Frame()
	tt.Advance(comicHoldWait * 2)
	tt.Frame()
	if r.zoom.pagePct > 100 {
		t.Error("a press that moved magnified")
	}
	tt.Release(660, 500)
	tt.Advance(time.Second)
	tt.Frame()

	page := r.pageIdx
	tt.ClickAt(640, 500)
	tt.Advance(100 * time.Millisecond)
	tt.ClickAt(640, 500)
	tt.Frame()
	tt.Advance(comicZoomEase / 3)
	tt.Frame()
	if z := r.zoom.shown.z; z <= 1 || z >= 2 {
		t.Errorf("a third into a double click's zoom the page is at %g", z)
	}
	tt.Advance(time.Second)
	tt.Frame()
	pan := r.zoom.pan
	tt.Press(640, 500)
	tt.Frame()
	tt.Advance(comicHoldWait * 2)
	tt.Move(680, 540)
	tt.Frame()
	tt.Release(680, 540)
	tt.Advance(time.Second)
	tt.Frame()
	if r.zoom.pagePct != comicTapZoomPct || r.zoom.pan != (ui.Point{X: pan.X + 40, Y: pan.Y + 40}) || r.pageIdx != page {
		t.Errorf("a slow drag of a zoomed page: %d%%, pan %v from %v, page %d", r.zoom.pagePct, r.zoom.pan, pan, r.pageIdx)
	}
}

// #1436: the wheel turns pages, and only those of 单页 and 双页. With Ctrl it
// is still the zoom's, or the window's.
func TestComic1436WheelTurnsPages(t *testing.T) {
	for _, tc := range []struct {
		mode comicReadMode
		step int
	}{{comicReadSingle, 1}, {comicReadDual, 2}} {
		a, r, tt := comicReaderApp(t, tc.mode)
		wheel := func(dy float32) int {
			tt.Wheel(640, 500, 0, dy)
			tt.Advance(200 * time.Millisecond)
			tt.Frame()
			return r.pageIdx
		}
		if got := wheel(120); got != tc.step {
			t.Errorf("mode %d: page %d after a notch down, want %d", tc.mode, got, tc.step)
		}
		if got := wheel(-120); got != 0 {
			t.Errorf("mode %d: page %d after a notch back up", tc.mode, got)
		}
		for range 5 { // spun
			tt.Wheel(640, 500, 0, 120)
		}
		tt.Frame()
		if r.pageIdx != tc.step {
			t.Errorf("mode %d: a spun wheel went to page %d", tc.mode, r.pageIdx)
		}
		tt.Advance(time.Second)
		page := r.pageIdx
		for _, zoom := range []bool{false, true} {
			a.comicWheelZoom = zoom
			tt.Frame()
			tt.HoldModifiers(ui.Ctrl)
			tt.Wheel(640, 500, 0, -120)
			tt.HoldModifiers(0)
			tt.Frame()
			if r.pageIdx != page || zoom != (r.zoom.pagePct > 100) {
				t.Errorf("mode %d: Ctrl and the wheel, zoom %v: page %d, %d%%", tc.mode, zoom, r.pageIdx, r.zoom.pagePct)
			}
		}
	}

	_, r, tt := comicReaderApp(t, comicReadWebtoon)
	tt.Wheel(640, 500, 0, 120)
	tt.Advance(time.Second)
	tt.Frame()
	if r.scroll.Y == 0 || r.scroll.Y > 300 {
		t.Errorf("a notch over a strip scrolled it to %g", r.scroll.Y)
	}
}
