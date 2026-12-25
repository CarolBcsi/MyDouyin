package plugin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// The script reports host.config().userAgent and the User-Agent the site saw on
// a request that sets its own.
func TestNetworkUserAgent(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(r.UserAgent()))
	}))
	defer srv.Close()
	const script = `
export async function homeFeed(_cursor) {
	const cfg = host.config();
	const r = await fetch(cfg.baseUrl + "/", { headers: { "User-Agent": "script/1" } });
	return { sections: [{ id: "s", title: "s", cards: [{ id: String(cfg.userAgent), title: await r.text(), playable: true }] }], has_more: false };
}`
	for _, tc := range []struct{ name, manifestUA, config, sent string }{
		{"set", " browser/1 (X11) ", "browser/1 (X11)", "browser/1 (X11)"},
		{"unset", "", "undefined", "script/1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(Manifest{ID: "ua", Name: "UA", Entry: "plugin.ts",
				Network: NetworkPolicy{BaseURL: srv.URL, UserAgent: tc.manifestUA}})
			if err != nil {
				t.Fatal(err)
			}
			fsys := fstest.MapFS{"manifest.json": {Data: raw}, "plugin.ts": {Data: []byte(script)}}
			m, err := readManifestFromFS(fsys, false, "")
			if err != nil {
				t.Fatal(err)
			}
			cp, err := compilePluginFS(m, fsys)
			if err != nil {
				t.Fatal(err)
			}
			inst, err := newScriptInstance(m, RuntimeConfig{Direct: true}, nil, cp)
			if err != nil {
				t.Fatal(err)
			}
			defer inst.Close()
			hf, err := inst.HomeFeed(context.Background(), "")
			if err != nil || len(hf.Sections) != 1 || len(hf.Sections[0].Cards) != 1 {
				t.Fatalf("HomeFeed = %+v, %v", hf, err)
			}
			if card := hf.Sections[0].Cards[0]; card.ID != tc.config || card.Title != tc.sent {
				t.Fatalf("config %q, sent %q; want %q, %q", card.ID, card.Title, tc.config, tc.sent)
			}
		})
	}
}

func TestManifestRejectsUnprintableUserAgent(t *testing.T) {
	t.Parallel()
	for _, ua := range []string{"a\r\nX-Evil: 1", "a\n", "a\x00b", "a\x7f", "浏览器/1"} {
		raw, err := json.Marshal(map[string]any{"id": "ua", "network": map[string]string{"userAgent": ua}})
		if err != nil {
			t.Fatal(err)
		}
		_, err = readManifestFromFS(fstest.MapFS{"manifest.json": {Data: raw}}, false, "")
		if err == nil || !strings.Contains(err.Error(), "network.userAgent") {
			t.Errorf("userAgent %q: err = %v", ua, err)
		}
	}
}
