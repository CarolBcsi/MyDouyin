// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/fq"
)

func TestFQShelfSyncAutoSyncAndCooldown(t *testing.T) {
	t.Parallel()
	var infoCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("x-tt-agw-login", "1")
		switch r.URL.Path {
		case "/reading/bookapi/bookshelf/info/v:version/":
			n := infoCalls.Add(1)
			if n == 1 {
				_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{"book_shelf_info":[{"book_id":"7143038691944959011","book_type":0,"add_shelf_time":1796697462}]}}`)
				return
			}
			_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{"book_shelf_info":[{"book_id":"7143038691944959011","book_type":0,"add_shelf_time":1796697462},{"book_id":"7475670062314032152","book_type":0,"add_shelf_time":1796697500}]}}`)
		case "/api/bookshelf/multidetail":
			_, _ = io.WriteString(w, `{"code":0,"message":"success","data":{"detail_list":[{"book_id":"7143038691944959011","book_name":"十日终焉","serial_count":"1496"},{"book_id":"7475670062314032152","book_name":"三体I","serial_count":"42"}]}}`)
		case "/api/book/simple/info":
			_, _ = io.WriteString(w, `{"code":0,"message":"success","data":{"bookList":[{"book_id":"7143038691944959011","book_name":"十日终焉","book_type":"0"},{"book_id":"7475670062314032152","book_name":"三体I","book_type":"0"}]}}`)
		case "/reading/bookapi/read_history/list/v:version/":
			_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{"data_list":[],"has_more":false}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	clock := time.Date(2026, 12, 8, 9, 35, 0, 0, time.Local)
	a, tt := newFQTestApp(t, srv)
	f := a.ensureFQ()
	f.shelfSync.now = func() time.Time { return clock }
	if _, err := f.svc.SetAuthCookieString("sessionid=sess-ok"); err != nil {
		t.Fatal(err)
	}
	f.reloadLocal()

	a.switchMode(modeFanqie)
	tt.Frame()
	waitFQ(t, a, tt, func() bool { return !a.fq.shelfSync.syncing && !a.fq.shelfSync.lastSyncAt.IsZero() }, "initial cloud shelf sync")

	if infoCalls.Load() != 1 {
		t.Fatalf("expected 1 auto-sync call, got %d", infoCalls.Load())
	}
	if !tt.HasText("十日终焉") || !tt.HasText("同步") || !tt.HasText("上次同步：09:35") {
		t.Fatalf("missing synced book or header status; texts=%q", tt.Texts())
	}

	// Repeated frames and tab switch inside 60s cooldown must not re-sync.
	tt.Frame()
	clock = clock.Add(30 * time.Second)
	a.fqSelectRoot(fqRootRecent)
	tt.Frame()
	a.fqSelectRoot(fqRootShelf)
	tt.Frame()
	if infoCalls.Load() != 1 {
		t.Fatalf("cooldown violated: infoCalls=%d, want 1", infoCalls.Load())
	}

	// Manual sync button bypasses cooldown immediately.
	clock = time.Date(2026, 12, 8, 9, 35, 45, 0, time.Local)
	if err := tt.Click("同步"); err != nil {
		t.Fatalf("click 同步: %v", err)
	}
	waitFQ(t, a, tt, func() bool { return !a.fq.shelfSync.syncing && infoCalls.Load() == 2 }, "manual cloud shelf sync")
	if !tt.HasText("三体I") {
		t.Fatalf("expected 三体I after manual sync; texts=%q", tt.Texts())
	}

	// Advancing past 60s cooldown and re-entering shelf auto-syncs again.
	clock = clock.Add(61 * time.Second)
	a.fqSelectRoot(fqRootRecent)
	tt.Frame()
	a.fqSelectRoot(fqRootShelf)
	tt.Frame()
	waitFQ(t, a, tt, func() bool { return !a.fq.shelfSync.syncing && infoCalls.Load() == 3 }, "post-cooldown auto sync")
	if !tt.HasText("上次同步：09:36") {
		t.Fatalf("expected updated sync time 09:36; texts=%q", tt.Texts())
	}

	// Logging out removes misleading sync controls and timestamp.
	if err := f.svc.ClearAuth(); err != nil {
		t.Fatal(err)
	}
	f.reloadLocal()
	tt.Frame()
	if tt.HasText("同步") || strings.Contains(strings.Join(tt.Texts(), "\n"), "上次同步：") {
		t.Fatalf("sync controls must be hidden when logged out; texts=%q", tt.Texts())
	}
}

