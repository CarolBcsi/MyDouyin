package dy

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestCollectMixAPI(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	w := &fakeWeb{replies: []string{reply(`{"status_code":0}`)}}
	c := &Client{}
	c.SetWeb(w)

	if err := c.CollectMix("", true); err == nil {
		t.Fatal("empty mixID should return error")
	}
	if len(w.scripts) != 0 {
		t.Fatalf("empty mixID should not invoke web eval: %d", len(w.scripts))
	}

	if err := c.CollectMix("m7788", true); err != nil {
		t.Fatalf("CollectMix(true): %v", err)
	}
	if len(w.scripts) != 1 ||
		!strings.Contains(w.scripts[0], "/aweme/v1/web/mix/collect/") ||
		!strings.Contains(w.scripts[0], `action=1\u0026mix_id=m7788`) {
		t.Fatalf("unexpected collect script: %q", w.scripts)
	}

	w.scripts = nil
	if err := c.CollectMix("m7788", false); err != nil {
		t.Fatalf("CollectMix(false): %v", err)
	}
	if len(w.scripts) != 1 ||
		!strings.Contains(w.scripts[0], "/aweme/v1/web/mix/collect/") ||
		!strings.Contains(w.scripts[0], `action=0\u0026mix_id=m7788`) {
		t.Fatalf("unexpected uncollect script: %q", w.scripts)
	}

	w.replies, w.scripts = []string{reply(`{"status_code":8,"status_msg":"用户未登录"}`)}, nil
	if err := c.CollectMix("m7788", true); !errors.Is(err, ErrNeedLogin) {
		t.Fatalf("expected ErrNeedLogin, got %v", err)
	}
}

func TestCollectedMixesParsesStatisProgressAndUpdates(t *testing.T) {
	t.Parallel()
	c, _ := fakeDouyin(func(r *http.Request) string {
		if r.URL.Path != "/aweme/v1/web/mix/listcollection/" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		return `{"status_code":0,"cursor":0,"has_more":0,"mix_infos":[
			{"mix_id":"m1","mix_name":"追更合集","cover_url":{"url_list":["https://img/m1.jpg"]},"author":{"nickname":"创作者A","sec_uid":"secA"},"statis":{"updated_to_episode":10,"total_episode":12,"current_episode":4,"has_updated_episode":3}},
			{"mix_id":"m2","mix_name":"已看合集","cover_url":{"url_list":["https://img/m2.jpg"]},"author":{"nickname":"创作者B","sec_uid":"secB"},"statis":{"updated_to_episode":6,"total_episode":6,"watched_episode":6}}
		]}`
	})
	ms, err := c.CollectedMixes()()
	if err != nil {
		t.Fatalf("CollectedMixes: %v", err)
	}
	if len(ms) != 2 {
		t.Fatalf("got %d mixes, want 2", len(ms))
	}
	if ms[0].ID != "m1" || ms[0].Updated != 10 || ms[0].Total != 12 || ms[0].CurrentEpisode != 4 || ms[0].HasUpdatedEpisode != 3 {
		t.Fatalf("unexpected mix 0: %+v", ms[0])
	}
	if ms[1].ID != "m2" || ms[1].Updated != 6 || ms[1].Total != 6 || ms[1].CurrentEpisode != 6 {
		t.Fatalf("unexpected mix 1: %+v", ms[1])
	}
}
