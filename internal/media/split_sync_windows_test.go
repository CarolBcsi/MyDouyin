//go:build windows

package media

import (
	"math"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
)

type delayedPCM struct {
	silentPCMDecoder
	ready chan struct{}
}

func (d *delayedPCM) Read(buf []float32) (int, error) {
	<-d.ready
	return d.silentPCMDecoder.Read(buf)
}

func TestWindowsSplitWaitsForStarvedAudio(t *testing.T) {
	t.Parallel()
	l, _ := reenteringLive(t)
	dec := &delayedPCM{silentPCMDecoder{frames: 10 * sampleRate}, make(chan struct{})}
	release := sync.OnceFunc(func() { close(dec.ready) })
	t.Cleanup(release)
	ap := audio.NewPlayer(dec)
	ap.SetVolume(0)
	start := time.Now().Add(-300 * time.Millisecond)
	l.split = &splitAudio{split: fakeSplitSource{dur: 10 * time.Second}, native: "fallback", p: ap, playAt: start, lastAAt: start}
	l.Play()
	vp := l.Player()
	vp.Seek(300 * time.Millisecond)
	ap.Play()
	l.Sync()
	if vp.Playing() || !ap.Playing() {
		t.Fatal("starved audio must keep reading while the picture waits")
	}
	l.Sync()
	if vp.Playing() || ap.Position() != 0 {
		t.Fatal("waiting for data advanced the picture or skipped audio")
	}
	release()
	for deadline := time.Now().Add(2 * time.Second); !vp.Playing() && time.Now().Before(deadline); {
		l.Sync()
		time.Sleep(time.Millisecond)
	}
	if !vp.Playing() || ap.Position() < vp.Position()-splitLeadResume {
		t.Fatalf("playback did not resume in sync at video %v, sound %v", vp.Position(), ap.Position())
	}
}

func TestWindowsSplitSeekWaitsForMovingPicture(t *testing.T) {
	t.Parallel()
	l, _ := reenteringLive(t)
	ap := audio.NewPlayer(&silentPCMDecoder{frames: 10 * sampleRate})
	ap.SetVolume(0)
	l.split = &splitAudio{split: fakeSplitSource{dur: 10 * time.Second}, p: ap}
	l.Play()
	l.Seek(5 * time.Second)
	l.Sync()
	if ap.Playing() {
		t.Fatal("audio started on the reported target before the picture moved")
	}
	l.Player().Seek(5*time.Second + time.Second/30)
	l.Sync()
	if !ap.Playing() || ap.Position() < 5*time.Second {
		t.Fatalf("audio did not resume at the new picture, position %v", ap.Position())
	}
}

// #507: Driving splitAudio.syncVideoLocked at l.speed=2.0 when video advances
// monotonically at 0.85x must not backward-seek audio, and a subsequent genuine
// backward video jump (20s -> 5s) must immediately seek audio to 5s.
func TestWindowsSplitAudio2xSlowVideoNoBackwardSeek(t *testing.T) {
	t.Parallel()
	l, _ := reenteringLive(t)
	l.paused = false
	l.loop = false
	l.speed = 2.0

	dec := &silentPCMDecoder{frames: int64(sampleRate) * 60}
	ap := audio.NewPlayer(dec)
	ap.SetPreservesPitch(true)
	ap.SetVolume(0)
	ap.Seek(17*time.Second + 700*time.Millisecond)
	ap.SetSpeed(2.0)
	ap.Play()

	l.split = &splitAudio{
		split: fakeSplitSource{dur: 60 * time.Second},
		p:     ap,
		speed: 2.0,
	}
	l.split.attachEnd(l)

	base := time.Now()
	startV := 17*time.Second + 700*time.Millisecond
	const tick = time.Second / 60
	const frameDur = time.Second / 30

	l.mu.Lock()
	for elapsed := time.Duration(0); elapsed <= 3*time.Second; elapsed += tick {
		raw := time.Duration(float64(elapsed) * 0.85)
		v := startV + (raw/frameDur)*frameDur
		l.split.syncVideoLocked(l, v, 60*time.Second, false, false, base.Add(elapsed))
	}
	seekAtSlow := l.split.seekAt
	pace, slower := l.split.effectiveRate(2.0)

	// Now simulate a genuine backward seek from ~20.2s to 5s.
	l.split.syncVideoLocked(l, 5*time.Second, 60*time.Second, false, false, base.Add(3*time.Second+tick))
	seekAtBack := l.split.seekAt
	posAfterBack := ap.Position()
	l.mu.Unlock()

	if !seekAtSlow.IsZero() {
		t.Fatalf("syncVideoLocked backward-sought audio during monotonic 0.85x video playback (seekAt=%v)", seekAtSlow)
	}
	if !slower || pace < 0.7 || pace > 1.0 {
		t.Fatalf("effectiveRate = (%.3f, %v), want (~0.85, true)", pace, slower)
	}
	if seekAtBack.IsZero() {
		t.Fatal("syncVideoLocked did not seek audio after genuine backward video jump to 5s")
	}
	if posAfterBack < 4500*time.Millisecond || posAfterBack > 5500*time.Millisecond {
		t.Fatalf("audio position after backward jump = %v, want ~5s", posAfterBack)
	}
}

