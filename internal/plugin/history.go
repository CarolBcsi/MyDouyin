package plugin

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const maxHistoryEntries = 1000

// HistoryStore is a thread-safe JSON watch-history store persisted on disk or
// kept in memory when path == "".
type HistoryStore struct {
	mu                  sync.Mutex
	path                string
	entries             []HistoryEntry
	index               map[string]int
	completed, episodes int
}

func NewHistoryStore(path string) (*HistoryStore, error) {
	path = strings.TrimSpace(path)
	s := &HistoryStore{path: path}
	if path == "" {
		return s, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, err
	}
	if strings.TrimSpace(string(raw)) == "" {
		return s, nil
	}
	var list []HistoryEntry
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	for _, e := range list {
		if strings.TrimSpace(e.VariantID) != "" {
			e.fillCounts()
			s.entries = append(s.entries, e)
		}
	}
	s.reindex()
	return s, nil
}

func (s *HistoryStore) List() []HistoryEntry {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]HistoryEntry, len(s.entries))
	copy(out, s.entries)
	return out
}

// Page copies only the visible row. A resize or deletion can remove the last page.
func (s *HistoryStore) Page(page, size int) (entries []HistoryEntry, pages int) {
	if s == nil || size <= 0 {
		return nil, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.entries)
	if n == 0 {
		return nil, 0
	}
	pages = 1 + (n-1)/size
	start := max(0, min(page, pages-1)) * size
	return slices.Clone(s.entries[start:min(start+size, n)]), pages
}

