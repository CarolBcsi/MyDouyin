package app

import "testing"

// #1206: top tabs narrow to an icon, as in Chrome, the active one staying
// wide enough for its icon and close button, and scroll only once even
// icons no longer fit.
func TestBrowserTopTabWidths1206(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name            string
		availW          float32
		n               int
		active          bool
		wantTab, wantAc float32
	}{
		{"few tabs keep the widest", 900, 3, true, browserTabMaxW, browserTabMaxW},
		{"many share the room", 900, 20, true, (900 - browserTabActiveMinW) / 19, browserTabActiveMinW},
		{"without the active tab among them", 900, 20, false, 45, 56},
		{"past their least they scroll", 900, 40, true, browserTabMinW, browserTabActiveMinW},
	} {
		tab, ac := browserTopTabWidths(tc.availW, tc.n, tc.active)
		if tab != tc.wantTab || ac != tc.wantAc {
			t.Errorf("%s: widths = %v, %v; want %v, %v", tc.name, tab, ac, tc.wantTab, tc.wantAc)
		}
	}
}

func TestBrowserTopTabShows1206(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		w                       float32
		active, hovered, audio  bool
		wantTitle, wantCloseBtn bool
	}{
		{124, false, false, true, true, true},
		{100, false, false, false, true, false},
		{100, false, true, false, true, true},
		{93, false, true, false, true, false},
		{93, false, false, true, false, false},
		{93, true, false, false, false, true},
		{44, false, true, false, false, false},
		{56, true, false, false, false, true},
	} {
		title, closeBtn := browserTopTabShows(tc.w, tc.active, tc.hovered, tc.audio)
		if title != tc.wantTitle || closeBtn != tc.wantCloseBtn {
			t.Errorf("w=%v active=%v hovered=%v audio=%v: title %v close %v; want %v %v",
				tc.w, tc.active, tc.hovered, tc.audio, title, closeBtn, tc.wantTitle, tc.wantCloseBtn)
		}
	}
}

// browserManyTabs is browser mode with n new tabs, the last active.
func browserManyTabs(t *testing.T, n int) (*app, []*browserTab) {
	t.Helper()
	a := newBrowserChromeTestApp()
	a.setBrowserMode(true)
	for len(a.browser.tabs) < n {
		a.openNewBrowserTab()
	}
	tabs := a.browser.tabs
	if tabs[len(tabs)-1].id != a.browser.activeID {
		t.Fatalf("active tab is not the last of %d", len(tabs))
	}
	return a, tabs
}

func TestBrowserTopTabsFitIconsOnly1206(t *testing.T) {
	t.Parallel()
	a, tabs := browserManyTabs(t, 16)
	tt := newTester(a)
	tt.Frame()
	tt.Frame()

	first := a.browser.dragBounds[tabs[0].id]
	last := a.browser.dragBounds[tabs[len(tabs)-1].id]
	if title, _ := browserTopTabShows(first.W, false, false, false); title || first.W < browserTabMinW {
		t.Fatalf("inactive tab %v wide, want an icon's width", first.W)
	}
	if last.W < browserTabActiveMinW {
		t.Fatalf("active tab %v wide, want at least %v", last.W, browserTabActiveMinW)
	}
	plus, ok := tt.Find("新建标签页")
	if !ok || last.X+last.W > plus.X || plus.X+plus.W > 1100 {
		t.Fatalf("16 tabs overflow: last tab %+v, + at %+v", last, plus)
	}
	cb, ok := tt.Find("关闭标签页")
	if !ok || cb.X < last.X || cb.X+cb.W > last.X+last.W {
		t.Fatalf("first close button %+v is not the active tab's %+v", cb, last)
	}

	tt.Move(first.X+first.W/2, first.Y+first.H/2)
	tt.Frame()
	if cb, _ := tt.Find("关闭标签页"); cb.X < last.X {
		t.Fatalf("hovering an icon-only tab grew a close button at %+v", cb)
	}
	tt.ClickAt(first.X+first.W/2, first.Y+first.H/2)
	tt.Frame()
	if a.browser.activeID != tabs[0].id {
		t.Fatalf("clicking the first icon-only tab activated %d, want %d", a.browser.activeID, tabs[0].id)
	}
}

// However many tabs are open, even in the narrowest window, an empty strip
// of browserTopDragGapW stays between the tabs, scrolled to their end, and
// the bar's buttons, where the window is dragged.
func TestBrowserTopBarKeepsDragGap1206(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		winW, n    int
		wantScroll bool
	}{
		{960, 4, false},
		{960, 12, false},
		{960, 16, true},
		{960, 40, true},
		{1280, 40, true},
	} {
		a, _ := browserManyTabs(t, tc.n)
		tt := newTesterSized(a, tc.winW, 620)
		tt.Frame()
		tt.Frame()
		if scrolls := a.browser.topScroll.MaxX > 0; scrolls != tc.wantScroll {
			t.Fatalf("%d tabs in %d: scrolls %v (MaxX %v), want %v", tc.n, tc.winW, scrolls, a.browser.topScroll.MaxX, tc.wantScroll)
		}
		a.browser.topScroll.X = a.browser.topScroll.MaxX
		tt.Frame()
		plus, _ := tt.Find("新建标签页")
		side, _ := tt.Find("切换左侧竖向标签栏")
		if gap := side.X - (plus.X + plus.W); gap < browserTopDragGapW {
			t.Fatalf("%d tabs in %d: %v between + and the buttons, want at least %v", tc.n, tc.winW, gap, browserTopDragGapW)
		}
	}
}
