package core

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"douyin/internal/bili"
	"douyin/internal/hg"
	"douyin/internal/netproxy"
)

func TestWave1MyLiveStatusBadgesAndBackupGroupCleanup(t *testing.T) {
	fb := &fakeLiveBili{
		batchInfos: map[int64]bili.LiveRoomBaseInfo{
			6: {RoomID: 6, Title: "B站轮播间", UName: "轮播主播", AreaName: "主机", LiveStatus: 2, Cover: "https://i0.hdslb.com/r6.jpg"},
		},
		recRooms: []bili.LiveRoom{
			{RoomID: 7788, Title: "热门直播间", UName: "热门开播", AreaName: "游戏", LiveStatus: 1, Online: 50000},
			{RoomID: 7789, Title: "热门轮播间", UName: "热门轮播", AreaName: "游戏", LiveStatus: 2, Online: 1000},
		},
	}
	swap(t, &newBiliService, func(bili.Config) tvBiliService { return fb })
	swap(t, &newLiveHTTPClient, func(*netproxy.Resolver) *http.Client {
		return &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			u := req.URL.String()
			switch {
			case strings.HasPrefix(u, "https://mp.huya.com/cache.php?") && strings.Contains(u, "id=660000"):
				return huyaMobileRoomJSON("ON", "虎牙在播", "正在排位", "英雄联盟", "https://huyaimg.msstatic.com/live.jpg"), nil
			case strings.HasPrefix(u, "https://www.douyu.com/betard/9999"):
				return douyuBetardJSON(9999, 2, 0, "斗鱼下播", "下播休息", "娱乐", "https://rpic.douyucdn.cn/9999.jpg"), nil
			default:
				return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
		})}
	})

	c := startCore(t, Config{})
	adapter, err := c.mode(ModeLive)
	if err != nil {
		t.Fatal(err)
	}
	lm := adapter.(*liveMode)
	fs := lm.hub.Follows()

	// Hide built-in group "LOL" before importing a desktop backup that lists empty default/custom groups.
	if err := fs.DeleteGroup("LOL"); err != nil {
		t.Fatalf("DeleteGroup(LOL): %v", err)
	}

	backup := []byte(`{
		"schema": "yourown-live-backup-v1",
		"customGroups": ["LOL", "综合", "空分组"],
		"channels": [
			{"platform": "douyu", "roomId": "9999", "name": "斗鱼下播", "group": "综合"},
			{"platform": "bilibili", "roomId": "6", "name": "轮播主播", "group": "娱乐"},
			{"platform": "huya", "roomId": "660000", "name": "虎牙在播", "group": "LOL"}
		]
	}`)
	var imp BackupImportResult
	if code := call(t, c, "POST", "/api/v1/live/follows/backup", json.RawMessage(backup), &imp); code != http.StatusOK || imp.Added != 3 {
		t.Fatalf("import backup = HTTP %d %+v", code, imp)
	}

	// Channels must not resurrect hidden default group LOL or include empty "空分组".
	var chResp struct {
		Channels []ChannelTab `json:"channels"`
	}
	if code := call(t, c, "GET", "/api/v1/modes/live/channels", nil, &chResp); code != http.StatusOK {
		t.Fatalf("channels HTTP %d", code)
	}
	gotIDs := make([]string, 0, len(chResp.Channels))
	for _, tab := range chResp.Channels {
		gotIDs = append(gotIDs, tab.ID)
	}
	if slices.Contains(gotIDs, "group:LOL") {
		t.Fatalf("hidden default group LOL resurrected in channels: %v", gotIDs)
	}
	if slices.Contains(gotIDs, "group:空分组") {
		t.Fatalf("empty imported group 空分组 should not appear in channels: %v", gotIDs)
	}
	if slices.Contains(fs.CustomGroups(), "LOL") || slices.Contains(fs.CustomGroups(), "综合") {
		t.Fatalf("built-in default groups must not pollute customGroups: %v", fs.CustomGroups())
	}

	// All follows feed: live first (IsLive=true), replay second (IsLive=false), offline third (IsLive=false).
	var allFeed FeedPage
	if code := call(t, c, "GET", "/api/v1/modes/live/feed?channel=all", nil, &allFeed); code != http.StatusOK {
		t.Fatalf("feed all HTTP %d", code)
	}
	if len(allFeed.Items) != 3 {
		t.Fatalf("feed all len = %d, want 3", len(allFeed.Items))
	}
	liveCard, replayCard, offlineCard := allFeed.Items[0], allFeed.Items[1], allFeed.Items[2]
	if liveCard.ID != "huya:660000" || !liveCard.IsLive || liveCard.Extra["liveStatus"] != "live" || liveCard.Extra["state"] != "live" {
		t.Fatalf("live card = %+v, want huya:660000 IsLive=true liveStatus=live", liveCard)
	}
	if replayCard.ID != "bilibili:6" || replayCard.IsLive || replayCard.Extra["liveStatus"] != "replay" || !strings.Contains(replayCard.Badge, "轮播") {
		t.Fatalf("replay card = %+v, want bilibili:6 IsLive=false liveStatus=replay 轮播", replayCard)
	}
	if offlineCard.ID != "douyu:9999" || offlineCard.IsLive || offlineCard.Extra["liveStatus"] != "offline" || !strings.Contains(offlineCard.Badge, "未开播") {
		t.Fatalf("offline card = %+v, want douyu:9999 IsLive=false liveStatus=offline 未开播", offlineCard)
	}

	// Bilibili recommend feed also only marks LiveStatus==1 as IsLive=true.
	var recFeed FeedPage
	if code := call(t, c, "GET", "/api/v1/modes/live/feed?channel=rec_bili", nil, &recFeed); code != http.StatusOK {
		t.Fatalf("rec_bili HTTP %d", code)
	}
	if len(recFeed.Items) != 2 || !recFeed.Items[0].IsLive || recFeed.Items[1].IsLive || recFeed.Items[1].Extra["liveStatus"] != "replay" {
		t.Fatalf("rec_bili items = %+v", recFeed.Items)
	}
}

