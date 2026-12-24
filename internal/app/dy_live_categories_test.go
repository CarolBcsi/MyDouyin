package app

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"douyin/internal/dy"
)

type liveCategoryTransport struct{}

func (liveCategoryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body := ""
	switch req.URL.Path {
	case "/":
		body = `<script>{"categoryData":[{"partition":{"id_str":"101","type":4,"title":"聊天"}},{"partition":{"id_str":"103","type":4,"title":"游戏"},"sub_partition":[{"partition":{"id_str":"1011032","type":1,"title":"三角洲行动"}},{"partition":{"id_str":"456","type":1,"title":"新游戏"}}]}]}</script>`
	case "/webcast/web/partition/detail/room/v2/":
		q := req.URL.Query()
		body = fmt.Sprintf(`{"data":{"data":[{"room":{"id_str":"123","status":2,"title":"房间 %s-%s","owner":{"nickname":"测试主播"},"stream_url":{"hls_pull_url":"https://live.test/room.m3u8"}}}]}}`, q.Get("partition_type"), q.Get("partition"))
	default:
		return nil, fmt.Errorf("unexpected path %s", req.URL.Path)
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Set-Cookie": {"ttwid=test"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestLiveCategoryNavigation(t *testing.T) {
	t.Parallel()
	tr := &http.Transport{}
	tr.RegisterProtocol("https", liveCategoryTransport{})
	client, err := dy.NewAt(t.TempDir(), tr)
	if err != nil {
		t.Fatal(err)
	}
	a := withRoots(&app{c: client, pages: []*page{stub("推荐", 1)}, posted: make(chan func(), 16)})
	a.live = &page{title: "直播", grid: true, liveOnly: true, covers: liveCovers, done: true}
	tt := newTester(a)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	click("直播")
	if tt.HasText("三角洲行动") {
		t.Fatal("subcategories shown before choosing a category")
	}
	click("游戏")
	waitUntil(t, a, tt, "game list and game rooms", func() bool { return tt.HasText("新游戏") && tt.HasText("房间 4-103") })
	if !tt.HasText("三角洲行动") {
		t.Fatal("missing game chips")
	}
	click("聊天")
	waitUntil(t, a, tt, "chat rooms", func() bool { return tt.HasText("房间 4-101") })
	click("搜索直播分区")
	tt.Type("三角")
	tt.Frame()
	if !tt.HasText("三角洲行动") || tt.HasText("新游戏") {
		t.Fatalf("search results: %q", tt.Texts())
	}
	click("三角洲行动")
	waitUntil(t, a, tt, "selected game rooms", func() bool { return tt.HasText("房间 1-1011032") })
	if tt.HasText("房间 4-101") || !tt.HasText("新游戏") || len(a.live.list) != 1 || a.live.list[0].v.Live == nil {
		t.Fatalf("wrong grid: %q", tt.Texts())
	}
	click("射击游戏")
	waitUntil(t, a, tt, "rooms of a group of games", func() bool { return tt.HasText("房间 1-1") })
	click("CSGO")
	waitUntil(t, a, tt, "rooms of a game in the group", func() bool { return tt.HasText("房间 1-1010003") })
	if !tt.HasText("新游戏") || !tt.HasText("绝地求生") {
		t.Fatalf("the levels above CSGO are gone: %q", tt.Texts())
	}
	click("搜索直播分区")
	tt.Type("三角")
	tt.Frame()
	click("三角洲行动")
	waitUntil(t, a, tt, "game rooms again", func() bool { return tt.HasText("房间 1-1011032") })
	a.live.list[0].loading = true // keep the test from opening a real media decoder
	click("房间 1-1011032")
	if !a.live.plays() || tt.HasText("三角洲行动") {
		t.Fatal("card did not open the live player")
	}
}
