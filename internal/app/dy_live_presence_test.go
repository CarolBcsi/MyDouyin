package app

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
	"douyin/internal/hub"
)

func TestDouyinFollowFilterLiveAndVideo(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	c, _ := fakeDouyin(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/webcast/feed/follow_top/":
			fmt.Fprint(w, `{"status_code":0,"data":[{"web_rid":"w900","data":{"id_str":"900","status":2,"title":"关注主播开播","owner":{"id_str":"u9","nickname":"主播九","sec_uid":"sec-9","avatar_thumb":{"url_list":["https://example.com/9.jpg"]}},"stats":{"user_count_str":"1.5万"}}}]}`)
		default:
			http.NotFound(w, r)
		}
	})
	liveInFeed := dy.Video{
		ID: "live:w901", Desc: "流内直播", Author: "流主播", AuthorID: "sec-901",
		Live: &dy.Live{RoomID: "901", WebRID: "w901", Viewers: "300"},
	}
	vodInFeed := dy.Video{ID: "v1", Desc: "普通视频", Author: "视频作者", AuthorID: "sec-v1"}
	feed := func() dy.Pager[dy.Video] {
		done := false
		return func() ([]dy.Video, error) {
			if done {
				return nil, nil
			}
			done = true
			return []dy.Video{liveInFeed, vodInFeed}, nil
		}
	}

	a := withRoots(&app{
		c:        c,
		pages:    []*page{stub("推荐", 1)},
		signedIn: true,
		skipLive: true, // even with skipLive enabled, 关注 -> 直播中 must still show followed live rooms
		posted:   make(chan func(), 32),
	})
	a.follow = a.followPage(feed)
	a.pages = []*page{a.follow}
	tt := newTester(a)

	loadFollow := func() {
		t.Helper()
		for !a.follow.done {
			tt.Frame()
			select {
			case fn := <-a.posted:
				fn()
			case <-time.After(2 * time.Second):
				t.Fatal("follow did not finish loading")
			}
		}
		tt.Frame()
	}

	loadFollow()
	for _, label := range []string{"关注筛选", "直播中"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v; texts=%q", label, err, tt.Texts())
		}
		tt.Frame()
	}
	loadFollow()
	if len(a.follow.list) != 1 || a.follow.list[0].v.Live == nil || a.follow.list[0].v.Live.WebRID != "w900" {
		t.Fatalf("关注 -> 直播中 list = %+v, want room w900", a.follow.list)
	}

	for _, label := range []string{"关注筛选", "视频"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v; texts=%q", label, err, tt.Texts())
		}
		tt.Frame()
	}
	loadFollow()
	if len(a.follow.list) != 1 || a.follow.list[0].v.ID != "v1" || a.follow.list[0].v.Live != nil {
		t.Fatalf("关注 -> 视频 list = %+v, want only non-live v1", a.follow.list)
	}
}

func TestDouyinSearchSurfacesLiveAccountsAndLiveTab(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	stream := "https://stream.example.invalid/search-live.m3u8"
	c, _ := fakeDouyin(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/aweme/v1/web/general/search/single/", "/aweme/v1/web/search/item/":
			fmt.Fprint(w, `{"status_code":0,"has_more":0,"cursor":0,"data":[]}`)
		case "/aweme/v1/web/discover/search/":
			fmt.Fprint(w, `{"status_code":0,"has_more":0,"user_list":[{"user_info":{"sec_uid":"sec-live","uid":"101","nickname":"直播达人","live_status":1,"room_id_str":"501","room_data":"{\"id_str\":\"501\",\"status\":2,\"title\":\"达人开播\",\"owner\":{\"id_str\":\"101\",\"nickname\":\"直播达人\",\"sec_uid\":\"sec-live\",\"web_rid\":\"w501\"}}"}}]}`)
		case "/aweme/v1/web/live/search/":
			fmt.Fprint(w, `{"status_code":0,"has_more":0,"cursor":0,"data":[{"type":1,"lives":{"rawdata":"{\"id_str\":\"502\",\"status\":2,\"title\":\"搜索直播间\",\"owner\":{\"id_str\":\"102\",\"nickname\":\"游戏主播\",\"sec_uid\":\"sec-g\",\"web_rid\":\"w502\"},\"stream_url\":{\"hls_pull_url\":\"`+stream+`\"}}"}}]}`)
		case "/webcast/room/web/enter/":
			fmt.Fprint(w, `{"status_code":0,"data":{"room_status":0,"data":[{"id_str":"501","status":2,"title":"达人开播","owner":{"id_str":"101","nickname":"直播达人","sec_uid":"sec-live","web_rid":"w501"},"stream_url":{"hls_pull_url":"`+stream+`"}}]}}`)
		default:
			http.NotFound(w, r)
		}
	})

	a := withRoots(&app{
		c:        c,
		pages:    []*page{stub("推荐", 1)},
		signedIn: true,
		posted:   make(chan func(), 32),
		openLive: func(_ context.Context, _ string, _ bool) (players, error) {
			vp, err := ui.NewVideoPlayer(still{})
			return players{vp: vp}, err
		},
	})
	tt := newTester(a)
	a.search("游戏")
	p := a.cur()
	drain(t, a, func() bool { return len(p.users) == 1 && len(p.searchLive) == 1 && p.done })
	tt.Frame()

	// Both the live account from SearchUsers and the live room from SearchLive show in the header row.
	if !tt.HasText("直播中") || !tt.HasText("直播达人") || !tt.HasText("游戏主播") {
		t.Fatalf("search live strip missing live accounts: texts=%q", tt.Texts())
	}
	if err := tt.Click("观看直播达人的直播"); err != nil {
		t.Fatalf("click live search account: %v", err)
	}
	tt.Frame()
	if a.cur() == p || len(a.cur().list) != 2 || a.cur().idx != 0 || a.cur().list[0].v.Live == nil || a.cur().list[0].v.Live.RoomID != "501" {
		t.Fatalf("clicking live account in search did not open live room strip: opened=%v len=%d idx=%d", a.cur() != p, len(a.cur().list), a.cur().idx)
	}
	if err := tt.Click("返回"); err != nil {
		t.Fatalf("back from live room: %v", err)
	}
	tt.Frame()

	// Switch 搜索分类 -> 直播 without altering persisted a.searchVideos.
	for _, label := range []string{"搜索分类", "直播"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v; texts=%q", label, err, tt.Texts())
		}
		tt.Frame()
	}
	drain(t, a, func() bool { return len(p.list) == 1 && !p.fetching })
	if !p.isLiveOnly() || p.verifyPath != dy.SearchLiveVerifyPath("游戏") || a.searchVideos {
		t.Fatalf("直播 search tab state: liveOnly=%v verifyPath=%q searchVideos=%v", p.isLiveOnly(), p.verifyPath, a.searchVideos)
	}
	if len(p.list) != 1 || p.list[0].v.Live == nil || p.list[0].v.Live.WebRID != "w502" {
		t.Fatalf("直播 search tab results = %+v, want room w502", p.list)
	}
}

