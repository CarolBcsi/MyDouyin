package dy

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type dramaMockRT func(*http.Request) (*http.Response, error)

func (f dramaMockRT) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newDramaTestClient(t *testing.T, fn func(*http.Request) string) *Client {
	t.Helper()
	tr := &http.Transport{}
	tr.RegisterProtocol("https", dramaMockRT(func(r *http.Request) (*http.Response, error) {
		body := `{}`
		if r.URL.Path != "/ttwid/union/register/" {
			body = fn(r)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}))
	c, err := NewAt(t.TempDir(), tr)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SaveCookies(nil)
	return c
}

func TestDramaCreatorSeriesPaginationAndEmpty(t *testing.T) {
	t.Parallel()
	c := newDramaTestClient(t, func(r *http.Request) string {
		if r.URL.Path != "/aweme/v1/web/series/list/" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("sec_user_id") == "sec_empty" {
			return `{"status_code":0,"cursor":0,"has_more":0,"series_infos":[]}`
		}
		if q.Get("cursor") == "0" {
			return `{"status_code":0,"cursor":20,"has_more":1,"series_infos":[{"series_id":"s1","series_name":"霸总归来","desc":"爽剧","cover_url":{"url_list":["https://img/s1.jpg"]},"author":{"nickname":"剧场号","sec_uid":"sec_a"},"stats":{"updated_to_episode":60,"total_episode":60,"play_vv":980000},"status":{"status_desc":"已完结","is_finished":1}},{"series_id":"s1","series_name":"重复应去重"}]}`
		}
		return `{"status_code":0,"cursor":40,"has_more":0,"series_infos":[{"series_id":"s2","series_name":"穿越逆袭","cover_url":{"url_list":["https://img/s2.jpg"]},"author":{"nickname":"剧场号","sec_uid":"sec_a"},"stat":{"updated_to_episode":12,"total_episode":30},"status":{"status_desc":"更新中"}}]}`
	})
	p := c.CreatorSeries("sec_a")
	p1, err := p()
	if err != nil || len(p1) != 1 || p1[0].ID != "s1" || p1[0].Total != 60 || !p1[0].Finished || p1[0].Plays != 980000 {
		t.Fatalf("p1=%+v err=%v", p1, err)
	}
	p2, err := p()
	if err != nil || len(p2) != 1 || p2[0].ID != "s2" || p2[0].Updated != 12 || p2[0].Finished {
		t.Fatalf("p2=%+v err=%v", p2, err)
	}
	if p3, err := p(); err != nil || len(p3) != 0 {
		t.Fatalf("p3=%+v err=%v", p3, err)
	}
	if empty, err := c.CreatorSeries("sec_empty")(); err != nil || len(empty) != 0 {
		t.Fatalf("empty=%+v err=%v", empty, err)
	}
}

func TestDramaCreatorDramasFallsBackToMixes(t *testing.T) {
	t.Parallel()
	c := newDramaTestClient(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/aweme/v1/web/series/list/":
			return `{"status_code":0,"cursor":0,"has_more":0,"series_infos":[]}`
		case "/aweme/v1/web/mix/list/":
			return `{"status_code":0,"cursor":0,"has_more":0,"mix_infos":[{"mix_id":"m7","mix_name":"重生短剧合集","cover_url":{"url_list":["https://img/m7.jpg"]},"author":{"nickname":"作者","sec_uid":"sec_b"},"statis":{"updated_to_episode":18,"total_episode":20,"play_vv":50000}}]}`
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
			return ""
		}
	})
	items, err := c.CreatorDramas("sec_b")()
	if err != nil || len(items) != 1 || items[0].ID != "m7" || items[0].Kind != DramaKindMix || items[0].Updated != 18 {
		t.Fatalf("items=%+v err=%v", items, err)
	}
}

func TestDramaSeriesEpisodesAndSeriesInfoVideoParse(t *testing.T) {
	t.Parallel()
	c := newDramaTestClient(t, func(r *http.Request) string {
		if r.URL.Path != "/aweme/v1/web/series/aweme/" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		if r.URL.Query().Get("cursor") == "0" {
			return `{"status_code":0,"cursor":1,"has_more":1,"aweme_list":[{"aweme_id":"ep1","desc":"第一集开局","author":{"nickname":"剧场号","sec_uid":"sec_a"},"video":{"duration":60000,"cover":{"url_list":["https://img/e1.jpg"]},"play_addr":{"url_list":["https://www.douyin.com/aweme/v1/play/?video_id=e1"]}},"series_info":{"series_id":"s1","series_name":"霸总归来","stats":{"current_episode":1,"updated_to_episode":2}}}]}`
		}
		return `{"status_code":0,"cursor":2,"has_more":0,"aweme_list":[{"aweme_id":"ep2","desc":"第二集反转","author":{"nickname":"剧场号","sec_uid":"sec_a"},"video":{"duration":65000,"cover":{"url_list":["https://img/e2.jpg"]},"play_addr":{"url_list":["https://www.douyin.com/aweme/v1/play/?video_id=e2"]}}}]}`
	})
	epPager := c.DramaEpisodes(Drama{ID: "s1", Kind: DramaKindSeries, Title: "霸总归来", Updated: 2})
	p1, err := epPager()
	if err != nil || len(p1) != 1 || p1[0].ID != "ep1" || p1[0].Mix.ID != "s1" || p1[0].Mix.Episode != 1 || !p1[0].Mix.IsSeries {
		t.Fatalf("p1=%+v err=%v", p1, err)
	}
	p2, err := epPager()
	if err != nil || len(p2) != 1 || p2[0].ID != "ep2" || p2[0].Mix.Name != "霸总归来" || p2[0].Mix.Episode != 2 || !p2[0].Mix.IsSeries {
		t.Fatalf("p2=%+v err=%v", p2, err)
	}
	if p3, err := epPager(); err != nil || len(p3) != 0 {
		t.Fatalf("p3=%+v err=%v", p3, err)
	}
}
