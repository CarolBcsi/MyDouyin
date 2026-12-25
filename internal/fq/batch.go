// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package fq

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// DefaultBatchCacheDelay is the base delay between consecutive network
	// chapter fetches during offline batch caching.
	DefaultBatchCacheDelay = 1000 * time.Millisecond

	// DefaultBatchCacheJitter is the maximum random jitter added to Delay.
	DefaultBatchCacheJitter = 600 * time.Millisecond

	// DefaultBatchCachePauseEvery inserts a longer pause after this many newly
	// fetched chapters.
	DefaultBatchCachePauseEvery = 20

	// DefaultBatchCachePause is the duration of each periodic batch pause.
	DefaultBatchCachePause = 6 * time.Second

	defaultBatchMaxConsecutiveErrors       = 5
	estimatedChapterCacheBytes       int64 = 12 << 10 // ~12 KiB/chapter JSON
	maxSanitizedTXTNameRunes               = 80
)

var (
	// ErrCacheDisabled reports that offline disk caching is turned off (limit == 0 or memory-only).
	ErrCacheDisabled = errors.New("fq: disk cache disabled")

	// ErrNoCachedChapters reports that a book has no unlocked cached chapters to export.
	ErrNoCachedChapters = errors.New("fq: no cached chapters to export; cache chapters first")
)

// BatchCacheOptions controls throttling for (*Service).BatchCacheBook.
// Zero values select the recommended defaults; negative values disable the
// optional jitter or periodic batch pause.
type BatchCacheOptions struct {
	Delay           time.Duration
	Jitter          time.Duration
	BatchPauseEvery int
	BatchPause      time.Duration
	Sleep           func(context.Context, time.Duration) error
	RandIntn        func(int) int
}

func (o BatchCacheOptions) normalized() BatchCacheOptions {
	if o.Delay <= 0 {
		o.Delay = DefaultBatchCacheDelay
	}
	if o.Jitter == 0 {
		o.Jitter = DefaultBatchCacheJitter
	} else if o.Jitter < 0 {
		o.Jitter = 0
	}
	if o.BatchPauseEvery == 0 {
		o.BatchPauseEvery = DefaultBatchCachePauseEvery
	} else if o.BatchPauseEvery < 0 {
		o.BatchPauseEvery = 0
	}
	if o.BatchPause == 0 {
		o.BatchPause = DefaultBatchCachePause
	} else if o.BatchPause < 0 {
		o.BatchPause = 0
	}
	if o.Sleep == nil {
		o.Sleep = defaultBatchSleep
	}
	if o.RandIntn == nil {
		o.RandIntn = rand.IntN
	}
	return o
}

func (o BatchCacheOptions) stepDelay() time.Duration {
	d := o.Delay
	if o.Jitter <= 0 {
		return d
	}
	if ms := o.Jitter / time.Millisecond; ms > 0 {
		bound := int(min(ms, math.MaxInt32))
		if bound > 0 {
			if j := o.RandIntn(bound); j > 0 {
				d += time.Duration(j) * time.Millisecond
			}
		}
		return d
	}
	if ns := int(o.Jitter); ns > 0 {
		if j := o.RandIntn(ns); j > 0 {
			d += time.Duration(j)
		}
	}
	return d
}

func defaultBatchSleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// BatchCacheProgress describes cumulative progress of a batch chapter cache run.
type BatchCacheProgress struct {
	Total         int
	Done          int
	Cached        int
	Fetched       int
	SkippedLocked int
	Failed        int
	CurrentTitle  string
	Finished      bool
	Canceled      bool
	Err           error
}

func directoryChapters(dir *Directory) []ChapterMeta {
	if dir == nil {
		return nil
	}
	if len(dir.Chapters) > 0 {
		return dir.Chapters
	}
	var out []ChapterMeta
	for _, v := range dir.Volumes {
		for _, ch := range v.Chapters {
			if ch.VolumeName == "" {
				ch.VolumeName = v.Name
			}
			out = append(out, ch)
		}
	}
	return out
}

// EstimateBookCacheBytes returns a rough disk usage estimate for caching
// chapterCount decoded chapter JSON files (~12 KiB per chapter).
func (s *Service) EstimateBookCacheBytes(chapterCount int) int64 {
	if chapterCount <= 0 {
		return 0
	}
	return int64(chapterCount) * estimatedChapterCacheBytes
}

