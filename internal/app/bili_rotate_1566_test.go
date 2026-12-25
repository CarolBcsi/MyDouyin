package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
)

// #1566: the B 站 player's bar has the rotate button at the window's usual
// sizes, not only on a very wide one, and it turns the picture.
func TestBiliBarKeepsRotateButton1566(t *testing.T) {
	t.Parallel()
	a, tt := newBiliPlayingApp(t, &stubBiliService{})
	waitUntil(t, a, tt, "stream ready", func() bool { return a.bili.player != nil && a.bili.player.pl.vp != nil })
	bp := a.bili.player
	bp.paused = true // the bar stays
	// A real video is a DASH stream, with 加速 and the sound qualities in the bar.
	bp.pb.DASH = &bili.DASHStream{Audio: &bili.DASHMedia{ID: 30280}}
	bp.pb.AcceptAudioQualities = []bili.QualityOption{{}, {}}
	for _, size := range [][2]int{{1920, 1080}, {launchWinW, launchWinH}, {1100, 720}} {
		tt.SetSize(size[0], size[1])
		tt.Frame()
		tt.Frame()
		rotate, ok := tt.Find("旋转画面")
		full, _ := tt.Find("全屏")
		if !ok || rotate.X+rotate.W > full.X {
			t.Fatalf("%v: rotate at %+v (%v), want it before 全屏 at %+v", size, rotate, ok, full)
		}
		before := a.videoRotation.of(bp.pl.vp).turns
		if err := tt.Click("旋转画面"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if got := a.videoRotation.of(bp.pl.vp).turns; got != (before+1)%4 {
			t.Fatalf("%v: %d quarter turns after a click at %d", size, got, before)
		}
	}
}

// #1566: a video in a window of its own turns by its own button and keys, and
// leaves the other windows' pictures alone.
func TestBiliWindowRotates1566(t *testing.T) {
	t.Parallel()
	a, tt, _ := newBiliTestApp(t, &stubBiliService{})
	a.switchMode(modeBili)
	a.setBiliWindowMode(biliWindowModeMulti)
	a.biliOpenVideo(bili.Video{BVID: "BV1rot000001", CID: 11, Title: "山间日出"})
	a.biliOpenVideo(bili.Video{BVID: "BV1rot000002", CID: 22, Title: "海边日落"})
	waitMultiWin(t, a, []*ui.Tester{tt}, "two streams", func() bool {
		return len(a.bili.windows) == 2 && a.bili.windows[0].player.pl.vp != nil && a.bili.windows[1].player.pl.vp != nil
	})
	bw, other := a.bili.windows[0], a.bili.windows[1]
	bw.player.paused, other.player.paused = true, true
	wt := newBiliWinTester(bw, 1100, 720)
	wt.Frame()
	turns := func(want int) {
		t.Helper()
		wt.Frame()
		if got := bw.video.orientationOf(bw.player.pl.vp).turns; got != want {
			t.Fatalf("shown %d quarter turns, want %d", got, want)
		}
	}
	turns(0)
	if err := wt.Click("旋转画面"); err != nil {
		t.Fatalf("%v; texts %q", err, wt.Texts())
	}
	turns(1)
	wt.Key(0, ui.KeyR)
	turns(2)
	wt.Key(ui.Shift, ui.KeyR)
	turns(0)
	wt.Key(0, ui.KeyR)
	turns(1)
	if other.rot.turns != 0 || a.videoRotation.turns != 0 {
		t.Fatalf("the other window at %d, the main one at %d", other.rot.turns, a.videoRotation.turns)
	}
}
