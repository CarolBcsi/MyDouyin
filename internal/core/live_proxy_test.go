package core

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/media"
)

type stubLiveAdapter struct {
	base
	playFn func(ctx context.Context, scope *PlayScope, req PlayRequest) (PlaySession, error)
}

func (a *stubLiveAdapter) Play(ctx context.Context, scope *PlayScope, req PlayRequest) (PlaySession, error) {
	return a.playFn(ctx, scope, req)
}

// continuousLiveFLVHandler streams the FLV header + initial GOP and then keeps
// dripping FLV tags until the upstream client disconnects (r.Context().Done),
// invoking onDone when the connection closes so tests can prove zero leaked traffic.
func continuousLiveFLVHandler(file []byte, onBytes func(int64), onDone func()) http.HandlerFunc {
	hs := int(binary.BigEndian.Uint32(file[5:9]))
	head := file[:hs+4]
	type rawTag struct {
		kind   byte
		config bool
		ts     int64
		raw    []byte
	}
	var tags []rawTag
	for p := hs + 4; p+11 <= len(file); {
		size := int(file[p+1])<<16 | int(file[p+2])<<8 | int(file[p+3])
		kind := file[p] & 0x1f
		ts := int64(uint32(file[p+7])<<24 | uint32(file[p+4])<<16 | uint32(file[p+5])<<8 | uint32(file[p+6]))
		data := file[p+11 : p+11+size]
		cfg := kind == 18 ||
			(kind == 9 && ((data[0]&0x80 != 0 && data[0]&0x0f == 0) || (data[0]&0x80 == 0 && data[1] == 0))) ||
			(kind == 8 && data[0]>>4 == 10 && data[1] == 0)
		tags = append(tags, rawTag{kind: kind, config: cfg, ts: ts, raw: file[p : p+11+size+4]})
		p += 11 + size + 4
	}
	return func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if onDone != nil {
				onDone()
			}
		}()
		w.Header().Set("Content-Type", "video/x-flv")
		n, err := w.Write(head)
		if err != nil {
			return
		}
		if onBytes != nil {
			onBytes(int64(n))
		}
		videos := 0
		paced := false
		for _, tg := range tags {
			if !tg.config && tg.ts >= 4000 {
				break
			}
			if !paced && !tg.config && tg.kind == 9 {
				videos++
				if videos == 10 {
					w.(http.Flusher).Flush()
					select {
					case <-time.After(270 * time.Millisecond):
					case <-r.Context().Done():
						return
					}
					paced = true
				}
			}
			n, err := w.Write(tg.raw)
			if err != nil {
				return
			}
			if onBytes != nil {
				onBytes(int64(n))
			}
		}
		w.(http.Flusher).Flush()
		tick := time.NewTicker(25 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-tick.C:
				// Drip a small valid script-data tag to keep upstream traffic active until disconnect.
				tag := []byte{18, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 12}
				n, err := w.Write(tag)
				if err != nil {
					return
				}
				w.(http.Flusher).Flush()
				if onBytes != nil {
					onBytes(int64(n))
				}
			}
		}
	}
}

