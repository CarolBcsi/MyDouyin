package dy

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

const profileSelf = "/aweme/v1/web/user/profile/self/"

// Douyin's status 8 is 用户未登录, whichever read gets it: the app offers a
// login for it instead of showing "status 8" (#1440).
func TestStatus8NeedsLogin(t *testing.T) {
	t.Parallel()
	c, _ := fakeDouyin(func(*http.Request) string { return `{"status_code":8}` })
	if _, err := c.Self(); !errors.Is(err, ErrNeedLogin) {
		t.Errorf("Self: %v", err)
	}
	if _, err := c.Liked("me")(); !errors.Is(err, ErrNeedLogin) {
		t.Errorf("Liked: %v", err)
	}
}

// The direct request can be told 8 while the page is still signed in, with
// cookies it renewed: the page's answer counts, and its cookies are kept.
func TestStatus8AsksThePage(t *testing.T) {
	t.Parallel()
	c, reqs := fakeDouyin(func(*http.Request) string { return `{"status_code":8}` })
	c.configDir = t.TempDir()
	if err := c.SaveCookies([]Cookie{{Name: "sessionid", Value: "s"}, {Name: "sid_guard", Value: "old"}}); err != nil {
		t.Fatal(err)
	}
	w := &fakeWeb{
		replies: []string{reply(`{"status_code":0,"user":{"sec_uid":"me","nickname":"我"}}`)},
		cookies: []Cookie{{Name: "sessionid", Value: "s"}, {Name: "sid_guard", Value: "new"}},
	}
	c.SetWeb(w)
	if u, err := c.Self(); err != nil || u.ID != "me" {
		t.Fatalf("Self = %+v, %v", u, err)
	}
	if len(w.scripts) != 1 || !strings.Contains(w.scripts[0], profileSelf) {
		t.Fatalf("page asked %d times", len(w.scripts))
	}
	if got := c.cookies().cookie; got != "sessionid=s; sid_guard=new" {
		t.Fatalf("cookies after: %q", got)
	}

	// The page says 8 too: signed out, and the login stays for the user to renew.
	w.replies, w.scripts = []string{reply(`{"status_code":8}`)}, nil
	if _, err := c.Self(); !errors.Is(err, ErrNeedLogin) || len(w.scripts) != 1 {
		t.Fatalf("signed out: %v after %d page reads", err, len(w.scripts))
	}
	if !c.SignedIn() {
		t.Fatal("a refused read dropped the login")
	}

	// With no login there is nothing for the page to confirm.
	if err := c.Logout(); err != nil {
		t.Fatal(err)
	}
	*reqs, w.scripts = nil, nil
	if _, err := c.Self(); !errors.Is(err, ErrNeedLogin) || len(w.scripts) != 0 {
		t.Fatalf("anonymous: %v after %d page reads", err, len(w.scripts))
	}
}

// changingWeb changes the client's login while its cookies are being read.
type changingWeb struct {
	fakeWeb
	change func()
}

func (w *changingWeb) Cookies() ([]Cookie, error) {
	w.change()
	return w.cookies, nil
}

// A read of the page's cookies begun under one login must not undo a new
// login, or a logout, that finished meanwhile (#1440).
func TestSyncCookiesKeepsANewerLogin(t *testing.T) {
	t.Parallel()
	c := &Client{configDir: t.TempDir()}
	old := []Cookie{{Name: "sessionid", Value: "old"}}
	w := &changingWeb{fakeWeb: fakeWeb{cookies: old}}
	c.SetWeb(w)
	for _, tc := range []struct {
		name, want string
		change     func() error
	}{
		{"new login", "new", func() error { return c.SaveCookies([]Cookie{{Name: "sessionid", Value: "new"}}) }},
		{"logout", "", c.Logout},
	} {
		if err := c.SaveCookies(old); err != nil {
			t.Fatal(err)
		}
		w.change = func() {
			if err := tc.change(); err != nil {
				t.Fatal(err)
			}
		}
		c.SyncCookies()
		if got := SessionOf(c.CurrentCookies()); got != tc.want {
			t.Errorf("%s: cookies.json holds %q, want %q", tc.name, got, tc.want)
		}
	}
}
