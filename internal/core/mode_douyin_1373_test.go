package core

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"douyin/internal/dy"
)

// 不感兴趣 hides one video and leaves its author's others; 屏蔽作者, kept in the
// settings under the desktop's names, hides all of them in 推荐 and App 推荐
// alone, survives a restart and is taken back by saving the list without it.
func TestDouyinBlockedAuthors(t *testing.T) {
	c := startCore(t, Config{})
	by := func(id, sec, uid string) dy.Video { return dy.Video{ID: id, AuthorID: sec, AuthorUID: uid} }
	ad1, ad2, ad3, other := by("ad1", "sec-ad", "9"), by("ad2", "sec-ad", "9"), by("ad3", "sec-ad", "9"), by("ok", "sec-ok", "8")
	api := &fakeDYAPI{
		recommend:  []dy.Video{ad1, ad2, other},
		appPages:   [][]dy.Video{{ad1, ad2}, {ad3}, {other}}, // two pages with nothing else
		picksPages: map[int][][]dy.Video{0: {{ad2, other}}},
		postPages:  map[string][][]dy.Video{"sec-ad": {{ad1, ad2, ad3}}},
		profiles:   map[string]dy.User{"sec-ad": {ID: "sec-ad", Name: "官方号"}},
	}
	open := func() {
		a, err := c.modeLocked(ModeDouyin)
		if err != nil {
			t.Fatal(err)
		}
		a.(*dyMode).testAPI = api
	}
	open()
	check := func(channel string, want ...string) {
		t.Helper()
		var page FeedPage
		code := call(t, c, "GET", "/api/v1/modes/douyin/feed?channel="+channel, nil, &page)
		var ids []string
		for _, card := range page.Items {
			ids = append(ids, card.ID)
		}
		if code != http.StatusOK || !slices.Equal(ids, want) {
			t.Fatalf("%s: HTTP %d, ids=%v want %v", channel, code, ids, want)
		}
	}
	save := func(filter string) []dy.BlockedAuthor {
		t.Helper()
		var got Settings
		if code := call(t, c, "PUT", "/api/v1/settings", map[string]any{"douyinFilter": json.RawMessage(filter)}, &got); code != http.StatusOK {
			t.Fatalf("settings: HTTP %d", code)
		}
		return got.DouyinFilter.BlockedAuthors
	}

	in := Interaction{Source: ModeDouyin, ID: "ad1", Action: "dislike", On: true}
	if code := call(t, c, "POST", "/api/v1/play/interact", in, nil); code != http.StatusOK {
		t.Fatalf("dislike: HTTP %d", code)
	}
	check("recommend", "ad2", "ok")
	check("app", "ad2")

	save(`{"blockedAuthors":[{"secUid":"sec-ad","name":"官方号"}]}`)
	check("recommend", "ok")
	check("app", "ok")
	check("picks", "ad2", "ok")
	check("author:sec-ad", "ad1", "ad2", "ad3")

	c.modes[ModeDouyin].reset()
	open()
	c.env.settings = openSettings(c.env.settings.path)
	check("recommend", "ok")

	// Another setting saved leaves the list; an entry kept by the desktop goes by uid too.
	if code := call(t, c, "PUT", "/api/v1/settings", map[string]any{"danmaku": false}, nil); code != http.StatusOK {
		t.Fatalf("settings: HTTP %d", code)
	}
	check("recommend", "ok")
	save(`{"blockedAuthors":[{"secUid":"sec-x","uid":"9"},{"secUid":"sec-y"}]}`)
	check("recommend", "ok")

	// What is left of a list keeps nothing of the entry removed before it.
	if got := save(`{"blockedAuthors":[{"secUid":"sec-y"}]}`); !slices.Equal(got, []dy.BlockedAuthor{{SecUID: "sec-y"}}) {
		t.Fatalf("after removing one: %+v", got)
	}
	check("recommend", "ad2", "ok")
	if got := save(`{"blockedAuthors":[]}`); len(got) != 0 {
		t.Fatalf("after clearing: %+v", got)
	}
}
