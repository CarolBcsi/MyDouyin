package media

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"image/color"
	"math"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func be16(vs ...int) (b []byte) {
	for _, v := range vs {
		b = binary.BigEndian.AppendUint16(b, uint16(v))
	}
	return b
}

func testPGSSegment(kind byte, body ...[]byte) []byte {
	b := bytes.Join(body, nil)
	return append(append([]byte{kind}, be16(len(b))...), b...)
}

// testPGSScreen is a composition in state on a 1920×1080 frame: each show is
// an object placement from its object ID on.
func testPGSScreen(state, palette byte, shows ...[]byte) []byte {
	return testPGSSegment(0x16, be16(1920, 1080), []byte{0x10}, be16(1), []byte{state, 0, palette, byte(len(shows))}, bytes.Join(shows, nil))
}

func testPGSShow(object, x, y int) []byte {
	return append(append(be16(object), 0, 0), be16(x, y)...)
}

// testPGSBox is an object of w by h in palette entry 1, its first column 2.
// Its rows are a color, then a run of a two-byte length.
func testPGSBox(object, w, h int) []byte {
	row := []byte{2, 0, 0xC0 | byte((w-1)>>8), byte(w - 1), 1, 0, 0}
	rle := bytes.Repeat(row, h)
	return testPGSSegment(0x15, be16(object), []byte{0, 0xC0}, []byte{0, 0, 0}, be16(w, h), rle)
}

// testPGSPalette has white at alpha a as entry 1 and opaque red as 2.
func testPGSPalette(id, a byte) []byte {
	return testPGSSegment(0x14, []byte{id, 0, 1, 235, 128, 128, a, 2, 63, 240, 102, 255})
}

var testPGSEnd = testPGSSegment(0x80)

func testPGSWindowAt(x, y, w, h int) []byte {
	return testPGSSegment(0x17, []byte{1, 0}, be16(x, y, w, h))
}

// buildPGSMKV is a 24 s MKV in three segments of 8 s, with a Chinese PGS track
// 3 and an English one, 4, compressed:
//
//	1 s    a box at 860, 900 (track 4: at 10, 20)
//	3 s    the same box in another palette, a set that builds on the last
//	5 s    nothing
//	7 s    a box until the next set, which is at 17 s
//	17 s   a box for 2 s
func buildPGSMKV(t *testing.T) []byte {
	t.Helper()
	f32 := func(v float32) []byte { return binary.BigEndian.AppendUint32(nil, math.Float32bits(v)) }
	deflate := func(b []byte) []byte {
		var z bytes.Buffer
		w := zlib.NewWriter(&z)
		w.Write(b)
		w.Close()
		return z.Bytes()
	}
	set := func(parts ...[]byte) []byte { return bytes.Join(append(parts, testPGSEnd), nil) }
	box := func(x, y int) []byte {
		return set(testPGSScreen(0x80, 0, testPGSShow(7, x, y)), testPGSPalette(0, 255), testPGSBox(7, 200, 60))
	}
	compressed := encodeTestEBML(ebmlIDContentEncodings, encodeTestEBML(ebmlIDContentEncoding,
		encodeTestEBML(ebmlIDContentCompression, encodeTestEBML(ebmlIDContentCompAlgo, []byte{0}))))
	head := append(encodeTestEBML(ebmlIDInfo, append(
		encodeTestEBML(ebmlIDTimestampScale, []byte{0x0F, 0x42, 0x40}), encodeTestEBML(ebmlIDDuration, f32(24000))...)),
		encodeTestEBML(ebmlIDTracks, bytes.Join([][]byte{
			testMKVTrack(1, 1, "V_MPEGH/ISO/HEVC", testHVCC(), testMKVVideo()),
			testMKVTrack(3, 17, "S_HDMV/PGS", nil, encodeTestEBML(ebmlIDLanguage, []byte("chi"))),
			testMKVTrack(4, 17, "S_HDMV/PGS", nil, encodeTestEBML(ebmlIDLanguage, []byte("eng")), compressed),
		}, nil))...)
	cluster := func(ms int, blocks ...[]byte) []byte {
		return encodeTestEBML(ebmlIDCluster, append(encodeTestEBML(ebmlIDTimestamp, be16(ms)),
			append(testMKVSimpleBlock(1, 0, true, []byte{0, 0, 0, 4, 0x26, 0x01, 0xAA, 0x01}), bytes.Join(blocks, nil)...)...))
	}
	clusters := [][]byte{
		cluster(0,
			testMKVSimpleBlock(3, 1000, true, box(860, 900)),
			testMKVSimpleBlock(4, 1000, true, deflate(box(10, 20))),
			testMKVSimpleBlock(3, 3000, true, set(testPGSScreen(0, 1, testPGSShow(7, 860, 900)), testPGSPalette(1, 128))),
			testMKVSimpleBlock(3, 5000, true, set(testPGSScreen(0, 0))),
			testMKVSimpleBlock(3, 7000, true, box(100, 200))),
		cluster(8000),
		cluster(16000, testMKVBlockGroup(3, 1000, 2000, box(300, 400))),
	}
	at, cues := len(head), []byte(nil)
	for i, c := range clusters {
		cues = append(cues, encodeTestEBML(ebmlIDCuePoint, append(encodeTestEBML(ebmlIDCueTime, be16(8000*i)),
			encodeTestEBML(ebmlIDCueTrackPositions, append(encodeTestEBML(ebmlIDCueTrack, []byte{1}), encodeTestEBML(ebmlIDCueClusterPos, be16(at))...))...))...)
		at += len(c)
	}
	return append(encodeTestEBML(ebmlIDHeader, encodeTestEBML(0x4282, []byte("matroska"))),
		encodeTestEBML(ebmlIDSegment, append(append(head, bytes.Join(clusters, nil)...), encodeTestEBML(ebmlIDCues, cues)...))...)
}