// #1110: Hongguo track feed folds multi-season dramas cleanly (never merging
// unrelated album_id=="0" dramas), computes unified watch status labels, and
// Detail exposes multi-season Routes with ResumeRouteID & ResumeEpisodeIndex.
func TestWave1HongguoTrackFoldingWatchStatusAndMultiSeasonDetailRoutes(t *testing.T) {
	cdn := fakeCDN(t)
	s1 := hg.Series{ID: "9001", AlbumID: "alb-90", Title: "长安诡事 第一季", EpisodeCount: 20}
	s2 := hg.Series{ID: "9002", AlbumID: "alb-90", Title: "长安诡事 第二季", EpisodeCount: 24}
	doneS1 := hg.Series{ID: "9101", AlbumID: "0", Title: "锦衣卫第一季", EpisodeCount: 10}
	doneS2 := hg.Series{ID: "9102", AlbumID: "0", Title: "锦衣卫第二季", EpisodeCount: 10}
	soloA := hg.Series{ID: "9201", AlbumID: "0", Title: "毫不相干甲", EpisodeCount: 12}
	soloB := hg.Series{ID: "9202", AlbumID: "0", Title: "毫不相干乙", EpisodeCount: 15}
	followedDone := hg.Series{ID: "9301", AlbumID: "alb-93", Title: "霜华记", EpisodeCount: 8}

	svc := &fakeHGMultiSeasonService{
		cdn: cdn.URL,
		seriesByID: map[string]hg.Series{
			s1.ID: s1, s2.ID: s2, soloA.ID: soloA,
		},
		episodesByID: map[string][]hg.Episode{
			s1.ID:    {{ID: "9001-e1", Index: 1, Duration: 90 * time.Second}, {ID: "9001-e2", Index: 2, Duration: 90 * time.Second}},
			s2.ID:    {{ID: "9002-e1", Index: 1, Duration: 90 * time.Second}, {ID: "9002-e2", Index: 2, Duration: 90 * time.Second}, {ID: "9002-e3", Index: 3, Duration: 90 * time.Second}},
			soloA.ID: {{ID: "9201-e1", Index: 1, Duration: 90 * time.Second}},
		},
		seasonsByID: map[string][]hg.Season{
			s1.ID: {
				{SeriesID: s1.ID, Title: s1.Title, Label: "第1季", EpisodeCount: 20, ReleaseStatus: hg.ReleaseFinished, Current: true},
				{SeriesID: s2.ID, Title: s2.Title, Label: "第2季", EpisodeCount: 24, ReleaseStatus: hg.ReleaseFinished},
			},
			s2.ID: {
				{SeriesID: s1.ID, Title: s1.Title, Label: "第1季", EpisodeCount: 20, ReleaseStatus: hg.ReleaseFinished},
				{SeriesID: s2.ID, Title: s2.Title, Label: "第2季", EpisodeCount: 24, ReleaseStatus: hg.ReleaseFinished, Current: true},
			},
		},
	}
	acct := &fakeHGSyncAccount{
		resvUpcoming: []hg.CloudReservation{
			{ItemID: "res-93", Series: hg.Series{ID: "reservation:93", AlbumID: "alb-93", Title: "霜华记 第二季", ReleaseStatus: hg.ReleaseUpcoming}},
		},
	}
	acct.signedIn.Store(true)
	swap(t, &newHGService, func(hg.Config) (hg.Service, error) { return svc, nil })
	swap(t, &newHGAccount, func(hg.Service, string) hgAccount { return acct })

	c := startCore(t, Config{})

	// Import a desktop-exported backup containing multi-season dramas + unrelated albumId="0" dramas.
	desktop, err := hg.NewHistoryStore(filepath.Join(t.TempDir(), "desktop-hg.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []hg.Series{s1, s2, doneS1, doneS2, soloA, soloB, followedDone} {
		if _, err := desktop.ToggleFavorite(s); err != nil {
			t.Fatal(err)
		}
	}
	// s1 finished (ep 20/20), s2 watching (ep 2/24 @ 35s) -> folded card should be "继续观看", active=s2!
	_ = desktop.RecordProgress(s1, hg.Episode{ID: "9001-e20", Index: 20, Duration: 90 * time.Second}, 90*time.Second)
	_ = desktop.RecordProgress(s2, hg.Episode{ID: "9002-e2", Index: 2, Duration: 90 * time.Second}, 35*time.Second)
	// doneS1 & doneS2 both finished -> folded by explicit title despite albumId="0", status="已看完"!
	_ = desktop.RecordProgress(doneS1, hg.Episode{ID: "9101-e10", Index: 10, Duration: 90 * time.Second}, 90*time.Second)
	_ = desktop.RecordProgress(doneS2, hg.Episode{ID: "9102-e10", Index: 10, Duration: 90 * time.Second}, 90*time.Second)
	// soloA & soloB unstarted with albumId="0" -> must stay SEPARATE with status="查看剧集"!
	// followedDone finished + upcoming reservation -> status="已看完", the reservation beside it (#1519).
	_ = desktop.RecordProgress(followedDone, hg.Episode{ID: "9301-e8", Index: 8, Duration: 90 * time.Second}, 90*time.Second)

	backupBytes, err := desktop.ExportBackup()
	if err != nil {
		t.Fatal(err)
	}
	var imp BackupImportResult
	if code := call(t, c, "POST", "/api/v1/hongguo/backup", json.RawMessage(backupBytes), &imp); code != http.StatusOK || imp.Added != 7 {
		t.Fatalf("hongguo import = HTTP %d %+v", code, imp)
	}

	var track FeedPage
	q := url.Values{"channel": {"track"}, "filter": {"track=favorites&fold=1"}}
	if code := call(t, c, "GET", "/api/v1/modes/hongguo/feed?"+q.Encode(), nil, &track); code != http.StatusOK {
		t.Fatalf("folded track HTTP %d", code)
	}
	// 7 entries fold into 5 dramas: 长安诡事 (2 seasons), 锦衣卫 (2 seasons), 毫不相干甲, 毫不相干乙, 霜华记.
	if len(track.Items) != 5 {
		t.Fatalf("folded track len = %d, want 5: %+v", len(track.Items), track.Items)
	}
	byTitle := map[string]MediaCard{}
	for _, it := range track.Items {
		byTitle[it.Title] = it
	}
	changan, ok := byTitle["长安诡事"]
	if !ok {
		t.Fatalf("missing folded 长安诡事: %+v", track.Items)
	}
	if changan.ID != s2.ID || changan.Badge != "共2季" || changan.Extra["watchStatus"] != "继续观看" || !strings.Contains(changan.Subtitle, "继续观看 · 第2集") {
		t.Fatalf("长安诡事 card = %+v", changan)
	}
	jinyi, ok := byTitle["锦衣卫"]
	if !ok {
		t.Fatalf("missing folded 锦衣卫: %+v", track.Items)
	}
	if jinyi.Badge != "共2季" || jinyi.Extra["watchStatus"] != "已看完" || !strings.Contains(jinyi.Subtitle, "已看完") {
		t.Fatalf("锦衣卫 card = %+v", jinyi)
	}
	if _, okA := byTitle["毫不相干甲"]; !okA {
		t.Fatalf("album_id=0 drama 毫不相干甲 was wrongly merged: %+v", track.Items)
	}
	if _, okB := byTitle["毫不相干乙"]; !okB {
		t.Fatalf("album_id=0 drama 毫不相干乙 was wrongly merged: %+v", track.Items)
	}
	if byTitle["毫不相干甲"].Extra["watchStatus"] != "查看剧集" || byTitle["毫不相干甲"].Subtitle != "查看剧集" {
		t.Fatalf("unstarted single drama card = %+v", byTitle["毫不相干甲"])
	}
	if byTitle["霜华记"].Extra["watchStatus"] != "已看完" || byTitle["霜华记"].Subtitle != "已看完 · 新季已预约" {
		t.Fatalf("reserved-next-season drama card = %+v", byTitle["霜华记"])
	}

	// Detail on multi-season drama returns one Route per playable season with ResumeRouteID pointing to s2.
	var multiDetail Detail
	if code := call(t, c, "GET", "/api/v1/modes/hongguo/detail?id="+s2.ID, nil, &multiDetail); code != http.StatusOK {
		t.Fatalf("multi detail HTTP %d", code)
	}
	if len(multiDetail.Routes) != 2 {
		t.Fatalf("multiDetail routes len = %d, want 2: %+v", len(multiDetail.Routes), multiDetail.Routes)
	}
	if multiDetail.Routes[0].ID != "season:9001" || multiDetail.Routes[0].Name != "第1季" || len(multiDetail.Routes[0].Episodes) != 2 {
		t.Fatalf("route 0 = %+v", multiDetail.Routes[0])
	}
	if multiDetail.Routes[1].ID != "season:9002" || multiDetail.Routes[1].Name != "第2季" || len(multiDetail.Routes[1].Episodes) != 3 {
		t.Fatalf("route 1 = %+v", multiDetail.Routes[1])
	}
	if multiDetail.ResumeRouteID != "season:9002" || multiDetail.ResumeEpisodeIndex != 1 {
		t.Fatalf("resume = route %q ep %d, want season:9002 ep 1", multiDetail.ResumeRouteID, multiDetail.ResumeEpisodeIndex)
	}

	// Single-season drama stays on 1 route.
	var singleDetail Detail
	if code := call(t, c, "GET", "/api/v1/modes/hongguo/detail?id="+soloA.ID, nil, &singleDetail); code != http.StatusOK {
		t.Fatalf("single detail HTTP %d", code)
	}
	if len(singleDetail.Routes) != 1 || singleDetail.ResumeRouteID != hgRoute {
		t.Fatalf("single detail routes = %+v, resume=%q", singleDetail.Routes, singleDetail.ResumeRouteID)
	}

	// Playing via season route ID switches cleanly to that season's series ID.
	sess, _ := playAndFetch(t, c, PlayRequest{Source: ModeHongguo, ID: s1.ID, RouteID: "season:" + s2.ID, EpisodeIndex: 2})
	if sess.ID != s2.ID || sess.CurrentEpisodeIndex != 2 {
		t.Fatalf("season route play = id %q ep %d, want %q ep 2", sess.ID, sess.CurrentEpisodeIndex, s2.ID)
	}
}

func TestWave1HongguoLocalSiblingSeasonsFallbackOnDetail(t *testing.T) {
	svc := &fakeHGMultiSeasonService{
		seriesByID: map[string]hg.Series{
			"9501": {ID: "9501", Title: "山河令 第一季", EpisodeCount: 10},
			"9502": {ID: "9502", Title: "山河令 第二季", EpisodeCount: 12},
		},
		episodesByID: map[string][]hg.Episode{
			"9501": {{ID: "9501-1", Index: 1}},
			"9502": {{ID: "9502-1", Index: 1}, {ID: "9502-2", Index: 2}},
		},
		// Upstream Seasons() returns empty to simulate offline/imported backup without upstream season list.
		seasonsByID: map[string][]hg.Season{},
	}
	swap(t, &newHGService, func(hg.Config) (hg.Service, error) { return svc, nil })
	c := startCore(t, Config{})
	adapter, err := c.mode(ModeHongguo)
	if err != nil {
		t.Fatal(err)
	}
	h := adapter.(*hongguoMode)
	_, _ = h.hist.ToggleFavorite(hg.Series{ID: "9501", Title: "山河令 第一季", EpisodeCount: 10})
	_, _ = h.hist.ToggleFavorite(hg.Series{ID: "9502", Title: "山河令 第二季", EpisodeCount: 12})

	d, err := h.Detail(context.Background(), DetailQuery{ID: "9501"})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Routes) != 2 || d.Routes[0].ID != "season:9501" || d.Routes[1].ID != "season:9502" {
		t.Fatalf("local sibling seasons detail routes = %+v", d.Routes)
	}
}
