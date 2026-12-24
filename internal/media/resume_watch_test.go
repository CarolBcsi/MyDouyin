package media

import (
	"testing"
	"time"
)

// After a long pause app.log gets one line telling how far the sound came
// with the picture in the first seconds (#347); a short pause gets none.
func TestResumeWatch(t *testing.T) {
	t.Parallel()
	t0 := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	at := func(d time.Duration) time.Time { return t0.Add(d) }
	s := time.Second

	var w resumeWatch
	w.pause(at(0))
	w.pause(at(30 * s)) // still the same pause
	w.resume(at(3*time.Minute), 40*s, 40*s, 1.5, false)
	if got := w.report(at(3*time.Minute+s), 41*s, 40*s); got != "" {
		t.Errorf("reported before the watch was over: %q", got)
	}
	w.sought()
	const want = "split: resumed after 3m0s paused: in 2s the picture moved 2s and the sound 600ms, the sound sought 1 times, target 1.50x, speed changed=false, video seek=false, picture minus sound 0s to 1.4s"
	if got := w.report(at(3*time.Minute+2*s), 42*s, 40*s+600*time.Millisecond); got != want {
		t.Errorf("report = %q, want %q", got, want)
	}
	if got := w.report(at(3*time.Minute+5*s), 45*s, 45*s); got != "" {
		t.Errorf("reported twice: %q", got)
	}

	w.pause(at(4 * time.Minute))
	w.resume(at(4*time.Minute+5*s), 50*s, 50*s, 1, true)
	if got := w.report(at(4*time.Minute+8*s), 53*s, 53*s); got != "" {
		t.Errorf("reported a 5 s pause: %q", got)
	}
}
