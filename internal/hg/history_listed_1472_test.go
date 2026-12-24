package hg

import (
	"testing"
	"time"
)

// #1472: the count a series' own list gives stands over the account's, until
// the series was watched past it since.
func TestListedEpisodesStandOverTheAccounts1472(t *testing.T) {
	s, _ := NewHistoryStore("")
	now := time.Unix(1_800_000_000, 0)
	s.now = func() time.Time { return now }
	const dur = 125 * time.Second
	series := Series{ID: "7", EpisodeCount: 70}
	count := func(want int, when string) {
		t.Helper()
		if e, _ := s.Get("7"); e.EpisodeCount != want {
			t.Fatalf("%s: %d episodes, want %d", when, e.EpisodeCount, want)
		}
	}
	cloud := func(ep, total int, at time.Time) {
		s.MergeCloudHistory([]CloudProgress{{Series: Series{ID: "7", EpisodeCount: total}, EpisodeID: "x", EpisodeIndex: ep, Position: dur, Duration: dur, EpisodeCount: total, UpdatedAt: at}})
	}
	if err := s.RecordProgress(series, Episode{ID: "e69", Index: 69, Duration: dur}, dur); err != nil {
		t.Fatal(err)
	}
	count(70, "a season list's count, the only one")
	now = now.Add(time.Hour)
	s.SetListedEpisodes("7", 68) // 万妖图录传第四季: one was taken down since
	count(68, "listed")
	if err := s.RecordProgress(series, Episode{ID: "e68", Index: 68, Duration: dur}, time.Second); err != nil {
		t.Fatal(err)
	}
	cloud(68, 70, now)
	count(68, "the account's 70")

	cloud(75, 80, now.Add(time.Hour)) // the phone, further than the list went
	count(80, "watched past the list")
	now = now.Add(2 * time.Hour)
	s.SetListedEpisodes("7", 82)
	count(82, "listed anew")
}
