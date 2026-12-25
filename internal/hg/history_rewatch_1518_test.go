package hg

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// #1518: a series watched to its end stays done while any of its episodes
// plays again, across a restart; new episodes make it unfinished.
func TestSeriesStaysDoneWhileWatchedAgain1518(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.json")
	s, err := NewHistoryStore(path)
	if err != nil {
		t.Fatal(err)
	}
	series := Series{ID: "s", Title: "短剧", EpisodeCount: 4}
	ep := func(i int) Episode { return Episode{ID: fmt.Sprintf("e%d", i), Index: i, Duration: time.Minute} }
	check := func(step string, done, again bool) {
		t.Helper()
		if err := s.Flush(); err != nil {
			t.Fatal(err)
		}
		if s, err = NewHistoryStore(path); err != nil {
			t.Fatal(err)
		}
		if e, _ := s.Get("s"); e.SeriesDone() != done || e.Rewatching() != again {
			t.Fatalf("%s: done %v, rewatching %v, want %v, %v: %+v", step, e.SeriesDone(), e.Rewatching(), done, again, e)
		}
	}
	for i := 1; i <= 4; i++ {
		if err := s.RecordProgress(series, ep(i), 20*time.Second); err != nil {
			t.Fatal(err)
		}
		if i == 3 {
			check("at episode 3", false, false)
		}
		if i < 4 {
			_ = s.FinishEpisode("s", ep(i))
		}
	}
	check("left before the end of the last episode", true, false)
	s.FinishSeriesAsync("s", ep(4))
	check("finished", true, false)
	_ = s.RecordProgress(series, ep(4), 10*time.Second)
	check("the last episode again", true, true)
	_ = s.Rewind(series, ep(2), 5*time.Second)
	check("episode 2 again", true, true)
	s.SetListedEpisodes("s", 6)
	check("two new episodes", false, false)
	_ = s.RemoveHistory("s")
	check("removed", false, false)
}

// A look at the ending is no 已看完 to keep: going back undoes it (#346).
func TestSeriesOpenedAtItsEndIsNotKeptDone1518(t *testing.T) {
	s, _ := NewHistoryStore("")
	series := Series{ID: "s", EpisodeCount: 80}
	_ = s.RecordProgress(series, Episode{ID: "e3", Index: 3, Duration: time.Minute}, 30*time.Second)
	_ = s.RecordProgress(series, Episode{ID: "e80", Index: 80, Duration: time.Minute}, 5*time.Second)
	_ = s.Rewind(series, Episode{ID: "e3", Index: 3, Duration: time.Minute}, 30*time.Second)
	if e, _ := s.Get("s"); e.SeriesDone() {
		t.Fatalf("done after a look at the ending: %+v", e)
	}
}

// Files from before FinishedEpisodes: a series at its end, and one already
// being watched again, are done once read, from disk or from a backup.
func TestOldHistoryIsDoneWhenWatchedAgain1518(t *testing.T) {
	const entries = `"entries":[
		{"series_id":"end","episode_count":30,"episode_id":"a30","episode_index":30,"duration":60000000000,"position":20000000000,"done":null},
		{"series_id":"again","episode_count":115,"episode_id":"b113","episode_index":113,"duration":60000000000,"position":20000000000,"done":{"114":true,"115":true}}]}`
	path := filepath.Join(t.TempDir(), "history.json")
	if err := os.WriteFile(path, []byte("{"+entries), 0o600); err != nil {
		t.Fatal(err)
	}
	disk, err := NewHistoryStore(path)
	if err != nil {
		t.Fatal(err)
	}
	backup, _ := NewHistoryStore("")
	if _, err := backup.ImportBackup([]byte(fmt.Sprintf(`{"kind":%q,"version":%d,`, BackupKind, backupVersion) + entries)); err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]*HistoryStore{"disk": disk, "backup": backup} {
		if e, _ := s.Get("again"); !e.SeriesDone() || !e.Rewatching() {
			t.Errorf("%s: episode 113 of a finished 115 is not 重温: %+v", name, e)
		}
		_ = s.Rewind(Series{ID: "end"}, Episode{ID: "a1", Index: 1, Duration: time.Minute}, time.Second)
		_ = s.Flush()
		if e, _ := s.Get("end"); !e.SeriesDone() || !e.Rewatching() {
			t.Errorf("%s: watched again from episode 1, not 重温: %+v", name, e)
		}
	}
}
