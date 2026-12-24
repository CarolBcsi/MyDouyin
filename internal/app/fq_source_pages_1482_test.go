package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"douyin/internal/fq"
)

// 向右翻 a chapter that a custom source splits over three pages goes through
// all of its text, and only then on to the next chapter (#1482).
func TestFQReaderTurnsThroughSourcePages1482(t *testing.T) {
	page := func(name, next string) string {
		return fmt.Sprintf(`<h1>%s-《道诡异仙》</h1><article class="font_max"><p>%s</p></article><a id="next" href="%s">下一章</a>`,
			name, strings.Join(makeFQParagraphs(20, name), "</p><p>"), next)
	}
	pages := map[string]string{
		"/7/": `<li class="col-md-3"><a href="/7/101.html">第一章</a></li>
<li class="col-md-3"><a href="/7/102.html">第二章</a></li>`,
		"/7/101.html":   page("首页", "/7/101_2.html"),
		"/7/101_2.html": page("中页", "/7/101_3.html"),
		"/7/101_3.html": page("末页", "/7/102.html"),
		"/7/102.html":   page("次章", "/7/"),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if body, ok := pages[r.URL.Path]; ok {
			fmt.Fprint(w, body)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	for _, mode := range []string{fqPageModePaged, fqPageModeDouble} {
		t.Run(mode, func(t *testing.T) {
			a, tt := newFQTestApp(t, nil)
			a.fqPageMode = mode
			tt.SetSize(1100, 700)
			a.switchMode(modeFanqie)
			if err := a.fq.svc.SaveSource(fq.BookSource{
				ID: "bpshu", Name: "笔趣阁", BaseURL: srv.URL, Enabled: true, AllowLocal: true,
				Directory: &fq.DirectoryRule{
					URL: "/{book_id}/", Mode: fq.RuleModeRegex,
					List:   `(?s)<li class="col-md-3"><a href="/\d+/\d+\.html">.*?</li>`,
					ItemID: `href="/\d+/(\d+)\.html"`, Title: `>([^<]+)</a></li>`,
				},
				Chapter: &fq.ChapterRule{
					URL: "/{book_id}/{item_id}.html", Mode: fq.RuleModeRegex,
					Title:   `(?s)<h1>([^<]*?)-《`,
					Content: `(?s)<article class="font_max">(.*?)</article>`,
				},
			}); err != nil {
				t.Fatal(err)
			}
			a.fqOpenBookByID("bpshu", "7", "道诡异仙", "")
			waitFQ(t, a, tt, func() bool { d := a.fq.detailFor("bpshu", "7"); return d != nil && d.chapterTotal() == 2 }, "directory")
			a.fqOpenChapter("bpshu", "7", "101", 1)
			rd := &a.fq.reader
			waitFQ(t, a, tt, func() bool { return rd.chapter != nil }, "chapter")
			tt.Frame()
			tt.Frame()

			text := strings.Join(rd.chapter.Paragraphs, "\n")
			for _, name := range []string{"首页", "中页", "末页"} {
				if !strings.Contains(text, name) {
					t.Fatalf("the chapter lacks %s", name)
				}
			}
			last, turns := rd.totalPages-1, 0
			for ; rd.itemID == "101"; turns++ {
				if turns > last+1 {
					t.Fatalf("still in the chapter after %d turns of %d pages", turns, rd.totalPages)
				}
				at := rd.pageIdx
				tt.Key(0, ui.KeyRight)
				tt.Frame()
				if rd.itemID != "101" && at < last-1 {
					t.Fatalf("left the chapter from page %d of %d", at+1, last+1)
				}
			}
			if turns < 3 || rd.itemID != "102" {
				t.Fatalf("%d turns led to chapter %s", turns, rd.itemID)
			}
		})
	}
}
