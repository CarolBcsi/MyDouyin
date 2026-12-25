package app

import (
	"context"
	"net/http"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/media"
)

const (
	seekPeekDelay = 200 * time.Millisecond // a pointer passing over the bar opens nothing
	seekPeekStep  = 2 * time.Second        // a move within one step keeps the picture shown
	seekPeekIdle  = 15 * time.Second       // kept open this long after the pointer left the bar
)

// pluginSeekPeek is a second, silent player of pl's stream standing at hoverAt,
// for a source that gives no preview frames: its picture is what the seek tip
// shows. It takes the place of a cover's hover preview, so one of the two at
// most is open. Nil until it has a picture, and where a second player is not
// to be had.
func (a *app) pluginSeekPeek(c *ui.Context, p *pluginApp, pl *pluginPlayer, hoverAt time.Duration) videoPlayer {
	url := pl.stream.StreamURL
	if url == "" || pl.pl.vp == nil || pl.isLive() || pl.isAudioStage() || pl.stream.Transcoded || pl.previewSpec != nil || a.pipOn || a.oneEngine() {
		return nil
	}
	pv := a.hoverPreview
	if pv == nil || pv.peek != url {
		a.stopHoverPreview()
		pv = &pluginHoverPreview{owner: p, mode: p.mode(), since: c.Now(), peek: url, peekAt: -1}
		a.hoverPreview = pv
	}
	pv.peekUsed = c.Now()
	if wait := seekPeekDelay - c.Now().Sub(pv.since); wait > 0 {
		c.After(wait)
		return nil
	}
	if pv.player == nil {
		var client *http.Client
		if p.inst != nil {
			client = p.inst.MediaClient()
		}
		// As the video itself is opened, or the times of the two would differ by
		// the ads taken out.
		opts := media.StreamOptions{Headers: pl.stream.Headers, Client: client, FilterAds: true}
		kind := pl.stream.URLKind
		a.loadHoverVideo(pv, func(ctx context.Context) (players, error) {
			return a.openPluginResolvedStream(ctx, url, kind, false, false, opts, false)
		})
	}
	peek := pv.player
	if peek.pl.vp == nil || peek.pl.vp.Err() != nil {
		return nil
	}
	c.After(seekPollEvery) // the seek under way ends, or the next one starts
	if want := hoverAt.Truncate(seekPeekStep); want != pv.peekAt && !peek.isSeeking() {
		pv.peekAt = want
		peek.seekMedia(want)
	}
	return peek.pl.vp
}

// pluginDropSeekPeek closes the seek bar's second player once the pointer has
// been away from the bar for a while.
func (a *app) pluginDropSeekPeek(c *ui.Context) {
	pv := a.hoverPreview
	if pv == nil || pv.peek == "" {
		return
	}
	if left := seekPeekIdle - c.Now().Sub(pv.peekUsed); left > 0 {
		c.After(left)
		return
	}
	a.stopHoverPreview()
}

// seekPeekBox shows vp's picture where seekTip shows a preview frame. It is
// built in the bar's Children, w wide, with the pointer at pointer of it.
func seekPeekBox(c *ui.Context, vp videoPlayer, w, pointer float32) {
	vw, vh := vp.Size()
	if vw <= 0 || vh <= 0 {
		return
	}
	tw, th := seekFrameSize(vw, vh)
	box := ui.Box(c.Key("seek-frame")).Absolute().Bottom(48).Left(max(0, min(w-tw, w*pointer-tw/2))).Width(tw).Height(th).
		Radius(6).Clip().Background(ui.RGB(0, 0, 0)).Border(1, ui.RGBA(255, 255, 255, 0.6)).PassThrough().Label(tl("预览画面"))
	if !videoPictureReady(vp) {
		box.Opacity(0)
	}
	box.Children(func() {
		video(c, vp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Contain).PassThrough()
	})
}
