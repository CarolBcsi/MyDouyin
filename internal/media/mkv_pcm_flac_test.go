package media

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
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
		unsupported := encodeTestEBML(ebmlIDContentCompression, encodeTestEBML(ebmlIDContentCompAlgo, []byte{2}))
		enc = encodeTestEBML(ebmlIDContentEncodings, encodeTestEBML(ebmlIDContentEncoding, unsupported))
		pcm = makePCMTrack("A_PCM/INT/LIT", 48000, 2, 24, enc)
		tracks := parseMKVTracks(bytes.Join([][]byte{videoTrk, pcm, aac}, nil))
		sel, err := planMKVTracks(tracks, 2)
		if err != nil || sel.audio == nil || sel.audio.number != 3 || len(sel.audioTracks) != 1 {
			t.Fatalf("无法解压时应选用 AAC，音轨 %+v，错误 %v", sel.audio, err)
		}
		if _, err := planMKVTracks(tracks[:2], 0); !errors.Is(err, ErrNeedsExternalPlayer) {
			t.Fatalf("仅有无法解压的 PCM 时应回退，实际 %v", err)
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
			data, err := p.remuxClustersToFMP4(t.Context(), cluster, 1)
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
			ref, err := p.remuxClustersToFMP4(t.Context(), testPCMCluster(testMKVSimpleBlock(2, 0, true, want)), 1)
			if err != nil || !bytes.Equal(data, ref) {
				t.Errorf("输出与参考 8 位 PCM 不符，错误 %v", err)
			}
		})
	}
}

func TestMKVPCMSegmentOrder(t *testing.T) {
	t.Parallel()
	first := bytes.Repeat([]byte{1, 2}, 4800)
	second := bytes.Repeat([]byte{3, 4}, 3402)
	for _, tc := range []struct {
		name string
		gap  bool
	}{
		{"跨片后余 10 个采样", false},
		{"整片缺少音频", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := testPCMPlan()
			add := func(cluster []byte) {
				start := int64(len(p.head))
				p.head = append(p.head, cluster...)
				p.segments = append(p.segments, mkvSegment{
					start: start, end: int64(len(p.head)),
					startSec: float64(len(p.segments)) / 10, duration: 0.1,
				})
			}
			add(testPCMCluster(testMKVSimpleBlock(2, 0, true, first)))
			var silence []byte
			if tc.gap {
				add(testPCMCluster())
				silence = make([]byte, len(first))
			}
			add(testPCMCluster(testMKVSimpleBlock(2, int16(len(p.segments)*100), true, second)))
			meta := &InitTrackMeta{TrackID: 2, Timescale: 48000}
			parts := make([][]byte, len(p.segments))
			for i := len(parts) - 1; i >= 0; i-- {
				seg, err := p.remuxSegment(t.Context(), i)
				if err != nil {
					t.Fatal(err)
				}
				parts[i] = seg
			}
			got, err := ParseMoofSegment(bytes.Join(parts, nil), meta)
			if err != nil {
				t.Fatal(err)
			}
			pcm := bytes.Join([][]byte{first, silence, second}, nil)
			whole := testPCMCluster(testMKVSimpleBlock(2, 0, true, pcm))
			ref, err := testPCMPlan().remuxClustersToFMP4(t.Context(), whole, 1)
			if err != nil {
				t.Fatal(err)
			}
			want, err := ParseMoofSegment(ref, meta)
			if err != nil || len(got) != len(want) || len(got) == 0 {
				t.Fatalf("音频帧数 %d，应为 %d，错误 %v", len(got), len(want), err)
			}
			for i, s := range got {
				dur := min(flacPCMBlockSamples, len(pcm)/2-i*flacPCMBlockSamples)
				if s.PTS != int64(i*flacPCMBlockSamples) || int(s.Dur) != dur {
					t.Errorf("第 %d 帧 PTS %d，时长 %d，应为 %d", i, s.PTS, s.Dur, dur)
				}
				if len(s.Data) < 5 || int(s.Data[4]) != i || !bytes.Equal(s.Data, want[i].Data) {
					t.Errorf("跨片 FLAC 帧 %d 的帧号或采样内容不符", i)
				}
			}
		})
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
		return p.remuxClustersToFMP4(t.Context(), cluster, 1)
	}
	want, err := remux(raw)
	if err != nil {
		t.Fatal(err)
	}
	p.audio.stripPrefix = raw[:3]
	stripped, err := remux(raw[3:])
	if err != nil || !bytes.Equal(stripped, want) {
		t.Fatalf("补回音频块前缀后的内容不符，错误 %v", err)
	}
	p.audio.stripPrefix = nil
	p.audio.zlibCompressed = true
	got, err := remux(compressed.Bytes())
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("压缩音轨与原音轨转封装结果不同，长度 %d / %d，错误 %v", len(got), len(want), err)
	}
	if _, err := remux(compressed.Bytes()[:compressed.Len()-2]); err == nil {
		t.Error("损坏的压缩音频块被当成 PCM 接受")
	}
	laced := append([]byte{0x82, 0, 0, 0x84, 1}, bytes.Repeat(compressed.Bytes(), 2)...)
	got, err = p.remuxClustersToFMP4(t.Context(), testPCMCluster(encodeTestEBML(ebmlIDSimpleBlock, laced)), 1)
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

