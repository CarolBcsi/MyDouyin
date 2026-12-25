package app

import (
	"fmt"
	"strings"
	"time"
)

// cadenceEvery is how much playing a line of pictureCadence covers.
const cadenceEvery = 5 * time.Second

// cadenceBounds are the upper bounds of the gaps counted: at 25 fps a window
// that looks every 16.7 ms sees a new picture after 33 or 50 ms, and one
// after 67 ms or more came late or had one before it dropped.
var cadenceBounds = [...]time.Duration{20 * time.Millisecond, 38 * time.Millisecond, 55 * time.Millisecond, 75 * time.Millisecond, 105 * time.Millisecond}

// gapCounts counts gaps by cadenceBounds, the last those over all of them.
type gapCounts struct {
	n     [len(cadenceBounds) + 1]int
	worst time.Duration
}

func (g *gapCounts) add(d time.Duration) {
	i := 0
	for i < len(cadenceBounds) && d > cadenceBounds[i] {
		i++
	}
	g.n[i]++
	g.worst = max(g.worst, d)
}

func (g *gapCounts) String() string {
	var b strings.Builder
	for i, n := range g.n {
		if i < len(cadenceBounds) {
			fmt.Fprintf(&b, "≤%d:%d ", cadenceBounds[i].Milliseconds(), n)
		} else {
			fmt.Fprintf(&b, ">%d:%d", cadenceBounds[i-1].Milliseconds(), n)
		}
	}
	return fmt.Sprintf("%s worst %d", b.String(), g.worst.Milliseconds())
}

// pictureCadence tells, for MYDOUYIN_VIDEO_DIAG, a decoder that gives its
// pictures late from a window that draws late (#1441): the gaps between new
// pictures beside those between the window's frames.
type pictureCadence struct {
	since, frameAt, pictureAt time.Time
	from, pos                 time.Duration // the position at since, and last
	last                      uint64        // the engine's picture count
	frames, pictures          int
	frameGaps, pictureGaps    gapCounts
}

// note takes a frame of the window at now, and returns a line each
// cadenceEvery of unbroken playing. A pause, buffering or a seek starts over.
func (p *pictureCadence) note(now time.Time, playing bool, count uint64, pos time.Duration) string {
	if !playing {
		*p = pictureCadence{}
		return ""
	}
	if moved := pos - p.pos; p.since.IsZero() || moved < 0 || moved > time.Second {
		*p = pictureCadence{since: now, frameAt: now, from: pos, pos: pos, last: count}
		return ""
	}
	p.pos = pos
	p.frames++
	p.frameGaps.add(now.Sub(p.frameAt))
	p.frameAt = now
	if count != p.last {
		p.pictures++
		p.last = count
		if !p.pictureAt.IsZero() {
			p.pictureGaps.add(now.Sub(p.pictureAt))
		}
		p.pictureAt = now
	}
	took := now.Sub(p.since)
	if took < cadenceEvery {
		return ""
	}
	line := fmt.Sprintf("%.1f pictures/s, %d frames with a new picture and %d repeating one in %.1fs, position moved %.2fs; ms between pictures %s; ms between window frames %s",
		float64(p.pictures)/took.Seconds(), p.pictures, p.frames-p.pictures, took.Seconds(), (pos - p.from).Seconds(), &p.pictureGaps, &p.frameGaps)
	*p = pictureCadence{since: now, frameAt: now, pictureAt: p.pictureAt, from: pos, pos: pos, last: count}
	return line
}
