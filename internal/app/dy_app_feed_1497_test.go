package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	"douyin/internal/dy"
	"github.com/egoist/mygo"
)

// Use the real App pager and the write URL built by dy. The cookie jar applies
// browser host matching to the fetch that would run in the signing page.
type appFeedWeb struct {
	web
	jar    http.CookieJar
	writes int
}

func (w *appFeedWeb) Eval(_ context.Context, js string) ([]byte, error) {
	var args [3]string
	if err := json.NewDecoder(strings.NewReader(strings.TrimPrefix(js, "const [u, type, body] = "))).Decode(&args); err != nil {
		return nil, err
	}
	u, err := url.Parse(args[0])
	if err != nil {
		return nil, err
	}
	body, err := url.ParseQuery(args[2])
	if err != nil || body.Get("aweme_id") != "7490000000000000001" && u.Query().Get("aweme_id") != "7490000000000000001" {
		return nil, errors.New("write lost the App video ID")
	}
	w.writes++
	for _, ck := range w.jar.Cookies(u) {
		if ck.Name == "sessionid" && ck.Value == "active" {
			return []byte(`{"http":200,"code":0,"text":"{}"}`), nil
		}
	}
	return []byte(`{"http":200,"code":8}`), nil
}

func TestAppFeedDesktopWrites1497(t *testing.T) {
	tr := &http.Transport{}
	tr.RegisterProtocol("https", startupTransport(func(r *http.Request) (*http.Response, error) {
		body := []byte(`{"device_id_str":"1","install_id_str":"2"}`)
		if strings.HasSuffix(r.URL.Path, "/feed/") {
			if ck, err := r.Cookie("sessionid"); err != nil || ck.Value != "active" {
				t.Error("App feed did not use the active login")
			}
			field := func(tag byte, b []byte) []byte { return append([]byte{tag<<3 | 2, byte(len(b))}, b...) }
			video := field(7, field(1, field(2, []byte("https://cdn.example/aweme/v1/play/?video_id=v"))))
			body = field(5, append(field(1, []byte("7490000000000000001")), video...))
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body))}, nil
	}))
	c, err := dy.NewAt(t.TempDir(), tr)
	if err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	w := &appFeedWeb{jar: jar}
	var store []mygo.Cookie
	set := func(_ mygo.CookiesModule, ck mygo.Cookie) error {
		store = append(store, ck)
		u := &url.URL{Scheme: "https", Host: strings.TrimPrefix(ck.Domain, "."), Path: "/"}
		jar.SetCookies(u, []*http.Cookie{{Name: ck.Name, Value: ck.Value, Path: ck.Path, Secure: ck.Secure}})
		return nil
	}
	_ = set(mygo.DefaultSession().Cookies, mygo.Cookie{Name: "sessionid", Value: "active", Domain: "www.douyin.com", Path: "/", HTTPOnly: true})
	_ = set(mygo.DefaultSession().Cookies, mygo.Cookie{Name: "msToken", Value: "device", Domain: "www.douyin.com", Path: "/"})
	oldRead, oldSet := readDouyinWebCookies, setOverseasCookie
	t.Cleanup(func() { readDouyinWebCookies, setOverseasCookie = oldRead, oldSet })
	readDouyinWebCookies = func(*mygo.Session) ([]mygo.Cookie, error) { return store, nil }
	setOverseasCookie = set
	if err := c.SaveCookies(dyCookies(store)); err != nil {
		t.Fatal(err)
	}
	c.SetWeb(w)
	videos, err := appFeedPage(c).next()
	if err != nil || len(videos) != 1 || videos[0].ID != "7490000000000000001" {
		t.Fatalf("App video missing or lost its ID: %v", err)
	}
	v := videos[0]
	a := &app{c: c, signedIn: true, posted: make(chan func(), 4), setLiked: c.SetLiked}
	s := &slot{v: v}
	a.like(s)
	drainPosted(t, a.posted)
	if !s.v.Liked || s.liking || !a.signedIn || a.loginOpen {
		t.Fatal("desktop like did not stick")
	}
	if err := c.SetSaved(v.ID, v.AwemeType, true); err != nil {
		t.Fatal(err)
	}
	if err := c.SetCommentLiked(v.ID, "7", false, true); err != nil {
		t.Fatal(err)
	}
	if w.writes != 3 || len(store) != 3 || store[2].Domain != "www-hj.douyin.com" || !store[2].HTTPOnly || !store[2].Secure || len(c.CurrentCookies()) != 2 {
		t.Fatal("repeated a write, copied unrelated cookies or persisted the write-host copy as a login")
	}
	store[0].Value = "another-account"
	if err := c.SetLiked(v.ID, false); err == nil || w.writes != 3 {
		t.Fatal("sent a write with conflicting accounts")
	}
	store = store[2:]
	if cs, err := w.Cookies(); err != nil || dy.LoggedIn(cs) {
		t.Fatal("write host kept a logged-out account alive")
	}
}

func TestLikeRejectionWaitsForLoginCheck1497(t *testing.T) {
	a := &app{signedIn: true, posted: make(chan func(), 4), setLiked: func(string, bool) error { return dy.ErrNeedLogin }}
	a.web.a, a.web.closed = a, true // the page cannot confirm that the session expired
	s := &slot{v: dy.Video{ID: "7"}}
	a.like(s)
	drainPosted(t, a.posted)
	pending := a.toast
	waitPosted(t, a, func() bool { return a.toast != pending })
	if s.v.Liked || !a.signedIn || a.loginOpen || strings.Contains(pending, "扫码") {
		t.Fatal("unconfirmed rejection showed a login prompt or kept a rejected like")
	}
}
