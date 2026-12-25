package yt

import "testing"

// The audio of aqz-KE-bpKQ (2026-12-25). SABR refuses its 5.1 AAC with
// sabr.no_audio_selected, and of the stereo 140s the one with voices boosted
// has a few more bits than the plain one.
func TestPickFormatsPlainStereoOverSurroundAndVoiceBoost(t *testing.T) {
	audio := func(itag, channels, bitrate int, xtags string) map[string]any {
		return map[string]any{"itag": float64(itag), "mimeType": `audio/mp4; codecs="mp4a.40.2"`, "lastModified": "1",
			"audioChannels": float64(channels), "bitrate": float64(bitrate), "xtags": xtags}
	}
	formats := parseFormats(map[string]any{"adaptiveFormats": []any{
		audio(258, 6, 389665, ""),
		audio(256, 6, 196702, ""),
		audio(140, 2, 131018, "CgcKAnZiEgEx"),   // vb=1
		audio(140, 2, 130999, "CggKA2RyYxIBMQ"), // drc=1
		audio(140, 2, 130992, ""),
	}})
	_, a := PickFormats(formats, 0, true, false)
	if a == nil || a.Itag != 140 || a.Xtags != "" {
		t.Fatalf("picked %+v, want the plain stereo 140", a)
	}
}
