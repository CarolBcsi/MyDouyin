package plugin

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/media"
)

// A stream the Jellyfin server sends to a CDN, by redirect or in an HLS
// playlist, plays through the media client. The CDN never sees Authorization,
// X-Emby-Token, or the Jellyfin token in URL, and LAN hosts are blocked.
func TestJellyfinStreamsFromCDN(t *testing.T) {
	const token = "tok_jf_pw_88887777"
	var (
		mu   sync.Mutex
		seen = map[string]*http.Request{}
	)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Host+r.URL.Path] = r
		mu.Unlock()
		switch r.URL.Host + r.URL.Path {
		case "cdn.example/movie.mkv":
			_, _ = io.WriteString(w, "MKV-BYTES")
		case "cdn.example/v/index.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXTINF:4,\nseg1.ts\n#EXTINF:4,\nhttp://cdn2.example/seg2.ts\n#EXTINF:4,\nhttp://nas.example/seg3.ts\n#EXT-X-ENDLIST\n")
		case "cdn.example/v/seg1.ts", "cdn2.example/seg2.ts", "nas.example/seg3.ts":
			_, _ = io.WriteString(w, "TS-BYTES")
		default:
			http.NotFound(w, r)
		}
	}))
	defer proxy.Close()

	mock, _ := newMockJellyfinServer(t, mockJellyfinOptions{})
	defer mock.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/Videos/mov_dune/stream.mkv"):
			http.Redirect(w, r, "http://cdn.example/movie.mkv?sig=1", http.StatusFound)
		case strings.HasSuffix(r.URL.Path, "/Videos/mov_dune/master.m3u8"):
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=8000000\nhttp://cdn.example/v/index.m3u8\n")
		default:
			mock.Config.Handler.ServeHTTP(w, r)
		}
	}))
	defer srv.Close()

	inst := openTestJellyfin(t, srv.URL, RegistryOptions{ProxyURL: proxy.URL})
	h := setTestLookup(inst, func(host string) []netip.Addr {
		switch host {
		case "cdn.example", "cdn2.example":
			return []netip.Addr{netip.MustParseAddr("203.0.113.10")}
		case "nas.example":
			return []netip.Addr{netip.MustParseAddr("192.168.1.9")}
		}
		return nil
	})
	ctx := context.Background()
	stream, err := inst.ResolvePlayable(ctx, "mov_dune", "")
	if err != nil {
		t.Fatalf("ResolvePlayable: %v", err)
	}
	open := func(source string) string {
		t.Helper()
		u, release, err := media.ExposeProxy(ctx, source, media.StreamOptions{Headers: stream.Headers, Client: inst.MediaClient()}, true)
		if err != nil {
			t.Fatalf("open %s: %v", source, err)
		}
		t.Cleanup(release)
		return u
	}
	get := func(u string) (int, string) {
		t.Helper()
		resp, err := http.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	uris := func(playlist string) (out []string) {
		for line := range strings.Lines(playlist) {
			if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
				out = append(out, line)
			}
		}
		return out
	}

	if _, body := get(open(stream.StreamURL)); body != "MKV-BYTES" {
		t.Fatalf("direct line body = %q", body)
	}
	var hls string
	for _, l := range stream.Lines {
		if l.URLKind == "hls" {
			hls = l.URL
			break
		}
	}
	_, master := get(open(hls))
	if len(uris(master)) != 1 {
		t.Fatalf("master playlist = %q", master)
	}
	_, index := get(uris(master)[0])
	segs := uris(index)
	if len(segs) != 3 {
		t.Fatalf("variant playlist = %q", index)
	}
	for _, seg := range segs[:2] {
		if _, body := get(seg); body != "TS-BYTES" {
			t.Fatalf("segment %s body = %q", seg, body)
		}
	}
	if st, _ := get(segs[2]); st == http.StatusOK {
		t.Fatal("a playlist reached a host on the LAN")
	}

	mu.Lock()
	defer mu.Unlock()
	if seen["nas.example/seg3.ts"] != nil {
		t.Fatal("the LAN host was requested through the proxy")
	}
	for _, want := range []string{"cdn.example/movie.mkv", "cdn.example/v/index.m3u8", "cdn2.example/seg2.ts"} {
		if seen[want] == nil {
			t.Fatalf("%s was never requested", want)
		}
	}
	for name, r := range seen {
		if strings.Contains(r.URL.String(), token) {
			t.Errorf("%s got the token in its URL: %s", name, r.URL)
		}
		for k, v := range r.Header {
			lk := strings.ToLower(k)
			if lk == "authorization" || strings.HasPrefix(lk, "x-emby") || strings.Contains(strings.Join(v, " "), token) {
				t.Errorf("%s got sensitive header %s: %v", name, k, v)
			}
		}
	}
	cdn := &url.URL{Scheme: "http", Host: "cdn.example", Path: "/movie.mkv"}
	if inst.(OriginAuthorizer).IsConfiguredOrigin(cdn) {
		t.Error("the CDN became a configured origin, which opens images to it")
	}
	if resp, err := h.client.Get(cdn.String()); err == nil {
		resp.Body.Close()
		t.Error("the plugin's own fetch reached the CDN")
	}
}

