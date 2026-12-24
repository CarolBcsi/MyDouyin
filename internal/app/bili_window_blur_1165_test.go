package app

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
)

// biliTwoWindowsPlaying opens two MyBili video windows, both playing, with
// 切走窗口时 set to action.
func biliTwoWindowsPlaying(t *testing.T, action string) (a *app, w1, w2 *biliWindow, testers []*ui.Tester) {
	t.Helper()
	svc := &stubBiliService{
		detailFn: func(_ context.Context, bvid string) (bili.VideoDetail, error) {
			v := bili.Video{AID: 1, BVID: bvid, CID: 11, Title: "窗口" + bvid, Duration: 3 * time.Minute}
			return bili.VideoDetail{Video: v, Pages: []bili.Page{{Index: 1, CID: 11, Duration: 3 * time.Minute}}}, nil
		},
		playURLFn: func(_ context.Context, bvid string, cid int64, _ int) (bili.Playback, error) {
			return bili.Playback{URL: "https://example.invalid/" + bvid, CID: cid, Quality: 64, Duration: 3 * time.Minute}, nil
		},
	}
	a, mainT, _ := newBiliTestApp(t, svc)
	a.switchMode(modeBili)
	a.setBiliWindowMode(biliWindowModeMulti)
	a.blurAction = action
	w1 = a.biliOpenVideoInWindow(nil, bili.Video{AID: 1, BVID: "BV1blur00001", CID: 11, Title: "一号"}, 0, nil, false)
	w2 = a.biliOpenVideoInWindow(nil, bili.Video{AID: 2, BVID: "BV1blur00002", CID: 11, Title: "二号"}, 0, nil, false)
	testers = []*ui.Tester{mainT, newBiliWinTester(w1, 1180, 720), newBiliWinTester(w2, 1180, 720)}
	waitMultiWin(t, a, testers, "both windows playing", func() bool {
		return plays(w1) && plays(w2)
	})
	return a, w1, w2, testers
}

func plays(bw *biliWindow) bool {
	bp := bw.player
	return bp != nil && bp.pl.vp != nil && !bp.paused && bp.pl.vp.Playing()
}

// settleBlur does blur, a window losing the keyboard, and waits for the check
// that follows blurSettle later, which finds the app active or not.
func settleBlur(t *testing.T, a *app, testers []*ui.Tester, active bool, blur func()) {
	t.Helper()
	checked := false
	a.appActive = func() bool { checked = true; return active }
	blur()
	waitMultiWin(t, a, testers, "blur to settle", func() bool { return checked })
}

func wantPlaying(t *testing.T, step string, want map[*biliWindow]bool) {
	t.Helper()
	for bw, on := range want {
		if got := plays(bw); got != on {
			t.Fatalf("%s: window %d plays = %v, want %v", step, bw.id, got, on)
		}
	}
}

// #1165: with 自动暂停, going to another app from a MyBili video window
// pauses every playing window, and coming back plays them on.
func TestBiliWindowsPauseAsTheAppIsLeft(t *testing.T) {
	t.Parallel()
	a, w1, w2, testers := biliTwoWindowsPlaying(t, blurPause)

	w1.awayOff = true
	settleBlur(t, a, testers, false, a.windowBlurred) // w1's blur, as Alt+Tab goes to another app
	wantPlaying(t, "after leaving", map[*biliWindow]bool{w1: false, w2: false})

	a.cameBack() // back to either window
	wantPlaying(t, "after coming back", map[*biliWindow]bool{w1: true, w2: true})
}

// #1165: moving between the app's own windows is not leaving it.
func TestBiliWindowsPlayOnBetweenOwnWindows(t *testing.T) {
	t.Parallel()
	a, w1, w2, testers := biliTwoWindowsPlaying(t, blurPause)

	settleBlur(t, a, testers, true, a.windowBlurred) // the keyboard went to another window of the app
	a.cameBack()
	wantPlaying(t, "after switching windows", map[*biliWindow]bool{w1: true, w2: true})
}

func TestBiliWindowsPauseBetweenOwnWindows(t *testing.T) {
	t.Parallel()
	a, w1, w2, testers := biliTwoWindowsPlaying(t, blurKeep)
	main := testers[0]
	a.openModeSettings(modeBili)
	main.Frame()
	tvClickScrolled(t, a, main, "切换窗口时暂停开关")
	main.Advance(250 * time.Millisecond)
	main.Frame()
	shot(t, main, "bili-pause.png")
	w1.awayOff = true
	settleBlur(t, a, testers, true, func() { a.checkWindowBlur(w1) })
	a.cameBack()
	wantPlaying(t, "switch to second player and return", map[*biliWindow]bool{w1: false, w2: true})

	a.biliTogglePlayFor(w1.player)
	w2.awayOff = true
	settleBlur(t, a, testers, true, func() { a.checkWindowBlur(w2) })
	a.cameBack()
	wantPlaying(t, "back from main", map[*biliWindow]bool{w1: false, w2: false})

	a.biliTogglePlayFor(w1.player)
	a.blurAction = blurPause
	settleBlur(t, a, testers, false, func() { a.checkWindowBlur(w1) })
	wantPlaying(t, "external app", map[*biliWindow]bool{w1: false, w2: false})
	a.cameBack()
	wantPlaying(t, "back from external app", map[*biliWindow]bool{w1: true, w2: false})
}

// #1165: coming back plays on only what leaving paused, not a window the
// user paused, and 不处理 pauses nothing.
func TestBiliWindowsKeepTheUsersPause(t *testing.T) {
	t.Parallel()
	a, w1, w2, _ := biliTwoWindowsPlaying(t, blurPause)
	a.biliTogglePlayFor(w2.player) // the user pauses window 2

	a.leftApp()
	wantPlaying(t, "after leaving", map[*biliWindow]bool{w1: false, w2: false})
	a.cameBack()
	wantPlaying(t, "after coming back", map[*biliWindow]bool{w1: true, w2: false})

	a.blurAction = blurKeep
	a.leftApp()
	wantPlaying(t, "不处理", map[*biliWindow]bool{w1: true})
}

// #1165: minimizing a video window follows 切走窗口时 though the main window
// takes the keyboard: 自动暂停 pauses it until it is restored, and 不处理
// leaves it playing.
func TestBiliWindowMinimizeFollowsBlurAction(t *testing.T) {
	t.Parallel()
	a, w1, w2, _ := biliTwoWindowsPlaying(t, blurPause)

	w1.minimized()
	a.cameBack() // the main window takes the keyboard
	wantPlaying(t, "minimized", map[*biliWindow]bool{w1: false, w2: true})
	w1.restored()
	wantPlaying(t, "restored", map[*biliWindow]bool{w1: true, w2: true})

	a.blurAction = blurKeep
	w1.minimized()
	wantPlaying(t, "minimized with 不处理", map[*biliWindow]bool{w1: true})
	w1.restored()
}

// #1165 with #510: the click that brings a paused-away window back does not
// pause what coming back played on.
func TestBiliWindowActivatingClickKeepsPlaying(t *testing.T) {
	t.Parallel()
	a, w1, _, testers := biliTwoWindowsPlaying(t, blurPause)
	tt := testers[1]
	a.now = tt.Now

	a.leftApp()
	tt.Press(400, 300)
	a.cameBack()
	tt.Release(400, 300)
	tt.Frame()
	if !plays(w1) {
		t.Fatal("the activating click paused the window coming back")
	}
	tt.Advance(time.Second)
	tt.ClickAt(400, 300)
	tt.Frame()
	if plays(w1) {
		t.Fatal("a later click on the picture did not pause")
	}
}
