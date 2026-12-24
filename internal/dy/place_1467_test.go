package dy

import (
	"encoding/json"
	"testing"
)

// #1467: a video carries the region Douyin names in ip_attribution, which is
// null in what a guest reads.
func TestVideosPlace(t *testing.T) {
	t.Parallel()
	const play = `"video":{"play_addr":{"url_list":["https://www.douyin.com/aweme/v1/play/?video_id=v"]}}`
	var r awemeList
	if err := json.Unmarshal([]byte(`{"status_code":0,"aweme_list":[
		{"aweme_id":"1","ip_attribution":"上海",`+play+`},
		{"aweme_id":"2","ip_attribution":"IP属地：广东",`+play+`},
		{"aweme_id":"3","ip_attribution":null,"city":"110000",`+play+`},
		{"aweme_id":"4",`+play+`}]}`), &r); err != nil {
		t.Fatal(err)
	}
	vs := videos(r.List)
	if len(vs) != 4 {
		t.Fatalf("%d videos", len(vs))
	}
	for i, want := range []string{"上海", "广东", "", ""} {
		if vs[i].Place != want {
			t.Errorf("video %d posted from %q, want %q", i+1, vs[i].Place, want)
		}
	}
}
