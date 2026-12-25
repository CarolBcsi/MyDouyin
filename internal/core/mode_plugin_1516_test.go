package core

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"douyin/internal/plugin"
)

// #1516: the route marked as playing is the one whose line opened, so that the
// one asked for in vain, or left by picking a quality, can be picked again.
func TestPluginMarksTheRouteThatPlays(t *testing.T) {
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".m3u8") {
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:6\n#EXTINF:5.0,\n/seg0.ts\n#EXT-X-ENDLIST\n")
			return
		}
		http.ServeContent(w, r, "v.mp4", time.Time{}, strings.NewReader("FAKE-VIDEO"))
	}))
	defer cdn.Close()
	c := startCore(t, Config{})
	registerFakeDongpian(t, c, cdn.URL)
	for _, tc := range []struct{ route, quality, want string }{
		{"auto", "", "auto"},
		{"bytevod-lv5", "", "bytevod-lv5"},
		{"bytevod-lv3", "", "official-v"},            // 官方S failed; the plugin went on to 官方V
		{"official-v", "bytevod-lv5", "bytevod-lv5"}, // the quality picked is another route's line
	} {
		var s PlaySession
		req := PlayRequest{Source: ModeDongpian, ID: "av_fanren_s1", RouteID: tc.route, Quality: tc.quality}
		if st := call(t, c, "POST", "/api/v1/play", req, &s); st != http.StatusOK {
			t.Fatalf("%+v: HTTP %d", tc, st)
		}
		got := ""
		for _, r := range s.Routes {
			if r.Active {
				got += r.ID
			}
		}
		if got != tc.want {
			t.Errorf("route %q quality %q: marked %q, want %q", tc.route, tc.quality, got, tc.want)
		}
	}

	p := &pluginMode{inst: &fakeDongpianInstance{}}
	p.inst.(*fakeDongpianInstance).M = plugin.Manifest{Routes: []plugin.RouteSpec{{ID: "auto"}, {ID: "primary", ProviderID: "primary"}}}
	live := plugin.ResolvedStream{ProviderID: "cdn-ali", Lines: []plugin.LineOption{{ID: "cdn-ali", ProviderID: "cdn-ali"}}}
	if got := p.activeRouteID(p.routeSpecs()[1], "", live); got != "primary" {
		t.Errorf("a route no line is named after: marked %q, want primary", got)
	}
}
