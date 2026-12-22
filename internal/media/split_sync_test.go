package media

import (
	"math"
	"testing"
	"time"
)

type splitSimStats struct {
	forwardSeeks  int
	backwardSeeks int
	pauses        int
	maxAudioPos   time.Duration
	audioPos      time.Duration
	audioSpeed    float64
	playing       bool
	minDrift      time.Duration
	maxDrift      time.Duration
}

func runSplitSim(t *testing.T, targetSpeed float64, startV time.Duration, videoPosAt func(elapsed time.Duration) time.Duration, total time.Duration) (*splitSync, splitSimStats) {
	t.Helper()
	const tick = time.Second / 60
	base := time.Date(2026, 12, 10, 21, 0, 0, 0, time.UTC)

	var s splitSync
	st := splitSimStats{
		audioPos:    startV,
		maxAudioPos: startV,
		audioSpeed:  targetSpeed,
	}
	var lastA time.Duration
	var lastAAt time.Time

	for elapsed := time.Duration(0); elapsed <= total; elapsed += tick {
		now := base.Add(elapsed)
		if st.playing {
			st.audioPos += time.Duration(float64(tick) * st.audioSpeed)
			if st.audioPos != lastA {
				lastA, lastAAt = st.audioPos, now
			}
			if st.audioPos > st.maxAudioPos {
				st.maxAudioPos = st.audioPos
			}
		}

		v := videoPosAt(elapsed)
		s.observe(v, targetSpeed, now)
		if now.Sub(s.lastVAt) > splitStall {
			s.resetPace()
			st.playing = false
			continue
		}

		sounds := st.playing && now.Sub(lastAAt) < 100*time.Millisecond
		dec := s.decide(v, st.audioPos, targetSpeed, st.playing, sounds, false)
		switch dec.action {
		case splitActionPause:
			if st.playing {
				st.pauses++
			}
			st.playing = false
		case splitActionSeek:
			if v < st.audioPos {
				st.backwardSeeks++
			} else if v > st.audioPos {
				st.forwardSeeks++
			}
			st.audioPos = v
			lastA, lastAAt = v, time.Time{}
			st.audioSpeed = dec.speed
			st.playing = true
		case splitActionPlay:
			st.audioSpeed = dec.speed
			st.playing = true
		}

		d := v - st.audioPos
		if elapsed == 0 || d < st.minDrift {
			st.minDrift = d
		}
		if elapsed == 0 || d > st.maxDrift {
			st.maxDrift = d
		}
	}
	return &s, st
}

// #507: At 2x requested speed when Windows Media Foundation's video-only stream
// only advances monotonically at ~0.85x (exact #507 trace: 17.70s -> 19.37s ->
// 21.13s across 2s intervals), split audio must never seek backward over
// already-played dialogue; instead it adapts smoothly to the video's pace.
func TestSplitSync2xSlowVideoNeverRewindsAudio(t *testing.T) {
	startV := 17*time.Second + 700*time.Millisecond
	const frameDur = time.Second / 30

	// Quantize to 30fps frames advancing at 0.85x real-time, matching the
	// .700 / .367 / .133 frame timestamps in the #507 diagnostic trace.
	videoAt := func(elapsed time.Duration) time.Duration {
		raw := time.Duration(float64(elapsed) * 0.85)
		frames := raw / frameDur
		return startV + frames*frameDur
	}

	s, st := runSplitSim(t, 2.0, startV, videoAt, 12*time.Second)
	if st.backwardSeeks != 0 {
		t.Fatalf("backwardSeeks = %d, want 0 (2-second dialogue echo regression)", st.backwardSeeks)
	}
	if st.forwardSeeks != 0 {
		t.Fatalf("forwardSeeks = %d, want 0", st.forwardSeeks)
	}
	if !st.playing {
		t.Fatal("audio ended paused instead of tracking steady 0.85x video")
	}
	if math.Abs(st.audioSpeed-0.85) > 0.10 {
		t.Fatalf("settled audioSpeed = %.3f, want ~0.85", st.audioSpeed)
	}
	finalV := videoAt(12 * time.Second)
	if drift := finalV - st.audioPos; drift < -100*time.Millisecond || drift > 100*time.Millisecond {
		t.Fatalf("final lip-sync drift = %v (v=%v, a=%v), want within ±100ms", drift, finalV, st.audioPos)
	}
	if rate, slower := s.effectiveRate(2.0); !slower || math.Abs(rate-0.85) > 0.10 {
		t.Fatalf("effectiveRate = (%.3f, %v), want (~0.85, true)", rate, slower)
	}
}

