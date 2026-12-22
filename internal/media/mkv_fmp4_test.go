package media

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestEBMLPrimitives(t *testing.T) {
	t.Parallel()
	// Element IDs (1..4 bytes)
	idCases := []struct {
		raw  []byte
		want uint32
		n    int
	}{
		{[]byte{0xA3}, 0xA3, 1},
		{[]byte{0x53, 0xAB}, 0x53AB, 2},
		{[]byte{0x2A, 0xD7, 0xB1}, 0x2AD7B1, 3},
		{[]byte{0x1A, 0x45, 0xDF, 0xA3}, 0x1A45DFA3, 4},
		{[]byte{0x18, 0x53, 0x80, 0x67}, 0x18538067, 4},
	}
	for _, tc := range idCases {
		got, n, ok := readEBMLID(tc.raw)
		if !ok || got != tc.want || n != tc.n {
			t.Fatalf("readEBMLID(%x) = (0x%X, %d, %v), want (0x%X, %d, true)", tc.raw, got, n, ok, tc.want, tc.n)
		}
	}

	// VINT sizes including unknown-size markers
	vintCases := []struct {
		raw     []byte
		want    uint64
		n       int
		unknown bool
	}{
		{[]byte{0x85}, 5, 1, false},
		{[]byte{0xFF}, 0x7F, 1, true},
		{[]byte{0x40, 0x80}, 128, 2, false},
		{[]byte{0x7F, 0xFF}, 0x3FFF, 2, true},
		{[]byte{0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}, (1 << 56) - 1, 8, true},
	}
	for _, tc := range vintCases {
		got, n, unk, ok := readEBMLVINT(tc.raw)
		if !ok || got != tc.want || n != tc.n || unk != tc.unknown {
			t.Fatalf("readEBMLVINT(%x) = (%d, %d, unk=%v, ok=%v), want (%d, %d, unk=%v, true)",
				tc.raw, got, n, unk, ok, tc.want, tc.n, tc.unknown)
		}
	}

	// Signed VINT (1-byte bias = 63)
	sv, n, ok := readEBMLSignedVINT([]byte{0x80 | 63})
	if !ok || n != 1 || sv != 0 {
		t.Fatalf("signed VINT 0: got (%d, %d, %v)", sv, n, ok)
	}
	sv, n, ok = readEBMLSignedVINT([]byte{0x80 | 53})
	if !ok || n != 1 || sv != -10 {
		t.Fatalf("signed VINT -10: got (%d, %d, %v)", sv, n, ok)
	}
	sv, n, ok = readEBMLSignedVINT([]byte{0x80 | 73})
	if !ok || n != 1 || sv != 10 {
		t.Fatalf("signed VINT +10: got (%d, %d, %v)", sv, n, ok)
	}
}

func TestSplitMKVLacedFrames(t *testing.T) {
	t.Parallel()
	// 0: No lacing
	frames := splitMKVLacedFrames([]byte{1, 2, 3, 4}, 0)
	if len(frames) != 1 || !bytes.Equal(frames[0], []byte{1, 2, 3, 4}) {
		t.Fatalf("no lacing: got %v", frames)
	}

	// 1: Xiph lacing (3 frames: 260 bytes [0xFF, 0x05], 2 bytes [0x02], 3 bytes remainder)
	var xiph bytes.Buffer
	xiph.WriteByte(2) // numFrames - 1 = 2 -> 3 frames
	xiph.Write([]byte{0xFF, 0x05, 0x02})
	f0 := bytes.Repeat([]byte{'A'}, 260)
	f1 := []byte{'B', 'B'}
	f2 := []byte{'C', 'C', 'C'}
	xiph.Write(f0)
	xiph.Write(f1)
	xiph.Write(f2)
	frames = splitMKVLacedFrames(xiph.Bytes(), 1)
	if len(frames) != 3 || !bytes.Equal(frames[0], f0) || !bytes.Equal(frames[1], f1) || !bytes.Equal(frames[2], f2) {
		t.Fatalf("xiph lacing mismatch: lens=%d,%d,%d", len(frames[0]), len(frames[1]), len(frames[2]))
	}

	// 2: Fixed-size lacing (3 frames of 4 bytes each)
	fixed := append([]byte{2}, []byte("AAAABBBBCCCC")...)
	frames = splitMKVLacedFrames(fixed, 2)
	if len(frames) != 3 || string(frames[0]) != "AAAA" || string(frames[1]) != "BBBB" || string(frames[2]) != "CCCC" {
		t.Fatalf("fixed lacing mismatch: %v", frames)
	}

	// 3: EBML lacing (3 frames: 5, 3 [delta -2], 4 [remainder])
	var ebml bytes.Buffer
	ebml.WriteByte(2)         // 3 frames
	ebml.WriteByte(0x80 | 5)  // first size = 5
	ebml.WriteByte(0x80 | 61) // signed delta = 61 - 63 = -2 -> size = 3
	ebml.WriteString("12345abcWXYZ")
	frames = splitMKVLacedFrames(ebml.Bytes(), 3)
	if len(frames) != 3 || string(frames[0]) != "12345" || string(frames[1]) != "abc" || string(frames[2]) != "WXYZ" {
		t.Fatalf("ebml lacing mismatch: %q %q %q", frames[0], frames[1], frames[2])
	}
}

func encodeTestEBML(id uint32, payload []byte) []byte {
	var idBytes []byte
	switch {
	case id <= 0xFF:
		idBytes = []byte{byte(id)}
	case id <= 0xFFFF:
		idBytes = []byte{byte(id >> 8), byte(id)}
	case id <= 0xFFFFFF:
		idBytes = []byte{byte(id >> 16), byte(id >> 8), byte(id)}
	default:
		idBytes = []byte{byte(id >> 24), byte(id >> 16), byte(id >> 8), byte(id)}
	}
	sz := len(payload)
	var szBytes []byte
	switch {
	case sz < 0x7F:
		szBytes = []byte{0x80 | byte(sz)}
	case sz < 0x3FFF:
		szBytes = []byte{0x40 | byte(sz>>8), byte(sz)}
	default:
		szBytes = []byte{0x20 | byte(sz>>16), byte(sz >> 8), byte(sz)}
	}
	out := make([]byte, 0, len(idBytes)+len(szBytes)+len(payload))
	out = append(out, idBytes...)
	out = append(out, szBytes...)
	out = append(out, payload...)
	return out
}

