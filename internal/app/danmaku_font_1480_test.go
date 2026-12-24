package app

import (
	"testing"
	"time"

	"douyin/internal/dy"
	"github.com/egoist/mygo/ui"
)

// #1480: bullet comments are set in the 界面字体 chosen, their counts too, and
// those shaped and drawn already follow a change of it.
func TestDanmaku1480FollowsUIFont(t *testing.T) {
	t.Parallel()
	const text = "iiii 弹幕 WWWW"
	width := func(family string) float32 {
		w, _ := ui.ShapeText(text, ui.Font{Family: family, Size: dmSize, Weight: dmWeightBold}, 0).Size()
		return w
	}
	mono := resolveUIFont("monospace")
	if width(mono) == width("") || width(mono) == width(appFont) {
		t.Skip("no monospace font here to tell from the default")
	}

	p := stub("推荐", 1)
	p.list[0].v.Duration = time.Minute
	p.list[0].danmaku = []dy.Danmaku{{At: 0, Text: text}}
	a := withRoots(&app{pages: []*page{p}})
	tt := newTester(a)
	tt.Frame()
	if got, want := a.danmakuText(text).w, width(appFont); got != want {
		t.Fatalf("default font: %v wide, want the interface's %v", got, want)
	}
	pill, count := a.danmakuBadge(12).w, a.danmakuCount(12).w
	tt.Image()

	a.setUIFont("monospace")
	tt.Frame()
	if got, want := a.danmakuText(text).w, width(mono); got != want {
		t.Fatalf("after the change: %v wide, want %v", got, want)
	}
	if a.danmakuBadge(12).w == pill || a.danmakuCount(12).w == count {
		t.Fatal("the counts of merged comments kept the font before")
	}

	a.setUIFont("")
	tt.Frame()
	if got, want := a.danmakuText(text).w, width(appFont); got != want {
		t.Fatalf("back to the default: %v wide, want %v", got, want)
	}
}

// 小窗 draws bullet comments while the main window builds no frame, so it takes
// up a changed font by itself.
func TestDanmaku1480FontInPip(t *testing.T) {
	font := ui.Font{Size: dmSize, Weight: dmWeightBold}
	plain, _ := ui.ShapeText("iiii", font, 0).Size()
	font.Family = resolveUIFont("monospace")
	want, _ := ui.ShapeText("iiii", font, 0).Size()
	if want == plain {
		t.Skip("no monospace font here to tell from the default")
	}
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	a.danmakuText("iiii")
	a.setUIFont("monospace")
	ui.NewTester(a.pipView, 480, 270)
	if got := a.danmakuText("iiii").w; got != want {
		t.Fatalf("%v wide in 小窗, want %v", got, want)
	}
}