// When video advances monotonically slower than splitMinAudioSpeed (0.25x at
// 2x target), audio slows to the minimum WSOLA speed and pauses cleanly to
// wait for video rather than rewinding over already-spoken dialogue (#507).
func TestSplitSyncVerySlowVideoHoldsWithoutRewind(t *testing.T) {
	startV := 10 * time.Second
	const frameDur = time.Second / 30
	videoAt := func(elapsed time.Duration) time.Duration {
		raw := time.Duration(float64(elapsed) * 0.25)
		return startV + (raw/frameDur)*frameDur
	}

	_, st := runSplitSim(t, 2.0, startV, videoAt, 8*time.Second)
	if st.backwardSeeks != 0 {
		t.Fatalf("backwardSeeks = %d, want 0", st.backwardSeeks)
	}
	if st.pauses == 0 {
		t.Fatal("expected audio to pause and wait for 0.25x video, got 0 pauses")
	}
	if st.minDrift < -splitResync-50*time.Millisecond {
		t.Fatalf("minDrift = %v, want >= %v", st.minDrift, -splitResync-50*time.Millisecond)
	}
}

// A genuine backward video jump (user seek or loop restart) must immediately
// seek audio to the new video position, both during normal playback and while
// audio is holding for a slow video.
func TestSplitSyncBackwardSeekAndLoopImmediatelyResync(t *testing.T) {
	base := time.Date(2026, 12, 10, 21, 0, 0, 0, time.UTC)

	t.Run("untracked backward jump from 20s to 5s", func(t *testing.T) {
		var s splitSync
		s.observe(20*time.Second, 2.0, base)
		if dec := s.decide(20*time.Second, 20*time.Second, 2.0, true, true, false); dec.action != splitActionPlay {
			t.Fatalf("steady action = %v, want play", dec.action)
		}

		// Video jumps backward to 5s.
		now := base.Add(16 * time.Millisecond)
		s.observe(5*time.Second, 2.0, now)
		dec := s.decide(5*time.Second, 20*time.Second, 2.0, true, true, false)
		if dec.action != splitActionSeek {
			t.Fatalf("after backward jump action = %v, want seek", dec.action)
		}
		if dec.speed != 2.0 {
			t.Fatalf("after backward jump speed = %.2f, want 2.0", dec.speed)
		}
	})

	t.Run("backward jump while audio is paused waiting for slow video", func(t *testing.T) {
		var s splitSync
		s.observe(20*time.Second, 2.0, base)
		// Audio leads past splitResync -> enters waitingVideo pause.
		if dec := s.decide(20*time.Second, 20*time.Second+500*time.Millisecond, 2.0, true, true, false); dec.action != splitActionPause {
			t.Fatalf("expected hold pause, got %v", dec.action)
		}
		if !s.waitingVideo {
			t.Fatal("waitingVideo = false after lead pause")
		}

		// Video loops back to 1ms.
		now := base.Add(33 * time.Millisecond)
		s.observe(time.Millisecond, 2.0, now)
		dec := s.decide(time.Millisecond, 20*time.Second+500*time.Millisecond, 2.0, false, false, false)
		if dec.action != splitActionSeek {
			t.Fatalf("after loop jump during hold action = %v, want seek", dec.action)
		}
		if s.waitingVideo {
			t.Fatal("waitingVideo remained true after backward jump")
		}
	})

	t.Run("explicit seek backward via onSeek", func(t *testing.T) {
		var s splitSync
		s.observe(20*time.Second, 2.0, base)
		s.onSeek()
		now := base.Add(50 * time.Millisecond)
		s.observe(5*time.Second, 2.0, now)
		dec := s.decide(5*time.Second, 20*time.Second, 2.0, false, false, false)
		if dec.action != splitActionSeek {
			t.Fatalf("after explicit onSeek action = %v, want seek", dec.action)
		}
	})
}