// Regression for #468: exiting a live room on Android sends DELETE /api/v1/play/{id},
// which must immediately tear down the core PlayScope, cancel the upstream HTTP-FLV
// connection, and stop all background traffic for both Douyin and Huya/MyLive streams.
func TestDeletePlaySessionStopsLiveFLVUpstreamTraffic(t *testing.T) {
	t.Parallel()
	avcFLV, err := os.ReadFile(filepath.Join("..", "..", "testdata", "flv", "avc_aac.flv"))
	if err != nil {
		t.Fatal(err)
	}
	hevcFLV, err := os.ReadFile(filepath.Join("..", "..", "testdata", "flv", "hevc_aac.flv"))
	if err != nil {
		t.Fatal(err)
	}
	huyaHEVCFLV := toHuyaAnnexBFLV(t, hevcFLV)

	for _, tc := range []struct {
		name string
		mode Mode
		flv  []byte
	}{
		{"douyin_live_flv", ModeDouyin, avcFLV},
		{"huya_live_flv", ModeLive, huyaHEVCFLV},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var upstreamBytes atomic.Int64
			var upstreamReqs atomic.Int32
			upstreamClosed := make(chan struct{}, 4)
			baseHandler := continuousLiveFLVHandler(
				tc.flv,
				func(n int64) { upstreamBytes.Add(n) },
				func() { upstreamClosed <- struct{}{} },
			)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				upstreamReqs.Add(1)
				baseHandler(w, r)
			}))
			t.Cleanup(srv.Close)

			c := startCore(t, Config{})
			c.modes[tc.mode] = &lazyMode{a: &stubLiveAdapter{
				playFn: func(ctx context.Context, scope *PlayScope, req PlayRequest) (PlaySession, error) {
					u, err := scope.Stream(ctx, srv.URL+"/live.flv", media.StreamOptions{}, false)
					if err != nil {
						return PlaySession{}, err
					}
					return PlaySession{
						ID:         req.ID,
						IsLive:     true,
						StreamURL:  u,
						StreamType: "hls",
					}, nil
				},
			}}

			var sess PlaySession
			if code := call(t, c, "POST", "/api/v1/play", PlayRequest{Source: tc.mode, ID: "room-1"}, &sess); code != http.StatusOK {
				t.Fatalf("POST /api/v1/play: HTTP %d", code)
			}
			if sess.SessionID == "" {
				t.Fatal("missing sessionId")
			}
			_ = mustGet200(t, sess.StreamURL)
			if upstreamBytes.Load() == 0 {
				t.Fatal("expected upstream FLV bytes before exit")
			}

			// Exit live room -> DELETE /api/v1/play/{id}.
			if code := call(t, c, "DELETE", "/api/v1/play/"+sess.SessionID, nil, nil); code != http.StatusOK {
				t.Fatalf("DELETE /api/v1/play/%s: HTTP %d", sess.SessionID, code)
			}
			// Idempotent second close succeeds cleanly.
			if code := call(t, c, "DELETE", "/api/v1/play/"+sess.SessionID, nil, nil); code != http.StatusOK {
				t.Fatalf("second DELETE /api/v1/play/%s: HTTP %d", sess.SessionID, code)
			}

			select {
			case <-upstreamClosed:
			case <-time.After(2 * time.Second):
				t.Fatal("upstream live FLV connection stayed open after DELETE /api/v1/play/{id}")
			}

			// Wait briefly and confirm no further bytes or reconnect requests happen.
			bytesAtClose := upstreamBytes.Load()
			time.Sleep(150 * time.Millisecond)
			if got := upstreamBytes.Load(); got != bytesAtClose {
				t.Fatalf("upstream traffic continued after session close: %d -> %d bytes", bytesAtClose, got)
			}
			if reqs := upstreamReqs.Load(); reqs != 1 {
				t.Fatalf("expected 1 upstream FLV request (zero reconnects), got %d", reqs)
			}

			resp, err := http.Get(sess.StreamURL)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusNotFound {
				t.Fatalf("proxy route still reachable after close: HTTP %d, want 404", resp.StatusCode)
			}
		})
	}
}

