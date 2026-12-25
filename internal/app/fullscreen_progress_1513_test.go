package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// checkFullscreenProgress hides a player's controls windowed and in 全屏, with
// 全屏隐藏进度条 off and on: only 全屏 with it on goes without the thin line,
// and the controls still come back with their own bar (#1513).
func checkFullscreenProgress(t *testing.T, a *app, tt *ui.Tester) {
	t.Helper()
	x := float32(300)
	for _, tc := range []struct{ full, hide, line bool }{
		{false, false, true}, {true, false, true}, {true, true, false}, {false, true, true},
	} {
		a.winFS, a.fsHideProgress = tc.full, tc.hide
		tt.Frame()
		x += 20
		tt.Move(x, 300)
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
		if _, ok := tt.Find("进度"); !ok {
			t.Fatalf("%+v: moving the mouse brought no progress bar", tc)
		}
		tt.Advance(controlsHideAfter + 500*time.Millisecond)
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
		if _, ok := tt.Find("进度"); ok {
			t.Fatalf("%+v: the controls did not hide", tc)
		}
		if _, ok := tt.Find("迷你进度条"); ok != tc.line {
			t.Fatalf("%+v: thin line shown is %v", tc, ok)
		}
	}
}

func TestFullscreenHidesProgress1513(t *testing.T) {
	t.Parallel()
	t.Run("抖音", func(t *testing.T) {
		p := stub("推荐", 1)
		p.list[0].v.Duration = time.Minute
		ready(t, p.list[0])
		a := withRoots(&app{pages: []*page{p}})
		checkFullscreenProgress(t, a, newTester(a))
	})
	t.Run("B 站", func(t *testing.T) {
		a, tt := newBiliPlayingApp(t, &stubBiliService{})
		waitUntil(t, a, tt, "stream", func() bool { return a.bili.player.pl.vp != nil })
		fp := a.bili.player.pl.vp.(*fakeHGVideoPlayer)
		fp.mu.Lock()
		fp.pos, fp.dur = 30*time.Second, time.Minute
		fp.mu.Unlock()
		tt.SetSize(1100, 760)
		checkFullscreenProgress(t, a, tt)
	})
}

// The switch is off on a first launch, and what it is set to is kept.
func TestFullscreenHideProgressSetting1513(t *testing.T) {
	t.Parallel()
	a := settingsApp(t, `{}`)
	if b, err := json.Marshal(a.current()); a.fsHideProgress || err != nil || strings.Contains(string(b), "fullscreenHideProgress") {
		t.Fatalf("first launch: %v, saves %s, %v", a.fsHideProgress, b, err)
	}
	tt := newTesterSized(a, 1100, 820)
	a.openSettings(settingsWatch)
	tt.Frame()
	clickScrolled(t, tt, "全屏隐藏进度条开关")
	b, err := json.Marshal(a.current())
	if err != nil {
		t.Fatal(err)
	}
	if !settingsApp(t, string(b)).fsHideProgress {
		t.Fatalf("not kept: %s", b)
	}
}
