//go:build (darwin && !ios) || windows

package media

import (
	"bytes"
	"math"
	"os/exec"
	"testing"
)

// cutterLog is the cutter after the boost: it keeps what it is given.
type cutterLog struct {
	frames []flvFrame
	broken int
}

func (c *cutterLog) add(f flvFrame, _ frameReader) (bool, error) {
	c.frames = append(c.frames, f)
	return false, nil
}

func (c *cutterLog) broke() { c.broken++ }

type audioTracks struct{ a *InitTrackMeta }

func (t audioTracks) next() (flvFrame, error)               { panic("not read") }
func (t audioTracks) tracks() (video, audio *InitTrackMeta) { return nil, t.a }

// boostFixture is ffmpeg's AAC-LC of 3 s, 48 kHz stereo: silence, then from
// 1.000 s a 997 Hz tone at amp, as a live stream's frames, 1024 samples apart.
func boostFixture(t *testing.T, amp string, encoder ...string) (*InitTrackMeta, []flvFrame) {
	t.Helper()
	if encoder == nil {
		encoder = []string{"-c:a", "aac", "-b:a", "192k"}
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	tone := "if(gte(t\\,1)\\," + amp + "*sin(2*PI*997*t)\\,0)"
	args := append([]string{"-v", "error", "-f", "lavfi", "-i", "aevalsrc=" + tone + "|" + tone + ":s=48000:d=3"}, encoder...)
	flv, err := exec.Command("ffmpeg", append(args, "-f", "flv", "pipe:1")...).Output()
	if err != nil {
		t.Fatalf("ffmpeg: %v", err)
	}
	d, err := openFLVReader(bytes.NewReader(flv))
	if err != nil {
		t.Fatal(err)
	}
	var frames []flvFrame
	for {
		f, err := d.next()
		if err != nil {
			break
		}
		frames = append(frames, f)
	}
	_, meta := d.tracks()
	if meta == nil || len(frames) < 50 {
		t.Fatalf("%d frames of AAC", len(frames))
	}
	return meta, frames
}

// onsetMS decodes frames as one stream and returns when the tone starts, on
// the frames' own clock, and the tone's RMS and peak after it.
func onsetMS(t *testing.T, meta *InitTrackMeta, frames []flvFrame) (at, rms, peak float64) {
	t.Helper()
	asc := [2]byte{mpeg4ObjectAACLC<<3 | meta.SampleRateIndex>>1, meta.SampleRateIndex<<7 | meta.ChannelConfig<<3}
	codec, _, err := newAACCodec(asc, 48000, 2, hasSBR(meta))
	if err != nil {
		t.Fatal(err)
	}
	defer codec.dispose()
	var pcm []float32
	for _, f := range frames {
		got, err := codec.decode(f.data)
		if err != nil {
			t.Fatal(err)
		}
		pcm = append(pcm, got...)
	}
	onset := -1
	for i := 0; i < len(pcm); i += 2 {
		if math.Abs(float64(pcm[i])) > 0.02 {
			onset = i / 2
			break
		}
	}
	if onset < 0 {
		t.Fatal("no tone decoded")
	}
	var sum float64
	n := 0
	for i := 2 * (onset + 4800); i < len(pcm)-2*4800; i += 2 { // its steady middle
		v := float64(pcm[i])
		sum += v * v
		peak = max(peak, math.Abs(v))
		n++
	}
	return float64(frames[0].dts) + float64(onset)*1000/48000, math.Sqrt(sum / float64(n)), peak
}

// #778: the boost raises the sound by its gain, keeps each packet at the time
// of the sound it holds, so the tone starts when it did, and passes the
// sound untouched until a boost over 1 is asked for.
func TestLiveBoostRaisesAACInStep(t *testing.T) {
	t.Parallel()
	meta, frames := boostFixture(t, "0.1")
	inAt, inRMS, _ := onsetMS(t, meta, frames)
	tracks := audioTracks{meta}

	for _, tc := range []struct {
		name   string
		from   int // the frame the boost is asked for at
		boost  float64
		gainDB float64
	}{
		{"untouched", 0, 1, 0},
		{"from the start", 0, 2, 6.02},
		{"asked for mid-stream", 30, 2, 6.02},
		{"300%", 0, 3, 9.54},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &flvPlan{live: true}
			log := &cutterLog{}
			cut, done := boostLive(p, log)
			defer done()
			for i, f := range frames {
				if i == tc.from {
					p.setBoost(tc.boost)
				}
				if _, err := cut.add(f, tracks); err != nil {
					t.Fatal(err)
				}
			}
			out := log.frames
			if tc.boost <= 1 {
				if len(out) != len(frames) || &out[10].data[0] != &frames[10].data[0] {
					t.Fatalf("passed %d of %d frames, or not as they were", len(out), len(frames))
				}
				return
			}
			for i := 1; i < len(out); i++ {
				if d := out[i].dts - out[i-1].dts; d <= 0 || d > 23 {
					t.Fatalf("frame %d at %d ms after %d ms: the sound's times break", i, out[i].dts, out[i-1].dts)
				}
			}
			at, rms, peak := onsetMS(t, meta, out)
			gain := 20 * math.Log10(rms/inRMS)
			t.Logf("%d frames in, %d out; tone at %.2f ms (was %.2f), %+.2f dB, peak %.3f", len(frames), len(out), at, inAt, gain, peak)
			if math.Abs(at-inAt) > 2 {
				t.Errorf("tone starts at %.2f ms, was %.2f: the sound left the picture", at, inAt)
			}
			if math.Abs(gain-tc.gainDB) > 0.5 {
				t.Errorf("gain %+.2f dB, want %+.2f", gain, tc.gainDB)
			}
			if peak > loudnessLimiterMax {
				t.Errorf("peak %.3f past the limiter", peak)
			}
		})
	}
}

