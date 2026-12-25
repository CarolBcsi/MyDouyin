package app

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"douyin/internal/bili"
	"douyin/internal/media"
	"douyin/internal/rr"
	"douyin/internal/yt"
)

// newYTBackgroundApp plays every YouTube video in a fake player, once a value
// comes from gate when there is one.
func newYTBackgroundApp(gate chan struct{}) (*app, *[]*fakeHGVideoPlayer) {
	a, _, svc := newTestBrowserApp()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return now }
	a.volume = 0.8
	svc.watchFn = func(_ context.Context, id string) (*yt.WatchSession, error) {
		return &yt.WatchSession{
			VideoID: id, ServerABRURL: "https://example.com/sabr", UstreamerConfig: []byte{1},
			Detail: yt.VideoDetail{
				Video:   yt.Video{ID: id, Title: id, DurationSec: 100},
				Related: []yt.Video{{ID: "NEXT", Title: "NEXT"}},
			},
			Formats: []yt.Format{
				{Itag: 137, IsVideo: true, MimeType: "video/mp4", Codecs: "avc1.640028", Width: 1920, Height: 1080, FPS: 30, Bitrate: 4_000_000},
				{Itag: 140, IsAudio: true, MimeType: "audio/mp4", Codecs: "mp4a.40.2", Bitrate: 128_000},
			},
		}, nil
	}
	a.prepareYTSABR = func(_ context.Context, _ yt.Service, ws *yt.WatchSession) (string, []byte, error) {
		return ws.ServerABRURL, []byte{1}, nil
	}
	var opened []*fakeHGVideoPlayer
	a.openYTStream = func(ctx context.Context, _ string, _ media.StreamOptions, _ bool) (players, error) {
		if gate != nil {
			select {
			case <-gate:
			case <-ctx.Done():
				return players{}, ctx.Err()
			}
		}
		fp := &fakeHGVideoPlayer{dur: 100 * time.Second}
		a.post(func() { opened = append(opened, fp) })
		return players{vp: fp}, nil
	}
	a.setBrowserMode(true)
	return a, &opened
}

// A YouTube video still loading as another YouTube tab shows plays in its own
// tab, at that tab's volume, and leaves the shown one alone (#1572).
func TestBrowserTabsYouTubeLoadsInBackground(t *testing.T) {
	t.Parallel()
	gate := make(chan struct{})
	a, _ := newYTBackgroundApp(gate)
	loading := a.openModeBrowserTab(modeYouTube, false)
	a.ytOpenVideo(yt.Video{ID: "A"})
	yp := loading.yt
	if yp == nil {
		yp = a.yt
	}
	shown := a.openModeBrowserTab(modeYouTube, false)
	loading.muted = true
	if a.yt != shown.yt || a.yt == yp {
		t.Fatal("the second tab should have a session of its own")
	}
	close(gate)
	waitPosted(t, a, func() bool { return !yp.player.loading })
	fp, ok := yp.player.pl.vp.(*fakeHGVideoPlayer)
	if !ok || fp.closed || !fp.playing || yp.player.errMsg != "" {
		t.Fatalf("background video did not play: vp=%v err=%q", yp.player.pl.vp, yp.player.errMsg)
	}
	if !fp.muted {
		t.Fatal("a muted tab's video came on with sound")
	}
	if a.yt != shown.yt || a.yt.player != nil {
		t.Fatal("the shown tab changed")
	}
}

// What the tab waits for goes with it once it closes.
func TestBrowserTabsClosedTabDropsLoadingVideo(t *testing.T) {
	t.Parallel()
	gate := make(chan struct{})
	a, opened := newYTBackgroundApp(nil)
	a.openYTStream = func(context.Context, string, media.StreamOptions, bool) (players, error) {
		<-gate // deaf to the cancel, as a stream just opened is
		fp := &fakeHGVideoPlayer{dur: 100 * time.Second}
		a.post(func() { *opened = append(*opened, fp) })
		return players{vp: fp}, nil
	}
	loading := a.openModeBrowserTab(modeYouTube, false)
	a.ytOpenVideo(yt.Video{ID: "A"})
	a.openModeBrowserTab(modeYouTube, false)
	a.closeBrowserTab(loading.id)
	close(gate)
	waitPosted(t, a, func() bool { return len(*opened) == 1 && (*opened)[0].closed })
}

