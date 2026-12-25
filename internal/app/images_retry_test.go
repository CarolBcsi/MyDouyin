package app

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"douyin/internal/plugin"
	"github.com/egoist/mygo/ui"
)

// A formula in a 知乎 answer, cut down from what www.zhihu.com/equation sends.
const formulaSVG = `<svg xmlns:xlink="http://www.w3.org/1999/xlink" width="3.934ex" height="6.176ex" style="font-size: 15px; vertical-align: -2.838ex;" viewBox="0 -1437.2 1694 2659.1" role="img" focusable="false" xmlns="http://www.w3.org/2000/svg">
<defs>
<path stroke-width="1" id="E1-MJMAIN-31" d="M213 578L200 573Q186 568 160 563T102 556H83V602H102Q149 604 189 617T245 641T273 663Q275 666 285 666Q294 666 302 660V361L303 61Q310 54 315 52T339 48T401 46H427V0H416Q395 3 257 3Q121 3 100 0H88V46H114Q136 46 152 46T177 47T193 50T201 52T207 57T213 61V578Z"></path>
</defs>
<g stroke="currentColor" fill="currentColor" stroke-width="0" transform="matrix(1 0 0 -1 0 0)">
<g transform="translate(120,0)"><rect stroke="none" width="1454" height="60" x="0" y="220"></rect><use xlink:href="#E1-MJMAIN-31" x="476" y="676"></use></g>
</g>
</svg>`

func TestFormulaPictureShows(t *testing.T) {
	t.Parallel()
	bmp, encoded, err := decodePictureBytes([]byte(formulaSVG), 960, false)
	if err != nil {
		t.Fatal(err)
	}
	w, h := bmp.Size()
	if w < 40 || h <= w || h > 400 {
		t.Fatalf("the formula is %dx%d", w, h)
	}
	img, _, err := image.Decode(bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	ink := false
	for y := range h {
		for x := range w {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if c.A != 255 {
				t.Fatalf("see-through at %d,%d: black on a dark page", x, y)
			}
			ink = ink || c.R < 64
		}
	}
	if !ink {
		t.Fatal("the formula is blank")
	}
}

func TestPictureRetries(t *testing.T) {
	t.Parallel()
	raw := testPNGBytes(t, 16, 16)
	for _, tc := range []struct {
		name  string
		fails int // fetches that fail before one works
		err   error
		bad   []byte // sent rather than an error
		asked int    // fetches in ten minutes of showing it
		shows bool
	}{
		{"a timeout passes", 2, errors.New("i/o timeout"), nil, 3, true},
		{"a busy server passes", 1, fmt.Errorf("plugin zhihu image http %d", 503), nil, 2, true},
		{"too many requests pass", 1, errors.New("dy: media 429 Too Many Requests"), nil, 2, true},
		{"never answers", 99, errors.New("i/o timeout"), nil, 1 + len(pictureRetries), false},
		{"refused", 99, fmt.Errorf("plugin zhihu image http %d", 403), nil, 1, false},
		{"gone", 99, errors.New("dy: media 404 Not Found"), nil, 1, false},
		{"not a picture", 99, nil, []byte("<html>"), 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				posted := make(chan func(), 16)
				asked := 0
				var at []time.Time
				im := newImages(func(string) ([]byte, error) {
					asked++
					at = append(at, time.Now())
					if asked <= tc.fails {
						return tc.bad, tc.err
					}
					return raw, nil
				}, func(fn func()) { posted <- fn })
				frames := func(d time.Duration) bool {
					shown := false
					for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
						synctest.Wait()
						for len(posted) > 0 {
							(<-posted)()
						}
						shown = im.get("pic") != nil
						im.sweep()
					}
					return shown
				}
				if shown := frames(10 * time.Minute); shown != tc.shows || asked != tc.asked {
					t.Fatalf("shown=%v after %d fetches, want %v after %d", shown, asked, tc.shows, tc.asked)
				}
				if im.gaveUp("pic") == tc.shows {
					t.Fatalf("gaveUp=%v", im.gaveUp("pic"))
				}
				for i := 1; i < len(at); i++ {
					if gap := at[i].Sub(at[i-1]); gap < pictureRetries[i-1] {
						t.Fatalf("fetch %d came %v after the one before", i+1, gap)
					}
				}
				if tc.shows {
					return
				}
				im.retry("pic") // 点击重试
				if frames(time.Second); asked != tc.asked+1 {
					t.Fatalf("a press fetched %d times", asked-tc.asked)
				}
			})
		})
	}
}