// servePGSMKV streams buildPGSMKV through the proxy, every segment a request.
func servePGSMKV(t *testing.T) (proxyURL string, segments []string, requests *atomic.Int32) {
	t.Helper()
	data := buildPGSMKV(t)
	requests = new(atomic.Int32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "video/x-matroska")
		http.ServeContent(w, r, "pgs.mkv", time.Time{}, bytes.NewReader(data))
	}))
	t.Cleanup(srv.Close)
	u, release, err := localProxy.registerOptions(context.Background(), srv.URL+"/pgs.mkv", StreamOptions{Client: srv.Client()}, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	localProxy.routeOf(u).mkvPlan.head = nil // as in a file far longer than what is read up front
	_, _, segments = fetchMKVPlaylists(t, u)
	if len(segments) != 3 {
		t.Fatalf("%d segments, want 3", len(segments))
	}
	return u, segments, requests
}

// pgsShown asks as a player does until the track's subtitle at at is read.
func pgsShown(t *testing.T, u string, track uint64, at time.Duration) (*SubtitlePicture, time.Duration) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		pic, next, reading := MKVSubtitlePictureForProxy(u, track, at)
		if !reading || next != pgsPoll {
			return pic, next
		}
		if time.Now().After(deadline) {
			t.Fatalf("track %d at %v: still reading", track, at)
		}
	}
}

func wantPGSBox(t *testing.T, pic *SubtitlePicture, x, y int, fill color.RGBA) {
	t.Helper()
	if pic == nil || len(pic.Parts) != 1 || pic.W != 1920 || pic.H != 1080 {
		t.Fatalf("subtitle = %+v, want one picture on 1920×1080", pic)
	}
	p := pic.Parts[0]
	if p.X != x || p.Y != y || p.Image.Rect.Dx() != 200 || p.Image.Rect.Dy() != 60 {
		t.Fatalf("picture at %d,%d of %v, want 200×60 at %d,%d", p.X, p.Y, p.Image.Rect, x, y)
	}
	if got := p.Image.RGBAAt(199, 59); got != fill {
		t.Fatalf("fill = %v, want %v", got, fill)
	}
}

