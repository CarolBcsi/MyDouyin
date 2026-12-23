//go:build windows || (darwin && !ios) || (linux && !android && !mydouyin_web)

package media

import (
	"image"
	"sync"
)

// yuvPicture is a decoded 4:2:0 picture, w by h from x0, y0 of its planes.
// Its chroma samples are stepC bytes apart: 2 where u and v share a plane,
// as in NV12.
type yuvPicture struct {
	y, u, v          []byte
	strideY, strideC int
	stepC            int
	x0, y0, w, h     int
}

// yuvMatrix is what turns studio range YCbCr into RGB, in 1/256ths.
type yuvMatrix struct{ rv, gu, gv, bu int }

var (
	bt709 = yuvMatrix{459, 55, 136, 541}
	bt601 = yuvMatrix{409, 100, 208, 516}
)

func (p yuvPicture) rgba(m yuvMatrix) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, p.w, p.h))
	clip := func(v int) uint8 { return uint8(max(0, min(255, (v+128)>>8))) }
	rows := func(start, end int) {
		for y := start; y < end; y++ {
			y0 := (y+p.y0)*p.strideY + p.x0
			c0 := (y + p.y0) / 2 * p.strideC
			row := img.Pix[y*img.Stride:]
			for x := 0; x < p.w; x++ {
				c := c0 + (x+p.x0)/2*p.stepC
				l, u, v := 298*(int(p.y[y0+x])-16), int(p.u[c])-128, int(p.v[c])-128
				row[4*x+3] = 255
				row[4*x] = clip(l + m.rv*v)
				row[4*x+1] = clip(l - m.gu*u - m.gv*v)
				row[4*x+2] = clip(l + m.bu*u)
			}
		}
	}
	if p.w*p.h < 640*480 {
		rows(0, p.h)
	} else {
		var wg sync.WaitGroup
		for i := range 3 {
			wg.Go(func() { rows(i*p.h/4, (i+1)*p.h/4) })
		}
		rows(3*p.h/4, p.h)
		wg.Wait()
	}
	return img
}