// #778: a loud stream at 300% is held under full scale, re-encoded and all,
// so turning it up never clips.
func TestLiveBoostLimitsLoudAAC(t *testing.T) {
	t.Parallel()
	meta, frames := boostFixture(t, "0.8")
	p := &flvPlan{live: true}
	p.setBoost(3)
	log := &cutterLog{}
	cut, done := boostLive(p, log)
	defer done()
	for _, f := range frames {
		if _, err := cut.add(f, audioTracks{meta}); err != nil {
			t.Fatal(err)
		}
	}
	_, _, peak := onsetMS(t, meta, log.frames)
	t.Logf("0.8 at 300%%: peak %.3f", peak)
	if peak >= 1 {
		t.Fatalf("peak %.3f: clipped", peak)
	}
}

// #778: a room that reconnects while boosted starts its new connection's
// sound afresh, boosted as before.
func TestLiveBoostAcrossReconnect(t *testing.T) {
	t.Parallel()
	meta, frames := boostFixture(t, "0.1")
	_, inRMS, _ := onsetMS(t, meta, frames)
	p := &flvPlan{live: true}
	p.setBoost(2)
	log := &cutterLog{}
	cut, done := boostLive(p, log)
	defer done()
	for i, f := range frames {
		if i == 40 {
			cut.broke()
		}
		if _, err := cut.add(f, audioTracks{meta}); err != nil {
			t.Fatal(err)
		}
	}
	if log.broken != 1 {
		t.Fatalf("the cutter saw %d breaks, want 1", log.broken)
	}
	var after []flvFrame
	for _, f := range log.frames {
		if f.dts >= frames[40].dts {
			after = append(after, f)
		}
	}
	_, rms, _ := onsetMS(t, meta, after)
	if g := 20 * math.Log10(rms/inRMS); math.Abs(g-6.02) > 0.5 {
		t.Fatalf("after the reconnect %+.2f dB, want +6.02", g)
	}
}

// #1289: a room whose SEI tells it is quiet plays as loud as on the web, in
// step with its picture, and one 2 dB off passes untouched.
func TestLiveBoostRaisesAQuietRoom(t *testing.T) {
	t.Parallel()
	meta, frames := boostFixture(t, "0.02")
	inAt, inRMS, _ := onsetMS(t, meta, frames)
	video := &InitTrackMeta{Codec: "avc", NALLengthSize: 4}
	for _, tc := range []struct {
		lufs   string
		gainDB float64
	}{{"-35.3", 20}, {"-17.3", 0}} {
		p := &flvPlan{live: true}
		log := &cutterLog{}
		cut, done := boostLive(p, log)
		defer done()
		p.hearLevel(flvFrame{video: true, data: levelSEI("avc", `{"loudness":{"windowLoudness":`+tc.lufs+`}}`)}, liveTracks{video, meta})
		for _, f := range frames {
			if _, err := cut.add(f, liveTracks{video, meta}); err != nil {
				t.Fatal(err)
			}
		}
		if tc.gainDB == 0 {
			if len(log.frames) != len(frames) || &log.frames[10].data[0] != &frames[10].data[0] {
				t.Errorf("%s LUFS: the sound was encoded again", tc.lufs)
			}
			continue
		}
		at, rms, peak := onsetMS(t, meta, log.frames)
		gain := 20 * math.Log10(rms/inRMS)
		t.Logf("%s LUFS: %+.2f dB, peak %.3f, tone at %.2f ms (was %.2f)", tc.lufs, gain, peak, at, inAt)
		if math.Abs(gain-tc.gainDB) > 0.5 || math.Abs(at-inAt) > 25 {
			t.Errorf("want %+.2f dB, in step", tc.gainDB)
		}
	}
}
