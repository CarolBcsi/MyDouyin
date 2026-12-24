package media

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// A netdisk may answer a later Range with a contradictory empty 206. The
// loopback proxy must turn that into a diagnostic 502 instead of forwarding an
// empty media response to ExoPlayer (#1127).
func TestStreamProxyRejectsEmptyRangedUpstreamResponse1127(t *testing.T) {
	t.Parallel()
	payload := bytes.Repeat([]byte("0123456789abcdef"), (vodHeadCacheSize+4096)/16+1)
	payload = payload[:vodHeadCacheSize+4096]
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		rangeHeader := r.Header.Get("Range")
		if rangeHeader == "bytes=0-" {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(payload)-1, len(payload)))
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(payload)
			return
		}
		if strings.HasPrefix(rangeHeader, "bytes=") {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", vodHeadCacheSize+1, vodHeadCacheSize+100, len(payload)))
			w.Header().Set("Content-Length", "0")
			w.WriteHeader(http.StatusPartialContent)
			return
		}
		http.Error(w, "missing range", http.StatusBadRequest)
	}))
	defer server.Close()

	proxyURL, release, err := localProxy.register(t.Context(), server.URL+"/clip.mp4", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	request, err := http.NewRequest(http.MethodGet, proxyURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", vodHeadCacheSize+1, vodHeadCacheSize+100))
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, readErr := io.ReadAll(response.Body)
	response.Body.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if response.StatusCode != http.StatusBadGateway {
		t.Fatalf("empty upstream response status=%d body=%q, want 502", response.StatusCode, body)
	}
	if !strings.Contains(string(body), "empty body") {
		t.Fatalf("502 body=%q does not explain the empty upstream response", body)
	}
}
