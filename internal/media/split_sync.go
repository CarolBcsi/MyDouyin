package media

import (
	"math"
	"time"
)

const (
	splitStall     = 200 * time.Millisecond // the picture stands this long: it waits
	splitEndMargin = 500 * time.Millisecond // near video end: do not pause audio on a still last frame (#398)
	splitTailMax   = 3 * time.Second        // upper bound for draining trailing audio after video ends (#398)
	splitResync    = 400 * time.Millisecond // drift threshold to seek forward or hold ahead audio
	splitMaxNudge  = 0.08                   // normal ±8% speed nudge around the video's pace
	// splitMaxSlowNudge gives extra slowdown headroom when audio leads a video
	// running slower than the requested speed, so lip-sync converges smoothly
	// without seeking backward over already-heard dialogue (#507).
	splitMaxSlowNudge = 0.20
	splitSpeedStep    = 0.002 // speed changes this small are not worth making

	// A nudge starts once the sound is this far off the picture, and ends
	// once it is back within splitNudgeExit: in between the sound plays
	// untouched. The sound's position trails what is heard, by as much as the
	// output's buffer takes at a time, so it may lag a little further.
	splitNudgeLead = 12 * time.Millisecond
	splitNudgeLag  = 18 * time.Millisecond
	splitNudgeExit = 4 * time.Millisecond

	// At 1x a small nudge resamples the sound, which keeps drum hits whole
	// where time-stretching splices them (#1085), but moves its pitch: 1% is
	// 17 cents, where 8% is 133, more than a semitone. Sound off the picture
	// by more than these, about where lip-sync shows (it shows sooner when
	// the sound leads), is stretched back instead, at its pitch.
	splitMaxResample = 0.01
	splitStretchLead = 45 * time.Millisecond
	splitStretchLag  = 80 * time.Millisecond

	splitMinAudioSpeed = 0.5                    // lowest WSOLA time-stretch speed before pausing to wait for video
	splitBackJump      = 100 * time.Millisecond // backward video jump threshold indicating a seek or loop
	splitLeadResume    = 50 * time.Millisecond  // resume held audio once video catches up within this margin
	splitRateWindow    = 250 * time.Millisecond // sampling window for measuring effective forward video pace
)

type splitSyncAction uint8

const (
	splitActionPlay  splitSyncAction = iota // play (or keep playing) at speed
	splitActionPause                        // pause audio and wait for slower forward video to catch up
	splitActionSeek                         // seek audio to video position (and play at speed if paused)
)

type splitSyncDecision struct {
	action splitSyncAction
	speed  float64
}

// splitCorrection is how the sound is being brought back to the picture.
type splitCorrection struct {
	drift      time.Duration // picture minus sound, smoothed over their steps
	following  bool          // the picture runs slow: the sound keeps its pace
	nudging    bool
	stretching bool // too far off for splitMaxResample
}

// splitSync tracks the video clock and decides how split audio follows it.
// During continuous monotonic forward playback, audio adapts its speed to the
// video's effective forward rate (or pauses briefly if video is slower than
// splitMinAudioSpeed) rather than seeking backward over already-played
// dialogue (#507). Backward seeks only happen after an explicit seek/reset or
// a genuine backward jump of the video playhead (seek or loop).
type splitSync struct {
	lastV        time.Duration
	lastVAt      time.Time
	hasLastV     bool
	needResync   bool // set by explicit seek or genuine backward video jump
	waitingVideo bool // audio paused to let slower monotonic forward video catch up

	rateAnchorV  time.Duration
	rateAnchorAt time.Time
	vRate        float64 // the video's measured pace, 0 before it is known
	targetSpeed  float64
	correction   splitCorrection
}

// resetAfterWake resets clock tracking after exiting parked/unseen mode while
// keeping lastVAt fresh for stall detection until the restored video reports
// its new position.
func (s *splitSync) resetAfterWake(target time.Duration, now time.Time) {
	s.lastV, s.lastVAt = target, now
	s.hasLastV = false
	s.needResync = false
	s.waitingVideo = false
	s.resetPace()
}

// onSeek records an explicit seek discontinuity so the next active sync
// aligns audio to the new video position (including backward seeks).
func (s *splitSync) onSeek() {
	s.hasLastV = false
	s.needResync = true
	s.waitingVideo = false
	s.resetPace()
}

// A pause or stall ends the measured stretch of video, but audio already
// ahead of it must still wait instead of rewinding over the same dialogue.
func (s *splitSync) resetPace() {
	s.rateAnchorAt = time.Time{}
	s.vRate = 0
	s.correction = splitCorrection{}
}

// onSpeedChange resets video pace estimation when the requested playback speed
// changes.
func (s *splitSync) onSpeedChange(speed float64) {
	if speed <= 0 {
		return
	}
	s.targetSpeed = speed
	s.resetPace()
}

