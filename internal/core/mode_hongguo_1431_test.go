package core

import (
	"net/http"
	"strings"
	"testing"

	"douyin/internal/hg"
	"douyin/internal/media"
)

// On a device without an HEVC decoder a drama in HEVC alone says so instead of
// playing its sound over black, and one with H.264 plays that (#1431, #1088).
func TestHongguoWithoutAnHEVCDecoder1431(t *testing.T) {
	cdn := fakeCDN(t)
	hevc := hg.Stream{Definition: "1080p", Codec: "bytevc1", URL: cdn.URL + "/ok/1080.mp4", Width: 1080, Height: 1920}
	avc := hg.Stream{Definition: "540p", Codec: "h264", URL: cdn.URL + "/ok/540.mp4", Width: 540, Height: 960}
	svc := &fakeHGMultiSeasonService{cdn: cdn.URL, episodesByID: map[string][]hg.Episode{"777": {{ID: "ep1", Index: 1}}}}
	swap(t, &newHGService, func(hg.Config) (hg.Service, error) { return svc, nil })
	t.Cleanup(func() { media.SetHEVC(true) })
	req := PlayRequest{Source: ModeHongguo, ID: "777", Quality: "1080p"}

	svc.streams = []hg.Stream{hevc, avc}
	if _, body := playAndFetch(t, startCore(t, Config{}), req); body != "FAKE-VIDEO:/ok/1080.mp4" {
		t.Fatalf("with a decoder: %q, want the 1080p asked for", body)
	}

	c := startCore(t, Config{NoHEVC: true})
	s, body := playAndFetch(t, c, req)
	if body != "FAKE-VIDEO:/ok/540.mp4" || len(s.Qualities) != 1 {
		t.Fatalf("without one: %q, qualities %+v, want the H.264 stream alone", body, s.Qualities)
	}
	svc.streams = []hg.Stream{hevc}
	var env struct{ Error Error }
	if st := call(t, c, "POST", "/api/v1/play", req, &env); st != http.StatusNotImplemented || !strings.Contains(env.Error.Message, "HEVC") {
		t.Fatalf("HEVC alone: HTTP %d %+v", st, env.Error)
	}
}