func TestFQShelfSyncFailureShowsBannerAndKeepsLocal(t *testing.T) {
	t.Parallel()
	var mode atomic.Int32 // 0=HTTP 500, 1=code 101119 expired, 2=ok
	var infoCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/reading/bookapi/bookshelf/info/v:version/":
			infoCalls.Add(1)
			switch mode.Load() {
			case 0:
				w.WriteHeader(http.StatusInternalServerError)
			case 1:
				w.Header().Set("x-tt-agw-login", "0")
				_, _ = io.WriteString(w, `{"code":101119,"message":"BOOKSHELF_GET_ERROR","data":null}`)
			default:
				w.Header().Set("x-tt-agw-login", "1")
				_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{"book_shelf_info":[{"book_id":"7143038691944959011","book_type":0}]}}`)
			}
		case "/api/bookshelf/multidetail":
			_, _ = io.WriteString(w, `{"code":0,"message":"success","data":{"detail_list":[{"book_id":"7143038691944959011","book_name":"十日终焉"}]}}`)
		case "/api/book/simple/info":
			_, _ = io.WriteString(w, `{"code":0,"message":"success","data":{"bookList":[{"book_id":"7143038691944959011","book_name":"十日终焉","book_type":"0"}]}}`)
		case "/reading/bookapi/read_history/list/v:version/":
			_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{"data_list":[],"has_more":false}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a, tt := newFQTestApp(t, srv)
	f := a.ensureFQ()
	if _, err := f.svc.AddToShelf(fq.ShelfItem{BookID: "7143038691944959011", SourceID: fq.BuiltinSourceID, Title: "本地缓存书"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetAuthCookieString("sessionid=sess-1"); err != nil {
		t.Fatal(err)
	}
	f.reloadLocal()

	a.switchMode(modeFanqie)
	tt.Frame()
	waitFQ(t, a, tt, func() bool { return !a.fq.shelfSync.syncing && a.fq.shelfSync.err != "" }, "failed cloud sync")

	joined := strings.Join(tt.Texts(), "\n")
	if !strings.Contains(joined, "云书架同步失败：") || !tt.HasText("重试") {
		t.Fatalf("missing explicit sync failure banner / retry button; texts=%q", tt.Texts())
	}
	if !tt.HasText("本地缓存书") {
		t.Fatalf("failed sync wiped local shelf item; texts=%q", tt.Texts())
	}
	if strings.Contains(joined, "上次同步：") {
		t.Fatalf("must not claim synced after failure; texts=%q", tt.Texts())
	}

	// Extra frames must not spin-loop auto-retry while error banner is displayed.
	callsAfterFail := infoCalls.Load()
	tt.Frame()
	tt.Frame()
	if infoCalls.Load() != callsAfterFail {
		t.Fatalf("passive frames triggered retry loop: %d -> %d", callsAfterFail, infoCalls.Load())
	}

	// Retry hitting 101119 -> marks expired and displays quick 重新登录 button.
	mode.Store(1)
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("click 重试: %v", err)
	}
	waitFQ(t, a, tt, func() bool { return !a.fq.shelfSync.syncing && a.fq.shelfSync.errExpired }, "expired cloud sync")
	if !a.fq.authStatus.Expired {
		t.Fatalf("expected authStatus.Expired=true, got %+v", a.fq.authStatus)
	}
	if !tt.HasText("本地缓存书") || !tt.HasText("云书架同步失败：登录态已过期，请重新登录") || !tt.HasText("重新登录") {
		t.Fatalf("missing expired banner / login button or local shelf wiped; texts=%q", tt.Texts())
	}
	if err := tt.Click("重新登录"); err != nil {
		t.Fatalf("click 重新登录: %v", err)
	}
	tt.Frame()
	if !a.fq.authUI.authOpen {
		t.Fatal("expected auth dialog to open from expired sync banner")
	}
	a.fqCloseDialogs()

	// Re-authenticating clears expired banner and triggers fresh sync automatically.
	mode.Store(2)
	if _, err := f.svc.SetAuthCookieString("sessionid=sess-2"); err != nil {
		t.Fatal(err)
	}
	f.reloadLocal()
	tt.Frame()
	waitFQ(t, a, tt, func() bool { return !a.fq.shelfSync.syncing && !a.fq.shelfSync.lastSyncAt.IsZero() }, "re-login auto sync")
	if a.fq.shelfSync.err != "" || !tt.HasText("十日终焉") {
		t.Fatalf("expected banner cleared and metadata refreshed; err=%q texts=%q", a.fq.shelfSync.err, tt.Texts())
	}
}

func TestFQShelfSyncBuiltinAddRemoveAndRollback(t *testing.T) {
	t.Parallel()
	var addMode, delMode atomic.Int32 // 0=ok, 1=error 100103, 2=unauth 101108
	var addCalls, delCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("x-tt-agw-login", "1")
		switch r.URL.Path {
		case "/reading/bookapi/bookshelf/info/v:version/":
			_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{"book_shelf_info":[]}}`)
		case "/reading/bookapi/read_history/list/v:version/":
			_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{"data_list":[],"has_more":false}}`)
		case "/reading/bookapi/bookshelf/add/v:version":
			addCalls.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			switch addMode.Load() {
			case 1:
				_, _ = io.WriteString(w, `{"code":100103,"message":"PARAM_INVALID","data":null}`)
			case 2:
				_, _ = io.WriteString(w, `{"code":101108,"message":"无用户信息","data":null}`)
			default:
				_, _ = io.WriteString(w, `{"identify_data":null,"code":0,"message":"SUCCESS","data":null}`)
			}
		case "/reading/bookapi/bookshelf/delete/v:version":
			delCalls.Add(1)
			switch delMode.Load() {
			case 1:
				_, _ = io.WriteString(w, `{"code":100103,"message":"DELETE_FAILED","data":null}`)
			case 2:
				_, _ = io.WriteString(w, `{"code":101108,"message":"无用户信息","data":null}`)
			default:
				_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":null}`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	clock := time.Date(2026, 12, 8, 11, 10, 0, 0, time.Local)
	a, tt := newFQTestApp(t, srv)
	f := a.ensureFQ()
	f.shelfSync.now = func() time.Time { return clock }
	if _, err := f.svc.SetAuthCookieString("sessionid=sess-ok"); err != nil {
		t.Fatal(err)
	}
	f.reloadLocal()
	// Mark initial sync done inside cooldown so only write requests run below.
	f.shelfSync.lastAuthKey = fqAuthSessionKey(f.authStatus)
	f.shelfSync.lastAttemptAt = clock

	book := fq.BookSummary{BookID: "7143038691944959011", SourceID: fq.BuiltinSourceID, Title: "十日终焉", Author: "杀虫队队员"}

	// Successful add updates lastSyncAt.
	a.fqToggleShelf(book, 1496)
	if it, ok := f.svc.GetShelfItem(fq.BuiltinSourceID, book.BookID); !ok || !it.InShelf {
		t.Fatal("expected optimistic local add")
	}
	waitFQ(t, a, tt, func() bool { return f.shelfSync.inFlightWrite == 0 }, "cloud add success")
	if addCalls.Load() != 1 || !f.shelfSync.lastSyncAt.Equal(clock) {
		t.Fatalf("addCalls=%d lastSyncAt=%v, want 1 and %v", addCalls.Load(), f.shelfSync.lastSyncAt, clock)
	}

	// Failed remove rolls back local InShelf=true (with reading progress intact) and sets error toast.
	if _, err := f.svc.SetProgress(fq.ShelfItem{BookID: book.BookID, SourceID: fq.BuiltinSourceID, LastItemID: "ch-9", LastOrder: 9, ParagraphIndex: 5, LastReadAt: clock}); err != nil {
		t.Fatal(err)
	}
	delMode.Store(1)
	a.fqRemoveFromShelf(fq.BuiltinSourceID, book.BookID)
	if it, _ := f.svc.GetShelfItem(fq.BuiltinSourceID, book.BookID); it.InShelf {
		t.Fatal("expected optimistic local remove")
	}
	waitFQ(t, a, tt, func() bool { return f.shelfSync.inFlightWrite == 0 }, "cloud remove rollback")
	if delCalls.Load() != 1 {
		t.Fatalf("delCalls=%d, want 1", delCalls.Load())
	}
	restored, ok := f.svc.GetShelfItem(fq.BuiltinSourceID, book.BookID)
	if !ok || !restored.InShelf || restored.Title != "十日终焉" || restored.LastItemID != "ch-9" || restored.ParagraphIndex != 5 {
		t.Fatalf("remove rollback lost item or progress: ok=%v %+v", ok, restored)
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "同步移出书架失败：") {
		t.Fatalf("expected explicit remove error toast in UI, texts=%q", tt.Texts())
	}

	// Successful remove updates lastSyncAt.
	clock = clock.Add(5 * time.Second)
	delMode.Store(0)
	a.fqRemoveFromShelf(fq.BuiltinSourceID, book.BookID)
	waitFQ(t, a, tt, func() bool { return f.shelfSync.inFlightWrite == 0 }, "cloud remove success")
	if it, ok := f.svc.GetShelfItem(fq.BuiltinSourceID, book.BookID); !ok || it.InShelf {
		t.Fatalf("expected history entry with InShelf=false after remove, got ok=%v %+v", ok, it)
	}
	if !f.shelfSync.lastSyncAt.Equal(clock) {
		t.Fatalf("lastSyncAt = %v, want %v", f.shelfSync.lastSyncAt, clock)
	}

	// Failed add on a previously read book rolls back InShelf=false while preserving reading history.
	addMode.Store(1)
	a.fqToggleShelf(book, 1496)
	waitFQ(t, a, tt, func() bool { return f.shelfSync.inFlightWrite == 0 }, "cloud add rollback (history)")
	afterAddFail, ok := f.svc.GetShelfItem(fq.BuiltinSourceID, book.BookID)
	if !ok || afterAddFail.InShelf || afterAddFail.LastItemID != "ch-9" {
		t.Fatalf("add rollback should preserve history with InShelf=false: ok=%v %+v", ok, afterAddFail)
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "同步加入书架失败：") {
		t.Fatalf("expected explicit add error toast in UI, texts=%q", tt.Texts())
	}

	// Expired session (code 101108) on unread add deletes rolled-back item, marks auth expired, shows re-login toast.
	unread := fq.BookSummary{BookID: "7475670062314032152", SourceID: fq.BuiltinSourceID, Title: "三体I"}
	addMode.Store(2)
	a.fqToggleShelf(unread, 42)
	waitFQ(t, a, tt, func() bool { return f.shelfSync.inFlightWrite == 0 }, "cloud add expired rollback")
	if _, ok := f.svc.GetShelfItem(fq.BuiltinSourceID, unread.BookID); ok {
		t.Fatal("expected unread book removed after expired add rollback")
	}
	if !f.authStatus.Expired || !f.shelfSync.errExpired {
		t.Fatalf("expected expired status refreshed: auth=%+v syncErrExpired=%v", f.authStatus, f.shelfSync.errExpired)
	}
	if !tt.HasText("同步加入书架失败：登录态已过期，请重新登录") {
		t.Fatalf("expected expired add error toast in UI, texts=%q", tt.Texts())
	}
}

