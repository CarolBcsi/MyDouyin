package core

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	"douyin/internal/hub"
	"douyin/internal/plugin"
	"douyin/internal/tvbox"
)

// 无痕模式 (#1151): plays leave no record and 继续观看 lists nothing, across a
// restart too; turned off, what was there before comes back untouched.
func TestIncognitoStopsAndHidesHistoryUntilTurnedOff(t *testing.T) {
	t.Parallel()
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

// Reading in 无痕模式 records no place here or with the site, while the book
// open goes on where the reader turned to; the record is then as it was.
func TestIncognitoReadingKeepsNoRecord(t *testing.T) {
	const book, ch1, ch2 = "7200000000000001151", "7200000000000011511", "7200000000000011512"
	paras := []string{"一", "二", "三", "四"}
	fakeFanqie(t, book, map[string][]string{ch1: paras, ch2: paras}, []string{ch1, ch2})
	c := startCore(t, Config{})
	site := &tocReader{}
	m := plugin.Manifest{ID: "reader_test", Label: "测试读书", Group: plugin.GroupReadListen, Capabilities: []string{"detail", "reader"}}
	t.Cleanup(func() { hub.UnregisterSource(hub.Source(m.ID)) })
	c.Plugins().RegisterCustom(m, func(m plugin.Manifest, cfg plugin.RuntimeConfig, h *plugin.HistoryStore) (plugin.Instance, error) {
		site.M, site.Hist, site.cfg = m, h, cfg
		return site, nil
	})
	const novel, plug = "/api/v1/fanqie/", "/api/v1/modes/reader_test/"
	save := func(base, book, item string, para int) {
		t.Helper()
		if st := call(t, c, "POST", base+"progress", ReadProgress{BookID: book, ItemID: item, Paragraph: para}, nil); st != http.StatusOK {
			t.Fatalf("%sprogress: HTTP %d", base, st)
		}
	}
	at := func(base, book, item, wantItem string, wantPara int) {
		t.Helper()
		var ch ReadChapter
		if st := call(t, c, "GET", base+"chapter?book="+book+"&item="+item, nil, &ch); st != http.StatusOK || ch.ItemID != wantItem || ch.Paragraph != wantPara {
			t.Fatalf("%schapter %q: HTTP %d at %s paragraph %d, want %s paragraph %d", base, item, st, ch.ItemID, ch.Paragraph, wantItem, wantPara)
		}
	}
	incognito := func(on bool) {
		t.Helper()
		call(t, c, "PUT", "/api/v1/settings", map[string]bool{"incognito": on}, nil)
	}
	save(novel, book, ch1, 2)
	save(plug, "b1", "101", 2)

	incognito(true)
	at(novel, book, "", ch1, 2)
	save(novel, book, ch2, 3)
	at(novel, book, "", ch2, 3)
	at(novel, book, ch1, ch1, 0) // a turned-back chapter starts at its top
	at(plug, "b1", "101", "101", 2)
	save(plug, "b1", "102", 1)
	at(plug, "b1", "", "102", 1)
	at(plug, "b1", "101", "101", 0)
	if len(site.saved) != 1 {
		t.Fatalf("the site heard of reading in 无痕模式: %+v", site.saved)
	}

	incognito(false)
	at(novel, book, "", ch1, 2)
	at(plug, "b1", "101", "101", 2)
	var recent FeedPage
	call(t, c, "GET", "/api/v1/modes/fanqie/feed?channel=recent", nil, &recent)
	if len(recent.Items) != 1 || recent.Items[0].Subtitle != "读到 第1章" {
		t.Fatalf("最近在读 after 无痕模式 = %+v, want it as it was", recent.Items)
	}
	save(novel, book, ch2, 1)
	at(novel, book, "", ch2, 1)
}
