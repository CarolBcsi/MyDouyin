package dy

import (
	"net/http"
	"strings"
	"testing"
)

// The page renews its login while the app is closed or idle, and Douyin then
// refuses the one cookies.json holds. The next run reads through the page,
// keeps the renewed login, and the run after needs no page (#1455).
func TestRenewedLoginIsKeptAcrossRestarts(t *testing.T) {
	t.Parallel()
	const history = "/aweme/v1/web/history/read/"
	const watched = `{"status_code":0,"aweme_list":[{"aweme_id":"v","video":{"play_addr":{"url_list":["https://x/aweme/v1/play/?1"]}}}]}`
	valid := "first"
	dir := t.TempDir()
	start := func() *Client {
		c, err := NewAt(dir, &http.Transport{})
		if err != nil {
			t.Fatal(err)
		}
		fake, _ := fakeDouyin(func(r *http.Request) string {
			if strings.Contains(r.Header.Get("Cookie"), "sessionid="+valid+";") {
				return watched
			}
			return `{"status_code":8}`
		})
		c.http = fake.http
		return c
	}
	cookies := func(session string) []Cookie {
		return []Cookie{{Name: "sessionid", Value: session, Domain: ".douyin.com", Path: "/", LocalWeb: true}, {Name: "ttwid", Value: "t"}}
	}

	c := start()
	if err := c.SaveCookies(cookies("first")); err != nil {
		t.Fatal(err)
	}
	if vs, err := c.History()(); err != nil || len(vs) != 1 {
		t.Fatalf("the run that signed in: %v, %v", vs, err)
	}

	valid = "renewed"
	c = start()
	page := &fakeWeb{replies: []string{reply(watched)}, cookies: cookies("renewed")}
	c.SetWeb(page)
	if vs, err := c.History()(); err != nil || len(vs) != 1 || len(page.scripts) != 1 || !strings.Contains(page.scripts[0], history) {
		t.Fatalf("after a restart: %v, %v, page asked %d times", vs, err, len(page.scripts))
	}

	c = start()
	if vs, err := c.History()(); err != nil || len(vs) != 1 {
		t.Fatalf("after another restart: %v, %v", vs, err)
	}
	if cs := c.CurrentCookies(); !cs[0].LocalWeb {
		t.Fatal("the login lost its mark as this device's own")
	}
}
