//go:build windows

package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// soundClip is a fast-start H.264 and AAC MP4 of about 9 MB, 10 s long.
func soundClip(t *testing.T) []byte {
	t.Helper()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg required to generate a fast-start MP4")
	}
	clip := filepath.Join(t.TempDir(), "clip.mp4")
	if out, err := exec.CommandContext(t.Context(), ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=640x360:r=30,noise=alls=60:allf=t",
		"-f", "lavfi", "-i", "sine=f=440:r=48000", "-t", "10", "-c:v", "libx264", "-preset", "ultrafast", "-b:v", "7M",
		"-pix_fmt", "yuv420p", "-c:a", "aac", "-ac", "2", "-movflags", "+faststart", clip).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
	data, err := os.ReadFile(clip)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// pacedCDN serves data by range, at 1.2 MB/s past the preflight's head. Once
// stop closes it sends nothing more.
func pacedCDN(t *testing.T, data []byte, stop <-chan struct{}) *httptest.Server {
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from, to, _, _ := parseSingleByteRange(r.Header.Get("Range"), int64(len(data)))
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Length", strconv.FormatInt(to-from+1, 10))
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, to, len(data)))
		w.WriteHeader(http.StatusPartialContent)
		const chunk = 32 << 10
		for ; from <= to; from += chunk {
			if from >= vodHeadCacheSize {
				select {
				case <-r.Context().Done():
					return
				case <-stop:
					<-r.Context().Done()
					return
				case <-time.After(chunk * time.Second / 1_200_000):
				}
			}
			if _, err := w.Write(data[from:min(from+chunk, to+1)]); err != nil {
				return
			}
			w.(http.Flusher).Flush()
		}
	}))
	t.Cleanup(cdn.Close)
	return cdn
}

// The first of the sound comes with its own bytes, not after the megabytes
// Media Foundation reads of a URL first (#1501), and is the same sound.
func TestMP4SplitSoundStartsInProcess(t *testing.T) {
	data := soundClip(t)
	open := func(inProcess bool) (time.Duration, []float32) {
		_, route := openMP4SplitTestRoute(t, pacedCDN(t, data, nil))
		route.mp4.active.Store(true)
		source := route.playerURL
		source = source[:len(source)-len("stream.mp4")] + mp4SplitAudio
		ensureMTAAnchor()
		began := time.Now()
		var dec *AudioDecoder
		var err error
		if inProcess {
			dec, err = openAudioReader(source, func() (uintptr, error) { return createMP4SplitReader(route.mp4) })
		} else {
			dec, err = openAudioDecoder(source)
		}
		if err != nil {
			t.Fatal(err)
		}
		defer dec.Close()
		pcm := make([]float32, 2*sampleRate)
		var took time.Duration
		for n := 0; n < len(pcm); {
			got, err := dec.Read(pcm[n:])
			if err != nil {
				t.Fatal(err)
			}
			if n == 0 {
				took = time.Since(began)
			}
			n += got
		}
		return took, pcm
	}
	overHTTP, http := open(false)
	inProcess, own := open(true)
	t.Logf("first sound after %v over HTTP, %v in process", overHTTP, inProcess)
	if inProcess >= overHTTP {
		t.Error("no sooner in process")
	}
	for i := range http {
		if d := http[i] - own[i]; d > 1e-4 || d < -1e-4 {
			t.Fatalf("sample %d: %v over HTTP, %v in process", i, http[i], own[i])
		}
	}
}