func TestParseMKVMetadataAndTrackSelection(t *testing.T) {
	t.Parallel()
	// Build SeekHead pointing to Cues at relative offset 100000.
	seekEntry := append(
		encodeTestEBML(ebmlIDSeekID, []byte{0x1C, 0x53, 0xBB, 0x6B}),
		encodeTestEBML(ebmlIDSeekPos, []byte{0x01, 0x86, 0xA0})..., // 100000
	)
	seekHead := encodeTestEBML(ebmlIDSeek, seekEntry)
	positions := make(map[uint32]int64)
	var extra []int64
	parseMKVSeekHead(seekHead, 48, positions, &extra)
	if positions[ebmlIDCues] != 100048 {
		t.Fatalf("Cues offset = %d, want 100048", positions[ebmlIDCues])
	}

	// Build Info with TimestampScale=1000000 and Duration=12500.0 (12.5s).
	var durBytes [4]byte
	binary.BigEndian.PutUint32(durBytes[:], 0x46435000) // float32(12500.0)
	infoPayload := append(
		encodeTestEBML(ebmlIDTimestampScale, []byte{0x0F, 0x42, 0x40}),
		encodeTestEBML(ebmlIDDuration, durBytes[:])...,
	)
	tsScale, dur := parseMKVInfo(infoPayload)
	if tsScale != 1_000_000 || dur != 12500.0 {
		t.Fatalf("parseMKVInfo = (%d, %v), want (1000000, 12500)", tsScale, dur)
	}

	// Build Tracks: MJPEG cover (ignored) + HEVC primary + DTS audio (ignored) + AAC audio + UTF-8 subtitle (ignored).
	coverTrack := encodeTestEBML(ebmlIDTrackEntry, bytes.Join([][]byte{
		encodeTestEBML(ebmlIDTrackNumber, []byte{1}),
		encodeTestEBML(ebmlIDTrackType, []byte{1}),
		encodeTestEBML(ebmlIDCodecID, []byte("V_MJPEG")),
	}, nil))

	colourBox := encodeTestEBML(ebmlIDColour, bytes.Join([][]byte{
		encodeTestEBML(ebmlIDColourPrimaries, []byte{9}),    // BT.2020
		encodeTestEBML(ebmlIDTransferChar, []byte{16}),      // PQ
		encodeTestEBML(ebmlIDMatrixCoefficients, []byte{9}), // BT.2020nc
	}, nil))
	videoBox := encodeTestEBML(ebmlIDVideo, bytes.Join([][]byte{
		encodeTestEBML(ebmlIDPixelWidth, []byte{0x0F, 0x00}),  // 3840
		encodeTestEBML(ebmlIDPixelHeight, []byte{0x08, 0x70}), // 2160
		colourBox,
	}, nil))
	hevcTrack := encodeTestEBML(ebmlIDTrackEntry, bytes.Join([][]byte{
		encodeTestEBML(ebmlIDTrackNumber, []byte{2}),
		encodeTestEBML(ebmlIDTrackType, []byte{1}),
		encodeTestEBML(ebmlIDCodecID, []byte("V_MPEGH/ISO/HEVC")),
		encodeTestEBML(ebmlIDCodecPrivate, make([]byte, 24)),
		videoBox,
	}, nil))

	dtsTrack := encodeTestEBML(ebmlIDTrackEntry, bytes.Join([][]byte{
		encodeTestEBML(ebmlIDTrackNumber, []byte{3}),
		encodeTestEBML(ebmlIDTrackType, []byte{2}),
		encodeTestEBML(ebmlIDCodecID, []byte("A_DTS")),
	}, nil))

	var srBytes [4]byte
	binary.BigEndian.PutUint32(srBytes[:], 0x473B8000) // float32(48000.0)
	audioBox := encodeTestEBML(ebmlIDAudio, bytes.Join([][]byte{
		encodeTestEBML(ebmlIDSamplingFreq, srBytes[:]),
		encodeTestEBML(ebmlIDChannels, []byte{2}),
	}, nil))
	aacTrack := encodeTestEBML(ebmlIDTrackEntry, bytes.Join([][]byte{
		encodeTestEBML(ebmlIDTrackNumber, []byte{4}),
		encodeTestEBML(ebmlIDTrackType, []byte{2}),
		encodeTestEBML(ebmlIDCodecID, []byte("A_AAC")),
		encodeTestEBML(ebmlIDCodecPrivate, []byte{0x11, 0x90}),
		audioBox,
	}, nil))

	subTrack := encodeTestEBML(ebmlIDTrackEntry, bytes.Join([][]byte{
		encodeTestEBML(ebmlIDTrackNumber, []byte{5}),
		encodeTestEBML(ebmlIDTrackType, []byte{17}),
		encodeTestEBML(ebmlIDCodecID, []byte("S_TEXT/UTF8")),
	}, nil))

	tracksPayload := bytes.Join([][]byte{coverTrack, hevcTrack, dtsTrack, aacTrack, subTrack}, nil)
	tracks := parseMKVTracks(tracksPayload)
	v, a, err := selectMKVTracks(tracks)
	if err != nil {
		t.Fatalf("selectMKVTracks: %v", err)
	}
	if v.number != 2 || v.mp4Codec != "hvc1" || v.width != 3840 || v.height != 2160 || v.colour == nil || v.colour.transfer != 16 {
		t.Fatalf("unexpected selected video track: %+v", v)
	}
	if a == nil || a.number != 4 || a.mp4Codec != "mp4a" || a.sampleRate != 48000 || a.channels != 2 {
		t.Fatalf("unexpected selected audio track: %+v", a)
	}

	initMP4, err := buildMKVInitMP4(v, a)
	if err != nil {
		t.Fatalf("buildMKVInitMP4: %v", err)
	}
	if !bytes.Contains(initMP4, []byte("hvc1")) || !bytes.Contains(initMP4, []byte("hvcC")) || !bytes.Contains(initMP4, []byte("colr")) {
		t.Fatal("init.mp4 missing hvc1/hvcC/colr")
	}
	if !bytes.Contains(initMP4, []byte("mp4a")) || !bytes.Contains(initMP4, []byte("esds")) {
		t.Fatal("init.mp4 missing mp4a/esds")
	}
}

func generateFFmpegMKV(t *testing.T, dir, name, videoCodec, audioCodec string) string {
	t.Helper()
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found in PATH")
	}
	outPath := filepath.Join(dir, name)
	args := []string{
		"-y",
		"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=8",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=8",
	}
	switch videoCodec {
	case "hevc":
		args = append(args,
			"-c:v", "libx265", "-preset", "ultrafast",
			"-x265-params", "log-level=error:keyint=50:min-keyint=50:bframes=2",
		)
	case "h264":
		args = append(args,
			"-c:v", "libx264", "-preset", "ultrafast",
			"-g", "50", "-keyint_min", "50", "-bf", "2",
		)
	default:
		t.Fatalf("unsupported codec %s", videoCodec)
	}
	args = append(args, "-pix_fmt", "yuv420p")
	switch audioCodec {
	case "aac":
		args = append(args, "-c:a", "aac", "-b:a", "64k", "-ac", "2")
	case "eac3":
		args = append(args, "-c:a", "eac3", "-b:a", "384k", "-ac", "6")
	default:
		t.Fatalf("unsupported audio codec %s", audioCodec)
	}
	args = append(args, "-ar", "48000", "-f", "matroska", outPath)
	cmd := exec.Command(ffmpegPath, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg %s mkv failed: %v\n%s", videoCodec, err, string(out))
	}
	return outPath
}

func serveMKVFile(t *testing.T, mkvPath string) *httptest.Server {
	t.Helper()
	data, err := os.ReadFile(mkvPath)
	if err != nil {
		t.Fatal(err)
	}
	modTime := time.Now().UTC().Truncate(time.Second)
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/x-matroska")
		http.ServeContent(w, r, "", modTime, bytes.NewReader(data))
	}))
}

func getText(t *testing.T, u string) string {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatalf("GET %s: %v", u, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: HTTP %d: %s", u, resp.StatusCode, b)
	}
	return string(b)
}

// fetchMKVPlaylists follows the master playlist at masterURL to its one
// variant, and returns the master and the variant's init and segment URLs.
func fetchMKVPlaylists(t *testing.T, masterURL string) (master, initURL string, segURLs []string) {
	t.Helper()
	master = getText(t, masterURL)
	lines := strings.Split(strings.TrimSpace(master), "\n")
	if !strings.Contains(master, "#EXT-X-STREAM-INF:") || !strings.Contains(master, `CODECS="`) {
		t.Fatalf("MKV master playlist has no variant with CODECS:\n%s", master)
	}
	base, _ := url.Parse(masterURL)
	mediaURL := base.ResolveReference(&url.URL{Path: strings.TrimSpace(lines[len(lines)-1])})
	pl := getText(t, mediaURL.String())
	if !strings.Contains(pl, "#EXT-X-VERSION:7") || !strings.Contains(pl, "#EXT-X-PLAYLIST-TYPE:VOD") || !strings.Contains(pl, "#EXT-X-ENDLIST") {
		t.Fatalf("unexpected virtual MKV playlist:\n%s", pl)
	}
	for _, line := range strings.Split(pl, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#EXT-X-MAP:URI=") {
			initURL = mediaURL.ResolveReference(&url.URL{Path: strings.Trim(strings.TrimPrefix(line, "#EXT-X-MAP:URI="), `"`)}).String()
		} else if line != "" && !strings.HasPrefix(line, "#") {
			segURLs = append(segURLs, mediaURL.ResolveReference(&url.URL{Path: line}).String())
		}
	}
	if initURL == "" || len(segURLs) == 0 {
		t.Fatalf("failed to extract initURL=%q segURLs=%v from playlist:\n%s", initURL, segURLs, pl)
	}
	return master, initURL, segURLs
}

