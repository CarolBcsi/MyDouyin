package app

import (
	"testing"

	"douyin/internal/bili"
	"douyin/internal/dy"
)

func TestMineLikesFind1421(t *testing.T) {
	t.Parallel()
	a, _ := newSavesFoldersApp(t, &savesFoldersWeb{})
	p := stub("喜欢", 2)
	p.grid = true
	p.list[0].v.Desc = "海边"
	p.list[1].v = dy.Video{ID: "2", Desc: "旅行 #西湖", Author: "Alice"}
	a.mine["喜欢"] = p
	a.showMine("喜欢")
	tt := newTester(a)
	tt.Frame()
	if err := tt.Click("搜索当前列表"); err != nil {
		t.Fatal(err)
	}
	tt.Type("alice 西湖")
	if tt.HasText("海边") || !tt.HasText("旅行 #西湖") {
		t.Fatalf("wrong matches: %q", tt.Texts())
	}
	if err := tt.Click("旅行 #西湖"); err != nil || !p.playing || p.idx != 1 {
		t.Fatalf("opened index %d: %v", p.idx, err)
	}
	a.back()
	tt.Frame()
	if err := tt.Click("清空搜索"); err != nil || !tt.HasText("海边") {
		t.Fatalf("clear: %v", err)
	}
}

func TestBiliFavFind1421(t *testing.T) {
	t.Parallel()
	videos := makeBiliTestVideos("fv", 61)
	videos[60].Desc = "#旅行"
	videos[60].Owner.Name = "Alice"
	svc := newBiliPlaylistTestService(nil, map[int][]bili.Video{1: videos[:60], 2: videos[60:]}, nil)
	a, tt, _ := newBiliTestApp(t, svc)
	a.switchMode(modeBili)
	tt.Frame()
	waitUntil(t, a, tt, "sign in", func() bool { return a.bili.signedIn })
	a.biliOpenMineTab(biliMineTabFavorites)
	waitUntil(t, a, tt, "first page", func() bool { return tt.HasText(videos[0].Title) })
	if err := tt.Click("搜索当前列表"); err != nil {
		t.Fatal(err)
	}
	tt.Type("ALICE 旅行")
	if !tt.HasText("已加载的内容中没有匹配结果") || tt.HasText("批量管理") {
		t.Fatalf("wrong empty state: %q", tt.Texts())
	}
	if err := tt.Click("加载更多"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, a, tt, "found in next page", func() bool { return tt.HasText(videos[60].Title) })
	if err := tt.Click(videos[60].Title); err != nil {
		t.Fatal(err)
	}
	if bp := a.bili.player; bp == nil || bp.video.BVID != videos[60].BVID || bp.playlist == nil || bp.playlist.pos != 60 {
		t.Fatal("filtered result opened at wrong playlist position")
	}
}