// PGS tracks are listed, and the one watched shows each display set from its
// time to the next, in its place and colors.
func TestMKVPGSShowsWhereAndWhen(t *testing.T) {
	t.Parallel()
	u, segs, _ := servePGSMKV(t)
	_, _, subs := MKVTracksForProxy(u)
	if len(subs) != 2 || !subs[0].Picture() || subs[0].Label != "中文 · PGS" || subs[1].Label != "English · PGS" {
		t.Fatalf("subtitle tracks = %+v", subs)
	}
	for _, s := range segs {
		getText(t, s)
	}
	white, half := color.RGBA{255, 255, 255, 255}, color.RGBA{128, 128, 128, 128}
	if pic, next := pgsShown(t, u, 3, 500*time.Millisecond); pic != nil || next != 500*time.Millisecond {
		t.Fatalf("before the first: %+v, next in %v", pic, next)
	}
	pic, next := pgsShown(t, u, 3, 2*time.Second)
	wantPGSBox(t, pic, 860, 900, white)
	if next != time.Second {
		t.Fatalf("next change in %v, want 1s", next)
	}
	if red := pic.Parts[0].Image.RGBAAt(0, 0); red.R < 240 || red.G > 10 || red.B > 10 {
		t.Fatalf("red = %v", red)
	}
	pic, _ = pgsShown(t, u, 3, 4*time.Second)
	wantPGSBox(t, pic, 860, 900, half)
	if pic, _ = pgsShown(t, u, 3, 6*time.Second); pic != nil {
		t.Fatalf("an empty display set shows %+v", pic)
	}
	pic, _ = pgsShown(t, u, 3, 12*time.Second) // into the next segment
	wantPGSBox(t, pic, 100, 200, white)
	pic, next = pgsShown(t, u, 3, 18*time.Second)
	wantPGSBox(t, pic, 300, 400, white)
	if next != time.Second {
		t.Fatalf("a block of 2s ends in %v, want 1s", next)
	}
	if pic, _ = pgsShown(t, u, 3, 20*time.Second); pic != nil {
		t.Fatalf("past the block's duration: %+v", pic)
	}
	pic, _ = pgsShown(t, u, 4, 2*time.Second) // the compressed track
	wantPGSBox(t, pic, 10, 20, white)
	if got := MKVSubtitleAtForProxy(u, 3, 2*time.Second); got != "" {
		t.Fatalf("text of a picture track = %q", got)
	}
}

// A seek past what was read shows nothing left over from before it.
func TestMKVPGSSeekShowsNoStaleSubtitle(t *testing.T) {
	t.Parallel()
	u, segs, _ := servePGSMKV(t)
	getText(t, segs[0])
	pic, _ := pgsShown(t, u, 3, 7500*time.Millisecond)
	wantPGSBox(t, pic, 100, 200, color.RGBA{255, 255, 255, 255})
	if pic, _ = pgsShown(t, u, 3, 16500*time.Millisecond); pic != nil {
		t.Fatalf("before the segment there is read: %+v", pic)
	}
	getText(t, segs[2])
	if pic, _ = pgsShown(t, u, 3, 16500*time.Millisecond); pic != nil {
		t.Fatalf("the segment between is unread, yet it shows %+v", pic)
	}
	pic, _ = pgsShown(t, u, 3, 17500*time.Millisecond)
	wantPGSBox(t, pic, 300, 400, color.RGBA{255, 255, 255, 255})
}

// Tracks not watched cost no request and keep no bytes. One picked later
// shows at once what the segments already read hold.
func TestMKVPGSUnwatchedCostsNothing(t *testing.T) {
	t.Parallel()
	u, segs, requests := servePGSMKV(t)
	before := requests.Load()
	getText(t, segs[0])
	if n := requests.Load() - before; n != 1 {
		t.Fatalf("a segment took %d requests, want 1", n)
	}
	s := localProxy.routeOf(u).mkvPlan.pgs
	s.mu.Lock()
	held, pics := s.held, len(s.pics)
	s.mu.Unlock()
	if held != 0 || pics != 0 {
		t.Fatalf("unwatched tracks keep %d bytes and %d pictures", held, pics)
	}
	pic, _ := pgsShown(t, u, 3, 2*time.Second)
	wantPGSBox(t, pic, 860, 900, color.RGBA{255, 255, 255, 255})
}

