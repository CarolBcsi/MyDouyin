package media

import (
	"bytes"
	"compress/zlib"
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

	makePCMTrack := func(codecID string, rate float64, ch, bits byte, extra ...[]byte) []byte {
		audio := encodeTestEBML(ebmlIDSamplingFreq, binary.BigEndian.AppendUint64(nil, math.Float64bits(rate)))
		audio = append(audio, encodeTestEBML(ebmlIDChannels, []byte{ch})...)
		if bits > 0 {
			audio = append(audio, encodeTestEBML(ebmlIDBitDepth, []byte{bits})...)
		}
		return testMKVTrack(2, 2, codecID, nil, append(extra, encodeTestEBML(ebmlIDAudio, audio))...)
	}
	videoTrk := testMKVTrack(1, 1, "V_MPEGH/ISO/HEVC", testHVCC(), testMKVVideo())

	t.Run("压缩音轨与备选音轨", func(t *testing.T) {
		compression := encodeTestEBML(ebmlIDContentCompression, encodeTestEBML(ebmlIDContentCompAlgo, []byte{0}))
		enc := encodeTestEBML(ebmlIDContentEncodings, encodeTestEBML(ebmlIDContentEncoding, compression))
		pcm := makePCMTrack("A_PCM/INT/LIT", 48000, 2, 24, enc)
		aac := testMKVTrack(3, 2, "A_AAC", nil)
		for _, extra := range [][]byte{nil, aac} {
			tracks := parseMKVTracks(bytes.Join([][]byte{videoTrk, pcm, extra}, nil))
			sel, err := planMKVTracks(tracks, 0)
			if err != nil || !sel.audio.isPCM() || !sel.audio.zlibCompressed {
				t.Fatalf("压缩 PCM 选轨失败，音轨 %+v，错误 %v", sel.audio, err)
			}
			if extra != nil {
				sel, err = planMKVTracks(tracks, 3)
				if err != nil || sel.audio == nil || sel.audio.mp4Codec != "mp4a" {
					t.Fatalf("切换 AAC 失败，音轨 %+v，错误 %v", sel.audio, err)
				}
			}
		}
	})

	for _, tc := range []struct {
		name      string
		codecID   string
		rate      float64
		ch, bits  byte
		wantBits  uint16
		entryRate uint32
	}{
		{"s24le 48k stereo", "A_PCM/INT/LIT", 48000, 2, 24, 24, 48000},
		{"s16le default depth", "A_PCM/INT/LIT", 44100, 2, 0, 16, 44100},
		{"s24be 96k 6ch", "A_PCM/INT/BIG", 96000, 6, 24, 24, 48000},
		{"192k", "A_PCM/INT/LIT", 192000, 8, 24, 24, 48000},
		{"88.2k", "A_PCM/INT/LIT", 88200, 2, 16, 16, 44100},
		{"奇数采样率", "A_PCM/INT/LIT", 96001, 2, 16, 16, 65535},
		{"u8 mono", "A_PCM/INT/LIT", 16000, 1, 8, 8, 16000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tracks := parseMKVTracks(bytes.Join([][]byte{
				videoTrk,
				makePCMTrack(tc.codecID, tc.rate, tc.ch, tc.bits),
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
			entry := boxPayload(t, initMP4, "fLaC")
			if got := binary.BigEndian.Uint32(entry[24:]); got != tc.entryRate<<16 {
				t.Errorf("采样项频率为 %d，应为 %d", got>>16, tc.entryRate)
			}
			infoBox := boxPayload(t, entry, "dfLa")
			if got := binary.BigEndian.Uint64(infoBox[18:]) >> 44; got != uint64(tc.rate) {
				t.Errorf("STREAMINFO 频率为 %d，应为 %.0f", got, tc.rate)
			}
		})
	}

	for _, tc := range []struct {
		name    string
		codecID string
		bits    byte
	}{
		{"32-bit int PCM", "A_PCM/INT/LIT", 32},
		{"float PCM", "A_PCM/FLOAT/IEEE", 32},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tracks := parseMKVTracks(bytes.Join([][]byte{
				videoTrk,
				makePCMTrack(tc.codecID, 48000, 2, tc.bits),
			}, nil))
			_, err := planMKVTracks(tracks, 0)
			if !errors.Is(err, ErrNeedsExternalPlayer) {
				t.Fatalf("err = %v, want ErrNeedsExternalPlayer", err)
			}
		})
	}
}

func testPCMPlan() *mkvPlan {
	return &mkvPlan{
		life:           context.Background(),
		video:          mkvTrack{number: 1},
		audio:          &mkvTrack{number: 2, codecID: "A_PCM/INT/LIT", mp4Codec: "fLaC", sampleRate: 48000, channels: 1, bitDepth: 16, frameSamples: flacPCMBlockSamples},
		timestampScale: 1_000_000,
	}
}

func testPCMCluster(blocks ...[]byte) []byte {
	data := testMKVSimpleBlock(1, 0, true, []byte{1})
	for _, b := range blocks {
		data = append(data, b...)
	}
	return encodeTestEBML(ebmlIDCluster, data)
}

