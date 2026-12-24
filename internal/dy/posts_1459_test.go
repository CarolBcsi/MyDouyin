package dy

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"douyin/internal/sign"
)

const (
	postsFirst = `{"status_code":0,"has_more":1,"max_cursor":1794872324000,"aweme_list":[{"aweme_id":"1","create_time":1794872324,"video":{"play_addr":{"url_list":["https://www.douyin.com/aweme/v1/play/?video_id=1"]}}}]}`
	postsLast  = `{"status_code":0,"has_more":0,"max_cursor":0,"aweme_list":[{"aweme_id":"2","create_time":1794872000,"video":{"play_addr":{"url_list":["https://www.douyin.com/aweme/v1/play/?video_id=2"]}}}]}`
	// All Douyin sends a visitor for any page after the first (2026-12-24).
	postsRefused = `{"status_code":0}`
)

// postsClient answers the client's own reads with later for the pages after
// the first.
func postsClient(t *testing.T, later string, l login) *Client {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	c := &Client{signer: sign.New(ua), http: &http.Client{Transport: funcRT(func(r *http.Request) (*http.Response, error) {
		body := later
		if r.URL.Query().Get("max_cursor") == "0" {
			body = postsFirst
		}
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	c.login.Store(&l)
	return c
}

// A page refused for want of a login is no end of the list: the pager says so
// and asks for the same page the next time (#1459).
func TestPostsRefusedToAVisitorAreNotTheEnd(t *testing.T) {
	c := postsClient(t, postsRefused, login{cookie: "ttwid=t"})
	next := c.Posts("sec")
	if vs, err := next(); err != nil || len(vs) != 1 {
		t.Fatalf("first page: %d, %v", len(vs), err)
	}
	for range 2 {
		if vs, err := next(); !errors.Is(err, ErrNeedLogin) {
			t.Fatalf("refused page: %d posts, err %v; want ErrNeedLogin", len(vs), err)
		}
	}
	if _, _, err := c.PostsNewer("sec", 1700000000000, 0, 0)(); !errors.Is(err, ErrNeedLogin) {
		t.Fatalf("newer posts: %v; want ErrNeedLogin", err)
	}
}

// Signed in, the page's login gets what the client's was refused.
func TestPostsRefusedToTheClientComeFromThePage(t *testing.T) {
	c := postsClient(t, postsRefused, login{cookie: "sessionid=s", signedIn: true})
	w := &fakeWeb{replies: []string{reply(postsLast)}}
	c.SetWeb(w)
	next := c.Posts("sec")
	var ids []string
	for range 3 {
		vs, err := next()
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range vs {
			ids = append(ids, v.ID)
		}
	}
	if strings.Join(ids, ",") != "1,2" || len(w.scripts) != 1 || !strings.Contains(w.scripts[0], "max_cursor="+url.QueryEscape("1794872324000")) {
		t.Fatalf("posts %v through %d page reads", ids, len(w.scripts))
	}
}

// An author without posts, and one Douyin does not know, have none to give.
func TestPostsNoneIsTheEnd(t *testing.T) {
	for _, body := range []string{`{"status_code":0,"has_more":0,"aweme_list":[]}`, `{"status_code":0,"aweme_list":null}`} {
		c := postsClient(t, body, login{cookie: "ttwid=t"})
		if vs, err := c.PostsFrom("sec", 5)(); err != nil || len(vs) != 0 {
			t.Errorf("%s: %d posts, %v", body, len(vs), err)
		}
	}
}
