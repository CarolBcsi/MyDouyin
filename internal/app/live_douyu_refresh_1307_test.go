package app

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"douyin/internal/dy"
	livepkg "douyin/internal/live"
)

func TestLiveMergeDouyuCookiesPersistsAndRespectsLogout(t *testing.T) {
	t.Parallel()
	env := newMyLiveTestEnv(t)
	a := env.a
	l := a.ensureLive()

	initial := []dy.Cookie{
		{Name: "acf_uid", Value: "12345", Domain: ".douyu.com", Path: "/"},
		{Name: "acf_auth", Value: "old_auth", Domain: ".douyu.com", Path: "/", Expires: time.Now().Add(24 * time.Hour).Unix()},
		{Name: "LTP0", Value: "long_lived_ticket", Domain: "passport.douyu.com", Path: "/", HTTPOnly: true, Secure: true},
		{Name: "dy_did", Value: "dev_abc", Domain: ".douyu.com", Path: "/"},
	}
	if err := a.liveSaveCookies(livepkg.PlatformDouyu, initial); err != nil {
		t.Fatalf("liveSaveCookies: %v", err)
	}

	nextExp := time.Now().Add(7 * 24 * time.Hour).Truncate(time.Second)
	a.liveMergeDouyuCookies([]*http.Cookie{
		{Name: "acf_auth", Value: "new_weekly_auth", Domain: ".douyu.com", Path: "/", Expires: nextExp},
		{Name: "acf_stk", Value: "fresh_stk", Domain: ".douyu.com", Path: "/", MaxAge: 604800},
		{Name: "acf_uid", Value: "deleted", MaxAge: -1},
	})

	hdr := l.douyuCookies()
	for _, want := range []string{"acf_uid=12345", "acf_auth=new_weekly_auth", "LTP0=long_lived_ticket", "dy_did=dev_abc", "acf_stk=fresh_stk"} {
		if !strings.Contains(hdr, want) {
			t.Fatalf("in-memory douyuCookies() = %q, missing %q", hdr, want)
		}
	}

	raw, err := os.ReadFile(a.liveCookiePath(livepkg.PlatformDouyu))
	if err != nil {
		t.Fatalf("read persisted douyu-cookies.json: %v", err)
	}
	var saved []dy.Cookie
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatalf("unmarshal douyu-cookies.json: %v", err)
	}
	byName := map[string]dy.Cookie{}
	for _, ck := range saved {
		byName[ck.Name] = ck
	}
	if byName["acf_auth"].Value != "new_weekly_auth" || byName["acf_auth"].Expires != nextExp.Unix() {
		t.Fatalf("persisted acf_auth = %+v", byName["acf_auth"])
	}
	if byName["LTP0"].Value != "long_lived_ticket" || byName["LTP0"].Domain != "passport.douyu.com" {
		t.Fatalf("LTP0 was clobbered: %+v", byName["LTP0"])
	}
	if byName["acf_uid"].Value != "12345" {
		t.Fatalf("acf_uid was clobbered by deleted Set-Cookie: %+v", byName["acf_uid"])
	}

	// Logging out removes douyu-cookies.json; late Set-Cookie callbacks must not resurrect it.
	a.liveLogoutPlatform(livepkg.PlatformDouyu)
	a.liveMergeDouyuCookies([]*http.Cookie{
		{Name: "acf_auth", Value: "zombie_auth", Domain: ".douyu.com", Path: "/", MaxAge: 604800},
	})
	if l.douyuCookies() != "" || a.livePlatformLoggedIn(l, livepkg.PlatformDouyu) {
		t.Fatalf("logged-out session was resurrected: hdr=%q", l.douyuCookies())
	}
	if _, err := os.Stat(a.liveCookiePath(livepkg.PlatformDouyu)); !os.IsNotExist(err) {
		t.Fatalf("douyu-cookies.json resurrected after logout: err=%v", err)
	}
}