func TestDouyinHistoryRecordsFiltersAndSearchesLiveRooms(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	hlog, err := hub.OpenLog(filepath.Join(t.TempDir(), "hub.json"))
	if err != nil {
		t.Fatal(err)
	}
	vod := dy.Video{ID: "v-hist-1", Desc: "做饭教程", Author: "厨师甲", WatchedAt: time.Now().Add(-time.Hour)}
	liveRoom := dy.Video{
		ID: "live:701", Desc: "深夜音乐电台", Author: "电台主播", AuthorID: "sec-dj",
		Cover: "https://example.com/dj.jpg",
		Live:  &dy.Live{RoomID: "701", WebRID: "w701"},
	}

	a := withRoots(&app{
		pages:    []*page{stub("推荐", 1)},
		hub:      hlog,
		me:       dy.User{ID: "me"},
		signedIn: true,
		skipLive: true, // history must keep watched live rooms even when skipLive is on
		posted:   make(chan func(), 32),
	})
	a.recordDouyinLiveWatch(liveRoom)

	remoteHistory := func() dy.Pager[dy.Video] {
		done := false
		return func() ([]dy.Video, error) {
			if done {
				return nil, nil
			}
			done = true
			return []dy.Video{vod}, nil
		}
	}
	histRestart := func() dy.Pager[dy.Video] {
		return a.douyinHistoryPagerFrom(a.historyFilter, remoteHistory())
	}
	h := &page{title: "观看历史", grid: true, allowLive: true, next: histRestart(), restart: histRestart}
	a.mine = map[string]*page{"观看历史": h}
	tt := newTester(a)

	runPage := func(p *page) {
		t.Helper()
		for tt.Frame(); p.fetching || !p.done; tt.Frame() {
			select {
			case fn := <-a.posted:
				fn()
			case <-time.After(2 * time.Second):
				t.Fatalf("%s did not finish loading", p.title)
			}
		}
		tt.Frame()
	}

	a.showMine("观看历史")
	runPage(h)
	if len(h.list) != 2 || h.list[0].v.Live == nil || h.list[0].v.ID != "live:w701" || h.list[1].v.ID != "v-hist-1" {
		t.Fatalf("全部 history = %+v, want live:w701 then v-hist-1", h.list)
	}

	// Search in history finds the watched live room by streamer/title.
	if err := tt.Click("搜索观看历史"); err != nil {
		t.Fatal(err)
	}
	tt.Type("电台")
	tt.Key(0, ui.KeyEnter)
	q := a.cur()
	runPage(q)
	if len(q.list) != 1 || q.list[0].v.ID != "live:w701" {
		t.Fatalf("findInHistory for live room = %+v, want live:w701", q.list)
	}
	if err := tt.Click("返回"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	// Filter 观看历史 -> 直播 shows only watched live rooms.
	for _, label := range []string{"历史筛选", "直播"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v; texts=%q", label, err, tt.Texts())
		}
		tt.Frame()
	}
	runPage(h)
	if len(h.list) != 1 || h.list[0].v.ID != "live:w701" || h.list[0].v.Live == nil {
		t.Fatalf("直播 history filter = %+v, want only live:w701", h.list)
	}

	// Filter 观看历史 -> 视频 shows only VOD videos.
	for _, label := range []string{"历史筛选", "视频"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v; texts=%q", label, err, tt.Texts())
		}
		tt.Frame()
	}
	runPage(h)
	if len(h.list) != 1 || h.list[0].v.ID != "v-hist-1" || h.list[0].v.Live != nil {
		t.Fatalf("视频 history filter = %+v, want only v-hist-1", h.list)
	}
}
