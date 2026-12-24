package core

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"douyin/internal/companion"
	"douyin/internal/dy"
)

func dyLogin(session string) []dy.Cookie {
	return []dy.Cookie{{Name: "sessionid", Value: session, Domain: ".douyin.com", Path: "/"}, {Name: "ttwid", Value: "t-" + session, Domain: ".douyin.com", Path: "/"}}
}

// fakeDouyinSelf answers the profile of whichever session asks.
func fakeDouyinSelf() *http.Transport {
	session := regexp.MustCompile(`sessionid=([^;]+)`)
	tr := &http.Transport{}
	tr.RegisterProtocol("https", roundTripFunc(func(r *http.Request) (*http.Response, error) {
		h, body := make(http.Header), ""
		switch r.URL.Path {
		case "/ttwid/union/register/":
			h.Set("Set-Cookie", "ttwid=guest; Path=/")
		case "/aweme/v1/web/user/profile/self/":
			if m := session.FindStringSubmatch(r.Header.Get("Cookie")); m != nil {
				body = fmt.Sprintf(`{"status_code":0,"user":{"sec_uid":"sec-%s","nickname":"用户%s","uid":"%s"}}`, m[1], m[1], m[1])
			} else {
				body = `{"status_code":8,"user":null}`
			}
		default:
			body = `{"status_code":0}`
		}
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	return tr
}

func currentSession(t *testing.T, c *Core) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(c.env.profileDir, "cookies.json"))
	if err != nil {
		return ""
	}
	var cs []dy.Cookie
	if err := json.Unmarshal(b, &cs); err != nil {
		t.Fatal(err)
	}
	return dy.SessionOf(cs)
}

// A desktop's Douyin accounts come over with its sync and switch with one
// tap here, beside a login made on this device, which the sync keeps (#787).
func TestDouyinAccountsSyncAndSwitch(t *testing.T) {
	t.Parallel()
	c := startCore(t, Config{ConfigDir: t.TempDir()})
	a, err := c.mode(ModeDouyin)
	if err != nil {
		t.Fatal(err)
	}
	m := a.(*dyMode)
	client, err := dy.NewAt(c.env.profileDir, fakeDouyinSelf())
	if err != nil {
		t.Fatal(err)
	}
	m.c = client

	// Signed in here first, as on a phone's own web login.
	local, _ := json.Marshal(dyLogin("phone"))
	if st := call(t, c, "POST", "/api/v1/auth/douyin/import", json.RawMessage(local), nil); st != http.StatusOK {
		t.Fatalf("import: HTTP %d", st)
	}

	// The desktop keeps two accounts; Alice is the one in use there.
	logins, _ := json.Marshal([]dy.SavedLogin{
		{SecUID: "sec-alice", Name: "Alice", Avatar: "https://p.example/a.jpg", Cookies: dyLogin("alice")},
		{SecUID: "sec-bob", Name: "Bob", Cookies: dyLogin("bob")},
	})
	cookies, _ := json.Marshal(dyLogin("alice"))
	if _, err := c.importFiles([]companion.File{{Path: "Douyin/cookies.json", Data: cookies}, {Path: "Douyin/" + dy.LoginsFile, Data: logins}}); err != nil {
		t.Fatal(err)
	}
	a, _ = c.mode(ModeDouyin) // the sync rebuilt the modes
	a.(*dyMode).c, _ = dy.NewAt(c.env.profileDir, fakeDouyinSelf())

	accounts := func() map[string]SavedAccount {
		t.Helper()
		var got accountsResponse
		if st := call(t, c, "GET", "/api/v1/auth/douyin/accounts", nil, &got); st != http.StatusOK {
			t.Fatalf("accounts: HTTP %d", st)
		}
		out := map[string]SavedAccount{}
		for _, acc := range got.Accounts {
			out[acc.ID] = acc
		}
		return out
	}
	got := accounts()
	if len(got) != 3 || !got["sec-alice"].Active || !strings.Contains(got["sec-alice"].Avatar, "a.jpg") || got["sec-bob"].Active || got["sec-phone"].Name != "用户phone" {
		t.Fatalf("after sync: %+v, want Alice in use beside Bob and the phone's own login", got)
	}
	var st struct{ Modes map[Mode]AuthState }
	if call(t, c, "GET", "/api/v1/auth/status", nil, &st) != http.StatusOK || !st.Modes[ModeDouyin].MultiAccount {
		t.Fatalf("auth status %+v, want douyin multiAccount", st.Modes[ModeDouyin])
	}

	if s := call(t, c, "POST", "/api/v1/auth/douyin/accounts/sec-bob/switch", nil, nil); s != http.StatusOK {
		t.Fatalf("switch: HTTP %d", s)
	}
	if currentSession(t, c) != "bob" || !accounts()["sec-bob"].Active {
		t.Fatalf("after switch: session %q, accounts %+v", currentSession(t, c), accounts())
	}
	if s := call(t, c, "POST", "/api/v1/auth/douyin/accounts/sec-phone/switch", nil, nil); s != http.StatusOK || currentSession(t, c) != "phone" {
		t.Fatalf("switch back to the phone's login: HTTP %d, session %q", s, currentSession(t, c))
	}

	if s := call(t, c, "DELETE", "/api/v1/auth/douyin/accounts/sec-alice", nil, nil); s != http.StatusOK {
		t.Fatalf("remove: HTTP %d", s)
	}
	if got := accounts(); len(got) != 2 || got["sec-alice"].ID != "" || currentSession(t, c) != "phone" {
		t.Fatalf("after removing Alice: %+v, session %q", got, currentSession(t, c))
	}
	// Logging out of the account in use hands over to the one left.
	if s := call(t, c, "POST", "/api/v1/auth/douyin/logout", nil, nil); s != http.StatusOK || currentSession(t, c) != "bob" {
		t.Fatalf("logout: HTTP %d, session %q, want Bob in use", s, currentSession(t, c))
	}
	if s := call(t, c, "POST", "/api/v1/auth/douyin/logout", nil, nil); s != http.StatusOK || currentSession(t, c) != "" || len(accounts()) != 0 {
		t.Fatalf("last logout: HTTP %d, session %q, accounts %+v", s, currentSession(t, c), accounts())
	}
}

func TestMergeDouyinLoginsKeepsThisDevicesAccounts(t *testing.T) {
	t.Parallel()
	kept := []dy.SavedLogin{{SecUID: "sec-a", Name: "A", Avatar: "a.jpg", Cookies: dyLogin("a-old")}, {Cookies: dyLogin("local")}}
	in := []dy.SavedLogin{{SecUID: "sec-a", Cookies: dyLogin("a-new")}, {SecUID: "sec-b", Cookies: dyLogin("b")}, {SecUID: "sec-x"}}
	got := dy.MergeLogins(kept, in)
	if len(got) != 3 || dy.SessionOf(got[0].Cookies) != "a-new" || got[0].Name != "A" || got[0].Avatar != "a.jpg" ||
		got[1].SecUID != "sec-b" || dy.SessionOf(got[2].Cookies) != "local" {
		t.Fatalf("merged %+v", got)
	}
}

// relogin is a phone where the account 无月 logs in again and again: its
// sessions are wuyue-1, wuyue-2, …, of which only those live still answer.
// down fails every profile read.
type relogin struct {
	live map[string]string // session -> account
	down bool
}

func (f *relogin) transport() *http.Transport {
	session := regexp.MustCompile(`sessionid=([^;]+)`)
	tr := &http.Transport{}
	tr.RegisterProtocol("https", roundTripFunc(func(r *http.Request) (*http.Response, error) {
		status, body := 200, `{"status_code":0}`
		if r.URL.Path == "/aweme/v1/web/user/profile/self/" {
			body = `{"status_code":8}`
			if m := session.FindStringSubmatch(r.Header.Get("Cookie")); m != nil && f.live[m[1]] != "" {
				body = fmt.Sprintf(`{"status_code":0,"user":{"sec_uid":"sec-%[1]s","nickname":"%[1]s"}}`, f.live[m[1]])
			}
			if f.down {
				status, body = 500, "down"
			}
		}
		return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}))
	return tr
}

func reloginMode(t *testing.T, f *relogin) (m *dyMode, login func(session string), names func() []string) {
	t.Helper()
	c := startCore(t, Config{ConfigDir: t.TempDir()})
	a, err := c.mode(ModeDouyin)
	if err != nil {
		t.Fatal(err)
	}
	m = a.(*dyMode)
	if m.c, err = dy.NewAt(c.env.profileDir, f.transport()); err != nil {
		t.Fatal(err)
	}
	login = func(session string) {
		t.Helper()
		raw, _ := json.Marshal(dyLogin(session))
		if _, err := m.ImportAuth(t.Context(), raw); err != nil {
			t.Fatal(err)
		}
	}
	names = func() (out []string) {
		for _, acc := range m.Accounts(t.Context()) {
			name := acc.Name
			if acc.Active {
				name += "*"
			}
			out = append(out, name)
		}
		return out
	}
	return m, login, names
}

func wantNames(t *testing.T, when string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("%s: %q, want %q", when, got, want)
	}
}

