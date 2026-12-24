package core

import (
	"net/http"
	"slices"
	"testing"

	"douyin/internal/hub"
	"douyin/internal/plugin"
)

// #1149: with 新增平台默认隐藏 on, a plugin the user installs from the market
// shows, and still shows after the app restarts; a plugin the user hid stays
// hidden across restarts and updates until it is installed again.
func TestInstalledPluginVisibilitySurvivesRestart(t *testing.T) {
	t.Parallel()
	const id = "cctv_1149"
	t.Cleanup(func() { hub.UnregisterSource(id) })
	dataDir, cacheDir := t.TempDir(), t.TempDir()
	start := func() *Core {
		t.Helper()
		c, err := Start(dataDir, cacheDir, Config{})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	bundle := plugin.Bundle{
		ID: id,
		ManifestJSON: []byte(`{
			"id": "` + id + `", "version": "0.1.0", "name": "MyCCTV", "label": "央视直播",
			"group": "live_hub", "entry": "plugin.ts", "capabilities": ["home"],
			"channels": [{"id": "home", "title": "频道", "kind": "shelves"}],
			"network": {"baseUrl": "https://api.example", "proxyPolicy": "direct", "allowedHosts": ["*"]}
		}`),
		Files: map[string][]byte{"plugin.ts": []byte(`export async function homeFeed() { return { sections: [] }; }`)},
	}
	settings := func(c *Core) Settings {
		t.Helper()
		var s Settings
		if st := call(t, c, "GET", "/api/v1/settings", nil, &s); st != http.StatusOK {
			t.Fatalf("GET settings status = %d", st)
		}
		return s
	}
	shownInLiveHub := func(c *Core) bool {
		t.Helper()
		var ms struct {
			Modes []ModeInfo `json:"modes"`
		}
		if st := call(t, c, "GET", "/api/v1/modes", nil, &ms); st != http.StatusOK {
			t.Fatalf("GET modes status = %d", st)
		}
		listed := slices.ContainsFunc(ms.Modes, func(m ModeInfo) bool { return m.ID == id && m.Group == plugin.GroupLiveHub })
		return listed && !slices.Contains(settings(c).HiddenModes, Mode(id))
	}

	c := start()
	if st := call(t, c, "PUT", "/api/v1/settings", map[string]any{"newModesDisabled": true}, nil); st != http.StatusOK {
		t.Fatalf("PUT newModesDisabled status = %d", st)
	}
	if st := call(t, c, "POST", "/api/v1/plugins", bundle, nil); st != http.StatusOK {
		t.Fatalf("install status = %d", st)
	}
	if !shownInLiveHub(c) {
		t.Fatalf("installed plugin hidden right after install: %v", settings(c).HiddenModes)
	}
	c.Stop()

	c = start()
	if !shownInLiveHub(c) {
		t.Fatalf("installed plugin hidden after restart: %v", settings(c).HiddenModes)
	}

	// The user hides it themselves, with 新增平台默认隐藏 off so only their choice hides it.
	if st := call(t, c, "PUT", "/api/v1/settings", map[string]any{"newModesDisabled": false, "hiddenModes": []string{id}}, nil); st != http.StatusOK {
		t.Fatalf("PUT hiddenModes status = %d", st)
	}
	c.Stop()
	c = start()
	if shownInLiveHub(c) {
		t.Fatal("plugin the user hid came back after restart")
	}

	// Updating it keeps it hidden; installing it anew from the market shows it again, for good.
	if st := call(t, c, "POST", "/api/v1/plugins", bundle, nil); st != http.StatusOK {
		t.Fatalf("update status = %d", st)
	}
	if shownInLiveHub(c) {
		t.Fatal("updating a plugin the user hid showed it")
	}
	if st := call(t, c, "DELETE", "/api/v1/plugins/"+id, nil, nil); st != http.StatusOK {
		t.Fatalf("uninstall status = %d", st)
	}
	if st := call(t, c, "POST", "/api/v1/plugins", bundle, nil); st != http.StatusOK {
		t.Fatalf("reinstall status = %d", st)
	}
	if !shownInLiveHub(c) {
		t.Fatalf("reinstalled plugin still hidden: %v", settings(c).HiddenModes)
	}
	c.Stop()
	c = start()
	defer c.Stop()
	if !shownInLiveHub(c) {
		t.Fatalf("reinstalled plugin hidden after restart: %v", settings(c).HiddenModes)
	}
}
