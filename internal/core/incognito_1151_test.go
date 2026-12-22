package core

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"douyin/internal/tvbox"
)

// 无痕模式 (#1151): plays leave no record and 继续观看 lists nothing, across a
// restart too; turned off, what was there before comes back untouched.
func TestIncognitoStopsAndHidesHistoryUntilTurnedOff(t *testing.T) {
	data, cache := t.TempDir(), t.TempDir()
	start := func() *Core {
		c, err := Start(data, cache, Config{})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	history := func(c *Core) []MediaCard {
		var h struct{ Items []MediaCard }
		call(t, c, "GET", "/api/v1/hub/history", nil, &h)
		return h.Items
	}
	before := MediaCard{Source: ModeBili, ID: "BV1before", Title: "开无痕前"}
	during := MediaCard{Source: ModeBili, ID: "BV1during", Title: "无痕时看的"}

	c := start()
	call(t, c, "POST", "/api/v1/play/progress", ProgressReport{Card: before, PositionSec: 100, DurationSec: 600}, nil)
	var s settingsResponse
	if status := call(t, c, "PUT", "/api/v1/settings", map[string]bool{"incognito": true}, &s); status != 200 || !s.Incognito {
		t.Fatalf("PUT incognito: HTTP %d, %+v", status, s.Settings)
	}
	if status := call(t, c, "POST", "/api/v1/play/progress", ProgressReport{Card: during, PositionSec: 50, DurationSec: 600}, nil); status != 200 {
		t.Fatalf("progress while incognito: HTTP %d", status)
	}
	call(t, c, "POST", "/api/v1/play/progress", ProgressReport{Card: before, PositionSec: 300, DurationSec: 600}, nil)
	if got := history(c); len(got) != 0 {
		t.Fatalf("继续观看 while incognito = %+v", got)
	}
	c.Stop()

	c = start()
	defer c.Stop()
	if got := history(c); len(got) != 0 {
		t.Fatalf("继续观看 after a restart while incognito = %+v", got)
	}
	call(t, c, "PUT", "/api/v1/settings", map[string]bool{"incognito": false}, nil)
	got := history(c)
	if len(got) != 1 || got[0].ID != before.ID || got[0].ProgressSec != 100 {
		t.Fatalf("继续观看 after incognito = %+v, want only %s at 100s", got, before.ID)
	}
	call(t, c, "POST", "/api/v1/play/progress", ProgressReport{Card: during, PositionSec: 50, DurationSec: 600}, nil)
	if got := history(c); len(got) != 2 || got[0].ID != during.ID {
		t.Fatalf("继续观看 records again after incognito: %+v", got)
	}
}

// 发现, 我的 and 媒体库 list what was watched from MyTV's and the sites' own
// records, beside the hub's: 无痕模式 hides those too, and turned off they are
// all back.
func TestIncognitoHidesTheModesOwnHistory(t *testing.T) {
	fakeFanqie(t, "7001", map[string][]string{"71": {"正文"}}, []string{"71"})
	c, fake := startYTPlaylistsCore(t)
	fake.held[""] = []string{"aaaaaaaaaaa"}

	a, err := c.mode(ModeTVBox)
	if err != nil {
		t.Fatal(err)
	}
	tv := a.(*tvboxMode)
	tv.discover = func(_ context.Context, cat string, _ int, _ string) ([]tvbox.DiscoverItem, bool, error) {
		if cat != "movie_hot" {
			return nil, false, errors.New("offline")
		}
		return []tvbox.DiscoverItem{{Source: "douban", Title: "三体"}}, false, nil
	}
	if err := tv.store.SaveHistory(tvbox.HistoryEntry{SiteKey: "cms", VodID: "42", Title: "看过的", Position: time.Minute, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	call(t, c, "POST", "/api/v1/fanqie/progress", ReadProgress{BookID: "7001", ItemID: "71"}, nil)

	page := func(path string) (shelves []string, items int) {
		t.Helper()
		var p FeedPage
		if code := call(t, c, "GET", "/api/v1/modes/"+path, nil, &p); code != http.StatusOK {
			t.Fatalf("%s: HTTP %d", path, code)
		}
		for _, sh := range p.Shelves {
			shelves = append(shelves, sh.Title)
		}
		return shelves, len(p.Items)
	}
	check := func(incognito bool, discover, library []string, recent int) {
		t.Helper()
		call(t, c, "PUT", "/api/v1/settings", map[string]bool{"incognito": incognito}, nil)
		if got, _ := page("tvbox/feed?channel=discover"); !slices.Equal(got, discover) {
			t.Errorf("incognito %v: 发现 = %q, want %q", incognito, got, discover)
		}
		if got, _ := page("youtube/feed?channel=library"); !slices.Equal(got, library) {
			t.Errorf("incognito %v: 媒体库 = %q, want %q", incognito, got, library)
		}
		if _, got := page("fanqie/feed?channel=recent"); got != recent {
			t.Errorf("incognito %v: 最近在读 has %d books, want %d", incognito, got, recent)
		}
	}
	all, rest := []string{"继续观看", "热门电影"}, []string{"热门电影"}
	lists, others := []string{"观看记录", "稍后观看", "赞过的视频", "交易"}, []string{"稍后观看", "赞过的视频", "交易"}
	check(false, all, lists, 1)
	check(true, rest, others, 0)
	check(false, all, lists, 1)
}
