package companiond

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"douyin/internal/comic"
	"douyin/internal/companion"
	"douyin/internal/plugin"
)

const syncSourceJS = "class SyncSource extends ComicSource {\n  name = \"Sync Source\"\n  key = \"sync_src\"\n  version = \"1.0.0\"\n  settings = {\n    line: { title: \"线路\", type: \"select\", options: [{ value: \"a\", text: \"A\" }, { value: \"b\", text: \"B\" }], default: \"a\" },\n    api_token: { title: \"API Token\", type: \"input\", default: \"\" }\n  }\n}\n"

func newSettingsTestServer(t *testing.T) (*Server, func(method, path string, body any) (int, PluginSettingsView, string)) {
	t.Helper()
	srv, err := New(Config{DataDir: t.TempDir(), EphemeralPort: true, AdminAddr: "127.0.0.1:0", AdminToken: "tok", Logger: log.New(io.Discard, "", 0)})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	for _, id := range []string{"emby", "comic"} {
		b, ok := plugin.BuiltinBundle(id)
		if !ok {
			t.Fatalf("no bundle %s", id)
		}
		if _, err := srv.plugins.Install(b); err != nil {
			t.Fatal(err)
		}
	}
	return srv, func(method, path string, body any) (int, PluginSettingsView, string) {
		t.Helper()
		resp, raw := doAdminReq(t, nil, method, srv.AdminURL()+path, map[string]string{"Authorization": "Bearer tok", "Content-Type": "application/json"}, body)
		var v PluginSettingsView
		_ = json.Unmarshal(raw, &v)
		return resp.StatusCode, v, string(raw)
	}
}

func schemaField(v PluginSettingsView, key string) plugin.SettingField {
	if v.Schema != nil {
		for _, sec := range v.Schema.Sections {
			for _, f := range sec.Fields {
				if f.Key == key {
					return f
				}
			}
		}
	}
	return plugin.SettingField{}
}

func TestPluginSettingsChangeAndNeverShowSecrets(t *testing.T) {
	srv, call := newSettingsTestServer(t)
	const path = "/admin/api/plugins/emby/settings"

	resp, _ := doAdminReq(t, nil, http.MethodGet, srv.AdminURL()+path, nil, nil)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("settings without a login: %d", resp.StatusCode)
	}
	if code, v, raw := call(http.MethodGet, path, nil); code != http.StatusOK || schemaField(v, "server_url").Kind != plugin.SettingKindText {
		t.Fatalf("%d %s", code, raw)
	}
	code, v, raw := call(http.MethodPost, path, PluginSettingsRequest{Action: "set_server_url", Payload: map[string]string{"key": "server_url", "value": "http://192.168.1.5:8096"}})
	if code != http.StatusOK || schemaField(v, "server_url").Value != "http://192.168.1.5:8096" || v.Message == "" {
		t.Fatalf("%d %s", code, raw)
	}
	code, v, raw = call(http.MethodPost, path, PluginSettingsRequest{Action: "set_password", Payload: map[string]string{"key": "password", "value": "hunter2-secret"}})
	if code != http.StatusOK || !schemaField(v, "password").HasSecret || strings.Contains(raw, "hunter2-secret") {
		t.Fatalf("%d %s", code, raw)
	}
	if _, _, raw = call(http.MethodGet, path, nil); strings.Contains(raw, "hunter2-secret") {
		t.Fatalf("the password came back: %s", raw)
	}
	if saved, _ := os.ReadFile(filepath.Join(srv.douyinDir(), "emby-secrets.json")); !strings.Contains(string(saved), "hunter2-secret") {
		t.Fatalf("the password was not saved: %s", saved)
	}
	if code, _, _ = call(http.MethodGet, "/admin/api/plugins/weread/settings", nil); code != http.StatusBadRequest {
		t.Fatalf("a plugin without settings: %d", code)
	}
}

func TestComicSourceSettings(t *testing.T) {
	srv, call := newSettingsTestServer(t)
	const path = "/admin/api/plugins/comic/settings"
	for rel, data := range map[string]string{
		"Douyin/comic-sources/sync_src.js": syncSourceJS,
		"Douyin/comic-sources.json":        `[{"key":"sync_src","enabled":true}]`,
	} {
		if err := comic.MergeSyncFile(srv.douyinDir(), companion.File{Path: rel, Data: []byte(data)}); err != nil {
			t.Fatal(err)
		}
	}
	set := func(key, value string) (PluginSettingsView, string) {
		t.Helper()
		code, v, raw := call(http.MethodPost, path, PluginSettingsRequest{Comic: "setting", Payload: map[string]string{"key": "sync_src", "setting": key, "value": value}})
		if code != http.StatusOK || v.Comic == nil || len(v.Comic.Sources) != 1 {
			t.Fatalf("%s: %d %s", key, code, raw)
		}
		return v, raw
	}
	if v, _ := set("line", "b"); v.Comic.Sources[0].Settings[0].Value != "b" {
		t.Fatalf("line = %+v", v.Comic.Sources[0].Settings)
	}
	v, raw := set("api_token", "tok-123456")
	if s := v.Comic.Sources[0].Settings[1]; !s.Secret || !s.HasSecret || strings.Contains(raw, "tok-123456") {
		t.Fatalf("token shown: %s", raw)
	}
	if code, _, _ := call(http.MethodPost, path, PluginSettingsRequest{Comic: "setting", Payload: map[string]string{"key": "sync_src", "setting": "nope", "value": "x"}}); code != http.StatusBadRequest {
		t.Fatalf("an unknown setting: %d", code)
	}
	if _, v, _ = call(http.MethodPost, path, PluginSettingsRequest{Comic: "enable", Payload: map[string]string{"key": "sync_src", "value": "false"}}); v.Comic.Sources[0].Enabled {
		t.Fatal("still enabled")
	}
	if _, v, _ = call(http.MethodPost, path, PluginSettingsRequest{Comic: "remove", Payload: map[string]string{"key": "sync_src"}}); len(v.Comic.Sources) != 0 {
		t.Fatalf("still installed: %+v", v.Comic.Sources)
	}
}

// A backup restored over an open plugin joins its settings and is what the
// plugin then uses, not saved over by what it held.
func TestBackupRestoreReachesAnOpenPlugin(t *testing.T) {
	srv, call := newSettingsTestServer(t)
	const path = "/admin/api/plugins/emby/settings"
	call(http.MethodPost, path, PluginSettingsRequest{Action: "set_max_bitrate", Payload: map[string]string{"value": "8000000"}})
	raw, err := os.ReadFile(filepath.Join(srv.douyinDir(), "emby-kv.json"))
	if err != nil {
		t.Fatal(err)
	}
	restored := strings.ReplaceAll(string(raw), "8000000", "20000000")
	if restored == string(raw) {
		t.Fatalf("no bitrate in %s", raw)
	}
	if _, err := srv.applyBackupArchive(BackupArchive{PluginKV: map[string]json.RawMessage{"emby": json.RawMessage(restored)}}); err != nil {
		t.Fatal(err)
	}
	if _, v, raw := call(http.MethodGet, path, nil); schemaField(v, "max_bitrate").Value != "20000000" {
		t.Fatalf("after the restore: %s", raw)
	}
}