// observe records the latest video playhead position v at wall time now,
// detects genuine backward video jumps, and updates the effective forward
// video rate estimate.
func (s *splitSync) observe(v time.Duration, targetSpeed float64, now time.Time) {
	if targetSpeed > 0 {
		if s.targetSpeed > 0 && math.Abs(targetSpeed-s.targetSpeed) > splitSpeedStep {
			s.onSpeedChange(targetSpeed)
		} else {
			s.targetSpeed = targetSpeed
		}
	}
	if s.hasLastV && v < s.lastV-splitBackJump {
		s.onSeek()
	}
	if !s.hasLastV {
		if s.lastVAt.IsZero() || v != s.lastV {
			s.lastV, s.lastVAt = v, now
		}
		s.hasLastV = true
		s.rateAnchorV, s.rateAnchorAt = v, now
		return
	}
	if v == s.lastV {
		return
	}
	prevV, prevAt := s.lastV, s.lastVAt
	s.lastV, s.lastVAt = v, now
	if v < prevV {
		return
	}
	stepDt := now.Sub(prevAt)
	maxNormalStep := splitResync
	if stepDt > 0 && s.targetSpeed > 0 {
		maxNormalStep = max(splitResync, time.Duration(float64(stepDt)*s.targetSpeed*2))
	}
	if v-prevV > maxNormalStep {
		// Discontinuous forward jump (e.g. untracked forward seek): do not
		// pollute the pace estimate.
		s.resetPace()
	}
	if s.rateAnchorAt.IsZero() {
		s.rateAnchorV, s.rateAnchorAt = v, now
		return
	}
	dt := now.Sub(s.rateAnchorAt)
	if dt < splitRateWindow {
		return
	}
	advance := v - s.rateAnchorV
	expected := s.vRate
	if expected == 0 {
		expected = s.targetSpeed
	}
	// Media Foundation reports whole frames: within one of 24 fps, measure for
	// longer rather than take the wait for the next frame for a slower pace.
	predicted := time.Duration(float64(dt) * expected)
	if dt < time.Second && (advance-predicted).Abs() < time.Second/24 {
		return
	}
	s.rateAnchorV, s.rateAnchorAt = v, now
	sample := advance.Seconds() / dt.Seconds()
	if sample <= 0 || s.targetSpeed > 0 && sample > s.targetSpeed*1.5 {
		return
	}
	if s.vRate == 0 || math.Abs(sample-s.vRate) > 0.2*s.targetSpeed {
		s.vRate = sample
	} else {
		s.vRate = (s.vRate + sample) / 2
	}
}

// effectiveRate reports the current measured forward video rate when available
// and meaningfully slower than targetSpeed: under 96% of it, and until it is
// back to 98% once the sound follows it.
func (s *splitSync) effectiveRate(targetSpeed float64) (float64, bool) {
	threshold := 0.96
	if s.correction.following {
		threshold = 0.98
	}
	if s.vRate > 0 && s.vRate < targetSpeed*threshold {
		return s.vRate, true
	}
	return targetSpeed, false
}

// splitPlaybackSpeed is the speed to play at when requested is asked for:
// current while they are as good as the same, but target exactly.
func splitPlaybackSpeed(current, requested, target float64) float64 {
	if requested != target && math.Abs(requested-current) <= splitSpeedStep {
		return current
	}
	return requested
}

// splitPreservesPitch reports whether the sound is time-stretched at
// actualSpeed rather than resampled, as only a small nudge at 1x is (#1085).
func splitPreservesPitch(targetSpeed, actualSpeed float64) bool {
	if targetSpeed > 0 && math.Abs(targetSpeed-1) > splitSpeedStep {
		return true
	}
	return actualSpeed > 0 && math.Abs(actualSpeed-1) > splitMaxResample+1e-9
}

// audioSpeed is the speed that brings the sound, d behind the picture, back to
// it, or keeps it there: targetSpeed exactly while it is close enough.
func (s *splitSync) audioSpeed(targetSpeed float64, d time.Duration) float64 {
	if targetSpeed <= 0 {
		return 1
	}
	c := &s.correction
	if d.Abs() > splitLeadResume {
		c.drift = d
	} else {
		c.drift += (d - c.drift) / 8
	}

	rate, slower := s.effectiveRate(targetSpeed)
	c.following = slower && (c.following || c.drift < -splitNudgeExit)
	if c.nudging {
		c.nudging = c.drift.Abs() > splitNudgeExit
	} else {
		c.nudging = c.drift < -splitNudgeLead || c.drift > splitNudgeLag
	}
	nudge := c.drift.Seconds() * 0.75
	if c.stretching {
		c.stretching = math.Abs(nudge) > splitMaxResample
	} else {
		c.stretching = c.drift < -splitStretchLead || c.drift > splitStretchLag
	}

	speed, minNudge, maxNudge := targetSpeed, -splitMaxNudge, splitMaxNudge
	switch {
	case c.following:
		speed, minNudge = rate, -splitMaxSlowNudge
	case !c.stretching && !splitPreservesPitch(targetSpeed, targetSpeed):
		minNudge, maxNudge = -splitMaxResample, splitMaxResample
	}
	if c.nudging {
		speed *= 1 + min(max(nudge, minNudge), maxNudge)
	}
	floor := min(targetSpeed, splitMinAudioSpeed)
	return max(floor, min(speed, targetSpeed*(1+splitMaxNudge)))
}

// decide returns the sync action for split audio at position a given video
// position v, requested targetSpeed, whether audio is currently playing and
// advancing (sounds), and whether the stream is near its end.
func (s *splitSync) decide(v, a time.Duration, targetSpeed float64, playing, sounds, nearVideoEnd bool) splitSyncDecision {
	d := v - a
	resync := s.needResync
	s.needResync = false
	waiting := !playing && s.waitingVideo
	var dec splitSyncDecision
	switch {
	case !resync && nearVideoEnd && (waiting || playing && d < 0):
		dec = splitSyncDecision{action: splitActionPlay, speed: targetSpeed}
	case resync && d.Abs() > splitResync, d > splitResync && (!playing || sounds):
		dec = splitSyncDecision{action: splitActionSeek, speed: targetSpeed}
	case !nearVideoEnd && (d < -splitResync || waiting && d < -splitLeadResume):
		dec = splitSyncDecision{action: splitActionPause}
	default:
		s.waitingVideo = false
		return splitSyncDecision{action: splitActionPlay, speed: s.audioSpeed(targetSpeed, d)}
	}
	s.waitingVideo = dec.action == splitActionPause
	s.correction = splitCorrection{}
	return dec
}
