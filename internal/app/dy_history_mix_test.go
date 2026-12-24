package app

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"douyin/internal/dy"
	"douyin/internal/hub"
)

// 观看历史's 全部 has each live room among the videos by when it was watched,
// page by page: this machine's rooms do not fill the top while the videos
// wait under them. Douyin gives the videos' times in milliseconds
// (aweme_date), beside create_time, when each was posted, in seconds.
func TestDouyinHistoryMixesLiveByWatchTime(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	ago := func(m int) time.Time { return now.Add(-time.Duration(m) * time.Minute) }
	hlog, err := hub.OpenLog(filepath.Join(t.TempDir(), "hub.json"))
	if err != nil {
		t.Fatal(err)
	}
	for room, m := range map[string]int{"newest": 5, "within": 15, "between": 25, "oldest": 90} {
		hlog.Record(hub.Item{Source: hub.Douyin, ID: "live:" + room, Title: "直播间 " + room, Author: "主播", Live: true, WatchedAt: ago(m)})
	}
	video := func(id string, m int) (item, date string) {
		// Posted in the reverse of the order watched in.
		return fmt.Sprintf(`{"aweme_id":%q,"desc":"视频 %s","create_time":%d,"author":{"nickname":"作者"},"video":{"play_addr":{"url_list":["https://x/aweme/v1/play/?1"]}}}`, id, id, now.Unix()-100_000+int64(m)),
			fmt.Sprintf(`%q:%d`, id, ago(m).UnixMilli())
	}
	page := func(cursor, more int, vs map[string]int) string {
		ids := slices.SortedFunc(func(yield func(string) bool) {
			for id := range vs {
				if !yield(id) {
					return
				}
			}
		}, func(x, y string) int { return vs[x] - vs[y] })
		var items, dates []string
		for _, id := range ids {
			item, date := video(id, vs[id])
			items, dates = append(items, item), append(dates, date)
		}
		return fmt.Sprintf(`{"status_code":0,"has_more":%d,"max_cursor":%d,"aweme_list":[%s],"aweme_date":{%s}}`, more, cursor, strings.Join(items, ","), strings.Join(dates, ","))
	}
	fail := false
	c, _ := fakeDouyin(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path != "/aweme/v1/web/history/read/":
			http.NotFound(w, r)
		case fail:
			fmt.Fprint(w, `{"status_code":5,"status_msg":"稍后再试"}`)
		case r.URL.Query().Get("max_cursor") == "0":
			fmt.Fprint(w, page(7, 1, map[string]int{"v1": 10, "v2": 20}))
		default:
			fmt.Fprint(w, page(9, 0, map[string]int{"v3": 30, "v4": 40}))
		}
	})
	a := &app{c: c, hub: hlog, posted: make(chan func(), 32)}

	pages := func(next dy.Pager[dy.Video]) (out []string) {
		t.Helper()
		for range 10 {
			vs, err := next()
			if err != nil {
				t.Fatal(err)
			}
			if len(vs) == 0 {
				return out
			}
			var ids []string
			for _, v := range vs {
				ids = append(ids, v.ID)
			}
			out = append(out, strings.Join(ids, " "))
		}
		t.Fatal("the list never ends")
		return nil
	}
	for _, tc := range []struct {
		filter string
		want   []string
	}{
		{dyFilterAll, []string{"live:newest v1 live:within v2", "live:between v3 v4", "live:oldest"}},
		{dyFilterVideo, []string{"v1 v2", "v3 v4"}},
		{dyFilterLive, []string{"live:newest live:within live:between live:oldest"}},
	} {
		a.historyFilter = tc.filter
		if got := pages(a.douyinHistoryPager()); !slices.Equal(got, tc.want) {
			t.Errorf("filter %q pages = %q, want %q", tc.filter, got, tc.want)
		}
	}

	// 搜索 goes through the rooms and the videos of every page alike.
	a.historyFilter = dyFilterAll
	found := historyMatches(a.douyinHistoryPager(), []string{"o"}, func(int) {})
	if got := pages(found); !slices.Equal(got, []string{"live:oldest"}) {
		t.Errorf("search found %q", got)
	}

	// A failed read says so rather than pass the rooms off as all there is,
	// and the retry has everything in its place.
	fail = true
	next := a.douyinHistoryPager()
	if vs, err := next(); err == nil || errors.Is(err, dy.ErrNeedLogin) {
		t.Fatalf("a failed read gave %d items, %v", len(vs), err)
	}
	fail = false
	if got := pages(next); len(got) != 3 || got[0] != "live:newest v1 live:within v2" {
		t.Errorf("after a retry: %q", got)
	}
}
