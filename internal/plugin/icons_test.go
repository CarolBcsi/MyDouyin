package plugin

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"math"
	"strings"
	"testing"
)

func TestBuiltinPluginIconsPorcelainBaseAndTransparentCorners(t *testing.T) {
	t.Parallel()
	entries, err := fs.ReadDir(builtinFS, "builtin")
	if err != nil {
		t.Fatalf("ReadDir(builtinFS): %v", err)
	}
	count := 0
	for _, de := range entries {
		if !de.IsDir() || strings.HasPrefix(de.Name(), ".") {
			continue
		}
		id := de.Name()
		count++

		// Read raw embedded bytes directly from builtinFS (before NormalizeIconPNG)
		// so committing a qlmanage/sips square-cornered PNG immediately fails CI.
		svgRaw, err := fs.ReadFile(builtinFS, "builtin/"+id+"/icon.svg")
		if err != nil || len(svgRaw) == 0 {
			t.Fatalf("%s: read raw icon.svg: %v", id, err)
		}
		svgStr := string(svgRaw)
		if strings.Contains(strings.ToLower(svgStr), "<text") {
			t.Errorf("%s: icon.svg must use font-independent vector paths, found <text>", id)
		}
		if !strings.Contains(svgStr, `rx="206"`) {
			t.Errorf("%s: icon.svg missing canonical squircle clipPath rx=\"206\"", id)
		}

		pngRaw, err := fs.ReadFile(builtinFS, "builtin/"+id+"/icon.png")
		if err != nil || len(pngRaw) == 0 {
			t.Fatalf("%s: read raw icon.png: %v", id, err)
		}
		img, err := png.Decode(bytes.NewReader(pngRaw))
		if err != nil {
			t.Fatalf("%s: decode icon.png: %v", id, err)
		}
		bounds := img.Bounds()
		if bounds.Dx() != 128 || bounds.Dy() != 128 {
			t.Fatalf("%s: icon.png size = %dx%d, want 128x128", id, bounds.Dx(), bounds.Dy())
		}
		if HasOpaqueIconCorners(img) {
			t.Errorf("%s: raw icon.png has opaque square corners (never export SVGs with qlmanage/sips)", id)
		}
		for _, pt := range [][2]int{
			{0, 0}, {127, 0}, {0, 127}, {127, 127},
			{4, 4}, {123, 4}, {4, 123}, {123, 123},
			{12, 2}, {2, 12}, {115, 2}, {125, 12},
			{12, 125}, {2, 115}, {115, 125}, {125, 115},
		} {
			if _, _, _, alpha := img.At(pt[0], pt[1]).RGBA(); alpha != 0 {
				t.Errorf("%s: outer corner pixel (%d,%d) alpha = %d, want 0", id, pt[0], pt[1], alpha)
			}
		}
		for _, pt := range [][2]int{{14, 14}, {114, 14}, {14, 114}, {114, 114}} {
			r, g, bl, a := img.At(pt[0], pt[1]).RGBA()
			r8, g8, b8, a8 := r>>8, g>>8, bl>>8, a>>8
			if a8 < 240 || r8 < 196 || g8 < 204 || b8 < 216 {
				t.Errorf("%s: squircle base pixel (%d,%d) = rgba(%d,%d,%d,%d), want porcelain silver-white base", id, pt[0], pt[1], r8, g8, b8, a8)
			}
		}
	}
	if count < 12 {
		t.Fatalf("checked %d builtin plugins, want at least 12", count)
	}
}

func TestNormalizeIconPNGStripsOpaqueWhiteCornersAndHalo(t *testing.T) {
	t.Parallel()
	const size = 128
	radius := float64(size) * iconSquircleRadiusRatio
	// Simulate macOS qlmanage -t compositing a squircle SVG onto an opaque #FFFFFF square canvas,
	// including 50% white-contaminated anti-aliasing pixels right along the squircle boundary.
	src := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			d := iconRoundRectSDF(float64(x)+0.5, float64(y)+0.5, 0, 0, size, size, radius)
			cov := iconSmoothCoverage(d, 0.5)
			// Interior icon color: deep navy (20, 30, 50) composited over solid white (255, 255, 255).
			r := uint8(math.Round(20*cov + 255*(1-cov)))
			g := uint8(math.Round(30*cov + 255*(1-cov)))
			b := uint8(math.Round(50*cov + 255*(1-cov)))
			src.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var rawBuf bytes.Buffer
	if err := png.Encode(&rawBuf, src); err != nil {
		t.Fatal(err)
	}

	normBytes := NormalizeIconPNG(rawBuf.Bytes())
	got, err := png.Decode(bytes.NewReader(normBytes))
	if err != nil {
		t.Fatalf("decode normalized PNG: %v", err)
	}
	if HasOpaqueIconCorners(got) {
		t.Fatal("normalized PNG still reports opaque corners")
	}
	for _, pt := range [][2]int{
		{0, 0}, {127, 0}, {0, 127}, {127, 127},
		{4, 4}, {123, 4}, {4, 123}, {123, 123},
		{7, 7}, {120, 7}, {7, 120}, {120, 120},
	} {
		if _, _, _, a := got.At(pt[0], pt[1]).RGBA(); a != 0 {
			t.Fatalf("normalized outer corner (%d,%d) alpha = %d, want 0", pt[0], pt[1], a)
		}
	}
	// Verify every remaining visible pixel has its original dark navy hue, NOT pure white matte halo!
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			c := color.NRGBAModel.Convert(got.At(x, y)).(color.NRGBA)
			if c.A >= 32 && c.R > 160 && c.G > 160 && c.B > 160 {
				t.Fatalf("white halo survived at (%d,%d): nrgba=(%d,%d,%d,%d)", x, y, c.R, c.G, c.B, c.A)
			}
		}
	}
	// Center pixel stays fully opaque navy.
	center := color.NRGBAModel.Convert(got.At(64, 64)).(color.NRGBA)
	if center.A != 255 || center.R != 20 || center.G != 30 || center.B != 50 {
		t.Fatalf("center pixel altered: %+v", center)
	}
}