// BatchCacheBook serially downloads uncached, unlocked chapters of a book into
// DiskCache using polite throttling and periodic pauses. Already-cached and
// locked chapters are skipped immediately without sleeping. Stops early on
// context cancellation or after 5 consecutive network failures.
func (s *Service) BatchCacheBook(
	ctx context.Context,
	sourceID, bookID string,
	dir *Directory,
	opts BatchCacheOptions,
	onProgress func(BatchCacheProgress),
) BatchCacheProgress {
	if ctx == nil {
		ctx = context.Background()
	}
	var prog BatchCacheProgress
	emit := func(p BatchCacheProgress) {
		if onProgress != nil {
			onProgress(p)
		}
	}
	finish := func() BatchCacheProgress {
		prog.Finished = true
		emit(prog)
		return prog
	}
	finishCtx := func(err error) BatchCacheProgress {
		prog.Canceled = errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled)
		if ctx.Err() != nil {
			prog.Err = ctx.Err()
		} else {
			prog.Err = err
		}
		return finish()
	}

	if s == nil || s.cache == nil {
		prog.Err = ErrCacheDisabled
		return finish()
	}
	stats := s.cache.Stats()
	if !stats.Enabled || stats.LimitBytes <= 0 {
		prog.Err = ErrCacheDisabled
		return finish()
	}
	if err := ctx.Err(); err != nil {
		return finishCtx(err)
	}

	srcID := normalizeSourceID(sourceID)
	bookID = strings.TrimSpace(bookID)
	if bookID == "" {
		prog.Err = ErrInvalidID
		return finish()
	}
	if srcID == BuiltinSourceID {
		if err := ValidateStrictID(bookID); err != nil {
			prog.Err = err
			return finish()
		}
	}

	if dir == nil {
		var err error
		dir, err = s.Directory(ctx, srcID, bookID, false)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, context.Canceled) {
				return finishCtx(err)
			}
			prog.Err = err
			return finish()
		}
	}

	chapters := directoryChapters(dir)
	prog.Total = len(chapters)
	if len(chapters) == 0 {
		return finish()
	}
	emit(prog)

	cfg := opts.normalized()
	networkAttempts := 0
	lastPauseAtFetched := 0
	consecutiveErrors := 0

	for i, ch := range chapters {
		if err := ctx.Err(); err != nil {
			return finishCtx(err)
		}
		prog.CurrentTitle = ch.Title

		if ch.Locked {
			prog.SkippedLocked++
			prog.Done++
			if i+1 < len(chapters) {
				emit(prog)
			}
			continue
		}

		if cached, ok, err := s.cache.GetChapter(srcID, bookID, ch.ItemID); err == nil && ok && cached != nil && !cached.Locked && !lacksPages(srcID, cached.Format) {
			prog.Cached++
			prog.Done++
			if i+1 < len(chapters) {
				emit(prog)
			}
			continue
		}

		if networkAttempts > 0 {
			if err := cfg.Sleep(ctx, cfg.stepDelay()); err != nil {
				return finishCtx(err)
			}
			if cfg.BatchPauseEvery > 0 && cfg.BatchPause > 0 &&
				prog.Fetched > 0 && prog.Fetched%cfg.BatchPauseEvery == 0 &&
				prog.Fetched != lastPauseAtFetched {
				lastPauseAtFetched = prog.Fetched
				if err := cfg.Sleep(ctx, cfg.BatchPause); err != nil {
					return finishCtx(err)
				}
			}
		}

		networkAttempts++
		content, err := s.Chapter(ctx, srcID, bookID, ch.ItemID, false)
		if err == nil && content != nil && lacksPages(srcID, content.Format) {
			err = fmt.Errorf("fq: chapter %s could not be read again with all its pages", ch.ItemID)
		}
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, context.Canceled) {
				return finishCtx(err)
			}
			prog.Failed++
			prog.Done++
			consecutiveErrors++
			if consecutiveErrors >= defaultBatchMaxConsecutiveErrors {
				prog.Err = fmt.Errorf("fq: batch cache stopped after %d consecutive errors: %w", consecutiveErrors, err)
				return finish()
			}
		} else {
			consecutiveErrors = 0
			if content != nil && content.Locked {
				prog.SkippedLocked++
			} else {
				prog.Fetched++
			}
			prog.Done++
		}

		if i+1 < len(chapters) {
			emit(prog)
		}
	}

	return finish()
}

type exportChapterItem struct {
	volumeName string
	title      string
	content    *ChapterContent
}