func TestFQShelfSyncCustomSourceAndLoggedOutLocalOnly(t *testing.T) {
	t.Parallel()
	var cloudReqs atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cloudReqs.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	a, tt := newFQTestApp(t, srv)
	f := a.ensureFQ()

	// 1. Logged out: entering shelf and adding/removing built-in book make ZERO cloud requests.
	a.switchMode(modeFanqie)
	tt.Frame()
	if tt.HasText("同步") || strings.Contains(strings.Join(tt.Texts(), "\n"), "上次同步：") {
		t.Fatalf("logged-out shelf must not render sync controls; texts=%q", tt.Texts())
	}
	builtin := fq.BookSummary{BookID: "7143038691944959011", SourceID: fq.BuiltinSourceID, Title: "十日终焉"}
	a.fqToggleShelf(builtin, 100)
	if it, ok := f.svc.GetShelfItem(fq.BuiltinSourceID, builtin.BookID); !ok || !it.InShelf {
		t.Fatal("logged-out local add failed")
	}
	a.fqRemoveFromShelf(fq.BuiltinSourceID, builtin.BookID)
	if _, ok := f.svc.GetShelfItem(fq.BuiltinSourceID, builtin.BookID); ok {
		t.Fatal("logged-out local remove failed")
	}
	if f.shelfSync.inFlightWrite != 0 || cloudReqs.Load() != 0 {
		t.Fatalf("logged-out actions fired cloud requests: inFlight=%d reqs=%d", f.shelfSync.inFlightWrite, cloudReqs.Load())
	}

	// 2. Logged in: custom book source add/remove make ZERO cloud requests.
	if _, err := f.svc.SetAuthCookieString("sessionid=sess-ok"); err != nil {
		t.Fatal(err)
	}
	f.reloadLocal()
	custom := fq.BookSummary{BookID: "ext-book-1", SourceID: "demo-src", Title: "自定义小说"}
	a.fqToggleShelf(custom, 50)
	if it, ok := f.svc.GetShelfItem("demo-src", custom.BookID); !ok || !it.InShelf {
		t.Fatal("custom source local add failed")
	}
	a.fqRemoveFromShelf("demo-src", custom.BookID)
	if _, ok := f.svc.GetShelfItem("demo-src", custom.BookID); ok {
		t.Fatal("custom source local remove failed")
	}
	if f.shelfSync.inFlightWrite != 0 || cloudReqs.Load() != 0 {
		t.Fatalf("custom source actions fired cloud requests: inFlight=%d reqs=%d", f.shelfSync.inFlightWrite, cloudReqs.Load())
	}
}

