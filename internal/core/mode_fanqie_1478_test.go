package core

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"douyin/internal/epub/epubtest"
)

// #1478: a phone sends a book file, then reads it from the shelf like any
// other: contents, place kept, cover, and off the shelf again.
func TestImportedBookReadsLikeAnyOther(t *testing.T) {
	fakeFanqie(t, "7200000000000000001", nil, nil)
	c := startCore(t, Config{})
	send := func(name string, body io.Reader) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequest("POST", c.Info().APIBaseURL+"/api/v1/fanqie/books?name="+url.QueryEscape(name), body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+c.Info().Token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(res.Body)
		return res, string(data)
	}
	if res, body := send("书.pdf", strings.NewReader("x")); res.StatusCode != http.StatusBadRequest || !strings.Contains(body, ".epub") {
		t.Fatalf("a PDF: %d %s", res.StatusCode, body)
	}
	f, err := os.Open(epubtest.Novel(t))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if res, body := send("孤舟记.epub", f); res.StatusCode != http.StatusOK {
		t.Fatalf("import: %d %s", res.StatusCode, body)
	}

	var shelf FeedPage
	call(t, c, "GET", "/api/v1/modes/fanqie/feed?channel=shelf", nil, &shelf)
	if len(shelf.Items) != 1 || shelf.Items[0].Title != "孤舟记" || !strings.HasPrefix(shelf.Items[0].ID, "src:local-txt:") {
		t.Fatalf("shelf %+v", shelf.Items)
	}
	card := shelf.Items[0]
	res, err := http.Get(card.Cover)
	if err != nil {
		t.Fatal(err)
	}
	cover, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(cover) != epubtest.PNG {
		t.Fatalf("cover: %d %q", res.StatusCode, cover)
	}

	ref := url.QueryEscape(card.ID)
	var ch ReadChapter
	call(t, c, "GET", "/api/v1/modes/fanqie/chapter?book="+ref, nil, &ch)
	if ch.Title != "第一章 风" || ch.Total != 3 || len(ch.Paragraphs) != 3 || ch.NextID != "2" || ch.BookStatus != "已完结" {
		t.Fatalf("chapter %+v", ch)
	}
	call(t, c, "POST", "/api/v1/modes/fanqie/progress", ReadProgress{BookID: card.ID, ItemID: "3"}, nil)
	var recent FeedPage
	call(t, c, "GET", "/api/v1/modes/fanqie/feed?channel=recent", nil, &recent)
	if len(recent.Items) != 1 || recent.Items[0].ID != card.ID || recent.Items[0].Subtitle != "读到 第三章 雪" {
		t.Fatalf("recent %+v", recent.Items)
	}
	var det Detail
	call(t, c, "GET", "/api/v1/modes/fanqie/detail?id="+ref, nil, &det)
	if !det.Collected || det.ResumeEpisodeIndex != 2 || len(det.Routes) != 1 || len(det.Routes[0].Episodes) != 3 {
		t.Fatalf("detail %+v", det)
	}

	call(t, c, "POST", "/api/v1/play/interact", Interaction{Source: ModeFanqie, ID: card.ID, Action: "collect"}, nil)
	shelf = FeedPage{}
	call(t, c, "GET", "/api/v1/modes/fanqie/feed?channel=shelf", nil, &shelf)
	if len(shelf.Items) != 0 {
		t.Fatalf("still on the shelf: %+v", shelf.Items)
	}
}
