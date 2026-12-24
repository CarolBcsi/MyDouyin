package core

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"douyin/internal/plugin"
)

// #1387: the phones get 小红书's 关注 from the plugin alone: the people followed
// as its filter, and the notes of the one picked.
func TestXHSFollowChannelOnPhones1387(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q, data := r.URL.Query(), `{}`
		switch r.URL.Path {
		case "/api/sns/web/v2/user/me":
			data = `{"guest":true,"user_id":"g1"}`
			if strings.Contains(r.Header.Get("Cookie"), "web_session=s1") {
				data = `{"user_id":"u42","nickname":"me"}`
			}
		case "/api/sns/web/v1/user/followings/self":
			data = `{"has_more":false,"user_list":[{"user_id":"a0","xsec_token":"T0=","nickname":"甲"},{"user_id":"a1","xsec_token":"T1=","nickname":"乙"}]}`
		case "/api/sns/web/v1/user_posted":
			data = `{"has_more":false,"notes":[{"note_id":"66f000000000000000000009","xsec_token":"T=","type":"normal","display_title":"` + q.Get("user_id") + q.Get("xsec_token") + `"}]}`
		}
		_, _ = w.Write([]byte(`{"code":0,"success":true,"data":` + data + `}`))
	}))
	defer srv.Close()
	reg, err := plugin.NewRegistry(plugin.RegistryOptions{PluginsDir: t.TempDir(), ProfileDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer reg.Close()
	b, _ := plugin.BuiltinBundle("xhs")
	m, err := reg.Install(b)
	if err != nil {
		t.Fatal(err)
	}
	inst, err := reg.NewInstance("xhs", plugin.RuntimeConfig{BaseURL: srv.URL, Direct: true})
	if err != nil {
		t.Fatal(err)
	}
	c := startCore(t, Config{EnableRemoteWeb: true})
	c.Plugins().RegisterCustom(m, func(plugin.Manifest, plugin.RuntimeConfig, *plugin.HistoryStore) (plugin.Instance, error) {
		return inst, nil
	})

	const feed = "/api/v1/modes/xhs/feed?channel=follow"
	var refused struct {
		Error struct{ Message string }
	}
	if st := call(t, c, "GET", feed, nil, &refused); st == http.StatusOK || !strings.Contains(refused.Error.Message, "请先登录小红书") {
		t.Fatalf("a guest got %d %+v, want to be asked to sign in", st, refused)
	}
	if err := inst.ImportCookie("a1=abc; web_session=s1"); err != nil {
		t.Fatal(err)
	}
	var page FeedPage
	if st := call(t, c, "GET", feed, nil, &page); st != http.StatusOK || len(page.Items) != 1 || page.Items[0].Title != "a0T0=" ||
		len(page.Filters) != 1 || page.Filters[0].Key != "author" || len(page.Filters[0].Options) != 2 || page.Filters[0].Options[1].Label != "乙" {
		t.Fatalf("关注 = %d %+v", st, page)
	}
	pick := url.Values{"author": {page.Filters[0].Options[1].Value}}.Encode()
	if st := call(t, c, "GET", feed+"&filter="+url.QueryEscape(pick), nil, &page); st != http.StatusOK || len(page.Items) != 1 || page.Items[0].Title != "a1T1=" {
		t.Fatalf("the second person's notes = %d %+v", st, page.Items)
	}
}
