package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"douyin/internal/fq"
	"douyin/internal/plugin"
)

// Reading in 无痕模式 adds nothing to 阅读历史, which is hidden meanwhile and
// back unchanged after, while the book open still follows the reader (#1151).
func TestIncognitoReadingKeepsNoRecord(t *testing.T) {
	t.Parallel()
	const book, ch1, ch2 = "7300000000000001151", "7300000000000011511", "7300000000000011512"
	paras := makeFQParagraphs(40, "无痕")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/reader/" + ch1:
			fmt.Fprint(w, fqReaderHTMLChapter(book, ch1, "旧书", "作者", "第一章", "", ch2, paras, map[string]any{"order": 1}))
		case "/reader/" + ch2:
			fmt.Fprint(w, fqReaderHTMLChapter(book, ch2, "旧书", "作者", "第二章", ch1, "", paras, map[string]any{"order": 2}))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	a, tt := newFQTestApp(t, srv)
	tt.SetSize(960, 640)
	a.openHubLog()
	a.switchMode(modeFanqie)
	f := a.ensureFQ()
	if _, err := f.svc.SetProgress(fq.ShelfItem{BookID: book, Title: "旧书", LastItemID: ch1, LastTitle: "第一章", LastOrder: 1,
		ParagraphIndex: 20, LastReadAt: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	f.reloadLocal()
	record := f.svc.ListRecent(0)

	a.incognito = true
	a.applyIncognito()
	a.fqSelectRoot(fqRootRecent)
	tt.Frame()
	if tt.HasText("旧书") || !tt.HasText("无痕模式已开启") {
		t.Fatalf("阅读历史 in 无痕模式: %q", tt.Texts())
	}

	open := func(item string, order int) int {
		t.Helper()
		a.fqOpenChapter(fq.BuiltinSourceID, book, item, order)
		waitFQ(t, a, tt, func() bool {
			return f.reader.itemID == item && f.reader.chapter != nil && f.reader.pendingPara < 0 && f.reader.pendingRestoreRatio < 0
		}, item)
		tt.Frame()
		return f.reader.currentParagraphIndex()
	}
	if got := open(ch1, 1); got < 15 || got > 25 {
		t.Fatalf("the book opens at paragraph %d, want near 20 where it was left", got)
	}
	open(ch2, 2)
	if got := open(ch1, 1); got > 3 {
		t.Fatalf("turning back a chapter went to paragraph %d, the place left before 无痕模式", got)
	}
	f.reader.jumpToParagraph(10, false, false)
	tt.Frame()
	f.reader.dirtyProgress = true
	a.fqReaderCheckpoint()
	open(ch2, 2)
	f.reader.jumpToParagraph(12, false, false)
	tt.Frame()
	f.reader.dirtyProgress = true
	a.fqPop()
	a.fqStartOrResume(newFQDetailState(fq.BookSummary{SourceID: fq.BuiltinSourceID, BookID: book}))
	waitFQ(t, a, tt, func() bool { return f.reader.chapter != nil && f.reader.pendingPara < 0 }, "reopened")
	if got := f.reader.currentParagraphIndex(); f.reader.itemID != ch2 || got < 8 || got > 16 {
		t.Fatalf("reopened in the same session at %s paragraph %d, want ch2 near 12", f.reader.itemID, got)
	}

	a.incognito = false
	a.applyIncognito()
	a.fqReaderCheckpoint() // leaving the reader records nothing read before
	f.reloadLocal()
	if got := f.svc.ListRecent(0); !reflect.DeepEqual(got, record) {
		t.Fatalf("the record after 无痕模式 = %+v\nwant it as it was: %+v", got, record)
	}
	if got := a.hub.Recent(0); len(got) != 0 {
		t.Fatalf("观看记录 after 无痕模式 = %+v", got)
	}
	open(ch1, 1)
	f.reader.jumpToParagraph(30, false, false)
	tt.Frame()
	f.reader.dirtyProgress = true
	a.fqReaderCheckpoint()
	if got := f.svc.ListRecent(0); len(got) != 1 || got[0].ParagraphIndex < 25 {
		t.Fatalf("reading is not recorded again after 无痕模式: %+v", got)
	}
	a.fqPop()
	a.fqSelectRoot(fqRootRecent)
	tt.Frame()
	if !tt.HasText("旧书") {
		t.Fatalf("阅读历史 is not back: %q", tt.Texts())
	}
}

// A reader plugin's book (MyWXRead) keeps to 无痕模式 too: neither its own
// 继续阅读 nor the site hears of the reading.
func TestIncognitoReaderPluginKeepsNoRecord(t *testing.T) {
	t.Parallel()
	fake := &fakeBookPlugin{}
	env, p := newBookPluginEnv(t, fake)
	a := env.a
	a.openHubLog()
	p.hist.Put(plugin.HistoryEntry{VariantID: "b0", Title: "先前读的", EpisodeTitle: "第一章"})
	env.tt.Frame()
	if !env.tt.HasText("先前读的") {
		t.Fatalf("继续阅读: %q", env.tt.Texts())
	}
	a.incognito = true
	a.applyIncognito()
	env.tt.Frame()
	if env.tt.HasText("先前读的") {
		t.Fatalf("继续阅读 shows in 无痕模式: %q", env.tt.Texts())
	}

	a.pluginOpenCardFor(p, plugin.CatalogCard{ID: "b1", Title: "一本书"})
	f := a.fq
	env.wait(t, "the book", func() bool { return a.fqHosted() && f.reader.chapter != nil && f.reader.pendingPara < 0 })
	f.reader.jumpToParagraph(5, false, false)
	env.tt.Frame()
	a.switchMode(modeFanqie) // another mode and back finds the book where it was
	a.switchMode(pluginMode("weread"))
	env.wait(t, "the book again", func() bool { return a.fqHosted() && f.reader.chapter != nil && f.reader.pendingPara < 0 })
	a.incognito = false
	a.applyIncognito()
	a.pluginEscape()
	env.wait(t, "home", func() bool { return p.top() == nil })
	time.Sleep(50 * time.Millisecond) // an upload runs on its own
	fake.mu.Lock()
	saved := len(fake.saved)
	fake.mu.Unlock()
	if saved != 0 {
		t.Fatalf("the site heard of %d places read in 无痕模式", saved)
	}
	if e, ok := p.hist.Get("b1"); ok {
		t.Fatalf("继续阅读 has the book read in 无痕模式: %+v", e)
	}
	if got := f.svc.ListReadOf("plugin-weread"); len(got) != 0 {
		t.Fatalf("records of the book read in 无痕模式: %+v", got)
	}
	env.tt.Frame()
	if !env.tt.HasText("先前读的") {
		t.Fatalf("继续阅读 is not back: %q", env.tt.Texts())
	}
}
