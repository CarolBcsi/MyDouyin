package app

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/plugin"
)

func TestComicWheelSettings(t *testing.T) {
	t.Parallel()
	a := newBrowserChromeTestApp()
	if a.current().ComicWheelZoom {
		t.Fatal("comic zoom should be opt-in")
	}
	a.openSettings(settingsLook)
	tt := newTester(a)
	tt.Frame()
	clickScrolled(t, tt, "Ctrl")
	tt.Frame()
	clickScrolled(t, tt, "漫画滚轮缩放开关")
	tt.Frame()
	if a.current().ComicWheelZoom || a.browser.wheelKey != browserWheelCtrl || !tt.HasText("请先将滚轮切换标签页改为 Alt、Shift 或关闭") {
		t.Fatal("expected a conflict notice without changing Ctrl")
	}
	clickScrolled(t, tt, "Alt")
	tt.Frame()
	clickScrolled(t, tt, "漫画滚轮缩放开关")
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	shot(t, tt, "comic-settings.png")
	clickScrolled(t, tt, "Ctrl")
	tt.Frame()
	if !a.current().ComicWheelZoom || a.browser.wheelKey != browserWheelAlt || !tt.HasText("漫画滚轮缩放已使用 Ctrl，请选 Alt、Shift 或先关闭漫画滚轮缩放") {
		t.Fatal("Ctrl displaced comic zoom or no notice was shown")
	}
	clickScrolled(t, tt, "Shift")
	tt.Frame()
	if !a.current().ComicWheelZoom || a.browser.wheelKey != browserWheelShift {
		t.Fatal("Shift should coexist with comic zoom")
	}
	file := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(file, []byte(`{"comicWheelZoom":true,"browserWheelSwitchKey":"ctrl"}`), 0600); err != nil {
		t.Fatal(err)
	}
	a.loadSettings(file)
	if a.current().ComicWheelZoom || a.browser.wheelKey != browserWheelCtrl {
		t.Fatal("conflicting saved settings should preserve the existing Ctrl tab binding")
	}
}

func TestComicWheelZoom(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(file, []byte(`{"comicWheelZoom":true,"wheelZoom":true,"uiScale":1.2}`), 0600); err != nil {
		t.Fatal(err)
	}
	a := &app{}
	a.loadSettings(file)
	p, r := comicTestReader(360, 480)
	pg := &pluginPage{kind: pluginPageComicReader, comicReader: r}
	tt := ui.NewTester(func(c *ui.Context) {
		a.windowZoomKeys(c, false)
		ui.Box(c).Fill().HandleInput(a.windowWheel).Children(func() { a.pluginComicReaderView(c, p, pg) })
	}, 960, 600)
	wheel := func(mod ui.Modifiers, dy float32) {
		tt.HoldModifiers(mod)
		tt.Wheel(480, 300, 0, dy)
		tt.HoldModifiers(0)
		tt.Frame()
	}
	tt.Frame()
	tt.Scroll(480, 300, 0, 1900)
	tt.Frame()
	page := r.pageIdx
	y := r.scroll.Y
	wheel(ui.Ctrl, -120)
	if !tt.HasText("70%") || r.scroll.Y <= y {
		t.Errorf("webtoon did not show the new width or scale the reading offset %g -> %g", y, r.scroll.Y)
	}
	shot(t, tt, "comic-webtoon.png")
	if page == 0 || r.pageIdx != page || a.comicWebtoonWidthPctValue() != 70 || a.zoomScale() != 1.2 {
		t.Errorf("webtoon page %d -> %d, width %d, UI %g", page, r.pageIdx, a.comicWebtoonWidthPctValue(), a.zoomScale())
	}
	wheel(ui.Cmd, 120)
	if a.comicWebtoonWidthPctValue() != 65 || r.scroll.Y < y-1 || r.scroll.Y > y+1 {
		t.Error("reverse wheel did not restore webtoon width")
	}
	for _, mode := range []comicReadMode{comicReadSingle, comicReadDual} {
		p.comic.readMode = mode
		tt.Frame()
		fit := tt.Image().At(250, 300)
		for range 2 {
			wheel(ui.Ctrl, -120)
		}
		if !tt.HasText("150%") || a.zoomScale() != 1.2 || tt.Image().At(250, 300) == fit {
			t.Errorf("mode %d: zoom missing or UI scaled: %g, %q", mode, a.zoomScale(), tt.Texts())
		}
		shot(t, tt, map[comicReadMode]string{comicReadSingle: "comic-single.png", comicReadDual: "comic-dual.png"}[mode])
		before := tt.Image().At(400, 300)
		tt.Press(380, 300)
		tt.Move(420, 370)
		tt.Release(420, 370)
		tt.Frame()
		if before == tt.Image().At(400, 300) || !r.toolbarVisible || r.pageIdx != page {
			t.Errorf("mode %d: dragging did not pan or triggered a click", mode)
		}
		tt.Key(onOff(mode == comicReadSingle, ui.Ctrl, ui.Cmd), ui.Key0)
		tt.Frame()
		if !tt.HasText("100%") || a.zoomScale() != 1.2 || tt.Image().At(250, 300) != fit {
			t.Errorf("mode %d: reset failed, UI %g", mode, a.zoomScale())
		}
		tt.Advance(wheelZoomBadgeTime + time.Millisecond)
		tt.Frame()
		if tt.HasText("100%") {
			t.Error("zoom badge stayed visible")
		}
		tt.Key(0, ui.KeyRight)
		tt.Frame()
		if r.pageIdx <= page {
			t.Error("page turn did not advance")
		}
		tt.Key(0, ui.KeyLeft)
		tt.Frame()
	}
}

// comicTestReader is a reader open at the first of 6 pages w by h px.
func comicTestReader(w, h int) (*pluginApp, *pluginComicReaderState) {
	p := &pluginApp{id: "comic", img: &images{m: map[string]*picture{}}}
	r := &pluginComicReaderState{jumpToPage: -1, toolbarVisible: true, bookTitle: "缩放测试"}
	for i := range 6 {
		name := fmt.Sprint(i)
		im := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				c := color.RGBA{uint8(60 + i*24), uint8(80 + x/3), uint8(100 + y/4), 255}
				if x%120 < 3 || y%160 < 3 {
					c = color.RGBA{245, 240, 210, 255}
				}
				im.SetRGBA(x, y, c)
			}
		}
		p.img.m["@read:"+name] = &picture{bmp: ui.NewBitmap(im)}
		r.chapter.Pages = append(r.chapter.Pages, plugin.ComicPage{Index: i, URL: name})
	}
	return p, r
}