// Regression for #468: switching to a second live room releases the previous live
// session immediately instead of keeping up to keepSessions=3 live FLV pullers alive.
func TestOpeningNewLiveSessionReleasesPreviousLiveSession(t *testing.T) {
	t.Parallel()
	avcFLV, err := os.ReadFile(filepath.Join("..", "..", "testdata", "flv", "avc_aac.flv"))
	if err != nil {
		t.Fatal(err)
	}
	room1Closed := make(chan struct{}, 2)
	room2Closed := make(chan struct{}, 2)
	srv1 := httptest.NewServer(continuousLiveFLVHandler(avcFLV, nil, func() { room1Closed <- struct{}{} }))
	t.Cleanup(srv1.Close)
	srv2 := httptest.NewServer(continuousLiveFLVHandler(avcFLV, nil, func() { room2Closed <- struct{}{} }))
	t.Cleanup(srv2.Close)

	c := startCore(t, Config{})
	c.modes[ModeLive] = &lazyMode{a: &stubLiveAdapter{
		playFn: func(ctx context.Context, scope *PlayScope, req PlayRequest) (PlaySession, error) {
			target := srv1.URL + "/live.flv"
			if req.ID == "room-2" {
				target = srv2.URL + "/live.flv"
			}
			u, err := scope.Stream(ctx, target, media.StreamOptions{}, false)
			if err != nil {
				return PlaySession{}, err
			}
			return PlaySession{ID: req.ID, IsLive: true, StreamURL: u, StreamType: "hls"}, nil
		},
	}}

	var s1, s2 PlaySession
	if code := call(t, c, "POST", "/api/v1/play", PlayRequest{Source: ModeLive, ID: "room-1"}, &s1); code != http.StatusOK {
		t.Fatalf("play room-1: HTTP %d", code)
	}
	_ = mustGet200(t, s1.StreamURL)

	if code := call(t, c, "POST", "/api/v1/play", PlayRequest{Source: ModeLive, ID: "room-2"}, &s2); code != http.StatusOK {
		t.Fatalf("play room-2: HTTP %d", code)
	}
	_ = mustGet200(t, s2.StreamURL)

	select {
	case <-room1Closed:
	case <-time.After(2 * time.Second):
		t.Fatal("previous live room-1 upstream stayed open after opening live room-2")
	}

	select {
	case <-room2Closed:
		t.Fatal("active live room-2 upstream closed unexpectedly")
	default:
	}

	if code := call(t, c, "DELETE", "/api/v1/play/"+s2.SessionID, nil, nil); code != http.StatusOK {
		t.Fatalf("DELETE room-2: HTTP %d", code)
	}
	select {
	case <-room2Closed:
	case <-time.After(2 * time.Second):
		t.Fatal("live room-2 upstream stayed open after DELETE")
	}
}

// Regression for #468: if the client cancels POST /api/v1/play right as a live
// stream finishes opening, Core must release the scope instead of leaking it.
func TestCanceledPlayRequestReleasesLiveSession(t *testing.T) {
	t.Parallel()
	avcFLV, err := os.ReadFile(filepath.Join("..", "..", "testdata", "flv", "avc_aac.flv"))
	if err != nil {
		t.Fatal(err)
	}
	upstreamClosed := make(chan struct{}, 2)
	srv := httptest.NewServer(continuousLiveFLVHandler(avcFLV, nil, func() { upstreamClosed <- struct{}{} }))
	t.Cleanup(srv.Close)

	streamOpened := make(chan struct{})

	c := startCore(t, Config{})
	c.modes[ModeDouyin] = &lazyMode{a: &stubLiveAdapter{
		playFn: func(ctx context.Context, scope *PlayScope, req PlayRequest) (PlaySession, error) {
			u, err := scope.Stream(context.Background(), srv.URL+"/live.flv", media.StreamOptions{}, false)
			if err != nil {
				return PlaySession{}, err
			}
			close(streamOpened)
			// Wait for the HTTP server to observe the client cancel r.Context()
			// before returning a PlaySession, exercising Core.play's cancel check.
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
			}
			return PlaySession{ID: req.ID, IsLive: true, StreamURL: u, StreamType: "hls"}, nil
		},
	}}

	reqCtx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(reqCtx, http.MethodPost, c.Info().APIBaseURL+"/api/v1/play", strings.NewReader(`{"source":"douyin","id":"room-cancel"}`))
	req.Header.Set("Authorization", "Bearer "+c.Info().Token)
	done := make(chan error, 1)
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if resp != nil {
			resp.Body.Close()
		}
		done <- err
	}()

	<-streamOpened
	cancel()
	<-done

	select {
	case <-upstreamClosed:
	case <-time.After(2 * time.Second):
		t.Fatal("canceled POST /api/v1/play leaked a live upstream connection")
	}
}

