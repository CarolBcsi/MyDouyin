package app

import (
	"fmt"
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// comicReaderApp shows a reader as the app does, on top of its plugin's
// pages, with the app's Escape.
func comicReaderApp(t *testing.T, mode comicReadMode) (*app, *pluginComicReaderState, *ui.Tester) {
	t.Helper()
	a := &app{mode: pluginMode("comic"), activePluginID: "comic"}
	p, r := comicTestReader(900, 1200)
	p.comic.readMode = mode
	p.stack = []*pluginPage{{kind: pluginPageComicReader, comicReader: r}}
	a.plugins = map[string]*pluginApp{"comic": p}
	tt := ui.NewTester(func(c *ui.Context) {
		if c.Shortcut(0, ui.KeyEscape) {
			a.escape()
		}
		if top := p.top(); top != nil {
			a.pluginComicReaderView(c, p, top)
		}
	}, 1280, 800)
	tt.Frame()
	return a, r, tt
}

// #1415: a double click zooms at the pointer and another puts the page back;
// neither turns a page nor takes the toolbar away.
func TestComic1415DoubleClickZooms(t *testing.T) {
	for _, mode := range []comicReadMode{comicReadSingle, comicReadDual} {
		for _, x := range []float32{250, 640, 1000} { // each click zone
			t.Run(fmt.Sprintf("%d/%v", mode, x), func(t *testing.T) {
				_, r, tt := comicReaderApp(t, mode)
				r.pageIdx = 2
				tt.Frame()
				double := func() {
					tt.ClickAt(x, 500)
					tt.Advance(120 * time.Millisecond)
					tt.ClickAt(x, 500)
					tt.Advance(time.Second)
					tt.Frame()
				}
				under := tt.Image().At(int(x), 500)
				double()
				if r.zoom.pagePct != comicTapZoomPct || r.pageIdx != 2 || !r.toolbarVisible {
					t.Fatalf("zoom %d%%, page %d, toolbar %v", r.zoom.pagePct, r.pageIdx, r.toolbarVisible)
				}
				if got := tt.Image().At(int(x), 500); !nearColor(got, under) {
					t.Errorf("the point clicked moved: %v, was %v", got, under)
				}
				pan := r.zoom.pan
				tt.Press(x, 500)
				tt.Move(x+30, 460)
				tt.Release(x+30, 460)
				tt.Advance(time.Second)
				tt.Frame()
				if r.zoom.pan == pan || r.pageIdx != 2 {
					t.Errorf("a drag left the pan at %v, page %d", r.zoom.pan, r.pageIdx)
				}
				double()
				if r.zoom.pagePct > 100 || r.pageIdx != 2 {
					t.Errorf("after the second double click: zoom %d%%, page %d", r.zoom.pagePct, r.pageIdx)
				}
			})
		}
	}
}

// #1415: a click turns the page within comicTapWait of its press, and clicks
// slower than a double click each turn one.
func TestComic1415ClickStillTurnsPages(t *testing.T) {
	_, r, tt := comicReaderApp(t, comicReadSingle)
	tt.ClickAt(1100, 500)
	tt.Frame()
	if r.pageIdx != 0 {
		t.Fatal("the page turned before a double click could follow")
	}
	tt.Advance(comicTapWait)
	tt.Frame()
	if r.pageIdx != 1 {
		t.Fatalf("page %d after a click, want 1", r.pageIdx)
	}
	for range 2 {
		tt.ClickAt(1100, 500)
		tt.Advance(comicTapWait + 20*time.Millisecond)
		tt.Frame()
	}
	if r.pageIdx != 3 || r.zoom.pagePct > 100 {
		t.Fatalf("page %d, zoom %d%% after two slow clicks", r.pageIdx, r.zoom.pagePct)
	}
	tt.Press(1100, 500) // held past the wait: no more of it
	tt.Advance(comicTapWait + 100*time.Millisecond)
	tt.Release(1100, 500)
	tt.Frame()
	if r.pageIdx != 4 {
		t.Fatalf("page %d after a slow press, want 4", r.pageIdx)
	}

	// A double click right after a slower click, which the system counts
	// as the second and third of one run.
	tt.ClickAt(200, 500)
	tt.Advance(comicTapWait + 20*time.Millisecond)
	tt.ClickAt(200, 500)
	tt.Advance(100 * time.Millisecond)
	tt.ClickAt(200, 500)
	tt.Advance(time.Second)
	tt.Frame()
	if r.pageIdx != 3 || r.zoom.pagePct != comicTapZoomPct {
		t.Fatalf("page %d, zoom %d%% after a click and a double click", r.pageIdx, r.zoom.pagePct)
	}
}

func nearColor(a, b color.Color) bool {
	ar, ag, ab, _ := a.RGBA()
	br, bg, bb, _ := b.RGBA()
	near := func(x, y uint32) bool { return max(x, y)-min(x, y) <= 4<<8 }
	return near(ar, br) && near(ag, bg) && near(ab, bb)
}

// #1415: full screen from the toolbar or the key hides the toolbar until the
// pointer is at the top (#1436) and gives the page its room; Escape and
// closing the reader leave it.
func TestComic1415FullScreen(t *testing.T) {
	for _, mode := range []comicReadMode{comicReadWebtoon, comicReadSingle, comicReadDual} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			a, r, tt := comicReaderApp(t, mode)
			r.tocOpen = true
			tt.Frame()
			if err := tt.Click("全屏"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !a.fullScreen() || a.theater {
				t.Fatalf("full screen %v, 网页全屏 %v", a.fullScreen(), a.theater)
			}
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
			if r.tocOpen || !a.fullScreen() {
				t.Fatal("Escape should close the contents before full screen")
			}
			tt.Move(640, 500)
			tt.Frame()
			tt.Advance(controlsHideAfter + time.Second)
			tt.Frame()
			if _, ok := tt.Find("目录"); ok {
				t.Error("the toolbar stayed with the pointer at rest")
			}
			tt.Move(660, 4)
			tt.Frame()
			if _, ok := tt.Find("退出全屏"); !ok {
				t.Error("the pointer at the top did not bring the toolbar back")
			}
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
			if a.fullScreen() {
				t.Fatal("Escape did not leave full screen")
			}
			if len(a.activePlugin().stack) != 1 {
				t.Fatal("Escape closed the reader along with full screen")
			}
			tt.Key(0, ui.KeyH)
			tt.Frame()
			if !a.fullScreen() {
				t.Fatal("the full screen key did nothing")
			}
			a.pluginPop()
			if a.fullScreen() || a.theater {
				t.Error("closing the reader left the window full screen")
			}
		})
	}
}

