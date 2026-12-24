// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/fq"
)

func TestFQProgressSyncShelfUnreadAdoptsCloudAndResumes(t *testing.T) {
	t.Parallel()
	const bookID = "7300000000000000001"
	const ch12ID = "7300000000000000112"
	clock := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)
	paras := makeFQParagraphs(40, "云端续读")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/reading/bookapi/bookshelf/info/v:version/":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("x-tt-agw-login", "1")
			_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{"book_shelf_info":[{"book_id":"`+bookID+`","book_type":0,"add_shelf_time":1796600000}]}}`)
		case "/api/bookshelf/multidetail":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"code":0,"message":"success","data":{"detail_list":[{"book_id":"`+bookID+`","book_name":"跨设备小说","serial_count":"100"}]}}`)
		case "/api/book/simple/info":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"code":0,"message":"success","data":{"bookList":[]}}`)
		case "/reading/bookapi/read_history/list/v:version/":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{"has_more":false,"data_list":[`+
				`{"book_id_str":"`+bookID+`","book_type":0,"item_id":"`+ch12ID+`","chapter_index":12,"chapter_name":"第十二章 启航","progress_rate":"0.50","para_index":15,"read_timestamp_ms":`+strconv.FormatInt(clock.Add(-5*time.Minute).UnixMilli(), 10)+`}`+
				`]}}`)
		case "/reader/" + ch12ID:
			fmt.Fprint(w, fqReaderHTMLChapter(bookID, ch12ID, "跨设备小说", "作者", "第十二章 启航", "", "", paras, map[string]any{"order": 12}))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a, tt := newFQTestApp(t, srv)
	tt.SetSize(960, 640)
	f := a.ensureFQ()
	f.shelfSync.now = func() time.Time { return clock }
	f.progressSync.now = func() time.Time { return clock }
	if _, err := f.svc.SetAuthCookieString("sessionid=sess-ok"); err != nil {
		t.Fatal(err)
	}
	f.reloadLocal()

	a.switchMode(modeFanqie)
	tt.Frame()
	waitFQ(t, a, tt, func() bool { return !a.fq.shelfSync.syncing && !a.fq.shelfSync.lastSyncAt.IsZero() }, "shelf sync with progress")

	if !tt.HasText("跨设备小说") || !tt.HasText("读到第 12 章") || !tt.HasText("继续阅读") {
		t.Fatalf("shelf card did not show synced chapter progress; texts=%q", tt.Texts())
	}
	if err := tt.Click("继续阅读"); err != nil {
		t.Fatalf("click 继续阅读: %v", err)
	}
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil && a.fq.reader.itemID == ch12ID }, "open cloud chapter 12")
	tt.Frame()
	tt.Frame()
	if a.fq.reader.order != 12 {
		t.Fatalf("reader order = %d, want 12", a.fq.reader.order)
	}
	if a.fq.progressSync.banner.visible {
		t.Fatalf("unread book already at cloud progress must not show redundant conflict banner")
	}
	gotRatio := a.fq.reader.currentScrollRatio()
	if math.Abs(gotRatio-0.50) > 0.08 {
		t.Fatalf("restored scroll ratio = %.3f, want ~0.50", gotRatio)
	}
}

