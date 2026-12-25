package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// #1529: settings.json had the old default step, 10, written out for
// everyone, so a 10 from before is the new default 5; any other step, and a
// 10 chosen since, stays.
func TestVolumeStep1529OldDefaultMovesToFive(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		saved       string
		keys, wheel int
	}{
		{`{"volumeStepPercent":10,"wheelVolumeStepPct":10}`, 5, 5},
		{`{"volumeStepPercent":10,"wheelVolumeStepPct":3}`, 5, 3},
		{`{"volumeStepPercent":20,"wheelVolumeStepPct":10}`, 20, 5},
		{`{"volumeStepPercent":10,"wheelVolumeStepPct":10,"volumeStepsRev":1}`, 10, 10},
	} {
		if a := settingsApp(t, tc.saved); a.volumeStep() != tc.keys || a.wheelVolumeStep() != tc.wheel {
			t.Errorf("%s: keys %d, wheel %d; want %d and %d", tc.saved, a.volumeStep(), a.wheelVolumeStep(), tc.keys, tc.wheel)
		}
	}

	// 10 picked again after the move is kept.
	a := settingsApp(t, `{"volumeStepPercent":10,"wheelVolumeStepPct":10}`)
	a.volumeStepPct = 10
	flushTestSettings(t, a)
	next := &app{}
	next.loadSettings(a.settingsFile)
	if next.volumeStep() != 10 || next.wheelVolumeStep() != 5 {
		t.Fatalf("10 chosen anew came back as keys %d, wheel %d; want 10 and 5", next.volumeStep(), next.wheelVolumeStep())
	}
}

// #1529: steps of 5% and a slider's of 1% both leave whole percentages, not
// 0.15000000000000002 or 0.5700000000000001.
func TestVolume1529HasNoDrift(t *testing.T) {
	t.Parallel()
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	tt := newTester(a)
	tt.Frame()
	a.setVolume(0, false)
	for i := 1; i <= 20; i++ {
		tt.Key(ui.Shift, ui.KeyEqual)
		if want := float64(5*i) / 100; a.volume != want {
			t.Fatalf("step %d: volume %v, want %v", i, a.volume, want)
		}
	}
	for i := range 101 {
		a.setVolume(float64(i)*0.01, false)
		if want := float64(i) / 100; a.volume != want {
			t.Fatalf("slider at %d%%: volume %v, want %v", i, a.volume, want)
		}
	}
}
