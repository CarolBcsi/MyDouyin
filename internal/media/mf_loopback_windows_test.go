//go:build windows

package media

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"
)

// AI subtitles called every source Windows did not reach a codec it lacks,
// so a proxy or network failure read as "无法解码此音轨" (#314): one it
// never reached says so.
func TestWindowsSubtitleSourceNotReachedIsNotACodec(t *testing.T) {
	t.Parallel()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	gone := "http://" + l.Addr().String() + "/sound.mp4"
	l.Close()
	err = decodeSubtitlePCM(t.Context(), gone, time.Second, func(time.Duration, []int16) bool { return true })
	if !errors.Is(err, errSubtitleUnreachable) {
		t.Fatalf("a loopback source no server answers: %v", err)
	}
}

// Opening a loopback HTTP stream through Source Reader passes direct proxy
// settings and invokes createLoopbackProxyLocator (#258).
func TestLoopbackSourceReaderInvokesDirectProxyLocator(t *testing.T) {
	t.Parallel()
	path, err := filepath.Abs("../../testdata/silent.mp4")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, path)
	}))
	defer srv.Close()

	before := loopbackProxyLocatorCalls.Load()
	f, err := Open(srv.URL + "/silent.mp4")
	if err != nil {
		t.Fatalf("Open loopback MP4: %v", err)
	}
	defer f.Close()
	if f.W <= 0 || f.H <= 0 {
		t.Fatalf("unexpected dimensions %dx%d", f.W, f.H)
	}
	if got := loopbackProxyLocatorCalls.Load() - before; got == 0 {
		t.Fatalf("loopbackProxyLocatorCalls did not increment on loopback Open")
	}
}