// Android TV's ExoPlayer HlsMediaSource opens PlayScope.Stream URLs expecting
// an #EXTM3U playlist when vod=false, even when the live room serves HTTP-FLV
// (including Huya's Annex-B HEVC codec-12 FLV).
func TestPlayScopeStreamRemuxesLiveFLVToFMP4HLS(t *testing.T) {
	t.Parallel()
	avcFLV, err := os.ReadFile(filepath.Join("..", "..", "testdata", "flv", "avc_aac.flv"))
	if err != nil {
		t.Fatal(err)
	}
	hevcFLV, err := os.ReadFile(filepath.Join("..", "..", "testdata", "flv", "hevc_aac.flv"))
	if err != nil {
		t.Fatal(err)
	}
	huyaHEVCFLV := toHuyaAnnexBFLV(t, hevcFLV)

	for _, tc := range []struct {
		name   string
		flv    []byte
		fourCC string
	}{
		{"avc_http_flv", avcFLV, "avc1"},
		{"huya_annexb_hevc_http_flv", huyaHEVCFLV, "hvc1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stop := make(chan struct{})
			var gotReferer atomic.Value
			srv := httptest.NewServer(pacedLiveFLVHandler(tc.flv, stop, func(r *http.Request) {
				gotReferer.Store(r.Header.Get("Referer"))
			}))
			t.Cleanup(srv.Close)
			t.Cleanup(func() { close(stop) })

			scope := newScope(&env{})
			t.Cleanup(scope.release)
			streamURL, err := scope.Stream(context.Background(), srv.URL+"/live.flv", media.StreamOptions{
				Headers: map[string]string{"Referer": "https://www.huya.com/"},
			}, false)
			if err != nil {
				t.Fatalf("PlayScope.Stream: %v", err)
			}
			if !strings.HasSuffix(streamURL, "/stream.m3u8") {
				t.Fatalf("streamURL = %q, want .../stream.m3u8", streamURL)
			}
			if ref, _ := gotReferer.Load().(string); ref != "https://www.huya.com/" {
				t.Fatalf("upstream Referer = %q, want https://www.huya.com/", ref)
			}

			playlist := string(mustGet200(t, streamURL))
			if !strings.HasPrefix(playlist, "#EXTM3U\n") {
				t.Fatalf("expected #EXTM3U playlist, got raw prefix %q", playlist[:min(32, len(playlist))])
			}
			if !strings.Contains(playlist, `#EXT-X-MAP:URI="flv/init0.mp4"`) {
				t.Fatalf("playlist missing fMP4 #EXT-X-MAP:\n%s", playlist)
			}
			segs := regexp.MustCompile(`flv/\d+\.m4s`).FindAllString(playlist, -1)
			if len(segs) == 0 {
				t.Fatalf("playlist listed no .m4s segments:\n%s", playlist)
			}

			base := strings.TrimSuffix(streamURL, "stream.m3u8")
			initBytes := mustGet200(t, base+"flv/init0.mp4")
			if !bytes.Contains(initBytes, []byte("ftyp")) || !bytes.Contains(initBytes, []byte(tc.fourCC)) {
				t.Fatalf("init0.mp4 missing ftyp or %s", tc.fourCC)
			}
			edgeSeg := segs[len(segs)-1]
			segBytes := mustGet200(t, base+edgeSeg)
			if !bytes.Contains(segBytes[:min(64, len(segBytes))], []byte("moof")) || !bytes.Contains(segBytes, []byte("mdat")) {
				t.Fatalf("segment %s is not valid moof+mdat fMP4", edgeSeg)
			}

			// Releasing the PlayScope tears down the proxy route.
			scope.release()
			resp, err := http.Get(streamURL)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusNotFound {
				t.Fatalf("after release: GET %s returned %d, want 404", streamURL, resp.StatusCode)
			}
		})
	}
}

func mustGet200(t *testing.T, u string) []byte {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: HTTP %d: %s", u, resp.StatusCode, b)
	}
	return b
}

