package app

import (
	"slices"
	"testing"

	livepkg "douyin/internal/live"
)

// liveTrayFixture is MyLive showing a 1x2 grid whose two rooms play, a
// third room the user paused.
func liveTrayFixture(t *testing.T) (*app, []*fakeHGVideoPlayer, *[]*fakeTray) {
	t.Helper()
	factory, created := fakeTrayFactory()
	a := &app{mode: modeLive, newTray: factory}
	a.ml = newLiveApp(true)
	a.ml.layout = liveLayout1x2
	var players []*fakeHGVideoPlayer
	for i, paused := range []bool{false, false, true} {
		vp := &fakeHGVideoPlayer{playing: !paused}
		cell := newLiveCell(i)
		cell.platform, cell.roomID, cell.paused = livepkg.PlatformDouyin, "room", paused
		cell.pl.vp = vp
		a.ml.cells[i] = cell
		players = append(players, vp)
	}
	return a, players, created
}

func livePlaying(players []*fakeHGVideoPlayer) []bool {
	var out []bool
	for _, p := range players {
		out = append(out, p.Playing())
	}
	return out
}

// #1191: closing MyLive to the tray with 缩到托盘时继续播放 off silences
// every room of the grid, not one; it stays paused as the window comes back
// (#785). With the option on the rooms play on.
func TestCloseToTrayPausesMyLive1191(t *testing.T) {
	t.Parallel()
	for _, keep := range []bool{false, true} {
		a, players, _ := liveTrayFixture(t)
		a.closeToTray, a.trayKeepsPlaying = true, keep
		if !a.keepInTray() || !a.hideToTray() {
			t.Fatalf("keep %v: not kept in the tray", keep)
		}
		want := []bool{keep, keep, false}
		if got := livePlaying(players); !slices.Equal(got, want) {
			t.Fatalf("keep %v: in the tray rooms play %v, want %v", keep, got, want)
		}
		a.showFromTray()
		a.cameBack()
		if got := livePlaying(players); !slices.Equal(got, want) {
			t.Fatalf("keep %v: back from the tray rooms play %v, want %v", keep, got, want)
		}
		if !a.ml.cells[2].paused {
			t.Fatalf("keep %v: the room the user paused was played", keep)
		}
	}
}

// #1191: 最小化窗口时缩到托盘 with 自动暂停 pauses every MyLive room and plays
// on only those it paused as the window comes back.
func TestMinimizeToTrayResumesMyLive1191(t *testing.T) {
	t.Parallel()
	a, players, _ := liveTrayFixture(t)
	a.minimizeToTray, a.blurAction = true, blurPause
	a.minimizedToTray()
	if !a.inTray {
		t.Fatal("minimize did not go to the tray")
	}
	if got := livePlaying(players); !slices.Equal(got, []bool{false, false, false}) {
		t.Fatalf("in the tray rooms play %v", got)
	}
	a.showFromTray()
	a.cameBack()
	if got := livePlaying(players); !slices.Equal(got, []bool{true, true, false}) {
		t.Fatalf("back from the tray rooms play %v, want the two it paused", got)
	}
}

// #1191: MyLive in a background tab falls silent while the window is in the
// tray, and sounds again as it comes back; 缩到托盘时继续播放 keeps it.
func TestTrayHushesBackgroundLiveTab1191(t *testing.T) {
	t.Parallel()
	for _, keep := range []bool{false, true} {
		a, _, _ := newTestBrowserApp()
		factory, _ := fakeTrayFactory()
		a.newTray, a.volume = factory, 0.8
		a.setBrowserMode(true)
		liveTab := a.openModeBrowserTab(modeLive, false)
		vp := &fakeHGVideoPlayer{playing: true}
		cell := newLiveCell(0)
		cell.platform, cell.roomID, cell.pl.vp = livepkg.PlatformDouyin, "room", vp
		liveTab.ml.cells[0], liveTab.ml.modeSuspended = cell, false
		a.openModeBrowserTab(modeBili, false)
		a.browserApplyAllBackgroundVolumes()
		if vp.volume == 0 {
			t.Fatal("background live tab silent before the tray")
		}

		a.closeToTray, a.trayKeepsPlaying = true, keep
		if !a.keepInTray() || !a.hideToTray() {
			t.Fatal("not kept in the tray")
		}
		if silent := vp.volume == 0; silent == keep {
			t.Fatalf("keep %v: background live tab volume %v in the tray", keep, vp.volume)
		}
		a.showFromTray()
		if vp.volume == 0 {
			t.Fatalf("keep %v: background live tab still silent after coming back", keep)
		}
	}
}

// #1191: macOS reopening the app (Dock, Launchpad) brings back the window the
// tray or 老板键 hid, which AppKit leaves hidden.
func TestReopenRestoresTrayWindow1191(t *testing.T) {
	t.Parallel()
	a, players, _ := liveTrayFixture(t)
	a.posted = make(chan func(), 1)
	a.closeToTray = true
	a.keepInTray()
	a.hideToTray()
	a.reopened(false)
	(<-a.posted)()
	if a.inTray || a.tray != nil {
		t.Fatalf("reopen: in the tray %v, tray icon %v", a.inTray, a.tray != nil)
	}

	a.liveTogglePlayForCell(a.ml.cells[0]) // the user plays a room again
	a.bossKey()
	if !a.bossHidden || !a.inTray || players[0].Playing() {
		t.Fatalf("老板键: hidden %v, in the tray %v, playing %v", a.bossHidden, a.inTray, players[0].Playing())
	}
	a.reopened(false)
	(<-a.posted)()
	if a.bossHidden || a.inTray || !players[0].Playing() {
		t.Fatalf("reopen after 老板键: hidden %v, in the tray %v, playing %v", a.bossHidden, a.inTray, players[0].Playing())
	}
}