// Normal 1x and 2x playback where video keeps up with targetSpeed stays
// tightly lip-synced via ±8% nudge with zero seeks and zero pauses.
func TestSplitSyncNormal1xAnd2xTightLipSync(t *testing.T) {
	for _, speed := range []float64{1.0, 2.0} {
		t.Run("speed", func(t *testing.T) {
			const frameDur = time.Second / 30
			startV := 5 * time.Second
			videoAt := func(elapsed time.Duration) time.Duration {
				raw := time.Duration(float64(elapsed) * speed)
				return startV + (raw/frameDur)*frameDur
			}

			// Start with a 120ms offset to exercise nudge convergence.
			const tick = time.Second / 60
			base := time.Date(2026, 12, 10, 21, 0, 0, 0, time.UTC)
			var s splitSync
			audioPos := startV + 120*time.Millisecond
			audioSpeed := speed
			playing := true
			seeks, pauses := 0, 0
			for elapsed := time.Duration(0); elapsed <= 8*time.Second; elapsed += tick {
				now := base.Add(elapsed)
				if playing {
					audioPos += time.Duration(float64(tick) * audioSpeed)
				}
				v := videoAt(elapsed)
				s.observe(v, speed, now)
				dec := s.decide(v, audioPos, speed, playing, true, false)
				switch dec.action {
				case splitActionSeek:
					seeks++
					audioPos = v
				case splitActionPause:
					pauses++
					playing = false
				case splitActionPlay:
					audioSpeed = dec.speed
					playing = true
				}
			}
			if seeks != 0 || pauses != 0 {
				t.Fatalf("speed=%.1fx: seeks=%d pauses=%d, want 0/0", speed, seeks, pauses)
			}
			finalV := videoAt(8 * time.Second)
			if drift := finalV - audioPos; drift < -50*time.Millisecond || drift > 50*time.Millisecond {
				t.Fatalf("speed=%.1fx: final drift = %v, want within ±50ms", speed, drift)
			}
		})
	}
}

// When a slow video recovers back to full 2x speed, audio climbs back up to
// 2x smoothly with zero backward seeks and re-locks lip-sync.
func TestSplitSyncRecoversWhenSlowVideoSpeedsBackUp(t *testing.T) {
	startV := 10 * time.Second
	const frameDur = time.Second / 30
	videoAt := func(elapsed time.Duration) time.Duration {
		var raw time.Duration
		if elapsed <= 4*time.Second {
			raw = time.Duration(float64(elapsed) * 0.85)
		} else {
			raw = time.Duration(float64(4*time.Second)*0.85) + time.Duration(float64(elapsed-4*time.Second)*2.0)
		}
		return startV + (raw/frameDur)*frameDur
	}

	_, st := runSplitSim(t, 2.0, startV, videoAt, 10*time.Second)
	if st.backwardSeeks != 0 {
		t.Fatalf("backwardSeeks = %d, want 0", st.backwardSeeks)
	}
	if math.Abs(st.audioSpeed-2.0) > 0.15 {
		t.Fatalf("recovered audioSpeed = %.3f, want ~2.0", st.audioSpeed)
	}
	finalV := videoAt(10 * time.Second)
	if drift := finalV - st.audioPos; drift < -100*time.Millisecond || drift > 100*time.Millisecond {
		t.Fatalf("recovered lip-sync drift = %v, want within ±100ms", drift)
	}
}

