// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"douyin/internal/fq"
	"douyin/internal/fq/tts"
)

func openTestFQDetail(a *app, sum fq.BookSummary, chapters []fq.ChapterMeta) *fqDetailState {
	f := a.ensureFQ()
	d := newFQDetailState(sum)
	d.applyVolumes(nil, chapters)
	f.stack = []*fqPage{{kind: fqPageDetail, title: sum.Title, detail: d}}
	return d
}

func TestFQBatchCacheUIProgressCancelGuardsAndClose(t *testing.T) {
	t.Parallel()
	const bookID = "7400000000000000001"
	const otherBookID = "7400000000000000002"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/reader/")
		fmt.Fprint(w, fqReaderHTMLChapter(bookID, id, "长夜行", "墨客", "第"+id+"章", "", "", []string{"正文 " + id}, nil))
	}))
	defer srv.Close()

	a, tt := newFQTestApp(t, srv)
	tt.SetSize(1024, 680)
	a.switchMode(modeFanqie)
	chapters := []fq.ChapterMeta{
		{ItemID: "101", Title: "第一章"},
		{ItemID: "102", Title: "第二章"},
		{ItemID: "103", Title: "第三章"},
	}
	sum := fq.BookSummary{BookID: bookID, Title: "长夜行", Author: "墨客", ChapterCount: len(chapters)}
	d := openTestFQDetail(a, sum, chapters)
	tt.Frame()

	if !tt.HasText("缓存全部") || !tt.HasText("导出 TXT") {
		t.Fatalf("expected detail pills 缓存全部 and 导出 TXT; texts=%q", tt.Texts())
	}

	// Disabled cache (0 MB) refuses to start with clear toast.
	a.fqSetCacheLimitMB(0)
	if err := tt.Click("缓存全部"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.fq.batch.running || !tt.HasText("离线缓存已关闭，请先在设置中调高缓存上限") {
		t.Fatalf("0 MB guard failed: running=%v texts=%q", a.fq.batch.running, tt.Texts())
	}

	// Re-enable 1 MB limit; huge chapter count emits LRU warning toast and still starts.
	a.fqSetCacheLimitMB(1)
	pauseCh := make(chan struct{}, 1)
	releaseCh := make(chan struct{})
	a.fq.batch.opts = fq.BatchCacheOptions{
		Delay:  time.Millisecond,
		Jitter: -1,
		Sleep: func(ctx context.Context, _ time.Duration) error {
			select {
			case pauseCh <- struct{}{}:
			default:
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-releaseCh:
				return nil
			}
		},
	}

	// Start via clicking 缓存全部 pill.
	if err := tt.Click("缓存全部"); err != nil {
		t.Fatal(err)
	}
	<-pauseCh
	waitFQ(t, a, tt, func() bool { return a.fq.batch.running && a.fq.batch.progress.Done == 1 }, "batch progress 1/3")
	if !tt.HasText("缓存中 1/3 · 取消") {
		t.Fatalf("expected progress label 缓存中 1/3 · 取消; texts=%q", tt.Texts())
	}

	// Starting another book while running is blocked with toast.
	d2 := newFQDetailState(fq.BookSummary{BookID: otherBookID, Title: "另一本"})
	a.fqStartBatchCache(d2, d2.summary)
	if !strings.Contains(a.toast, "另一本书") {
		t.Fatalf("expected concurrent job toast, got %q", a.toast)
	}

	// Clicking the running pill cancels cleanly.
	if err := tt.Click("缓存中 1/3 · 取消"); err != nil {
		t.Fatal(err)
	}
	waitFQ(t, a, tt, func() bool { return !a.fq.batch.running }, "batch cancel finish")
	if !a.fq.batch.progress.Canceled || !tt.HasText("已取消缓存（已缓存 1/3 章）") {
		t.Fatalf("expected canceled summary toast, got progress=%+v texts=%q", a.fq.batch.progress, tt.Texts())
	}

	// Full run completes cleanly (reusing chapter 101 from cache).
	close(releaseCh)
	a.fq.batch.opts = fq.BatchCacheOptions{
		Delay:    time.Millisecond,
		Jitter:   -1,
		Sleep:    func(context.Context, time.Duration) error { return nil },
		RandIntn: func(int) int { return 0 },
	}
	a.fqStartBatchCache(d, sum)
	waitFQ(t, a, tt, func() bool { return !a.fq.batch.running && a.fq.batch.progress.Done == 3 }, "batch complete")
	if a.fq.batch.progress.Cached != 1 || a.fq.batch.progress.Fetched != 2 {
		t.Fatalf("expected Cached=1 Fetched=2, got %+v", a.fq.batch.progress)
	}
	if !tt.HasText("缓存完成：新下载 2 章，已有 1 章") {
		t.Fatalf("unexpected finish toast; texts=%q", tt.Texts())
	}

	// LRU warning toast fires when estimate > cache limit.
	dBig := newFQDetailState(fq.BookSummary{BookID: otherBookID, Title: "巨著", ChapterCount: 500})
	a.fqStartBatchCache(dBig, dBig.summary)
	if !strings.Contains(a.toast, "超过当前缓存上限") {
		t.Fatalf("expected LRU warning toast, got %q", a.toast)
	}
	// App close cancels any running batch job without hanging.
	a.fqClose()
	if a.fq != nil {
		t.Fatal("expected a.fq nil after fqClose")
	}
}

