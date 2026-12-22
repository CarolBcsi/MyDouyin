//go:build windows

package media

import (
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

// #1085: At 1.0x playback, splitAudio keeps WSOLA pitch preservation off during
// normal clock-sync nudges, snaps back to exact 1.0x (even from within 0.2%),
// and re-enables pitch preservation when the user switches to 2.0x.
func TestWindowsSplitAudio1xBypassesWSOLAAndSnapsExactTarget(t *testing.T) {
	l, _ := reenteringLive(t)
	l.paused = false
	l.loop = false
	l.speed = 1.0

	ap := audio.NewPlayer(&silentPCMDecoder{frames: int64(sampleRate) * 30})
	ap.SetVolume(0)
	ap.SetPreservesPitch(splitPreservesPitch(l.speed, l.speed))

	l.split = &splitAudio{
		split: fakeSplitSource{dur: 30 * time.Second},
		p:     ap,
	}
	l.split.attachEnd(l)

	base := time.Now()
	l.mu.Lock()
	// Startup offset v=66.7ms, a=0 triggers a catch-up nudge without WSOLA.
	l.split.syncVideoLocked(l, 67*time.Millisecond, 30*time.Second, false, false, base)
	if ap.PreservesPitch() {
		l.mu.Unlock()
		t.Fatal("PreservesPitch = true during 1.0x startup nudge, want false")
	}
	if l.split.speed <= 1.0 || l.split.speed > 1.08 {
		got := l.split.speed
		l.mu.Unlock()
		t.Fatalf("startup nudge speed = %.4f, want in (1.0, 1.08]", got)
	}

	// Simulate an audio speed stuck within 0.2% of 1.0; snapping to target must
	// still push exact 1.0 to the player.
	l.split.speed = 1.0015
	l.split.setSpeed(1.0, 1.0)
	if l.split.speed != 1.0 || ap.PreservesPitch() {
		gotSpeed, gotPitch := l.split.speed, ap.PreservesPitch()
		l.mu.Unlock()
		t.Fatalf("after snap: speed=%.4f preservesPitch=%v, want 1.0/false", gotSpeed, gotPitch)
	}

	// Explicit 2x enables WSOLA; returning to 1x disables it again.
	l.split.setSpeed(2.0, 2.0)
	if !ap.PreservesPitch() || l.split.speed != 2.0 {
		gotSpeed, gotPitch := l.split.speed, ap.PreservesPitch()
		l.mu.Unlock()
		t.Fatalf("at 2.0x: speed=%.4f preservesPitch=%v, want 2.0/true", gotSpeed, gotPitch)
	}
	l.split.setSpeed(1.0, 1.0)
	if ap.PreservesPitch() || l.split.speed != 1.0 {
		gotSpeed, gotPitch := l.split.speed, ap.PreservesPitch()
		l.mu.Unlock()
		t.Fatalf("back at 1.0x: speed=%.4f preservesPitch=%v, want 1.0/false", gotSpeed, gotPitch)
	}
	l.mu.Unlock()
}