func TestSplitSyncResumeAfterSlowVideo(t *testing.T) {
	var s splitSync
	now := time.Now()
	s.observe(0, 1, now)
	s.observe(150*time.Millisecond, 1, now.Add(300*time.Millisecond))
	if _, slow := s.effectiveRate(1); !slow {
		t.Fatal("expected slow video before interruption")
	}
	s.resetPace()
	at := 180 * time.Millisecond
	s.observe(at, 1, now.Add(time.Minute))
	if got := s.decide(at, at, 1, false, false, false); got.action != splitActionPlay || got.speed != 1 {
		t.Fatalf("resumed synchronized tracks at %+v, want play at 1x", got)
	}
}

// Forward catch-up when audio falls behind video (> splitResync) still seeks
// forward cleanly, and nearVideoEnd never pauses or rewinds ahead audio (#398).
func TestSplitSyncForwardCatchupAndNearEnd(t *testing.T) {
	base := time.Date(2026, 12, 10, 21, 0, 0, 0, time.UTC)
	var s splitSync
	s.observe(10*time.Second, 2.0, base)

	// Audio behind video by 600ms while sounding -> forward seek.
	if dec := s.decide(10*time.Second, 9*time.Second+400*time.Millisecond, 2.0, true, true, false); dec.action != splitActionSeek {
		t.Fatalf("behind audio action = %v, want seek", dec.action)
	}

	// Near video end with audio 500ms ahead -> keep playing at targetSpeed (#398).
	if dec := s.decide(76*time.Second+800*time.Millisecond, 77*time.Second+300*time.Millisecond, 1.5, true, true, true); dec.action != splitActionPlay || dec.speed != 1.5 {
		t.Fatalf("nearVideoEnd ahead decision = %+v, want play@1.5", dec)
	}
}

// #1085: Steady nominal-1x playback with a continuous clock or frame-centered
// video timestamps (24–60fps) stays pinned at exact 1.0x with zero speed
// nudges; floored staircase timestamps center without WSOLA and then stay
// pinned at exact 1.0x.
func TestSplitSyncSteady1xStaysPinnedAtTargetSpeed(t *testing.T) {
	const tick = time.Second / 60
	base := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		name     string
		frameDur time.Duration
	}{
		{"continuous", 0},
		{"24fps", time.Second / 24},
		{"25fps", time.Second / 25},
		{"30fps", time.Second / 30},
		{"60fps", time.Second / 60},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var s splitSync
			var audio float64
			playing := false
			for elapsed := time.Duration(0); elapsed <= 10*time.Second; elapsed += tick {
				now := base.Add(elapsed)
				if playing {
					audio += tick.Seconds()
				}
				v := elapsed
				if tc.frameDur > 0 {
					v = ((elapsed + tc.frameDur/2) / tc.frameDur) * tc.frameDur
				}
				a := (time.Duration(audio*float64(time.Second)) / (10 * time.Millisecond)) * (10 * time.Millisecond)
				s.observe(v, 1.0, now)
				dec := s.decide(v, a, 1.0, playing, playing, false)
				if dec.action != splitActionPlay {
					t.Fatalf("at %v: action = %v, want play", elapsed, dec.action)
				}
				if dec.speed != 1.0 {
					t.Fatalf("at %v (v=%v a=%v d=%v): speed = %.6f, want exact 1.0", elapsed, v, a, v-a, dec.speed)
				}
				if splitPreservesPitch(1.0, dec.speed) {
					t.Fatalf("at %v: splitPreservesPitch(1.0, %.6f) = true, want false", elapsed, dec.speed)
				}
				playing = true
			}
		})
	}

	// Edge-aligned floored 24fps staircase: may center once without WSOLA,
	// then must stay pinned at exact 1.0x for the remainder of playback.
	t.Run("24fps_floored_centers_then_pins", func(t *testing.T) {
		const frameDur = time.Second / 24
		var s splitSync
		audio := 0.0
		audioSpeed := 1.0
		playing := false
		for elapsed := time.Duration(0); elapsed <= 10*time.Second; elapsed += tick {
			now := base.Add(elapsed)
			if playing {
				audio += tick.Seconds() * audioSpeed
			}
			v := (elapsed / frameDur) * frameDur
			a := (time.Duration(audio*float64(time.Second)) / (10 * time.Millisecond)) * (10 * time.Millisecond)
			s.observe(v, 1.0, now)
			dec := s.decide(v, a, 1.0, playing, playing, false)
			if dec.action != splitActionPlay {
				t.Fatalf("at %v: action = %v, want play", elapsed, dec.action)
			}
			if splitPreservesPitch(1.0, dec.speed) {
				t.Fatalf("at %v: splitPreservesPitch(1.0, %.6f) = true", elapsed, dec.speed)
			}
			if elapsed >= 4*time.Second && dec.speed != 1.0 {
				t.Fatalf("at %v: speed = %.6f after centering, want exact 1.0", elapsed, dec.speed)
			}
			audioSpeed = dec.speed
			playing = true
		}
	})
}

