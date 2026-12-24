package dy

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCollectMusic1481(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	w := &fakeWeb{replies: []string{reply(`{"status_code":0}`)}}
	c := &Client{}
	c.SetWeb(w)
	if err := c.CollectMusic(" ", true); err == nil || len(w.scripts) != 0 {
		t.Fatalf("no ID: err %v, %d scripts", err, len(w.scripts))
	}
	for on, action := range map[bool]string{true: "1", false: "0"} {
		w.scripts = nil
		if err := c.CollectMusic("77", on); err != nil {
			t.Fatal(err)
		}
		if len(w.scripts) != 1 || !strings.Contains(w.scripts[0], "/aweme/v1/web/music/collect/") ||
			!strings.Contains(w.scripts[0], `action=`+action+`\u0026music_id=77\u0026type=`+action) ||
			!strings.Contains(w.scripts[0], notSignedJS) {
			t.Fatalf("collect %v sent %q", on, w.scripts)
		}
	}
	w.replies = []string{reply(`{"status_code":8}`)}
	if err := c.CollectMusic("77", true); !errors.Is(err, ErrNeedLogin) {
		t.Fatalf("signed out: %v", err)
	}
}

func TestCollectedMusicPages1481(t *testing.T) {
	var cursors []string
	c, _ := fakeDouyin(func(r *http.Request) string {
		if r.Method != "GET" || r.URL.Path != "/aweme/v1/web/music/listcollection/" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		cursors = append(cursors, r.URL.Query().Get("cursor"))
		if len(cursors) == 1 {
			return `{"status_code":0,"cursor":20,"has_more":1,"mc_list":[
				{"id":7716861979730447144,"id_str":"7716861979730447144","title":"晚风 (Remix)","author":"阿木","duration":71,"status":1,"collect_stat":1,
				 "play_url":{"url_list":["https://a.example/1.mp3","https://b.example/1.mp3"]},"cover_medium":{"url_list":["https://img.example/1.jpg"]}},
				{"mid":"2","title":"下架的歌","owner_nickname":"小舟","status":0,"play_url":{"url_list":["https://a.example/2.mp3"]}}]}`
		}
		return `{"status_code":0,"cursor":40,"has_more":0,"mc_list":[{"mid":"2"},{"mid":"3","title":"第三首"}]}`
	})
	next := c.CollectedMusic()
	first, err := next()
	if err != nil || len(first) != 2 {
		t.Fatalf("first page %+v, %v", first, err)
	}
	if m := first[0]; m.ID != "7716861979730447144" || m.Title != "晚风 (Remix)" || m.Author != "阿木" || m.Duration != 71*time.Second ||
		!m.Collected || m.Cover != "https://img.example/1.jpg" || !slices.Equal(m.URLs, []string{"https://a.example/1.mp3", "https://b.example/1.mp3"}) {
		t.Fatalf("first music %+v", m)
	}
	if m := first[1]; m.ID != "2" || m.Author != "小舟" || len(m.URLs) != 0 || !m.Collected {
		t.Fatalf("music taken down %+v", m)
	}
	second, err := next()
	if err != nil || len(second) != 1 || second[0].ID != "3" {
		t.Fatalf("second page %+v, %v", second, err)
	}
	if end, err := next(); err != nil || len(end) != 0 || !slices.Equal(cursors, []string{"0", "20"}) {
		t.Fatalf("end %+v, %v; cursors %v", end, err, cursors)
	}
}

func TestVideoCarriesItsMusic1481(t *testing.T) {
	var list []aweme
	err := json.Unmarshal([]byte(`[{"aweme_id":"1","music":{"id_str":"9","title":"原声","author":"甲","duration":12,"status":1,"collect_stat":1,"play_url":{"url_list":["https://a.example/9.mp3"]}},
		"video":{"play_addr":{"url_list":["https://cdn.example/aweme/v1/play/?1"]}}}]`), &list)
	if err != nil {
		t.Fatal(err)
	}
	vs := videos(list)
	if len(vs) != 1 || vs[0].Music.ID != "9" || vs[0].Music.Title != "原声" || !vs[0].Music.Collected || len(vs[0].Music.URLs) != 1 {
		t.Fatalf("video %+v", vs)
	}
}
