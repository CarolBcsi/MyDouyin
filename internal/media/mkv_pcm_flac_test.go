package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestMKVPCMRemuxPlansAndBuildsDFLA(t *testing.T) {
	t.Parallel()

	makePCMTrack := func(num uint64, codecID string, rate float64, ch, bits uint64) []byte {
		var rateBuf [8]byte
		binary.BigEndian.PutUint64(rateBuf[:], math.Float64bits(rate))
		audioElems := [][]byte{
			encodeTestEBML(ebmlIDSamplingFreq, rateBuf[:]),
			encodeTestEBML(ebmlIDChannels, []byte{byte(ch)}),
		}
		if bits > 0 {
			audioElems = append(audioElems, encodeTestEBML(ebmlIDBitDepth, []byte{byte(bits)}))
		}
		return encodeTestEBML(ebmlIDTrackEntry, bytes.Join([][]byte{
			encodeTestEBML(ebmlIDTrackNumber, []byte{byte(num)}),
			encodeTestEBML(ebmlIDTrackType, []byte{2}),
			encodeTestEBML(ebmlIDFlagDefault, []byte{1}),
			encodeTestEBML(ebmlIDLanguage, []byte("chi")),
			encodeTestEBML(ebmlIDCodecID, []byte(codecID)),
			encodeTestEBML(ebmlIDAudio, bytes.Join(audioElems, nil)),
		}, nil))
	}

	videoBox := encodeTestEBML(ebmlIDVideo, bytes.Join([][]byte{
		encodeTestEBML(ebmlIDPixelWidth, []byte{0x07, 0x80}),  // 1920
		encodeTestEBML(ebmlIDPixelHeight, []byte{0x04, 0x38}), // 1080
	}, nil))
	videoTrk := testMKVTrack(1, 1, "V_MPEG4/ISO/AVC", []byte{1, 0x64, 0, 0x1f, 0xff, 0xe1, 0, 4, 0x67, 0x64, 0, 0x1f, 1, 0, 4, 0x68, 0xee, 0x3c, 0x80}, videoBox)

	for _, tc := range []struct {
		name     string
		codecID  string
		rate     float64
		ch, bits uint64
		wantBits uint16
	}{
		{"s24le 48k stereo", "A_PCM/INT/LIT", 48000, 2, 24, 24},
		{"s16le default depth", "A_PCM/INT/LIT", 44100, 2, 0, 16},
		{"s24be 96k 6ch", "A_PCM/INT/BIG", 96000, 6, 24, 24},
		{"u8 mono", "A_PCM/INT/LIT", 16000, 1, 8, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tracks := parseMKVTracks(bytes.Join([][]byte{
				videoTrk,
				makePCMTrack(2, tc.codecID, tc.rate, tc.ch, tc.bits),
			}, nil))
			sel, err := planMKVTracks(tracks, 0)
			if err != nil {
				t.Fatalf("planMKVTracks: %v", err)
			}
			if sel.audio == nil || sel.audio.mp4Codec != "fLaC" || sel.audio.bitDepth != tc.wantBits {
				t.Fatalf("audio = %+v, want mp4Codec=fLaC bitDepth=%d", sel.audio, tc.wantBits)
			}
			if got := sel.audio.codecString(); got != "" {
				t.Fatalf("codecString = %q, want empty (omitted from HLS CODECS)", got)
			}
			info := buildAudioTrackInfo(*sel.audio, 0)
			if info.Codec != "PCM" || !strings.Contains(info.Label, "PCM") {
				t.Fatalf("audio track info = %+v, want PCM display label", info)
			}
			initMP4, err := buildMKVInitMP4(sel.video, sel.audio)
			if err != nil {
				t.Fatalf("buildMKVInitMP4: %v", err)
			}
			if !bytes.Contains(initMP4, []byte("fLaC")) || !bytes.Contains(initMP4, []byte("dfLa")) {
				t.Fatalf("init.mp4 missing fLaC/dfLa boxes")
			}
		})
	}

	// Unsupported PCM depths/formats still fall back to ErrNeedsExternalPlayer.
	for _, tc := range []struct {
		name    string
		codecID string
		bits    uint64
	}{
		{"32-bit int PCM", "A_PCM/INT/LIT", 32},
		{"float PCM", "A_PCM/FLOAT/IEEE", 32},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tracks := parseMKVTracks(bytes.Join([][]byte{
				videoTrk,
				makePCMTrack(2, tc.codecID, 48000, 2, tc.bits),
			}, nil))
			_, err := planMKVTracks(tracks, 0)
			if !errors.Is(err, ErrNeedsExternalPlayer) {
				t.Fatalf("err = %v, want ErrNeedsExternalPlayer", err)
			}
		})
	}
}

