package app

import (
	"path/filepath"
	"testing"
	"time"

	"douyin/internal/yt"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// newWindowsApp is a browser-mode app at 100,100 on the screen, 1200×800,
// with a Douyin tab and a MyYouTube one that plays, which shows.
func newWindowsApp(t *testing.T) (*app, *browserTab, *fakeHGVideoPlayer) {
	t.Helper()
	a, _, _ := newTestBrowserApp()
	a.loadSettings(filepath.Join(t.TempDir(), "settings.json"))
	t.Cleanup(a.settingsSave.cancel)
	a.setBrowserMode(true)
	a.windowBounds = &windowBounds{X: 100, Y: 100, Width: 1200, Height: 800}
	tab := a.openModeBrowserTab(modeYouTube, false)
	vp := &fakeHGVideoPlayer{playing: true, pos: 15 * time.Second, dur: time.Minute}
	v := yt.Video{ID: "dQw4w9WgXcQ", Title: "A Video"}
	tab.yt.player = &ytPlayer{video: v, pl: players{vp: vp}}
	tab.yt.stack = []*ytPage{{kind: ytPagePlayer, title: v.Title, video: v}}
	return a, tab, vp
}

// drawWindow has a window lay its tab strip out, whose places a drop needs.
func drawWindow(t *testing.T, a *app) *ui.Tester {
	t.Helper()
	tt := ui.NewTester(a.windowView, 1200, 800)
	tt.Frame()
	tt.Frame()
	return tt
}

// dragTab presses the tab id of a, moves it by dx, dy and lets go.
func dragTab(a *app, id uint64, dx, dy float32, up bool) {
	b := a.browser.dragBounds[id]
	on := a.browserTabDragHandler(id, a.browserLayout() == browserTabsSide, b)
	on(ui.InputEvent{Kind: ui.InputPointerDown, X: 10, Y: 10})
	on(ui.InputEvent{Kind: ui.InputPointerMove, X: 10 + dx, Y: 10 + dy})
	if up {
		on(ui.InputEvent{Kind: ui.InputPointerUp, X: 10 + dx, Y: 10 + dy})
	}
}

func windowModes(a *app) []appMode {
	var ms []appMode
	for _, t := range a.browser.tabs {
		ms = append(ms, t.mode)
	}
	return ms
}

func TestWindowsDragTabOut(t *testing.T) {
	a, tab, vp := newWindowsApp(t)
	tab.muted = true
	drawWindow(t, a)
	dragTab(a, tab.id, 40, 300, true)

	if len(a.windows) != 1 || len(a.browser.tabs) != 1 || a.mode != modeDouyin {
		t.Fatalf("windows=%d, tabs left=%v, mode=%v", len(a.windows), windowModes(a), a.mode)
	}
	w := a.windows[0]
	if len(w.browser.tabs) != 1 || w.browserActiveTab() != tab || w.mode != modeYouTube || w.yt != tab.yt {
		t.Fatalf("the new window shows %v in %v", windowModes(w), w.mode)
	}
	if vp.closed || !w.browserTabPlaying(tab) {
		t.Fatal("the video stopped as its tab moved")
	}
	if !tab.muted || !vp.muted {
		t.Fatal("the tab lost its mute")
	}
	if f := w.frame(); f.X <= 100 || f.Y <= 300 || f.Width != 1200 {
		t.Fatalf("the new window is at %+v, not where the tab was let go", f)
	}
	// It is a full window: it opens tabs and modes of its own.
	w.openModeBrowserTab(modeBili, false)
	if len(w.browser.tabs) != 2 || len(a.browser.tabs) != 1 || w.bili == nil || w.bili.svc != a.browserEnsureSharedBili().svc {
		t.Fatal("a tab opened in the new window went astray, or its service is not the shared one")
	}
	drawWindow(t, w)
}

func TestWindowsDragTabIntoAnother(t *testing.T) {
	a, tab, vp := newWindowsApp(t)
	a.tearOffTab(tab.id, mygo.Rectangle{X: 2000, Y: 100, Width: 1200, Height: 800})
	w := a.windows[0]
	a.openModeBrowserTab(modeBili, false)
	drawWindow(t, a)
	tt := drawWindow(t, w)

	// Over the first window's strip, right of its first tab's middle.
	first := a.browser.dragBounds[a.browser.tabs[0].id]
	b := w.browser.dragBounds[tab.id]
	dx, dy := first.X+first.W-5-b.X-10-1900, first.Y+5-b.Y-10
	dragTab(w, tab.id, dx, dy, false)
	if a.browser.dropMark != 2 || len(w.browser.tabs) != 1 {
		t.Fatalf("mark=%d while over the strip, want 2", a.browser.dropMark)
	}
	// Away from it the mark goes.
	dragTab(w, tab.id, dx, dy+400, false)
	if a.browser.dropMark != 0 {
		t.Fatal("the mark stays off the strip")
	}
	dragTab(w, tab.id, dx, dy, true)
	if got := windowModes(a); len(got) != 3 || got[1] != modeYouTube || a.browserActiveTab() != tab || a.browser.dropMark != 0 {
		t.Fatalf("merged into %v", got)
	}
	if vp.closed || a.yt != tab.yt {
		t.Fatal("the video stopped as its tab moved")
	}
	if len(a.windows) != 0 || !w.quitting {
		t.Fatal("the window left without tabs stays open")
	}
	tt.Frame() // its last frame draws nothing, and does not crash
}

// The first window's last tab leaves: that window goes, the other stays.
func TestWindowsFirstWindowEmpties(t *testing.T) {
	t.Parallel()
	a, tab, vp := newWindowsApp(t)
	a.tearOffTab(tab.id, mygo.Rectangle{X: 2000, Y: 50, Width: 1100, Height: 700})
	dy := a.browser.tabs[0]
	if !a.mergeTab(dy.id, a.windows[0], 1) {
		t.Fatal("not merged")
	}
	if got := windowModes(a); len(got) != 2 || got[0] != modeYouTube || got[1] != modeDouyin || a.browserActiveTab() != dy {
		t.Fatalf("tabs %v, showing %v", got, a.browserActiveTab().mode)
	}
	if len(a.windows) != 0 || a.frame() != (mygo.Rectangle{X: 2000, Y: 50, Width: 1100, Height: 700}) || vp.closed {
		t.Fatalf("windows=%d at %+v, video closed=%v", len(a.windows), a.frame(), vp.closed)
	}
}

func TestWindowsCloseAndReopenTab(t *testing.T) {
	a, tab, vp := newWindowsApp(t)
	a.tearOffTab(tab.id, a.nextFrame())
	a.windows[0].closeBrowserTab(tab.id)
	if len(a.windows) != 0 || !vp.closed {
		t.Fatal("closing its only tab leaves the window open or the video playing")
	}
	back := a.reopenClosedBrowserTab()
	drawWindow(t, a) // loads it
	if back == nil || back.mode != modeYouTube || a.yt == nil || a.yt.top() == nil || a.yt.top().video.ID != "dQw4w9WgXcQ" {
		t.Fatalf("reopened %+v", back)
	}

	// Closing the first window leaves the other's tabs.
	a.tearOffTab(back.id, a.nextFrame())
	a.closeFirstWindow(a.frontWindow())
	if got := windowModes(a); len(a.windows) != 0 || len(got) != 1 || got[0] != modeYouTube {
		t.Fatalf("windows=%d tabs=%v", len(a.windows), got)
	}
}

func TestWindowsMergeFollowsOpenPosition(t *testing.T) {
	t.Parallel()
	for position, want := range map[browserTabOpenPosition]int{browserTabsAfterActive: 1, browserTabsEnd: 2} {
		a, tab, _ := newWindowsApp(t)
		a.setBrowserTabOpenPosition(position)
		a.tearOffTab(tab.id, a.nextFrame())
		dy := a.browser.tabs[0]
		a.openModeBrowserTab(modeBili, false)
		a.activateBrowserTab(dy.id)
		a.windows[0].mergeTab(tab.id, a, -1)
		if got := a.browserTabIndex(tab.id); got != want {
			t.Errorf("%s: at %d, want %d", position, got, want)
		}
	}
}

func TestWindowsRestoreAcrossRestart(t *testing.T) {
	t.Parallel()
	a, tab, _ := newWindowsApp(t)
	tab.muted = true
	at := mygo.Rectangle{X: 1500, Y: 80, Width: 1000, Height: 700}
	a.tearOffTab(tab.id, at)
	a.windows[0].openModeBrowserTab(modeBili, false)
	a.windows[0].activateBrowserTab(tab.id)
	a.shutdown("test")
	if err := a.flushSettings(); err != nil {
		t.Fatal(err)
	}

	b, _, _ := newTestBrowserApp()
	b.loadSettings(a.settingsFile)
	t.Cleanup(b.settingsSave.cancel)
	if got := b.current().BrowserSavedWindows; len(got) != 1 {
		t.Fatalf("saving before the windows are back would lose them: %+v", got)
	}
	b.browserMaybeRestoreOnReady()
	if len(b.windows) != 1 || len(b.browser.tabs) != 1 || b.mode != modeDouyin {
		t.Fatalf("windows=%d, first's tabs=%v", len(b.windows), windowModes(b))
	}
	w := b.windows[0]
	if got := windowModes(w); len(got) != 2 || got[0] != modeYouTube || got[1] != modeBili || w.frame() != at {
		t.Fatalf("restored %v at %+v", got, w.frame())
	}
	if act := w.browserActiveTab(); act.mode != modeYouTube || !act.muted || w.yt.player == nil || w.yt.player.video.ID != "dQw4w9WgXcQ" {
		t.Fatalf("shows %+v", act)
	}
}

func TestWindowsShareSettings(t *testing.T) {
	a, tab, _ := newWindowsApp(t)
	a.tearOffTab(tab.id, a.nextFrame())
	w := a.windows[0]
	tt := drawWindow(t, w)

	w.dockLabels = true
	w.setVolume(0.3, false)
	tt.Frame()
	if !a.dockLabels || a.volume != 0.3 || !a.saved.DockLabels {
		t.Fatal("a setting changed in the second window did not reach the first")
	}
	a.keepOverlay = true
	a.saveSettings()
	tt.Frame()
	if !w.keepOverlay || !w.dockLabels {
		t.Fatal("a setting changed in the first window did not reach the second")
	}
	if a.mode != modeDouyin || w.mode != modeYouTube || a.saved.Mode != "douyin" {
		t.Fatalf("modes %v and %v, saved %q", a.mode, w.mode, a.saved.Mode)
	}

	// 设置 opens in the window that asked, and only there.
	w.openSettings(settingsWatch)
	tt.Frame()
	first := drawWindow(t, a)
	if !tt.HasText("沉浸播放") || first.HasText("沉浸播放") || a.settingsPage != settingsWatch || !tt.HasText("YouTube 设置") {
		t.Fatal("设置 shows in the wrong window")
	}
	w.settingsOpen = false
	tt.Frame()
	if a.settingsWin != nil || a.settingsOpen {
		t.Fatal("设置 stays open after closing")
	}

	a.setBrowserMode(false)
	if len(a.windows) != 0 {
		t.Fatal("classic mode keeps the second window")
	}
}

// 老板键 takes every window, however they are brought back.
func TestWindowsBossKey(t *testing.T) {
	t.Parallel()
	a, tab, vp := newWindowsApp(t)
	a.newTray = func() (trayHandle, error) { return &fakeTray{}, nil }
	a.tearOffTab(tab.id, a.nextFrame())
	w := a.windows[0]
	a.bossKey()
	if !w.bossHidden || vp.playing {
		t.Fatal("the second window stays, or plays on")
	}
	a.bossKey()
	if w.bossHidden || !vp.playing {
		t.Fatal("the second window does not come back playing")
	}
	a.bossKey()
	a.showFromTray()
	if w.bossHidden {
		t.Fatal("the tray icon leaves the second window hidden")
	}
}