// #1085: A startup offset (v=66.7ms, a=0) nudges audio cleanly back into
// lip-sync without enabling WSOLA, snaps to exact 1.0x once inside
// splitNudgeExit, and remains pinned at 1.0x thereafter.
func TestSplitSyncHysteresisConvergesAndSnapsToTarget(t *testing.T) {
	const tick = time.Second / 60
	const frameDur = time.Second / 30
	base := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

	var s splitSync
	audio := 0.0
	audioSpeed := 1.0
	playing := false
	pinnedAt := time.Duration(-1)

	for elapsed := time.Duration(0); elapsed <= 10*time.Second; elapsed += tick {
		now := base.Add(elapsed)
		if playing {
			audio += tick.Seconds() * audioSpeed
		}
		v := 2*frameDur + (elapsed/frameDur)*frameDur
		a := (time.Duration(audio*float64(time.Second)) / (10 * time.Millisecond)) * (10 * time.Millisecond)
		s.observe(v, 1.0, now)
		dec := s.decide(v, a, 1.0, playing, playing, false)
		if dec.action != splitActionPlay {
			t.Fatalf("at %v: action = %v, want play", elapsed, dec.action)
		}
		if splitPreservesPitch(1.0, dec.speed) {
			t.Fatalf("at %v: splitPreservesPitch(1.0, %.6f) = true during normal catch-up", elapsed, dec.speed)
		}
		audioSpeed = dec.speed
		playing = true
		if pinnedAt < 0 && elapsed > 0 && dec.speed == 1.0 {
			pinnedAt = elapsed
		} else if pinnedAt >= 0 && dec.speed != 1.0 {
			t.Fatalf("at %v (after snapping at %v): speed drifted off 1.0 to %.6f (v=%v a=%v)", elapsed, pinnedAt, dec.speed, v, a)
		}
	}
	if pinnedAt < 0 || pinnedAt > 6*time.Second {
		t.Fatalf("pinnedAt = %v, want convergence to exact 1.0x within 6s", pinnedAt)
	}
}

func TestSplitPreservesPitchOnlyWhenNeeded(t *testing.T) {
	cases := []struct {
		target, actual float64
		want           bool
	}{
		{1.0, 1.0, false},
		{1.0, 1.033, false},
		{1.0, 1.08, false},
		{1.0, 0.92, false},
		{1.0, 0.85, true}, // slow-video adaptive pacing below normal nudge range
		{1.25, 1.25, true},
		{1.5, 1.5, true},
		{2.0, 2.0, true},
		{0.75, 0.75, true},
	}
	for _, tc := range cases {
		if got := splitPreservesPitch(tc.target, tc.actual); got != tc.want {
			t.Errorf("splitPreservesPitch(%.3f, %.3f) = %v, want %v", tc.target, tc.actual, got, tc.want)
		}
	}
}
