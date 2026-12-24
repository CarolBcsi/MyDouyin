package media

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestStaticRangeWindows1441(t *testing.T) {
	payload := mkvPayload(19<<20 + 319)
	for _, mode := range []string{"cached", "uncached"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "uncached" {
				t.Setenv("MYDOUYIN_NO_HEAD_CACHE", "1")
			}
			var hits atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				span := r.Header.Get("Range")
				start, end, partial, ok := parseSingleByteRange(span, int64(len(payload)))
				if !ok || !partial || end-start+1 > 4<<20 {
					t.Errorf("unbounded upstream range %q", span)
				}
				http.ServeContent(w, r, "stream.mp4", time.Time{}, bytes.NewReader(payload))
			}))
			defer up.Close()
			u, release, err := localProxy.register(t.Context(), up.URL+"/Videos/4/stream.mp4?Static=true", nil, true)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			check := func(span string, start, end int) {
				t.Helper()
				req, _ := http.NewRequest(http.MethodGet, u, nil)
				req.Header.Set("Range", span)
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				want := fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload))
				if resp.StatusCode != 206 || resp.Header.Get("Content-Range") != want || resp.ContentLength != int64(end-start+1) {
					t.Fatalf("%s: HTTP %d, range=%q length=%d", span, resp.StatusCode, resp.Header.Get("Content-Range"), resp.ContentLength)
				}
				got, err := io.ReadAll(resp.Body)
				if err != nil || !bytes.Equal(got, payload[start:end+1]) {
					t.Fatalf("%s: body mismatch, %d bytes, err=%v", span, len(got), err)
				}
			}
			check("bytes=-8192", len(payload)-8192, len(payload)-1)
			if hits.Load() != 2 {
				t.Fatalf("preflight and tail probe used %d requests", hits.Load())
			}
			check("bytes=1689153-", 1689153, len(payload)-1)
			check("bytes=295943-12000000", 295943, 12000000)
		})
	}
}

func TestStaticRangeCancel1441(t *testing.T) {
	const total = 1011110891
	stopped := make(chan struct{})
	var requests atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, end, _, _ := parseSingleByteRange(r.Header.Get("Range"), total)
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Length", fmt.Sprint(end-start+1))
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, total))
		w.WriteHeader(http.StatusPartialContent)
		if start == 0 {
			_, _ = w.Write(make([]byte, vodHeadCacheSize))
			return
		}
		if requests.Add(1) != 1 || start != 1689153 || end-start+1 > 4<<20 {
			t.Errorf("unexpected seek %q", r.Header.Get("Range"))
		}
		_, _ = w.Write(make([]byte, 32<<10))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(stopped)
	}))
	defer up.Close()
	u, release, err := localProxy.register(t.Context(), up.URL+"/stream.mp4?Static=true", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	req.Header.Set("Range", "bytes=1689153-1011110890")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.ContentLength != total-1689153 || resp.StatusCode != 206 {
		t.Fatalf("HTTP %d, length %d", resp.StatusCode, resp.ContentLength)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("upstream still running after player disconnected")
	}
}
