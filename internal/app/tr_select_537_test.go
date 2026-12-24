package app

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"douyin/internal/dy"

	"github.com/egoist/mygo/ui"
)

func solidPNG(c color.RGBA) ([]byte, error) {
	m := image.NewRGBA(image.Rect(0, 0, 120, 160))
	for y := range 160 {
		for x := range 120 {
			m.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	err := png.Encode(&buf, m)
	return buf.Bytes(), err
}

// #537: trSelect popups outside dialogs (such as the search results page's
// 综合/视频/直播 selector) must paint an opaque popover background in both
// light and dark themes rather than inheriting the transparent window
// Background used for the native video hole.
func TestSearchTabSelectPopupOpaque(t *testing.T) {
	t.Parallel()
	green := color.RGBA{R: 0, G: 210, B: 90, A: 255}
	pngBytes, err := solidPNG(green)
	if err != nil {
		t.Fatal(err)
	}
	pics := make(chan func(), 64)
	img := newImages(func(string) ([]byte, error) { return pngBytes, nil }, func(fn func()) { pics <- fn })

	searchPage := &page{
		title: "搜索「猫」",
		query: "猫",
		grid:  true,
		done:  true,
	}
	for i := range 6 {
		searchPage.list = append(searchPage.list, &slot{
			v: dy.Video{
				ID:     "v" + string(rune('1'+i)),
				Desc:   "猫猫视频",
				Author: "作者",
				Cover:  "solid:green",
			},
		})
	}

	a := withRoots(&app{
		pages:  []*page{stub("推荐", 1), searchPage},
		posted: make(chan func(), 64),
		img:    img,
	})
	a.orbit.theme = "light"
	tt := newTester(a)
	tt.SetSize(1100, 760)
	settle(tt, pics)

	checkMode := func(themeName string, want color.RGBA) {
		t.Helper()
		a.orbit.theme = themeName
		tt.Frame()

		trigger, ok := tt.Find("搜索分类")
		if !ok {
			t.Fatalf("%s: missing 搜索分类 trigger: %q", themeName, tt.Texts())
		}
		if trigger.W < 139 || trigger.W > 141 {
			t.Fatalf("%s: 搜索分类 trigger width = %v, want 140 (matching ui.Select MinWidth)", themeName, trigger.W)
		}

		// Open the popup.
		if err := tt.Click("搜索分类"); err != nil {
			t.Fatalf("%s: open 搜索分类: %v", themeName, err)
		}
		tt.Frame()

		optRect, ok := tt.Find("直播")
		if !ok {
			t.Fatalf("%s: popup option 直播 missing: %q", themeName, tt.Texts())
		}
		// Sample an unhighlighted interior background pixel on the 直播 row
		// (toward the popup's right side, away from the glyph ink on the left).
		sampleX := int(trigger.X + trigger.W - 14)
		sampleY := int(optRect.Y + optRect.H/2)
		got := tt.Image().RGBAAt(sampleX, sampleY)
		diff := func(a, b uint8) int {
			if a > b {
				return int(a - b)
			}
			return int(b - a)
		}
		if got.A != 255 || diff(got.R, want.R) > 6 || diff(got.G, want.G) > 6 || diff(got.B, want.B) > 6 {
			t.Fatalf("%s: popup pixel at (%d,%d) = %+v, want opaque %+v (card behind leaked through)", themeName, sampleX, sampleY, got, want)
		}

		// Close popup via Escape before checking next theme.
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
	}

	checkMode("light", color.RGBA{R: lightPal.popover.R, G: lightPal.popover.G, B: lightPal.popover.B, A: 255})
	checkMode("dark", color.RGBA{R: darkPal.popover.R, G: darkPal.popover.G, B: darkPal.popover.B, A: 255})

	// Verify selection still fires .Changed() and updates search tab.
	a.orbit.theme = "light"
	tt.Frame()
	for _, label := range []string{"搜索分类", "视频"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("select %s: %v", label, err)
		}
		tt.Frame()
	}
	if !a.searchVideos {
		t.Fatal("selecting 视频 via trSelect did not fire Changed()")
	}
}

// #537: Verify trSelect preserves English mapping, .Changed(), and scrolling
// with a long option list without overflowing the window.
func TestTrSelectLongOptionsAndEnglish(t *testing.T) {
	defer setUILang("")
	setUILang(langEnglish)

	options := make([]string, 30)
	options[0] = "综合"
	options[1] = "视频"
	options[2] = "直播"
	for i := 3; i < len(options); i++ {
		options[i] = "Option " + string(rune('A'+(i-3)%26)) + string(rune('0'+(i-3)/26))
	}
	selected := options[0]
	changed := 0
	pal = lightPal
	tt := ui.NewTester(func(c *ui.Context) {
		th := baseLight
		th.Background = ui.Color{} // transparent root, matching app.view
		c.SetTheme(&th)
		ui.Column(c).Fill().Padding(20).Background(ui.Hex("#00d25a")).Children(func() {
			if trSelect(c.Key("long-sel"), &selected, options).Width(168).Label("Long select").Changed() {
				changed++
			}
		})
	}, 400, 260)

	trig, ok := tt.Find("Long select")
	if !ok || trig.W < 167 || trig.W > 169 {
		t.Fatalf("trigger = %+v (ok=%v), want width 168", trig, ok)
	}
	if err := tt.Click("Long select"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	opt, ok := tt.Find(tl("直播"))
	if !ok {
		t.Fatalf("English option %q missing: %q", tl("直播"), tt.Texts())
	}
	px := tt.Image().RGBAAt(int(trig.X+trig.W-18), int(opt.Y+opt.H/2))
	if px.A != 255 || px.R < 245 || px.G < 245 || px.B < 245 {
		t.Fatalf("long trSelect popup pixel = %+v, want opaque white", px)
	}

	// Pressing End must scroll the long option list inside the window bounds.
	tt.Key(0, ui.KeyEnd)
	tt.Frame()
	lastOpt := options[len(options)-1]
	lastRect, ok := tt.Find(lastOpt)
	if !ok || lastRect.Y+lastRect.H > 260 {
		t.Fatalf("last option %q after End = %+v (ok=%v), want visible inside 260px window", lastOpt, lastRect, ok)
	}
	tt.Key(0, ui.KeyHome)
	tt.Frame()

	if err := tt.Click(tl("视频")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if selected != "视频" || changed != 1 {
		t.Fatalf("after English select: selected=%q changed=%d, want 视频 / 1", selected, changed)
	}
}