// ExportBookTXT writes currently cached, unlocked chapters of a book in
// directory order to dstPath as UTF-8 plain text using an atomic
// <dstPath>.part -> os.Rename write. Returns ErrNoCachedChapters when no
// unlocked chapters are cached on disk.
func (s *Service) ExportBookTXT(sourceID, bookID string, meta BookSummary, dir *Directory, dstPath string) (int, error) {
	dstPath = strings.TrimSpace(dstPath)
	if dstPath == "" {
		return 0, errors.New("fq: empty export path")
	}
	if s == nil || s.cache == nil {
		return 0, ErrCacheDisabled
	}
	stats := s.cache.Stats()
	if !stats.Enabled || stats.LimitBytes <= 0 {
		return 0, ErrCacheDisabled
	}

	srcID := normalizeSourceID(sourceID)
	bookID = strings.TrimSpace(bookID)
	if bookID == "" {
		return 0, ErrInvalidID
	}

	if dir == nil {
		if cachedDir, ok, err := s.cache.GetDirectory(srcID, bookID); err == nil && ok {
			dir = cachedDir
		}
	}

	var items []exportChapterItem
	if dir != nil {
		for _, chMeta := range directoryChapters(dir) {
			if chMeta.Locked || strings.TrimSpace(chMeta.ItemID) == "" {
				continue
			}
			ch, ok, err := s.cache.GetChapter(srcID, bookID, chMeta.ItemID)
			if err != nil {
				return 0, err
			}
			if !ok || ch == nil || ch.Locked || len(ch.Paragraphs) == 0 {
				continue
			}
			items = append(items, exportChapterItem{
				volumeName: strings.TrimSpace(chMeta.VolumeName),
				title:      firstNonEmpty(chMeta.Title, ch.Title),
				content:    ch,
			})
		}
	} else {
		cachedList, err := s.cache.ListCachedChapters(srcID, bookID)
		if err != nil {
			return 0, err
		}
		for i := range cachedList {
			ch := &cachedList[i]
			if ch.Locked || len(ch.Paragraphs) == 0 {
				continue
			}
			items = append(items, exportChapterItem{
				title:   ch.Title,
				content: ch,
			})
		}
	}

	if len(items) == 0 {
		return 0, ErrNoCachedChapters
	}

	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return 0, err
	}

	partPath := dstPath + ".part"
	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, err
	}
	closed := false
	cleanup := true
	defer func() {
		if !closed {
			_ = f.Close()
		}
		if cleanup {
			_ = os.Remove(partPath)
		}
	}()

	bw := bufio.NewWriter(f)
	bookTitle := firstNonEmpty(meta.Title, items[0].content.BookName, bookID)
	bookAuthor := firstNonEmpty(meta.Author, items[0].content.Author)

	if _, err := bw.WriteString(bookTitle + "\n"); err != nil {
		return 0, err
	}
	if bookAuthor != "" {
		if _, err := bw.WriteString("作者：" + bookAuthor + "\n"); err != nil {
			return 0, err
		}
	}

	lastVol := ""
	exported := 0
	for _, it := range items {
		var paras []string
		for _, p := range it.content.Paragraphs {
			if trimmed := strings.TrimSpace(p); trimmed != "" {
				paras = append(paras, trimmed)
			}
		}
		if len(paras) == 0 {
			continue
		}
		if _, err := bw.WriteString("\n"); err != nil {
			return 0, err
		}
		if it.volumeName != "" && it.volumeName != lastVol {
			if _, err := bw.WriteString(it.volumeName + "\n\n"); err != nil {
				return 0, err
			}
			lastVol = it.volumeName
		}
		if it.title != "" {
			if _, err := bw.WriteString(it.title + "\n\n"); err != nil {
				return 0, err
			}
		}
		for pi, p := range paras {
			if pi > 0 {
				if _, err := bw.WriteString("\n"); err != nil {
					return 0, err
				}
			}
			if _, err := bw.WriteString(p + "\n"); err != nil {
				return 0, err
			}
		}
		exported++
	}
	if exported == 0 {
		return 0, ErrNoCachedChapters
	}

	if err := bw.Flush(); err != nil {
		return 0, err
	}
	if err := f.Sync(); err != nil {
		return 0, err
	}
	closed = true
	if err := f.Close(); err != nil {
		return 0, err
	}
	if err := os.Rename(partPath, dstPath); err != nil {
		return 0, err
	}
	cleanup = false
	return exported, nil
}

// SanitizeTXTFileName cleans a book title for use as a cross-platform (macOS /
// Windows) TXT filename stem (without extension): strips forbidden and control
// characters, trims trailing dots/spaces, rejects Windows reserved device
// names, caps at 80 runes, and falls back to "novel".
func SanitizeTXTFileName(title string) string {
	var b strings.Builder
	b.Grow(len(title))
	for _, r := range title {
		if r < 0x20 || r == 0x7f {
			continue
		}
		switch r {
		case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
			continue
		}
		b.WriteRune(r)
	}
	s := strings.TrimSpace(b.String())
	s = strings.TrimRight(s, ". ")
	if runes := []rune(s); len(runes) > maxSanitizedTXTNameRunes {
		s = string(runes[:maxSanitizedTXTNameRunes])
		s = strings.TrimRight(s, ". ")
	}
	if s == "" || isWindowsReservedDeviceName(s) {
		return "novel"
	}
	return s
}

func isWindowsReservedDeviceName(name string) bool {
	stem := name
	if idx := strings.IndexByte(stem, '.'); idx >= 0 {
		stem = stem[:idx]
	}
	stem = strings.ToUpper(strings.TrimRight(stem, " "))
	switch stem {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	}
	return false
}
