package app

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	livepkg "douyin/internal/live"
	"douyin/internal/media"
)

// says reports whether tt's stage says label and value as every player's does:
// apart, at its top left, rather than as one line in a toast.
func says(t *testing.T, tt *ui.Tester, label, value string) ui.Rect {
	t.Helper()
	tt.Frame()
	l, ok := tt.Find(label)
	if !ok || !tt.HasText(value) || tt.HasText(label+" "+value) {
		t.Fatalf("want %q %q on the stage, not in a toast; texts %q", label, value, tt.Texts())
	}
	return l
}

// The wheel over a MyLive picture says the volume on that picture, as the
// other players do, and one muted comes back from 0 rather than at full.
func TestMyLiveWheelSaysVolumeOnThePicture(t *testing.T) {
	t.Parallel()
	env := newMyLiveTestEnv(t)
	env.a.switchMode(modeLive)
	env.a.liveSetLayout(liveLayout2x2)
	env.a.liveOpenRoomInSlot(0, livepkg.PlatformHuya, "660000", "", "左边的直播间", "主播甲", "")
	env.a.liveOpenRoomInSlot(1, livepkg.PlatformHuya, "660001", "", "右边的直播间", "主播乙", "")
	env.settle()
	cells := env.a.ml.cells
	second, ok := env.tt.Find(cells[1].displayTitle()) // its picture is below its title
	if !ok {
		t.Fatalf("no second room: %q", env.tt.Texts())
	}

	if !cells[1].muted { // as a second room opens
		t.Fatal("the second room opened with its sound on")
	}
	env.tt.Wheel(second.X+60, second.Y+120, 0, -120)
	at := says(t, env.tt, "音量", "5%")
	if cells[1].muted || cells[1].volume != 0.05 || cells[0].volume != 1 {
		t.Fatalf("up a notch: %g and %g (muted %v), want the second at 0.05", cells[0].volume, cells[1].volume, cells[1].muted)
	}
	if left, ok := env.tt.Find(cells[0].displayTitle()); !ok || at.X < left.X+left.W || at.Y < second.Y {
		t.Fatalf("said at %v, want over the second picture, under %v", at, second)
	}
	shot(t, env.tt, "live-wheel.png")
	env.tt.Wheel(second.X+60, second.Y+120, 0, -120)
	says(t, env.tt, "音量", "10%")
}

// The side pane says its own volume over its picture.
func TestSidePaneWheelSaysVolumeOnThePicture(t *testing.T) {
	t.Parallel()
	s := newSideHongguo(t, true)
	stage, ok := s.tt.Find("副栏画面")
	if !ok {
		t.Fatal("no side stage")
	}
	s.a.setSideVolume(0.5, false)
	s.tt.Wheel(stage.X+stage.W/2, stage.Y+stage.H/2, 0, -120)
	if at := says(t, s.tt, "音量", "55%"); at.X < stage.X {
		t.Fatalf("said at %v, want over the side's picture at %v", at, stage)
	}
	shot(t, s.tt, "side-wheel.png")
}

// 小窗 says the volume over its own picture, the main window nothing.
func TestPipWheelSaysVolumeInPip(t *testing.T) {
	t.Parallel()
	a, tt, _ := newPlayingShortVideo(t)
	a.setPip(true)
	pt := newPipTester(a, 480, 270)
	pt.Frame()
	a.setVolume(0.5, false)
	pt.HoldModifiers(ui.Alt)
	pt.Wheel(240, 120, 0, -120)
	pt.HoldModifiers(0)
	tt.Frame()
	says(t, pt, "音量", "55%")
	shot(t, pt, "pip-wheel.png")
	if tt.HasText("55%") || tt.HasText("音量 55%") {
		t.Fatalf("the main window says it too: %q", tt.Texts())
	}
}

// The side pane's progress bar shows the frame under the pointer, as the
// mode's own does.
func TestSideSeekBarShowsFrames(t *testing.T) {
	t.Parallel()
	s := newSideHongguo(t, true)
	sheet := image.NewRGBA(image.Rect(0, 0, 680, 1200))
	for i := range sheet.Pix {
		sheet.Pix[i] = 0xff
	}
	for y := range 1200 {
		for x := range 680 {
			sheet.Set(x, y, color.RGBA{uint8(x / 136 * 50), uint8(y / 240 * 50), 160, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, sheet); err != nil {
		t.Fatal(err)
	}
	s.a.hg.img = newImages(func(string) ([]byte, error) { return buf.Bytes(), nil }, s.a.post)
	s.a.hg.player.pb.Frames = &media.Frames{URLs: []string{"https://p.example/sheet"}, N: 25, Cols: 5, Rows: 5, W: 136, H: 240, Interval: 5 * time.Second}
	s.tt.Frame()
	bar, ok := s.tt.Find("副栏进度")
	if !ok {
		t.Fatal("no side seek bar")
	}
	s.tt.Move(bar.X+bar.W/2, bar.Y+bar.H/2)
	waitUntil(t, s.a, s.tt, "frame over the side's bar", func() bool { _, ok := s.tt.Find("预览画面"); return ok })
	if !s.tt.HasText("01:00") {
		t.Fatalf("no time under the frame: %q", s.tt.Texts())
	}
	shot(t, s.tt, "side-seek.png")
}