func TestFQProgressSyncReaderConflictBannerJumpIgnoreAndAutoSync(t *testing.T) {
	t.Parallel()
	const bookID = "7300000000000000002"
	const ch3ID = "7300000000000000203"
	const ch10ID = "7300000000000000210"
	base := time.Date(2026, 12, 8, 16, 0, 0, 0, time.UTC)
	localTS := base.Add(-20 * time.Minute)
	cloudTS := base.Add(-2 * time.Minute)
	paras3 := makeFQParagraphs(35, "第三章")
	paras10 := makeFQParagraphs(45, "第十章")

	var mu sync.Mutex
	var uploadedItems []string
	var cloudTSAtomic atomic.Int64
	cloudTSAtomic.Store(cloudTS.UnixMilli())

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/reader/" + ch3ID:
			fmt.Fprint(w, fqReaderHTMLChapter(bookID, ch3ID, "冲突测试书", "作者", "第三章 旧进度", "", ch10ID, paras3, map[string]any{"order": 3}))
		case "/reader/" + ch10ID:
			fmt.Fprint(w, fqReaderHTMLChapter(bookID, ch10ID, "冲突测试书", "作者", "第十章 终局", ch3ID, "", paras10, map[string]any{"order": 10}))
		case "/reading/bookapi/read_history/list/v:version/":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("x-tt-agw-login", "1")
			_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{"has_more":false,"data_list":[`+
				`{"book_id_str":"`+bookID+`","book_type":0,"item_id":"`+ch10ID+`","chapter_index":10,"chapter_name":"第十章 终局","progress_rate":"0.60","para_index":18,"read_timestamp_ms":`+strconv.FormatInt(cloudTSAtomic.Load(), 10)+`}`+
				`]}}`)
		case "/reading/bookapi/read_history/update/v:version/":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if arr, ok := body["update_datas"].([]any); ok && len(arr) > 0 {
				if row, ok := arr[0].(map[string]any); ok {
					mu.Lock()
					uploadedItems = append(uploadedItems, fmt.Sprint(row["item_id"]))
					mu.Unlock()
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{"update_fail_datas":[]}}`)
		case "/reading/bookapi/read_progress/upload/v1/":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a, tt := newFQTestApp(t, srv)
	tt.SetSize(960, 640)
	f := a.ensureFQ()
	f.shelfSync.now = func() time.Time { return base }
	f.progressSync.now = func() time.Time { return base }
	if _, err := f.svc.SetAuthCookieString("sessionid=sess-ok"); err != nil {
		t.Fatal(err)
	}
	// Explicitly opt out of default auto-sync to exercise manual conflict banner UX.
	if err := f.svc.SetAutoSyncCloudProgress(false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.AddToShelf(fq.ShelfItem{BookID: bookID, SourceID: fq.BuiltinSourceID, Title: "冲突测试书"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetProgress(fq.ShelfItem{
		BookID:         bookID,
		SourceID:       fq.BuiltinSourceID,
		LastItemID:     ch3ID,
		LastTitle:      "第三章 旧进度",
		LastOrder:      3,
		ParagraphIndex: 2,
		ScrollOffset:   0.1,
		LastReadAt:     localTS,
		LocalReadAt:    localTS,
		CloudProgress: &fq.CloudProgress{
			BookID:         bookID,
			ItemID:         ch10ID,
			ChapterTitle:   "第十章 终局",
			ChapterOrder:   10,
			ProgressRate:   0.60,
			ParagraphIndex: 18,
			UpdatedAt:      cloudTS,
		},
	}); err != nil {
		t.Fatal(err)
	}
	f.reloadLocal()
	f.shelfSync.lastAuthKey = fqAuthSessionKey(f.authStatus)
	f.shelfSync.lastSyncAt = base
	f.shelfSync.lastAttemptAt = base

	a.switchMode(modeFanqie)
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch3ID, 3)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil && a.fq.reader.itemID == ch3ID }, "open local ch3")
	tt.Frame()

	// 1. Conflict banner must be shown with Jump and Ignore buttons.
	wantBanner := "检测到其他设备读到第 10 章（第十章 终局），是否跳转？"
	if !tt.HasText(wantBanner) || !tt.HasText("跳转") || !tt.HasText("忽略") {
		t.Fatalf("missing cloud progress conflict banner; texts=%q", tt.Texts())
	}

	// 2. Clicking 忽略 keeps local chapter and suppresses duplicate prompts for the same cloud timestamp.
	if err := tt.Click("忽略"); err != nil {
		t.Fatalf("click 忽略: %v", err)
	}
	tt.Frame()
	if tt.HasText(wantBanner) || a.fq.reader.itemID != ch3ID {
		t.Fatalf("ignore should dismiss banner and stay on ch3; itemID=%s", a.fq.reader.itemID)
	}
	a.fqPop()
	tt.Frame()
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch3ID, 3)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil }, "reopen ch3 after ignore")
	tt.Frame()
	if tt.HasText(wantBanner) {
		t.Fatal("dismissed cloud timestamp should not re-prompt in same session")
	}

	// 3. A newer cloud timestamp triggers the banner again; clicking 跳转 moves to ch10 at ~60% without uploading stale ch3.
	a.fqPop()
	tt.Frame()
	mu.Lock()
	uploadedItems = nil
	mu.Unlock()
	cloudTS2 := base.Add(1 * time.Minute)
	cloudTSAtomic.Store(cloudTS2.UnixMilli())
	if _, err := f.svc.SetProgress(fq.ShelfItem{
		BookID:         bookID,
		SourceID:       fq.BuiltinSourceID,
		LastItemID:     ch3ID,
		LastTitle:      "第三章 旧进度",
		LastOrder:      3,
		ParagraphIndex: 2,
		ScrollOffset:   0.1,
		LastReadAt:     localTS,
		LocalReadAt:    localTS,
		CloudProgress: &fq.CloudProgress{
			BookID:         bookID,
			ItemID:         ch10ID,
			ChapterTitle:   "第十章 终局",
			ChapterOrder:   10,
			ProgressRate:   0.60,
			ParagraphIndex: 18,
			UpdatedAt:      cloudTS2,
		},
	}); err != nil {
		t.Fatal(err)
	}
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch3ID, 3)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil && a.fq.reader.itemID == ch3ID }, "reopen ch3 with newer cloud")
	tt.Frame()
	if !tt.HasText(wantBanner) {
		t.Fatalf("newer cloud progress did not re-prompt; texts=%q", tt.Texts())
	}
	if err := tt.Click("跳转"); err != nil {
		t.Fatalf("click 跳转: %v", err)
	}
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil && a.fq.reader.itemID == ch10ID }, "jump to ch10")
	tt.Frame()
	tt.Frame()

	if a.fq.reader.order != 10 {
		t.Fatalf("reader order after jump = %d, want 10", a.fq.reader.order)
	}
	if gotRatio := a.fq.reader.currentScrollRatio(); math.Abs(gotRatio-0.60) > 0.08 {
		t.Fatalf("scroll ratio after jump = %.3f, want ~0.60", gotRatio)
	}
	mu.Lock()
	for _, id := range uploadedItems {
		if id == ch3ID {
			mu.Unlock()
			t.Fatalf("jumping to cloud ch10 must not upload stale local ch3: %v", uploadedItems)
		}
	}
	mu.Unlock()

	// 4. Local newer than cloud must NOT show conflict banner.
	a.fqPop()
	tt.Frame()
	if _, err := f.svc.SetProgress(fq.ShelfItem{
		BookID:      bookID,
		SourceID:    fq.BuiltinSourceID,
		LastItemID:  ch3ID,
		LastOrder:   3,
		LastReadAt:  cloudTS2.Add(10 * time.Minute),
		LocalReadAt: cloudTS2.Add(10 * time.Minute),
		CloudProgress: &fq.CloudProgress{
			BookID:       bookID,
			ItemID:       ch10ID,
			ChapterOrder: 10,
			UpdatedAt:    cloudTS2,
		},
	}); err != nil {
		t.Fatal(err)
	}
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch3ID, 3)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil && a.fq.reader.itemID == ch3ID }, "open local newer ch3")
	tt.Frame()
	if a.fq.progressSync.banner.visible {
		t.Fatal("banner must not show when local progress is newer than cloud")
	}

	// 5. Enabling AutoSyncCloudProgress in typography popover auto-jumps silently with toast.
	if err := tt.Click("排版"); err != nil {
		t.Fatalf("click 排版: %v", err)
	}
	tt.Frame()
	if !tt.HasText("自动对齐云端进度") {
		t.Fatalf("auto-sync toggle missing from typography popover; texts=%q", tt.Texts())
	}
	if err := tt.Click("开关自动对齐云端进度"); err != nil {
		t.Fatalf("toggle auto-sync: %v", err)
	}
	tt.Frame()
	if !f.svc.AutoSyncCloudProgress() {
		t.Fatal("AutoSyncCloudProgress was not enabled by toggle")
	}
	a.fqPop()
	tt.Frame()
	cloudTS3 := cloudTS2.Add(30 * time.Minute)
	if _, err := f.svc.SetProgress(fq.ShelfItem{
		BookID:      bookID,
		SourceID:    fq.BuiltinSourceID,
		LastItemID:  ch3ID,
		LastOrder:   3,
		LastReadAt:  localTS,
		LocalReadAt: localTS,
		CloudProgress: &fq.CloudProgress{
			BookID:         bookID,
			ItemID:         ch10ID,
			ChapterTitle:   "第十章 终局",
			ChapterOrder:   10,
			ProgressRate:   0.60,
			ParagraphIndex: 18,
			UpdatedAt:      cloudTS3,
		},
	}); err != nil {
		t.Fatal(err)
	}
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch3ID, 3)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil && a.fq.reader.itemID == ch10ID }, "auto-jump to ch10")
	tt.Frame()
	if a.fq.progressSync.banner.visible {
		t.Fatal("auto-sync mode should jump silently without leaving banner open")
	}
	if !tt.HasText("已自动续读至第 10 章") {
		t.Fatalf("expected auto-jump toast in UI, texts=%q", tt.Texts())
	}
	if gotRatio := a.fq.reader.currentScrollRatio(); math.Abs(gotRatio-0.60) > 0.08 {
		t.Fatalf("auto-jump scroll ratio = %.3f, want ~0.60", gotRatio)
	}
}

