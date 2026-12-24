// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package fq

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"
)

func BookFinished(status string) bool {
	switch status {
	case "0", "完结", "已完结", "完本":
		return true
	}
	return false
}

// Both the cloud shelf and directory refreshes can deliver the new total
// first. A missing baseline, a stale snapshot or a repeated count is silent.
func (it *ShelfItem) observeChapters(total int) {
	if total <= it.ChapterTotal {
		return
	}
	if it.InShelf && !it.Finished && it.ChapterTotal > 0 {
		it.HasUpdate = true
	}
	it.ChapterTotal = total
}

const ShelfCheckInterval = 5 * time.Minute

func (s *Service) noteShelfCheck(id string) {
	s.shelfCheckMu.Lock()
	defer s.shelfCheckMu.Unlock()
	if s.shelfChecked == nil {
		s.shelfChecked = make(map[string]time.Time)
	}
	s.shelfChecked[id] = s.now()
}

// CheckShelfUpdates only needs directories for books the batched cloud
// shelf did not cover. Leave unattempted books eligible on the next visit.
func (s *Service) CheckShelfUpdates(ctx context.Context) {
	s.shelfCheckMu.Lock()
	if s.shelfChecking {
		s.shelfCheckMu.Unlock()
		return
	}
	s.shelfChecking = true
	checked := maps.Clone(s.shelfChecked)
	s.shelfCheckMu.Unlock()
	defer func() {
		s.shelfCheckMu.Lock()
		s.shelfChecking = false
		s.shelfCheckMu.Unlock()
	}()

	items := s.store.ListShelf()
	slices.SortStableFunc(items, func(a, b ShelfItem) int {
		return checked[a.BookID].Compare(checked[b.BookID])
	})

	var wg sync.WaitGroup
	workers := make(chan struct{}, 2)
	for _, it := range items {
		if ctx.Err() != nil {
			break
		}
		if !isBuiltinSource(it.SourceID) || it.Finished || it.HasUpdate {
			continue
		}
		last := checked[it.BookID]
		if !last.IsZero() && s.now().Sub(last) < ShelfCheckInterval {
			continue
		}
		workers <- struct{}{}
		wg.Go(func() {
			defer func() { <-workers }()
			if ctx.Err() != nil {
				return
			}
			s.noteShelfCheck(it.BookID)
			_, _ = s.Directory(ctx, BuiltinSourceID, it.BookID, true)
		})
	}
	wg.Wait()
}

// AcknowledgeBook is for successful foreground opens only, never prefetch.
func (s *Service) AcknowledgeBook(id string, finished bool) error {
	store := s.store
	store.mu.Lock()
	defer store.mu.Unlock()
	key := shelfBookKey(BuiltinSourceID, id)
	it, ok := store.items[key]
	if !ok || !it.InShelf || !it.HasUpdate && (!finished || it.Finished) {
		return nil
	}
	next := it
	next.HasUpdate = false
	next.Finished = finished || it.Finished
	store.items[key] = next
	if err := store.saveLocked(); err != nil {
		store.items[key] = it
		return err
	}
	return nil
}
