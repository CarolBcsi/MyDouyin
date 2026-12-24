package core

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"douyin/internal/davsync"
	"douyin/internal/davsync/davtest"
)

func TestAndroidPortableSettings(t *testing.T) {
	t.Parallel()
	c := startCore(t, Config{})
	writeProfileFile(t, c, "Douyin/bilibili-session.json", `{"cookie":"login-secret"}`)
	if _, err := c.applySettings([]byte(`{"proxyUrl":"http://user:proxy-secret@localhost:8080","defaultSpeed":1.5,"danmaku":true,"hiddenModes":["bili"],"douyinFilter":{"blockedAuthors":[{"secUid":"sec-ad","name":"官方号"}]}}`)); err != nil {
		t.Fatal(err)
	}
	var data string
	if st := call(t, c, "POST", "/api/v1/backup/settings/export", map[string]string{"theme": "light"}, &data); st != 200 {
		t.Fatalf("export: %d", st)
	}
	var file struct {
		Format   string
		Version  int
		Settings map[string]any
	}
	if json.Unmarshal([]byte(data), &file) != nil || file.Format != "mydouyin-settings" || file.Version != 1 || file.Settings["theme"] != "light" || strings.Contains(data, "secret") {
		t.Fatal("expected desktop format and actual theme without credentials")
	}
	other := startCore(t, Config{})
	apply := func(raw string) int {
		return call(t, other, "POST", "/api/v1/backup/settings/import", map[string]string{"data": raw}, nil)
	}
	old := other.env.settings.Get()
	for _, bad := range []string{
		data[:len(data)/2],
		strings.Replace(data, "mydouyin-settings", "another", 1),
		strings.Replace(data, `"version": 1`, `"version": 2`, 1),
		`{"format":"mydouyin-settings","version":1,"settings":null}`,
		`{"format":"mydouyin-settings","version":1,"settings":{"danmaku":false,"defaultSpeed":"oops"}}`,
		`{"format":"mydouyin-settings","version":1,"settings":{"danmaku":false,"defaultSpeed":99}}`,
	} {
		if apply(bad) == 200 || !reflect.DeepEqual(old, other.env.settings.Get()) {
			t.Fatal("invalid file accepted or changed local settings")
		}
	}
	if apply(strings.Replace(data, `"settings": {`, `"future":{},"settings": {"future":[],"proxyUrl":"http://foreign",`, 1)) != 200 {
		t.Fatal("unknown fields rejected")
	}
	s := other.env.settings.Get()
	if s.Theme != "light" || s.DefaultSpeed != 1.5 || !s.Danmaku || len(s.HiddenModes) != 1 || len(s.DouyinFilter.BlockedAuthors) != 1 || s.ProxyURL != old.ProxyURL {
		t.Fatalf("restored: %+v", s)
	}
}

func TestAndroidSettingsOnlyWebDAV(t *testing.T) {
	t.Parallel()
	dav := davtest.New("/dav/")
	srv := httptest.NewServer(dav)
	defer srv.Close()
	phone, tv := startCore(t, Config{}), startCore(t, Config{})
	for _, c := range []*Core{phone, tv} {
		call(t, c, "PUT", "/api/v1/webdav", map[string]string{"url": srv.URL + "/dav/", "user": davtest.User, "password": davtest.Password}, nil)
	}
	writeProfileFile(t, phone, "Douyin/bilibili-session.json", "secret-cookie")
	if st := call(t, phone, "POST", "/api/v1/webdav/settings/upload", map[string]string{"theme": "system"}, nil); st != 200 {
		t.Fatalf("upload without account passphrase: %d", st)
	}
	if b, ok := dav.File("/dav/" + androidSettingsName); !ok || strings.Contains(string(b), "secret-cookie") {
		t.Fatal("missing settings backup or leaked login")
	}
	if _, ok := dav.File("/dav/" + davsync.AccountsName); ok {
		t.Fatal("sent accounts")
	}
	if st := call(t, tv, "POST", "/api/v1/webdav/settings/restore", map[string]string{}, nil); st != 200 || tv.env.settings.Get().Theme != "system" || len(tv.accountFiles()) != 0 {
		t.Fatalf("restore: %d", st)
	}
}

func TestAndroidSessionVault(t *testing.T) {
	t.Parallel()
	phone, tv := startCore(t, Config{}), startCore(t, Config{})
	const login = "Douyin/bilibili-session.json"
	writeProfileFile(t, phone, login, "secret-cookie")
	writeProfileFile(t, tv, login, "original")
	const path = "/api/v1/backup/sessions/"
	if call(t, phone, "POST", path+"export", map[string]string{}, nil) == 200 {
		t.Fatal("no password")
	}
	var data string
	req := map[string]string{"password": "good password"}
	if call(t, phone, "POST", path+"export", req, &data) != 200 || !strings.Contains(data, "mydouyin-encrypted-sessions") || strings.Contains(data, "secret-cookie") || strings.Contains(data, "good password") {
		t.Fatal("expected encrypted session file")
	}
	read := func() string {
		b, _ := os.ReadFile(filepath.Join(tv.env.profileDir, "bilibili-session.json"))
		return string(b)
	}
	if call(t, tv, "POST", path+"import", map[string]string{"data": data, "password": "wrong"}, nil) == 200 || read() != "original" {
		t.Fatal("wrong password changed login")
	}
	req["data"] = data
	if call(t, tv, "POST", path+"import", req, nil) != 200 || read() != "secret-cookie" {
		t.Fatal("login not restored")
	}
}

// A backup of the desktop fits the phone, and the other way round: they count
// the danmaku size in other units and name Bilibili differently.
func TestSettingsBackupIsTheDesktops(t *testing.T) {
	t.Parallel()
	c := startCore(t, Config{})
	in := `{"format":"mydouyin-settings","version":1,"platform":"windows/amd64","settings":{"danmakuSize":22.5,"hiddenModes":["bilibili","live"]}}`
	if st := call(t, c, "POST", "/api/v1/backup/settings/import", map[string]string{"data": in}, nil); st != 200 {
		t.Fatalf("import: %d", st)
	}
	if s := c.env.settings.Get(); s.DanmakuSize != 1.25 || !reflect.DeepEqual(s.HiddenModes, []Mode{ModeBili, ModeLive}) {
		t.Fatalf("imported danmakuSize %v, hiddenModes %v; want 1.25, bili and live", s.DanmakuSize, s.HiddenModes)
	}
	var data string
	if st := call(t, c, "POST", "/api/v1/backup/settings/export", map[string]string{"theme": "dark"}, &data); st != 200 {
		t.Fatalf("export: %d", st)
	}
	var file struct {
		Settings struct {
			DanmakuSize float64
			HiddenModes []string
		}
	}
	if err := json.Unmarshal([]byte(data), &file); err != nil || file.Settings.DanmakuSize != 22.5 || !reflect.DeepEqual(file.Settings.HiddenModes, []string{"bilibili", "live"}) {
		t.Fatalf("exported %+v, %v; want what the desktop had", file.Settings, err)
	}
}
