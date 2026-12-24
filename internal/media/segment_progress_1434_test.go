package media

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// #1434: a CDN stopped each time at the same place of a segment. The same
// bytes over again passed for a slow download, which is waited for longer.
func TestSegmentReceivedAgainIsNoProgress(t *testing.T) {
	t.Parallel()
	const size, stops = 200 << 10, 80 << 10
	broken := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".m3u8") {
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-TARGETDURATION:4\n#EXTINF:4.0,\na.ts\n#EXT-X-ENDLIST\n")
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(size))
		if broken {
			_, _ = w.Write(make([]byte, stops)) // then breaks off
			return
		}
		_, _ = w.Write(make([]byte, size))
	}))
	defer srv.Close()
	proxy := &streamProxy{routes: map[string]*proxyRoute{}, client: srv.Client()}
	u, release, err := proxy.registerOptions(context.Background(), srv.URL+"/index.m3u8", StreamOptions{}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	var route *proxyRoute
	for _, r := range proxy.routes {
		route = r
	}
	seg := playlistURL.FindString(string(get(t, u)))
	read := func() int64 {
		before, _ := route.progress()
		resp, err := http.Get(seg)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		after, _ := route.progress()
		return after - before
	}
	if n := read(); n != stops {
		t.Fatalf("the first try brought %d bytes, want %d", n, stops)
	}
	if n := read(); n != 0 {
		t.Fatalf("the same bytes again count as %d", n)
	}
	broken = false
	if n := read(); n != size-stops {
		t.Fatalf("the whole segment brought %d new bytes, want %d", n, size-stops)
	}
	if n := read(); n != size {
		t.Fatalf("a whole segment read anew, as after a seek back, counts %d, want %d", n, size)
	}
}