// A background YouTube video that fails opens again where it last played, once, and a
// second failure right after shows; one that ends plays the next.
func TestBrowserTabsYouTubeRecoversAndAdvancesInBackground(t *testing.T) {
	t.Parallel()
	a, opened := newYTBackgroundApp(nil)
	a.autoNext = true
	now := a.clockNow()
	tab := a.openModeBrowserTab(modeYouTube, false)
	a.ytOpenVideo(yt.Video{ID: "A"})
	y := a.yt
	waitPosted(t, a, func() bool { return y.player.pl.vp != nil })
	shown := a.openModeBrowserTab(modeYouTube, false)
	tick := func() {
		now = now.Add(time.Second)
		a.browserTickBackgroundTabs(now)
	}
	at := func(pos time.Duration, err error) {
		fp := y.player.pl.vp.(*fakeHGVideoPlayer)
		fp.pos, fp.err = pos, err
	}

	// Its AV1 plays, unseen: failing later is not the decoder's doing (#1072).
	y.cfg.AllowAV1, y.player.streamAV1, y.player.pictured = true, true, false
	first := y.player.pl.vp.(*fakeHGVideoPlayer)
	y.player.pl.vp = noPicturePlayer{first}
	first.pos = time.Second
	tick()
	first.pos, first.err = 2*time.Second, errors.New("502 Bad Gateway")
	tick()
	if !y.cfg.AllowAV1 {
		t.Fatal("a network failure turned AV1 off")
	}
	waitPosted(t, a, func() bool { return len(*opened) == 2 && y.player.pl.vp != nil })
	if fp := (*opened)[1]; !(*opened)[0].closed || !fp.playing || len(fp.seeks) != 1 || fp.seeks[0] != time.Second {
		t.Fatalf("reopened: old closed=%v playing=%v seeks=%v", (*opened)[0].closed, fp.playing, fp.seeks)
	}
	at(3*time.Second, errors.New("502 Bad Gateway"))
	tick()
	if y.player.errMsg == "" || y.player.pl.vp != nil {
		t.Fatal("a second failure should show, not open forever")
	}

	a.activateBrowserTab(tab.id)
	a.ytLoadWatchAndPlay(y.player, 0)
	waitPosted(t, a, func() bool { return y.player.pl.vp != nil })
	a.activateBrowserTab(shown.id)
	at(100*time.Second, io.EOF)
	tick()
	waitPosted(t, a, func() bool { return y.player.video.ID == "NEXT" && y.player.pl.vp != nil })
	if a.yt != shown.yt || a.yt.player != nil || y.player.paused {
		t.Fatalf("next video: shown tab kept=%v paused=%v", a.yt == shown.yt, y.player.paused)
	}
}

// The other modes' players drop nothing either as a tab of their mode shows.
func TestBrowserTabsBiliAdvancesBehindBiliTab(t *testing.T) {
	t.Parallel()
	a, svc, _ := newTestBrowserApp()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return now }
	a.biliAutoNext = true
	svc.playURLFn = func(_ context.Context, bvid string, _ int64, _ int) (bili.Playback, error) {
		return bili.Playback{URL: "https://example.com/" + bvid + ".mp4", Duration: 60 * time.Second}, nil
	}
	a.openBiliStream = func(_ context.Context, url string, _ media.StreamOptions, _ bool) (players, error) {
		return players{vp: &fakeHGVideoPlayer{url: url, dur: 60 * time.Second}}, nil
	}
	a.setBrowserMode(true)
	tab := a.openModeBrowserTab(modeBili, false)
	b := tab.bili
	b.player = &biliPlayer{
		video:  bili.Video{BVID: "BV1"},
		detail: bili.VideoDetail{Pages: []bili.Page{{CID: 1}, {CID: 2}}},
		pl:     players{vp: &fakeHGVideoPlayer{playing: true, pos: 60 * time.Second, dur: 60 * time.Second, err: io.EOF}},
	}
	shown := a.openModeBrowserTab(modeBili, false)
	a.browserTickBackgroundTabs(now.Add(time.Second))
	waitPosted(t, a, func() bool { return b.player.partIdx == 1 && b.player.pl.vp != nil })
	if a.bili != shown.bili || a.bili.player != nil || !b.player.pl.vp.Playing() {
		t.Fatal("the next part should play in its own tab")
	}

	// Failing there, it opens again where it was, and is followed on.
	tick, part := 1, b.player.pl.vp.(*fakeHGVideoPlayer)
	at := func(fp *fakeHGVideoPlayer, pos time.Duration, err error) {
		fp.pos, fp.err = pos, err
		tick++
		a.browserTickBackgroundTabs(now.Add(time.Duration(tick) * time.Second))
	}
	at(part, 9*time.Second, nil)
	at(part, 10*time.Second, nil)
	at(part, 10*time.Second, errors.New("connection reset"))
	waitPosted(t, a, func() bool { return b.player.pl.vp != nil && b.player.pl.vp != part })
	again := b.player.pl.vp.(*fakeHGVideoPlayer)
	if len(again.seeks) != 1 || again.seeks[0] != 10*time.Second {
		t.Fatalf("reopened at %v, want 10s", again.seeks)
	}
	at(again, 12*time.Second, nil)
	if b.player.lastAt != 12*time.Second {
		t.Fatalf("after the seek the tab stays at %v, want 12s", b.player.lastAt)
	}
}

func TestBrowserTabsRenrenAdvancesInBackground(t *testing.T) {
	t.Parallel()
	a, _, _ := newTestBrowserApp()
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return now }
	a.setBrowserMode(true)
	tab := a.openModeBrowserTab(modeRenren, false)
	tab.rr.player = &rrPlayer{
		drama:  rr.Drama{ID: "d"},
		detail: rr.DramaDetail{Episodes: []rr.Episode{{SID: "1"}, {SID: "2"}}},
		pl:     players{vp: &fakeHGVideoPlayer{playing: true, pos: 60 * time.Second, dur: 60 * time.Second, err: io.EOF}},
	}
	rp := tab.rr.player
	a.openModeBrowserTab(modeRenren, false)
	a.browserTickBackgroundTabs(now.Add(time.Second))
	waitPosted(t, a, func() bool { return rp.epIdx == 1 })
}
