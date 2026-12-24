package core

import (
	"testing"

	"douyin/internal/hub"
)

func TestLocalBookmarksSurviveHistoryClearAndRestart(t *testing.T) {
	t.Parallel()
	data, cache := t.TempDir(), t.TempDir()
	start := func() *Core {
		c, err := Start(data, cache, Config{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.Stop)
		return c
	}
	c := start()
	c.env.hub.SetPaused(true)
	c.env.hub.SaveBookmark(hub.Item{Source: "radio", ID: "same", ContentKind: "radio", Live: true})
	const path = "/api/v1/hub/bookmarks"
	for _, card := range []MediaCard{
		{Source: ModeTVBox, ID: "same", Title: "电影", Episode: 2},
		{Source: ModeTVBox, ID: "channel", IsLive: true},
		{Source: ModeHongguo, ID: "same", Episode: 8},
		{Source: ModeBili, ID: "same", Ref: 55},
	} {
		if st := call(t, c, "PUT", path, card, nil); st != 200 {
			t.Fatalf("save bookmark: HTTP %d", st)
		}
	}
	call(t, c, "DELETE", "/api/v1/hub/history", nil, nil)
	c.Stop()
	c = start()
	var cards []MediaCard
	call(t, c, "GET", path, nil, &cards)
	if len(cards) != 5 || cards[0].Ref != 55 || cards[1].Episode != 8 || !cards[2].IsLive || cards[3].Episode != 2 || !cards[4].IsLive {
		t.Fatalf("restored cards: %+v", cards)
	}
	call(t, c, "DELETE", path+"?source=radio&id=same", nil, nil)
	if c.env.hub.IsBookmarked("radio", "same") || !c.env.hub.IsBookmarked(hub.Bili, "same") {
		t.Fatal("removal must use the same source and id as radio")
	}
}
