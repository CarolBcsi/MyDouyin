package app

import (
	"testing"

	"douyin/internal/bili"
	livepkg "douyin/internal/live"

	"github.com/egoist/mygo/ui"
)

// #1544: in a window the user made full screen, the player's 全屏 has the
// video fill it, and leaving 全屏 by the button or Escape keeps the window
// full screen. A window the player made full screen goes back with it.
func TestSystemFullScreen1544PlayerButton(t *testing.T) {
	t.Parallel()
	for _, system := range []bool{true, false} {
		for _, way := range []string{"button", "escape"} {
			t.Run(onOff(system, "system full screen/", "window/")+way, func(t *testing.T) {
				t.Parallel()
				a, tt := newBiliPlayingApp(t, &stubBiliService{})
				tt.SetSize(1400, 860)
				a.winFS = system
				press := func(name string) {
					t.Helper()
					tt.Move(500, 300)
					tt.Move(510, 300)
					tt.Frame()
					if err := tt.Click(name); err != nil {
						t.Fatalf("%s: %v in %q", name, err, tt.Texts())
					}
					tt.Frame()
				}
				press("全屏")
				if !a.theater || !a.fullScreen() {
					t.Fatalf("全屏: theater %v, full screen %v, want both", a.theater, a.fullScreen())
				}
				if way == "button" {
					press("退出全屏")
				} else {
					tt.Key(0, ui.KeyEscape)
					tt.Frame()
				}
				if a.theater || a.fullScreen() != system {
					t.Fatalf("after leaving: theater %v, full screen %v, want false, %v", a.theater, a.fullScreen(), system)
				}
			})
		}
	}
}

// #1544: 网页全屏 in the user's full-screen window fills it and comes back
// without taking the window out, and is not what 全屏 later goes back to.
func TestSystemFullScreen1544Theater(t *testing.T) {
	t.Parallel()
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, winFS: true, theaterPrev: true})
	a.toggleTheater()
	if !a.theater || !a.fullScreen() {
		t.Fatalf("网页全屏: theater %v, full screen %v", a.theater, a.fullScreen())
	}
	a.toggleFullScreen()
	if a.theater || !a.fullScreen() {
		t.Fatalf("退出全屏: theater %v, full screen %v", a.theater, a.fullScreen())
	}
}

// #1544: going to another mode and back restores the video's 全屏 and leaves
// the user's full-screen window alone, playing or not.
func TestSystemFullScreen1544ModeSwitch(t *testing.T) {
	t.Parallel()
	a, _ := edgeHGPlaying(t)
	a.winFS = true
	a.switchMode(modeDouyin)
	checkModeView(t, a, modeDouyin, true, false)
	a.switchMode(modeHongguo)
	checkModeView(t, a, modeHongguo, true, false)
	a.toggleFullScreen()
	a.switchMode(modeDouyin)
	checkModeView(t, a, modeDouyin, true, false)
	a.switchMode(modeHongguo)
	checkModeView(t, a, modeHongguo, true, true)
	a.hgStopPlayer()
	checkModeView(t, a, modeHongguo, true, false)
}

// #1544: a room of 聚合直播 fills the user's full-screen window and gives the
// grid back, the window kept.
func TestSystemFullScreen1544LiveGrid(t *testing.T) {
	t.Parallel()
	env := newMyLiveTestEnv(t)
	a := env.a
	a.switchMode(modeLive)
	a.liveSetLayout(liveLayout2x2)
	a.liveOpenRoomInSlot(1, livepkg.PlatformHuya, "660000", "", "直播", "主播", "")
	env.settle()
	a.winFS = true
	a.liveToggleFullScreen(1)
	env.settle()
	if !a.theater || !a.fullScreen() || a.ml.maximizedSlot != 1 {
		t.Fatalf("全屏: theater %v, full screen %v, slot %d", a.theater, a.fullScreen(), a.ml.maximizedSlot)
	}
	env.tt.Key(0, ui.KeyEscape)
	env.tt.Frame()
	if a.theater || !a.fullScreen() || a.ml.maximizedSlot != -1 {
		t.Fatalf("Escape: theater %v, full screen %v, slot %d", a.theater, a.fullScreen(), a.ml.maximizedSlot)
	}
}

// #1544: a B 站 window of its own does the same.
func TestSystemFullScreen1544BiliWindow(t *testing.T) {
	t.Parallel()
	a, _, _ := newBiliTestApp(t, &stubBiliService{})
	a.switchMode(modeBili)
	a.setBiliWindowMode(biliWindowModeMulti)
	a.biliOpenVideo(bili.Video{AID: 1, BVID: "BV1fs1544001", Title: "独立窗口"})
	bw := a.bili.windows[0]
	for _, system := range []bool{true, false} {
		for _, leave := range []func(){bw.toggleFullScreen, func() { bw.setFullScreen(false) }} {
			bw.winFS = system
			bw.toggleFullScreen()
			if !bw.theater || !bw.fullScreen() {
				t.Fatalf("system %v, 全屏: theater %v, full screen %v", system, bw.theater, bw.fullScreen())
			}
			leave()
			if bw.theater || bw.fullScreen() != system {
				t.Fatalf("system %v, after leaving: theater %v, full screen %v", system, bw.theater, bw.fullScreen())
			}
		}
	}
}