// #1474: logging in again while whose login it is cannot be read adds a
// nameless 抖音账号 each time. Once it can be read, one account is left.
func TestDouyin1474LoggingInAgainKeepsOneAccount(t *testing.T) {
	t.Parallel()
	f := &relogin{live: map[string]string{"wuyue-1": "无月"}}
	_, login, names := reloginMode(t, f)
	login("wuyue-1")
	wantNames(t, "first login", names(), "无月*")

	f.live = map[string]string{"wuyue-4": "无月"} // the logins before are over
	f.down = true
	login("wuyue-2")
	login("wuyue-3")
	login("wuyue-4")
	if got := names(); len(got) < 2 || !slices.Contains(got, "抖音账号*") {
		t.Fatalf("unreadable: %q, want them kept until Douyin tells whose they are", got)
	}
	f.down, f.live = false, map[string]string{} // the login in use refused too
	if got := names(); len(got) < 4 {
		t.Fatalf("every login refused: %q, want none dropped", got)
	}
	f.live = map[string]string{"wuyue-4": "无月"}
	wantNames(t, "readable again", names(), "无月*")
	wantNames(t, "read again", names(), "无月*")
}

// A nameless login that still works is an account of its own: it gets its
// name rather than going, and one of an account already listed joins it.
func TestDouyin1474NamelessLoginsThatWorkStay(t *testing.T) {
	t.Parallel()
	f := &relogin{live: map[string]string{"a": "甲", "b": "乙", "a-old": "甲"}}
	m, _, names := reloginMode(t, f)
	if err := m.c.SaveLogins([]dy.SavedLogin{
		{SecUID: "sec-甲", Name: "甲", Cookies: dyLogin("a")}, {Cookies: dyLogin("a-old")}, {Cookies: dyLogin("b")}, {Cookies: dyLogin("gone")},
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.c.SaveCookies(dyLogin("a")); err != nil {
		t.Fatal(err)
	}
	wantNames(t, "accounts", names(), "甲*", "乙")
	if s := dy.SessionOf(m.c.SavedLogins()[0].Cookies); s != "a" {
		t.Fatalf("the login in use became %q", s)
	}
}

// The file older versions left can list one session twice, under its
// account and without a name.
func TestDouyin1474ParseLoginsJoinsOneSession(t *testing.T) {
	t.Parallel()
	b, _ := json.Marshal([]dy.SavedLogin{
		{SecUID: "sec-a", Name: "A", Cookies: dyLogin("1")}, {Cookies: dyLogin("1")}, {SecUID: "sec-b", Name: "B", Cookies: dyLogin("2")}, {Cookies: dyLogin("3")},
	})
	got := dy.ParseLogins(b)
	if len(got) != 3 || got[0].Name != "A" || got[1].Name != "B" || dy.SessionOf(got[2].Cookies) != "3" {
		t.Fatalf("read %+v", got)
	}
}
