package plugin

import (
	"path/filepath"
	"testing"
	"time"
)

// #1432: the episodes watched outlive every later save of where the work is,
// a restart, and a backup older than what is here.
func TestHistoryWatchedEpisodesAddUp(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "history.json")
	s, err := NewHistoryStore(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.Put(HistoryEntry{VariantID: "w", EpisodeNum: 1, UpdatedAt: now, Watched: map[string]bool{"e1": true}})
	early, _ := s.Get("w")
	s.Put(HistoryEntry{VariantID: "w", EpisodeNum: 2, UpdatedAt: now, Watched: map[string]bool{"e2": true}})
	s.Put(HistoryEntry{VariantID: "w", EpisodeNum: 3, PositionSec: 40, UpdatedAt: now})
	if len(early.Watched) != 1 {
		t.Fatalf("an entry read before changed: %v", early.Watched)
	}
	if err := s.Restore([]HistoryEntry{
		{VariantID: "w", EpisodeNum: 9, UpdatedAt: now.Add(-time.Hour), Watched: map[string]bool{"e9": true}},
		{VariantID: "w2", EpisodeNum: 4, UpdatedAt: now.Add(-time.Hour)},
	}); err != nil {
		t.Fatal(err)
	}
	s, err = NewHistoryStore(path)
	if err != nil {
		t.Fatal(err)
	}
	e, _ := s.Get("w")
	if e.EpisodeNum != 3 || e.PositionSec != 40 || len(e.Watched) != 3 || !e.Watched["e1"] || !e.Watched["e2"] || !e.Watched["e9"] {
		t.Fatalf("after a restart: %+v", e)
	}
	if e, ok := s.Get("w2"); !ok || e.EpisodeNum != 4 {
		t.Fatalf("restored work: %+v, %v", e, ok)
	}
}

func TestCompletedHistory1486(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	s, err := NewHistoryStore(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Put(HistoryEntry{VariantID: "serial", Remarks: "更新至2集 / 共14集", Watched: map[string]bool{"1": true, "2": true}})
	s.Put(HistoryEntry{VariantID: "unknown", Remarks: "更新至1集", Watched: map[string]bool{"1": true}})
	s.Put(HistoryEntry{VariantID: "jump", Remarks: "全3集", EpisodeNum: 3, Watched: map[string]bool{"3": true}})
	s.Put(HistoryEntry{VariantID: "done", Counts: EpisodeCounts{2, 2}, Watched: map[string]bool{"1": true}})
	s.Put(HistoryEntry{VariantID: "done", Watched: map[string]bool{"2": true}})
	s, err = NewHistoryStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if n, eps := s.WatchedSummary(); n != 1 || eps != 2 {
		t.Fatalf("got %d titles, %d episodes", n, eps)
	}
	s.Put(HistoryEntry{VariantID: "done", Counts: EpisodeCounts{3, 4}})
	if n, _ := s.WatchedSummary(); n != 0 {
		t.Fatal("new episodes did not reopen title")
	}
}

func TestPlayedThrough(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		pos, dur float64
		want     bool
	}{{0, 0, false}, {1367, 1440, false}, {1368, 1440, true}, {54, 60, false}, {55, 60, true}, {61, 60, true}} {
		if got := PlayedThrough(tc.pos, tc.dur); got != tc.want {
			t.Errorf("PlayedThrough(%v, %v) = %v, want %v", tc.pos, tc.dur, got, tc.want)
		}
	}
}
