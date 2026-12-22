package app

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/media"
	"douyin/internal/plugin"
)

// subtitlePicture is the picture subtitle (PGS) on a stage, with its bitmaps.
type subtitlePicture struct {
	pic  *media.SubtitlePicture
	bmps []*ui.Bitmap
}

// draw shows track's subtitle at at over the stage, whose picture vp fits
// whole, clear of the bottom DIP the controls take. The view is built again
// when the subtitle changes, at rate.
func (sp *subtitlePicture) draw(c *ui.Context, key string, prov tvTrackProvider, track uint64, vp videoPlayer, o orientation, at time.Duration, paused bool, rate float64, stage ui.Rect, bottom float32) {
	pic, next, reading := prov.MKVSubtitlePicture(track, at)
	switch {
	case reading:
		c.After(next)
	case next > 0 && !paused:
		c.After(time.Duration(float64(next) / max(rate, 0.1)))
	}
	if pic != sp.pic {
		sp.pic, sp.bmps = pic, nil
	}
	if pic == nil || vp == nil {
		return
	}
	if sp.bmps == nil {
		for _, p := range pic.Parts {
			sp.bmps = append(sp.bmps, ui.NewBitmap(p.Image))
		}
	}
	vw, vh := vp.Size()
	if turns, _ := o.layer(); turns%2 != 0 {
		vw, vh = vh, vw
	}
	for i, r := range subtitlePictureRects(pic, vw, vh, stage.W, stage.H, bottom) {
		ui.Image(c.Key(key+string(rune('a'+i))), sp.bmps[i]).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H).
			Fit(ui.FillBox).PassThrough().ZIndex(6)
	}
}

// subtitlePictureRects is where pic's parts go on a stage of w by h that fits
// a vw by vh video whole. The subtitle's frame lies centered on the video at
// its scale: a video with the disc's black bars cut off is smaller than the
// frame, whose foot then falls on the stage's own bars. What would lie past
// the stage, or on its bottom DIP, moves in, lines keeping their distance.
func subtitlePictureRects(pic *media.SubtitlePicture, vw, vh int, w, h, bottom float32) []ui.Rect {
	fw, fh := float32(pic.W), float32(pic.H)
	if vw <= 0 || vh <= 0 {
		vw, vh = pic.W, pic.H
	}
	fit := min(w/float32(vw), h/float32(vh))
	scale := max(fit*float32(vw)/fw, fit*float32(vh)/fh)
	left, top := (w-fw*scale)/2, (h-fh*scale)/2
	rects := make([]ui.Rect, len(pic.Parts))
	var up, down float32
	for i, p := range pic.Parts {
		size := p.Image.Rect.Size()
		r := ui.Rect{X: left + float32(p.X)*scale, Y: top + float32(p.Y)*scale, W: float32(size.X) * scale, H: float32(size.Y) * scale}
		r.X = max(0, min(r.X, w-r.W))
		if r.Y+r.H/2 > h/2 {
			up = max(up, r.Y+r.H-(h-bottom))
		} else {
			down = max(down, -r.Y)
		}
		rects[i] = r
	}
	for i, r := range rects {
		if r.Y+r.H/2 > h/2 {
			rects[i].Y -= up
		} else {
			rects[i].Y += down
		}
	}
	return rects
}

// pickEmbeddedSubtitle is the embedded track to show unasked: a text one as
// tvPickEmbeddedSubtitle has it, and only in a file with none a picture one,
// if it is in lang ("off" for no language).
func pickEmbeddedSubtitle(subs []media.SubtitleTrack, lang string) uint64 {
	var text, pictures []media.SubtitleTrack
	for _, s := range subs {
		if s.Picture() {
			pictures = append(pictures, s)
		} else {
			text = append(text, s)
		}
	}
	if len(text) > 0 {
		return tvPickEmbeddedSubtitle(text)
	}
	base, _ := pluginSubtitleLang(lang, "")
	if base == "" || lang == "off" {
		return 0
	}
	if pick := pluginFindEmbeddedSubtitle(pictures, plugin.SubtitleTrack{Lang: strings.ToLower(lang)}); pick != 0 {
		return pick
	}
	return pluginFindEmbeddedSubtitle(pictures, plugin.SubtitleTrack{Lang: base}) // the other script beats none
}
