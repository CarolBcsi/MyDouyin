package app

import (
	"context"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/hg"
)

// #1472, 烛九阴: the season list says 92 episodes of a season of 91, whose
// last one the drama then never got to.
func hgOvercountEnv(t *testing.T, listed *atomic.Int32) (*app, *ui.Tester, []hg.Season) {
	t.Helper()
	const dur = 110 * time.Second
	seasons := []hg.Season{
		{SeriesID: "7001", Title: "烛九阴第一季", EpisodeCount: 92, ReleaseStatus: hg.ReleaseReleased},
		{SeriesID: "7002", Title: "烛九阴第二季", EpisodeCount: 3, ReleaseStatus: hg.ReleaseReleased},
	}
	count := func(id string) int { return onOff(id == "7001", int(listed.Load()), 3) }
	svc := &playerStubHGService{
		stubHGService: stubHGService{
			episodesFn: func(_ context.Context, id string) ([]hg.Episode, error) {
				eps := make([]hg.Episode, count(id))
				for i := range eps {
					eps[i] = hg.Episode{ID: fmt.Sprintf("%s-%d", id, i+1), Index: i + 1, Duration: dur}
				}
				return eps, nil
			},
			batchFn: func(_ context.Context, ids []string) ([]hg.Series, error) {
				var out []hg.Series
				for _, id := range ids {
					out = append(out, hg.Series{ID: id, EpisodeCount: count(id), Finished: true})
				}
				return out, nil
			},
			seasonsFn: func(context.Context, string) ([]hg.Season, error) { return seasons, nil },
		},
		resolveFn: func(_ context.Context, id string) (hg.Playback, error) {
			return hg.Playback{EpisodeID: id, Duration: dur, ExpiresAt: time.Now().Add(time.Hour),
				Streams: []hg.Stream{{Definition: "720p", Codec: "h264", URL: "https://cdn.example/" + id + ".mp4"}}}, nil
		},
	}
	a, tt, _, _ := newHGPlayerTestEnv(t, svc, dur)
	a.switchMode(modeHongguo)
	tt.Frame()
	return a, tt, seasons
}

func hgTrackEntryOf(t *testing.T, a *app, id string) hgTrackEntry {
	t.Helper()
	for _, rows := range [][]hgTrackEntry{a.hg.trackCache.favs[0], a.hg.trackCache.recent[0]} {
		for _, e := range rows {
			if e.SeriesID == id {
				return e
			}
		}
	}
	t.Fatalf("no row of %s", id)
	return hgTrackEntry{}
}

func TestHGLastEpisodeOfOvercountedSeasonIsDone1472(t *testing.T) {
	t.Parallel()
	var listed atomic.Int32
	listed.Store(91)
	a, tt, seasons := hgOvercountEnv(t, &listed)
	h := a.hg
	h.auth.signedIn = true

	// Season 1's last episode, come to from season 2 by the season's pill.
	a.hgOpenPlayer(hg.Series{ID: "7002", Title: "烛九阴第二季", EpisodeCount: 3}, nil, 0)
	playing := func(id string, idx int) func() bool {
		return func() bool {
			hp := h.player
			return hp != nil && hp.series.ID == id && hp.epIdx == idx && hp.pl.vp != nil && !hp.loading
		}
	}
	waitUntil(t, a, tt, "season 2", playing("7002", 0))
	a.hgPlayerSwitchSeason(seasons[0], false, nil, 0)
	waitUntil(t, a, tt, "season 1", playing("7001", 0))
	a.hgPlayEpisode(90)
	waitUntil(t, a, tt, "the last episode", playing("7001", 90))
	if _, err := h.hist.ToggleFavorite(hg.Series{ID: "7001"}); err != nil {
		t.Fatal(err)
	}
	a.hgNextSeasonOff = true
	a.hgFinish(h.player, 110*time.Second, 110*time.Second)
	a.hgStopPlayer()

	done := func(when string) {
		t.Helper()
		h.trackRev++
		a.hgSelectRoot(hgRootTrack)
		tt.Frame()
		if e := hgTrackEntryOf(t, a, "7001"); !hgSeriesDone(e.WatchEntry) || e.EpisodeCount != 91 {
			t.Fatalf("%s: at episode %d of %d, want done of 91", when, e.EpisodeIndex, e.EpisodeCount)
		}
		if tt.Frame(); tt.HasText("看到第 91 集") {
			t.Fatalf("%s: %q", when, tt.Texts())
		}
	}
	done("back from the last episode")

	// The account still has the 92 uploaded before, and the shelf its own.
	h.auth.setCloudHistory([]hg.CloudProgress{{Series: hg.Series{ID: "7001", EpisodeCount: 92}, EpisodeID: "7001-91", EpisodeIndex: 91,
		Position: 110 * time.Second, Duration: 110 * time.Second, EpisodeCount: 92, UpdatedAt: time.Now().Add(time.Minute)}})
	h.auth.favs = []hg.CloudFavorite{{Series: hg.Series{ID: "7001", EpisodeCount: 92}}}
	done("the account's counts in")

	// Looking at the season again, without playing it, leaves it done.
	a.hgOpenDetail(hg.Series{ID: "7002", Title: "烛九阴第二季"})
	a.hgSwitchSeason(h.top(), seasons[0])
	done("the season's page opened")

	if err := h.hist.Flush(); err != nil {
		t.Fatal(err)
	}
	again, err := hg.NewHistoryStore(filepath.Join(a.hgDir(), "hongguo-history.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := again.Get("7001"); !ok {
		t.Fatal("the history file moved: fix this test's path")
	}
	h.hist = again
	done("after a restart")
}

// A record that already says 92, as 0.3.35 left it, comes right by the update
// check; an episode really added makes the season unfinished again.
func TestHGUpdateCheckSettlesOvercount1472(t *testing.T) {
	t.Parallel()
	var listed atomic.Int32
	listed.Store(91)
	a, tt, _ := hgOvercountEnv(t, &listed)
	h := a.hg
	s := hg.Series{ID: "7001", Title: "烛九阴第一季", EpisodeCount: 92}
	if err := h.hist.RecordProgress(s, hg.Episode{ID: "7001-91", Index: 91, Duration: 110 * time.Second}, 110*time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := h.hist.ToggleFavorite(s); err != nil {
		t.Fatal(err)
	}
	h.updates.byID = map[string]hgTrackSnapshot{"7001": {SeenEpisodes: 92, LatestEpisodes: 92, Finished: true}}
	h.trackRev++
	a.hgSelectRoot(hgRootTrack)
	tt.Frame()
	waitUntil(t, a, tt, "已看完 of 91", func() bool {
		e := hgTrackEntryOf(t, a, "7001")
		return e.EpisodeCount == 91 && hgSeriesDone(e.WatchEntry) && e.update == ""
	})

	listed.Store(92)
	waitUntil(t, a, tt, "the first check over", func() bool { return !h.updates.busy })
	tt.Advance(7 * time.Hour)
	tt.Frame()
	waitUntil(t, a, tt, "an episode out since", func() bool {
		e := hgTrackEntryOf(t, a, "7001")
		return e.EpisodeCount == 92 && !hgSeriesDone(e.WatchEntry) && e.update == "更新至92集"
	})
}