func TestMKVPCMBlockTimeline(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		secondMS    int16
		wantSamples int64
	}{
		{"空档补静音", 90, 6240},
		{"重叠裁剪", 30, 3360},
		{"连续", 40, 3840},
		{"毫秒舍入", 41, 3840},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := testPCMPlan()
			p.audio.bitDepth = 8
			a := bytes.Repeat([]byte{0x20}, 1920)
			b := bytes.Repeat([]byte{0x50}, 1920)
			cluster := testPCMCluster(testMKVSimpleBlock(2, 0, true, a), testMKVSimpleBlock(2, tc.secondMS, true, b))
			data, err := p.remuxClustersToFMP4(cluster, 1)
			if err != nil {
				t.Fatal(err)
			}
			audio, err := ParseMoofSegment(data, &InitTrackMeta{TrackID: 2, Timescale: 48000})
			if err != nil || len(audio) == 0 {
				t.Fatalf("音频解析失败 %v", err)
			}
			last := audio[len(audio)-1]
			if got := last.PTS + int64(last.Dur); got != tc.wantSamples {
				t.Errorf("分片内音轨结束于 %d，应为 %d", got, tc.wantSamples)
			}
			want := append(a, bytes.Repeat([]byte{0x80}, max(0, int(tc.wantSamples)-3840))...)
			want = append(want, b[max(0, 3840-int(tc.wantSamples)):]...)
			ref, err := p.remuxClustersToFMP4(testPCMCluster(testMKVSimpleBlock(2, 0, true, want)), 1)
			if err != nil || !bytes.Equal(data, ref) {
				t.Errorf("输出与参考 8 位 PCM 不符，错误 %v", err)
			}
		})
	}
}

func TestMKVPCMSegmentOrder(t *testing.T) {
	t.Parallel()
	p := testPCMPlan()
	first := bytes.Repeat([]byte{1, 2}, 4800)
	second := bytes.Repeat([]byte{3, 4}, 3402)
	left := testPCMCluster(testMKVSimpleBlock(2, 0, true, first))
	right := testPCMCluster(testMKVSimpleBlock(2, 100, true, second))
	p.head = append(left, right...)
	p.segments = []mkvSegment{
		{end: int64(len(left)), duration: 0.1},
		{start: int64(len(left)), end: int64(len(p.head)), startSec: 0.1, duration: 0.071},
	}
	meta := &InitTrackMeta{TrackID: 2, Timescale: 48000}
	read := func(i int) []fMP4Sample {
		t.Helper()
		seg, err := p.remuxSegment(t.Context(), i)
		if err != nil {
			t.Fatal(err)
		}
		audio, err := ParseMoofSegment(seg, meta)
		if err != nil {
			t.Fatal(err)
		}
		return audio
	}
	tail := read(1)
	head := read(0)
	if len(head) != 2 || len(tail) != 1 || tail[0].Dur != 10 {
		t.Fatalf("前片 %d 帧，后片 %d 帧，应为两个完整块和一个 10 采样尾块", len(head), len(tail))
	}
	whole := testPCMCluster(testMKVSimpleBlock(2, 0, true, append(first, second...)))
	ref, err := testPCMPlan().remuxClustersToFMP4(whole, 1)
	if err != nil {
		t.Fatal(err)
	}
	want, err := ParseMoofSegment(ref, meta)
	if err != nil || len(want) != 3 {
		t.Fatalf("参考分片解析失败 %v", err)
	}
	for i, s := range append(head, tail...) {
		if s.PTS != int64(i*flacPCMBlockSamples) || s.Dur != want[i].Dur || len(s.Data) < 5 || int(s.Data[4]) != i || !bytes.Equal(s.Data, want[i].Data) {
			t.Errorf("跨片 FLAC 帧 %d 的时间戳、帧头或采样内容不符，PTS %d，时长 %d", i, s.PTS, s.Dur)
		}
	}
}

func TestMKVPCMZlib(t *testing.T) {
	t.Parallel()
	raw := bytes.Repeat([]byte{1, 2}, 2400)
	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	p := testPCMPlan()
	remux := func(block []byte) ([]byte, error) {
		cluster := testPCMCluster(testMKVSimpleBlock(2, 0, true, block))
		return p.remuxClustersToFMP4(cluster, 1)
	}
	want, err := remux(raw)
	if err != nil {
		t.Fatal(err)
	}
	p.audio.zlibCompressed = true
	got, err := remux(compressed.Bytes())
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("压缩音轨与原音轨转封装结果不同，长度 %d / %d，错误 %v", len(got), len(want), err)
	}
	if _, err := remux(compressed.Bytes()[:compressed.Len()-2]); err == nil {
		t.Error("损坏的压缩音频块被当成 PCM 接受")
	}
	laced := append([]byte{0x82, 0, 0, 0x84, 1}, bytes.Repeat(compressed.Bytes(), 2)...)
	got, err = p.remuxClustersToFMP4(testPCMCluster(encodeTestEBML(ebmlIDSimpleBlock, laced)), 1)
	if err != nil {
		t.Fatal(err)
	}
	p.audio.zlibCompressed = false
	want, err = remux(bytes.Repeat(raw, 2))
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("合帧内的压缩块未按解压后长度连续播放，错误 %v", err)
	}
	if _, err := remux(raw[1:]); err == nil {
		t.Error("不完整的 PCM 采样应当报错")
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
