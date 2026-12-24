package app

import (
	"context"
	"fmt"
	"testing"
	"time"

	"douyin/internal/bili"

	"github.com/egoist/mygo/ui"
)

// 选集 and 播放列表 open at the video playing, not at the first (#1476).
func TestBiliListsOpenAtThePlayingVideo1476(t *testing.T) {
	t.Parallel()
	season := &bili.Season{ID: 7, Title: "跑跑合集"}
	for i := range 60 {
		season.Episodes = append(season.Episodes, bili.SeasonEpisode{
			AID: int64(1000 + i), BVID: fmt.Sprintf("BV1season%04d", i+1), CID: int64(5000 + i), Title: fmt.Sprintf("合集第%d集", i+1), Duration: time.Minute,
		})
	}
	svc := &stubBiliService{}
	a, tt := newBiliPlayingApp(t, svc)
	svc.detailFn = func(_ context.Context, bvid string) (bili.VideoDetail, error) {
		for _, ep := range season.Episodes {
			if ep.BVID == bvid {
				v := bili.Video{AID: ep.AID, BVID: bvid, CID: ep.CID, Title: ep.Title, Duration: time.Minute, Stat: bili.Stat{Reply: 5}}
				return bili.VideoDetail{Video: v, Pages: []bili.Page{{CID: ep.CID, Index: 1, Duration: time.Minute}}, Season: season}, nil
			}
		}
		return bili.VideoDetail{}, fmt.Errorf("no video %s", bvid)
	}
	shows := func(what string, list *ui.ListState, row int) {
		t.Helper()
		tt.Frame()
		tt.Frame()
		if first, last := list.Visible(); first == 0 || row <= first || row >= last {
			t.Fatalf("%s shows rows %d to %d, want row %d in the middle", what, first, last, row)
		}
	}
	open := func(i int) *biliPlayer {
		t.Helper()
		bvid := season.Episodes[i].BVID
		waitUntil(t, a, tt, "playing "+bvid, func() bool {
			bp := a.bili.player
			return bp != nil && bp.video.BVID == bvid && bp.detailLoaded
		})
		return a.bili.player
	}

	a.biliOpenVideoInMain(bili.Video{BVID: season.Episodes[35].BVID, Title: "合集第36集"}, 0, nil, true)
	bp := open(35)
	click(t, tt, "选集")
	shows("选集", &bp.partsList, 1+35)

	// Scrolled away, it stays there while it shows, and opens at the video again.
	bp.partsList.ScrollTo(0, ui.Start)
	tt.Frame()
	tt.Frame()
	if first, _ := bp.partsList.Visible(); first != 0 {
		t.Fatalf("选集 went back to row %d by itself", first)
	}
	bp.drawerTab = biliDrawerTabComments
	tt.Frame()
	bp.drawerTab = biliDrawerTabParts
	shows("选集 opened again", &bp.partsList, 1+35)

	// Another episode takes over with the panel open.
	a.biliPlaySeasonEpisodeFor(bp, season.Episodes[45])
	bp = open(45)
	if bp.drawerTab != biliDrawerTabParts {
		t.Fatalf("tab = %d after the next episode, want 选集", bp.drawerTab)
	}
	shows("选集 of the next episode", &bp.partsList, 1+45)

	// 播放列表 of a favorite folder or 合集 page, in either order.
	var items []bili.Video
	for _, ep := range season.Episodes {
		items = append(items, bili.Video{AID: ep.AID, BVID: ep.BVID, CID: ep.CID, Title: ep.Title, Duration: time.Minute})
	}
	a.biliOpenCollectionPlaylist(bili.Collection{ID: 7, Title: "跑跑合集"}, items, 20, biliPlayOrderSeq)
	bp = open(20)
	click(t, tt, "播放列表")
	shows("播放列表", &bp.playlist.list, 20)
	click(t, tt, "倒序")
	shows("播放列表 倒序", &bp.playlist.list, 60-1-20)
}