// #507: Setting speed != 1 before Media Foundation becomes ready marks
// ratePending so Live.Sync re-applies the target rate once vp.Ready() is true.
func TestWindowsLiveRatePendingAppliedOnReady(t *testing.T) {
	t.Parallel()
	l, _ := reenteringLive(t)
	l.SetSpeed(2.0)
	l.Play()

	l.mu.Lock()
	pendingBefore := l.ratePending
	l.mu.Unlock()
	if !pendingBefore {
		t.Fatal("ratePending = false after Play() at 2x before first Sync")
	}

	l.Sync()

	l.mu.Lock()
	pendingAfter := l.ratePending
	vpReady := l.vpReady
	l.mu.Unlock()
	if pendingAfter || !vpReady {
		t.Fatalf("after Sync(): ratePending=%v vpReady=%v, want false/true", pendingAfter, vpReady)
	}
	if got := l.Player().Rate(); got != 2.0 {
		t.Fatalf("vp.Rate() = %v, want 2.0", got)
	}
}

// #1085: the player stretches only what splitPreservesPitch says, and goes
// back to the user's speed exactly.
func TestWindowsSplitAudio1xBypassesWSOLAAndSnapsExactTarget(t *testing.T) {
	t.Parallel()
	l, _ := reenteringLive(t)
	l.paused = false
	ap := audio.NewPlayer(&silentPCMDecoder{frames: int64(sampleRate) * 30})
	ap.SetVolume(0)
	l.split = &splitAudio{split: fakeSplitSource{dur: 30 * time.Second}, p: ap}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.split.syncVideoLocked(l, 67*time.Millisecond, 30*time.Second, false, false, time.Now())
	if speed := ap.Speed(); speed <= 1 || speed > 1.0101 || ap.PreservesPitch() {
		t.Fatalf("starts 67 ms behind at %.6fx, preserving pitch %v", speed, ap.PreservesPitch())
	}

	for _, tc := range []struct {
		request, target, want float64
		pitch                 bool
	}{
		{1.0015, 1, 1.0015, false},
		{1, 1, 1, false},
		{0.919770, 1, 0.919770, true},
		{0.920235, 1, 0.919770, true},
		{1, 1, 1, false},
		{0.920235, 0.920235, 0.920235, true},
		{0.991, 1, 0.991, false},
		{0.9905, 1, 0.991, false},
		{1, 1, 1, false},
		{2, 2, 2, true},
		{1, 1, 1, false},
	} {
		l.split.setSpeed(tc.request, tc.target)
		if speed, pitch := ap.Speed(), ap.PreservesPitch(); math.Abs(speed-tc.want) > 1e-6 || pitch != tc.pitch {
			t.Errorf("asked for %.6fx on the way to %.6fx: plays at %.6fx, preserving pitch %v, want %.6fx, %v",
				tc.request, tc.target, speed, pitch, tc.want, tc.pitch)
		}
	}
}