func TestFQExportBookTXTAction(t *testing.T) {
	const bookID = "7400000000000000009"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/reader/")
		fmt.Fprint(w, fqReaderHTMLChapter(bookID, id, "长夜:行/记?", "墨客", "第"+id+"章", "", "", []string{"段落A", "段落B"}, nil))
	}))
	defer srv.Close()

	a, tt := newFQTestApp(t, srv)
	tt.SetSize(1024, 680)
	a.switchMode(modeFanqie)
	chapters := []fq.ChapterMeta{
		{ItemID: "201", Title: "第一章 起点", VolumeName: "第一卷"},
		{ItemID: "202", Title: "第二章 归途", VolumeName: "第一卷"},
	}
	sum := fq.BookSummary{BookID: bookID, Title: "长夜:行/记?", Author: "墨客"}
	d := openTestFQDetail(a, sum, chapters)
	tt.Frame()

	outPath := filepath.Join(t.TempDir(), "export.txt")
	var gotOpts mygo.SaveDialogOptions
	origSave := fqSaveDialogFn
	t.Cleanup(func() { fqSaveDialogFn = origSave })
	fqSaveDialogFn = func(opts mygo.SaveDialogOptions) (string, error) {
		gotOpts = opts
		return outPath, nil
	}

	// Exporting before caching shows descriptive prompt toast.
	if err := tt.Click("导出 TXT"); err != nil {
		t.Fatal(err)
	}
	waitFQ(t, a, tt, func() bool { return !a.fq.batch.exporting }, "empty export finish")
	if gotOpts.DefaultPath != "长夜行记.txt" {
		t.Fatalf("DefaultPath = %q, want 长夜行记.txt", gotOpts.DefaultPath)
	}
	if len(gotOpts.Filters) != 1 || len(gotOpts.Filters[0].Extensions) != 1 || gotOpts.Filters[0].Extensions[0] != "txt" {
		t.Fatalf("unexpected dialog filters: %+v", gotOpts.Filters)
	}
	if !tt.HasText("暂无已缓存的章节，请先点击「缓存全部」") {
		t.Fatalf("expected no-cached toast; texts=%q", tt.Texts())
	}

	// Cache chapters then export via action.
	for _, ch := range chapters {
		if _, err := a.fq.svc.Chapter(context.Background(), fq.BuiltinSourceID, bookID, ch.ItemID, false); err != nil {
			t.Fatalf("Chapter(%s): %v", ch.ItemID, err)
		}
	}
	a.fqExportBookTXTAction(d, sum)
	waitFQ(t, a, tt, func() bool { return !a.fq.batch.exporting }, "export finish")
	if !tt.HasText("已导出 2 章") {
		t.Fatalf("expected 已导出 2 章 toast; texts=%q", tt.Texts())
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	text := string(data)
	if !strings.Contains(text, "长夜:行/记?") || !strings.Contains(text, "第一章 起点") || !strings.Contains(text, "第二章 归途") {
		t.Fatalf("unexpected exported TXT content:\n%s", text)
	}

	// User cancelling save dialog produces no toast.
	a.toast = ""
	fqSaveDialogFn = func(mygo.SaveDialogOptions) (string, error) { return "", nil }
	a.fqExportBookTXTAction(d, sum)
	waitFQ(t, a, tt, func() bool { return !a.fq.batch.exporting }, "canceled dialog finish")
	if a.toast != "" {
		t.Fatalf("expected empty toast on canceled save dialog, got %q", a.toast)
	}
}

