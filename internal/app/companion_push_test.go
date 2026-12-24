package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"douyin/internal/comic"
	"douyin/internal/companion"
	"douyin/internal/companiond"
	"douyin/internal/plugin"
	"github.com/egoist/mygo/ui"
)

const pushSourceJS = "class SyncSource extends ComicSource {\n  name = \"Sync Source\"\n  key = \"sync_src\"\n  version = \"1.0.0\"\n  settings = {\n    line: { title: \"线路\", type: \"select\", options: [{ value: \"a\", text: \"A\" }, { value: \"b\", text: \"B\" }], default: \"a\" },\n    api_token: { title: \"API Token\", type: \"input\", default: \"\" }\n  }\n}\n"

func writeProfile(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, data := range files {
		if err := writeCompanionFileAtomic(filepath.Join(dir, filepath.FromSlash(name)), []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
}

func pairWith(t *testing.T, a *app, nas *companiond.Server) {
	t.Helper()
	code, _ := nas.NewPairCode()
	if _, _, err := a.companionClientPair(context.Background(), fmt.Sprintf("127.0.0.1:%d", nas.CompanionPort()), code); err != nil {
		t.Fatal(err)
	}
}

func shelfTitles(t *testing.T, dir string) string {
	t.Helper()
	mgr := comic.NewManager(dir, "")
	defer mgr.Close()
	var titles []string
	for _, e := range mgr.Shelf() {
		titles = append(titles, e.Title)
	}
	return strings.Join(titles, ",")
}

// One desktop pushes its plugins, their settings, comic sources and logins
// from 设置. The companion merges them, and another desktop pulls them without
// losing its own.
func TestPushToCompanionReachesAnotherDesktop(t *testing.T) {
	nasDir := t.TempDir()
	nas, err := companiond.New(companiond.Config{DataDir: nasDir, EphemeralPort: true, AdminAddr: "127.0.0.1:0", AdminToken: "tok", Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	if err := nas.Start(); err != nil {
		t.Fatal(err)
	}
	defer nas.Close()
	nasProfile := filepath.Join(nasDir, "Douyin")
	writeProfile(t, nasProfile, map[string]string{
		"emby-kv.json":           `{"only_on_nas":"kept"}`,
		"comic-shelf.json":       `[{"sourceKey":"sync_src","comicId":"n","title":"NAS漫画","updatedAt":"2026-01-01T00:00:00Z"}]`,
		"bilibili-session.json":  `{"SESSDATA":"nas-bili","DedeUserID":"1"}`,
		"renren-session.json":    `{}`,
		"comic-sources.json":     `[]`,
		"twitter-session.json":   `{}`,
		"huya-cookies.json":      `[]`,
		"live-follows.json":      `{"channels":[]}`,
		"tvbox/tvbox-state.json": `{}`,
	})

	a, dir := newCompanionClientTestApp(t, `{"companionMode":"client","proxyUrl":"","tiktokRegion":"JP","downloadDir":"/pc/dl","danmakuBlock":["剧透"]}`)
	writeProfile(t, dir, map[string]string{
		"emby-kv.json":                 `{"prefs":"{\"maxBitrate\":\"8000000\"}"}`,
		"emby-secrets.json":            `{"active_token":"tok-emby"}`,
		"emby-origins.json":            `["http://192.168.1.5:8096"]`,
		"comic-sources/sync_src.js":    pushSourceJS,
		"comic-sources.json":           `[{"key":"sync_src","enabled":true,"networkMode":"custom","proxyUrl":"http://127.0.0.1:7890"}]`,
		"comic-settings-sync_src.json": `{"line":"b"}`,
		"comic-shelf.json":             `[{"sourceKey":"sync_src","comicId":"d","title":"电脑漫画","updatedAt":"2026-02-01T00:00:00Z"}]`,
		"bilibili-session.json":        `{}`,
	})
	bundle, _ := plugin.BuiltinBundle("emby")
	if _, err := a.ensurePluginRegistry().Install(bundle); err != nil {
		t.Fatal(err)
	}
	pairWith(t, a, nas)
	a.comp.mode = companionModeClient

	tt := ui.NewTester(func(c *ui.Context) {
		a.companionClientRows(c, func(label, note string, control func()) {
			ui.Text(c, tl(label))
			if control != nil {
				control()
			}
		})
	}, 700, 900)
	push := func() {
		t.Helper()
		tt.Frame()
		if err := tt.Click("推送到伴侣"); err != nil {
			t.Fatalf("%v; %q", err, tt.Texts())
		}
		for deadline := time.After(giveUp); a.comp.cli.syncing; {
			select {
			case fn := <-a.posted:
				fn()
			case <-deadline:
				t.Fatal("the push did not end")
			}
		}
		if a.comp.cli.lastErr != "" {
			t.Fatal(a.comp.cli.lastErr)
		}
	}
	push()

	read := func(name string) string {
		b, _ := os.ReadFile(filepath.Join(nasProfile, filepath.FromSlash(name)))
		return string(b)
	}
	for name, wants := range map[string][]string{
		"emby-kv.json":                 {"only_on_nas", "8000000"},
		"emby-secrets.json":            {"tok-emby"},
		"emby-origins.json":            {"192.168.1.5"},
		"comic-sources/sync_src.js":    {"SyncSource"},
		"comic-settings-sync_src.json": {`"b"`},
		"bilibili-session.json":        {"nas-bili"}, // this desktop is signed out
		"settings.json":                {"JP", "剧透"},
	} {
		for _, want := range wants {
			if !strings.Contains(read(name), want) {
				t.Errorf("%s on the companion lacks %q: %s", name, want, read(name))
			}
		}
	}
	if s := read("settings.json"); strings.Contains(s, "/pc/dl") {
		t.Errorf("this computer's own settings were kept: %s", s)
	}
	if s := read("comic-sources.json"); strings.Contains(s, "7890") {
		t.Errorf("this computer's loopback proxy was kept: %s", s)
	}
	if m, ok := nas.Plugins().Manifest("emby"); !ok || m.Label == "" {
		t.Error("the plugin was not installed")
	}
	if got := shelfTitles(t, nasProfile); got != "NAS漫画,电脑漫画" {
		t.Errorf("companion shelf %q", got)
	}

	before := map[string]string{}
	for _, name := range []string{"emby-kv.json", "comic-shelf.json", "comic-sources.json", "settings.json", "emby-origins.json"} {
		before[name] = read(name)
	}
	push()
	for name, was := range before {
		if read(name) != was {
			t.Errorf("a second push changed %s:\n%s\n%s", name, was, read(name))
		}
	}

	b, dir2 := newCompanionClientTestApp(t, `{"companionMode":"client"}`)
	b.comp.cli.deviceID = "second-desktop"
	writeProfile(t, dir2, map[string]string{
		"comic-shelf.json": `[{"sourceKey":"x","comicId":"o","title":"本机漫画","updatedAt":"2026-03-01T00:00:00Z"}]`,
		"emby-kv.json":     `{"prefs":"{\"maxBitrate\":\"1000000\"}"}`,
	})
	if _, err := b.ensurePluginRegistry().Install(bundle); err != nil {
		t.Fatal(err)
	}
	bitrate := func() string {
		t.Helper()
		schema, err := b.ensurePlugin("emby").inst.(plugin.Configurable).SettingsSchema(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(schema)
		_, rest, _ := strings.Cut(string(raw), `"key":"max_bitrate"`)
		_, rest, _ = strings.Cut(rest, `"value":"`)
		v, _, _ := strings.Cut(rest, `"`)
		return v
	}
	if got := bitrate(); got != "1000000" {
		t.Fatalf("before the pull: %q", got)
	}
	pairWith(t, b, nas)
	if got := shelfTitles(t, dir2); got != "本机漫画,NAS漫画,电脑漫画" {
		t.Errorf("the second desktop's shelf %q", got)
	}
	if got := bitrate(); got != "8000000" {
		t.Errorf("the open plugin still uses %q", got)
	}
}

func TestPushNeedsACompanionThatTakesIt(t *testing.T) {
	srv := companion.NewServer(companion.ServerConfig{Port: companionPort(t), StateDir: t.TempDir(), Name: "旧伴侣"}, companion.Handlers{
		Export: func(context.Context, []string) (companion.Export, error) { return companion.Export{}, nil },
	})
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	a, _ := newCompanionClientTestApp(t, `{"companionMode":"client"}`)
	code, _ := srv.NewCode()
	if _, _, err := a.companionClientPair(context.Background(), fmt.Sprintf("127.0.0.1:%d", srv.Port()), code); err != nil {
		t.Fatal(err)
	}
	if _, err := companionPush(context.Background(), a.ensureCompanionClient(), nil, nil, nil); err == nil || !strings.Contains(err.Error(), "升级") {
		t.Fatalf("pushed to an old companion: %v", err)
	}
}
