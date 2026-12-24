//go:build darwin && !ios

package media

import (
	"bytes"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

// The system gives a picture of a video within the size asked, and an error
// for a file that is not one.
func TestFileThumbnail(t *testing.T) {
	t.Parallel()
	path, err := filepath.Abs("../../cmd/hevcdiag/testdata/std_hevc_720p.mp4")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := FileThumbnail(path, 640)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width != 640 || cfg.Height != 360 {
		t.Fatalf("a %dx%d picture, %v; want 640x360", cfg.Width, cfg.Height, err)
	}

	bad := filepath.Join(t.TempDir(), "bad.mp4")
	if err := os.WriteFile(bad, []byte("not really a video"), 0o644); err != nil {
		t.Fatal(err)
	}
	if raw, err := FileThumbnail(bad, 640); err == nil {
		t.Fatalf("a %d byte picture of what is not a video", len(raw))
	}
}
