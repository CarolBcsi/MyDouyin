package hg

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"time"
)

// BackupKind marks a MyHongguo 追剧 backup file (#1110). The desktop and the
// phones write and read the same file, so a signed-out user can carry 追剧
// and watch progress between devices by hand.
const BackupKind = "mydouyin-hongguo-history"

const (
	backupVersion  = 1
	maxBackupBytes = 4 << 20
)

// ErrBadBackup is a file ImportBackup cannot read as a 追剧 backup.
var ErrBadBackup = errors.New("不是红果追剧备份")

type backupFile struct {
	Kind       string       `json:"kind"`
	Version    int          `json:"version"`
	ExportedAt time.Time    `json:"exportedAt"`
	Entries    []WatchEntry `json:"entries"`
}

// BackupResult counts what ImportBackup did with a backup's series.
type BackupResult struct {
	Added   int `json:"added"`
	Updated int `json:"updated"`
	Skipped int `json:"skipped"`
}

// ExportBackup is every followed or watched series here, newest first.
func (s *HistoryStore) ExportBackup() ([]byte, error) {
	s.mu.RLock()
	entries := make([]WatchEntry, 0, len(s.entries))
	for _, e := range s.entries {
		entries = append(entries, cloneWatchEntry(e))
	}
	s.mu.RUnlock()
	sortEntriesNewestFirst(entries)
	return json.MarshalIndent(backupFile{Kind: BackupKind, Version: backupVersion, ExportedAt: s.now(), Entries: entries}, "", "  ")
}

func parseBackup(data []byte) ([]WatchEntry, error) {
	if len(data) > maxBackupBytes {
		return nil, fmt.Errorf("%w：文件太大", ErrBadBackup)
	}
	var f backupFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("%w：%v", ErrBadBackup, err)
	}
	if f.Kind != BackupKind {
		return nil, ErrBadBackup
	}
	if f.Version > backupVersion {
		return nil, fmt.Errorf("%w：它来自更新的版本，请先升级", ErrBadBackup)
	}
	return f.Entries, nil
}

// ImportBackup merges a backup into the store. 追剧 adds up and progress only
// moves forward (#1026): a series keeps whichever device got further, unless
// it was rewound here after the backup's record. A series removed from
// history here stays out unless the backup watched it since.
func (s *HistoryStore) ImportBackup(data []byte) (BackupResult, error) {
	entries, err := parseBackup(data)
	if err != nil {
		return BackupResult{}, err
	}
	var res BackupResult
	s.mu.Lock()
	for _, in := range entries {
		id := in.SeriesID
		if id == "" {
			res.Skipped++
			continue
		}
		in = cloneWatchEntry(in)
		in.noteFinished() // a backup from before FinishedEpisodes
		if gone, hidden := s.hidden[id]; hidden && !in.UpdatedAt.After(gone) {
			in = WatchEntry{SeriesID: id, AlbumID: in.AlbumID, Title: in.Title, CoverURL: in.CoverURL,
				EpisodeCount: in.EpisodeCount, UpdatedAt: in.UpdatedAt, Favorited: in.Favorited, FavoritedAt: in.FavoritedAt}
			if !in.Favorited {
				res.Skipped++
				continue
			}
		}
		local, ok := s.entries[id]
		if !ok {
			s.entries[id] = in
			if hasWatchHistory(in) {
				delete(s.hidden, id)
			}
			res.Added++
			continue
		}
		before := cloneWatchEntry(local)
		merged := mergeBackupEntry(before, in)
		if reflect.DeepEqual(merged, before) {
			res.Skipped++
			continue
		}
		s.entries[id] = merged
		res.Updated++
	}
	if res.Added+res.Updated > 0 {
		s.pruneLocked()
		s.dirty = true
	}
	s.mu.Unlock()
	if res.Added+res.Updated == 0 {
		return res, nil
	}
	return res, s.flushOnce()
}

// mergeBackupEntry is local with in's 追剧, its progress where in is further
// ahead, and the episodes either played through.
func mergeBackupEntry(local, in WatchEntry) WatchEntry {
	out := cloneWatchEntry(local)
	imp := cloneWatchEntry(in)
	if in.Favorited && !out.Favorited {
		out.Favorited, out.FavoritedAt = true, in.FavoritedAt
	}
	if out.AlbumID == "" {
		out.AlbumID = in.AlbumID
	}
	if out.Title == "" {
		out.Title = in.Title
	}
	if out.CoverURL == "" {
		out.CoverURL = in.CoverURL
	}
	if out.EpisodeCount == 0 {
		out.EpisodeCount = in.EpisodeCount
	}
	if !hasWatchHistory(imp) {
		return out
	}
	explicit := func(e WatchEntry) bool { return e.Done != nil || e.Watched != nil }
	if hasWatchHistory(out) && explicit(out) != explicit(imp) {
		// One lists the episodes played through and the other only implies
		// them: spell them out on both so the marks add up.
		out.recordLocally()
		imp.recordLocally()
	}
	takeProgress := !hasWatchHistory(local) ||
		Ahead(imp.EpisodeIndex, imp.Position, out.EpisodeIndex, out.Position) &&
			!out.replays(imp.EpisodeIndex, imp.Position, imp.Duration, imp.UpdatedAt) &&
			(out.RewoundAt.IsZero() || imp.UpdatedAt.After(out.RewoundAt))
	if takeProgress {
		out.EpisodeID, out.EpisodeIndex = imp.EpisodeID, imp.EpisodeIndex
		out.Duration, out.Position, out.Finished = imp.Duration, imp.Position, imp.Finished
		if imp.UpdatedAt.After(out.UpdatedAt) {
			out.UpdatedAt = imp.UpdatedAt
		}
		if len(imp.Positions) > 0 {
			if out.Positions == nil {
				out.Positions = map[string]time.Duration{}
			}
			maps.Copy(out.Positions, imp.Positions)
		}
	}
	out.WatchedThrough = max(out.WatchedThrough, imp.WatchedThrough)
	out.Done = unionMarks(out.Done, imp.Done)
	out.Watched = unionMarks(out.Watched, imp.Watched)
	out.FinishedEpisodes = max(out.FinishedEpisodes, imp.FinishedEpisodes)
	out.noteFinished()
	return out
}

func unionMarks(a, b map[int]bool) map[int]bool {
	if b == nil {
		return a
	}
	if a == nil {
		return maps.Clone(b)
	}
	for k, v := range b {
		if v {
			a[k] = true
		}
	}
	return a
}
