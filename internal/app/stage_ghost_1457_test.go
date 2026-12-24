package app

import (
	"image/color"
	"testing"
	"time"

	"douyin/internal/dy"
)

// Stepping to another wide video, opening its comments, going full screen
// and closing them leaves nothing of the video before (#1457), and every
// pixel opaque: on Windows what is under the window adds to those that are
// not.
func TestStageKeepsNothingOfTheLastVideo(t *testing.T) {
	t.Parallel()
	im := newImages(func(string) ([]byte, error) { select {} }, func(func()) {})
	im.m["red"], im.m["blue"] = solidCover(red), solidCover(blue)
	p := &page{title: "推荐", done: true, list: []*slot{
		{v: dy.Video{ID: "a", Poster: "red"}, loading: true},
		{v: dy.Video{ID: "b", Poster: "blue"}, loading: true},
	}}
	a := withRoots(&app{pages: []*page{p}, img: im})
	tt := newTesterSized(a, 1280, 720)
	count := func(want func(color.RGBA) bool) (n int) {
		img := tt.Image()
		for i := 0; i < len(img.Pix); i += 4 {
			if want(color.RGBA{img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3]}) {
				n++
			}
		}
		return n
	}
	tt.Frame()
	if count(isRed) == 0 {
		t.Fatal("the first video does not show")
	}
	for _, step := range []struct {
		name string
		do   func()
	}{
		{"next video", func() { a.step(1) }},
		{"comments", func() { a.sheet = &sheet{v: p.list[1].v, done: true} }},
		{"full screen", a.toggleFullScreen},
		{"comments closed", func() { a.sheet = nil }},
		{"window again", a.toggleFullScreen},
	} {
		step.do()
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		if n := count(isRed); n != 0 {
			t.Errorf("%s: %d pixels of the video before", step.name, n)
		}
		if n := count(func(c color.RGBA) bool { return c.A != 255 }); n != 0 {
			t.Errorf("%s: %d pixels not opaque", step.name, n)
		}
		if count(isBlue) == 0 {
			t.Errorf("%s: the video does not show", step.name)
		}
	}
}
