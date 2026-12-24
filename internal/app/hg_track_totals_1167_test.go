package app

import (
	"fmt"
	"testing"

	"douyin/internal/hg"
)

// #1167: a drama of several seasons says on its card how many seasons it has
// and their episodes in all, under 我的追剧 and 最近观看, 全部 and 已看完,
// list and waterfall alike. A new season the update check finds adds itself;
// with a season's count unknown the card says only 共 N 季.
func TestHGTrackDramaTotals1167(t *testing.T) {
	for _, waterfall := range []bool{false, true} {
		t.Run(fmt.Sprintf("waterfall=%v", waterfall), func(t *testing.T) {
			a, tt, seasons := hgFanrenEnv(t, waterfall, [5]int{20, 20, 20, 20, 20}, [5]int{0, 1, 2, 3, 4})
			h := a.hg
			hgClick(t, tt, "最近观看 (5)")
			hgShows(t, tt, []string{"共 5 季 · 合计 100 集"}, nil)
			hgClick(t, tt, "已看完 (5)")
			hgShows(t, tt, []string{"共 5 季 · 合计 100 集"}, nil)

			for _, s := range seasons {
				a.hgSetFavorite(s, true)
			}
			h.trackRev++
			tt.Frame()
			hgClick(t, tt, "我的追剧 (5)")
			hgShows(t, tt, []string{"共 5 季 · 合计 100 集"}, nil)

			list := []hg.Season{}
			for _, s := range seasons {
				list = append(list, hg.Season{SeriesID: s.ID, Title: s.Title, EpisodeCount: 20})
			}
			list = append(list,
				hg.Season{SeriesID: "fr6", Title: "凡人百世书第六季", EpisodeCount: 30},
				hg.Season{SeriesID: "fr7", Title: "凡人百世书第七季", ReleaseStatus: hg.ReleaseUpcoming})
			h.updates.byID["fr5"] = hgTrackSnapshot{SeenEpisodes: 20, LatestEpisodes: 20}
			h.applyTrackUpdate(seasons[4], list, nil)
			h.saveTrackUpdates()
			tt.Frame()
			hgShows(t, tt, []string{"共 6 季 · 合计 130 集", "有新季"}, []string{"合计 100 集"})
			hgClick(t, tt, "最近观看 (5)")
			hgShows(t, tt, []string{"共 6 季 · 合计 130 集"}, nil)

			list[5].EpisodeCount = 0 // out, its count not given yet
			h.applyTrackUpdate(seasons[4], list, nil)
			h.saveTrackUpdates()
			tt.Frame()
			hgShows(t, tt, []string{"共 6 季"}, []string{"合计"})
		})
	}
	if got := english("共 6 季 · 合计 130 集"); got != "6 seasons · 130 episodes in all" {
		t.Fatalf("English = %q", got)
	}
}

// #1167: with no season list read, the seasons here make the total, and one
// of unknown count leaves 合计 out rather than undercount.
func TestHGDramaTotalsFromSeasonsHere1167(t *testing.T) {
	t.Parallel()
	entry := func(id, title string, eps int) hgTrackEntry {
		e := trackEntry(id, title, "")
		e.EpisodeCount = eps
		return e
	}
	g := hgGroupTrackEntries([]hgTrackEntry{entry("1", "长剧第1季", 81), entry("2", "长剧第2季", 94), entry("3", "长剧第3季", 103)})[0]
	if got := hgDramaText(g, false); got != "共 3 季 · 合计 278 集" {
		t.Fatalf("text = %q", got)
	}
	g = hgGroupTrackEntries([]hgTrackEntry{entry("1", "长剧第1季", 81), entry("2", "长剧第2季", 0)})[0]
	if got := hgDramaText(g, false); got != "共 2 季" {
		t.Fatalf("unknown count: text = %q", got)
	}
}
