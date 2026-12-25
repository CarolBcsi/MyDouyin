package core

import (
	"testing"
	"time"

	"douyin/internal/hg"
)

// #1518: phones and TV say 已看完 · 重温 of a season watched again too, on its
// own card and on its drama's, which opens on that season.
func TestHongguoCardKeepsDoneWhileWatchedAgain1518(t *testing.T) {
	hist, _ := hg.NewHistoryStore("")
	for _, s := range []hg.Series{{ID: "1", Title: "长安诡事 第一季", EpisodeCount: 5}, {ID: "2", Title: "长安诡事 第二季", EpisodeCount: 5}} {
		_ = hist.RecordProgress(s, hg.Episode{ID: s.ID + "-5", Index: 5, Duration: time.Minute}, time.Minute)
	}
	_ = hist.Rewind(hg.Series{ID: "1"}, hg.Episode{ID: "1-3", Index: 3, Duration: time.Minute}, 20*time.Second)
	entries := map[string]hg.WatchEntry{}
	for _, e := range hist.Recent() {
		entries[e.SeriesID] = e
	}
	h := &hongguoMode{e: &env{}}
	folded := h.trackCards(entries, true)
	if len(folded) != 1 || folded[0].ID != "1" || folded[0].Subtitle != "第1季 · 已看完 · 重温第3集" || folded[0].Extra["watchStatusCode"] != "done" {
		t.Fatalf("folded = %+v", folded)
	}
	for _, c := range h.trackCards(entries, false) {
		if c.Extra["watchedFinished"] != true || c.Extra["watchStatus"] != "已看完" || c.ID == "1" && c.Subtitle != "已看完 · 重温第3集" {
			t.Fatalf("card = %+v", c)
		}
	}
}
