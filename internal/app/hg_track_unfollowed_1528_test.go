package app

import (
	"fmt"
	"testing"
	"time"

	"douyin/internal/hg"
)

// #1528: seven seasons followed and watched, the eighth under way but not
// followed. 我的追剧 → 未看完 lists it as 最近观看 → 未看完 does, the seasons
// watched stay under 已看完, and it leaves once it is watched too.
func TestHGTrackUnfinishedListsSeasonNotFollowed1528(t *testing.T) {
	t.Parallel()
	for _, waterfall := range []bool{false, true} {
		t.Run(fmt.Sprintf("waterfall=%v", waterfall), func(t *testing.T) {
			a, tt, _, _ := newHGPlayerTestEnv(t, &playerStubHGService{}, time.Minute)
			a.switchMode(modeHongguo)
			tt.Frame()
			h := a.hg
			h.auth.signedIn = true
			base := time.Now().Add(-24 * time.Hour)
			var watched []hg.CloudProgress
			var eighth hg.Series
			for n := 1; n <= 8; n++ {
				s := hg.Series{ID: fmt.Sprintf("fr%d", n), Title: fmt.Sprintf("凡人百世书第%d季", n), AlbumID: "fanren", EpisodeCount: 112}
				p := hg.CloudProgress{Series: s, EpisodeIndex: 112, EpisodeCount: 112, UpdatedAt: base.Add(time.Duration(n) * time.Hour)}
				if n == 8 {
					eighth = s
					p.EpisodeIndex, p.Position = 84, 19*time.Second
				} else {
					a.hgSetFavorite(s, true)
				}
				watched = append(watched, p)
			}
			h.auth.setCloudHistory(watched)
			a.setHGTrackWaterfall(waterfall)
			a.hgSelectRoot(hgRootTrack)
			h.trackRev++
			tt.Frame()

			hgClick(t, tt, "我的追剧 (7)")
			hgShows(t, tt, []string{"全部 (7)", "未看完 (1)", "已看完 (7)", "已看完：7 部，共 784 集", "继续观看"}, nil)
			hgClick(t, tt, "未看完 (1)")
			hgShows(t, tt, []string{"凡人百世书", "第8季 · 看到第 84 集 · 00:19", "共112集", "继续观看"}, []string{"· 已看完"})
			hgClick(t, tt, "展开 1 季")
			hgShows(t, tt, []string{"凡人百世书第8季", "第8季 追剧"}, []string{"凡人百世书第7季", "第8季 取消追剧"})

			hgClick(t, tt, "继续观看")
			if hp := h.player; hp == nil || hp.series.ID != "fr8" {
				t.Fatalf("继续观看 opened %+v, want season 8", hp)
			}
			a.hgStopPlayer()
			a.hgSelectRoot(hgRootTrack)
			tt.Frame()

			// The same drama under 最近观看, counted alike.
			hgClick(t, tt, "最近观看 (8)")
			hgShows(t, tt, []string{"未看完 (1)", "已看完 (7)", "第8季 · 看到第 84 集 · 00:19"}, nil)

			// Season 8 watched through: nothing is left, and it is not a season
			// followed that 已看完 would count.
			watched[7].EpisodeIndex, watched[7].Position = 112, 0
			h.auth.setCloudHistory(watched)
			h.trackRev++
			tt.Frame()
			hgClick(t, tt, "我的追剧 (7)")
			hgShows(t, tt, []string{"未看完 (0)", "已看完 (7)", "没有未看完的剧集", "已看完：8 部，共 896 集"}, []string{"继续观看"})

			// Following it while under way leaves one row of it, its own.
			watched[7].EpisodeIndex = 84
			h.auth.setCloudHistory(watched)
			a.hgSetFavorite(eighth, true)
			h.trackRev++
			tt.Frame()
			hgShows(t, tt, []string{"我的追剧 (8)", "全部 (8)", "未看完 (1)", "已看完 (7)"}, nil)
		})
	}
}

// #1528: the season not followed takes its episodes from where 最近观看 does,
// so one the account's history gives no count for is watched under both.
func TestHGTrackSeasonNotFollowedCountsAsRecent1528(t *testing.T) {
	t.Parallel()
	a, tt, _, _ := newHGPlayerTestEnv(t, &playerStubHGService{}, time.Minute)
	a.switchMode(modeHongguo)
	tt.Frame()
	h := a.hg
	h.auth.signedIn = true
	now := time.Now()
	s1 := hg.Series{ID: "nc1", Title: "长青录第1季", AlbumID: "cq", EpisodeCount: 10}
	s2 := hg.Series{ID: "nc2", Title: "长青录第2季", AlbumID: "cq"}
	a.hgSetFavorite(s1, true)
	h.auth.setCloudHistory([]hg.CloudProgress{
		{Series: s1, EpisodeIndex: 10, EpisodeCount: 10, UpdatedAt: now.Add(-2 * time.Hour)},
		{Series: s2, EpisodeIndex: 12, UpdatedAt: now.Add(-time.Hour)},
	})
	h.detailCache[s2.ID] = &hgDetailCacheEntry{series: s2, episodes: []hg.Episode{{ID: "e12", Index: 12}}, savedAt: now}
	a.hgSelectRoot(hgRootTrack)
	h.trackRev++
	tt.Frame()
	hgClick(t, tt, "最近观看 (2)")
	hgShows(t, tt, []string{"未看完 (0)", "已看完 (2)"}, nil)
	hgClick(t, tt, "我的追剧 (1)")
	hgShows(t, tt, []string{"未看完 (0)", "已看完 (1)"}, []string{"继续观看"})
}
