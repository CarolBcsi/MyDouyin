package tvbox

import (
	"slices"
	"testing"
)

// #1514: what a pasted text or a file names as subscriptions.
func TestListSubscriptions(t *testing.T) {
	t.Parallel()
	two := []ListedSubscription{{"甲", "https://a.example/tv.json"}, {"乙", "http://b.example/m"}}
	for _, tc := range []struct {
		name, text string
		want       []ListedSubscription
	}{
		{"urls", `{"urls":[{"name":"甲","url":"https://a.example/tv.json"},{"name":"乙","url":"http://b.example/m"}]}`, two},
		{"storeHouse", `{"storeHouse":[{"sourceName":"甲","sourceUrl":"https://a.example/tv.json"},{"sourceName":"乙","sourceUrl":"http://b.example/m"}]}`, two},
		{"BOM and comments", "\ufeff{\n// 多仓\n\"urls\":[{\"name\":\"甲\",\"url\":\"https://a.example/tv.json\"}, /* x */ {\"name\":\"乙\",\"url\":\"http://b.example/m\"}]}", two},
		{"array", `[{"name":"甲","url":"https://a.example/tv.json"},{"name":"乙","url":"http://b.example/m"}]`, two},
		{"array of addresses", `["https://a.example/tv.json", 3, "./b.json"]`, []ListedSubscription{{"", "https://a.example/tv.json"}}},
		{"one address", "  https://a.example/tv.json\n", []ListedSubscription{{"", "https://a.example/tv.json"}}},
		{"lines", "# 我的源\r\n甲,https://a.example/tv.json\r\n\r\n乙 http://b.example/m\r\n", two},
		{"name after or above", "https://a.example/tv.json 甲\n乙：\nhttp://b.example/m", two},
		{"several on a line", "甲 https://a.example/tv.json 乙 http://b.example/m", two},
		{"a site's bare address", "https://c.example/api.php/provide/vod", []ListedSubscription{{"", "https://c.example/api.php/provide/vod"}}},
		{"a TVBox config", `{"sites":[{"key":"a","api":"https://c.example/api"}],"urls":[]}`, nil},
		{"lives alone", `{"lives":[{"name":"直播","url":"https://c.example/l.txt"}]}`, nil},
		{"an array of sites", `[{"name":"甲","api":"https://c.example/api.php/provide/vod"}]`, nil},
		{"lines of sites", "甲|https://c.example/api.php/provide/vod\n乙|https://d.example/api.php/provide/vod", nil},
		{"a playlist", "#EXTM3U\n#EXTINF:-1,CCTV-1\nhttp://e.example/1.m3u8", nil},
		{"a TXT playlist", "央视,#genre#\nCCTV-1,http://e.example/1.m3u8", nil},
		{"broken JSON", `{"urls":[`, nil},
		{"words", "没有地址", nil},
	} {
		if got := ListSubscriptions(tc.text); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
