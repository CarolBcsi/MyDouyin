package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"douyin/internal/davsync"
	"douyin/internal/davsync/davtest"
	"douyin/internal/tvbox"
)

// A phone uploads its logins to the WebDAV folder; another device restores
// them with one tap (#779). GET never answers the password or passphrase.
func TestWebDAVLoginsBetweenDevices(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(davtest.New("/dav/"))
	defer srv.Close()
	cfg := map[string]string{"url": srv.URL + "/dav/", "dir": "home", "user": davtest.User, "password": davtest.Password, "passphrase": "correct horse"}

	phone := startCore(t, Config{})
	root := filepath.Dir(phone.env.profileDir)
	for rel, data := range map[string]string{
		"Douyin/bilibili-session.json":      "bili-phone",
		"Douyin/fanqie/fanqie-session.json": `{"fanqie-auth":"x"}`,
		"Douyin/settings.json":              `{"proxyUrl":"socks5://phone"}`,
	} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var view WebDAVView
	if code := call(t, phone, "PUT", "/api/v1/webdav", cfg, &view); code != http.StatusOK || !view.PasswordSet || !view.PassphraseSet || view.URL != cfg["url"] {
		t.Fatalf("PUT webdav: %d %+v", code, view)
	}
	raw := map[string]any{}
	call(t, phone, "GET", "/api/v1/webdav", nil, &raw)
	if raw["password"] != nil || raw["passphrase"] != nil || raw["passphraseSet"] != true {
		t.Fatalf("GET webdav told a secret: %v", raw)
	}
	if code := call(t, phone, "POST", "/api/v1/webdav/test", map[string]string{}, nil); code != http.StatusOK {
		t.Fatalf("test: %d", code)
	}
	var res WebDAVResult
	if code := call(t, phone, "POST", "/api/v1/webdav/upload", map[string]string{}, &res); code != http.StatusOK || res.Logins != 2 {
		t.Fatalf("upload: %d %+v", code, res)
	}

	tv := startCore(t, Config{})
	tvRoot := filepath.Dir(tv.env.profileDir)
	wrong := map[string]string{"url": cfg["url"], "dir": "home", "user": davtest.User, "password": davtest.Password, "passphrase": "wrong horse"}
	call(t, tv, "PUT", "/api/v1/webdav", wrong, nil)
	if code := call(t, tv, "POST", "/api/v1/webdav/restore", map[string]string{}, nil); code == http.StatusOK {
		t.Fatal("a wrong passphrase restored")
	}
	call(t, tv, "PUT", "/api/v1/webdav", map[string]string{"passphrase": "correct horse"}, nil)
	if code := call(t, tv, "POST", "/api/v1/webdav/restore", map[string]string{}, &res); code != http.StatusOK || res.Logins != 2 {
		t.Fatalf("restore: %d %+v", code, res)
	}
	if b, _ := os.ReadFile(filepath.Join(tvRoot, "Douyin", "bilibili-session.json")); string(b) != "bili-phone" {
		t.Fatalf("bilibili session %q", b)
	}
	if _, err := os.Stat(filepath.Join(tvRoot, "Douyin", "settings.json")); err == nil {
		if b, _ := os.ReadFile(filepath.Join(tvRoot, "Douyin", "settings.json")); strings.Contains(string(b), "socks5://phone") {
			t.Fatal("the phone's settings came along with its logins")
		}
	}
}

