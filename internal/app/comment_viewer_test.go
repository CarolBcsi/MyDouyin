package app

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"maps"
	"os"
	"testing"
	"time"

	"douyin/internal/dy"
	"github.com/egoist/mygo/ui"
)

func TestCommentPictureClickOpensLightboxAndEscapeKeepsComments(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 800, 600))
	for y := range 600 {
		for x := range 800 {
			shade := uint8(120)
			if x >= 400 {
				shade = 220
			}
			img.SetRGBA(x, y, color.RGBA{R: shade, G: 180, B: 220, A: 255})
		}
	}
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	asked := make(chan string, 8)
	done := make(chan func(), 8)
	a := withRoots(&app{pages: []*page{stub("推荐", 2)}})
	a.img = newImages(func(u string) ([]byte, error) {
		asked <- u
		return buf.Bytes(), nil
	}, func(fn func()) { done <- fn })
	a.sheet = &sheet{
		total: 1,
		done:  true,
		items: []dy.Comment{{
			ID:     "c1",
			Author: "甲",
			Text:   "看图",
			Pics: []dy.CommentPic{
				{Thumb: "pic:thumb:1", Origin: "pic:origin:1"},
				{Thumb: "pic:thumb:2", Origin: "pic:origin:2"},
			},
		}},
	}
	tt := newTester(a)
	tt.Frame()
	for range 2 {
		select {
		case fn := <-done:
			fn()
		case <-time.After(2 * time.Second):
			t.Fatal("thumbnails did not load")
		}
	}
	tt.Frame()
	if err := tt.Click("查看评论图片"); err != nil {
		t.Fatalf("click comment pic: %v", err)
	}
	tt.Frame()
	if !a.picViewer.open || a.picViewer.idx != 0 {
		t.Fatalf("pic viewer did not open: %+v", a.picViewer)
	}
	if !a.mainVideo.off {
		t.Fatal("native video layer must pause/hide under pic viewer")
	}
	// Lightbox should request the origin URL, not only the thumbnail URL.
	gotOrigin := false
	for !gotOrigin {
		select {
		case u := <-asked:
			if u == "pic:origin:1" {
				gotOrigin = true
			}
		case <-time.After(2 * time.Second):
			t.Fatal("lightbox did not fetch origin image")
		}
	}
	if !tt.HasText("1 / 2") {
		t.Fatalf("missing multi-image counter: %q", tt.Texts())
	}
	// Show the 800 × 600 original before testing the zoomed viewport; the
	// picture beside it loads too, and may come first.
	for a.img.m["@motion:@full:pic:origin:1"].bmp == nil {
		select {
		case fn := <-done:
			fn()
		case <-time.After(2 * time.Second):
			t.Fatal("origin image did not load")
		}
	}
	tt.Frame()
	canvas, ok := tt.Find("切换图片缩放")
	if !ok {
		t.Fatal("picture canvas missing")
	}
	x, y := canvas.X+canvas.W/2, canvas.Y+canvas.H/2
	tt.Wheel(x, y, 0, -40)
	tt.Frame()
	if a.picViewer.zoom <= 1 {
		t.Fatal("wheel up did not zoom in")
	}
	zoom := a.picViewer.zoom
	colorAt := func() uint8 { return tt.Image().RGBAAt(int(x+12), int(y)).R }
	canvas, _ = tt.Find("切换图片缩放")
	x, y = canvas.X+canvas.W/2, canvas.Y+canvas.H/2
	before := colorAt()
	tt.Press(x, y)
	tt.Move(x+48, y)
	tt.Release(x+48, y)
	tt.Frame()
	if after := colorAt(); after >= before || a.picViewer.zoom != zoom {
		t.Fatalf("drag did not pan the picture: pixel red %d -> %d, zoom %v -> %v", before, after, zoom, a.picViewer.zoom)
	}
	tt.Wheel(x, y, 0, 40)
	tt.Frame()
	if a.picViewer.zoom >= zoom {
		t.Fatal("wheel down did not zoom out")
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if a.picViewer.idx != 1 || !tt.HasText("2 / 2") {
		t.Fatalf("KeyRight did not advance image: idx=%d", a.picViewer.idx)
	}
	if err := tt.Click("放大"); err != nil {
		t.Fatalf("click zoom in: %v", err)
	}
	tt.Frame()
	if a.picViewer.zoom <= 1 {
		t.Fatalf("zoom did not increase: %v", a.picViewer.zoom)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.picViewer.open || a.sheet == nil {
		t.Fatalf("Escape should close only pic viewer: open=%v sheet=%v", a.picViewer.open, a.sheet != nil)
	}
}

// #230: a comment's moving pictures, an animated WebP and a GIF sticker,
// play in the list and in the lightbox; a still one stays as it is.
func TestCommentMovingPicturesPlay(t *testing.T) {
	t.Parallel()
	files := map[string]string{"webp": "comment-anim.webp", "gif": "comment-anim.gif"}
	data := map[string][]byte{}
	for k, f := range files {
		b, err := os.ReadFile("../../testdata/" + f)
		if err != nil {
			t.Fatal(err)
		}
		data[k] = b
	}
	var still bytes.Buffer
	gray := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for i := range gray.Pix {
		gray.Pix[i] = 128
	}
	png.Encode(&still, gray)
	data["still"] = still.Bytes()
	done := make(chan func(), 16)
	a := withRoots(&app{pages: []*page{stub("推荐", 2)}})
	a.img = newImages(func(u string) ([]byte, error) { return data[u], nil }, func(fn func()) { done <- fn })
	a.sheet = &sheet{total: 1, done: true, items: []dy.Comment{{ID: "c1", Author: "甲", Text: "动图", Pics: []dy.CommentPic{
		{Thumb: "webp", Origin: "webp"}, {Thumb: "still", Origin: "still"}, {Thumb: "gif", Origin: "gif", Sticker: true},
	}}}}
	tt := newTester(a)
	load := func(n int) {
		t.Helper()
		tt.Frame()
		for range n {
			select {
			case fn := <-done:
				fn()
			case <-time.After(2 * time.Second):
				t.Fatal("pictures did not load")
			}
		}
		tt.Frame()
	}
	load(3)
	// What a picture's middle shows: the fixtures go red, then a green
	// square in the middle, then blue, 100 ms each.
	at := func(x, y float32) color.RGBA {
		img := tt.Image()
		s := float32(img.Bounds().Dx()) / 1100
		r, g, b, _ := img.At(int(x*s), int(y*s)).RGBA()
		return color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8)}
	}
	green := func(c color.RGBA) bool { return c.G > 200 && c.R < 60 }
	first, ok := tt.Find("查看评论图片")
	if !ok {
		t.Fatalf("no pictures: %q", tt.Texts())
	}
	mids := [3][2]float32{}
	for i := range mids {
		mids[i] = [2]float32{first.X + first.W/2, first.Y + first.H/2 + float32(i)*(first.H+2)}
	}
	var before [3]color.RGBA
	for i, m := range mids {
		before[i] = at(m[0], m[1])
	}
	waitFrame := func(cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for !cond() && time.Now().Before(deadline) {
			time.Sleep(2 * time.Millisecond)
			tt.Frame()
		}
	}
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	waitFrame(func() bool {
		return green(at(mids[0][0], mids[0][1])) && green(at(mids[2][0], mids[2][1]))
	})
	for i, name := range []string{"animated WebP", "still PNG", "GIF sticker"} {
		now := at(mids[i][0], mids[i][1])
		if moves := i != 1; moves != (now != before[i]) || moves && !green(now) {
			t.Errorf("%s in the list: %v then %v", name, before[i], now)
		}
	}

	if err := tt.Click("查看评论图片"); err != nil {
		t.Fatal(err)
	}
	load(3) // the whole one, under its own key, and the two beside it
	canvas, ok := tt.Find("切换图片缩放")
	if !ok {
		t.Fatalf("no lightbox: %q", tt.Texts())
	}
	cx, cy := canvas.X+canvas.W/2, canvas.Y+canvas.H/2
	was := at(cx, cy)
	tt.Advance(100 * time.Millisecond)
	tt.Frame()
	waitFrame(func() bool {
		return at(cx, cy) != was
	})
	if now := at(cx, cy); now == was || !green(now) {
		t.Errorf("the lightbox's animated WebP stays at %v", now)
	}
}

