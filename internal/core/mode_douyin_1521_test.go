package core

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"douyin/internal/dy"
)

// #1521: 推荐 and App 推荐 leave out what either showed before, over a refresh
// and a restart, reading on past a page of nothing else; when all they are
// given was shown, it comes again rather than an empty list.
func TestDouyinRecommendLeavesOutWhatItShowed(t *testing.T) {
	c := startCore(t, Config{})
	page := func(ids ...string) (vs []dy.Video) {
		for _, id := range ids {
			vs = append(vs, dy.Video{ID: id})
		}
		return vs
	}
	api := &fakeDYAPI{}
	open := func() {
		a, err := c.modeLocked(ModeDouyin)
		if err != nil {
			t.Fatal(err)
		}
		a.(*dyMode).testAPI = api
	}
	check := func(when, channel, cursor string, want ...string) string {
		t.Helper()
		var got FeedPage
		code := call(t, c, "GET", "/api/v1/modes/douyin/feed?channel="+channel+"&cursor="+cursor, nil, &got)
		var ids []string
		for _, card := range got.Items {
			ids = append(ids, card.ID)
		}
		if code != http.StatusOK || !slices.Equal(ids, want) {
			t.Fatalf("%s: HTTP %d, %v; want %v", when, code, ids, want)
		}
		return got.NextCursor
	}
	open()
	api.recommend = page("v1", "v2")
	check("at first", "recommend", "", "v1", "v2")
	api.recommend = page("v2", "v3")
	check("refreshed", "recommend", "", "v3")

	c.modes[ModeDouyin].reset() // as a restart
	open()
	api.recommend = page("v1", "v4")
	check("restarted", "recommend", "", "v4")
	api.appPages = [][]dy.Video{page("v1", "v3"), page("v4", "v5"), page("v5", "v6")}
	next := check("App 推荐, past a page of nothing new", "app", "", "v5")
	check("its next page", "app", next[:len("app")]+"%23"+next[len("app#"):], "v6")

	api.recommend = page("v1", "v2")
	check("nothing new", "recommend", "", "v1", "v2")
	api.picksPages = map[int][][]dy.Video{0: {page("v1")}}
	check("精选 is not 推荐", "picks", "", "v1")
}

// The record keeps the last maxDouyinFeedSeen shown: older ones may come again.
func TestDouyinRecommendForgetsTheOldestShown(t *testing.T) {
	m := &dyMode{e: &env{}}
	cards := make([]MediaCard, maxDouyinFeedSeen+1)
	for i := range cards {
		cards[i].ID = fmt.Sprint("v", i)
	}
	m.takeUnseen(cards)
	fresh, shown := m.takeUnseen([]MediaCard{{ID: "v0"}, {ID: "v1"}, {ID: "live:1", IsLive: true}, {ID: "live:1", IsLive: true}})
	if len(fresh) != 3 || fresh[0].ID != "v0" || len(shown) != 1 || shown[0].ID != "v1" {
		t.Fatalf("fresh %v, shown %v", fresh, shown)
	}
}
