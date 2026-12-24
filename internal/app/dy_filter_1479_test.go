package app

import (
	"fmt"
	"testing"

	"douyin/internal/dy"
)

// 屏蔽关键词 go for the author's name too, and for 精选 as for 推荐; the works
// of an author the viewer opened keep them (#1479).
func TestDyKeywordsAuthorAndPicks1479(t *testing.T) {
	t.Parallel()
	a := withRoots(&app{pages: []*page{{title: "推荐"}}, posted: make(chan func(), 16)})
	a.dyAddKeyword("Bitcoin，带货王, bitcoin、")
	if got := fmt.Sprint(a.dyf.rules.Keywords); got != "[Bitcoin 带货王]" {
		t.Fatalf("keywords %s", got)
	}
	left := func(p *page) (ids []string) {
		for _, v := range []dy.Video{
			{ID: "caption", Desc: "聊聊 bitcoin"}, {ID: "author", Desc: "新视频", Author: "某某带货王"}, {ID: "plain", Desc: "猫咪", Author: "路人"},
		} {
			if !a.skips(p, v) {
				ids = append(ids, v.ID)
			}
		}
		return ids
	}
	for _, p := range []*page{a.feed, a.picks} {
		if got := fmt.Sprint(left(p)); got != "[plain]" || !a.filters(p) {
			t.Errorf("%s: %s, filters %v", p.title, got, a.filters(p))
		}
	}
	if got := left(&page{title: "作者", authorID: "u1"}); len(got) != 3 {
		t.Errorf("author's works: %v", got)
	}
}
