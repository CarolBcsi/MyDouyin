package core

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"douyin/internal/bili"
)

// Each kind of post, as the site sends it, names the thread its comments are read from.
func TestBiliEveryPostKindOpensItsOwnComments1134(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/web-interface/nav":
			w.Write([]byte(`{"code":0,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
		case "/x/polymer/web-dynamic/v1/feed/space":
			w.Write([]byte(`{"code":0,"data":{"items":[
				{"id_str":"1001","type":"DYNAMIC_TYPE_DRAW","basic":{"comment_type":11,"comment_id_str":"418184837"},"modules":{
					"module_dynamic":{"major":{"type":"MAJOR_TYPE_OPUS","opus":{"summary":{"text":"多图"},"pics":[{"url":"//i0.hdslb.com/1.jpg"},{"url":"//i0.hdslb.com/2.jpg"}]}}},
					"module_stat":{"comment":{"count":263},"like":{"count":9}}}},
				{"id_str":"1002","type":"DYNAMIC_TYPE_WORD","basic":{"comment_type":17,"comment_id_str":"1002"},"modules":{"module_dynamic":{"desc":{"text":"纯文字"}}}},
				{"id_str":"1003","type":"DYNAMIC_TYPE_ARTICLE","basic":{"comment_type":12,"comment_id_str":"42"},"modules":{"module_dynamic":{"major":{"type":"MAJOR_TYPE_ARTICLE","article":{"id":42,"title":"专栏"}}}}},
				{"id_str":"1004","type":"DYNAMIC_TYPE_FORWARD","basic":{"comment_type":17,"comment_id_str":"1004"},"modules":{"module_dynamic":{"desc":{"text":"转发语"}}},
					"orig":{"id_str":"9","type":"DYNAMIC_TYPE_DRAW","basic":{"comment_type":11,"comment_id_str":"777"},"modules":{"module_dynamic":{"major":{"type":"MAJOR_TYPE_DRAW","draw":{"id":777,"items":[{"src":"//i0.hdslb.com/o.jpg"}]}}}}}}
			]}}`))
		case "/x/v2/reply/wbi/main":
			thread := r.FormValue("type") + ":" + r.FormValue("oid")
			w.Write([]byte(`{"code":0,"data":{"cursor":{"all_count":1,"is_end":true},"replies":[{"rpid":5,"member":{"uname":"读者"},"content":{"message":"` + thread + `"}}]}}`))
		default:
			w.Write([]byte(`{"code":0,"data":{}}`))
		}
	}))
	defer site.Close()
	swap(t, &newBiliService, func(bili.Config) tvBiliService {
		return bili.New(bili.Config{BaseURL: site.URL, HTTPClient: site.Client()})
	})
	c := startCore(t, Config{})

	var feed FeedPage
	if code := call(t, c, "GET", "/api/v1/modes/bili/feed?channel=author:99&filter="+url.QueryEscape("tab=dynamic"), nil, &feed); code != http.StatusOK {
		t.Fatalf("feed HTTP %d", code)
	}
	want := []string{"11:418184837", "17:1002", "12:42", "17:1004"}
	if len(feed.Items) != len(want) {
		t.Fatalf("got %d posts, want %d: %+v", len(feed.Items), len(want), feed.Items)
	}
	for i, card := range feed.Items {
		target, _ := card.Extra["commentTarget"].(string)
		var page CommentPage
		if code := call(t, c, "GET", "/api/v1/modes/bili/comments?id="+url.QueryEscape(target), nil, &page); code != http.StatusOK {
			t.Fatalf("%s: comments of %q HTTP %d", card.ID, target, code)
		}
		if len(page.Items) != 1 || page.Items[0].Text != want[i] || !page.CanPost {
			t.Errorf("%s read %+v, want the thread %s", card.ID, page, want[i])
		}
	}
	if n := feed.Items[0].Extra["commentCount"]; n != float64(263) {
		t.Errorf("commentCount = %v, want 263", n)
	}
}