func (s *HistoryStore) Get(variantID string) (HistoryEntry, bool) {
	if s == nil {
		return HistoryEntry{}, false
	}
	variantID = strings.TrimSpace(variantID)
	if variantID == "" {
		return HistoryEntry{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if i, ok := s.index[variantID]; ok {
		return s.entries[i], true
	}
	return HistoryEntry{}, false
}

// Put records where e's work is now, in place of what was kept of it but for
// the episodes watched, which add up.
func (s *HistoryStore) Put(e HistoryEntry) {
	if s == nil {
		return
	}
	e.VariantID = strings.TrimSpace(e.VariantID)
	if e.VariantID == "" {
		return
	}
	if e.UpdatedAt.IsZero() {
		e.UpdatedAt = time.Now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e.fillCounts()
	if i, ok := s.index[e.VariantID]; ok {
		prev := s.entries[i]
		e.Watched = mergeWatched(prev.Watched, e.Watched)
		if e.Counts.Total == 0 && prev.Counts.Total >= e.Counts.Current {
			e.Counts.Total = prev.Counts.Total
		}
		if e.Counts.Current == 0 {
			e.Counts.Current = prev.Counts.Current
		}
		e.FinishedEpisodes = max(e.FinishedEpisodes, prev.FinishedEpisodes)
		e.Rewatching = prev.Finished() && e.Finished() && (e.Rewatching || prev.Rewatching || e.playedAgain(prev))
		s.entries[i] = e
	} else {
		s.entries = append(s.entries, e)
	}
	s.reindex()
	_ = s.flushLocked()
}

// Restore takes in a backup's entries: a work played here since stays where
// it is, and the episodes watched add up either way.
func (s *HistoryStore) Restore(entries []HistoryEntry) error {
	for _, e := range entries {
		if cur, ok := s.Get(e.VariantID); ok && cur.UpdatedAt.After(e.UpdatedAt) {
			cur.Watched = e.Watched
			e = cur
		}
		s.Put(e)
	}
	return s.Flush()
}

// MergeHistoryFile restores raw, a history file from another device, into the
// one at path, which no open plugin may be using.
func MergeHistoryFile(path string, raw []byte) error {
	var entries []HistoryEntry
	if err := json.Unmarshal(raw, &entries); err != nil {
		return err
	}
	s, err := NewHistoryStore(path)
	if err != nil {
		return err
	}
	return s.Restore(entries)
}

// mergeWatched is the episodes in either, as a new map when both have some:
// entries handed out by Get and List share theirs.
func mergeWatched(a, b map[string]bool) map[string]bool {
	if len(a) == 0 {
		return b
	}
	if len(b) == 0 {
		return a
	}
	out := maps.Clone(a)
	maps.Copy(out, b)
	return out
}

func (s *HistoryStore) Remove(variantID string) {
	if s == nil {
		return
	}
	variantID = strings.TrimSpace(variantID)
	if variantID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, e := range s.entries {
		if e.VariantID != variantID {
			s.entries[n] = e
			n++
		}
	}
	if n == len(s.entries) {
		return
	}
	s.entries = s.entries[:n]
	s.reindex()
	_ = s.flushLocked()
}

func (s *HistoryStore) Flush() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flushLocked()
}

func (s *HistoryStore) flushLocked() error {
	if s.path == "" {
		return nil
	}
	raw, err := json.MarshalIndent(s.entries, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic0600(s.path, raw)
}

// The home grid reads history for each poster, including cards below the fold.
func (s *HistoryStore) reindex() {
	sortAndCapHistory(&s.entries)
	if s.index == nil {
		s.index = make(map[string]int)
	}
	clear(s.index)
	s.completed, s.episodes = 0, 0
	for i := range s.entries {
		e := &s.entries[i]
		if _, ok := s.index[e.VariantID]; ok {
			continue
		}
		s.index[e.VariantID] = i
		if e.watchedAll() {
			e.FinishedEpisodes = e.Counts.Total
		}
		if e.Finished() {
			s.completed++
			s.episodes += e.Counts.Total
		}
	}
}

// playedAgain reports whether e, following prev in a finished work, is
// another episode or the same one from before its end.
func (e *HistoryEntry) playedAgain(prev HistoryEntry) bool {
	if e.EpisodeNum != prev.EpisodeNum || e.EpisodeNum == 0 && e.EpisodeID != prev.EpisodeID {
		return true
	}
	return PlayedThrough(prev.PositionSec, prev.DurationSec) && !PlayedThrough(e.PositionSec, e.DurationSec)
}

func (e *HistoryEntry) watchedAll() bool {
	if !e.Counts.Complete() || len(e.Watched) != e.Counts.Total {
		return false
	}
	for id, watched := range e.Watched {
		if id == "" || !watched {
			return false
		}
	}
	return true
}

func (s *HistoryStore) WatchedSummary() (int, int) {
	if s == nil {
		return 0, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.completed, s.episodes
}

type EpisodeCounts struct {
	Current int `json:"current,omitempty"`
	Total   int `json:"total,omitempty"`
}

func (c EpisodeCounts) Complete() bool { return c.Total > 0 && c.Current == c.Total }

// Older records only kept the caption. A release count alone never proves a finale.
var episodeCaption = regexp.MustCompile(`(更新至|全集|全|共)\s*[：:]?\s*([0-9]{1,6})\s*集`)

func (e *HistoryEntry) fillCounts() {
	if e.ContentKind == "movie" {
		e.Counts = EpisodeCounts{1, 1}
		return
	}
	for _, m := range episodeCaption.FindAllStringSubmatch(e.Remarks, -1) {
		n, _ := strconv.Atoi(m[2])
		switch m[1] {
		case "更新至":
			if e.Counts.Current == 0 {
				e.Counts.Current = n
			}
		case "共":
			if e.Counts.Total == 0 {
				e.Counts.Total = n
			}
		default:
			if e.Counts.Total == 0 {
				e.Counts.Total = n
			}
			if e.Counts.Current == 0 {
				e.Counts.Current = n
			}
		}
	}
}

func sortAndCapHistory(entries *[]HistoryEntry) {
	list := *entries
	slices.SortStableFunc(list, func(a, b HistoryEntry) int {
		return b.UpdatedAt.Compare(a.UpdatedAt)
	})
	if len(list) > maxHistoryEntries {
		list = list[:maxHistoryEntries]
	}
	*entries = list
}

func randomHex16() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

func writeFileAtomic0600(path string, data []byte) error {
	if path == "" {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(dir, fmt.Sprintf(".%s.%s.tmp", filepath.Base(path), randomHex16()))
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
