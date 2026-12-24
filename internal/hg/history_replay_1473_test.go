package hg

import (
	"testing"
	"time"
)

// #1473: an episode's end recorded elsewhere does not end it here while it is
// played again; one recorded since, and a later episode, do move it on.
func TestReplayedEpisodeKeepsItsPlace1473(t *testing.T) {
	const dur = 82 * time.Second
	base := time.Unix(1_800_000_000, 0)
	for _, c := range []struct {
		name  string
		done  bool // the device itself played it through before
		ep    int
		at    time.Duration
		want  time.Duration // from the cloud's record, resuming that episode
		index int
	}{
		{"ended before", false, 21, -time.Hour, 66 * time.Second, 21},
		{"ended since on the phone", false, 21, time.Hour, 0, 21},
		{"known to have ended", true, 21, time.Hour, 66 * time.Second, 21},
		{"the next one played", false, 22, -time.Hour, 0, 22},
	} {
		s, _ := NewHistoryStore("")
		s.now = func() time.Time { return base }
		ep := Episode{ID: "e21", Index: 21, Duration: dur}
		if c.done {
			if err := s.RecordProgress(Series{ID: "8"}, ep, dur); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.RecordProgress(Series{ID: "8"}, ep, 66*time.Second); err != nil {
			t.Fatal(err)
		}
		id := map[int]string{21: "e21", 22: "e22"}[c.ep]
		s.MergeCloudHistory([]CloudProgress{{Series: Series{ID: "8"}, EpisodeID: id, EpisodeIndex: c.ep, Position: dur, Duration: dur, UpdatedAt: base.Add(c.at)}})
		e, _ := s.Get("8")
		if got := e.ResumePosition(Episode{ID: id, Index: c.ep, Duration: dur}); e.EpisodeIndex != c.index || got != c.want {
			t.Errorf("%s: episode %d from %v, want %d from %v", c.name, e.EpisodeIndex, got, c.index, c.want)
		}
	}
}