func pacedLiveFLVHandler(file []byte, stop <-chan struct{}, onReq func(*http.Request)) http.HandlerFunc {
	hs := int(binary.BigEndian.Uint32(file[5:9]))
	head := file[:hs+4]
	type rawTag struct {
		kind   byte
		config bool
		ts     int64
		raw    []byte
	}
	var tags []rawTag
	for p := hs + 4; p+11 <= len(file); {
		size := int(file[p+1])<<16 | int(file[p+2])<<8 | int(file[p+3])
		kind := file[p] & 0x1f
		ts := int64(uint32(file[p+7])<<24 | uint32(file[p+4])<<16 | uint32(file[p+5])<<8 | uint32(file[p+6]))
		data := file[p+11 : p+11+size]
		cfg := kind == 18 ||
			(kind == 9 && ((data[0]&0x80 != 0 && data[0]&0x0f == 0) || (data[0]&0x80 == 0 && data[1] == 0))) ||
			(kind == 8 && data[0]>>4 == 10 && data[1] == 0)
		tags = append(tags, rawTag{kind: kind, config: cfg, ts: ts, raw: file[p : p+11+size+4]})
		p += 11 + size + 4
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if onReq != nil {
			onReq(r)
		}
		w.Header().Set("Content-Type", "video/x-flv")
		_, _ = w.Write(head)
		videos := 0
		paced := false
		for _, tg := range tags {
			if !tg.config && tg.ts >= 4000 {
				break
			}
			if !paced && !tg.config && tg.kind == 9 {
				videos++
				if videos == 10 {
					w.(http.Flusher).Flush()
					time.Sleep(270 * time.Millisecond)
					paced = true
				}
			}
			if _, err := w.Write(tg.raw); err != nil {
				return
			}
		}
		w.(http.Flusher).Flush()
		select {
		case <-stop:
		case <-r.Context().Done():
		}
	}
}

// toHuyaAnnexBFLV converts an Enhanced RTMP hvc1 FLV fixture into codec-12
// Annex-B HEVC FLV tags.
func toHuyaAnnexBFLV(t *testing.T, b []byte) []byte {
	t.Helper()
	hs := int(binary.BigEndian.Uint32(b[5:9]))
	out := append([]byte(nil), b[:hs+4]...)
	for p := hs + 4; p+11 <= len(b); {
		size := int(b[p+1])<<16 | int(b[p+2])<<8 | int(b[p+3])
		kind := b[p] & 0x1f
		data := b[p+11 : p+11+size]
		if kind == 9 && data[0]&0x80 != 0 {
			ft, pkt, body := (data[0]>>4)&7, data[0]&0x0f, data[5:]
			switch pkt {
			case 0:
				if len(body) < 23 {
					t.Fatal("truncated hvcC in fixture")
				}
				var annexB []byte
				pos := 23
				for range int(body[22]) {
					num := int(binary.BigEndian.Uint16(body[pos+1 : pos+3]))
					pos += 3
					for range num {
						l := int(binary.BigEndian.Uint16(body[pos : pos+2]))
						pos += 2
						annexB = append(annexB, 0, 0, 0, 1)
						annexB = append(annexB, body[pos:pos+l]...)
						pos += l
					}
				}
				data = append([]byte{ft<<4 | 12, 0, 0, 0, 0}, annexB...)
			case 1, 3:
				cts := []byte{0, 0, 0}
				if pkt == 1 {
					cts, body = body[:3], body[3:]
				}
				var annexB []byte
				for q := 0; q+4 <= len(body); {
					l := int(binary.BigEndian.Uint32(body[q : q+4]))
					q += 4
					annexB = append(annexB, 0, 0, 1)
					annexB = append(annexB, body[q:q+l]...)
					q += l
				}
				data = append([]byte{ft<<4 | 12, 1, cts[0], cts[1], cts[2]}, annexB...)
			default:
				p += 11 + size + 4
				continue
			}
		}
		h := append([]byte(nil), b[p:p+11]...)
		h[1], h[2], h[3] = byte(len(data)>>16), byte(len(data)>>8), byte(len(data))
		out = append(out, h...)
		out = append(out, data...)
		out = binary.BigEndian.AppendUint32(out, uint32(11+len(data)))
		p += 11 + size + 4
	}
	return out
}
