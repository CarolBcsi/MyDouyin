package app

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"douyin/internal/dy"
)

type dyDramaAppMockRT func(*http.Request) (*http.Response, error)

func (f dyDramaAppMockRT) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newDyDramaAppClient(t *testing.T, fn func(*http.Request) string) *dy.Client {
	t.Helper()
	tr := &http.Transport{}
	tr.RegisterProtocol("https", dyDramaAppMockRT(func(r *http.Request) (*http.Response, error) {
		body := `{}`
		if r.URL.Path != "/ttwid/union/register/" {
			body = fn(r)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}))
	c, err := dy.NewAt(t.TempDir(), tr)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SaveCookies(nil)
	return c
}

func TestDyCreatorDramaTabAndEpisodePlayback(t *testing.T) {
	t.Parallel()
	client := newDyDramaAppClient(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/aweme/v1/web/series/list/":
			if r.URL.Query().Get("sec_user_id") == "sec_empty" {
				return `{"status_code":0,"cursor":0,"has_more":0,"series_infos":[]}`
			}
			return `{"status_code":0,"cursor":0,"has_more":0,"series_infos":[{"series_id":"s99","series_name":"总裁重生记","cover_url":{"url_list":["https://img/s99.jpg"]},"author":{"nickname":"剧场号","sec_uid":"sec_drama"},"stats":{"updated_to_episode":60,"total_episode":60,"play_vv":120000},"status":{"status_desc":"已完结","is_finished":1}}]}`
		case "/aweme/v1/web/mix/list/":
			if r.URL.Query().Get("sec_user_id") == "sec_drama" {
				return `{"status_code":0,"cursor":0,"has_more":0,"mix_infos":[{"mix_id":"m7","mix_name":"片场花絮","author":{"nickname":"剧场号","sec_uid":"sec_drama"},"statis":{"updated_to_episode":2}}]}`
			}
			return `{"status_code":0,"cursor":0,"has_more":0,"mix_infos":[]}`
		case "/aweme/v1/web/mix/aweme/":
			return `{"status_code":0,"cursor":2,"has_more":0,"aweme_list":[{"aweme_id":"m_ep1","desc":"花絮第一集","video":{"duration":45000,"play_addr":{"url_list":["https://www.douyin.com/aweme/v1/play/?video_id=m1"]}},"mix_info":{"mix_id":"m7","mix_name":"片场花絮","statis":{"current_episode":1,"updated_to_episode":2}}}]}`
		case "/aweme/v1/web/series/aweme/":
			return `{"status_code":0,"cursor":2,"has_more":0,"aweme_list":[{"aweme_id":"v_ep1","desc":"第一集 豪门开局","author":{"nickname":"剧场号","sec_uid":"sec_drama"},"video":{"duration":45000,"cover":{"url_list":["https://img/e1.jpg"]},"play_addr":{"url_list":["https://www.douyin.com/aweme/v1/play/?video_id=e1"]}},"series_info":{"series_id":"s99","series_name":"总裁重生记","stats":{"current_episode":1,"updated_to_episode":60}}},{"aweme_id":"v_ep2","desc":"第二集 绝地反击","author":{"nickname":"剧场号","sec_uid":"sec_drama"},"video":{"duration":48000,"cover":{"url_list":["https://img/e2.jpg"]},"play_addr":{"url_list":["https://www.douyin.com/aweme/v1/play/?video_id=e2"]}}}]}`
		default:
			return `{"status_code":0}`
		}
	})
	works := &page{title: "@剧场号", user: &dy.User{ID: "sec_drama", UID: "88", Name: "剧场号"}, authorID: "sec_drama", grid: true, done: true}
	a := withRoots(&app{pages: []*page{stub("推荐", 1), works}, c: client, posted: make(chan func(), 32)})
	tt := newTesterSized(a, 1200, 960)
	tt.Frame()
	tt.Frame()

	// An author with 短剧 has their 合集 beside them (#1470).
	click(t, tt, "合集")
	waitUntil(t, a, tt, "creator mixes loaded", func() bool { return tt.HasText("片场花絮") })
	if tt.HasText("总裁重生记") {
		t.Fatal("合集 lists the author's 短剧")
	}
	click(t, tt, "片场花絮")
	waitUntil(t, a, tt, "mix episodes loaded", func() bool { return tt.HasText("花絮第一集") })
	a.back()
	tt.Frame()

	if err := tt.Click("短剧"); err != nil {
		t.Fatalf("click 短剧 tab: %v", err)
	}
	waitUntil(t, a, tt, "creator dramas loaded", func() bool { return tt.HasText("总裁重生记") && tt.HasText("全 60 集") })

	if err := tt.Click("总裁重生记"); err != nil {
		t.Fatalf("click drama card: %v", err)
	}
	waitUntil(t, a, tt, "drama episodes loaded", func() bool {
		return a.cur().dramaMeta != nil && len(a.cur().list) == 2 && tt.HasText("从第 1 集播放")
	})
	if !a.cur().ordered() || a.cur().list[0].v.Mix.Episode != 1 || a.cur().list[1].v.Mix.Episode != 2 || !a.cur().list[0].v.Mix.IsSeries {
		t.Fatalf("unexpected episode metadata: ep0=%+v ep1=%+v", a.cur().list[0].v.Mix, a.cur().list[1].v.Mix)
	}
	ready(t, a.cur().list[0])
	defer a.cur().list[0].vp.Close()
	if err := tt.Click("从第 1 集播放"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.cur().plays() || a.shownVideo() != a.cur().list[0] {
		t.Fatal("drama episode did not start playing in Douyin player")
	}

	emptyWorks := &page{title: "@新作者", user: &dy.User{ID: "sec_empty", Name: "新作者"}, authorID: "sec_empty", grid: true, done: true}
	a.open(emptyWorks)
	tt.Frame()
	if err := tt.Click("短剧"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, a, tt, "empty creator dramas", func() bool { return tt.HasText("该作者暂无短剧") })
	click(t, tt, "合集")
	waitUntil(t, a, tt, "empty creator mixes", func() bool { return tt.HasText("该作者暂无合集") })
}