// 知乎's answers, read on the page and in the viewer: a formula shows at about
// its size, and a picture that does not load says so and is a press away.
func TestAnswerPicturesFailAndRetry(t *testing.T) {
	var asked atomic.Int32
	var works atomic.Bool
	raw := testPNGBytes(t, 640, 480)
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, posted: make(chan func(), 64)})
	p := &pluginApp{id: "zhihu"}
	p.img = newImages(func(u string) ([]byte, error) {
		if strings.Contains(u, "equation") {
			return []byte(formulaSVG), nil
		}
		asked.Add(1)
		if works.Load() {
			return raw, nil
		}
		return nil, errors.New("plugin zhihu image http 403")
	}, a.post)
	const pic = "https://pic1.zhimg.com/v2-1.jpg"
	ch := &plugin.ChapterContent{Paragraphs: []string{"难道", "", "不是？", ""}, Images: []plugin.ChapterImage{
		{Index: 1, URL: "https://www.zhihu.com/equation?tex=x"}, {Index: 3, URL: pic, Ratio: 0.75},
	}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Width(700).Children(func() { a.pluginFeedChapterContent(c, p, "answer", ch, 700) })
		a.picViewerDialog(c)
	}, 900, 900)
	settle := func(what string, done func() bool) {
		t.Helper()
		for range 200 {
			tt.Frame()
			if done() {
				return
			}
			select {
			case fn := <-a.posted:
				fn()
			case <-time.After(10 * time.Millisecond):
			}
		}
		t.Fatalf("no %s: %q", what, tt.Texts())
	}
	const failed = "图片加载失败，点击重试"
	settle("failure said", func() bool { return tt.HasText(failed) })
	settle("formula", func() bool { return p.img.m["https://www.zhihu.com/equation?tex=x"].bmp != nil })
	tt.Frame()
	if r, ok := tt.Find("查看图片 1/2"); !ok || r.W > 100 || r.H > 200 {
		t.Fatalf("the formula takes %vx%v, %v", r.W, r.H, ok)
	}

	click := func(what string) {
		t.Helper()
		if err := tt.Click(what); err != nil {
			t.Fatal(err)
		}
	}
	const second = "查看图片 2/2"
	click(second)
	if a.picViewer.open {
		t.Fatal("the press opened a picture that is not there")
	}
	settle("second try", func() bool { return asked.Load() == 2 && tt.HasText(failed) })

	works.Store(true)
	click(second)
	settle("picture", func() bool { return p.img.m[pic].bmp != nil && !tt.HasText(failed) })

	works.Store(false)
	click(second)
	if !a.picViewer.open {
		t.Fatal("a press on the loaded picture did not open it")
	}
	settle("failure in the viewer", func() bool { return tt.HasText(failed) })
	works.Store(true)
	click("切换图片缩放")
	settle("the whole picture", func() bool { return p.img.m["@read:"+pic].bmp != nil && !tt.HasText(failed) })
}

// A phone's 24-megapixel photo, as r/Norway's galleries have, was refused.
func TestDecodePictureScalesPhonePhoto(t *testing.T) {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 4284, 5712)), nil); err != nil {
		t.Fatal(err)
	}
	bmp, encoded, err := decodePictureBytes(buf.Bytes(), pictureEdge, false)
	if err != nil {
		t.Fatal(err)
	}
	if w, h := bmp.Size(); w != 540 || h != 720 || len(encoded) == 0 {
		t.Fatalf("got %dx%d with %d bytes for the cache, want 540x720", w, h, len(encoded))
	}
}
