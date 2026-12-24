package core

import (
	"testing"
	"time"

	"douyin/internal/hg"
)

// #1472 on the phone: the next season's card counts 3 episodes of a season of
// 2. Its last one played through is 已看完, whatever the account says after.
func TestHongguoOvercountedSeasonIsDone1472(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cdn := fakeCDN(t)
	swap(t, &newHGService, func(hg.Config) (hg.Service, error) { return &fakeHG{cdn: cdn.URL}, nil })
	c := startCore(t, Config{DeviceID: "phone-1472", DeviceName: "手机"})
	adapter, err := c.mode(ModeHongguo)
	if err != nil {
		t.Fatal(err)
	}
	h := adapter.(*hongguoMode)
	over := hg.Series{ID: "s1", Title: "烛九阴第一季", EpisodeCount: 3}
	if err := h.hist.RecordProgress(over, hg.Episode{ID: "e1", Index: 1}, time.Second); err != nil {
		t.Fatal(err)
	}
	eps, err := h.listEpisodes(t.Context(), "s1")
	if err != nil || len(eps) != 2 {
		t.Fatalf("the season lists %d episodes, %v; this test wants 2", len(eps), err)
	}
	h.series.put("s1", over)
	call(t, c, "POST", "/api/v1/play/progress", ProgressReport{Source: ModeHongguo, ID: "s1", EpisodeIndex: 1, PositionSec: 95, DurationSec: 95, Finished: true}, nil)
	h.hist.MergeCloudHistory([]hg.CloudProgress{{Series: over, EpisodeIndex: 2, Position: 95 * time.Second, Duration: 95 * time.Second, EpisodeCount: 3, UpdatedAt: time.Now().Add(time.Minute)}})
	cards, err := h.trackRecent(t.Context(), false, true)
	if err != nil || len(cards) != 1 {
		t.Fatalf("最近观看 = %d cards, %v", len(cards), err)
	}
	if cards[0].Extra["watchStatus"] != "已看完" {
		e, _ := h.hist.Get("s1")
		t.Fatalf("watchStatus = %v at episode %d of %d", cards[0].Extra["watchStatus"], e.EpisodeIndex, e.EpisodeCount)
	}
}
