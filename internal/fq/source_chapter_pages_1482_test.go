package fq

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

// pagedSite answers as the 笔趣阁 mirrors of #1482 do: a chapter of three
// pages at 101.html, 101_2.html and 101_3.html, whose last links to the next
// chapter by the same 下一章. down has it answer 502.
func pagedSite(t *testing.T) (srv *httptest.Server, down *atomic.Bool) {
	t.Helper()
	down = &atomic.Bool{}
	page := func(mark, text, next string) string {
		return fmt.Sprintf(`<h1>第一章-《道诡异仙》</h1><a id="next1" href="%[3]s">下一章</a>
<article class="font_max"><br>&nbsp;&nbsp;%[1]s<br><br>&nbsp;&nbsp;%[2]s<br><br>&nbsp;&nbsp;%[1]s<br></article>
<a id="next" href="%[3]s">下一章</a>`, mark, text, next)
	}
	pages := map[string]string{
		"/7/101.html":   page("第(1/3)页", "第一页正文", "/7/101_2.html"),
		"/7/101_2.html": page("第(2/3)页", "第二页正文", "/7/101_3.html"),
		"/7/101_3.html": page("第(3/3)页", "第三页正文", "/7/102.html"),
		"/7/102.html":   page("第(1/1)页", "下一章正文", "/7/"),
		"/7/103.html":   page("第(1/2)页", "只有一页能读", "/7/103_2.html"),
		"/j/1":          `{"title":"一","text":"甲","next":"1?p=2"}`,
		"/j/1?p=2":      `{"text":"乙","next":"/j/1"}`,
		"/j/2":          `{"text":"甲","next":"https://elsewhere.example/2"}`,
	}
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := pages[r.URL.RequestURI()]
		switch {
		case down.Load():
			http.Error(w, "down", http.StatusBadGateway)
		case !ok:
			http.NotFound(w, r)
		default:
			fmt.Fprint(w, body)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, down
}

func pagedService(t *testing.T, srv *httptest.Server) *Service {
	t.Helper()
	cfg := DefaultConfig(t.TempDir())
	cfg.DisableOHG, cfg.QPS, cfg.Burst = true, 1000, 1000
	s, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	for _, src := range []BookSource{
		{ID: "bpshu", Name: "笔趣阁", Chapter: &ChapterRule{ // the reporter's rule
			URL: "/{book_id}/{item_id}.html", Mode: RuleModeRegex,
			Title:   `(?s)<h1>([^<]*?)-《`,
			Content: `(?s)<article class="font_max">(.*?)</article>`,
		}},
		{ID: "json", Name: "JSON", Chapter: &ChapterRule{
			URL: "/j/{item_id}", Mode: RuleModeJSON, Title: "title", Content: "text", NextPage: "next",
		}},
	} {
		src.BaseURL, src.Enabled, src.AllowLocal = srv.URL, true, true
		if err := s.SaveSource(src); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// A chapter the source splits over pages is read whole, and stops before the
// next chapter (#1482).
func TestSourceChapterReadsEveryPage1482(t *testing.T) {
	srv, _ := pagedSite(t)
	s := pagedService(t, srv)
	for _, tc := range []struct {
		source, item, title string
		want                []string
	}{
		{"bpshu", "101", "第一章", []string{"第一页正文", "第二页正文", "第三页正文"}},
		{"bpshu", "102", "第一章", []string{"下一章正文"}},
		{"json", "1", "一", []string{"甲", "乙"}}, // its last page links back to the first
	} {
		ch, err := s.Chapter(t.Context(), tc.source, "7", tc.item, false)
		if err != nil {
			t.Fatalf("%s %s: %v", tc.source, tc.item, err)
		}
		if ch.Title != tc.title || !reflect.DeepEqual(ch.Paragraphs, tc.want) {
			t.Errorf("%s %s = %q %q, want %q %q", tc.source, tc.item, ch.Title, ch.Paragraphs, tc.title, tc.want)
		}
	}
}

// A page that cannot be read fails the chapter: kept without it, the chapter
// would end early with nothing to say so. A next_page on another site gets
// none of the source's headers.
func TestSourceChapterPageFailure1482(t *testing.T) {
	srv, _ := pagedSite(t)
	s := pagedService(t, srv)
	if ch, err := s.Chapter(t.Context(), "bpshu", "7", "103", false); err == nil || errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "page 2") {
		t.Errorf("missing page: %+v, %v", ch, err)
	}
	if ch, err := s.Chapter(t.Context(), "json", "7", "2", false); !errors.Is(err, ErrInvalidURL) {
		t.Errorf("page on another site: %+v, %v", ch, err)
	}
}

// A chapter an older version cached with its first page alone is read again,
// by the reader and by 整书缓存; with the site down it still opens.
func TestSourceChapterCachedWithoutPages1482(t *testing.T) {
	srv, down := pagedSite(t)
	s := pagedService(t, srv)
	old := &ChapterContent{BookID: "7", ItemID: "101", SourceID: "bpshu", SourceName: "bpshu", Paragraphs: []string{"第一页正文"}}
	if err := s.cache.PutChapter("bpshu", "7", "101", old); err != nil {
		t.Fatal(err)
	}
	dir := &Directory{BookID: "7", SourceID: "bpshu", Chapters: []ChapterMeta{{ItemID: "101", BookID: "7", SourceID: "bpshu", Title: "第一章"}}}
	batch := func() BatchCacheProgress {
		return s.BatchCacheBook(t.Context(), "bpshu", "7", dir, BatchCacheOptions{}, nil)
	}

	down.Store(true)
	if ch, err := s.Chapter(t.Context(), "bpshu", "7", "101", false); err != nil || len(ch.Paragraphs) != 1 {
		t.Fatalf("site down: %+v, %v", ch, err)
	}
	if p := batch(); p.Failed != 1 || p.Fetched != 0 || p.Cached != 0 {
		t.Fatalf("batch with the site down: %+v", p)
	}
	down.Store(false)
	if p := batch(); p.Fetched != 1 {
		t.Fatalf("batch: %+v", p)
	}
	down.Store(true)
	if ch, err := s.Chapter(t.Context(), "bpshu", "7", "101", false); err != nil || len(ch.Paragraphs) != 3 {
		t.Fatalf("after the batch: %+v, %v", ch, err)
	}
	if p := batch(); p.Cached != 1 {
		t.Fatalf("batch again: %+v", p)
	}
}