// The viewer shows what the page under it already has of a picture until the
// whole one comes, and loads the ones a step away before they are asked for.
func TestPicViewerShowsLoadedCopyAndLoadsNeighbours(t *testing.T) {
	t.Parallel()
	done := make(chan func(), 16)
	asked := make(chan string, 16)
	held := make(chan struct{})
	a := withRoots(&app{pages: []*page{stub("推荐", 2)}})
	im := newImages(func(u string) ([]byte, error) {
		asked <- u
		if u == "a:orig" {
			<-held
		}
		return pngBytes(60, 80), nil
	}, func(fn func()) { done <- fn })
	a.img = im
	tt := newTester(a)
	arrive := func(n int) {
		t.Helper()
		for range n {
			select {
			case fn := <-done:
				fn()
			case <-time.After(2 * time.Second):
				t.Fatal("pictures did not load")
			}
		}
		tt.Frame()
	}
	im.getKeyed("@grid:a", "a:large", coverEdge)
	arrive(1)
	<-asked

	a.openPicViewer(im, []dy.CommentPic{{Thumb: "a:large", Origin: "a:orig"}, {Origin: "b"}, {Origin: "c"}, {Origin: "d"}}, 0)
	tt.Frame()
	if !tt.HasText("1 / 4") || tt.HasText("图片载入中…") {
		t.Fatalf("the picture the page shows is loading again in the viewer: %q", tt.Texts())
	}
	arrive(2)
	got := map[string]bool{}
	for len(asked) > 0 {
		got[<-asked] = true
	}
	if want := map[string]bool{"a:orig": true, "b": true, "d": true}; !maps.Equal(got, want) {
		t.Fatalf("the viewer asked for %v, want %v", got, want)
	}
	if err := tt.Click("下一张"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("2 / 4") || tt.HasText("图片载入中…") {
		t.Fatalf("the next picture was not loaded ahead: %q", tt.Texts())
	}
	close(held)
}
