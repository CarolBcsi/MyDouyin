package media

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// brokenRangeServer serves payload by Range, but its first `breaks` bodies that
// start past the preflight head stop after cut bytes with the connection
// closed, short of the Content-Length they declared: the netdisk CDN of #1198.
func brokenRangeServer(t *testing.T, payload []byte, breaks int32, cut int) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var broken atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, end, partial, ok := parseSingleByteRange(r.Header.Get("Range"), int64(len(payload)))
		if !ok {
			http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Type", "video/x-matroska")
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
		if partial {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.WriteHeader(http.StatusOK)
		}
		body := payload[start : end+1]
		if start >= vodHeadCacheSize && len(body) > cut && broken.Add(1) <= breaks {
			_, _ = w.Write(body[:cut])
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv, &broken
}

func mkvPayload(n int) []byte {
	payload := make([]byte, n)
	for i := range payload {
		payload[i] = byte((i*131 + i/509) & 0xff)
	}
	copy(payload, []byte{0x1a, 0x45, 0xdf, 0xa3})
	return payload
}

func fastProxyRetries(t *testing.T) {
	old := proxyRetryDelay
	proxyRetryDelay = 5 * time.Millisecond
	t.Cleanup(func() { proxyRetryDelay = old })
}

// getRange reads a ranged GET in full, returning the read error rather than
// failing on it: a short body is what the player sees as a dropped stream.
func getRange(t *testing.T, u string, start, end int) (int, []byte, error) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, u, nil)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", u, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return resp.StatusCode, body, err
}

// A seek in a netdisk MKV whose upstream body breaks off part way still hands
// the TV player every byte of the range it was promised (#1198).
func TestCoreProxyResumesUpstreamBodyThatBreaksOff(t *testing.T) {
	fastProxyRetries(t)
	payload := mkvPayload(3 << 20)
	cases := []struct {
		name        string
		noHeadCache bool
	}{
		{"cached head", false},
		{"no head cache", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.noHeadCache {
				t.Setenv("MYDOUYIN_NO_HEAD_CACHE", "1")
			}
			srv, broken := brokenRangeServer(t, payload, 2, 100<<10)
			pu, release, err := ExposeCoreProxy(context.Background(), srv.URL+"/movie.mkv", StreamOptions{}, true)
			if err != nil {
				t.Fatal(err)
			}
			defer release()

			start, end := 1<<20+7, 2<<20+11
			code, got, err := getRange(t, pu, start, end)
			if err != nil || code != http.StatusPartialContent {
				t.Fatalf("seek read: status=%d len=%d err=%v", code, len(got), err)
			}
			if string(got) != string(payload[start:end+1]) {
				t.Fatalf("seek body differs from the file: len=%d want=%d", len(got), end-start+1)
			}
			if broken.Load() < 2 {
				t.Fatalf("upstream broke off %d times, the test wants 2", broken.Load())
			}
		})
	}
}

// Resuming must not hold bytes back: what a slow upstream sent reaches the
// player while the upstream still holds the rest.
func TestCoreProxyRelaysSlowUpstreamBytesAtOnce(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000000")
		_, _ = w.Write(make([]byte, 1000))
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	pu, done, err := ExposeProxy(context.Background(), srv.URL+"/slow.mp4", StreamOptions{}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := make(chan error, 1)
	go func() {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, pu, nil)
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			defer resp.Body.Close()
			_, err = io.ReadFull(resp.Body, make([]byte, 1000))
		}
		got <- err
	}()
	select {
	case err := <-got:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the headers and first 1000 bytes did not reach the player")
	}
}

// An upstream that keeps breaking off is asked again a bounded number of
// times, then the player gets the short body and its own recovery takes over.
func TestCoreProxyGivesUpOnUpstreamThatKeepsBreakingOff(t *testing.T) {
	fastProxyRetries(t)
	payload := mkvPayload(3 << 20)
	srv, broken := brokenRangeServer(t, payload, 1<<20, 64<<10)
	pu, release, err := ExposeCoreProxy(context.Background(), srv.URL+"/movie.mkv", StreamOptions{}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	start, end := 1<<20, 2<<20
	_, got, err := getRange(t, pu, start, end)
	if err == nil || len(got) >= end-start+1 {
		t.Fatalf("want a short body, got len=%d err=%v", len(got), err)
	}
	if n := broken.Load(); n != proxyResumeMax+1 {
		t.Fatalf("upstream asked %d times, want %d", n, proxyResumeMax+1)
	}
}
