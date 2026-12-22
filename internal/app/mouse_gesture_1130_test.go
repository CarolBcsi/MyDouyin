package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/yt"
)

func TestMouseGestureRecognizes1130(t *testing.T) {
	t.Parallel()
	o := ui.Point{X: 400, Y: 300}
	at := func(dx, dy float32) ui.Point { return ui.Point{X: o.X + dx, Y: o.Y + dy} }
	draw := func(path ...ui.Point) (gestureAction, bool) {
		var g mouseGesture
		g.press(1, o)
		for _, p := range path {
			g.move(p)
		}
		act := g.release(1, path[len(path)-1], false)
		return act, g.took
	}
	for _, tc := range []struct {
		name string
		path []ui.Point
		want gestureAction
		took bool
	}{
		{"a click", []ui.Point{o}, gestureNone, false},
		{"under the threshold", []ui.Point{at(-20, 0), at(-35, 3)}, gestureNone, false},
		{"←", []ui.Point{at(-20, 2), at(-60, 5)}, gestureBack, true},
		{"→", []ui.Point{at(40, -6)}, gestureForward, true},
		{"↑", []ui.Point{at(3, -50)}, gestureTop, true},
		{"↓", []ui.Point{at(-4, 80), at(-2, 160)}, gestureRefresh, true},
		{"↓ then →", []ui.Point{at(0, 60), at(70, 60)}, gestureNone, true},
		{"back to where it began", []ui.Point{at(-60, 0), at(-5, 2)}, gestureNone, true},
	} {
		if act, took := draw(tc.path...); act != tc.want || took != tc.took {
			t.Errorf("%s: %v took=%v, want %v took=%v", tc.name, act, took, tc.want, tc.took)
		}
	}

	var g mouseGesture
	g.press(1, o)
	g.move(at(-60, 0))
	g.cancel() // Esc
	if act := g.release(1, at(-90, 0), false); act != gestureNone || !g.took {
		t.Fatalf("after Esc: %v took=%v", act, g.took)
	}
	g.press(0, o)
	if g.took {
		t.Fatal("the next press still counts the gesture")
	}
	g.press(1, o)
	g.move(at(0, 60))
	g.press(0, at(0, 60)) // another button
	if act := g.release(1, at(0, 90), false); act != gestureNone {
		t.Fatalf("after another button: %v", act)
	}
	g.press(1, o)
	g.move(at(0, 60))
	if act := g.release(1, at(0, 90), true); act != gestureNone || !g.took {
		t.Fatalf("a canceled release: %v took=%v", act, g.took)
	}
}

func gestureApp(t *testing.T) (*app, *ui.Tester) {
	t.Helper()
	a := withRoots(&app{
		pages:        []*page{numberedList("推荐", false)},
		posted:       make(chan func(), 128),
		settingsFile: filepath.Join(t.TempDir(), "settings.json"),
		now:          func() time.Time { return time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC) },
		newYTService: func(yt.Config) yt.Service { return &stubYTService{} },
	})
	stubOfflineServices(a)
	t.Cleanup(func() { a.ytClose(); stopSettingsSave(a) })
	tt := newTester(a)
	a.fill()
	settleList(t, a, tt, a.feed)
	return a, tt
}

func rightDrag(tt *ui.Tester, path ...ui.Point) {
	tt.PressButton(1, path[0].X, path[0].Y)
	tt.Frame()
	for _, p := range path[1:] {
		tt.Move(p.X, p.Y)
		tt.Frame()
	}
	end := path[len(path)-1]
	tt.ReleaseButton(1, end.X, end.Y)
	tt.Frame()
}

// Over 抖音's picture with 鼠标手势 on: a right click still does 设置's
// right-click action (#963); dragged ↓ past the threshold it refreshes 推荐
// instead, with the HUD naming it while held, and no right click; ← goes
// back from an author's page. Off, the drag is a plain right click.
func TestMouseGesturesOverThePicture1130(t *testing.T) {
	t.Parallel()
	a, tt := gestureApp(t)
	a.setRightClick(pictureTheater)
	mid := ui.Point{X: 500, Y: 400}
	down := ui.Point{X: 500, Y: 520}

	rightDrag(tt, mid, down)
	if !a.theater || firstDesc(a.feed) != "推荐第1批" {
		t.Fatalf("off: theater=%v, 推荐 %q; want a right click", a.theater, firstDesc(a.feed))
	}
	a.mouseGestures = true
	rightDrag(tt, mid, ui.Point{X: 520, Y: 410})
	if a.theater {
		t.Fatal("on, a drag under the threshold is still a right click, which leaves 网页全屏")
	}

	tt.PressButton(1, mid.X, mid.Y)
	tt.Frame()
	tt.Move(down.X, down.Y)
	tt.Frame()
	if !tt.HasText("刷新") || !tt.HasText("↓") {
		t.Fatalf("HUD while held: %q", tt.Texts())
	}
	tt.ReleaseButton(1, down.X, down.Y)
	tt.Frame()
	settleList(t, a, tt, a.feed)
	if a.theater || firstDesc(a.feed) != "推荐第2批" {
		t.Fatalf("↓: theater=%v, 推荐 %q; want 推荐第2批 and no right click", a.theater, firstDesc(a.feed))
	}
	if tt.HasText("↓") {
		t.Fatal("HUD left after the release")
	}

	author := numberedList("作者", true)
	a.open(author)
	settleList(t, a, tt, author)
	rightDrag(tt, mid, ui.Point{X: 380, Y: 405})
	if a.cur() != a.feed {
		t.Fatalf("←: on %q, want back on 推荐", a.cur().title)
	}

	tt.PressButton(1, mid.X, mid.Y)
	tt.Frame()
	tt.Move(down.X, down.Y)
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.ReleaseButton(1, down.X, down.Y)
	tt.Frame()
	if a.theater || firstDesc(a.feed) != "推荐第2批" {
		t.Fatalf("Esc: theater=%v, 推荐 %q; want nothing done", a.theater, firstDesc(a.feed))
	}
}