func TestDyDramaDockReuseAndSavedTab(t *testing.T) {
	t.Parallel()
	dramaCount := 0
	for _, id := range dyDockCatalog.order {
		if dyDockCatalog.byID[id].label == "短剧" {
			dramaCount++
		}
	}
	if dramaCount != 1 {
		t.Fatalf("dyDockCatalog has %d 短剧 entries, want 1", dramaCount)
	}
	client := newDyDramaAppClient(t, func(r *http.Request) string {
		if r.URL.Path == "/aweme/v1/web/mix/listcollection/" {
			return `{"status_code":0,"cursor":0,"has_more":0,"mix_infos":[{"mix_id":"cm1","mix_name":"已收藏热剧","cover_url":{"url_list":["https://img/cm1.jpg"]},"author":{"nickname":"制片人","sec_uid":"sec_p"},"statis":{"updated_to_episode":15,"total_episode":30}}]}`
		}
		return `{"status_code":0}`
	})
	dramaPage := &page{title: "短剧", grid: true, done: true}
	a := withRoots(&app{pages: []*page{dramaPage}, drama: dramaPage, c: client, signedIn: true, posted: make(chan func(), 32)})
	tt := newTesterSized(a, 1200, 960)
	tt.Frame()
	if !tt.HasText("小剧场推荐") || !tt.HasText("我的收藏短剧") {
		t.Fatalf("drama browse page missing sub-tabs: %q", tt.Texts())
	}
	if err := tt.Click("我的收藏短剧"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, a, tt, "saved dramas loaded", func() bool { return tt.HasText("已收藏热剧") && tt.HasText("更新至 15 集") })
}