// A sound that waits for the CDN holds up no other one's reads, which come on
// the same Media Foundation threads, and ends as the split does.
func TestMP4SplitSoundWaitsAlone(t *testing.T) {
	data := soundClip(t)
	stop := make(chan struct{})
	close(stop)
	_, stuck := openMP4SplitTestRoute(t, pacedCDN(t, data, stop))
	_, fine := openMP4SplitTestRoute(t, pacedCDN(t, data, nil))
	ensureMTAAnchor()
	read := func(s *mp4Split) error {
		dec, err := openAudioReader("", func() (uintptr, error) { return createMP4SplitReader(s) })
		if err != nil {
			return err
		}
		defer dec.Close()
		_, err = dec.Read(make([]float32, 2*sampleRate))
		return err
	}
	const n = 8
	waiting := make(chan error, n)
	for range n {
		go func() { waiting <- read(stuck.mp4) }()
	}
	time.Sleep(300 * time.Millisecond)
	done := make(chan error, 1)
	go func() { done <- read(fine.mp4) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waited for another sound's CDN")
	}
	stuck.mp4.disable()
	for range n {
		select {
		case err := <-waiting:
			if err == nil {
				t.Fatal("decoded sound the CDN never sent")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("a read outlived the split")
		}
	}
	left := 0
	mp4Streams.Range(func(k, _ any) bool {
		if k.(*mp4Stream).r.split == stuck.mp4 {
			left++
		}
		return true
	})
	if left > 0 {
		t.Fatalf("%d streams never released", left)
	}
}

// A decoder that hangs gives way to the native player, and is closed when it
// answers after all.
func TestMP4SplitOpenLeavesAHungDecoder(t *testing.T) {
	data, _ := mp4SplitFixture("mp4a", false, 2*vodHeadCacheSize)
	_, cdn := newCountingCDN(t, data)
	proxyURL, route := openMP4SplitTestRoute(t, cdn)
	oldTimeout, oldOpen := mp4SplitOpenTimeout, openMP4SplitSound
	t.Cleanup(func() { mp4SplitOpenTimeout, openMP4SplitSound = oldTimeout, oldOpen })
	mp4SplitOpenTimeout = 50 * time.Millisecond
	answer, closed := make(chan struct{}), make(chan struct{})
	openMP4SplitSound = func(string, *mp4Split) *mp4Sound {
		<-answer
		return &mp4Sound{AudioDecoder: &AudioDecoder{closed: true}, onClose: func() { close(closed) }}
	}
	base := proxyURL[:len(proxyURL)-len("stream.mp4")]
	if l := openMP4Split(context.Background(), proxyURL, base, func() {}, StreamOptions{}, route.mp4); l != nil {
		t.Fatal("opened without its sound")
	}
	if route.mp4.active.Load() {
		t.Fatal("the split still answers for stream.mp4")
	}
	close(answer)
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the late decoder was not closed")
	}
}

type slowWriter struct{ http.ResponseWriter }

func (w slowWriter) Write(p []byte) (int, error) {
	time.Sleep(50 * time.Millisecond)
	return w.ResponseWriter.Write(p)
}

// Reading the rest of a preloaded video's index leaves its connection for the
// video (#1501).
func TestFinishPreloadedMP4KeepsItsConnection(t *testing.T) {
	old := splitAudioSupported
	splitAudioSupported = true
	t.Cleanup(func() { splitAudioSupported = old })
	data, _ := longMoovMP4(3 << 20)
	cdn, srv := newCountingCDN(t, data)
	// The preload's head comes at a pace that leaves the index for later.
	fast, slow := srv.Config.Handler, true
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slow {
			slow, w = false, slowWriter{w}
		}
		fast.ServeHTTP(w, r)
	})
	proxy := &streamProxy{routes: make(map[string]*proxyRoute), client: srv.Client()}
	proxyURL, release, err := proxy.registerOptions(t.Context(), srv.URL+"/video.mp4", StreamOptions{SplitMP4Audio: true}.forPreload(), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	route := proxy.routeOf(proxyURL)
	if route.mp4 != nil {
		t.Fatal("the preload read the whole index")
	}
	ctx, cancel := context.WithCancel(t.Context())
	route.finishPreloadedMP4(ctx)
	cancel()
	if route.mp4 == nil {
		t.Fatal("not split")
	}
	cdn.take()
	route.mp4.active.Store(true)
	r := &mp4SplitReader{split: route.mp4, ctx: t.Context()}
	at := len(route.mp4.head)
	got := make([]byte, 5000)
	if _, err := r.Seek(int64(at), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Read(got); err != nil && !errors.Is(err, context.Canceled) || !bytes.Equal(got, data[at:at+len(got)]) {
		t.Fatalf("wrong bytes after the index: %v", err)
	}
	if ranges, _ := cdn.take(); len(ranges) != 0 {
		t.Fatalf("asked the CDN again: %q", ranges)
	}
}
