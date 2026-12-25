package app

import (
	"fmt"
	"testing"
	"time"

	"douyin/internal/hg"
)

// #1518: a season watched again keeps 已看完 and says which episode it is at,
// on the drama's card, its expanded seasons and in 最近观看, list and
// waterfall alike, and stays under 已看完. A new episode ends that.
func TestHGTrackKeepsDoneWhileWatchedAgain1518(t *testing.T) {
	t.Parallel()
	for _, waterfall := range []bool{false, true} {
		t.Run(fmt.Sprintf("waterfall=%v", waterfall), func(t *testing.T) {
			a, tt, _, _ := newHGPlayerTestEnv(t, &playerStubHGService{}, time.Minute)
			a.switchMode(modeHongguo)
			tt.Frame()
			h := a.hg
			ep := func(i int) hg.Episode { return hg.Episode{ID: fmt.Sprintf("e%d", i), Index: i, Duration: time.Minute} }
			s1 := hg.Series{ID: "s1", Title: "墨染江湖第1季", EpisodeCount: 9}
			s2 := hg.Series{ID: "s2", Title: "墨染江湖第2季", EpisodeCount: 5}
			for _, s := range []hg.Series{s1, s2} {
				if _, err := h.hist.ToggleFavorite(s); err != nil {
					t.Fatal(err)
				}
				if err := h.hist.RecordProgress(s, ep(s.EpisodeCount), time.Minute); err != nil {
					t.Fatal(err)
				}
			}
			if err := h.hist.Rewind(s2, ep(3), 20*time.Second); err != nil {
				t.Fatal(err)
			}
			h.trackRev++
			a.setHGTrackWaterfall(waterfall)
			a.hgSelectRoot(hgRootTrack)
			tt.Frame()

			const again = "第2季 · 已看完 · 重温第 3 集"
			hgShows(t, tt, []string{again, "未看完 (0)", "已看完 (2)", "已看完：2 部，共 14 集"}, []string{"继续观看"})
			hgClick(t, tt, "已看完 (2)")
			hgClick(t, tt, "展开 2 季")
			hgShows(t, tt, []string{again, "已看完 · 重温第 3 集", "第1季 已看完", "第2季 已看完"}, []string{"继续观看"})
			hgClick(t, tt, "最近观看 (2)")
			hgShows(t, tt, []string{again, "未看完 (0)", "已看完 (2)"}, []string{"继续观看"})

			h.hist.SetListedEpisodes(s2.ID, 6)
			h.trackRev++
			tt.Frame()
			hgShows(t, tt, []string{"未看完 (1)", "已看完 (1)"}, []string{again})
		})
	}
}

func TestHGRewatchTextInEnglish1518(t *testing.T) {
	setUILang(langEnglish)
	t.Cleanup(func() { setUILang("") })
	if got := tl("第2季 · 已看完 · 重温第 3 集"); hasHan(got) {
		t.Fatalf("still Chinese: %q", got)
	} else {
		t.Log(got)
	}
}
