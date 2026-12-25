package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"douyin/internal/media"
)

// 插件视频软件解码 (#1441) reaches a plugin's on-demand video, never a live
// stream or a sound, and is kept with the settings. Not parallel: the switch
// is the process's.
func TestPluginSoftDecode1441(t *testing.T) {
	t.Cleanup(func() { pluginSoftDecodeNow.Store(false) })
	var got media.StreamOptions
	a := &app{openPluginStream: func(_ context.Context, _ string, opts media.StreamOptions, _ bool) (players, error) {
		got = opts
		return players{}, nil
	}}
	open := func(url, kind string, live, audioCard bool) bool {
		t.Helper()
		if _, err := a.openPluginResolvedStream(t.Context(), url, kind, live, audioCard, media.StreamOptions{}, false); err != nil {
			t.Fatal(err)
		}
		return got.SoftwareDecode
	}
	const mp4 = "http://nas:8096/Videos/1/stream.mp4?Static=true"
	if open(mp4, "mp4", false, false) {
		t.Fatal("software decoding without the switch")
	}
	pluginSoftDecodeNow.Store(true)
	if !open(mp4, "mp4", false, false) {
		t.Fatal("the switch does not reach an on-demand MP4")
	}
	if open("https://live.example.com/a.flv", "", true, false) || open("https://pod.example.com/ep.mp4", "mp4", false, true) {
		t.Fatal("a live stream or a sound took software decoding")
	}
}

// The line tells a decoder that gives pictures late, the window drawing on
// time, from a window that draws late.
func TestPictureCadence1441(t *testing.T) {
	t.Parallel()
	run := func(frame time.Duration, picture func(at time.Duration) uint64) string {
		var p pictureCadence
		start := time.Unix(100, 0)
		for at := time.Duration(0); at < 6*time.Second; at += frame {
			if line := p.note(start.Add(at), true, picture(at), at); line != "" {
				return line
			}
		}
		t.Fatal("no line in 6 s of playing")
		return ""
	}
	smooth := func(at time.Duration) uint64 { return uint64(at / (40 * time.Millisecond)) }
	late := func(at time.Duration) uint64 { return uint64(at / (120 * time.Millisecond)) }
	for _, tc := range []struct{ name, line, pictures, frames string }{
		{"smooth", run(10*time.Millisecond, smooth), "25.0 pictures/s", "window frames ≤20:500 "},
		{"late decoder", run(10*time.Millisecond, late), ">105:4", "window frames ≤20:500 "},
		{"late window", run(120*time.Millisecond, smooth), ">105:4", "window frames ≤20:0 "},
	} {
		if !strings.Contains(tc.line, tc.pictures) || !strings.Contains(tc.line, tc.frames) {
			t.Errorf("%s: %s", tc.name, tc.line)
		}
	}
	var p pictureCadence
	p.note(time.Unix(0, 0), true, 1, 0)
	p.note(time.Unix(4, 0), false, 1, 0) // a pause or buffering
	if line := p.note(time.Unix(9, 0), true, 1, 0); line != "" {
		t.Errorf("a pause counted as a gap: %s", line)
	}
	if line := p.note(time.Unix(15, 0), true, 2, time.Minute); line != "" {
		t.Errorf("a seek counted as playing: %s", line)
	}
}
