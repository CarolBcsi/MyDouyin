package fq

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestShelfUpdateBaselineAndAcknowledgement(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Query().Get("bookId") != "7100000001" {
			t.Errorf("unexpected request: %s", r.URL)
		}
		fmt.Fprint(w, `{"code":0,"data":{"chapterListWithVolume":[[{"itemId":"101","title":"一"},{"itemId":"102","title":"二"}]]}}`)
	}))
	defer srv.Close()
	cfg := DefaultConfig(t.TempDir())
	cfg.DisableAppChannel, cfg.DisableOHG = true, true
	cfg.WebBaseURL, cfg.HTTPClient = srv.URL, srv.Client()
	open := func() *Service {
		s, err := NewService(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	items := []ShelfItem{{BookID: "7100000001", ChapterTotal: 2}, {BookID: "7100000002", ChapterTotal: 3, Finished: true}}
	for _, it := range items {
		if _, err := s.AddToShelf(it); err != nil {
			t.Fatal(err)
		}
	}
	s.CheckShelfUpdates(context.Background())
	s.CheckShelfUpdates(context.Background())
	if calls.Load() != 1 {
		t.Fatalf("expected one request for the serial, got %d", calls.Load())
	}
	for _, it := range s.ListShelf() {
		if it.HasUpdate {
			t.Fatalf("unchanged book %+v", it)
		}
	}
	items[0].ChapterTotal++
	items = append(items, ShelfItem{BookID: "7100000003", ChapterTotal: 12})
	if _, _, _, err := s.store.MergeCloudShelf(items); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = open()
	for _, it := range s.ListShelf() {
		if it.HasUpdate != (it.BookID == "7100000001") {
			t.Fatalf("after restart %+v", it)
		}
	}
	if err := s.AcknowledgeBook(items[0].BookID, false); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = open()
	defer s.Close()
	it, ok := s.GetShelfItem(BuiltinSourceID, items[0].BookID)
	if !ok || it.HasUpdate || it.ChapterTotal != 3 {
		t.Fatalf("acknowledgement did not persist: %+v", it)
	}
}