// Crops, windows and objects in fragments come out as a disc player's.
func TestPGSCropWindowAndFragments(t *testing.T) {
	t.Parallel()
	box := testPGSBox(7, 200, 60)[3:]
	first, rest := bytes.Clone(box[:50]), box[50:]
	first[3] = 0x80
	object := append(testPGSSegment(0x15, first), testPGSSegment(0x15, be16(7), []byte{0, 0x40}, rest)...)
	cropped := append(append(be16(7), 0, 0x80), be16(500, 600, 0, 10, 100, 20)...)
	pic := decodePGS([][]byte{bytes.Join([][]byte{testPGSScreen(0x80, 0, cropped, testPGSShow(7, 1000, 100)),
		testPGSWindowAt(1000, 100, 150, 1000), testPGSPalette(0, 255), object, testPGSEnd}, nil)})
	if pic == nil || len(pic.Parts) != 2 {
		t.Fatalf("subtitle = %+v, want two pictures", pic)
	}
	for i, want := range [][4]int{{500, 600, 100, 20}, {1000, 100, 150, 60}} {
		p := pic.Parts[i]
		if got := [4]int{p.X, p.Y, p.Image.Rect.Dx(), p.Image.Rect.Dy()}; got != want {
			t.Errorf("picture %d at %v, want %v", i, got, want)
		}
		if got := p.Image.RGBAAt(p.Image.Rect.Dx()-1, p.Image.Rect.Dy()-1); got.A != 255 {
			t.Errorf("picture %d is unfinished: %v", i, got)
		}
	}
}

// Damaged data neither panics nor draws more than a frame, whatever it says.
func TestPGSDamagedData(t *testing.T) {
	t.Parallel()
	huge := testPGSSegment(0x15, be16(7), []byte{0, 0xC0, 0, 0, 0}, be16(65535, 65535), []byte{1, 1, 1})
	shows := bytes.Repeat(testPGSShow(7, 0, 0), 255)
	frame := testPGSSegment(0x16, be16(65535, 65535), []byte{0x10}, be16(1), []byte{0x80, 0, 0, 255}, shows)
	if pic := decodePGS([][]byte{bytes.Join([][]byte{frame, testPGSPalette(0, 255), huge}, nil)}); pic.bytes() > 4*pgsMaxPixels {
		t.Fatalf("drew %d bytes", pic.bytes())
	}
	good := bytes.Join([][]byte{testPGSScreen(0x80, 0, testPGSShow(7, 860, 900)), testPGSWindowAt(860, 900, 200, 60),
		testPGSPalette(0, 255), testPGSBox(7, 200, 60), testPGSEnd}, nil)
	r := rand.New(rand.NewPCG(1, 2))
	for range 20000 {
		bad := bytes.Clone(good[:r.IntN(len(good)+1)])
		for range r.IntN(6) {
			if len(bad) > 0 {
				bad[r.IntN(min(len(bad), 90))] = byte(r.Uint32())
			}
		}
		if pic := decodePGS([][]byte{good, bad}); pic.bytes() > 4*pgsMaxPixels {
			t.Fatalf("drew %d bytes", pic.bytes())
		}
	}
	bomb := new(bytes.Buffer)
	z := zlib.NewWriter(bomb)
	z.Write(make([]byte, pgsMaxSet*4))
	z.Close()
	if b, ok := inflatePGS(mkvSubTrackSpec{zlibCompressed: true}, bomb.Bytes()); ok || len(b) > pgsMaxSet+1 {
		t.Fatalf("inflated %d bytes, taken %v", len(b), ok)
	}
}