func TestFQShelfSyncPartialHydrationRendersBooksAndWarning(t *testing.T) {
	t.Parallel()
	var multiCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("x-tt-agw-login", "1")
		switch r.URL.Path {
		case "/reading/bookapi/bookshelf/info/v:version/":
			rows := make([]string, 55)
			for i := 0; i < 55; i++ {
				rows[i] = fmt.Sprintf(`{"book_id":"%d","book_type":0,"add_shelf_time":1796697462}`, 7000000010+i)
			}
			_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{"book_shelf_info":[`+strings.Join(rows, ",")+`]}}`)
		case "/api/bookshelf/multidetail":
			if multiCalls.Add(1) == 1 {
				_, _ = io.WriteString(w, `{"code":0,"message":"success","data":{"detail_list":[{"book_id":"7000000010","book_name":"十日终焉","author":"杀虫队队员","thumb_url":"https://img.example.com/1.jpg"}]}}`)
				return
			}
			_, _ = io.WriteString(w, `{"code":5001,"message":"batch2 error","data":{}}`)
		case "/api/book/simple/info":
			_, _ = io.WriteString(w, `{"code":0,"message":"success","data":{"bookList":[]}}`)
		case "/reading/bookapi/read_history/list/v:version/":
			_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{"data_list":[],"has_more":false}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a, tt := newFQTestApp(t, srv)
	f := a.ensureFQ()
	if _, err := f.svc.SetAuthCookieString("sessionid=sess-ok"); err != nil {
		t.Fatal(err)
	}
	f.reloadLocal()

	a.switchMode(modeFanqie)
	tt.Frame()
	waitFQ(t, a, tt, func() bool { return !a.fq.shelfSync.syncing && !a.fq.shelfSync.lastSyncAt.IsZero() }, "partial hydration cloud shelf sync")

	if a.fq.shelfSync.err != "" {
		t.Fatalf("partial hydration should warn instead of failing sync: err=%q", a.fq.shelfSync.err)
	}
	if !strings.Contains(a.fq.shelfSync.warning, "multidetail:") {
		t.Fatalf("expected multidetail warning, got %q", a.fq.shelfSync.warning)
	}
	if got := len(f.svc.ListShelf()); got != 55 {
		t.Fatalf("ListShelf len = %d, want 55", got)
	}
	joined := strings.Join(tt.Texts(), "\n")
	if !tt.HasText("十日终焉") || !strings.Contains(joined, "云书架部分元数据加载失败：") {
		t.Fatalf("expected synced book and warning banner; texts=%q", tt.Texts())
	}
}
