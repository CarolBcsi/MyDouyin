package app

import (
	"context"
	"testing"
	"time"

	"douyin/internal/hg"
	"douyin/internal/media"
)

const hgDur1473 = 82 * time.Second

// hgResumeEnv is 凡人百世书第八季 left at 66 of episode 21's 82 seconds, under
// 最近观看 → 未看完.
func hgResumeEnv(t *testing.T, cloud []hg.CloudProgress) (*app, func() *fakeHGVideoPlayer, func()) {
	t.Helper()
	svc := &playerStubHGService{
		stubHGService: stubHGService{episodesFn: func(context.Context, string) ([]hg.Episode, error) { return hgEpisodes1473(), nil }},
		resolveFn: func(_ context.Context, id string) (hg.Playback, error) {
			return hg.Playback{EpisodeID: id, Duration: hgDur1473, ExpiresAt: time.Now().Add(time.Hour),
				Streams: []hg.Stream{{Definition: "720p", Codec: "h264", URL: "https://cdn.example/" + id + ".mp4"}}}, nil
		},
	}
	a, tt, _, _ := newHGPlayerTestEnv(t, svc, hgDur1473)
	a.switchMode(modeHongguo)
	tt.Frame()
	h := a.hg
	s := hg.Series{ID: "s8", Title: "凡人百世书第八季", EpisodeCount: 112}
	if err := h.hist.RecordProgress(s, hgEpisodes1473()[20], 66*time.Second); err != nil {
		t.Fatal(err)
	}
	if cloud != nil {
		h.auth.signedIn = true
		h.auth.setCloudHistory(cloud)
	}
	resume := func() *fakeHGVideoPlayer {
		t.Helper()
		h.trackRev++
		h.trackTab, h.trackFilter = 1, 1
		a.hgSelectRoot(hgRootTrack)
		tt.Frame()
		hgClick(t, tt, "继续观看")
		waitUntil(t, a, tt, "episode 21", func() bool {
			return h.player != nil && h.player.epIdx == 20 && h.player.pl.vp != nil && !h.player.loading
		})
		switch vp := h.player.pl.vp.(type) {
		case *deafHGPlayer:
			return vp.fakeHGVideoPlayer
		default:
			return vp.(*fakeHGVideoPlayer)
		}
	}
	return a, resume, func() { tt.Frame() }
}

func hgEpisodes1473() []hg.Episode {
	eps := make([]hg.Episode, 112)
	for i := range eps {
		eps[i] = hg.Episode{ID: "e" + string(rune('A'+i/26)) + string(rune('a'+i%26)), Index: i + 1, Duration: hgDur1473}
	}
	return eps
}

// An episode played to its end before, and part way through again here: the
// account's record of that end sent 继续观看 to its start, every time.
func TestHGResumesAnEpisodePlayedAgain1473(t *testing.T) {
	t.Parallel()
	ep := hgEpisodes1473()[20]
	for name, cloud := range map[string][]hg.CloudProgress{
		"this device only": nil,
		"played through in the account": {{Series: hg.Series{ID: "s8"}, EpisodeID: ep.ID, EpisodeIndex: 21, Position: hgDur1473,
			Duration: hgDur1473, EpisodeCount: 112, UpdatedAt: time.Now().Add(-time.Hour)}},
	} {
		t.Run(name, func(t *testing.T) {
			a, resume, _ := hgResumeEnv(t, cloud)
			for range 2 { // and again from where that left off
				if at := resume().Position(); at != 66*time.Second {
					t.Fatalf("goes on from %v, want 1m6s", at)
				}
				a.hgStopPlayer()
			}
		})
	}
}

// deafHGPlayer drops the first drop seeks, as Media Foundation may as it opens.
type deafHGPlayer struct {
	*fakeHGVideoPlayer
	drop int
}

func (p *deafHGPlayer) Seek(at time.Duration) {
	if p.drop > 0 {
		p.drop--
		return
	}
	p.fakeHGVideoPlayer.Seek(at)
}

func TestHGResumeSeekDroppedIsMadeAgain1473(t *testing.T) {
	t.Parallel()
	a, resume, frame := hgResumeEnv(t, nil)
	a.openHGStream = func(_ context.Context, url string, opts media.StreamOptions, _ bool) (players, error) {
		return players{vp: &deafHGPlayer{&fakeHGVideoPlayer{url: url, opts: opts, dur: hgDur1473}, 2}}, nil
	}
	vp := resume()
	hp, now := a.hg.player, time.Now()
	tick := func() {
		now = now.Add(hgResumeRetry)
		a.hgTickAt(hp, hp.currentPos(), hgDur1473, now)
	}
	vp.setPos(300 * time.Millisecond) // it plays from the start
	hp.savedAt = time.Time{}
	tick()
	tick()
	if e, _ := a.hg.hist.Get("s8"); e.Position != 66*time.Second {
		t.Fatalf("the start was saved over the place left at: %v", e.Position)
	}
	for range 4 {
		tick()
	}
	if at := vp.Position(); at != 66*time.Second {
		t.Fatalf("at %v, want 1m6s", at)
	}
	vp.setPos(68 * time.Second)
	tick()

	// The user going back is no seek to make again.
	a.hgSeek(hp, 10*time.Second)
	for range 4 {
		tick()
	}
	frame()
	if at := vp.Position(); at != 10*time.Second {
		t.Fatalf("after seeking back to 10s: at %v", at)
	}
}