func verifyRemuxedMKVWithFFprobe(t *testing.T, dir, proxyM3U8, wantCodec, wantAudio string) {
	t.Helper()
	_, initURL, segURLs := fetchMKVPlaylists(t, proxyM3U8)

	var combined bytes.Buffer
	fetchInto := func(u string) {
		r, err := http.Get(u)
		if err != nil {
			t.Fatalf("GET %s: %v", u, err)
		}
		defer r.Body.Close()
		if r.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(r.Body)
			t.Fatalf("GET %s: HTTP %d: %s", u, r.StatusCode, string(body))
		}
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read %s: %v", u, err)
		}
		combined.Write(b)
	}
	fetchInto(initURL)
	for _, su := range segURLs {
		fetchInto(su)
	}

	outMP4 := filepath.Join(dir, "remuxed_"+wantCodec+".mp4")
	if err := os.WriteFile(outMP4, combined.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}

	ffprobePath, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Log("ffprobe not found, skipping ffprobe validation")
		return
	}
	out, err := exec.Command(ffprobePath,
		"-v", "error",
		"-print_format", "json",
		"-show_streams",
		outMP4,
	).CombinedOutput()
	if err != nil {
		t.Fatalf("ffprobe failed: %v\n%s", err, string(out))
	}
	var parsed struct {
		Streams []struct {
			CodecType  string `json:"codec_type"`
			CodecName  string `json:"codec_name"`
			Width      int    `json:"width"`
			Height     int    `json:"height"`
			SampleRate string `json:"sample_rate"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("ffprobe json: %v\n%s", err, string(out))
	}
	var gotVideo, gotAudio bool
	for _, s := range parsed.Streams {
		if s.CodecType == "video" && s.CodecName == wantCodec && s.Width == 320 && s.Height == 180 {
			gotVideo = true
		}
		if s.CodecType == "audio" && s.CodecName == wantAudio && s.SampleRate == "48000" {
			gotAudio = true
		}
	}
	if !gotVideo || !gotAudio {
		t.Fatalf("ffprobe did not find expected %s+%s streams: %+v", wantCodec, wantAudio, parsed.Streams)
	}
}

func TestMKVRemuxHEVCAndH264WithAVFoundationAndSeek(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow integration test in short mode")
	}
	t.Parallel()
	dir := t.TempDir()

	cases := []struct {
		name      string
		codec     string
		audio     string
		urlPath   string
		useClient bool
	}{
		// Mirror Baidu/Quark netdisk URL (no .mkv extension, custom Client set by TVBox).
		{name: "hevc_bframes_netdisk", codec: "hevc", audio: "aac", urlPath: "/chunk?id=4k_hevc", useClient: true},
		// Direct .mkv URL without custom Client (exercises live_darwin.go .mkv routing).
		{name: "h264_bframes_direct", codec: "h264", audio: "aac", urlPath: "/movie.mkv", useClient: false},
		// 5.1 E-AC-3, its dec3 read from the first frame.
		{name: "hevc_eac3_51", codec: "hevc", audio: "eac3", urlPath: "/movie.mkv", useClient: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mkvPath := generateFFmpegMKV(t, dir, tc.name+".mkv", tc.codec, tc.audio)
			srv := serveMKVFile(t, mkvPath)
			defer srv.Close()

			streamURL := srv.URL + tc.urlPath
			opts := StreamOptions{}
			if tc.useClient {
				opts.Client = srv.Client()
			}

			// 1. Verify proxy detection, virtual HLSv7 playlist, and ffprobe validation of remuxed fMP4.
			pu, release, err := localProxy.registerOptions(context.Background(), streamURL, opts, true)
			if err != nil {
				t.Fatalf("registerOptions: %v", err)
			}
			defer release()
			if !strings.HasSuffix(pu, ".m3u8") {
				t.Fatalf("expected MKV proxy URL to end with .m3u8, got %s", pu)
			}
			verifyRemuxedMKVWithFFprobe(t, dir, pu, tc.codec, tc.audio)

			// 2. On macOS, prove AVFoundation natively decodes the remuxed MKV and supports Seek.
			if runtime.GOOS != "darwin" {
				t.Skip("AVFoundation test only runs on darwin")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			live, err := OpenNativeWithOptions(ctx, streamURL, opts, true)
			if err != nil {
				t.Fatalf("OpenNativeWithOptions: %v", err)
			}
			defer live.Close()

			w, h, err := live.WaitReady()
			if err != nil {
				t.Fatalf("AVFoundation WaitReady failed for %s MKV: %v", tc.codec, err)
			}
			if w != 320 || h != 180 {
				t.Fatalf("AVFoundation reported %dx%d, want 320x180", w, h)
			}
			if dur := live.Duration(); dur < 7*time.Second {
				t.Fatalf("AVFoundation Duration = %v, want >= 7s", dur)
			}

			// Exercise seeking to 4s (into a later Cluster/segment).
			live.Seek(4 * time.Second)
			seekDeadline := time.Now().Add(10 * time.Second)
			for live.Seeking() && time.Now().Before(seekDeadline) {
				time.Sleep(20 * time.Millisecond)
			}
			if live.Seeking() {
				t.Fatalf("AVFoundation Seek timed out for %s MKV", tc.codec)
			}
			pos := live.Position()
			if pos < 3*time.Second || pos > 6*time.Second {
				t.Fatalf("AVFoundation Position after Seek(4s) = %v, want ~4s", pos)
			}
			t.Logf("AVFoundation natively decoded %s MKV (%dx%d, dur=%v) and seeked to %v", tc.codec, w, h, live.Duration(), pos)
		})
	}
}

func TestMKVRemoteRangeCuesAndSegments(t *testing.T) {
	t.Parallel()
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found in PATH")
	}
	dir := t.TempDir()
	outPath := filepath.Join(dir, "large.mkv")
	// Generate a >300 KiB HEVC+AAC MKV so Cues at EOF and later Clusters lie
	// strictly beyond vodHeadCacheSize (256 KiB), exercising HTTP Range fetching.
	cmd := exec.Command(ffmpegPath,
		"-y",
		"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25:duration=10",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=10",
		"-c:v", "libx265", "-preset", "ultrafast",
		"-x265-params", "log-level=error:keyint=50:min-keyint=50:bframes=2:bitrate=400",
		"-pix_fmt", "yuv420p",
		"-c:a", "aac", "-b:a", "96k", "-ac", "2", "-ar", "48000",
		"-f", "matroska",
		outPath,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg large mkv failed: %v\n%s", err, string(out))
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) <= vodHeadCacheSize {
		t.Fatalf("expected MKV > %d bytes to test remote Cues/Range, got %d bytes", vodHeadCacheSize, len(data))
	}

	var rangeReqs atomic.Int64
	modTime := time.Now().UTC().Truncate(time.Second)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rng := r.Header.Get("Range"); rng != "" && !strings.HasPrefix(rng, "bytes=0-") {
			rangeReqs.Add(1)
		}
		w.Header().Set("Content-Type", "video/x-matroska")
		http.ServeContent(w, r, "", modTime, bytes.NewReader(data))
	}))
	defer srv.Close()

	pu, release, err := localProxy.registerOptions(context.Background(), srv.URL+"/chunk?file=large", StreamOptions{Client: srv.Client()}, true)
	if err != nil {
		t.Fatalf("registerOptions: %v", err)
	}
	defer release()
	if rangeReqs.Load() == 0 {
		t.Fatal("expected HTTP Range request to fetch remote Cues beyond head buffer")
	}

	// Fetch playlist and last segment (beyond head) to verify Range cluster remuxing.
	_, _, segURLs := fetchMKVPlaylists(t, pu)
	if len(segURLs) < 2 {
		t.Fatalf("expected >= 2 HLS segments for 10s MKV, got %d", len(segURLs))
	}

	beforeSeg := rangeReqs.Load()
	segBytes := getText(t, segURLs[len(segURLs)-1])
	if len(segBytes) == 0 {
		t.Fatal("last segment is empty")
	}
	if rangeReqs.Load() <= beforeSeg {
		t.Fatal("expected HTTP Range request for tail MKV segment")
	}

	// Seeking back to it replays the segment from the cache, not the netdisk.
	beforeAgain := rangeReqs.Load()
	if again := getText(t, segURLs[len(segURLs)-1]); again != segBytes {
		t.Fatal("cached segment differs from the first remux")
	}
	if n := rangeReqs.Load() - beforeAgain; n != 0 {
		t.Fatalf("replaying a recent segment made %d upstream Range requests, want 0", n)
	}
	t.Logf("MKV size=%d bytes, segments=%d, remote Range requests=%d", len(data), len(segURLs), rangeReqs.Load())
}

// boxPayload is the payload of the first typ box in b.
func boxPayload(t *testing.T, b []byte, typ string) []byte {
	t.Helper()
	i := bytes.Index(b, []byte(typ))
	if i < 4 {
		t.Fatalf("no %s box", typ)
	}
	return b[i+4 : i-4+int(binary.BigEndian.Uint32(b[i-4:]))]
}

func testMKVTrack(number, trackType byte, codecID string, codecPrivate []byte, more ...[]byte) []byte {
	kids := [][]byte{
		encodeTestEBML(ebmlIDTrackNumber, []byte{number}),
		encodeTestEBML(ebmlIDTrackType, []byte{trackType}),
		encodeTestEBML(ebmlIDCodecID, []byte(codecID)),
	}
	if codecPrivate != nil {
		kids = append(kids, encodeTestEBML(ebmlIDCodecPrivate, codecPrivate))
	}
	return encodeTestEBML(ebmlIDTrackEntry, bytes.Join(append(kids, more...), nil))
}

func testMKVVideo(more ...[]byte) []byte {
	return encodeTestEBML(ebmlIDVideo, bytes.Join(append([][]byte{
		encodeTestEBML(ebmlIDPixelWidth, []byte{0x0F, 0x00}),
		encodeTestEBML(ebmlIDPixelHeight, []byte{0x08, 0x70}),
	}, more...), nil))
}

// testHVCC is an hvcC of Main 10, level 5.1, as its codec string tells.
func testHVCC() []byte {
	c := make([]byte, 23)
	c[0], c[1], c[6], c[12] = 1, 0x02, 0x90, 153
	binary.BigEndian.PutUint32(c[2:], 0x20000000)
	return c
}

func TestMKVHDRAndDolbyVisionMetadata(t *testing.T) {
	t.Parallel()
	f32 := func(v float64) []byte { return binary.BigEndian.AppendUint32(nil, math.Float32bits(float32(v))) }
	var md [][]byte
	for i, v := range []float64{0.708, 0.292, 0.170, 0.797, 0.131, 0.046, 0.3127, 0.3290, 1000, 0.005} {
		md = append(md, encodeTestEBML(ebmlIDPrimaryRChromaX+uint32(i), f32(v)))
	}
	// Only the transfer is given: primaries and matrix are unspecified.
	colour := encodeTestEBML(ebmlIDColour, bytes.Join([][]byte{
		encodeTestEBML(ebmlIDTransferChar, []byte{16}),
		encodeTestEBML(ebmlIDMaxCLL, []byte{0x03, 0xE8}),
		encodeTestEBML(ebmlIDMaxFALL, []byte{0x01, 0x90}),
		encodeTestEBML(ebmlIDMasteringMetadata, bytes.Join(md, nil)),
	}, nil))

	cases := []struct {
		name            string
		box             string
		profile, compat byte
		entry, codecs   string
		supplemental    string
		keepsDV         bool
	}{
		{"profile 5", "dvcC", 5, 0, "dvh1", `CODECS="dvh1.05.06"`, "", true},
		{"profile 8.1", "dvvC", 8, 1, "hvc1", `CODECS="hvc1.2.4.L153.90"`, `SUPPLEMENTAL-CODECS="dvh1.08.06/db1p"`, true},
		{"profile 7 plays its HDR10 base layer", "dvcC", 7, 6, "hvc1", `CODECS="hvc1.2.4.L153.90"`, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := make([]byte, 24)
			rec[0], rec[2], rec[3], rec[4] = 1, tc.profile<<1, 6<<3|0x05, tc.compat<<4
			mapping := encodeTestEBML(ebmlIDBlockAdditionMapping, bytes.Join([][]byte{
				encodeTestEBML(ebmlIDBlockAddIDType, []byte(tc.box)),
				encodeTestEBML(ebmlIDBlockAddIDExtraData, rec),
			}, nil))
			v, _, err := selectMKVTracks(parseMKVTracks(testMKVTrack(1, 1, "V_MPEGH/ISO/HEVC", testHVCC(), testMKVVideo(colour), mapping)))
			if err != nil {
				t.Fatal(err)
			}
			init, err := buildMKVInitMP4(v, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(init, []byte(tc.entry)) || (tc.entry == "dvh1") == bytes.Contains(init, []byte("hvc1")) {
				t.Fatalf("sample entry is not %s", tc.entry)
			}
			if got := bytes.Contains(init, []byte(tc.box)); got != tc.keepsDV {
				t.Fatalf("%s box present = %v, want %v", tc.box, got, tc.keepsDV)
			}
			if tc.keepsDV && !bytes.Equal(boxPayload(t, init, tc.box), rec) {
				t.Fatalf("%s box = %x, want %x", tc.box, boxPayload(t, init, tc.box), rec)
			}
			if got, want := boxPayload(t, init, "colr"), []byte("nclx\x00\x02\x00\x10\x00\x02\x00"); !bytes.Equal(got, want) {
				t.Fatalf("colr = %x, want %x", got, want)
			}
			var mdcv struct {
				G, B, R, WP [2]uint16
				Max, Min    uint32
			}
			if err := binary.Read(bytes.NewReader(boxPayload(t, init, "mdcv")), binary.BigEndian, &mdcv); err != nil {
				t.Fatal(err)
			}
			if mdcv.G != [2]uint16{8500, 39850} || mdcv.B != [2]uint16{6550, 2300} || mdcv.R != [2]uint16{35400, 14600} ||
				mdcv.WP != [2]uint16{15635, 16450} || mdcv.Max != 10_000_000 || mdcv.Min != 50 {
				t.Fatalf("mdcv = %+v", mdcv)
			}
			if got := boxPayload(t, init, "clli"); !bytes.Equal(got, []byte{0x03, 0xE8, 0x01, 0x90}) {
				t.Fatalf("clli = %x, want MaxCLL 1000, MaxFALL 400", got)
			}

			master := (&mkvPlan{video: v, segments: []mkvSegment{{end: 2 << 20, duration: 4}}}).masterPlaylist()
			if !strings.Contains(master, tc.codecs) || !strings.Contains(master, "VIDEO-RANGE=PQ") || !strings.Contains(master, "RESOLUTION=3840x2160") {
				t.Fatalf("master playlist:\n%s", master)
			}
			if tc.supplemental != "" != strings.Contains(master, "SUPPLEMENTAL-CODECS") || !strings.Contains(master, tc.supplemental) {
				t.Fatalf("master playlist, want %q:\n%s", tc.supplemental, master)
			}
		})
	}
}

func TestMKVNeedsExternalPlayerButPassesThroughToOne(t *testing.T) {
	t.Parallel()
	hevc := testMKVTrack(1, 1, "V_MPEGH/ISO/HEVC", testHVCC(), testMKVVideo())
	trueHD := testMKVTrack(2, 2, "A_TRUEHD", nil)
	for _, tc := range []struct {
		name   string
		tracks []byte
		why    string
	}{
		{"TrueHD only", append(append([]byte(nil), hevc...), trueHD...), "A_TRUEHD"},
		{"10-bit H.264", append(testMKVTrack(1, 1, "V_MPEG4/ISO/AVC", []byte{1, 110, 0, 30, 0xFF, 0xE1, 0}, testMKVVideo()),
			testMKVTrack(2, 2, "A_AAC", []byte{0x11, 0x90})...), "10-bit"},
	} {
		_, _, err := selectMKVTracks(parseMKVTracks(tc.tracks))
		if !errors.Is(err, ErrNeedsExternalPlayer) || !strings.Contains(err.Error(), tc.why) {
			t.Fatalf("%s: err = %v, want ErrNeedsExternalPlayer naming %s", tc.name, err, tc.why)
		}
	}

	file := append(encodeTestEBML(ebmlIDHeader, encodeTestEBML(0x4282, []byte("matroska"))),
		encodeTestEBML(ebmlIDSegment, encodeTestEBML(ebmlIDTracks, append(append([]byte(nil), hevc...), trueHD...)))...)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/x-matroska")
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(file))
	}))
	defer srv.Close()

	// The built-in player is told why it cannot play the file...
	if _, rel, err := localProxy.register(context.Background(), srv.URL+"/movie.mkv", nil, true); !errors.Is(err, ErrNeedsExternalPlayer) {
		if rel != nil {
			rel()
		}
		t.Fatalf("register: err = %v, want ErrNeedsExternalPlayer", err)
	}
	// ...and an external player gets the file as it is.
	pu, release, err := ExposeProxy(context.Background(), srv.URL+"/movie.mkv", StreamOptions{}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if got := getText(t, pu); got != string(file) {
		t.Fatalf("external player got %d bytes, not the file's %d", len(got), len(file))
	}
}

func TestMKVSelectKeepsDolbyAudioOverLaterAAC(t *testing.T) {
	t.Parallel()
	_, a, err := selectMKVTracks(parseMKVTracks(bytes.Join([][]byte{
		testMKVTrack(1, 1, "V_MPEGH/ISO/HEVC", testHVCC(), testMKVVideo()),
		testMKVTrack(2, 2, "A_EAC3", nil),
		testMKVTrack(3, 2, "A_AAC", []byte{0x11, 0x90}),
	}, nil)))
	if err != nil || a == nil || a.mp4Codec != "ec-3" {
		t.Fatalf("selected audio %+v, err %v; want the first track, E-AC-3", a, err)
	}
}

// The dac3/dec3 built from a stream's first frame match what FFmpeg's MP4
// muxer writes for the same stream.
func TestMKVDolbyAudioConfigMatchesFFmpeg(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow integration test in short mode")
	}
	t.Parallel()
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found in PATH")
	}
	dir := t.TempDir()
	for _, tc := range []struct{ codec, box, channels string }{
		{"ac3", "dac3", "2"},
		{"eac3", "dec3", "6"},
	} {
		raw, mp4 := filepath.Join(dir, "a."+tc.codec), filepath.Join(dir, tc.codec+".mp4")
		for _, args := range [][]string{
			{"-y", "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=1", "-ac", tc.channels, "-c:a", tc.codec, "-f", tc.codec, raw},
			{"-y", "-i", raw, "-c", "copy", mp4},
		} {
			if out, err := exec.Command(ffmpegPath, args...).CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg %v: %v\n%s", args, err, out)
			}
		}
		stream, _ := os.ReadFile(raw)
		muxed, _ := os.ReadFile(mp4)
		frame := stream
		if h, ok := parseAC3Syncframe(stream); ok && h.eac3 {
			frame = stream[:h.size]
		}
		a := &mkvTrack{}
		configureDolbyAudio(a, frame)
		want := append([]byte(tc.box), boxPayload(t, muxed, tc.box)...)
		if got := a.audioConfig; len(got) < 4 || !bytes.Equal(got[4:], want) {
			t.Fatalf("%s: %s = %x, FFmpeg wrote %x", tc.codec, tc.box, got, want)
		}
		if a.sampleRate != 48000 || a.frameSamples != 1536 {
			t.Fatalf("%s: sample rate %d, %d samples a frame", tc.codec, a.sampleRate, a.frameSamples)
		}
	}
}

// Each segment's video ends where the next one's starts, open GOPs included:
// their leading B-frames come before the keyframe a cue names.
func TestMKVSegmentsTimelineIsContinuous(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow integration test in short mode")
	}
	t.Parallel()
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found in PATH")
	}
	mkv := filepath.Join(t.TempDir(), "open-gop.mkv")
	if out, err := exec.Command(ffmpegPath, "-y",
		"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=14",
		"-c:v", "libx265", "-preset", "ultrafast",
		"-x265-params", "log-level=error:keyint=27:min-keyint=27:bframes=3:b-adapt=0:open-gop=1:scenecut=0",
		"-pix_fmt", "yuv420p", "-an", "-f", "matroska", mkv,
	).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	srv := serveMKVFile(t, mkv)
	defer srv.Close()
	pu, release, err := localProxy.register(context.Background(), srv.URL+"/open-gop.mkv", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	_, _, segURLs := fetchMKVPlaylists(t, pu)
	if len(segURLs) < 2 {
		t.Fatalf("want >= 2 segments, got %d", len(segURLs))
	}
	var prevEnd uint64
	for i, u := range segURLs {
		frag := []byte(getText(t, u))
		start := binary.BigEndian.Uint64(boxPayload(t, frag, "tfdt")[4:])
		trun := boxPayload(t, frag, "trun")
		end := start
		for j := range binary.BigEndian.Uint32(trun[4:]) {
			end += uint64(binary.BigEndian.Uint32(trun[12+16*j:]))
		}
		if i > 0 && start != prevEnd {
			t.Fatalf("segment %d starts at %d, segment %d ended at %d", i, start, i-1, prevEnd)
		}
		prevEnd = end
	}
}

func testMKVSimpleBlock(trackNum byte, relTime int16, keyframe bool, payload []byte) []byte {
	var flags byte
	if keyframe {
		flags = 0x80
	}
	blk := make([]byte, 0, 4+len(payload))
	blk = append(blk, 0x80|trackNum, byte(relTime>>8), byte(relTime), flags)
	blk = append(blk, payload...)
	return encodeTestEBML(ebmlIDSimpleBlock, blk)
}

func testMKVBlockGroup(trackNum byte, relTime int16, durTicks uint64, payload []byte) []byte {
	blk := make([]byte, 0, 4+len(payload))
	blk = append(blk, 0x80|trackNum, byte(relTime>>8), byte(relTime), 0x00)
	blk = append(blk, payload...)
	var durBytes []byte
	switch {
	case durTicks <= 0xFF:
		durBytes = []byte{byte(durTicks)}
	case durTicks <= 0xFFFF:
		durBytes = []byte{byte(durTicks >> 8), byte(durTicks)}
	default:
		durBytes = []byte{byte(durTicks >> 16), byte(durTicks >> 8), byte(durTicks)}
	}
	return encodeTestEBML(ebmlIDBlockGroup, bytes.Join([][]byte{
		encodeTestEBML(ebmlIDBlock, blk),
		encodeTestEBML(ebmlIDBlockDuration, durBytes),
	}, nil))
}

// buildSyntheticMultiTrackMKV constructs a valid Matroska stream with:
//   - Track 1: HEVC video
//   - Track 2: Mandarin AAC 2.0 audio (default) with marker bytes "CN_AUD"
//   - Track 3: English AAC 5.1 audio (non-default) with marker bytes "EN_AUD"
//   - Track 4: S_TEXT/UTF8 Chinese subtitle (default)
//   - Track 5: S_TEXT/ASS English subtitle with CodecPrivate & style tags
//   - Track 6: S_HDMV/PGS graphic subtitle, damaged
//   - Track 7: S_TEXT/UTF8 zlib-compressed subtitle
//
// Spanning 2 Clusters (0s and 8s -> 2 HLS segments) with Cues so both streaming
// and direct seek to segment 1 are exercised.
func buildSyntheticMultiTrackMKV(t *testing.T) []byte {
	t.Helper()

	f32 := func(v float32) []byte {
		return binary.BigEndian.AppendUint32(nil, math.Float32bits(v))
	}
	audioBox := func(sr float32, ch byte) []byte {
		return encodeTestEBML(ebmlIDAudio, bytes.Join([][]byte{
			encodeTestEBML(ebmlIDSamplingFreq, f32(sr)),
			encodeTestEBML(ebmlIDChannels, []byte{ch}),
		}, nil))
	}
	assHeader := "[Script Info]\r\nScriptType: v4.00+\r\n\r\n[Events]\r\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\r\n"

	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	_, _ = zw.Write([]byte("压缩字幕内容"))
	_ = zw.Close()

	zlibEncoding := encodeTestEBML(ebmlIDContentEncodings,
		encodeTestEBML(ebmlIDContentEncoding,
			encodeTestEBML(ebmlIDContentCompression,
				encodeTestEBML(ebmlIDContentCompAlgo, []byte{0}),
			),
		),
	)

	tracks := bytes.Join([][]byte{
		testMKVTrack(1, 1, "V_MPEGH/ISO/HEVC", testHVCC(), testMKVVideo(),
			encodeTestEBML(ebmlIDDefaultDuration, []byte{0x02, 0x62, 0x5A, 0x00}), // 40ms (25fps)
		),
		testMKVTrack(2, 2, "A_AAC", []byte{0x11, 0x90},
			encodeTestEBML(ebmlIDTrackName, []byte("国语")),
			encodeTestEBML(ebmlIDLanguage, []byte("chi")),
			encodeTestEBML(ebmlIDFlagDefault, []byte{1}),
			audioBox(48000, 2),
		),
		testMKVTrack(3, 2, "A_AAC", []byte{0x11, 0xB0},
			encodeTestEBML(ebmlIDLanguageIETF, []byte("en-US")),
			encodeTestEBML(ebmlIDFlagDefault, []byte{0}),
			audioBox(48000, 6),
		),
		testMKVTrack(4, 17, "S_TEXT/UTF8", nil,
			encodeTestEBML(ebmlIDTrackName, []byte("简中")),
			encodeTestEBML(ebmlIDLanguageIETF, []byte("zh-Hans")),
			encodeTestEBML(ebmlIDFlagDefault, []byte{1}),
		),
		testMKVTrack(5, 17, "S_TEXT/ASS", []byte(assHeader),
			encodeTestEBML(ebmlIDTrackName, []byte("ASS 双语")),
			encodeTestEBML(ebmlIDLanguage, []byte("eng")),
			encodeTestEBML(ebmlIDFlagDefault, []byte{0}),
		),
		testMKVTrack(6, 17, "S_HDMV/PGS", nil,
			encodeTestEBML(ebmlIDTrackName, []byte("蓝光图形字幕")),
			encodeTestEBML(ebmlIDLanguage, []byte("chi")),
		),
		testMKVTrack(7, 17, "S_TEXT/UTF8", nil,
			encodeTestEBML(ebmlIDTrackName, []byte("压缩轨")),
			encodeTestEBML(ebmlIDLanguage, []byte("jpn")),
			encodeTestEBML(ebmlIDFlagDefault, []byte{0}),
			zlibEncoding,
		),
	}, nil)

	info := encodeTestEBML(ebmlIDInfo, bytes.Join([][]byte{
		encodeTestEBML(ebmlIDTimestampScale, []byte{0x0F, 0x42, 0x40}), // 1ms
		encodeTestEBML(ebmlIDDuration, f32(16000)),                     // 16s
	}, nil))
	tracksElem := encodeTestEBML(ebmlIDTracks, tracks)

	// Cluster 0 at t=0ms (covers 0s..8s -> segment 0)
	cluster0 := encodeTestEBML(ebmlIDCluster, bytes.Join([][]byte{
		encodeTestEBML(ebmlIDTimestamp, []byte{0}),
		testMKVSimpleBlock(1, 0, true, []byte{0, 0, 0, 4, 0x26, 0x01, 0xAA, 0x01}),
		testMKVSimpleBlock(2, 0, true, []byte("CN_AUD_SEG0")),
		testMKVSimpleBlock(3, 0, true, []byte("EN_AUD_SEG0")),
		testMKVBlockGroup(4, 1000, 2500, []byte("<i>第一行</i>\r\n第二行 &amp; 字幕")),
		testMKVBlockGroup(5, 1500, 2000, []byte(`1,0,Default,Speaker,0,0,0,,{\pos(320,200)\b1}Hello,\NWorld!{\p1}m 0 0 l 10 10{\p0}`)),
		testMKVBlockGroup(6, 1500, 1000, []byte{0x16, 0x00, 0x01}), // PGS binary
		testMKVBlockGroup(7, 2000, 1500, zbuf.Bytes()),
	}, nil))

	// Cluster 1 at t=8000ms (covers 8s..16s -> segment 1, exercised via seek)
	cluster1 := encodeTestEBML(ebmlIDCluster, bytes.Join([][]byte{
		encodeTestEBML(ebmlIDTimestamp, []byte{0x1F, 0x40}), // 8000ms
		testMKVSimpleBlock(1, 0, true, []byte{0, 0, 0, 4, 0x26, 0x01, 0xBB, 0x02}),
		testMKVSimpleBlock(2, 0, true, []byte("CN_AUD_SEG1")),
		testMKVSimpleBlock(3, 0, true, []byte("EN_AUD_SEG1")),
		testMKVBlockGroup(4, 1000, 3000, []byte("跳转后的字幕")),
		testMKVBlockGroup(5, 2000, 2500, []byte(`2,0,Default,,0,0,0,,{\i1}After Seek\NSecond Line`)),
	}, nil))

	c0Rel := len(info) + len(tracksElem)
	c1Rel := c0Rel + len(cluster0)
	cuePoint := func(ticks uint16, relPos int) []byte {
		return encodeTestEBML(ebmlIDCuePoint, bytes.Join([][]byte{
			encodeTestEBML(ebmlIDCueTime, []byte{byte(ticks >> 8), byte(ticks)}),
			encodeTestEBML(ebmlIDCueTrackPositions, bytes.Join([][]byte{
				encodeTestEBML(ebmlIDCueTrack, []byte{1}),
				encodeTestEBML(ebmlIDCueClusterPos, []byte{byte(relPos >> 8), byte(relPos)}),
			}, nil)),
		}, nil))
	}
	cuesElem := encodeTestEBML(ebmlIDCues, bytes.Join([][]byte{
		cuePoint(0, c0Rel),
		cuePoint(8000, c1Rel),
	}, nil))

	segBody := bytes.Join([][]byte{info, tracksElem, cluster0, cluster1, cuesElem}, nil)
	return append(
		encodeTestEBML(ebmlIDHeader, encodeTestEBML(0x4282, []byte("matroska"))),
		encodeTestEBML(ebmlIDSegment, segBody)...,
	)
}

func TestMKVMultiAudioAndEmbeddedSubtitlesStreamingAndSeek(t *testing.T) {
	t.Parallel()
	mkvData := buildSyntheticMultiTrackMKV(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/x-matroska")
		http.ServeContent(w, r, "multi.mkv", time.Time{}, bytes.NewReader(mkvData))
	}))
	defer srv.Close()

	// 1. Default registration selects Mandarin AAC (track 2) and exposes all audio + text subtitle tracks.
	pu1, rel1, err := localProxy.registerOptions(context.Background(), srv.URL+"/multi.mkv", StreamOptions{Client: srv.Client()}, true)
	if err != nil {
		t.Fatalf("registerOptions default: %v", err)
	}
	defer rel1()

	audioTracks, activeAudio, subTracks := MKVTracksForProxy(pu1)
	if activeAudio != 2 {
		t.Fatalf("default activeAudio = %d, want 2", activeAudio)
	}
	if len(audioTracks) != 2 {
		t.Fatalf("audioTracks len = %d, want 2: %+v", len(audioTracks), audioTracks)
	}
	if audioTracks[0].TrackNum != 2 || audioTracks[0].Label != "国语 · AAC 2.0" {
		t.Fatalf("audioTracks[0] = %+v, want track 2 '国语 · AAC 2.0'", audioTracks[0])
	}
	if audioTracks[1].TrackNum != 3 || audioTracks[1].Label != "English · AAC 5.1" || audioTracks[1].Channels != 6 {
		t.Fatalf("audioTracks[1] = %+v, want track 3 'English · AAC 5.1'", audioTracks[1])
	}
	if len(subTracks) != 4 {
		t.Fatalf("subTracks len = %d, want 4: %+v", len(subTracks), subTracks)
	}
	if subTracks[0].TrackNum != 4 || subTracks[0].Codec != "S_TEXT/UTF8" || !subTracks[0].Default {
		t.Fatalf("subTracks[0] = %+v", subTracks[0])
	}
	if subTracks[1].TrackNum != 5 || subTracks[1].Codec != "S_TEXT/ASS" {
		t.Fatalf("subTracks[1] = %+v", subTracks[1])
	}
	if subTracks[2].TrackNum != 6 || !subTracks[2].Picture() {
		t.Fatalf("subTracks[2] = %+v", subTracks[2])
	}
	if subTracks[3].TrackNum != 7 || subTracks[3].Codec != "S_TEXT/UTF8" {
		t.Fatalf("subTracks[3] = %+v", subTracks[3])
	}

	// Fetch init.mp4 and segment 0: verify Mandarin audio payload and segment-0 subtitles.
	_, init1URL, seg1URLs := fetchMKVPlaylists(t, pu1)
	if len(seg1URLs) != 2 {
		t.Fatalf("expected 2 segments, got %d", len(seg1URLs))
	}
	init1 := []byte(getText(t, init1URL))
	if !bytes.Contains(init1, []byte{0x11, 0x90}) {
		t.Fatal("default init.mp4 missing track 2 ASC (0x11 0x90)")
	}
	seg0 := []byte(getText(t, seg1URLs[0]))
	if !bytes.Contains(seg0, []byte("CN_AUD_SEG0")) || bytes.Contains(seg0, []byte("EN_AUD_SEG0")) {
		t.Fatal("default segment 0 did not mux track 2 exclusively")
	}

	// UTF-8 subtitle at 2.0s (within 1.0s..3.5s): HTML stripped, entities unescaped, multiline preserved.
	if got := MKVSubtitleAtForProxy(pu1, 4, 2*time.Second); got != "第一行\n第二行 & 字幕" {
		t.Fatalf("UTF8 sub at 2s = %q, want %q", got, "第一行\n第二行 & 字幕")
	}
	if got := MKVSubtitleAtForProxy(pu1, 4, 4*time.Second); got != "" {
		t.Fatalf("UTF8 sub at 4s = %q, want empty", got)
	}
	// ASS subtitle at 2.0s (within 1.5s..3.5s): override tags and vector drawing stripped, \N -> newline.
	if got := MKVSubtitleAtForProxy(pu1, 5, 2*time.Second); got != "Hello,\nWorld!" {
		t.Fatalf("ASS sub at 2s = %q, want %q", got, "Hello,\nWorld!")
	}
	// Zlib-compressed subtitle track 7 at 2.5s.
	if got := MKVSubtitleAtForProxy(pu1, 7, 2500*time.Millisecond); got != "压缩字幕内容" {
		t.Fatalf("zlib sub at 2.5s = %q, want %q", got, "压缩字幕内容")
	}

	// Simulate seeking directly to segment 1 (8s..16s): cues for 9s..12s and 10s..12.5s appear immediately.
	if got := MKVSubtitleAtForProxy(pu1, 4, 10*time.Second); got != "" {
		t.Fatalf("UTF8 sub at 10s before segment 1 fetched = %q, want empty", got)
	}
	_ = getText(t, seg1URLs[1])
	if got := MKVSubtitleAtForProxy(pu1, 4, 10*time.Second); got != "跳转后的字幕" {
		t.Fatalf("UTF8 sub at 10s after seek = %q, want %q", got, "跳转后的字幕")
	}
	if got := MKVSubtitleAtForProxy(pu1, 5, 11*time.Second); got != "After Seek\nSecond Line" {
		t.Fatalf("ASS sub at 11s after seek = %q, want %q", got, "After Seek\nSecond Line")
	}

	// Re-fetching segment 0 must not duplicate cues.
	_ = getText(t, seg1URLs[0])
	if cues := MKVSubtitleCuesForProxy(pu1, 4); len(cues) != 2 {
		t.Fatalf("track 4 cues len = %d, want 2 deduplicated cues: %+v", len(cues), cues)
	}

	// 2. Selecting AudioTrack: 3 switches init.mp4 and remuxed audio samples to English AAC 5.1.
	pu2, rel2, err := localProxy.registerOptions(context.Background(), srv.URL+"/multi.mkv", StreamOptions{
		Client:     srv.Client(),
		AudioTrack: 3,
	}, true)
	if err != nil {
		t.Fatalf("registerOptions AudioTrack=3: %v", err)
	}
	defer rel2()

	_, activeAudio2, _ := MKVTracksForProxy(pu2)
	if activeAudio2 != 3 {
		t.Fatalf("AudioTrack=3 activeAudio = %d, want 3", activeAudio2)
	}
	_, init2URL, seg2URLs := fetchMKVPlaylists(t, pu2)
	init2 := []byte(getText(t, init2URL))
	if !bytes.Contains(init2, []byte{0x11, 0xB0}) {
		t.Fatal("AudioTrack=3 init.mp4 missing track 3 ASC (0x11 0xB0)")
	}
	seg2_1 := []byte(getText(t, seg2URLs[1]))
	if !bytes.Contains(seg2_1, []byte("EN_AUD_SEG1")) || bytes.Contains(seg2_1, []byte("CN_AUD_SEG1")) {
		t.Fatal("AudioTrack=3 segment 1 did not mux track 3 exclusively")
	}
	// Embedded subtitles still populate on seeked segment 1 after audio switch.
	if got := MKVSubtitleAtForProxy(pu2, 5, 11*time.Second); got != "After Seek\nSecond Line" {
		t.Fatalf("ASS sub after audio switch at 11s = %q, want %q", got, "After Seek\nSecond Line")
	}
}

func TestMKVRealFFmpegMultiAudioAndSubtitles(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow ffmpeg integration test in short mode")
	}
	t.Parallel()
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found in PATH")
	}
	dir := t.TempDir()
	srtPath := filepath.Join(dir, "zh.srt")
	assPath := filepath.Join(dir, "en.ass")
	mkvPath := filepath.Join(dir, "multi_real.mkv")

	srtBody := "1\n00:00:00,500 --> 00:00:03,000\n<i>你好世界</i>\n第二行\n\n2\n00:00:04,500 --> 00:00:07,000\n后半段字幕\n"
	assBody := "[Script Info]\nScriptType: v4.00+\nPlayResX: 320\nPlayResY: 180\n\n" +
		"[V4+ Styles]\nFormat: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding\n" +
		"Style: Default,Arial,16,&H00FFFFFF,&H000000FF,&H00000000,&H00000000,0,0,0,0,100,100,0,0,1,1,0,2,10,10,10,1\n\n" +
		"[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n" +
		"Dialogue: 0,0:00:01.00,0:00:03.50,Default,,0,0,0,,{\\b1}Hello\\NReal ASS\n" +
		"Dialogue: 0,0:00:05.00,0:00:07.50,Default,,0,0,0,,{\\i1}Seeked ASS Line\n"

	if err := os.WriteFile(srtPath, []byte(srtBody), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(assPath, []byte(assBody), 0644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(ffmpegPath,
		"-y",
		"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=25:duration=8",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=8",
		"-f", "lavfi", "-i", "sine=frequency=880:sample_rate=48000:duration=8",
		"-i", srtPath,
		"-i", assPath,
		"-map", "0:v:0",
		"-map", "1:a:0",
		"-map", "2:a:0",
		"-map", "3:s:0",
		"-map", "4:s:0",
		"-c:v", "libx264", "-preset", "ultrafast", "-g", "50", "-keyint_min", "50", "-pix_fmt", "yuv420p",
		"-c:a:0", "aac", "-b:a:0", "64k", "-ac:a:0", "2",
		"-c:a:1", "ac3", "-b:a:1", "384k", "-ac:a:1", "6",
		"-c:s:0", "subrip",
		"-c:s:1", "ass",
		"-metadata:s:a:0", "language=chi", "-metadata:s:a:0", "title=国语",
		"-metadata:s:a:1", "language=eng", "-metadata:s:a:1", "title=English",
		"-disposition:a:0", "default", "-disposition:a:1", "0",
		"-metadata:s:s:0", "language=chi", "-metadata:s:s:0", "title=简中",
		"-metadata:s:s:1", "language=eng", "-metadata:s:s:1", "title=English ASS",
		"-disposition:s:0", "default", "-disposition:s:1", "0",
		"-f", "matroska",
		mkvPath,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg multi-track mkv: %v\n%s", err, string(out))
	}

	srv := serveMKVFile(t, mkvPath)
	defer srv.Close()
	streamURL := srv.URL + "/multi_real.mkv"

	// 1. Default audio (AAC) + verify ffprobe sees AAC.
	pu1, rel1, err := localProxy.registerOptions(context.Background(), streamURL, StreamOptions{Client: srv.Client()}, true)
	if err != nil {
		t.Fatalf("registerOptions default: %v", err)
	}
	defer rel1()
	audioTracks, active1, subTracks := MKVTracksForProxy(pu1)
	if len(audioTracks) != 2 || len(subTracks) != 2 {
		t.Fatalf("tracks: audio=%+v subs=%+v", audioTracks, subTracks)
	}
	if active1 != audioTracks[0].TrackNum {
		t.Fatalf("default active audio = %d, want %d", active1, audioTracks[0].TrackNum)
	}
	verifyRemuxedMKVWithFFprobe(t, dir, pu1, "h264", "aac")

	// After remuxing all segments via verifyRemuxedMKVWithFFprobe, real SRT & ASS cues must be extracted.
	if got := MKVSubtitleAtForProxy(pu1, subTracks[0].TrackNum, 1500*time.Millisecond); got != "你好世界\n第二行" {
		t.Fatalf("real SRT at 1.5s = %q, want %q", got, "你好世界\n第二行")
	}
	if got := MKVSubtitleAtForProxy(pu1, subTracks[0].TrackNum, 5500*time.Millisecond); got != "后半段字幕" {
		t.Fatalf("real SRT at 5.5s = %q, want %q", got, "后半段字幕")
	}
	if got := MKVSubtitleAtForProxy(pu1, subTracks[1].TrackNum, 2*time.Second); got != "Hello\nReal ASS" {
		t.Fatalf("real ASS at 2.0s = %q, want %q", got, "Hello\nReal ASS")
	}
	if got := MKVSubtitleAtForProxy(pu1, subTracks[1].TrackNum, 6*time.Second); got != "Seeked ASS Line" {
		t.Fatalf("real ASS at 6.0s = %q, want %q", got, "Seeked ASS Line")
	}

	// 2. Switch to 2nd audio track (AC-3 5.1) + verify ffprobe sees AC-3.
	pu2, rel2, err := localProxy.registerOptions(context.Background(), streamURL, StreamOptions{
		Client:     srv.Client(),
		AudioTrack: audioTracks[1].TrackNum,
	}, true)
	if err != nil {
		t.Fatalf("registerOptions audio 2: %v", err)
	}
	defer rel2()
	_, active2, _ := MKVTracksForProxy(pu2)
	if active2 != audioTracks[1].TrackNum {
		t.Fatalf("switched active audio = %d, want %d", active2, audioTracks[1].TrackNum)
	}
	verifyRemuxedMKVWithFFprobe(t, dir, pu2, "h264", "ac3")

	// 3. On macOS, verify *media.Live.MKVTracks() and *media.Live.MKVSubtitleAt() directly on real AVFoundation.
	if runtime.GOOS == "darwin" {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		live, err := OpenNativeWithOptions(ctx, streamURL, StreamOptions{
			Client:     srv.Client(),
			AudioTrack: audioTracks[1].TrackNum,
		}, true)
		if err != nil {
			t.Fatalf("OpenNativeWithOptions: %v", err)
		}
		defer live.Close()
		if _, _, err := live.WaitReady(); err != nil {
			t.Fatalf("AVFoundation WaitReady: %v", err)
		}
		liveAudio, liveActive, liveSubs := live.MKVTracks()
		if len(liveAudio) != 2 || liveActive != audioTracks[1].TrackNum || len(liveSubs) != 2 {
			t.Fatalf("live.MKVTracks() = audio=%+v active=%d subs=%+v", liveAudio, liveActive, liveSubs)
		}
		// AVFoundation fetches segment 0 during startup, populating early embedded subtitles live.
		deadline := time.Now().Add(5 * time.Second)
		gotSub := ""
		for time.Now().Before(deadline) {
			if gotSub = live.MKVSubtitleAt(liveSubs[0].TrackNum, 1500*time.Millisecond); gotSub != "" {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if gotSub != "你好世界\n第二行" {
			t.Fatalf("live.MKVSubtitleAt(SRT, 1.5s) = %q, want %q", gotSub, "你好世界\n第二行")
		}
		if gotASS := live.MKVSubtitleAt(liveSubs[1].TrackNum, 2*time.Second); gotASS != "Hello\nReal ASS" {
			t.Fatalf("live.MKVSubtitleAt(ASS, 2.0s) = %q, want %q", gotASS, "Hello\nReal ASS")
		}
	}
}