func TestFQProgressSyncIncrementalUploadDedupCooldownAndClose(t *testing.T) {
	t.Parallel()
	const bookID = "7300000000000000003"
	const ch1ID = "7300000000000000301"
	const ch2ID = "7300000000000000302"
	const ch3ID = "7300000000000000303"
	clock := time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
	paras := makeFQParagraphs(40, "上报测试")

	var mu sync.Mutex
	var historyItems []string
	uploadCh := make(chan string, 16)
	var uploadMode atomic.Int32 // 0=ok, 1=code 100 ban

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/reader/" + ch1ID:
			fmt.Fprint(w, fqReaderHTMLChapter(bookID, ch1ID, "上报书", "作者", "第一章", "", ch2ID, paras, map[string]any{"order": 1}))
		case "/reader/" + ch2ID:
			fmt.Fprint(w, fqReaderHTMLChapter(bookID, ch2ID, "上报书", "作者", "第二章", ch1ID, ch3ID, paras, map[string]any{"order": 2}))
		case "/reader/" + ch3ID:
			fmt.Fprint(w, fqReaderHTMLChapter(bookID, ch3ID, "上报书", "作者", "第三章", ch2ID, "", paras, map[string]any{"order": 3}))
		case "/reading/bookapi/read_history/list/v:version/":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{"has_more":false,"data_list":[]}}`)
		case "/reading/bookapi/read_history/update/v:version/":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			itemID := ""
			if arr, ok := body["update_datas"].([]any); ok && len(arr) > 0 {
				if row, ok := arr[0].(map[string]any); ok {
					itemID = fmt.Sprint(row["item_id"])
					mu.Lock()
					historyItems = append(historyItems, itemID)
					mu.Unlock()
				}
			}
			w.Header().Set("Content-Type", "application/json")
			if uploadMode.Load() == 1 {
				_, _ = io.WriteString(w, `{"code":100,"message":"rate limited","data":{"min_ban_time":60}}`)
				select {
				case uploadCh <- itemID:
				default:
				}
				return
			}
			_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{"update_fail_datas":[]}}`)
			select {
			case uploadCh <- itemID:
			default:
			}
		case "/reading/bookapi/read_progress/upload/v1/":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a, tt := newFQTestApp(t, srv)
	tt.SetSize(960, 640)
	f := a.ensureFQ()
	f.shelfSync.now = func() time.Time { return clock }
	f.progressSync.now = func() time.Time { return clock }
	if _, err := f.svc.SetAuthCookieString("sessionid=sess-ok"); err != nil {
		t.Fatal(err)
	}
	f.reloadLocal()
	f.shelfSync.lastAuthKey = fqAuthSessionKey(f.authStatus)
	f.shelfSync.lastSyncAt = clock
	f.shelfSync.lastAttemptAt = clock

	countUploads := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(historyItems)
	}
	lastUploaded := func() string {
		mu.Lock()
		defer mu.Unlock()
		if len(historyItems) == 0 {
			return ""
		}
		return historyItems[len(historyItems)-1]
	}

	waitUpload := func(wantItem string) {
		t.Helper()
		select {
		case got := <-uploadCh:
			if got != wantItem {
				t.Fatalf("uploaded item = %q, want %q", got, wantItem)
			}
		case <-time.After(giveUp):
			t.Fatalf("timed out waiting for upload of %q", wantItem)
		}
		// Drain any posted callback (e.g. cooldown rollback).
		for {
			select {
			case fn := <-a.posted:
				fn()
			default:
				tt.Frame()
				return
			}
		}
	}

	a.switchMode(modeFanqie)
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch1ID, 1)
	waitFQ(t, a, tt, func() bool {
		return a.fq.reader.chapter != nil && a.fq.reader.itemID == ch1ID && !a.fq.progressSync.fetching
	}, "open ch1")
	tt.Frame()

	// 1. Leaving reader (fqPop) uploads ch1 progress; repeated checkpoint at same spot deduplicates.
	a.fqPop()
	waitUpload(ch1ID)
	a.fqReaderCheckpoint()
	tt.Frame()
	if countUploads() != 1 {
		t.Fatalf("duplicate checkpoint leaked upload: count=%d", countUploads())
	}

	// 2. Switching chapter from ch1 -> ch2 uploads ch2 immediately.
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch1ID, 1)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil && a.fq.reader.itemID == ch1ID }, "reopen ch1")
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch2ID, 2)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil && a.fq.reader.itemID == ch2ID }, "switch to ch2")
	waitUpload(ch2ID)
	if countUploads() != 2 || lastUploaded() != ch2ID {
		t.Fatalf("count=%d lastUploaded=%q, want 2 and %q", countUploads(), lastUploaded(), ch2ID)
	}

	// 2b. Scrolling and pausing for 25s triggers idle checkpoint upload.
	tt.Frame()
	a.fq.reader.scroll.Y = a.fq.reader.scroll.MaxY * 0.45
	tt.Frame()
	tt.Advance(26 * time.Second)
	tt.Frame()
	waitUpload(ch2ID)
	if countUploads() != 3 {
		t.Fatalf("idle checkpoint count = %d, want 3", countUploads())
	}

	// 3. Code 100 triggers cooldown: next upload attempt inside cooldown does not hit server.
	uploadMode.Store(1)
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch3ID, 3)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil && a.fq.reader.itemID == ch3ID }, "switch to ch3")
	waitUpload(ch3ID)
	// Let rollback callback finish posting before triggering fqPop.
	time.Sleep(20 * time.Millisecond)
	for len(a.posted) > 0 {
		(<-a.posted)()
	}
	a.fqPop()
	tt.Frame()
	time.Sleep(30 * time.Millisecond)
	if countUploads() != 4 {
		t.Fatalf("cooldown violated on fqPop: count=%d, want 4", countUploads())
	}

	// 4. Closing app (fqClose) flushes pending progress before tearing down Service.
	uploadMode.Store(0)
	a2, tt2 := newFQTestApp(t, srv)
	tt2.SetSize(960, 640)
	f2 := a2.ensureFQ()
	f2.shelfSync.now = func() time.Time { return clock }
	f2.progressSync.now = func() time.Time { return clock }
	if _, err := f2.svc.SetAuthCookieString("sessionid=sess-ok"); err != nil {
		t.Fatal(err)
	}
	f2.reloadLocal()
	f2.shelfSync.lastAuthKey = fqAuthSessionKey(f2.authStatus)
	f2.shelfSync.lastSyncAt = clock
	f2.shelfSync.lastAttemptAt = clock
	a2.switchMode(modeFanqie)
	a2.fqOpenChapter(fq.BuiltinSourceID, bookID, ch3ID, 3)
	waitFQ(t, a2, tt2, func() bool {
		return a2.fq.reader.chapter != nil && a2.fq.reader.itemID == ch3ID && !a2.fq.progressSync.fetching
	}, "open ch3 in app2")
	beforeClose := countUploads()
	a2.fqClose()
	if countUploads() != beforeClose+1 || lastUploaded() != ch3ID {
		t.Fatalf("fqClose did not flush ch3 progress: before=%d after=%d last=%q", beforeClose, countUploads(), lastUploaded())
	}

	// 5. Custom book source reader checkpoint never fires cloud progress requests.
	beforeCustom := countUploads()
	a.fq.reader.sourceID = "custom-src"
	a.fq.reader.bookID = bookID
	a.fq.reader.itemID = ch1ID
	a.fq.reader.chapter = &fq.ChapterContent{BookID: bookID, ItemID: ch1ID, Title: "自定义章", Paragraphs: paras}
	a.fqReaderCheckpoint()
	time.Sleep(30 * time.Millisecond)
	if countUploads() != beforeCustom {
		t.Fatalf("custom source fired cloud progress upload: %d -> %d", beforeCustom, countUploads())
	}
}

