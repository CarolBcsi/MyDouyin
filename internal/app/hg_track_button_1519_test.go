package app

import (
	"fmt"
	"testing"
	"time"

	"douyin/internal/hg"
)

// #1519: dramas whose followed seasons are all watched say 已看完 on their
// button, a new season reserved or not, one of them watched again or not. The
// one that says 继续观看 names the season not followed that it plays, until
// that one is watched too.
func TestHGTrackButtonSaysWatchedAlike1519(t *testing.T) {
	t.Parallel()
	for _, waterfall := range []bool{false, true} {
		t.Run(fmt.Sprintf("waterfall=%v", waterfall), func(t *testing.T) {
			a, tt, _, _ := newHGPlayerTestEnv(t, &playerStubHGService{}, time.Minute)
			a.switchMode(modeHongguo)
			tt.Frame()
			h := a.hg
			ep := func(i int) hg.Episode { return hg.Episode{ID: fmt.Sprintf("e%d", i), Index: i, Duration: time.Minute} }
			watch := func(s hg.Series, i int, pos time.Duration) {
				t.Helper()
				if err := h.hist.RecordProgress(s, ep(i), pos); err != nil {
					t.Fatal(err)
				}
			}
			for _, title := range []string{"墨染江湖", "烛九阴", "凡人百世书"} {
				for n := 1; n <= 2; n++ {
					s := hg.Series{ID: fmt.Sprintf("%s-%d", title, n), Title: fmt.Sprintf("%s第%d季", title, n), EpisodeCount: 5}
					if _, err := h.hist.ToggleFavorite(s); err != nil {
						t.Fatal(err)
					}
					watch(s, 5, time.Minute)
				}
			}
			if err := h.res.Reserve(hg.ReservationEntry{SeriesID: "r", Title: "烛九阴第3季", ExpectedText: "12月30日上线"}, time.Now()); err != nil {
				t.Fatal(err)
			}
			_ = h.hist.Rewind(hg.Series{ID: "烛九阴-1"}, ep(2), 10*time.Second)
			third := hg.Series{ID: "凡人百世书-3", Title: "凡人百世书第3季", EpisodeCount: 5}
			watch(third, 4, 10*time.Second)
			a.setHGTrackWaterfall(waterfall)
			a.hgSelectRoot(hgRootTrack)
			shown := func() map[string]string {
				h.trackRev++
				h.resRev++
				tt.Frame()
				out := map[string]string{}
				for _, g := range h.trackCache.favGroups[0] {
					out[g.BaseTitle] = hgTrackGroupStatus(g).label()
				}
				return out
			}
			if got, want := fmt.Sprint(shown()), fmt.Sprint(map[string]string{"墨染江湖": "已看完", "烛九阴": "已看完", "凡人百世书": "继续观看"}); got != want {
				t.Fatalf("buttons %s, want %s", got, want)
			}
			hgShows(t, tt, []string{"新季已预约", "第3季 · 看到第 4 集", "第1季 · 已看完 · 重温第 2 集", "未看完 (1)", "已看完 (6)"}, []string{"已追剧"})

			// At its last episode, part way in, the season is watched (#1216).
			watch(third, 5, 10*time.Second)
			if got, want := fmt.Sprint(shown()), fmt.Sprint(map[string]string{"墨染江湖": "已看完", "烛九阴": "已看完", "凡人百世书": "已看完"}); got != want {
				t.Fatalf("buttons %s, want %s", got, want)
			}
			hgShows(t, tt, nil, []string{"继续观看", "第3季 · 看到第 4 集"})
		})
	}
}
