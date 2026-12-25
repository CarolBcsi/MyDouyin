package media

import (
	"bytes"
	"testing"
)

// liveTSFrames checks that ts is one continuous stream, its packet counters
// never skipping and its picture's clock always going on by a frame or so,
// and returns the frames in it and the stream types it declares.
func liveTSFrames(t *testing.T, ts []byte) (video, audio int, types []byte) {
	t.Helper()
	_, _, types = tsCounts(t, ts)
	next := map[uint16]byte{}
	for p := 0; p < len(ts); p += tsPacketSize {
		pid := uint16(ts[p+1]&0x1f)<<8 | uint16(ts[p+2])
		cc := ts[p+3] & 0x0f
		if want, seen := next[pid]; seen && cc != want {
			t.Fatalf("PID %#x at %d: counter %d, want %d", pid, p, cc, want)
		}
		next[pid] = (cc + 1) & 0x0f
	}
	d := &tsReader{r: bytes.NewReader(ts)}
	last := int64(-1)
	for {
		f, err := d.next()
		if err != nil {
			return video, audio, types
		}
		if !f.video {
			audio++
			continue
		}
		if video == 0 && !f.key {
			t.Fatal("does not start with a keyframe")
		}
		if step := f.dts - last; last >= 0 && (step <= 0 || step > 200) {
			t.Fatalf("frame %d is %d ms after the one before", video, step)
		}
		last = f.dts
		video++
	}
}

func TestCopyLiveTS(t *testing.T) {
	for _, tc := range []struct {
		name         string
		video, audio int
		types        []byte
	}{
		{"avc_aac.flv", 200, 346, []byte{tsStreamAVC, tsStreamAAC}},
		{"hevc_aac.flv", 100, 174, []byte{tsStreamHEVC, tsStreamAAC}},
		{"avc_mp3.flv", 100, 155, []byte{tsStreamAVC, tsStreamMP3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ts, again bytes.Buffer
			if err := CopyLiveTS(&ts, bytes.NewReader(readFLVFixture(t, tc.name))); err != nil {
				t.Fatal(err)
			}
			video, audio, types := liveTSFrames(t, ts.Bytes())
			if video != tc.video || audio != tc.audio || !bytes.Equal(types, tc.types) {
				t.Errorf("FLV: %d video, %d audio, types %x", video, audio, types)
			}
			// HLS segments one after another, whose counters and clock start over.
			hls := append(bytes.Clone(ts.Bytes()), ts.Bytes()...)
			if err := CopyLiveTS(&again, bytes.NewReader(hls)); err != nil {
				t.Fatal(err)
			}
			if video, audio, _ = liveTSFrames(t, again.Bytes()); video != 2*tc.video || audio != 2*tc.audio {
				t.Errorf("HLS: %d video, %d audio", video, audio)
			}
		})
	}
}
