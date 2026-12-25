package core

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"douyin/internal/companion"
)

// The desktop already lets a user add custom plugin-market index URLs; the TV
// must merge the same field (carried in Douyin/settings.json by the desktop
// companion) over the official market.
func TestPluginMarketMergesSettingsSources(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/index.json" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"plugins":[{"id":"extra-demo","label":"Extra","version":"1.0.0","downloadUrl":"https://example.com/extra-demo-1.0.0.mdp"}]}`))
	}))
	defer srv.Close()

	c := startCore(t, Config{})
	var st Settings
	if status := call(t, c, "PUT", "/api/v1/settings", map[string]any{
		"pluginMarketURLs": []string{"  " + srv.URL + "/index.json  ", "ftp://not-a-market", srv.URL + "/index.json"},
	}, &st); status != http.StatusOK {
		t.Fatalf("PUT /api/v1/settings status = %d", status)
	}
	want := []string{srv.URL + "/index.json"}
	if !slices.Equal(st.PluginMarketURLs, want) {
		t.Fatalf("settings sources = %v, want %v", st.PluginMarketURLs, want)
	}

	var resp struct {
		Plugins []MarketPlugin `json:"plugins"`
	}
	if status := call(t, c, "GET", "/api/v1/plugins/market", nil, &resp); status != http.StatusOK {
		t.Fatalf("GET /api/v1/plugins/market status = %d", status)
	}
	for _, p := range resp.Plugins {
		if p.ID == "extra-demo" {
			return
		}
	}
	t.Fatalf("market does not list the settings source's plugin: %+v", resp.Plugins)
}

// A sync brings the desktop's sources and takes back those removed there since;
// one set on this device alone stays.
func TestCompanionSyncsMarketSources(t *testing.T) {
	c := startCore(t, Config{})
	const own, a, b = "https://own.example/index.json", "https://a.example/index.json", "https://b.example/index.json"
	if st := call(t, c, "PUT", "/api/v1/settings", map[string]any{"pluginMarketURLs": []string{own}}, nil); st != http.StatusOK {
		t.Fatalf("PUT /api/v1/settings status = %d", st)
	}
	for _, step := range []struct {
		desktop string
		want    []string
	}{
		{`{"pluginMarketURLs":[" ` + a + ` ","ftp://skip","` + b + `"]}`, []string{own, a, b}},
		{`{"pluginMarketURLs":["` + b + `"]}`, []string{own, b}},
		{`{}`, []string{own}}, // the desktop leaves the field out once it has none
	} {
		files, ds, err := extractCompanionSnapshotData([]companion.File{{Path: "Douyin/settings.json", Data: []byte(step.desktop)}})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.applyCompanionSnapshot(companionSnapshot{PeerID: "pc", Files: files, Settings: ds}); err != nil {
			t.Fatal(err)
		}
		if got := c.env.settings.Get().PluginMarketURLs; !slices.Equal(got, step.want) {
			t.Fatalf("after %s: sources = %v, want %v", step.desktop, got, step.want)
		}
	}
}
