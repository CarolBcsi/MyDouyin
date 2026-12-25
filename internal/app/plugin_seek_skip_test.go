package app

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

func playDongpianEpisode(t *testing.T) (*pluginTestEnv, *pluginApp) {
	t.Helper()
	env := newPluginTestEnv(t)
	env.a.switchMode(pluginMode("dongpian"))
	p := env.a.activePlugin()
	env.wait(t, "home", func() bool { return p.homeLoaded })
	if err := env.tt.Click("凡人修仙传"); err != nil {
		t.Fatal(err)
	}
	env.wait(t, "episode and its danmaku", func() bool {
		return p.player != nil && p.player.pl.vp != nil && len(p.player.episodes) > 1 && p.player.dmLoaded
	})
	return env, p
}

// 懂片帝 gives no preview frames: resting on the bar shows the video's own
// picture there, from a silent player that closes once the pointer is gone.
func TestPluginSeekPeekShowsPictureWithoutSprites(t *testing.T) {
	t.Parallel()
	env, p := playDongpianEpisode(t)
	main := env.lastVideo()
	bar, ok := env.tt.Find("进度")
	if !ok {
		t.Fatal("no progress bar")
	}
	env.tt.Move(bar.X+bar.W/2, bar.Y+bar.H/2)
	env.tt.Frame()
	if env.lastVideo() != main {
		t.Fatal("passing over the bar opened a player")
	}
	env.tt.Advance(2 * seekPeekDelay)
	env.wait(t, "preview picture", func() bool { return env.lastVideo() != main && env.tt.HasText("预览画面") })
	peek := env.lastVideo()
	if got := peek.Position(); got != 12*time.Minute || peek.Playing() || !peek.muted {
		t.Fatalf("preview at %v, playing %v, muted %v; want 12m, still and silent", got, peek.Playing(), peek.muted)
	}
	if got := main.Position(); got == 12*time.Minute {
		t.Fatal("hovering moved the video itself")
	}
	env.tt.Move(bar.X+bar.W/4, bar.Y+bar.H/2)
	env.wait(t, "preview follows the pointer", func() bool { return peek.Position() == 6*time.Minute })
	if env.lastVideo() != peek {
		t.Fatal("moving along the bar opened another player")
	}
	env.tt.Move(bar.X+bar.W/2, 5)
	env.tt.Advance(seekPeekIdle + time.Second)
	env.wait(t, "preview closed", func() bool { return env.a.hoverPreview == nil })
	if p.player.pl.vp != videoPlayer(main) {
		t.Fatal("the video itself was closed")
	}
}

func skipTestDanmaku() (list []dmBullet) {
	var seq uint64
	for s := range 24 * 60 {
		n := 12
		if s >= 30 && s < 120 || s >= 22*60 {
			n = 2
		}
		for i := range n {
			seq++
			list = append(list, dmBullet{At: time.Duration(s) * time.Second, Text: fmt.Sprint("弹幕", i), Seq: seq})
		}
	}
	return list
}

func TestPluginSkipButtonFromDanmaku(t *testing.T) {
	t.Parallel()
	env, p := playDongpianEpisode(t)
	pl := p.player
	env.tt.Frame()
	if env.tt.HasText("跳过片头") {
		t.Fatal("offered to skip an opening nothing tells of")
	}
	pl.danmaku = skipTestDanmaku()
	env.tt.Frame()
	if err := env.tt.Click("跳过片头"); err != nil {
		t.Fatal(err)
	}
	if got := env.lastVideo().Position(); got != 2*time.Minute {
		t.Fatalf("skipped to %v, want 2m", got)
	}
	env.wait(t, "button gone in the story", func() bool {
		return !slices.Contains(env.tt.Texts(), "跳过片头") && !slices.Contains(env.tt.Texts(), "跳过片尾")
	})

	for _, label := range []string{"片头片尾", "使用识别到的片头（2:00）"} {
		if err := env.tt.Click(label); err != nil {
			t.Fatalf("click %s: %v", label, err)
		}
		env.tt.Frame()
	}
	if pl.skip.IntroSec != 120 {
		t.Fatalf("intro rule = %ds, want 120", pl.skip.IntroSec)
	}

	env.lastVideo().setPos(22*time.Minute + 5*time.Second)
	env.tt.Frame()
	if err := env.tt.Click("跳过片尾"); err != nil {
		t.Fatal(err)
	}
	env.wait(t, "next episode past its opening", func() bool {
		return pl.epIdx == 1 && pl.pl.vp != nil && env.lastVideo().Position() == 2*time.Minute
	})
}

func TestReadSkipMarksNeedsAClearStep(t *testing.T) {
	t.Parallel()
	const dur = 24 * time.Minute
	list := skipTestDanmaku()
	cut := func(from, to time.Duration) (out []dmBullet) {
		for _, b := range list {
			if b.At < from || b.At >= to {
				out = append(out, b)
			}
		}
		return out
	}
	flat := make([]dmBullet, 0, len(list))
	for i := range int(dur/time.Second) * 12 {
		flat = append(flat, dmBullet{At: time.Duration(i) * time.Second / 12})
	}
	for _, tc := range []struct {
		name         string
		list         []dmBullet
		loaded       bool
		intro, outro time.Duration
	}{
		{"both", list, true, 2 * time.Minute, 22 * time.Minute},
		{"only the first part has come", cut(5*time.Minute, dur), false, 2 * time.Minute, 0},
		{"the last part failed to load", cut(20*time.Minute, dur), true, 2 * time.Minute, 0},
		{"no opening or ending", flat, true, 0, 0},
		{"no danmaku", nil, true, 0, 0},
	} {
		if m := readSkipMarks(tc.list, dur, tc.loaded); m.intro != tc.intro || m.outro != tc.outro {
			t.Errorf("%s: intro %v, outro %v; want %v, %v", tc.name, m.intro, m.outro, tc.intro, tc.outro)
		}
	}
}
