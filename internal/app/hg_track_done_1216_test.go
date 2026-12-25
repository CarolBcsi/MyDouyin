package app

import (
	"fmt"
	"testing"
	"time"

	"douyin/internal/hg"
)

// A season whose last episode is reached is 已看完, under the filter, on its
// tag and on its button alike, though it stopped before that episode's end
// or plays it again from the start (#346): its button said 继续观看 beside
// the 已看完 tag (#1216, #1237). A new season reserved is said beside
// it (#1519).
func TestHGTrackLastEpisodePartWayIsDone1216(t *testing.T) {
	t.Parallel()
	last := hg.Episode{ID: "e2", Index: 2, Duration: time.Minute}
	for _, tc := range []struct {
		name    string
		reserve string
		want    string
	}{
		{"no season to come", "", "已看完"},
		{"new season reserved", "万妖图录传第三季", "新季已预约"},
	} {
		for _, waterfall := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/waterfall=%v", tc.name, waterfall), func(t *testing.T) {
				a, tt, _, _ := newHGPlayerTestEnv(t, &playerStubHGService{}, time.Minute)
				a.switchMode(modeHongguo)
				tt.Frame()
				h := a.hg
				for i, id := range []string{"s1", "s2"} {
					s := hg.Series{ID: id, Title: fmt.Sprintf("万妖图录传第%d季", i+1), EpisodeCount: 2}
					if _, err := h.hist.ToggleFavorite(s); err != nil {
						t.Fatal(err)
					}
					if err := h.hist.RecordProgress(hg.Series{ID: id, EpisodeCount: 2}, last, 20*time.Second); err != nil {
						t.Fatal(err)
					}
				}
				if tc.reserve != "" {
					if err := h.res.Reserve(hg.ReservationEntry{SeriesID: "r", Title: tc.reserve, ExpectedText: "12月30日上线"}, time.Now()); err != nil {
						t.Fatal(err)
					}
				}
				h.trackRev++
				h.resRev++
				a.setHGTrackWaterfall(waterfall)
				a.hgSelectRoot(hgRootTrack)
				tt.Frame()
				if !tt.HasText(tc.want) || tt.HasText("继续观看") || !tt.HasText("已看完 (2)") {
					t.Fatalf("want %q under 已看完 and no 继续观看: %q", tc.want, tt.Texts())
				}
				if err := tt.Click("展开 2 季"); err != nil {
					t.Fatalf("%v: %q", err, tt.Texts())
				}
				tt.Frame()
				for _, s := range []string{"第1季 已看完", "第2季 已看完"} {
					if !tt.HasText(s) {
						t.Fatalf("expanded lacks %q: %q", s, tt.Texts())
					}
				}
				if tt.HasText("继续观看") || tt.HasText("第1季 继续观看") {
					t.Fatalf("an expanded season says 继续观看: %q", tt.Texts())
				}
			})
		}
	}
}
