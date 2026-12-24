package media

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestExposeProxyDASHPlaysWithBothTracksInFFmpeg hands a 哔哩哔哩-style
// split DASH stream (ftyp, moov, sidx; a Referer the CDN insists on) to
// libavformat, which mpv, IINA, mpv.net and MPC-HC read HLS with, as
// 外部播放 hands it to them (#201): the picture and the sound both come
// through from where the built-in player stopped. Split HLS renditions do
// not: from -ss 2, 4 or 6 ffmpeg 9.0.2 decoded 1 or 2 video frames and no
// audio of them (measured 2026-12-05), so H.264 and AAC go muxed; a track
// the muxer cannot carry falls back to split, which plays from the start.
func TestExposeProxyDASHPlaysWithBothTracksInFFmpeg(t *testing.T) {
	t.Parallel()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found in PATH")
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe not found in PATH")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command(ffmpeg, append([]string{"-loglevel", "error", "-y"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg %v: %v\n%s", args, err, out)
		}
	}
	dash := []string{"-movflags", "+dash+global_sidx", "-f", "mp4"}
	run(append([]string{"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25", "-t", "12", "-c:v", "libx264", "-g", "50",
		"-keyint_min", "50", "-sc_threshold", "0", "-pix_fmt", "yuv420p", "-an"}, append(dash, filepath.Join(dir, "v.m4s"))...)...)
	for name, codec := range map[string]string{"aac.m4s": "aac", "flac.m4s": "flac"} {
		run(append([]string{"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-t", "12", "-c:a", codec,
			"-frag_duration", "2000000"}, append(dash, filepath.Join(dir, name))...)...)
	}

	const referer = "https://www.bilibili.com"
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Referer") != referer {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		f, err := os.Open(filepath.Join(dir, filepath.Base(r.URL.Path)))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		http.ServeContent(w, r, "x.m4s", time.Time{}, f)
	}))
	defer cdn.Close()

	for _, tc := range []struct {
		audio, codecs, wantAudio string
		muxed                    bool
		from                     string
	}{
		{"aac.m4s", "mp4a.40.2", "aac", true, "6"},
		{"flac.m4s", "fLaC", "flac", false, "0"},
	} {
		t.Run(tc.wantAudio, func(t *testing.T) {
			src := &DASHSource{
				Video:    DASHTrack{URLs: []string{cdn.URL + "/v.m4s"}, Codecs: "avc1.64001e", Width: 640, Height: 360, Bandwidth: 800_000},
				Audio:    &DASHTrack{URLs: []string{cdn.URL + "/" + tc.audio}, Codecs: tc.codecs, Bandwidth: 128_000},
				Duration: 12 * time.Second,
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			u, release, err := ExposeProxy(ctx, src.Video.URLs[0], StreamOptions{Client: cdn.Client(), Headers: map[string]string{"Referer": referer}, DASH: src}, true)
			if err != nil {
				t.Fatalf("ExposeProxy: %v", err)
			}
			defer release()
			if src.ForceMuxedFMP4 {
				t.Fatal("ExposeProxy changed the caller's DASHSource")
			}

			out, err := exec.Command(ffprobe, "-v", "error", "-show_entries", "stream=codec_type,codec_name", "-show_entries", "format=nb_programs", "-of", "json", u).CombinedOutput()
			if err != nil {
				t.Fatalf("ffprobe: %v\n%s", err, out)
			}
			var probe struct {
				Streams []struct {
					CodecType string `json:"codec_type"`
					CodecName string `json:"codec_name"`
				} `json:"streams"`
			}
			if err := json.Unmarshal(out, &probe); err != nil {
				t.Fatalf("ffprobe json: %v\n%s", err, out)
			}
			kinds := map[string]bool{}
			for _, s := range probe.Streams {
				kinds[s.CodecType+":"+s.CodecName] = true
			}
			if !kinds["video:h264"] || !kinds["audio:"+tc.wantAudio] {
				t.Fatalf("streams = %s, want h264 video and %s audio", out, tc.wantAudio)
			}
			master, err := http.Get(u)
			if err != nil {
				t.Fatal(err)
			}
			body := make([]byte, 4096)
			n, _ := master.Body.Read(body)
			master.Body.Close()
			if split := strings.Contains(string(body[:n]), "#EXT-X-MEDIA:TYPE=AUDIO"); split == tc.muxed {
				t.Fatalf("muxed = %v, want %v:\n%s", !split, tc.muxed, body[:n])
			}

			// Decode 2 s from tc.from, as mpv --start would: both tracks
			// give their frames there.
			out, err = exec.Command(ffmpeg, "-v", "error", "-ss", tc.from, "-i", u, "-t", "2",
				"-map", "0:v:0", "-map", "0:a:0", "-f", "framemd5", "-").CombinedOutput()
			if err != nil {
				t.Fatalf("ffmpeg decode from %s s: %v\n%s", tc.from, err, out)
			}
			video, audio := strings.Count(string(out), "\n0,"), strings.Count(string(out), "\n1,")
			if video < 45 || audio < 20 {
				t.Fatalf("decoded %d video and %d audio frames in 2 s from %s s, want ~50 and more than 20", video, audio, tc.from)
			}
		})
	}
}
