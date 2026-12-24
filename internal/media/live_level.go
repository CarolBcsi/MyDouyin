package media

import (
	"encoding/json"
	"math"
	"runtime"
	"strconv"
	"strings"
)

// Douyin measures each room's loudness as it goes out and tells it in the
// pictures' SEI. The web's player and the app turn a quiet room up by it: with
// the sound as it is sent, a room at -36 LUFS was 20 dB quieter here (#1289).
//
// The web brings every room to one level, loud ones down too. Here a room is
// only ever turned up, so none gets quieter than it was.
const (
	// What the web's live-volumebalance.js 0.0.18 does at its target of -12
	// LUFS, measured: -15.3 less the room's loudness, up to 20.7 dB.
	liveLevelLUFS       = -15.3
	liveLevelMaxBoostDB = 20.7
)

// liveLevelInPlaylist: the player reads the gain in the playlist and applies
// it, as Android's does to its PCM. It cannot be added to the segments there:
// that takes an AAC encoder.
var liveLevelInPlaylist = runtime.GOOS == "android"

const liveLevelTag = "#EXT-X-MYDOUYIN-GAIN:"

// liveLevelGain is how much louder a room of lufs plays.
func liveLevelGain(lufs float64) float64 {
	return dbToLinear(clamp(liveLevelLUFS-lufs, 0, liveLevelMaxBoostDB))
}

// hearLevel takes the loudness f tells, if it does. A silent room keeps the
// gain it had, so that its noise is not turned up.
func (p *flvPlan) hearLevel(f flvFrame, d frameReader) {
	if !f.video {
		return
	}
	video, _ := d.tracks()
	if lufs, ok := seiLoudness(f.data, video); ok && lufs >= LoudnessSilenceGateDBFS {
		p.level.Store(math.Float64bits(liveLevelGain(lufs)))
	}
}

// levelGain is the room's gain, 1 or more.
func (p *flvPlan) levelGain() float64 { return max(1, math.Float64frombits(p.level.Load())) }

// seiLoudness is the loudness, in LUFS over the server's window, that the SEI
// of a frame tells: a message of type 100 with JSON in it, some as numbers and
// some as strings.
func seiLoudness(frame []byte, video *InitTrackMeta) (lufs float64, ok bool) {
	if video == nil || video.NALLengthSize < 1 {
		return 0, false
	}
	for size := video.NALLengthSize; len(frame) > size; {
		n := 0
		for _, b := range frame[:size] {
			n = n<<8 | int(b)
		}
		frame = frame[size:]
		if n < 2 || n > len(frame) {
			break
		}
		nal := frame[:n]
		frame = frame[n:]
		switch {
		case video.Codec == "hevc" && (nal[0]>>1&63 == 39 || nal[0]>>1&63 == 40):
			nal = nal[2:]
		case video.Codec == "avc" && nal[0]&31 == 6:
			nal = nal[1:]
		default:
			continue
		}
		// Each message: its type and size, in bytes of 255 and one less.
		for b := removeEmulationPrevention(nal); len(b) > 2; {
			var v [2]int
			for i := range v {
				for len(b) > 0 && b[0] == 255 {
					v[i], b = v[i]+255, b[1:]
				}
				if len(b) == 0 {
					break
				}
				v[i], b = v[i]+int(b[0]), b[1:]
			}
			if v[1] > len(b) {
				break
			}
			if v[0] == 100 {
				if lufs, ok := loudnessJSON(string(b[:v[1]])); ok {
					return lufs, true
				}
			}
			b = b[v[1]:]
		}
	}
	return 0, false
}

func loudnessJSON(s string) (float64, bool) {
	from, to := strings.IndexByte(s, '{'), strings.LastIndexByte(s, '}')
	if from < 0 || to < from {
		return 0, false
	}
	type level struct {
		Window json.RawMessage `json:"windowLoudness"`
	}
	var msg struct {
		Loudness *level `json:"loudness"`
		Audio    *level `json:"audio_loudness"`
	}
	if json.Unmarshal([]byte(s[from:to+1]), &msg) != nil {
		return 0, false
	}
	if msg.Loudness == nil {
		msg.Loudness = msg.Audio
	}
	if msg.Loudness == nil {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.Trim(string(msg.Loudness.Window), `"`), 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}
