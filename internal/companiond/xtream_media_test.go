package companiond

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"douyin/internal/live"
)

func TestXtreamMediaBoundary(t *testing.T) {
	p := live.PlatformHuya
	base, _ := url.Parse("https://cdn.huya.com/path/index.m3u8")
	for _, line := range []string{"http://127.0.0.1/a.ts", "//cdn.huya.com.example.org/a.ts", "file:///local", "https://user@cdn.huya.com/a.ts", "#EXT-X-KEY:METHOD=AES-128,URI=\"key\"\na.ts"} {
		if _, err := parseSegments(p, base, "#EXTM3U\n"+line); err == nil {
			t.Error(line)
		}
	}
	list, err := parseSegments(p, base, "#EXTM3U\n#EXT-X-MEDIA-SEQUENCE:42\npart.ts\n")
	if err != nil || list.first != 42 || list.urls[0] != "https://cdn.huya.com/path/part.ts" {
		t.Fatal(list, err)
	}
	if _, err := dialMedia(t.Context(), "tcp", "127.0.0.1:80"); !errors.Is(err, errMedia) {
		t.Fatal(err)
	}
}

type cancelWriter struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (w cancelWriter) Write(p []byte) (int, error) { w.cancel(); return w.ResponseRecorder.Write(p) }

// A room's FLV reaches the player as MPEG-TS, and stops when the player leaves.
func TestXtreamStreamStopsWithViewer(t *testing.T) {
	flv, err := os.ReadFile("../../testdata/flv/avc_aac.flv")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	src, feed := io.Pipe()
	defer src.Close()
	go func() {
		feed.Write(flv)
		<-ctx.Done() // the room goes on
		feed.CloseWithError(ctx.Err())
	}()
	w := cancelWriter{httptest.NewRecorder(), cancel}
	serveTransport(w, src, cancel)
	if ctx.Err() != context.Canceled || w.Code != 200 || w.Header().Get("Content-Type") != "video/mp2t" || w.Body.Len() == 0 || w.Body.Bytes()[0] != 0x47 {
		t.Fatal("stream did not run until the viewer left", ctx.Err(), w.Code, w.Body.Len())
	}
	rec := httptest.NewRecorder()
	serveTransport(rec, strings.NewReader("<html>not live</html>"), func() {})
	if rec.Code != 502 {
		t.Fatal("not a stream", rec.Code)
	}
}
