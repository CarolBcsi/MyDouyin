package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// #1207: over overflowing top tabs, the plain wheel scrolls them sideways,
// down to the right and up back; a touchpad's sideways swipe and Shift +
// wheel still do, and Ctrl + wheel still zooms the window.
func TestBrowserTopStripWheelScrollsSideways1207(t *testing.T) {
	t.Parallel()
	a, tabs := browserManyTabs(t, 40)
	tt := newTester(a)
	tt.Frame()
	tt.Frame()
	st := &a.browser.topScroll
	if st.MaxX <= 0 {
		t.Fatalf("40 tabs do not overflow: MaxX %v", st.MaxX)
	}
	first := a.browser.dragBounds[tabs[0].id]
	x, y := first.X+first.W/2, first.Y+first.H/2

	near := func(got, want float32) bool { return got > want-0.5 && got < want+0.5 }
	settle := func() {
		tt.Advance(time.Second)
		tt.Frame()
	}
	tt.Wheel(x, y, 0, 120)
	settle()
	if st.X < 100 {
		t.Fatalf("wheel down scrolled the strip to %v, want about 120", st.X)
	}
	if moved := a.browser.dragBounds[tabs[0].id]; moved.X >= first.X {
		t.Fatalf("first tab stayed at %v after the wheel, was %v", moved.X, first.X)
	}
	tt.Wheel(x, y, 0, -120)
	settle()
	if !near(st.X, 0) {
		t.Fatalf("wheel up left the strip at %v, want 0", st.X)
	}

	tt.Scroll(x, y, 0, 30) // a touchpad's two fingers down
	tt.Frame()
	if !near(st.X, 30) {
		t.Fatalf("touchpad down scrolled the strip to %v, want 30", st.X)
	}
	tt.Scroll(x, y, -30, 0) // and sideways, as before
	tt.Frame()
	if !near(st.X, 0) {
		t.Fatalf("touchpad sideways left the strip at %v, want 0", st.X)
	}

	tt.HoldModifiers(ui.Shift)
	tt.Wheel(x, y, 0, 120)
	settle()
	if st.X <= 0 {
		t.Fatal("Shift + wheel no longer scrolls the strip")
	}
	at := st.X

	a.wheelZoom = true
	tt.HoldModifiers(ui.Ctrl)
	tt.Wheel(x, y, 0, -120)
	settle()
	if !near(st.X, at) || !zoomIs(a.zoomScale(), 1.1) {
		t.Fatalf("Ctrl + wheel: strip %v (was %v), zoom %v; want the strip still and 110%%", st.X, at, a.zoomScale())
	}
}

func TestBrowserTopStripWheelWithoutOverflow1207(t *testing.T) {
	t.Parallel()
	a, tabs := browserManyTabs(t, 3)
	tt := newTester(a)
	tt.Frame()
	tt.Frame()
	if a.browser.topScroll.MaxX != 0 {
		t.Fatalf("3 tabs overflow: MaxX %v", a.browser.topScroll.MaxX)
	}
	r := a.browser.dragBounds[tabs[0].id]
	if a.browserTopStripWheel(ui.InputEvent{Kind: ui.InputScroll, DY: 120}) {
		t.Fatal("the strip took the wheel with nothing to scroll")
	}
	tt.Wheel(r.X+r.W/2, r.Y+r.H/2, 0, 120)
	tt.Advance(time.Second)
	tt.Frame()
	if a.browser.topScroll.X != 0 || a.browser.dragBounds[tabs[0].id] != r {
		t.Fatalf("strip moved to %v without overflow", a.browser.topScroll.X)
	}
}
