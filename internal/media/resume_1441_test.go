package media

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// oneEncoder serves an HLS stream as Emby does one it transcodes: a request
// away from where the encoder is moves it there, and those it was taken from
// answer 404.
type oneEncoder struct {
	mu   sync.Mutex
	at   int
	move chan struct{}
	seen []int
}

func (e *oneEncoder) segment(w http.ResponseWriter, n int, ts []byte) {
	e.mu.Lock()
	e.seen = append(e.seen, n)
	if n < e.at || n > e.at+3 {
		close(e.move)
		e.move = make(chan struct{})
		e.at = n
	}
	moved := e.move
	e.mu.Unlock()
	select {
	case <-moved:
		http.Error(w, "gone", http.StatusNotFound)
	case <-time.After(60 * time.Millisecond):
		_, _ = w.Write(ts)
	}
}

func (e *oneEncoder) requests() []int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]int(nil), e.seen...)
}

// #1441: resuming a stream the server transcodes, the picture's segments
// answered 404, because the sound's reader went on asking for the first ones.
func TestTranscodedHLSResumeHasOneReader(t *testing.T) {
	old := splitAudioSupported
	splitAudioSupported = true
	defer func() { splitAudioSupported = old }()
	ts, err := os.ReadFile("../../testdata/ts/avc_aac.ts")
	if err != nil {
		t.Fatal(err)
	}
	enc := &oneEncoder{move: make(chan struct{})}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, ok := strings.CutSuffix(path.Base(r.URL.Path), ".ts"); ok {
			n, _ := strconv.Atoi(name)
			enc.segment(w, n, ts)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-TARGETDURATION:3\n")
		for i := range 700 {
			_, _ = io.WriteString(w, "#EXTINF:3.0,\nhls1/main/"+strconv.Itoa(i)+".ts\n")
		}
		_, _ = io.WriteString(w, "#EXT-X-ENDLIST\n")
	}))
	defer srv.Close()
	proxy := &streamProxy{routes: map[string]*proxyRoute{}, client: srv.Client()}
	u, release, err := proxy.registerOptions(context.Background(), srv.URL+"/main.m3u8", StreamOptions{SplitAudio: true, OneReader: true}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	segs := playlistURL.FindAllString(string(get(t, u)), -1)
	if len(segs) != 700 {
		t.Fatalf("%d segments, want 700", len(segs))
	}
	if s, _ := tsStreams(get(t, segs[0]), isSplitSoundType); len(s) != 1 {
		t.Fatalf("the picture's segment lists sound %v, want its own", s)
	}
	resp, err := http.Get(u[:strings.LastIndexByte(u, '/')+1] + "audio.ts?from=0")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Fatal("a second reader for the sound is served")
	}
	for i := 634; i < 638; i++ {
		get(t, segs[i]) // fails on any status but 200
	}
	for _, n := range enc.requests() {
		if n != 0 && n < 634 {
			t.Fatalf("the server was asked for %v, away from the picture", enc.requests())
		}
	}
}

// zeros is a file of size bytes that takes no memory.
type zeros struct{ size, pos int64 }

func (z *zeros) Read(p []byte) (int, error) {
	n := min(int64(len(p)), z.size-z.pos)
	if n == 0 {
		return 0, io.EOF
	}
	clear(p[:n])
	z.pos += n
	return int(n), nil
}

func (z *zeros) Seek(off int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		off += z.pos
	case io.SeekEnd:
		off += z.size
	}
	z.pos = off
	return off, nil
}

// #1441: Media Foundation reads a file on from where it resumes, with a Range
// to the end. The upstream sends what the player reads of it and little more,
// and stops as the player leaves.
func TestMP4ResumeFarIntoAGigabyteReadsOnlyWhatPlays(t *testing.T) {
	t.Parallel()
	const size, at, reads = 1032510262, 293863424, 4 << 20
	var mu sync.Mutex
	var sent int64
	var active int
	done := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		start, _, _, _ := parseSingleByteRange(r.Header.Get("Range"), size)
		if start < at { // preflight
			http.ServeContent(w, r, "", time.Time{}, &zeros{size: size})
			return
		}
		mu.Lock()
		active++
		mu.Unlock()
		cw := &sentWriter{ResponseWriter: w}
		http.ServeContent(cw, r, "", time.Time{}, &zeros{size: size})
		mu.Lock()
		sent += cw.n
		active--
		mu.Unlock()
		select {
		case done <- struct{}{}:
		default:
		}
	}))
	defer srv.Close()
	proxy := &streamProxy{routes: map[string]*proxyRoute{}, client: srv.Client()}
	u, release, err := proxy.registerOptions(context.Background(), srv.URL+"/stream.mp4", StreamOptions{}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	req.Header.Set("Range", "bytes="+strconv.Itoa(at)+"-")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || resp.ContentLength != size-at {
		t.Fatalf("HTTP %d, %d bytes", resp.StatusCode, resp.ContentLength)
	}
	if _, err := io.CopyN(io.Discard, resp.Body, reads); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // the player's buffer is full: it reads no more
	leave()
	// A single player request may span several upstream windows.
	for deadline := time.After(5 * time.Second); ; {
		select {
		case <-done:
			mu.Lock()
			n, remaining := sent, active
			mu.Unlock()
			if remaining != 0 {
				continue
			}
			if n < reads || n > reads+(64<<20) {
				t.Fatalf("the upstream sent %d bytes for the %d played", n, reads)
			}
			return
		case <-deadline:
			t.Fatal("the upstream still sends after the player left")
		}
	}
}

type sentWriter struct {
	http.ResponseWriter
	n int64
}

func (w *sentWriter) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.n += int64(n)
	return n, err
}
