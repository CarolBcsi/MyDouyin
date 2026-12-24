package app

import (
	"testing"
	"time"

	"douyin/internal/dy"
	"github.com/egoist/mygo/ui"
)

// #1477: in 网页全屏 and 全屏 the top-left back button and Escape close the
// panel beside the video first, the video staying as large as it was, and
// leave it only once no panel is open.
func TestTheater1477BackClosesThePanelFirst(t *testing.T) {
	t.Parallel()
	for _, size := range []struct {
		name  string
		enter func(*app)
		full  bool
	}{
		{"网页全屏", (*app).toggleTheater, false},
		{"全屏", (*app).toggleFullScreen, true},
	} {
		for _, way := range []string{"button", "escape"} {
			for _, panel := range []string{"TA的作品", "评论"} {
				t.Run(size.name+"/"+way+"/"+panel, func(t *testing.T) {
					t.Parallel()
					p := stub("推荐", 1)
					p.list[0].v = dy.Video{ID: "v0", Author: "作者", AuthorID: "sec-a", Comments: 1}
					a := withRoots(&app{pages: []*page{p}})
					tt := newTester(a)
					tt.SetSize(1280, 820)
					size.enter(a)
					show := func() { // the controls, which take clicks once the pointer moves
						tt.Frame()
						tt.Move(400, 300)
						tt.Move(410, 300)
						tt.Advance(300 * time.Millisecond)
						tt.Frame()
					}
					show()
					r := railButton(t, tt, panel)
					tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
					tt.Frame()
					if a.sheet == nil {
						t.Fatalf("%s did not open: %q", panel, tt.Texts())
					}
					back := func() {
						t.Helper()
						if way == "escape" {
							tt.Key(0, ui.KeyEscape)
						} else {
							show()
							name := onOff(a.sheet != nil, "返回", "退出网页全屏")
							b, ok := tt.Find(name)
							if !ok || b.X > 100 || b.Y > 100 {
								t.Fatalf("no %s at the top left: %+v, %v", name, b, ok)
							}
							tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
						}
						tt.Frame()
					}
					back()
					if a.sheet != nil || !a.theater || a.fullScreen() != size.full {
						t.Fatalf("back with the panel open: panel %v, theater %v, full screen %v", a.sheet != nil, a.theater, a.fullScreen())
					}
					back()
					if a.theater || a.fullScreen() {
						t.Fatalf("back with no panel: theater %v, full screen %v", a.theater, a.fullScreen())
					}
				})
			}
		}
	}
}