func writeProfileFile(t *testing.T, c *Core, rel, data string) {
	t.Helper()
	p := filepath.Join(filepath.Dir(c.env.profileDir), filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(p), 0o700)
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

type tvSourcesView struct {
	Subscriptions []struct {
		ID, Name, URL string
		Active        bool
	} `json:"subscriptions"`
	ActiveSubID string `json:"activeSubId"`
	TMDBKey     string `json:"tmdbKey"`
}

func (v tvSourcesView) urls() []string {
	var out []string
	for _, s := range v.Subscriptions {
		out = append(out, s.URL)
	}
	return out
}

func (v tvSourcesView) activeURL() string {
	for _, s := range v.Subscriptions {
		if s.ID == v.ActiveSubID {
			return s.URL
		}
	}
	return ""
}

// MyTV's subscriptions and the one in use ride along with the logins in the
// desktop's own file (#1143): the phone adds its own to what the desktop put
// there, keeps its TMDB key, drive cookies and local paths to itself, and a
// restore takes effect in MyTV at once.
func TestWebDAVCarriesTVBoxSubscriptions(t *testing.T) {
	t.Parallel()
	dav := davtest.New("/dav/")
	srv := httptest.NewServer(dav)
	defer srv.Close()
	cfg := map[string]string{"url": srv.URL + "/dav/", "dir": "home", "user": davtest.User, "password": davtest.Password, "passphrase": "correct horse"}
	client := davsync.Client{Config: davsync.Config{URL: cfg["url"], Dir: "home", User: davtest.User, Password: davtest.Password}}
	dir, err := client.Collection(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	// What a desktop uploaded before: one subscription of its own.
	if err := client.Put(context.Background(), dir.JoinPath(tvbox.BackupName), []byte(`{"subscriptions":[{"id":"d1","name":"电脑源","url":"http://127.0.0.1:1/desk.json"}],"activeSubId":"d1"}`)); err != nil {
		t.Fatal(err)
	}

	phone := startCore(t, Config{})
	writeProfileFile(t, phone, "Douyin/tvbox/tvbox-state.json", `{
		"subscriptions":[{"id":"p1","name":"手机源一","url":"http://127.0.0.1:1/a.json"},{"id":"p2","name":"手机源二","url":"http://127.0.0.1:1/b.json"}],
		"activeSubId":"p2","tmdbKey":"tmdb-secret","panCookies":{"quark":"pan-secret"},"companionDir":"/data/local/engine"}`)
	call(t, phone, "PUT", "/api/v1/webdav", cfg, nil)
	var res WebDAVResult
	// No logins on this phone: its MyTV sources alone are worth uploading.
	if code := call(t, phone, "POST", "/api/v1/webdav/upload", map[string]string{}, &res); code != http.StatusOK || res.Logins != 0 || res.TVBoxSubscriptions != 3 {
		t.Fatalf("upload: %d %+v", code, res)
	}
	cloud, _ := dav.File("/dav/home/" + tvbox.BackupName)
	for _, secret := range []string{"tmdb-secret", "pan-secret", "/data/local/engine"} {
		if strings.Contains(string(cloud), secret) {
			t.Fatalf("the backup carries %q: %s", secret, cloud)
		}
	}
	var st tvbox.State
	if err := json.Unmarshal(cloud, &st); err != nil || len(st.Subscriptions) != 3 || st.ActiveSubID != "p2" {
		t.Fatalf("cloud state %+v (%v)", st, err)
	}

	tv := startCore(t, Config{})
	writeProfileFile(t, tv, "Douyin/tvbox/tvbox-state.json", `{"subscriptions":[{"id":"t1","name":"电视源","url":"http://127.0.0.1:1/tv.json"}],"activeSubId":"t1","tmdbKey":"tv-own-key"}`)
	call(t, tv, "PUT", "/api/v1/webdav", cfg, nil)
	var before tvSourcesView
	if code := call(t, tv, "GET", "/api/v1/tvbox/sources", nil, &before); code != http.StatusOK || before.activeURL() != "http://127.0.0.1:1/tv.json" {
		t.Fatalf("sources before restore: %d %+v", code, before)
	}
	if code := call(t, tv, "POST", "/api/v1/webdav/restore", map[string]string{}, &res); code != http.StatusOK || res.Logins != 0 || res.TVBoxSubscriptions != 3 {
		t.Fatalf("restore: %d %+v", code, res)
	}
	var after tvSourcesView
	call(t, tv, "GET", "/api/v1/tvbox/sources", nil, &after)
	want := []string{"http://127.0.0.1:1/tv.json", "http://127.0.0.1:1/desk.json", "http://127.0.0.1:1/a.json", "http://127.0.0.1:1/b.json"}
	if !slices.Equal(after.urls(), want) || after.activeURL() != "http://127.0.0.1:1/b.json" || after.TMDBKey != "tv-own-key" {
		t.Fatalf("MyTV after restore, without a restart: %+v", after)
	}
}

// A folder from before #1143 holds logins only: they restore as ever, and
// MyTV keeps what it has.
func TestWebDAVRestoreWithoutTVBoxBackup(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(davtest.New("/dav/"))
	defer srv.Close()
	cfg := map[string]string{"url": srv.URL + "/dav/", "dir": "home", "user": davtest.User, "password": davtest.Password, "passphrase": "correct horse"}

	phone := startCore(t, Config{})
	writeProfileFile(t, phone, "Douyin/bilibili-session.json", "bili-phone")
	call(t, phone, "PUT", "/api/v1/webdav", cfg, nil)
	var res WebDAVResult
	if code := call(t, phone, "POST", "/api/v1/webdav/upload", map[string]string{}, &res); code != http.StatusOK || res.Logins != 1 || res.TVBoxSubscriptions != 0 {
		t.Fatalf("upload: %d %+v", code, res)
	}

	tv := startCore(t, Config{})
	const own = `{"subscriptions":[{"id":"t1","name":"电视源","url":"http://127.0.0.1:1/tv.json"}],"activeSubId":"t1"}`
	writeProfileFile(t, tv, "Douyin/tvbox/tvbox-state.json", own)
	call(t, tv, "PUT", "/api/v1/webdav", cfg, nil)
	if code := call(t, tv, "POST", "/api/v1/webdav/restore", map[string]string{}, &res); code != http.StatusOK || res.Logins != 1 || res.TVBoxSubscriptions != 0 {
		t.Fatalf("restore: %d %+v", code, res)
	}
	if b, _ := os.ReadFile(filepath.Join(filepath.Dir(tv.env.profileDir), "Douyin", "tvbox", "tvbox-state.json")); string(b) != own {
		t.Fatalf("MyTV state changed: %s", b)
	}
}

func ytLoginFile(id string) string {
	return fmt.Sprintf(`{"oauth":{"refreshToken":"rt-%[1]s","deviceId":"%[1]s"},"account":{"Name":"%[1]s","ChannelID":"UC-%[1]s"}}`, id)
}

func ytAccountsFile(ids ...string) string {
	var list []string
	for _, id := range ids {
		list = append(list, strings.Replace(ytLoginFile(id), "{", `{"id":"`+id+`",`, 1))
	}
	return `{"active":"` + ids[0] + `","accounts":[` + strings.Join(list, ",") + `]}`
}

func biliLoginFile(mid string) string {
	return fmt.Sprintf(`{"sessdata":"sess-%[1]s","dede_user_id":"%[1]s","account":{"mid":%[1]s,"name":"%[1]s"}}`, mid)
}

func biliAccountsFile(mids ...string) string {
	var list []string
	for _, mid := range mids {
		list = append(list, `{"mid":"`+mid+`","name":"`+mid+`","session":`+biliLoginFile(mid)+`}`)
	}
	return `{"active_mid":"` + mids[0] + `","accounts":[` + strings.Join(list, ",") + `]}`
}

// savedAccounts are the accounts c lists for m, sorted, the active one starred.
func savedAccounts(t *testing.T, c *Core, m Mode) []string {
	t.Helper()
	var got accountsResponse
	if code := call(t, c, "GET", "/api/v1/auth/"+string(m)+"/accounts", nil, &got); code != http.StatusOK {
		t.Fatalf("%s accounts: HTTP %d", m, code)
	}
	var out []string
	for _, a := range got.Accounts {
		if a.Active {
			a.Name += "*"
		}
		out = append(out, a.Name)
	}
	slices.Sort(out)
	return out
}

// A platform signed in to more than once carries all its accounts, and a
// device with accounts of its own drops none, here or in the folder (#758).
func TestWebDAVKeepsEveryAccount(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(davtest.New("/dav/"))
	defer srv.Close()
	device := func(files map[string]string) *Core {
		c := startCore(t, Config{})
		for rel, data := range files {
			writeProfileFile(t, c, rel, data)
		}
		call(t, c, "PUT", "/api/v1/webdav", map[string]string{"url": srv.URL + "/dav/", "dir": "home", "user": davtest.User, "password": davtest.Password, "passphrase": "correct horse"}, nil)
		return c
	}
	run := func(c *Core, action string) {
		t.Helper()
		if code := call(t, c, "POST", "/api/v1/webdav/"+action, map[string]string{}, nil); code != http.StatusOK {
			t.Fatalf("%s: HTTP %d", action, code)
		}
	}
	check := func(who string, c *Core, youtube, bili []string) {
		t.Helper()
		if got := savedAccounts(t, c, ModeYouTube); !slices.Equal(got, youtube) {
			t.Errorf("%s: YouTube accounts %q, want %q", who, got, youtube)
		}
		if got := savedAccounts(t, c, ModeBili); !slices.Equal(got, bili) {
			t.Errorf("%s: Bilibili accounts %q, want %q", who, got, bili)
		}
	}

	phone := device(map[string]string{
		"Douyin/youtube-session.json": ytLoginFile("alice"), "Douyin/youtube-accounts.json": ytAccountsFile("alice", "bob"),
		"Douyin/bilibili-session.json": biliLoginFile("101"), "Douyin/bilibili-accounts.json": biliAccountsFile("101", "102"),
	})
	run(phone, "upload")
	// The tablet's Carol came by a sync from before account lists: only her session file holds her.
	tablet := device(map[string]string{
		"Douyin/youtube-session.json":  ytLoginFile("carol"),
		"Douyin/bilibili-session.json": biliLoginFile("103"), "Douyin/bilibili-accounts.json": biliAccountsFile("103"),
	})
	run(tablet, "restore")
	check("tablet", tablet, []string{"alice*", "bob", "carol"}, []string{"101*", "102", "103"})
	for _, name := range []string{"youtube-accounts.json", "bilibili-accounts.json"} {
		if fi, err := os.Stat(filepath.Join(tablet.env.profileDir, name)); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v, want mode 0600", name, fi, err)
		}
	}

	// Another phone knows Dave alone: its upload leaves the folder's others in.
	run(device(map[string]string{
		"Douyin/youtube-session.json": ytLoginFile("dave"), "Douyin/youtube-accounts.json": ytAccountsFile("dave"),
		"Douyin/bilibili-session.json": biliLoginFile("104"),
	}), "upload")
	fresh := device(nil)
	run(fresh, "restore")
	check("new device", fresh, []string{"alice", "bob", "dave*"}, []string{"101", "102", "104*"})
}
