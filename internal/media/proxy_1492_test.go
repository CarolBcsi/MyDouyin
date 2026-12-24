package media

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSeekWaitsForFirstByte1492(t *testing.T) {
	fastProxyRetries(t)
	old := upstreamIdle.Swap(int64(150 * time.Millisecond))
	t.Cleanup(func() { upstreamIdle.Store(old) })
	payload := mkvPayload(2 << 20)
	for _, mode := range []string{"cached", "uncached"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "uncached" {
				t.Setenv("MYDOUYIN_NO_HEAD_CACHE", "1")
			}
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				start, end, _, _ := parseSingleByteRange(r.Header.Get("Range"), int64(len(payload)))
				w.Header().Set("Content-Type", "video/mp4")
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
				w.Header().Set("Content-Length", fmt.Sprint(end-start+1))
				w.WriteHeader(http.StatusPartialContent)
				switch start {
				case 1 << 20:
					w.(http.Flusher).Flush() // disconnect with a positive declared length
				case 1<<20 + 1:
					w.(http.Flusher).Flush()
					<-r.Context().Done()
				default:
					_, _ = w.Write(payload[start : end+1])
				}
			}))
			defer up.Close()
			u, release, err := ExposeCoreProxy(t.Context(), up.URL+"/movie.mp4", StreamOptions{}, true)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			for _, start := range []int{1 << 20, 1<<20 + 1} {
				code, body, err := getRange(t, u, start, len(payload)-1)
				if code != http.StatusBadGateway || err != nil {
					t.Errorf("seek %d: HTTP %d, %d bytes, err=%v; want complete 502", start, code, len(body), err)
				}
			}
		})
	}
}

func TestSeekCancelDoesNotAffectNextRange1492(t *testing.T) {
	payload := mkvPayload(3 << 20)
	waiting, stopped, headClosed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, _, _, _ := parseSingleByteRange(r.Header.Get("Range"), int64(len(payload)))
		switch start {
		case 0:
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("Content-Range", "bytes 0-3145727/3145728")
			w.Header().Set("Content-Length", "3145728")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(payload[:vodHeadCacheSize])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			close(headClosed)
			return
		case 1 << 20:
			w.Header().Set("Content-Range", "bytes 1048576-3145727/3145728")
			w.Header().Set("Content-Length", "2097152")
			w.WriteHeader(http.StatusPartialContent)
			w.(http.Flusher).Flush()
			close(waiting)
			<-r.Context().Done()
			close(stopped)
			return
		}
		http.ServeContent(w, r, "movie.mp4", time.Time{}, bytes.NewReader(payload))
	}))
	defer up.Close()
	u, release, err := ExposeCoreProxy(t.Context(), up.URL+"/movie.mp4", StreamOptions{}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	req.Header.Set("Range", "bytes=1048576-")
	done := make(chan struct{})
	go func() {
		defer close(done)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			defer resp.Body.Close()
			_, _ = io.Copy(io.Discard, resp.Body)
		}
	}()
	select {
	case <-waiting:
	case <-time.After(2 * time.Second):
		t.Fatal("old seek did not reach upstream")
	}
	code, body, err := getRange(t, u, 2<<20, 2<<20+1023)
	cancel()
	if err != nil || code != http.StatusPartialContent || !bytes.Equal(body, payload[2<<20:2<<20+1024]) {
		t.Fatalf("overlapping seek: HTTP %d, %d bytes, err=%v", code, len(body), err)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("canceled seek still held upstream")
	}
	<-done
	select {
	case <-headClosed:
	case <-time.After(time.Second):
		t.Fatal("seek left the unused preflight download open")
	}
}