func TestScopeFanqieNonOverlapAndDefaults(t *testing.T) {
	t.Parallel()
	for _, other := range []keyScope{scopePlayer, scopeDouyin, scopeDouyinOnly, scopeHG} {
		if scopeFanqie.overlaps(other) || other.overlaps(scopeFanqie) {
			t.Fatalf("scopeFanqie must not overlap video scope %v", other)
		}
	}
	for _, other := range []keyScope{scopeFanqie, scopeWindow, scopeGlobal} {
		if !scopeFanqie.overlaps(other) || !other.overlaps(scopeFanqie) {
			t.Fatalf("scopeFanqie must overlap scope %v", other)
		}
	}

	// No default Fanqie shortcut collides with any overlapping scope.
	d := resolveKeys(nil)
	for _, id := range fqKeyActionIDs {
		if len(d[id].combos) == 0 {
			t.Fatalf("action %s lost its default binding", keyActions[id].id)
		}
		for _, k := range d[id].combos {
			if owners := keyOwners(&d, id, actNone, k); len(owners) > 0 {
				t.Fatalf("default %s (%v) conflicts with %v", keyActions[id].id, k, owners)
			}
			if what, reserved := reservedKey(k); reserved {
				t.Fatalf("default %s (%v) hits reserved key %q", keyActions[id].id, k, what)
			}
		}
	}

	// Custom player key does NOT clear Fanqie default, while custom window key DOES.
	b := resolveKeys(map[string]string{
		"clear":     "G", // scopePlayer -> must not clear fq_toc (G)
		"cycleMode": "B", // scopeWindow -> must yield fq_bookmark (B)
	})
	if b[actFQTOC].name != "G" {
		t.Fatalf("fq_toc = %q, want G (player scope must not clash)", b[actFQTOC].name)
	}
	if len(b[actFQBookmark].combos) != 0 {
		t.Fatalf("fq_bookmark = %q, want cleared when cycleMode uses B", b[actFQBookmark].name)
	}
}

