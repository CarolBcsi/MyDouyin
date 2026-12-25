package app

import (
	"errors"
	"log"
	"time"

	"github.com/egoist/mygo/ui"
	mfvideo "github.com/egoist/mygo/ui/video"
)

// errPictureFrozen: the picture stood still while the clock and the sound
// went on, and neither a nudge nor a seek got it going again (#1511).
var errPictureFrozen = errors.New("media: the picture stood still while the video played on")

// frozenSteps is how long the picture may stand while the clock runs on
// before each thing tried, in turn: a nudge of the rate, a seek to where the
// video is, opening it again.
var frozenSteps = [...]time.Duration{2 * time.Second, 3 * time.Second, 5 * time.Second}

const (
	thawNudge = iota + 1
	thawSeek
	thawReopen
)

// frozenSteady is how many pictures in a row count the last freeze as over: a
// decoder dropping all but key frames shows one now and then.
const frozenSteady = 60

// frozenPicture finds a Media Engine whose clock runs on, sound and progress
// bar with it, while no new picture comes: Media Foundation drops pictures
// once decoding falls behind its clock, and may never stop by itself. A clock
// that stands waits for data, which watchState times.
type frozenPicture struct {
	last     time.Time
	pos      time.Duration
	pictures uint64
	stood    time.Duration // the picture, with the clock running
	shown    uint64        // since the last thing tried
	tries    int
}

// step takes the player as a frame of the window draws it, and returns what
// to try now, 0 for nothing. watching is whether new pictures are due at all.
func (f *frozenPicture) step(now time.Time, pos time.Duration, pictures uint64, watching bool) int {
	dt, moved, fresh := now.Sub(f.last), pos > f.pos, pictures-f.pictures
	first := f.last.IsZero()
	f.last, f.pos, f.pictures = now, pos, pictures
	if first || !watching || pictures == 0 {
		f.stood = 0
		return 0
	}
	if fresh > 0 {
		f.stood = 0
		if f.shown += fresh; f.shown >= frozenSteady {
			f.tries = 0
		}
		return 0
	}
	if !moved || dt > time.Second || f.tries == len(frozenSteps) { // dt: the window drew nothing meanwhile
		return 0
	}
	if f.stood += dt; f.stood < frozenSteps[f.tries] {
		return 0
	}
	f.stood, f.shown = 0, 0
	f.tries++
	return f.tries
}

// thaw gets a frozen picture of p moving again, the least disturbing way
// first, for a video whose pictures always move (movesAlways).
func (p *streamPlayer) thaw(now time.Time) {
	vp, ok := p.engine.(*ui.VideoPlayer) // Source Reader's pictures come from its own clock
	if !p.movesAlways || !ok || p.live == nil || p.err != nil {
		return
	}
	pos, dur := vp.Position(), vp.Duration()
	// Out of sight no picture is asked for, and at the end the sound may
	// outlast the picture.
	watching := !p.paused && vp.Ready() && vp.Playing() && !vp.Buffering() && !p.live.Seeking() &&
		!mfvideo.Unseen(vp) && (dur <= 0 || dur-pos > 5*time.Second)
	try := p.frozen.step(now, pos, vp.PictureCount(), watching)
	if try == 0 {
		return
	}
	log.Printf("player: the picture stood still for %v at %v while the video played on, %d pictures shown, try %d of %d",
		frozenSteps[try-1], pos.Round(time.Millisecond), vp.PictureCount(), try, len(frozenSteps))
	switch try {
	case thawNudge:
		// A change of rate ends Media Foundation's dropping of pictures
		// without a gap in the sound, as mygo does for a window shown again.
		rate := vp.Rate()
		vp.SetRate(rate * 1.001)
		vp.SetRate(rate)
	case thawSeek:
		p.live.Seek(pos)
	case thawReopen:
		p.err = errPictureFrozen
	}
}
