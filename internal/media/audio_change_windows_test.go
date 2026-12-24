package media

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// #1085: sound that turns from 24 kHz stereo to 48 kHz mono halfway keeps its
// pitch and its length. Source Reader stops converting to the player's format
// there, and what it gave next was played as if it still did.
func TestWindowsAudioDecoderFollowsFormatChange(t *testing.T) {
	t.Parallel()
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg required to generate AAC")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.CommandContext(t.Context(), ffmpeg, append([]string{"-v", "error"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("ffmpeg: %v: %s", err, out)
		}
	}
	tone := func(name, rate, channels string) []byte {
		p := filepath.Join(dir, name)
		run("-f", "lavfi", "-i", "sine=440:r=48000:d=3", "-ar", rate, "-ac", channels, "-c:a", "aac", "-b:a", "64k", p)
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	adts := filepath.Join(dir, "both.aac")
	if err := os.WriteFile(adts, bytes.Join([][]byte{tone("a.aac", "24000", "2"), tone("b.aac", "48000", "1")}, nil), 0o600); err != nil {
		t.Fatal(err)
	}
	clip := filepath.Join(dir, "both.ts")
	run("-i", adts, "-c", "copy", clip)

	dec, err := openAudioDecoder(clip)
	if err != nil {
		t.Fatal(err)
	}
	defer dec.Close()
	var pcm []float32
	for buf := make([]float32, 8192); ; {
		n, err := dec.Read(buf)
		pcm = append(pcm, buf[:n]...)
		if err != nil {
			break
		}
	}
	if s := float64(len(pcm)/2) / sampleRate; s < 5.5 || s > 6.5 {
		t.Fatalf("decoded %.2f s of 6 s", s)
	}
	for _, half := range [][2]int{{1, 2}, {4, 5}} { // seconds
		for ch := range 2 {
			crossings := 0
			for i := half[0]*sampleRate + 1; i < half[1]*sampleRate; i++ {
				if pcm[2*(i-1)+ch] < 0 && pcm[2*i+ch] >= 0 {
					crossings++
				}
			}
			if crossings < 435 || crossings > 445 {
				t.Errorf("second %d, channel %d plays at %d Hz, want 440", half[0], ch, crossings)
			}
		}
	}
}

// The sample a change comes with is left out where it is not float32: 16-bit
// PCM read as such is a loud burst.
func TestWindowsAudioSamplesLeavesOutOtherFormats(t *testing.T) {
	t.Parallel()
	if got := audioSamples(nil, []byte{0xff, 0x7f, 0xff, 0x7f, 0xff, 0x7f, 0xff, 0x7f}, 0, 48000); len(got) != 0 {
		t.Fatalf("got %v, want nothing", got)
	}
}
