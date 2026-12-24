package app

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"douyin/internal/bili"
)

func TestBiliLiveAreas1503(t *testing.T) {
	t.Parallel()
	svc := &stubBiliService{}
	svc.liveRecFn = func(context.Context, int) ([]bili.LiveRoom, bool, error) {
		return []bili.LiveRoom{{RoomID: 1, Title: "推荐房间", LiveStatus: 1}}, false, nil
	}
	var asked atomic.Int32
	svc.liveAreasFn = func(context.Context) ([]bili.LiveAreaGroup, error) {
		if asked.Add(1) == 1 {
			return nil, errors.New("offline")
		}
		mobile := bili.LiveAreaGroup{ID: 3, Name: "手游"}
		for i := range 40 {
			mobile.Areas = append(mobile.Areas, bili.LiveArea{ID: int64(300 + i), Name: fmt.Sprintf("手游%d号", i)})
		}
		mobile.Areas = append(mobile.Areas, bili.LiveArea{ID: 395, Name: "LOL手游"})
		return []bili.LiveAreaGroup{{ID: 2, Name: "网游", Areas: []bili.LiveArea{{ID: 86, Name: "英雄联盟"}, {ID: 88, Name: "穿越火线"}}}, mobile}, nil
	}
	svc.liveAreaRoomsFn = func(_ context.Context, group, area int64, page int) ([]bili.LiveRoom, bool, error) {
		return []bili.LiveRoom{{RoomID: group*1e6 + area*100 + int64(page), Title: fmt.Sprintf("房间 %d-%d 第%d页", group, area, page), LiveStatus: 1}}, page < 2, nil
	}
	a, tt, _ := newBiliTestApp(t, svc)
	a.switchMode(modeBili)
	a.biliSelectRoot(biliRootLive)
	waitUntil(t, a, tt, "推荐 without the areas", func() bool { return tt.HasText("推荐房间") && !a.bili.liveNav.loading })
	click(t, tt, "换一换")
	waitUntil(t, a, tt, "the areas, asked for again", func() bool { return tt.HasText("网游") })

	click(t, tt, "网游")
	waitUntil(t, a, tt, "both pages of the group", func() bool { return tt.HasText("房间 2-0 第1页") && tt.HasText("房间 2-0 第2页") })
	if tt.HasText("推荐房间") {
		t.Fatal("the group's list kept the recommended rooms")
	}
	click(t, tt, "穿越火线")
	waitUntil(t, a, tt, "an area's rooms", func() bool { return tt.HasText("房间 2-88 第1页") && !tt.HasText("房间 2-0 第1页") })

	// An area far along its group's strip is found by name, from another group.
	click(t, tt, "搜索直播分区")
	tt.Type("lol")
	tt.Frame()
	click(t, tt, "LOL手游")
	waitUntil(t, a, tt, "the area found", func() bool { return tt.HasText("房间 3-395 第1页") })
	if r, ok := tt.Find("LOL手游"); !ok || r.X > 400 {
		t.Fatalf("the area picked is not first in the strip: %+v %v", r, ok)
	}
	click(t, tt, "更多 ▾")
	click(t, tt, "手游20号")
	waitUntil(t, a, tt, "an area picked from all of them", func() bool { return tt.HasText("房间 3-320 第1页") })

	click(t, tt, "推荐")
	waitUntil(t, a, tt, "推荐 again", func() bool { return tt.HasText("推荐房间") })
}