func TestFQProgressSyncMobileBook(t *testing.T) {
	t.Parallel()
	const book = "7300000000000000584"
	const old = "7300000000000003352"
	const mobile = "7300000000000003439"
	now := time.Now().Truncate(time.Second)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/reader/" + old, "/reader/" + mobile:
			id := strings.TrimPrefix(r.URL.Path, "/reader/")
			order, _ := strconv.Atoi(id[len(id)-4:])
			fmt.Fprint(w, fqReaderHTMLChapter(book, id, "跨端阅读", "作者", fmt.Sprintf("第%d章", order), "", "", makeFQParagraphs(20, "正文"), map[string]any{"order": order}))
		case "/reading/bookapi/read_history/list/v:version/":
			fmt.Fprintf(w, `{"code":0,"data":{"data_list":[{"book_id":"%s","item_id":"%s","read_timestamp_ms":%d}]}}`, book, old, now.Add(-16*time.Hour).UnixMilli())
		case "/api/reader/book/progress":
			if r.URL.Query().Get("book_id") != book || r.Header.Get("Cookie") == "" {
				t.Error("missing book or session")
			}
			calls.Add(1)
			fmt.Fprintf(w, `{"code":0,"data":{"item_id":%s,"read_timestamp":%d}}`, mobile, now.Add(-time.Minute).Unix())
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	a, tt := newFQTestApp(t, srv)
	tt.SetSize(960, 640)
	f := a.ensureFQ()
	if _, err := f.svc.SetAuthCookieString("sessionid=test"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetProgress(fq.ShelfItem{SourceID: fq.BuiltinSourceID, BookID: book, LastItemID: old, LastOrder: 3352, LocalReadAt: now.Add(-16 * time.Hour), LastReadAt: now.Add(-16 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	f.reloadLocal()
	f.shelfSync.lastAuthKey = fqAuthSessionKey(f.authStatus)
	f.shelfSync.lastSyncAt, f.shelfSync.lastAttemptAt = now, now
	a.switchMode(modeFanqie)
	a.fqOpenChapter(fq.BuiltinSourceID, book, old, 3352)
	waitFQ(t, a, tt, func() bool { return f.reader.chapter != nil && !f.progressSync.fetching }, "open after shelf sync")
	if calls.Load() != 1 || f.reader.itemID != mobile {
		t.Fatalf("book requests=%d chapter=%s, want one request and mobile chapter", calls.Load(), f.reader.itemID)
	}
	if err := tt.Click("排版"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("同步进度"); err != nil {
		t.Fatal(err)
	}
	waitFQ(t, a, tt, func() bool { return !f.progressSync.fetching }, "manual sync")
	if calls.Load() != 2 || f.reader.itemID != mobile {
		t.Fatalf("manual requests=%d chapter=%s", calls.Load(), f.reader.itemID)
	}
}

func TestFQProgressSyncBackgroundOpenRefreshAndSameChapterPagedJump(t *testing.T) {
	t.Parallel()
	const bookID = "7300000000000000004"
	const ch5ID = "7300000000000000405"
	base := time.Date(2026, 12, 8, 20, 0, 0, 0, time.UTC)
	localTS := base.Add(-15 * time.Minute)
	cloudTS := base.Add(-1 * time.Minute)
	paras := makeFQParagraphs(50, "翻页同步")

	var historyCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/reader/" + ch5ID:
			fmt.Fprint(w, fqReaderHTMLChapter(bookID, ch5ID, "翻页书", "作者", "第五章 夜景", "", "", paras, map[string]any{"order": 5}))
		case "/reading/bookapi/read_history/list/v:version/":
			historyCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("x-tt-agw-login", "1")
			_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{"has_more":false,"data_list":[`+
				`{"book_id_str":"`+bookID+`","book_type":0,"item_id":"`+ch5ID+`","chapter_index":5,"chapter_name":"第五章 夜景","progress_rate":"0.75","para_index":36,"read_timestamp_ms":`+strconv.FormatInt(cloudTS.UnixMilli(), 10)+`}`+
				`]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a, tt := newFQTestApp(t, srv)
	tt.SetSize(960, 640)
	a.fqPageMode = "paged"
	f := a.ensureFQ()
	clock := base
	f.shelfSync.now = func() time.Time { return clock }
	f.progressSync.now = func() time.Time { return clock }
	if _, err := f.svc.SetAuthCookieString("sessionid=sess-ok"); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SetAutoSyncCloudProgress(false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.AddToShelf(fq.ShelfItem{BookID: bookID, SourceID: fq.BuiltinSourceID, Title: "翻页书"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetProgress(fq.ShelfItem{
		BookID:         bookID,
		SourceID:       fq.BuiltinSourceID,
		LastItemID:     ch5ID,
		LastTitle:      "第五章 夜景",
		LastOrder:      5,
		ParagraphIndex: 0,
		ScrollOffset:   0,
		LastReadAt:     localTS,
		LocalReadAt:    localTS,
	}); err != nil {
		t.Fatal(err)
	}
	f.reloadLocal()
	f.shelfSync.lastAuthKey = fqAuthSessionKey(f.authStatus)
	f.shelfSync.lastSyncAt = base
	f.shelfSync.lastAttemptAt = base

	a.switchMode(modeFanqie)
	// Advance past the 60s cooldown so opening the book triggers a quiet background cloud progress refresh.
	clock = base.Add(2 * time.Minute)
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch5ID, 5)
	waitFQ(t, a, tt, func() bool {
		return a.fq.reader.chapter != nil && a.fq.progressSync.banner.visible
	}, "background open refresh triggers banner")

	if historyCalls.Load() != 1 {
		t.Fatalf("expected 1 background history refresh, got %d", historyCalls.Load())
	}
	tt.Frame()
	if !tt.HasText("检测到其他设备读到第 5 章（第五章 夜景），是否跳转？") {
		t.Fatalf("missing same-chapter cloud prompt; texts=%q", tt.Texts())
	}
	if err := tt.Click("跳转"); err != nil {
		t.Fatalf("click 跳转: %v", err)
	}
	tt.Frame()
	tt.Frame()

	rd := &a.fq.reader
	if rd.totalPages <= 2 || rd.pageIdx <= 0 {
		t.Fatalf("paged jump did not advance pageIdx: pageIdx=%d totalPages=%d", rd.pageIdx, rd.totalPages)
	}
	if gotRatio := rd.currentScrollRatio(); math.Abs(gotRatio-0.75) > 0.15 {
		t.Fatalf("paged jump ratio = %.3f, want ~0.75", gotRatio)
	}
}

// TestFQProgressSyncCrossDeviceShelfUpdateAndNoReopenClobber reproduces #422:
// local bookshelf is at chapter 298 while mobile App read to chapter 405.
func TestFQProgressSyncCrossDeviceShelfUpdateAndNoReopenClobber(t *testing.T) {
	t.Parallel()
	const (
		bookID  = "7300000000000000422"
		ch298ID = "7300000000000422298"
		ch405ID = "7300000000000422405"
	)
	base := time.Now().UTC().Truncate(time.Second)
	localTS := base.Add(-2 * time.Hour)
	mobileTS := base.Add(-5 * time.Minute)
	paras298 := makeFQParagraphs(24, "旧章二九八")
	paras405 := makeFQParagraphs(30, "手机四零五")

	var mu sync.Mutex
	var uploadedItems []string
	var failHistory atomic.Bool
	historyGate := make(chan struct{})
	var blockHistory atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/reading/bookapi/bookshelf/info/v:version/":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("x-tt-agw-login", "1")
			_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{"book_shelf_info":[{"book_id":"`+bookID+`","book_type":0,"add_shelf_time":1796600000}]}}`)
		case "/api/bookshelf/multidetail":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"code":0,"message":"success","data":{"detail_list":[{"book_id":"`+bookID+`","book_name":"跨端追更书","serial_count":"500"}]}}`)
		case "/api/book/simple/info":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"code":0,"message":"success","data":{"bookList":[]}}`)
		case "/reading/bookapi/read_history/list/v:version/":
			if blockHistory.Load() {
				<-historyGate
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("x-tt-agw-login", "1")
			if failHistory.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{"has_more":false,"data_list":[`+
				`{"book_id_str":"`+bookID+`","book_type":0,"item_id_str":"`+ch405ID+`","real_chapter_order":405,"chapter_name":"第405章 手机进度","progress_rate":"0.35","para_index":6,"read_timestamp_ms":`+strconv.FormatInt(mobileTS.UnixMilli(), 10)+`}`+
				`]}}`)
		case "/reading/bookapi/read_history/update/v:version/":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if arr, ok := body["update_datas"].([]any); ok && len(arr) > 0 {
				if row, ok := arr[0].(map[string]any); ok {
					mu.Lock()
					uploadedItems = append(uploadedItems, fmt.Sprint(row["item_id"]))
					mu.Unlock()
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{"update_fail_datas":[]}}`)
		case "/reading/bookapi/read_progress/upload/v1/":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"code":0,"message":"SUCCESS","data":{}}`)
		case "/reader/" + ch298ID:
			fmt.Fprint(w, fqReaderHTMLChapter(bookID, ch298ID, "跨端追更书", "作者", "第298章 电脑旧进度", "", ch405ID, paras298, map[string]any{"order": 298}))
		case "/reader/" + ch405ID:
			fmt.Fprint(w, fqReaderHTMLChapter(bookID, ch405ID, "跨端追更书", "作者", "第405章 手机进度", ch298ID, "", paras405, map[string]any{"order": 405}))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a, tt := newFQTestApp(t, srv)
	tt.SetSize(960, 640)
	f := a.ensureFQ()
	clock := base
	f.shelfSync.now = func() time.Time { return clock }
	f.progressSync.now = func() time.Time { return clock }
	if _, err := f.svc.SetAuthCookieString("sessionid=sess-ok"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.AddToShelf(fq.ShelfItem{BookID: bookID, SourceID: fq.BuiltinSourceID, Title: "跨端追更书"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetProgress(fq.ShelfItem{
		BookID:         bookID,
		SourceID:       fq.BuiltinSourceID,
		LastItemID:     ch298ID,
		LastTitle:      "第298章 电脑旧进度",
		LastOrder:      298,
		ParagraphIndex: 3,
		ScrollOffset:   0.15,
		LastReadAt:     localTS,
		LocalReadAt:    localTS,
	}); err != nil {
		t.Fatal(err)
	}
	f.reloadLocal()
	// Prevent initial auto-sync so we first test opening ch298 while sync is in flight.
	f.shelfSync.lastAuthKey = fqAuthSessionKey(f.authStatus)
	f.shelfSync.lastSyncAt = base.Add(-2 * time.Minute)
	f.shelfSync.lastAttemptAt = base

	a.switchMode(modeFanqie)
	tt.Frame()
	if !tt.HasText("读到第 298 章") {
		t.Fatalf("expected initial local shelf badge 读到第 298 章; texts=%q", tt.Texts())
	}

	// 1. Opening chapter 298 while cloud sync is in flight and exiting must NOT
	// clobber LocalReadAt or upload stale chapter 298 to overwrite mobile progress.
	blockHistory.Store(true)
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch298ID, 298)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil && a.fq.reader.itemID == ch298ID }, "open local ch298 before sync")
	tt.Frame()
	if saved, ok := f.svc.GetShelfItem(fq.BuiltinSourceID, bookID); !ok || !saved.LocalReadAt.Equal(localTS) {
		t.Fatalf("merely opening saved ch298 clobbered LocalReadAt: got %v, want %v", saved.LocalReadAt, localTS)
	}
	a.fqPop()
	tt.Frame()
	if saved, ok := f.svc.GetShelfItem(fq.BuiltinSourceID, bookID); !ok || !saved.LocalReadAt.Equal(localTS) {
		t.Fatalf("closing untouched reopened ch298 clobbered LocalReadAt: got %v, want %v", saved.LocalReadAt, localTS)
	}
	mu.Lock()
	staleUploads := append([]string(nil), uploadedItems...)
	mu.Unlock()
	if len(staleUploads) != 0 {
		t.Fatalf("closing untouched reopened ch298 uploaded stale progress: %v", staleUploads)
	}

	// Unblock the open-refresh and click manual 同步 on the bookshelf -> card advances to 405 章.
	blockHistory.Store(false)
	close(historyGate)
	waitFQ(t, a, tt, func() bool { return !a.fq.progressSync.fetching }, "drain open refresh")
	if err := tt.Click("同步"); err != nil {
		t.Fatalf("click 同步: %v", err)
	}
	waitFQ(t, a, tt, func() bool { return !a.fq.shelfSync.syncing && tt.HasText("读到第 405 章") }, "shelf updates to chapter 405")
	if tt.HasText("读到第 298 章") {
		t.Fatalf("stale 298 badge remained after manual sync; texts=%q", tt.Texts())
	}

	// 2. Clicking 继续阅读 from bookshelf opens chapter 405 directly.
	if err := tt.Click("继续阅读"); err != nil {
		t.Fatalf("click 继续阅读: %v", err)
	}
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil && a.fq.reader.itemID == ch405ID }, "open synced ch405")
	tt.Frame()
	if a.fq.reader.order != 405 {
		t.Fatalf("reader order = %d, want 405", a.fq.reader.order)
	}

	// 3. When read_history fails on manual sync, bookshelf surfaces explicit progress sync warning.
	a.fqPop()
	a.fqPop()
	tt.Frame()
	failHistory.Store(true)
	if err := tt.Click("同步"); err != nil {
		t.Fatalf("click 同步 (history fail): %v", err)
	}
	waitFQ(t, a, tt, func() bool { return !a.fq.shelfSync.syncing && a.fq.shelfSync.warning != "" }, "read_history warning")
	tt.Frame()
	foundWarn := false
	for _, txt := range tt.Texts() {
		if len(txt) >= len("云端阅读进度同步失败：") && txt[:len("云端阅读进度同步失败：")] == "云端阅读进度同步失败：" {
			foundWarn = true
			break
		}
	}
	if !foundWarn {
		t.Fatalf("expected explicit read_history progress warning banner; texts=%q", tt.Texts())
	}
}