func TestMKVPCMRepackHandlesTinyTailAndDiscontinuity(t *testing.T) {
	t.Parallel()

	tr := &mkvTrack{
		codecID:    "A_PCM/INT/LIT",
		mp4Codec:   "fLaC",
		sampleRate: 48000,
		channels:   2,
		bitDepth:   24,
	}
	frameBytes := 2 * 3

	// 4096 + 10 samples across two contiguous blocks (with 0.25 ms Matroska
	// rounding jitter) coalesce into one 4096-sample fixed block plus a
	// 10-sample trailing block rather than splitting on jitter.
	b1 := make([]byte, 2048*frameBytes)
	b2 := make([]byte, (2048+10)*frameBytes)
	out := repackMKVPCMToFLAC(tr, []mkvAudioSample{
		{ptsSample: 0, samples: 2048, data: b1},
		{ptsSample: 2048 + 12, samples: 2058, data: b2}, // +0.25 ms rounding jitter
	})
	if len(out) != 2 || out[0].samples != 4096 || out[1].samples != 10 || out[1].ptsSample != 4096 {
		t.Fatalf("contiguous coalesce: got %+v, want [4096@0, 10@4096]", out)
	}

	// A genuine 50 ms gap must flush separately and preserve the second run's PTS.
	b3 := make([]byte, 1920*frameBytes)
	out2 := repackMKVPCMToFLAC(tr, []mkvAudioSample{
		{ptsSample: 0, samples: 1920, data: b3},
		{ptsSample: 1920 + 2400, samples: 1920, data: b3},
	})
	if len(out2) != 2 || out2[0].ptsSample != 0 || out2[1].ptsSample != 4320 {
		t.Fatalf("discontinuity split: got %+v, want 2 frames at PTS 0 and 4320", out2)
	}
}

func TestMKVPCMVerbatimFLACBitExactRoundTrip(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}

	for _, tc := range []struct {
		name     string
		ffCodec  string
		ffFmt    string
		rate     string
		channels string
	}{
		{"pcm_s24le_48k_2ch", "pcm_s24le", "s24le", "48000", "2"},
		{"pcm_s16le_44k1_2ch", "pcm_s16le", "s16le", "44100", "2"},
		{"pcm_s24be_48k_2ch", "pcm_s24be", "s24be", "48000", "2"},
		{"pcm_u8_16k_1ch", "pcm_u8", "u8", "16000", "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			mkvPath := filepath.Join(dir, "in.mkv")
			refPCMPath := filepath.Join(dir, "ref.pcm")
			gotPCMPath := filepath.Join(dir, "got.pcm")
			fmp4Path := filepath.Join(dir, "out.mp4")

			cmd := exec.Command(ffmpeg, "-y", "-v", "error",
				"-f", "lavfi", "-i", "testsrc2=size=160x120:rate=24:duration=2",
				"-f", "lavfi", "-i", "sine=frequency=440:sample_rate="+tc.rate+":duration=2",
				"-ac", tc.channels,
				"-c:v", "libx264", "-pix_fmt", "yuv420p", "-g", "24",
				"-c:a", tc.ffCodec,
				mkvPath,
			)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg create mkv: %v\n%s", err, out)
			}

			// Extract the exact PCM stored inside the MKV as ground truth.
			cmdRef := exec.Command(ffmpeg, "-y", "-v", "error", "-i", mkvPath, "-vn", "-f", tc.ffFmt, "-c:a", tc.ffCodec, refPCMPath)
			if out, err := cmdRef.CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg extract ref pcm: %v\n%s", err, out)
			}

			mkvData, err := os.ReadFile(mkvPath)
			if err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.ServeContent(w, r, "in.mkv", time.Time{}, bytes.NewReader(mkvData))
			}))
			defer srv.Close()

			plan, err := newMKVPlan(context.Background(), context.Background(), srv.Client(), srv.URL+"/in.mkv", nil, mkvData, int64(len(mkvData)))
			if err != nil {
				t.Fatalf("newMKVPlan: %v", err)
			}
			if plan.audio == nil || plan.audio.mp4Codec != "fLaC" {
				t.Fatalf("plan.audio = %+v, want fLaC", plan.audio)
			}
			master := plan.masterPlaylist()
			if strings.Contains(master, "fLaC") {
				t.Fatalf("master playlist must omit fLaC from HLS CODECS for AVFoundation:\n%s", master)
			}

			var combined bytes.Buffer
			combined.Write(plan.initMP4)
			for i := range plan.segments {
				seg, err := plan.remuxSegment(context.Background(), i)
				if err != nil {
					t.Fatalf("remuxSegment(%d): %v", i, err)
				}
				combined.Write(seg)
			}
			if err := os.WriteFile(fmp4Path, combined.Bytes(), 0o600); err != nil {
				t.Fatal(err)
			}

			cmdDec := exec.Command(ffmpeg, "-y", "-v", "error", "-i", fmp4Path, "-vn", "-f", tc.ffFmt, "-c:a", tc.ffCodec, gotPCMPath)
			if out, err := cmdDec.CombinedOutput(); err != nil {
				t.Fatalf("ffmpeg decode remuxed fLaC fMP4: %v\n%s", err, out)
			}

			refBytes, err := os.ReadFile(refPCMPath)
			if err != nil {
				t.Fatal(err)
			}
			gotBytes, err := os.ReadFile(gotPCMPath)
			if err != nil {
				t.Fatal(err)
			}
			if len(gotBytes) == 0 || !bytes.Equal(refBytes, gotBytes) {
				t.Fatalf("decoded PCM mismatch: ref=%d bytes, got=%d bytes", len(refBytes), len(gotBytes))
			}
		})
	}
}

