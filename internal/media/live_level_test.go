package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"strings"
	"testing"
)

type liveTracks struct{ v, a *InitTrackMeta }

func (t liveTracks) next() (flvFrame, error)               { return flvFrame{}, ErrNeedsExternalPlayer }
func (t liveTracks) tracks() (video, audio *InitTrackMeta) { return t.v, t.a }

// levelSEI is a picture with body in a message of type 100, as Douyin sends
// it, after one of another type and before the picture itself.
func levelSEI(codec, body string) []byte {
	msg := []byte{1, 2, 0, 0, 100}
	n := len(body) + 16
	for ; n >= 255; n -= 255 {
		msg = append(msg, 255)
	}
	msg = append(append(append(msg, byte(n)), "0123456789abcdef"...), body...)
	msg = append(msg, 0x80)
	var esc []byte
	for i, b := range msg { // emulation prevention
		if i >= 2 && msg[i-1] == 0 && msg[i-2] == 0 && b <= 3 {
			esc = append(esc, 3)
		}
		esc = append(esc, b)
	}
	head, picture := []byte{6}, []byte{0x65, 1, 2, 3}
	if codec == "hevc" {
		head, picture = []byte{39 << 1, 1}, []byte{19 << 1, 1, 2, 3}
	}
	var out []byte
	for _, nal := range [][]byte{append(head, esc...), picture} {
		out = append(binary.BigEndian.AppendUint32(out, uint32(len(nal))), nal...)
	}
	return out
}

// The two forms rooms on air sent it in on 2026-12-25.
func TestSEILoudness(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, codec, body string
		want              float64
		ok                bool
	}{
		{"numbers", "avc", `{"audio_loudness":{"integrated_source_loudness":-23.695430755615234,"momentaryLoudness":-34.365230560302734,"windowLoudness":-35.10129928588867,"windowPeak":0.10297705233097076},"pad":"` + strings.Repeat("x", 300) + `"}`, -35.10129928588867, true},
		{"strings", "hevc", `{"loudness":{"windowLoudness":"-26.44","sourcePeak":"-2.94","momentaryLoudness":"-25.81"}}`, -26.44, true},
		{"none", "avc", `{"canvas":{"w":1}}`, 0, false},
		{"not a number", "avc", `{"loudness":{"windowLoudness":"-inf"}}`, 0, false},
		{"not JSON", "avc", `}{`, 0, false},
	} {
		got, ok := seiLoudness(levelSEI(tc.codec, tc.body), &InitTrackMeta{Codec: tc.codec, NALLengthSize: 4})
		if got != tc.want && tc.ok || ok != tc.ok {
			t.Errorf("%s: %v, %v; want %v, %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
	whole := levelSEI("avc", `{"loudness":{"windowLoudness":-30}}`)
	for n := range whole { // a cut frame is no loudness, and no panic
		seiLoudness(whole[:n], &InitTrackMeta{Codec: "avc", NALLengthSize: 4})
	}
}

// What the web's player did to a tone at these levels, measured; and it turns
// no room down here.
func TestLiveLevelGain(t *testing.T) {
	t.Parallel()
	for lufs, db := range map[float64]float64{-6: 0, -15: 0, -18: 2.7, -24: 8.7, -30: 14.7, -36: 20.7, -45: 20.7} {
		if got := linearToDB(liveLevelGain(lufs)); math.Abs(got-db) > 0.05 {
			t.Errorf("a room at %v LUFS plays %+.2f dB, want %+.1f", lufs, got, db)
		}
	}
}

// Android's player finds the gain in the playlist (#1289). A room gone silent
// keeps it.
func TestLivePlaylistTellsTheGain(t *testing.T) {
	old := liveLevelInPlaylist
	t.Cleanup(func() { liveLevelInPlaylist = old })
	video := &InitTrackMeta{Codec: "avc", NALLengthSize: 4}
	p := &flvPlan{ctx: context.Background(), live: true, grew: make(chan struct{})}
	var pending []flvFrame
	for _, lufs := range []float64{-25.3, -70} {
		pending = append(pending, flvFrame{video: true, data: levelSEI("avc", fmt.Sprintf(`{"loudness":{"windowLoudness":%v}}`, lufs))})
	}
	p.follow(nopCutter{}, liveTracks{video, nil}, pending, io.NopCloser(bytes.NewReader(nil)), true)
	liveLevelInPlaylist = false
	if got := p.playlist(false); strings.Contains(got, liveLevelTag) {
		t.Errorf("a player that is handed louder segments is told too:\n%s", got)
	}
	liveLevelInPlaylist = true
	if got := p.playlist(false); !strings.Contains(got, "\n"+liveLevelTag+"3.162\n") {
		t.Errorf("no gain of 10 dB in:\n%s", got)
	}
}

type nopCutter struct{}

func (nopCutter) add(flvFrame, frameReader) (bool, error) { return false, nil }
func (nopCutter) broke()                                  {}
