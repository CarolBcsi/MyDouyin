package fq

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// In 无痕模式 a signed-in reader's places reach neither the shelf file nor the
// cloud, and out of it they do again (#1151).
func TestPausedReadingStaysInMemory(t *testing.T) {
	var uploads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uploads.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"message":"SUCCESS","data":{}}`))
	}))
	defer srv.Close()
	var paused atomic.Bool
	cfg := DefaultConfig(t.TempDir())
	cfg.DisableOHG, cfg.DisableAppChannel = true, true
	cfg.QPS, cfg.Burst = 1000, 1000
	cfg.WebBaseURL, cfg.SearchBaseURL, cfg.HTTPClient = srv.URL, srv.URL, srv.Client()
	cfg.Paused = paused.Load
	svc, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetAuthCookieString("sessionid=sess-ok"); err != nil {
		t.Fatal(err)
	}
	const book = "7100000001"
	read := func(item string, order int) {
		t.Helper()
		if _, err := svc.SetProgress(ShelfItem{BookID: book, LastItemID: item, LastOrder: order}); err != nil {
			t.Fatal(err)
		}
		svc.UploadCloudProgressAsync(CloudProgressUpload{SourceID: BuiltinSourceID, BookID: book, ItemID: item, ChapterOrder: order, ReadAt: time.Now()}, time.Second, nil)
		svc.progressUploadWG.Wait()
	}
	read("item-1", 1)
	sent := uploads.Load()
	if sent == 0 {
		t.Fatal("reading was not uploaded")
	}
	file := filepath.Join(cfg.Dir, shelfFileName)
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}

	paused.Store(true)
	read("item-2", 2)
	if _, err := svc.ApplyCloudProgress(book, CloudProgress{ItemID: "item-3", ChapterOrder: 3, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AddToShelf(ShelfItem{BookID: "7100000002", Title: "手动加的"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := svc.GetShelfItem(BuiltinSourceID, book); got.LastItemID != "item-3" {
		t.Fatalf("this reading is at %+v, want item-3", got)
	}
	if n := uploads.Load(); n != sent {
		t.Fatalf("%d requests went to the cloud", n-sent)
	}
	if err := svc.RemoveFromShelf(BuiltinSourceID, "7100000002"); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(file); string(after) != string(before) {
		t.Fatalf("the shelf file changed:\n%s\nwas\n%s", after, before)
	}

	paused.Store(false)
	if got, _ := svc.GetShelfItem(BuiltinSourceID, book); got.LastItemID != "item-1" {
		t.Fatalf("the record is at %+v, want item-1 as before", got)
	}
	read("item-4", 4)
	if got, _ := svc.GetShelfItem(BuiltinSourceID, book); got.LastItemID != "item-4" || uploads.Load() == sent {
		t.Fatalf("reading is not recorded again: %+v", got)
	}
}
