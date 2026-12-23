package app

import (
	"context"
	"testing"
	"time"

	"douyin/internal/rr"
	"douyin/internal/tvbox"
	"douyin/internal/yt"
)

// The video that takes over while → is held plays at the held speed, which the
// indicator still shows, and at the mode's own once let go of (#1419).
func TestNextVideoKeepsHeldSpeed(t *testing.T) {
	t.Parallel()
	check := func(t *testing.T, a *app, held, own *fakeHGVideoPlayer) {
		t.Helper()
		if held == own || held.speed != a.boostRateValue() {
			t.Fatalf("the next video plays at %v, want %v", held.speed, a.boostRateValue())
		}
		a.fwd.boosted = false
		a.applyRate()
		if held.speed != 1 {
			t.Fatalf("let go, it plays at %v", held.speed)
		}
	}
	t.Run("人人", func(t *testing.T) {
		a, tt, opened := newRRTestApp(t, &stubRRService{
			dramaPageFn: func(_ context.Context, id, _ string, _ bool) (rr.DramaDetail, error) {
				return rr.DramaDetail{Drama: rr.Drama{ID: id, Title: "剧"}, Episodes: []rr.Episode{{ID: "1", SID: "a", EpisodeNo: 1}, {ID: "2", SID: "b", EpisodeNo: 2}}}, nil
			},
			resolvePlayFn: func(_ context.Context, id, sid, _ string, _ bool) (rr.Playback, error) {
				return rr.Playback{DramaID: id, EpisodeSID: sid, Quality: "HD", URL: "https://cdn.example/" + sid + ".mp4", Duration: 45 * time.Minute}, nil
			},
		}, nil)
		a.switchMode(modeRenren)
		a.rrOpenDrama(rr.Drama{ID: "1", Title: "剧"})
		waitRRPost(t, a, tt, func() bool { return a.rr.player != nil && a.rr.player.pl.vp != nil })
		first := a.rr.player.pl.vp.(*fakeHGVideoPlayer)
		a.fwd.boosted = true
		a.applyRate()
		a.rrPlayEpisode(1)
		waitRRPost(t, a, tt, func() bool {
			return opened.len() == 2 && a.rr.player.pl.vp != nil && a.rr.player.pl.vp != videoPlayer(first)
		})
		check(t, a, a.rr.player.pl.vp.(*fakeHGVideoPlayer), first)
	})
	t.Run("MyTV", func(t *testing.T) {
		a, tt, _ := newTVTestApp(t, newFakeTVService())
		a.switchMode(modeTVBox)
		a.tvAddSubscription("", "http://nas/t4/tok")
		waitTV(t, a, tt, "config", func() bool { return a.tv.loaded != nil })
		a.tvOpenVod(tvbox.Vod{SiteKey: "alist", ID: "v1", Title: "漫长的季节"})
		waitTV(t, a, tt, "playing", func() bool { return a.tv.player != nil && a.tv.player.pl.vp != nil })
		first := a.tv.player.pl.vp.(*fakeHGVideoPlayer)
		a.fwd.boosted = true
		a.applyRate()
		a.tvStepEpisode(1)
		waitTV(t, a, tt, "next", func() bool { return a.tv.player.pl.vp != nil && a.tv.player.pl.vp != videoPlayer(first) })
		check(t, a, a.tv.player.pl.vp.(*fakeHGVideoPlayer), first)
	})
	t.Run("YouTube", func(t *testing.T) {
		formats := []yt.Format{
			{Itag: 137, IsVideo: true, MimeType: "video/mp4", Codecs: "avc1", Height: 1080, Width: 1920},
			{Itag: 140, IsAudio: true, MimeType: "audio/mp4", Codecs: "mp4a.40.2", Bitrate: 128_000},
		}
		a, tt, opened := ytAudioTestHarness(t, map[string][]yt.Format{"a": formats, "b": formats})
		play := func(id string, n int) *fakeHGVideoPlayer {
			vp := ytOpenAndWait(t, a, tt, id).pl.vp.(*fakeHGVideoPlayer)
			if opened.len() != n {
				t.Fatalf("%d streams opened for %s", opened.len(), id)
			}
			return vp
		}
		first := play("a", 1)
		a.fwd.boosted = true
		a.applyRate()
		check(t, a, play("b", 2), first)
	})
}