func TestMKVPCMRemuxWithAVFoundationAndSeek(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow integration test in short mode")
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	t.Parallel()

	dir := t.TempDir()
	mkvPath := filepath.Join(dir, "pcm_s24le.mkv")
	cmd := exec.Command(ffmpeg, "-y", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=320x180:rate=24:duration=10",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000:duration=10",
		"-ac", "2",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-g", "24",
		"-c:a", "pcm_s24le",
		mkvPath,
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg create pcm_s24le mkv: %v\n%s", err, out)
	}

	srv := serveMKVFile(t, mkvPath)
	defer srv.Close()

	streamURL := srv.URL + "/movie.mkv"
	pu, release, err := localProxy.registerOptions(context.Background(), streamURL, StreamOptions{}, true)
	if err != nil {
		t.Fatalf("registerOptions: %v", err)
	}
	defer release()
	if !strings.HasSuffix(pu, ".m3u8") {
		t.Fatalf("expected MKV proxy URL to end with .m3u8, got %s", pu)
	}
	verifyRemuxedMKVWithFFprobe(t, dir, pu, "h264", "flac")

	if runtime.GOOS != "darwin" {
		t.Skip("AVFoundation playback check only runs on darwin")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	live, err := OpenNativeWithOptions(ctx, streamURL, StreamOptions{}, true)
	if err != nil {
		t.Fatalf("OpenNativeWithOptions: %v", err)
	}
	defer live.Close()

	w, h, err := live.WaitReady()
	if err != nil {
		t.Fatalf("AVFoundation WaitReady failed for pcm_s24le MKV: %v", err)
	}
	if w != 320 || h != 180 {
		t.Fatalf("AVFoundation reported %dx%d, want 320x180", w, h)
	}
	if dur := live.Duration(); dur < 9*time.Second {
		t.Fatalf("AVFoundation Duration = %v, want >= 9s", dur)
	}

	live.Seek(7 * time.Second)
	deadline := time.Now().Add(10 * time.Second)
	for live.Seeking() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if live.Seeking() {
		t.Fatal("AVFoundation Seek timed out for pcm_s24le MKV")
	}
	pos := live.Position()
	if pos < 5*time.Second || pos > 9*time.Second {
		t.Fatalf("AVFoundation Position after Seek(7s) = %v, want ~7s", pos)
	}
	t.Logf("AVFoundation natively decoded pcm_s24le MKV as fLaC (%dx%d, dur=%v) and seeked to %v", w, h, live.Duration(), pos)
}
