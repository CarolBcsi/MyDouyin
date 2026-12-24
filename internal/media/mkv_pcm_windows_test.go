package media

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// #1354: Media Foundation stamps the sound of a FLAC frame one frame late, so
// an MKV's PCM comes after its picture by as much as a frame is long.
func TestWindowsMKVPCMKeepsWithThePicture(t *testing.T) {
	t.Parallel()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg required to generate an MKV")
	}
	dir := t.TempDir()
	clip := filepath.Join(dir, "pcm.mkv")
	if out, err := exec.CommandContext(t.Context(), ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=160x90:r=24:d=3",
		"-f", "lavfi", "-i", "aevalsrc=0.5*sin(2*PI*1000*t)*gte(t\\,1):s=48000:d=3", "-ac", "2", "-c:v", "libx264", "-c:a", "pcm_s24le", clip).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v: %s", err, out)
	}
	srv := serveMKVFile(t, clip)
	defer srv.Close()
	head, err := os.ReadFile(clip)
	if err != nil {
		t.Fatal(err)
	}
	p, err := newMKVPlan(t.Context(), t.Context(), srv.Client(), srv.URL, nil, head, int64(len(head)))
	if err != nil {
		t.Fatal(err)
	}
	movie := append([]byte(nil), p.initMP4...)
	for i := range p.segments {
		seg, err := p.remuxSegment(t.Context(), i)
		if err != nil {
			t.Fatal(err)
		}
		movie = append(movie, seg...)
	}
	out := filepath.Join(dir, "pcm.mp4")
	if err := os.WriteFile(out, movie, 0o600); err != nil {
		t.Fatal(err)
	}
	loud := time.Duration(-1)
	if err := decodeSubtitlePCM(t.Context(), out, 0, func(at time.Duration, pcm []int16) bool {
		for i, x := range pcm {
			if x > 3000 || x < -3000 {
				loud = at + time.Duration(i)*time.Second/SubtitleSampleRate
				return false
			}
		}
		return true
	}); err != nil {
		t.Fatal(err)
	}
	if late := loud - time.Second; late < -30*time.Millisecond || late > 30*time.Millisecond {
		t.Fatalf("the sound of 1 s comes at %v", loud)
	}
}
