package plugin

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// A proxy that stalls some of the danmaku windows used to leave an episode with
// those of its first five minutes only.
func TestDongpianDanmakuRetriesStalledWindows(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	tries := map[string]int{}
	var srv *httptest.Server
	srv = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch name := strings.TrimPrefix(r.URL.Path, "/cdn/"); {
		case strings.HasSuffix(name, "/source"):
			fmt.Fprintf(w, `{"status":"ready","manifestUrl":%q}`, srv.URL+"/cdn/manifest")
		case name == "manifest":
			_, _ = io.WriteString(w, `{"timebase":"milliseconds","segments":[{"url":"0"},{"url":"1"},{"url":"2"},{"url":"3"}]}`)
		default:
			if r.ProtoMajor != 1 {
				t.Errorf("window %s came over %s, sharing its connection", name, r.Proto)
			}
			mu.Lock()
			tries[name]++
			n := tries[name]
			mu.Unlock()
			if name != "0" && n < 3 { // answers, then nothing more comes
				_, _ = io.WriteString(w, `{"items":[`)
				w.(http.Flusher).Flush()
				<-r.Context().Done()
				return
			}
			fmt.Fprintf(w, `{"items":[[1%s0000,1,16777215,25,"窗口%s"]]}`, name, name)
		}
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	inst := newTestDongpianInstance(t, srv.URL, t.TempDir())
	inst.(*scriptInstance).testMaxTimeout = 100 * time.Millisecond
	host := inst.(*scriptInstance).net
	for _, tr := range []*http.Transport{host.tr, host.h1} {
		if tr.TLSClientConfig == nil {
			tr.TLSClientConfig = &tls.Config{}
		}
		tr.TLSClientConfig.RootCAs = srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	items, err := inst.Danmaku(ctx, DanmakuRequest{EpisodeID: "ep_1"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range items {
		got = append(got, it.Text)
	}
	if s := strings.Join(got, " "); s != "窗口0 窗口1 窗口2 窗口3" {
		t.Fatalf("danmaku = %q, want all four windows", s)
	}
}
