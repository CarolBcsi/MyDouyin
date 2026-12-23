package hub

import (
	"sort"
	"strings"
	"time"
)

// ToggleBookmark adds or removes it from the local login-free bookmark list,
// keyed by (Source, ID). Bookmarks are never evicted by watch-history caps,
// never cleared by watch-history Clear/Forget, and remain usable while
// incognito (SetPaused) is enabled.
func (l *Log) ToggleBookmark(it Item) (saved bool) {
	if l == nil {
		return false
	}
	it.ID = strings.TrimSpace(it.ID)
	if it.ID == "" {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	key := it.Key()
	if _, exists := l.bookmarks[key]; exists {
		l.dropBookmarkLocked(key)
		return false
	}
	if hist, ok := l.watched[key]; ok {
		it = enrichBookmark(it, hist)
	}
	it.SavedAt = l.now().UTC()
	l.bookmarks[key] = it
	l.scheduleLocked()
	return true
}

// SaveBookmark upserts it into the local bookmark list, preserving existing
// bookmark/watch-history metadata for any fields missing on it.
func (l *Log) SaveBookmark(it Item) {
	if l == nil {
		return
	}
	it.ID = strings.TrimSpace(it.ID)
	if it.ID == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.saveBookmarkLocked(it)
}

func (l *Log) saveBookmarkLocked(it Item) {
	key := it.Key()
	if prev, ok := l.bookmarks[key]; ok {
		it = enrichBookmark(it, prev)
	}
	if hist, ok := l.watched[key]; ok {
		it = enrichBookmark(it, hist)
	}
	if it.SavedAt.IsZero() {
		it.SavedAt = l.now().UTC()
	}
	l.bookmarks[key] = it
	l.scheduleLocked()
}

// RemoveBookmark removes (src, id) from the local bookmark list.
func (l *Log) RemoveBookmark(src Source, id string) bool {
	if l == nil {
		return false
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	key := Item{Source: src, ID: id}.Key()
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, exists := l.bookmarks[key]; !exists {
		return false
	}
	l.dropBookmarkLocked(key)
	return true
}

// dropBookmarkLocked takes key out of the bookmarks and of every folder.
func (l *Log) dropBookmarkLocked(key string) {
	delete(l.bookmarks, key)
	for i := range l.folders {
		l.folders[i].drop(key)
	}
	l.scheduleLocked()
}

// IsBookmarked reports whether (src, id) is currently in the local bookmark list.
func (l *Log) IsBookmarked(src Source, id string) bool {
	if l == nil {
		return false
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	key := Item{Source: src, ID: id}.Key()
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.bookmarks[key]
	return ok
}

// Bookmarks returns all local bookmarks ordered newest-first by SavedAt.
// Unlike Recent, Bookmarks is unaffected by incognito mode (SetPaused).
func (l *Log) Bookmarks() []Item {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	out := make([]Item, 0, len(l.bookmarks))
	for _, it := range l.bookmarks {
		out = append(out, it)
	}
	l.mu.Unlock()
	sortBookmarksNewest(out)
	return out
}

// BookmarkCount returns the number of local bookmarks stored in the log.
func (l *Log) BookmarkCount() int {
	if l == nil {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.bookmarks)
}

func enrichBookmark(it, fallback Item) Item {
	if it.Title == "" {
		it.Title = fallback.Title
	}
	if it.Author == "" {
		it.Author = fallback.Author
	}
	if it.UID == "" {
		it.UID = fallback.UID
	}
	if it.Cover == "" {
		it.Cover = fallback.Cover
	}
	if it.ContentKind == "" {
		it.ContentKind = fallback.ContentKind
	}
	if it.Episode == 0 {
		it.Episode = fallback.Episode
	}
	if it.TotalEpisodes == 0 {
		it.TotalEpisodes = fallback.TotalEpisodes
	}
	if it.Ref == 0 {
		it.Ref = fallback.Ref
	}
	if it.Duration == 0 {
		it.Duration = fallback.Duration
	}
	if it.Progress == 0 {
		it.Progress = fallback.Progress
	}
	it.Live = it.Live || fallback.Live
	if it.WatchedAt.IsZero() {
		it.WatchedAt = fallback.WatchedAt
	}
	return it
}

func bookmarkTime(it Item) time.Time {
	if !it.SavedAt.IsZero() {
		return it.SavedAt
	}
	return it.WatchedAt
}

func sortBookmarksNewest(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		ti, tj := bookmarkTime(items[i]), bookmarkTime(items[j])
		if !ti.Equal(tj) {
			switch {
			case ti.IsZero() || tj.IsZero():
				return !ti.IsZero() && tj.IsZero()
			default:
				return ti.After(tj)
			}
		}
		return items[i].Key() < items[j].Key()
	})
}
