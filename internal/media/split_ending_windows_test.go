//go:build windows

package media

import (
	"image"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
	"github.com/egoist/mygo/ui"
)

// finiteVideoDecoder emits a fixed number of frames and then returns io.EOF so
// ui.NewVideoPlayer reaches vp.Ended() == true while split audio still plays.
type finiteVideoDecoder struct {
	mu      sync.Mutex
	left    int
	dur     time.Duration
	frameDt time.Duration
}

func (d *finiteVideoDecoder) Next() (ui.VideoFrame, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.left <= 0 {
		return ui.VideoFrame{}, io.EOF
	}
	d.left--
	return ui.VideoFrame{Image: image.NewRGBA(image.Rect(0, 0, 4, 4)), Duration: d.frameDt}, nil
}

func (d *finiteVideoDecoder) Rewind() error                               { return nil }
func (d *finiteVideoDecoder) Seek(t time.Duration) (time.Duration, error) { return t, nil }
func (d *finiteVideoDecoder) Duration() time.Duration                     { return d.dur }

// #398: When the muted video track finishes while split audio still has
// trailing dialogue (~400ms), syncVideoLocked must not pause s.p after
// splitStall (200ms), Live.Ended/Frame/UntilEnd must wait for s.p to finish,
// and once s.p triggers OnEnd the stream reports ended without restarting s.p.
func TestSplitAudioDrainsTailAfterVideoLastFrame(t *testing.T) {
	t.Parallel()
	vdec := &finiteVideoDecoder{left: 2, dur: 1 * time.Second, frameDt: 500 * time.Millisecond}
	vp, err := ui.NewVideoPlayer(vdec)
	if err != nil {
		t.Fatal(err)
	}
	l := newLive(vp, nil, true, StreamOptions{})
	defer l.Close()
	l.paused = false
	l.speed = 1.5

	// Audio track is 1.4s; video track ends at 1.0s leaving ~400ms of tail audio.
	adec := &silentPCMDecoder{frames: int64(sampleRate) * 14 / 10}
	ap := audio.NewPlayer(adec)
	ap.SetPreservesPitch(true)
	ap.SetVolume(0)
	ap.SetSpeed(1.5)
	ap.Seek(1 * time.Second)

	l.split = &splitAudio{
		split: fakeSplitSource{dur: 1400 * time.Millisecond},
		p:     ap,
		speed: 1.5,
	}
	l.split.attachEnd(l)

	vp.Play()
	view := ui.NewTester(func(c *ui.Context) { ui.Video(c, vp).Fill() }, 4, 4)
	vpDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(vpDeadline) && !vp.Ended() {
		view.Advance(500 * time.Millisecond)
		view.Frame()
		time.Sleep(time.Millisecond)
	}
	if !vp.Ended() {
		t.Fatal("video player did not reach Ended()")
	}

	// Simulate video sitting motionless at its last frame well past splitStall (200ms).
	ap.Play()
	baseNow := time.Now()
	l.mu.Lock()
	l.split.lastV, l.split.lastVAt = 1*time.Second, baseNow
	l.split.syncVideoLocked(l, 1*time.Second, 1*time.Second, true, false, baseNow.Add(splitStall+150*time.Millisecond))
	l.mu.Unlock()

	if !ap.Playing() {
		t.Fatal("syncVideoLocked paused split audio while draining trailing dialogue after video Ended()")
	}
	if l.Ended() {
		t.Fatal("Live.Ended() = true while split audio is still draining tail")
	}
	if rem := l.UntilEnd(); rem <= 0 {
		t.Fatalf("Live.UntilEnd() = %v while draining tail, want > 0", rem)
	}
	if _, err := l.Frame(); err != nil {
		t.Fatalf("Live.Frame() err = %v while draining tail, want nil", err)
	}

	// Wait for the remaining ~400ms (at 1.5x, ~270ms wall time) to finish naturally.
	endDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(endDeadline) && !l.Ended() {
		time.Sleep(15 * time.Millisecond)
	}
	if !l.Ended() {
		t.Fatal("Live.Ended() did not become true after split audio finished")
	}
	if rem := l.UntilEnd(); rem != 0 {
		t.Fatalf("Live.UntilEnd() = %v after tail drained, want 0", rem)
	}
	if _, err := l.Frame(); err != io.EOF {
		t.Fatalf("Live.Frame() err = %v after tail drained, want io.EOF", err)
	}

	// Subsequent syncs after end must not restart audio from 0.
	l.mu.Lock()
	l.split.syncVideoLocked(l, 1*time.Second, 1*time.Second, true, false, baseNow.Add(time.Second))
	l.mu.Unlock()
	if ap.Playing() {
		t.Fatal("syncVideoLocked restarted split audio after OnEnd")
	}
}

