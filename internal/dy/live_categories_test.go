package dy

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"douyin/internal/sign"
)

func TestLiveCategoriesSSR(t *testing.T) {
	t.Parallel()
	const data = `"categoryData": [{"partition":{"id_str":"103","type":4,"title":"游戏"},"sub_partition":[{"partition":{"id_str":"1234","type":1,"title":"新游戏"}}]}]`
	for _, payload := range []string{data, strings.ReplaceAll(data, `"`, `\"`)} {
		tree := parseLiveCategories([]byte(`<script>push({` + payload + `,"more":[]})</script>`))
		if len(tree) != 1 || tree[0].Partition.ID != "103" || len(tree[0].Children) != 1 || tree[0].Children[0].Partition != (LivePartition{"1234", 1, "新游戏"}) {
			t.Fatalf("unexpected SSR categories: %+v", tree)
		}
	}
	for _, broken := range []string{"", `"categoryData":[]`, `"categoryData":[{"unknown":1}]`} {
		tree := parseLiveCategories([]byte(broken))
		if len(tree) < 8 || tree[2].Partition.Title != "游戏" || len(tree[2].Children) == 0 || tree[2].Children[0].Partition.Title != "三角洲行动" {
			t.Fatalf("missing fallback for %q: %+v", broken, tree)
		}
	}
}

func TestLivePartitionRooms(t *testing.T) {
	t.Parallel()
	const card = `{"web_rid":"789","room":{"id_str":"%s","status":2,"title":"对局","owner":{"nickname":"主播"},"stream_url":{"hls_pull_url":"https://live.test/room.m3u8"}}}`
	var offsets []string
	c := &Client{signer: sign.New(ua), http: &http.Client{Transport: livePollTransport(func(req *http.Request) (*http.Response, error) {
		q := req.URL.Query()
		if req.URL.Host != "live.douyin.com" || req.URL.Path != "/webcast/web/partition/detail/room/v2/" || q.Get("a_bogus") == "" || !strings.Contains(req.Header.Get("Cookie"), "ttwid=") || req.Referer() != "https://live.douyin.com/categorynew/4_103_1_1010017" {
			t.Fatal("expected signed live category request with live cookie and category referer")
		}
		for k, want := range map[string]string{"partition": "1010017", "partition_type": "1", "count": "15", "req_from": "2", "aid": "6383", "live_id": "1", "device_platform": "web", "language": "zh-CN", "app_name": "douyin_web"} {
			if q.Get(k) != want {
				t.Fatalf("%s = %q, want %q", k, q.Get(k), want)
			}
		}
		offsets = append(offsets, q.Get("offset"))
		cards := fmt.Sprintf(card, "111")
		if len(offsets) > 1 {
			cards += `,` + fmt.Sprintf(card, "222")
		}
		body := `{"status_code":0,"data":{"offset":15,"data":[` + cards + `,{"room":{"status":4}}]}}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	c.login.Store(&login{cookie: "ttwid=test"})
	next := c.LivePartitionRooms(LivePartition{"103", 4, "游戏"}, LivePartition{"1010017", 1, "无畏契约"})
	for _, id := range []string{"live:111", "live:222"} {
		vs, err := next()
		if err != nil || len(vs) != 1 || vs[0].ID != id || vs[0].Desc != "对局" || vs[0].Author != "主播" || vs[0].Live == nil || vs[0].Live.HLS != "https://live.test/room.m3u8" || vs[0].Live.WebRID != "789" {
			t.Fatalf("want one playable %s, got %+v, %v", id, vs, err)
		}
	}
	if vs, err := next(); err != nil || len(vs) != 0 || strings.Join(offsets, ",") != "0,15" {
		t.Fatalf("unexpected pagination: %v, %v", offsets, err)
	}
}
