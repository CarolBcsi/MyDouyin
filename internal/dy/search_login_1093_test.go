package dy

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

// A search has its own ways of saying the user is not signed in. A signed-in
// client told so has the page search, with the login it holds, before the app
// says it (#1093).
func TestSearchNeedLoginAsksThePage(t *testing.T) {
	t.Parallel()
	const found = `{"status_code":0,"has_more":0,"data":[{"aweme_info":{"aweme_id":"v","video":{"play_addr":{"url_list":["https://x/aweme/v1/play/?1"]}}}}],
		"user_list":[{"user_info":{"sec_uid":"u","nickname":"足球"}}]}`
	const held = `{"http":200,"text":"","verify":true}`
	searches := map[string]func(*Client) (int, error){
		"综合": func(c *Client) (int, error) {
			vs, err := c.SearchGeneral("足球", SearchFilter{})()
			return len(vs), err
		},
		"视频": func(c *Client) (int, error) { vs, err := c.Search("足球", SearchFilter{})(); return len(vs), err },
		"用户": func(c *Client) (int, error) { us, _, err := c.searchUsers("足球"); return len(us), err },
	}
	for name, search := range searches {
		for _, refusal := range []string{`{"status_code":2483}`, `{"status_code":0,"data":[],"search_nil_info":{"search_nil_type":"need_login"}}`} {
			for _, tc := range []struct {
				page     string
				signedIn bool
				found    int
				want     error
			}{
				{reply(found), true, 1, nil},
				{reply(refusal), true, 0, ErrNeedLogin},
				{held, true, 0, ErrVerify},
				{reply(found), false, 0, ErrNeedLogin}, // a guest has nothing for the page to confirm
			} {
				c, reqs := fakeDouyin(func(*http.Request) string { return refusal })
				c.configDir = t.TempDir()
				login := []Cookie{{Name: "ttwid", Value: "t"}}
				if tc.signedIn {
					login = append(login, Cookie{Name: "sessionid", Value: "s"})
				}
				if err := c.SaveCookies(login); err != nil {
					t.Fatal(err)
				}
				w := &fakeWeb{replies: []string{tc.page}, cookies: login}
				c.SetWeb(w)
				n, err := search(c)
				if n != tc.found || !errors.Is(err, tc.want) {
					t.Errorf("%s after %s, the page %s: %d found, %v; want %d, %v", name, refusal, tc.page, n, err, tc.found, tc.want)
				}
				if asked := len(w.scripts) == 1; asked != tc.signedIn {
					t.Errorf("%s: the page was asked %d times, signed in %v", name, len(w.scripts), tc.signedIn)
				}
				if got := (*reqs)[0].Header.Get("Cookie"); tc.signedIn && !strings.Contains(got, "sessionid=s") {
					t.Errorf("%s was asked without the login: %q", name, got)
				}
			}
		}
	}
}
