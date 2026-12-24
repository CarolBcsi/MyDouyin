package dy

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"douyin/internal/sign"
)

// answerDouyin is a client whose every request a real HTTP server answers, so
// the transport undoes compression as it does in the app.
func answerDouyin(t *testing.T, answer http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(answer)
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{signer: sign.New(ua), configDir: t.TempDir(), http: &http.Client{Transport: funcRT(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host = u.Scheme, u.Host
		return srv.Client().Transport.RoundTrip(r)
	})}}
	c.login.Store(&login{cookie: "sessionid=test", signedIn: true})
	return c
}

func blockedLists(c *Client) map[string]func() ([]Video, error) {
	return map[string]func() ([]Video, error){
		"/aweme/v1/web/tab/feed/":       c.Feed,
		"/aweme/v2/web/module/feed/":    c.Picks(0),
		"/aweme/v1/web/aweme/favorite/": c.Liked("self"),
	}
}

const oneVideo = `{"status_code":0,"aweme_list":[{"aweme_id":"7","video":{"play_addr":{"url_list":["https://cdn/aweme/v1/play/7"]}}}]}`

// #1462: Douyin's risk control answers 200 with the word blocked. 推荐, 精选
// and 喜欢 then ask the app's page, and say why where that is refused too.
func TestBlockedListsAskThePage(t *testing.T) {
	t.Parallel()
	c := answerDouyin(t, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "blocked") })
	for path, next := range blockedLists(c) {
		if _, err := next(); err == nil || !strings.Contains(err.Error(), "抖音拦下了这次请求") {
			t.Errorf("%s without a page: %v", path, err)
		}
	}
	for path, next := range blockedLists(c) {
		w := &fakeWeb{replies: []string{reply(oneVideo)}}
		c.SetWeb(w)
		if vs, err := next(); err != nil || len(vs) != 1 || vs[0].ID != "7" {
			t.Errorf("%s from the page: %v, %v", path, vs, err)
		}
		method := `method: "GET"`
		if strings.Contains(path, "module") { // answers a GET with 404
			method = `method: "POST"`
		}
		if len(w.scripts) != 1 || !strings.Contains(w.scripts[0], path) || !strings.Contains(w.scripts[0], method) {
			t.Errorf("%s: the page was asked %q", path, w.scripts)
		}
	}
	for path, next := range blockedLists(c) {
		c.SetWeb(&fakeWeb{replies: []string{reply("blocked")}})
		if _, err := next(); err == nil || !strings.Contains(err.Error(), "抖音拦下了这次请求") {
			t.Errorf("%s refused by the page too: %v", path, err)
		}
	}
}

// What came in place of JSON is named to the user and in app.log. Compression
// Go asked for is undone; one it never asks for is told by name.
func TestAnswersWithoutJSON(t *testing.T) {
	gz := func(s string) string {
		var b bytes.Buffer
		w := gzip.NewWriter(&b)
		io.WriteString(w, s)
		w.Close()
		return b.String()
	}
	for _, tc := range []struct {
		name, encoding, body string
		status               int
		want                 []string // in the error; none for a list that loads
		typed                bool
	}{
		{"json", "", oneVideo, 200, nil, false},
		{"gzip json", "gzip", gz(oneVideo), 200, nil, false},
		{"gzip blocked", "gzip", gz("blocked\n"), 200, []string{"抖音拦下了这次请求"}, true},
		{"brotli", "br", "\x8b\x03\x80{}\x03", 200, []string{"br 压缩", "text/plain"}, true},
		{"deflate", "deflate", "\x78\x9c\xab\xae\x05\x00", 200, []string{"deflate 压缩"}, true},
		{"proxy text", "", "bad request: " + strings.Repeat("x", 500), 200, []string{"text/plain", "bad request", "代理"}, true},
		{"bad gateway", "", "bad gateway", 502, []string{"502"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			defer log.SetOutput(log.Writer())
			log.SetOutput(&logs)
			c := answerDouyin(t, func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("Accept-Encoding"); got != "gzip" {
					t.Errorf("Accept-Encoding %q: Go undoes gzip only", got)
				}
				w.Header().Set("Content-Type", "text/plain")
				if tc.encoding != "" {
					w.Header().Set("Content-Encoding", tc.encoding)
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			})
			vs, err := c.Feed()
			if len(tc.want) == 0 {
				if err != nil || len(vs) != 1 {
					t.Fatalf("%v, %v", vs, err)
				}
				return
			}
			if err == nil {
				t.Fatal("no error")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error lacks %q: %v", want, err)
				}
			}
			if _, typed := errors.AsType[*NotJSONError](err); typed != tc.typed {
				t.Errorf("error %T", err)
			}
			if tc.typed && (!strings.Contains(logs.String(), "HTTP 200 without JSON") || logs.Len() > 400) {
				t.Errorf("log: %s", logs.String())
			}
		})
	}
}
