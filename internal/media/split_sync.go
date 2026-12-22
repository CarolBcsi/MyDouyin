package media

import (
	"math"
	"time"
)

const (
	splitStall        = 200 * time.Millisecond // the picture stands this long: it waits
	splitEndMargin    = 500 * time.Millisecond // near video end: do not pause audio on a still last frame (#398)
	splitTailMax      = 3 * time.Second        // upper bound for draining trailing audio after video ends (#398)
	splitResync       = 400 * time.Millisecond // drift threshold to seek forward or hold ahead audio
	splitMaxNudge     = 0.08                   // normal ±8% speed nudge around the video's pace
	splitMaxSlowNudge = 0.20
	splitSpeedStep    = 0.002
	// 音频位置随输出缓冲区更新，可能略低于实际进度，允许更大的表观滞后。
	splitNudgeLead = 12 * time.Millisecond
	splitNudgeLag  = 18 * time.Millisecond
	splitNudgeExit = 4 * time.Millisecond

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

type splitCorrection struct {
	drift     time.Duration
	following bool
	nudging   bool
}

// Media Foundation 的画面可能持续慢于目标速度。此时回退音频会重复播放已听过的对白（#507）。
type splitSync struct {
	lastV        time.Duration
	lastVAt      time.Time
	hasLastV     bool
	needResync   bool // set by explicit seek or genuine backward video jump
	waitingVideo bool // audio paused to let slower monotonic forward video catch up

	rateAnchorV  time.Duration
	rateAnchorAt time.Time
	vRate        float64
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

func (s *splitSync) onSpeedChange(speed float64) {
	if speed <= 0 {
		return
	}
	s.targetSpeed = speed
	s.resetPace()
}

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
	// Media Foundation 按帧报告位置。相差不到一个 24 fps 帧时，延长采样以免把帧间停顿当成降速。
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

func splitPlaybackSpeed(current, requested, target float64) float64 {
	if requested != target && math.Abs(requested-current) <= splitSpeedStep {
		return current
	}
	return requested
}

// mygo/audio 的 WSOLA 会抹平鼓点等瞬态，原速播放时的普通校时走重采样（#1085）。
func splitPreservesPitch(targetSpeed, actualSpeed float64) bool {
	if targetSpeed > 0 && math.Abs(targetSpeed-1) > splitSpeedStep {
		return true
	}
	return actualSpeed > 0 && (actualSpeed < 1-splitMaxNudge || actualSpeed > 1+splitMaxNudge)
}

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
	speed, minNudge := targetSpeed, -splitMaxNudge
	if c.following {
		speed, minNudge = rate, -splitMaxSlowNudge
		// 估速在重采样下限附近波动时，以该下限为基准，仍按持续的音画偏差校时。
		const resampleFloor = 1 - splitMaxNudge
		if targetSpeed == 1 && math.Abs(rate-resampleFloor) < 0.01 {
			speed = resampleFloor
		}
	}

	if c.nudging {
		c.nudging = c.drift.Abs() > splitNudgeExit
	} else {
		c.nudging = c.drift < -splitNudgeLead || c.drift > splitNudgeLag
	}
	if c.nudging {
		nudge := min(max(c.drift.Seconds()*0.75, minNudge), splitMaxNudge)
		speed *= 1 + nudge
	}
	floor := min(targetSpeed, splitMinAudioSpeed)
	return max(floor, min(speed, targetSpeed*(1+splitMaxNudge)))
}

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