func TestJellyfinMediaClientRefusesRebinding(t *testing.T) {
	var hits atomic.Int32
	lan := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer lan.Close()
	mock, _ := newMockJellyfinServer(t, mockJellyfinOptions{})
	defer mock.Close()
	inst := openTestJellyfin(t, mock.URL, RegistryOptions{})
	if err := inst.Reconfigure(RuntimeConfig{Direct: true}); err != nil {
		t.Fatal(err)
	}
	var lookups atomic.Int32
	setTestLookup(inst, func(string) []netip.Addr {
		if lookups.Add(1) == 1 {
			return []netip.Addr{netip.MustParseAddr("203.0.113.10")}
		}
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	})
	_, port, _ := strings.Cut(strings.TrimPrefix(lan.URL, "http://"), ":")
	resp, err := inst.MediaClient().Get("http://rebind.example:" + port + "/")
	if err == nil {
		resp.Body.Close()
	}
	if err == nil || hits.Load() != 0 || !strings.Contains(err.Error(), "no public address") {
		t.Fatalf("err = %v, hits = %d, want the dial refused", err, hits.Load())
	}
}

func TestJellyfinMediaClientKeepsLANFromProxy(t *testing.T) {
	var (
		mu      sync.Mutex
		proxied []string
	)
	proxy := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		proxied = append(proxied, r.URL.Host)
	}))
	defer proxy.Close()
	mock, _ := newMockJellyfinServer(t, mockJellyfinOptions{})
	defer mock.Close()
	inst := openTestJellyfin(t, mock.URL, RegistryOptions{ProxyURL: proxy.URL})
	setTestLookup(inst, func(host string) []netip.Addr {
		if host == "mixed.example" {
			return []netip.Addr{netip.MustParseAddr("203.0.113.10"), netip.MustParseAddr("192.168.1.9")}
		}
		return nil
	})
	for _, host := range []string{"2130706433", "0x7f000001", "127.1", "0177.0.0.1", "127.1.", "mixed.example", "cdn.example"} {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+host+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		if resp, err := inst.MediaClient().Do(req); err == nil {
			resp.Body.Close()
		}
		cancel()
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(proxied, []string{"cdn.example"}) {
		t.Fatalf("the proxy was asked for %q, want only cdn.example", proxied)
	}
}

func TestJellyfinForeignTranscodingURLGetsNoToken(t *testing.T) {
	const foreign = "https://transcode.example/hls/master.m3u8?sig=a%2Fb"
	mock, _ := newMockJellyfinServer(t, mockJellyfinOptions{})
	defer mock.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/PlaybackInfo") {
			_, _ = io.WriteString(w, `{"PlaySessionId":"ps","MediaSources":[{"Id":"ms","Container":"mkv","SupportsDirectPlay":false,"TranscodingUrl":"`+foreign+`"}]}`)
			return
		}
		mock.Config.Handler.ServeHTTP(w, r)
	}))
	defer srv.Close()
	stream, err := openTestJellyfin(t, srv.URL, RegistryOptions{}).ResolvePlayable(context.Background(), "mov_dune", "")
	if err != nil {
		t.Fatal(err)
	}
	if stream.StreamURL != foreign {
		t.Fatalf("stream URL = %s, want %s", stream.StreamURL, foreign)
	}
	if strings.Contains(stream.StreamURL, "api_key") || strings.Contains(stream.StreamURL, "tok_jf_") {
		t.Fatalf("foreign TranscodingUrl must never receive server token: %s", stream.StreamURL)
	}
}
