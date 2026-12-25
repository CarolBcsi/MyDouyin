package plugin

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
)

// Canonical MyDouyin squircle corner ratio: rx=206 inside viewBox 896x896.
const iconSquircleRadiusRatio = 206.0 / 896.0

// HasOpaqueIconCorners reports whether img has non-transparent pixels in the
// outer square corners outside the canonical MyDouyin squircle (for example,
// SVG thumbnails exported via macOS qlmanage/sips onto an opaque white canvas,
// or third-party full-bleed square plugin icons).
func HasOpaqueIconCorners(img image.Image) bool {
	if img == nil {
		return false
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 16 || h < 16 {
		return false
	}
	insetX := max(1, w/32) // 4px at 128x128 (well outside rx=29.4px corner arc)
	insetY := max(1, h/32)
	probes := [][2]int{
		{b.Min.X, b.Min.Y},
		{b.Max.X - 1, b.Min.Y},
		{b.Min.X, b.Max.Y - 1},
		{b.Max.X - 1, b.Max.Y - 1},
		{b.Min.X + insetX, b.Min.Y + insetY},
		{b.Max.X - 1 - insetX, b.Min.Y + insetY},
		{b.Min.X + insetX, b.Max.Y - 1 - insetY},
		{b.Max.X - 1 - insetX, b.Max.Y - 1 - insetY},
	}
	for _, pt := range probes {
		if _, _, _, a := img.At(pt[0], pt[1]).RGBA(); a != 0 {
			return true
		}
	}
	return false
}

// NormalizeIconPNG ensures a plugin icon PNG has clean transparent rounded
// corners matching MyDouyin's squircle silhouette, with no square white corners
// or white anti-aliasing matte halo on dark surfaces. Already-compliant PNGs
// are returned untouched without re-encoding.
func NormalizeIconPNG(raw []byte) []byte {
	if len(raw) == 0 {
		return raw
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil || !HasOpaqueIconCorners(img) {
		return raw
	}

	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	minSide := float64(min(w, h))
	// Shave 0.6px (scaled linearly with icon resolution) inside the nominal
	// squircle edge so 1px white background anti-aliasing bleed from tools like
	// qlmanage is cleanly removed alongside the solid corner triangles.
	shave := 0.6 * (minSide / 128.0)
	x0, y0 := shave, shave
	x1, y1 := float64(w)-shave, float64(h)-shave
	radius := math.Max(1.0, minSide*iconSquircleRadiusRatio-shave)

	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	const ss = 4
	invSamples := 1.0 / float64(ss*ss)

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var covSum float64
			for sy := 0; sy < ss; sy++ {
				py := float64(y) + (float64(sy)+0.5)/float64(ss)
				for sx := 0; sx < ss; sx++ {
					px := float64(x) + (float64(sx)+0.5)/float64(ss)
					d := iconRoundRectSDF(px, py, x0, y0, x1, y1, radius)
					covSum += iconSmoothCoverage(d, 0.55)
				}
			}
			mask := covSum * invSamples
			if mask <= 0.002 {
				continue
			}
			c := color.NRGBAModel.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA)
			if c.A == 0 {
				continue
			}
			outA := uint8(math.Round(float64(c.A) * mask))
			if outA == 0 {
				continue
			}
			dst.SetNRGBA(x, y, color.NRGBA{R: c.R, G: c.G, B: c.B, A: outA})
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return raw
	}
	return buf.Bytes()
}

func iconRoundRectSDF(px, py, x0, y0, x1, y1, r float64) float64 {
	cx := (x0 + x1) * 0.5
	cy := (y0 + y1) * 0.5
	hx := (x1-x0)*0.5 - r
	hy := (y1-y0)*0.5 - r
	dx := math.Abs(px-cx) - hx
	dy := math.Abs(py-cy) - hy
	ox := math.Max(dx, 0)
	oy := math.Max(dy, 0)
	return math.Hypot(ox, oy) + math.Min(math.Max(dx, dy), 0) - r
}

func iconSmoothCoverage(dist, edge float64) float64 {
	if dist <= -edge {
		return 1
	}
	if dist >= edge {
		return 0
	}
	t := (edge - dist) / (2 * edge)
	return t * t * (3 - 2*t)
}