// #1415: the two pages of a spread meet in the middle of the screen.
func TestComic1415SpreadMeetsInTheMiddle(t *testing.T) {
	a, _, tt := comicReaderApp(t, comicReadDual)
	for _, full := range []bool{false, true} {
		a.setFullScreen(full)
		tt.SetSize(1920, 1080)
		tt.Frame()
		img := tt.Image()
		bg := img.At(5, 600)
		for _, x := range []int{955, 965} {
			if img.At(x, 600) == bg {
				t.Errorf("full screen %v: background at %d, beside the middle", full, x)
			}
		}
	}
}

// #1415: a strip stays at the page being read as full screen widens it.
func TestComic1415StripKeepsItsPage(t *testing.T) {
	a, r, tt := comicReaderApp(t, comicReadWebtoon)
	tt.Scroll(640, 500, 0, 3200)
	tt.Frame()
	page := r.pageIdx
	if page == 0 {
		t.Fatal("the strip did not scroll")
	}
	for _, size := range [][2]int{{1920, 1080}, {1280, 800}} {
		a.comicToggleFullScreen()
		tt.SetSize(size[0], size[1])
		tt.Frame()
		tt.Frame()
		if r.pageIdx != page {
			t.Errorf("at %v the strip is at page %d, was %d", size, r.pageIdx, page)
		}
	}
}
