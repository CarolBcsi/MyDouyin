package app

import (
	"errors"
	"io"
	"time"
)

// midplayReload has an on-demand video opened again, where it got to and with
// addresses asked for anew, once it fails or stands still as it plays: what
// leaving the video and coming back does (#1427, #1434). Once, until it has
// played on for vodReloadGap, so a video that will not play stops with its
// error, or moves on to another line, instead of opening forever.
type midplayReload struct {
	played time.Duration // since it was opened
	used   bool
}

// moved notes how far the video played on; a jump is not playing.
func (r *midplayReload) moved(step time.Duration) {
	if step > 0 && step < 2*time.Second {
		r.played += step
	}
	if r.played >= vodReloadGap {
		r.used = false
	}
}

// take reports whether vp is to be opened again now, and spends the one time.
func (r *midplayReload) take(vp videoPlayer) bool {
	if r.used || r.played == 0 || vp == nil {
		return false
	}
	err := vp.Err()
	if (err == nil || errors.Is(err, io.EOF)) && pictureWait(vp) < vodStallReload {
		return false
	}
	*r = midplayReload{used: true}
	return true
}

// midplayCause is why take opened vp again, for app.log.
func midplayCause(vp videoPlayer) string {
	if err := vp.Err(); err != nil && !errors.Is(err, io.EOF) {
		return err.Error()
	}
	return "no new picture for " + pictureWait(vp).Round(100*time.Millisecond).String()
}
