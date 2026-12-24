package core

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"douyin/internal/dy"
)

// 屏蔽关键词 (#1479) leave videos out of 推荐, App 推荐 and 精选 by caption,
// #话题 and author's name, a page of nothing else read past; what the viewer
// went to themselves, such as an author's page or a search, keeps them.
func TestDouyinKeywords(t *testing.T) {
	c := startCore(t, Config{})
	caption := dy.Video{ID: "caption", AuthorID: "sec", Desc: "今天聊聊 Bitcoin 行情"}
	topic := dy.Video{ID: "topic", AuthorID: "sec", Desc: "周末去哪 #探店日记"}
	author := dy.Video{ID: "author", AuthorID: "sec", Desc: "新视频", Author: "某某带货王"}
	plain := dy.Video{ID: "plain", AuthorID: "sec", Desc: "猫咪", Author: "路人"}
	all := []dy.Video{caption, topic, author, plain}
	a, err := c.modeLocked(ModeDouyin)
	if err != nil {
		t.Fatal(err)
	}
	a.(*dyMode).testAPI = &fakeDYAPI{
		recommend: all, appPages: [][]dy.Video{{caption, topic}, all}, picksPages: map[int][][]dy.Video{0: {all}},
		postPages: map[string][][]dy.Video{"sec": {all}}, profiles: map[string]dy.User{"sec": {ID: "sec"}},
	}
	check := func(when, channel string, want ...string) {
		t.Helper()
		var page FeedPage
		call(t, c, "GET", "/api/v1/modes/douyin/feed?channel="+channel, nil, &page)
		var ids []string
		for _, card := range page.Items {
			ids = append(ids, card.ID)
		}
		if !slices.Equal(ids, want) {
			t.Errorf("%s, %s: %v, want %v", when, channel, ids, want)
		}
	}
	save := func(words []string, want ...string) {
		t.Helper()
		var s Settings
		patch := map[string]any{"douyinFilter": map[string]any{"keywords": words}}
		if code := call(t, c, "PUT", "/api/v1/settings", patch, &s); code != http.StatusOK || !slices.Equal(s.DouyinFilter.Keywords, want) {
			t.Fatalf("saving %q: HTTP %d, %q; want %q", words, code, s.DouyinFilter.Keywords, want)
		}
	}
	check("at first", "recommend", "caption", "topic", "author", "plain")
	save([]string{" bitcoin ，#探店, ", "BITCOIN", "带货王\n"}, "bitcoin", "#探店", "带货王")
	for _, channel := range []string{"recommend", "app", "picks"} {
		check("on", channel, "plain")
	}
	check("on", "author:sec", "caption", "topic", "author", "plain")

	// They go with a settings backup and are read back at the next start.
	if f := portableSettings(c.env.settings.Get())["douyinFilter"].(DouyinFilter); len(f.Keywords) != 3 {
		t.Fatalf("backup has %q", f.Keywords)
	}
	if got := openSettings(c.env.settings.path).Get().DouyinFilter.Keywords; fmt.Sprint(got) != "[bitcoin #探店 带货王]" {
		t.Fatalf("read back %q", got)
	}

	save(nil)
	check("cleared", "recommend", "caption", "topic", "author", "plain")
}
