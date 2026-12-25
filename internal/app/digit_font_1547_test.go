package app

import (
	_ "embed"
	"image"
	"reflect"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
)

// Go Regular's 0-9, : and /, with a tnum that substitutes .notdef for every
// digit, as the font of #1547 has.
//
//go:embed testdata/tnum_notdef_1547.ttf
var tnumNotdefFont []byte

func TestPlayerClock1547DrawsDigitsWithBrokenTnum(t *testing.T) {
	const family = "Tnum Notdef Test"
	if err := ui.RegisterFont(tnumNotdefFont, family); err != nil {
		t.Fatal(err)
	}
	draw := func(font string, text func(c *ui.Context) ui.Element) image.Image {
		return ui.NewTester(func(c *ui.Context) {
			th := *ui.DarkTheme()
			th.Font = font
			c.SetTheme(&th)
			text(c)
		}, 200, 40).Image()
	}
	clock := func(c *ui.Context) ui.Element { return playerClock(c, "01:23", "45:67") }
	with := func(features string) func(c *ui.Context) ui.Element {
		return func(c *ui.Context) ui.Element { return playerClock(c, "01:23", "45:67").FontFeatures(features) }
	}
	if !reflect.DeepEqual(draw(systemUIFont, clock), draw(systemUIFont, with("tnum"))) {
		t.Error("the system's font lost its tabular digits")
	}
	if runtime.GOOS != "windows" {
		t.Skip("only DirectWrite draws a missing glyph as the family's own box")
	}
	if reflect.DeepEqual(draw(family, with("")), draw(family, with("tnum"))) {
		t.Fatal("the test font draws its digits with tnum")
	}
	if !reflect.DeepEqual(draw(family, clock), draw(family, with(""))) {
		t.Error("the clock's digits draw as missing glyphs")
	}
}
