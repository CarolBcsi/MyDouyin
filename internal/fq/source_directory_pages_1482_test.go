package fq

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// directorySite answers as the 笔趣阁 mirrors of #1482 do. Book 7 has 45
// chapters, ten to a page, the newest three above the list on each; a page
// links to the pages near it. down has the site answer 502.
func directorySite(t *testing.T) (srv *httptest.Server, down *atomic.Bool) {
	t.Helper()
	down = &atomic.Bool{}
	item := func(n int) string {
		return fmt.Sprintf(`<li class="col-md-3"><a href="/7/%d.html">第%d章</a></li>`, n, n)
	}
	numbered := func(page int) string {
		var b strings.Builder
		b.WriteString(item(45) + item(44) + item(43))
		for n := page*10 - 9; n <= min(page*10, 45); n++ {
			b.WriteString(item(n))
		}
		for p := max(1, page-1); p <= min(5, page+1); p++ {
			fmt.Fprintf(&b, `<a class="page-link" href="/7/index_%d.html">%d</a>`, p, p)
		}
		b.WriteString(`<script>var pagebase="/7/index_99999.html"</script>`)
		return b.String()
	}
	pages := map[string]string{
		// Only 下一页 leads on, and the last page's goes back to itself.
		"/list/8":     `<li><a href="/8/1.html">一</a></li><a href="?p=2">下一页</a>`,
		"/list/8?p=2": `<li><a href="/8/2.html">二</a></li><a href="?p=2">下一页</a>`,
		// Its chapters are named as pages of it would be.
		"/list/9":  `<li><a href="/list/9_1234.html">一</a></li><li><a href="/list/9_1235.html">二</a></li><a href="javascript:;">下一页</a>`,
		"/list/10": `<li><a href="/10/1.html">一</a></li><a href="/list/10_2">2</a>`, // page 2 is not there
		"/j/7":     `{"list":[{"id":"1","t":"一"}],"next":"/j/7?p=2"}`,
		"/j/7?p=2": `{"list":[{"id":"2","t":"二"}],"next":"/j/7?p=3"}`,
		"/j/7?p=3": `{"list":[{"id":"2","t":"二"}],"next":"/j/7?p=4"}`, // past the end
	}
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		uri := r.URL.RequestURI()
		num, isPage := strings.CutPrefix(strings.TrimSuffix(uri, ".html"), "/7/index_")
		n, _ := strconv.Atoi(num)
		body, ok := pages[uri]
		switch {
		case down.Load():
			http.Error(w, "down", http.StatusBadGateway)
		case uri == "/7/":
			fmt.Fprint(w, numbered(1))
		case isPage && n >= 1 && n <= 5:
			fmt.Fprint(w, numbered(n))
		case ok:
			fmt.Fprint(w, body)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, down
}

func directoryService(t *testing.T, srv *httptest.Server) *Service {
	t.Helper()
	cfg := DefaultConfig(t.TempDir())
	cfg.DisableOHG, cfg.QPS, cfg.Burst = true, 1000, 1000
	s, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	for _, src := range []BookSource{
		{ID: "bpshu", Directory: &DirectoryRule{ // the reporter's rule
			URL: "/{book_id}/", Mode: RuleModeRegex,
			List:       `(?s)<li class="col-md-3"><a href="/\d+/\d+\.html">.*?</li>`,
			ItemID:     `href="/\d+/(\d+)\.html"`,
			Title:      `>([^<]+)</a></li>`,
			ChapterURL: `href="(/[0-9]+/[0-9]+\.html)"`,
		}},
		{ID: "list", Directory: &DirectoryRule{
			URL: "/list/{book_id}", Mode: RuleModeRegex, List: `<li>.*?</li>`,
			ItemID: `(\d+)\.html`, Title: `>([^<]+)</a>`, ChapterURL: `href="([^"]+)"`,
		}},
		{ID: "json", Directory: &DirectoryRule{
			URL: "/j/{book_id}", Mode: RuleModeJSON, List: "list", ItemID: "id", Title: "t", NextPage: "next",
		}},
	} {
		src.Name, src.BaseURL, src.Enabled, src.AllowLocal = src.ID, srv.URL, true, true
		if err := s.SaveSource(src); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// A directory the source splits over pages is read whole, each chapter once
// and in its place (#1482).
func TestSourceDirectoryReadsEveryPage1482(t *testing.T) {
	srv, _ := directorySite(t)
	s := directoryService(t, srv)
	var all []string
	for n := 1; n <= 45; n++ {
		all = append(all, strconv.Itoa(n))
	}
	for _, tc := range []struct {
		source, book string
		want         []string
	}{
		{"bpshu", "7", all},
		{"list", "8", []string{"1", "2"}},
		{"list", "9", []string{"1234", "1235"}},
		{"json", "7", []string{"1", "2"}},
	} {
		dir, err := s.Directory(t.Context(), tc.source, tc.book, false)
		if err != nil {
			t.Fatalf("%s %s: %v", tc.source, tc.book, err)
		}
		if !slices.Equal(dir.AllItemIDs, tc.want) {
			t.Errorf("%s %s = %v, want %v", tc.source, tc.book, dir.AllItemIDs, tc.want)
		}
		for i, ch := range dir.Chapters {
			if ch.ItemID != tc.want[i] || ch.Order != i+1 {
				t.Fatalf("%s %s: chapter %d is %+v", tc.source, tc.book, i+1, ch)
			}
		}
	}
	if dir, err := s.Directory(t.Context(), "list", "10", false); err == nil || errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "page 2") {
		t.Errorf("missing page: %+v, %v", dir, err)
	}
}

// A directory an older version cached with its first page alone is read
// again; with the site down it still opens.
func TestSourceDirectoryCachedWithoutPages1482(t *testing.T) {
	srv, down := directorySite(t)
	s := directoryService(t, srv)
	old := &Directory{BookID: "7", SourceID: "bpshu", FetchedAt: s.now(), Chapters: []ChapterMeta{{ItemID: "1", BookID: "7", SourceID: "bpshu", Title: "第1章"}}}
	if err := s.cache.PutDirectory("bpshu", "7", old); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		down bool
		want int
	}{{true, 1}, {false, 45}, {true, 45}} {
		down.Store(tc.down)
		if dir, err := s.Directory(t.Context(), "bpshu", "7", false); err != nil || len(dir.Chapters) != tc.want {
			t.Fatalf("%+v: %+v, %v", tc, dir, err)
		}
	}
}
