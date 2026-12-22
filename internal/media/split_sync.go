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
	// splitNudgeEnter and splitNudgeExit keep steady playback pinned to the
	// target speed across frame-step and audio-buffer jitter while keeping
	// picture-sound drift within lip-sync tolerance (#1060, #1085).
	splitNudgeEnter = 30 * time.Millisecond
	splitNudgeExit  = 8 * time.Millisecond
	// splitMaxSlowNudge gives extra slowdown headroom when audio leads a video
	// running slower than the requested speed, so lip-sync converges smoothly
	// without seeking backward over already-heard dialogue (#507).
	splitMaxSlowNudge  = 0.20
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
	vRate        float64
	hasVRate     bool
	targetSpeed  float64
	nudging      bool // actively pulling drift back inside splitNudgeExit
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
	s.hasVRate, s.vRate = false, 0
	s.nudging = false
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
		if s.targetSpeed > 0 && (targetSpeed-s.targetSpeed > 0.002 || s.targetSpeed-targetSpeed > 0.002) {
			s.onSpeedChange(targetSpeed)
		} else {
			s.targetSpeed = targetSpeed
		}
	}
	if !s.hasLastV {
		if s.lastVAt.IsZero() || v != s.lastV {
			s.lastV, s.lastVAt = v, now
		}
		s.hasLastV = true
		s.rateAnchorV, s.rateAnchorAt = v, now
		return
	}
	if v < s.lastV-splitBackJump {
		s.lastV, s.lastVAt = v, now
		s.needResync = true
		s.waitingVideo = false
		s.nudging = false
		s.hasVRate, s.vRate = false, 0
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
		s.rateAnchorV, s.rateAnchorAt = v, now
		s.hasVRate, s.vRate = false, 0
		return
	}
	if s.rateAnchorAt.IsZero() {
		s.rateAnchorV, s.rateAnchorAt = v, now
		return
	}
	if dt := now.Sub(s.rateAnchorAt); dt >= splitRateWindow {
		sample := (v - s.rateAnchorV).Seconds() / dt.Seconds()
		if sample > 0 && (s.targetSpeed <= 0 || sample <= s.targetSpeed*1.5) {
			if !s.hasVRate {
				s.vRate = sample
				s.hasVRate = true
			} else if sample > s.vRate {
				s.vRate = 0.3*s.vRate + 0.7*sample
			} else {
				s.vRate = 0.5*s.vRate + 0.5*sample
			}
		}
		s.rateAnchorV, s.rateAnchorAt = v, now
	}
}

// effectiveRate reports the current measured forward video rate when available
// and meaningfully slower than targetSpeed.
func (s *splitSync) effectiveRate(targetSpeed float64) (float64, bool) {
	if s.hasVRate && s.vRate > 0 && targetSpeed > 0 && s.vRate < targetSpeed*(1-splitMaxNudge/2) {
		return s.vRate, true
	}
	return targetSpeed, false
}

// splitPreservesPitch reports whether split audio should run mygo/audio's WSOLA
// time-stretcher at actual speed for a user-requested target speed. At nominal
// 1x playback, normal ±splitMaxNudge clock-sync nudges stay in the resampler
// so WSOLA overlap-add crossfades do not smear drum attacks or cancel stereo
// highs (#1085); explicit speed changes and slow-video pacing beyond normal
// nudge range still preserve pitch.
func splitPreservesPitch(targetSpeed, actualSpeed float64) bool {
	if targetSpeed <= 0 {
		targetSpeed = 1
	}
	if math.Abs(targetSpeed-1) > 0.002 {
		return true
	}
	return actualSpeed > 0 && math.Abs(actualSpeed-1) > splitMaxNudge+1e-6
}

func (s *splitSync) audioSpeed(targetSpeed float64, d time.Duration) float64 {
	if targetSpeed <= 0 {
		return 1
	}
	base := targetSpeed
	minNudge := -splitMaxNudge
	if rate, slower := s.effectiveRate(targetSpeed); slower && (s.nudging || d < -splitNudgeExit) {
		base = rate
		minNudge = -splitMaxSlowNudge
	} else {
		if s.nudging {
			if d >= -splitNudgeExit && d <= splitNudgeExit {
				s.nudging = false
				return targetSpeed
			}
		} else {
			if d >= -splitNudgeEnter && d <= splitNudgeEnter {
				return targetSpeed
			}
			s.nudging = true
		}
	}
	nudge := min(max(d.Seconds()*0.5, minNudge), splitMaxNudge)
	r := base * (1 + nudge)
	floor := min(targetSpeed, splitMinAudioSpeed)
	return max(floor, min(r, targetSpeed*(1+splitMaxNudge)))
}

// decide returns the sync action for split audio at position a given video
// position v, requested targetSpeed, whether audio is currently playing and
// advancing (sounds), and whether the stream is near its end.
func (s *splitSync) decide(v, a time.Duration, targetSpeed float64, playing, sounds, nearVideoEnd bool) splitSyncDecision {
	d := v - a

	if !playing {
		if s.waitingVideo && !s.needResync {
			if nearVideoEnd {
				s.waitingVideo = false
				s.nudging = false
				return splitSyncDecision{action: splitActionPlay, speed: targetSpeed}
			}
			if d > splitResync {
				s.waitingVideo = false
				s.nudging = false
				return splitSyncDecision{action: splitActionSeek, speed: targetSpeed}
			}
			if d >= -splitLeadResume {
				s.waitingVideo = false
				return splitSyncDecision{action: splitActionPlay, speed: s.audioSpeed(targetSpeed, d)}
			}
			s.nudging = false
			return splitSyncDecision{action: splitActionPause}
		}
		if s.needResync {
			s.needResync = false
			if d > splitResync || d < -splitResync {
				s.nudging = false
				return splitSyncDecision{action: splitActionSeek, speed: targetSpeed}
			}
			return splitSyncDecision{action: splitActionPlay, speed: s.audioSpeed(targetSpeed, d)}
		}
		if d > splitResync {
			s.nudging = false
			return splitSyncDecision{action: splitActionSeek, speed: targetSpeed}
		}
		if d < -splitResync && !nearVideoEnd {
			s.waitingVideo = true
			s.nudging = false
			return splitSyncDecision{action: splitActionPause}
		}
		return splitSyncDecision{action: splitActionPlay, speed: s.audioSpeed(targetSpeed, d)}
	}

	if s.needResync {
		s.needResync = false
		if d > splitResync || d < -splitResync {
			s.nudging = false
			return splitSyncDecision{action: splitActionSeek, speed: targetSpeed}
		}
		return splitSyncDecision{action: splitActionPlay, speed: s.audioSpeed(targetSpeed, d)}
	}
	if nearVideoEnd && d < 0 {
		s.nudging = false
		return splitSyncDecision{action: splitActionPlay, speed: targetSpeed}
	}
	if d > splitResync && sounds {
		s.nudging = false
		return splitSyncDecision{action: splitActionSeek, speed: targetSpeed}
	}
	if d < -splitResync {
		s.waitingVideo = true
		s.nudging = false
		return splitSyncDecision{action: splitActionPause}
	}
	return splitSyncDecision{action: splitActionPlay, speed: s.audioSpeed(targetSpeed, d)}
}