// #398: Near the end of a non-looping VOD (within splitEndMargin) when video
// holds its last frame past splitStall without buffering, split audio keeps
// playing; mid-stream stalls still pause audio, and drainingTailLocked caps
// runaway waits at splitTailMax.
func TestSplitAudioNearEndStallAndSafetyCap(t *testing.T) {
	t.Parallel()
	l, _ := reenteringLive(t)
	l.paused = false
	l.loop = false
	l.speed = 1.5

	adec := &silentPCMDecoder{frames: int64(sampleRate) * 80}
	ap := audio.NewPlayer(adec)
	ap.SetPreservesPitch(true)
	ap.SetVolume(0)
	ap.Seek(76*time.Second + 800*time.Millisecond)
	ap.Play()

	l.split = &splitAudio{
		split: fakeSplitSource{dur: 80 * time.Second},
		p:     ap,
		speed: 1.5,
	}
	l.split.attachEnd(l)

	now := time.Now()
	const vDur = 77 * time.Second

	// Near video end (76.8s / 77.0s), picture still > splitStall without buffering: keep playing.
	l.mu.Lock()
	l.split.lastV, l.split.lastVAt = 76*time.Second+800*time.Millisecond, now
	l.split.syncVideoLocked(l, 76*time.Second+800*time.Millisecond, vDur, false, false, now.Add(splitStall+100*time.Millisecond))
	l.mu.Unlock()
	if !ap.Playing() {
		t.Fatal("syncVideoLocked paused audio near video end on still last frame")
	}

	// Safety cap: drainingTailLocked returns false once splitTailMax elapses.
	l.mu.Lock()
	l.split.tailSince = now
	stillBefore := l.split.drainingTailLocked(l, now.Add(splitTailMax-100*time.Millisecond))
	stillAfter := l.split.drainingTailLocked(l, now.Add(splitTailMax))
	l.mu.Unlock()
	if !stillBefore || stillAfter {
		t.Fatalf("drainingTailLocked before=%v after=%v, want true then false", stillBefore, stillAfter)
	}

	// Mid-stream stall (10s / 77s) past splitStall must still pause audio.
	l.mu.Lock()
	l.split.lastV, l.split.lastVAt = 10*time.Second, now
	l.split.syncVideoLocked(l, 10*time.Second, vDur, false, false, now.Add(splitStall+100*time.Millisecond))
	l.mu.Unlock()
	if ap.Playing() {
		t.Fatal("syncVideoLocked failed to pause audio on mid-stream video stall")
	}
}

func TestSplitShortEOFTolerance(t *testing.T) {
	t.Parallel()
	total := int64(77 * sampleRate) // 77s short drama
	if splitShortEOF(total-int64(sampleRate/2), total) {
		t.Fatal("500ms shorter audio track falsely classified as truncated stream")
	}
	if !splitShortEOF(int64(40*sampleRate), total) {
		t.Fatal("mid-stream EOF at 40s/77s was not classified as truncated stream")
	}
	if splitShortEOF(0, 0) {
		t.Fatal("unknown length falsely classified as truncated stream")
	}
}