func TestMKVPCMLimits(t *testing.T) {
	t.Parallel()
	p := testPCMPlan()
	p.audio.zlibCompressed = true
	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	if _, err := zw.Write(make([]byte, mkvMaxPCMBlockBytes+2)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	cluster := testPCMCluster(testMKVSimpleBlock(2, 0, true, compressed.Bytes()))
	if _, err := p.remuxClustersToFMP4(t.Context(), cluster, 1); err == nil {
		t.Error("超限的压缩帧应当报错")
	}
	p.audio.zlibCompressed = false
	p.timestampScale = 1_000_000_000
	cluster = testPCMCluster(testMKVSimpleBlock(2, 0, true, []byte{0, 0}), testMKVSimpleBlock(2, 32000, true, []byte{0, 0}))
	if _, err := p.remuxClustersToFMP4(t.Context(), cluster, 1); err == nil {
		t.Error("异常时间戳触发了超限的静音填充")
	}
}

func TestMKVPCMConcurrentSeek(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := testPCMPlan()
		cluster := testPCMCluster(testMKVSimpleBlock(2, 0, true, []byte{0, 0}))
		size := int64(len(cluster))
		p.segments = []mkvSegment{{end: size}, {start: size, end: 2 * size}}
		p.source = "https://example.invalid/pcm.mkv"
		release := make(chan struct{})
		var requests int
		p.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			requests++
			<-release
			return &http.Response{StatusCode: http.StatusPartialContent, Body: io.NopCloser(bytes.NewReader(cluster)), Request: r}, nil
		})}
		read := func(ctx context.Context, i int) <-chan error {
			done := make(chan error, 1)
			go func() {
				_, err := p.remuxSegment(ctx, i)
				done <- err
			}()
			return done
		}
		ctx, abandon := context.WithCancel(t.Context())
		first := read(ctx, 1)
		synctest.Wait()
		same := read(t.Context(), 1)
		ctx, cancel := context.WithCancel(t.Context())
		other := read(ctx, 0)
		synctest.Wait()
		abandon()
		if err := <-first; !errors.Is(err, context.Canceled) {
			t.Errorf("取消同片请求返回 %v", err)
		}
		cancel()
		if err := <-other; !errors.Is(err, context.Canceled) {
			t.Errorf("取消排队分片返回 %v", err)
		}
		close(release)
		if err := <-same; err != nil || requests != 1 {
			t.Fatalf("应只下载一次，实际 %d 次，错误 %v", requests, err)
		}
		stopped := make(chan struct{})
		p.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			close(stopped)
			return nil, r.Context().Err()
		})
		ctx, cancel = context.WithCancel(t.Context())
		last := read(ctx, 0)
		synctest.Wait()
		cancel()
		if err := <-last; !errors.Is(err, context.Canceled) {
			t.Errorf("取消最后一个请求返回 %v", err)
		}
		synctest.Wait()
		select {
		case <-stopped:
		default:
			t.Error("最后一个请求取消后仍在下载")
		}
	})
}

func TestMKVPCMVerbatimFLACBitExactRoundTrip(t *testing.T) {
	t.Parallel()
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
				"-f", "lavfi", "-i", "testsrc2=size=160x120:rate=24:duration=7",
				"-f", "lavfi", "-i", "sine=frequency=440:sample_rate="+tc.rate+":duration=7",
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

			if len(plan.segments) < 2 {
				t.Fatal("预期至少两个分片")
			}
			segments := make([][]byte, len(plan.segments)+1)
			segments[0] = plan.initMP4
			for i := len(plan.segments) - 1; i >= 0; i-- {
				seg, err := plan.remuxSegment(context.Background(), i)
				if err != nil {
					t.Fatalf("remuxSegment(%d): %v", i, err)
				}
				segments[i+1] = seg
			}
			if err := os.WriteFile(fmp4Path, bytes.Join(segments, nil), 0o600); err != nil {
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