func TestFQReaderShortcutsRebindingSettingsAndSidePaneGuard(t *testing.T) {
	t.Parallel()
	const bookID = "7400000000000000010"
	const ch1ID = "7400000000000000101"
	const ch2ID = "7400000000000000102"
	paras1 := makeFQParagraphs(12, "第一章")
	paras2 := makeFQParagraphs(12, "第二章")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/reader/" + ch1ID:
			fmt.Fprint(w, fqReaderHTMLChapter(bookID, ch1ID, "长夜行", "墨客", "第一章 夜风", "", ch2ID, paras1, nil))
		case "/reader/" + ch2ID:
			fmt.Fprint(w, fqReaderHTMLChapter(bookID, ch2ID, "长夜行", "墨客", "第二章 晨光", ch1ID, "", paras2, nil))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a, tt := newFQTestApp(t, srv)
	defer a.fqTTSStop()
	a.settingsFile = filepath.Join(t.TempDir(), "settings.json")
	sysProv := &stubTTSProvider{id: tts.ProviderSystem, voices: []tts.Voice{{ID: "tingting", Name: "婷婷"}}}
	installStubTTS(a, sysProv, nil)

	tt.SetSize(960, 640)
	a.switchMode(modeFanqie)
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch1ID, 1)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil && a.fq.reader.itemID == ch1ID }, "ch1 load")
	tt.Frame()

	// Default shortcuts: G toggles TOC open and closed.
	tt.Key(0, ui.KeyG)
	tt.Frame()
	if !a.fq.reader.tocOpen {
		t.Fatal("default G did not open TOC")
	}
	tt.Key(0, ui.KeyG)
	tt.Frame()
	if a.fq.reader.tocOpen {
		t.Fatal("second G did not close TOC")
	}

	// Default Cmd+F opens find bar; Escape closes it.
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if !a.fq.reader.searchOpen {
		t.Fatal("default Cmd+F did not open search")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.fq.reader.searchOpen {
		t.Fatal("Escape did not close search")
	}
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyG)
	tt.Frame()
	if !a.fq.reader.tocOpen {
		t.Fatal("G did not open TOC right after closing search in modeFanqie")
	}
	tt.Key(0, ui.KeyG)
	tt.Frame()

	// Side-pane guard: when Fanqie is in side pane and NOT zoomed, reader shortcuts must NOT fire.
	a.mode = modeDouyin
	a.split.on = true
	a.split.side = modeFanqie
	a.split.zoomed = false
	tt.Frame()

	tt.Key(0, ui.KeyG)
	tt.Key(0, ui.KeyB)
	tt.Key(0, ui.KeyR)
	tt.Key(0, ui.KeyBracketRight)
	tt.Frame()
	if a.fq.reader.tocOpen || len(a.fq.svc.ListBookmarks(fq.BuiltinSourceID, bookID)) != 0 || a.fq.tts.state.Active || a.fq.reader.itemID != ch1ID {
		t.Fatalf("side-pane reader stole keys: toc=%v bm=%d tts=%v item=%s",
			a.fq.reader.tocOpen, len(a.fq.svc.ListBookmarks(fq.BuiltinSourceID, bookID)), a.fq.tts.state.Active, a.fq.reader.itemID)
	}

	// Zoomed side pane owns the window and accepts reader shortcuts.
	a.split.zoomed = true
	tt.Frame()
	tt.Key(0, ui.KeyG)
	tt.Frame()
	if !a.fq.reader.tocOpen {
		t.Fatalf("zoomed side pane should accept G for TOC (modalBlocked=%v login=%v beside=%v zoomed=%v top=%v texts=%q)",
			a.fqReaderModalBlocked(), a.loginOpen, a.fqBeside(), a.split.zoomed, a.fq.top(), tt.Texts())
	}
	tt.Key(0, ui.KeyG)
	tt.Frame()
	a.split.on = false
	a.split.zoomed = false
	a.mode = modeFanqie
	tt.Frame()

	// Custom rebinding for prev/next chapter, TOC, bookmark, and TTS toggle.
	a.bindKey(actFQPrevChapter, 0, keyCombo{0, ui.KeyComma})
	a.bindKey(actFQNextChapter, 0, keyCombo{0, ui.KeyPeriod})
	a.bindKey(actFQTOC, 0, keyCombo{0, ui.KeyO})
	a.bindKey(actFQBookmark, 0, keyCombo{0, ui.KeyK})
	a.bindKey(actFQTTSToggle, 0, keyCombo{0, ui.KeyP})
	tt.Frame()

	// Old defaults no longer fire.
	tt.Key(0, ui.KeyG)
	tt.Key(0, ui.KeyB)
	tt.Frame()
	if a.fq.reader.tocOpen || len(a.fq.svc.ListBookmarks(fq.BuiltinSourceID, bookID)) != 0 {
		t.Fatal("old default keys still fired after rebinding")
	}

	// Rebound TOC (O).
	tt.Key(0, ui.KeyO)
	tt.Frame()
	if !a.fq.reader.tocOpen {
		t.Fatal("rebound O did not open TOC")
	}
	tt.Key(0, ui.KeyO)
	tt.Frame()
	if a.fq.reader.tocOpen {
		t.Fatal("rebound O did not close TOC")
	}

	// Rebound quick bookmark (K) adds and removes.
	tt.Key(0, ui.KeyK)
	tt.Frame()
	if n := len(a.fq.svc.ListBookmarks(fq.BuiltinSourceID, bookID)); n != 1 {
		t.Fatalf("rebound K add bookmark count = %d, want 1", n)
	}
	tt.Key(0, ui.KeyK)
	tt.Frame()
	if n := len(a.fq.svc.ListBookmarks(fq.BuiltinSourceID, bookID)); n != 0 {
		t.Fatalf("rebound K remove bookmark count = %d, want 0", n)
	}

	// Rebound TTS toggle (P) starts TTS engine.
	tt.Key(0, ui.KeyP)
	tt.Frame()
	waitFQ(t, a, tt, func() bool { return a.fq.tts.state.Active }, "TTS start via rebound P")
	a.fqTTSStop()
	tt.Frame()

	// Rebound next chapter (.) and prev chapter (,).
	tt.Key(0, ui.KeyPeriod)
	tt.Frame()
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil && a.fq.reader.itemID == ch2ID }, "next chapter via rebound .")
	tt.Key(0, ui.KeyComma)
	tt.Frame()
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil && a.fq.reader.itemID == ch1ID }, "prev chapter via rebound ,")

	// Settings persistence round-trips custom Fanqie bindings.
	flushTestSettings(t, a)
	next := &app{}
	next.loadSettings(a.settingsFile)
	if next.bound(actFQNextChapter).name != "." || next.bound(actFQTOC).name != "O" || next.bound(actFQTTSToggle).name != "P" {
		t.Fatalf("reloaded bindings mismatch: %v", next.keyOverrides)
	}

	// Settings UI lists the 番茄小说阅读 group and reset restores defaults.
	a.openSettings(settingsKeys)
	tt.Frame()
	if !tt.HasText("番茄小说阅读") {
		t.Fatalf("expected 番茄小说阅读 group in 设置 → 快捷键; texts=%q", tt.Texts())
	}
	a.resetKeys()
	if a.bound(actFQNextChapter).name != "]" || a.bound(actFQTOC).name != "G" || a.bound(actFQTTSToggle).name != "R" {
		t.Fatalf("resetKeys did not restore defaults: next=%q toc=%q tts=%q",
			a.bound(actFQNextChapter).name, a.bound(actFQTOC).name, a.bound(actFQTTSToggle).name)
	}
}
