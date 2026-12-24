package media

import (
	"bytes"
	"slices"
	"testing"
)

// withAACLevel is an AAC frame with an ID_FIL telling a program reference
// level added, first or before its ID_END.
func withAACLevel(t *testing.T, frame []byte, level byte, first bool) []byte {
	t.Helper()
	var bits []byte
	for _, b := range frame {
		for i := 7; i >= 0; i-- {
			bits = append(bits, b>>i&1)
		}
	}
	// ID_FIL of 3 bytes: the type, flags for a level alone, the level and its
	// reserved bit, and a gain of 0 dB.
	var fil []byte
	for _, f := range [][2]int{{6, 3}, {3, 4}, {0xb, 4}, {1, 4}, {int(level), 7}, {0, 1}, {0, 8}} {
		for i := f[1] - 1; i >= 0; i-- {
			fil = append(fil, byte(f[0]>>i&1))
		}
	}
	at := 0
	if !first {
		at = bytes.LastIndexByte(bits, 1) - 2
		if !bytes.Equal(bits[at:at+3], []byte{1, 1, 1}) {
			t.Fatal("the frame does not end in ID_END")
		}
		bits = bits[:at+3]
	}
	bits = slices.Insert(bits, at, fil...)
	out := make([]byte, (len(bits)+7)/8)
	for i, b := range bits {
		out[i/8] |= b << (7 - i%8)
	}
	return out
}

// A live room whose AAC tells a program reference level reaches the player
// without it, in the fMP4 and the MPEG-TS alike (#1289): Windows' decoder
// would play one of 0 dBFS 16 dB down.
func TestLiveFLVDropsAACReferenceLevel(t *testing.T) {
	t.Parallel()
	plain := readFLVFixture(t, "avc_aac.flv")
	levels := func(frames []fMP4Sample) (n int) {
		for _, f := range frames {
			if _, level := aacLevelAt(f.Data); level >= 0 {
				n++
			}
		}
		return n
	}
	r, err := openFLVReader(bytes.NewReader(plain))
	if err != nil {
		t.Fatal(err)
	}
	var key flvFrame
	for !key.key {
		if key, err = r.next(); err != nil {
			t.Fatal(err)
		}
	}
	video, audio := r.tracks()
	for name, change := range map[string]func(i int, aac []byte) []byte{
		"none":  func(_ int, aac []byte) []byte { return aac },
		"last":  func(_ int, aac []byte) []byte { return withAACLevel(t, aac, 0, false) },
		"first": func(_ int, aac []byte) []byte { return withAACLevel(t, aac, 124, true) },
	} {
		t.Run(name, func(t *testing.T) {
			var frames, want []fMP4Sample
			_, tags := flvTags(plain)
			for i, tag := range tags {
				if tag.raw[0]&0x1f != flvTagAudio || tag.config {
					continue
				}
				aac := tag.raw[13 : len(tag.raw)-4]
				frames = append(frames, fMP4Sample{Data: change(i, bytes.Clone(aac))})
				want = append(want, fMP4Sample{Data: aac})
			}
			if n := levels(frames); name != "none" && n != len(frames) {
				t.Fatalf("%d of %d frames tell a level", n, len(frames))
			}
			before := make([]int, len(frames))
			for i, f := range frames {
				before[i] = len(f.Data)
			}
			fragments, segments := frames, make([]fMP4Sample, len(frames))
			for i, f := range frames {
				segments[i].Data = bytes.Clone(f.Data)
			}
			cut := newFragCutter(&flvPlan{grew: make(chan struct{})})
			cut.audio, cut.cur = audio, &frag{a: fragments}
			cut.close(400)
			if _, err := (&flvChunk{video: video, audio: audio, v: []fMP4Sample{{Data: key.data, IsSync: true}}, a: segments}).mux(); err != nil {
				t.Fatal(err)
			}
			if n := levels(segments); n != 0 {
				t.Errorf("%d of %d frames of an MPEG-TS still tell a level", n, len(frames))
			}
			if n := levels(frames); n != 0 {
				t.Errorf("%d of %d frames still tell a level", n, len(frames))
			}
			for i, f := range frames {
				if len(f.Data) != before[i] {
					t.Fatalf("frame %d is %d bytes, was %d", i, len(f.Data), before[i])
				}
				if name == "none" && !bytes.Equal(f.Data, want[i].Data) {
					t.Fatalf("frame %d without a level changed", i)
				}
			}
		})
	}

	// A frame or two that only look as if they told one are the sound itself.
	_, tags := flvTags(plain)
	var frames []fMP4Sample
	for _, tag := range tags {
		if tag.raw[0]&0x1f == flvTagAudio && !tag.config && len(frames) < 19 {
			frames = append(frames, fMP4Sample{Data: bytes.Clone(tag.raw[13 : len(tag.raw)-4])})
		}
	}
	for _, i := range []int{4, 11} {
		frames[i].Data = withAACLevel(t, frames[i].Data, 80, false)
	}
	dropAACReferenceLevel(frames)
	if n := levels(frames); n != 2 {
		t.Errorf("changed the odd frames of a segment: %d of 2 left", n)
	}
}
