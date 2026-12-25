package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"douyin/internal/hg"
)

// #1511: the clock runs on while the picture stands. Each thing is tried in
// turn until pictures come again; a clock that waits for data, a window that
// draws nothing, and a video paused or seeking try none.
func TestFrozenPictureTriesInTurn1511(t *testing.T) {
	t.Parallel()
	const frame = 100 * time.Millisecond
	type phase struct {
		frames   int
		every    time.Duration // between frames of the window
		clock    time.Duration // the clock moves by, each
		pictures uint64        // new ones, each
		idle     bool          // paused, seeking, out of sight
	}
	play := phase{frames: 100, every: frame, clock: frame, pictures: 3}
	freeze := func(d time.Duration) phase { return phase{frames: int(d / frame), every: frame, clock: frame} }
	for _, tc := range []struct {
		name   string
		phases []phase
		want   []int
	}{
		{"plays", []phase{play}, nil},
		{"a short hitch", []phase{play, freeze(1500 * time.Millisecond), play}, nil},
		{"a nudge is enough", []phase{play, freeze(2100 * time.Millisecond), play}, []int{thawNudge}},
		{"freezes for good", []phase{play, freeze(30 * time.Second)}, []int{thawNudge, thawSeek, thawReopen}},
		{"freezes again later", []phase{play, freeze(2100 * time.Millisecond), play, freeze(2100 * time.Millisecond), play}, []int{thawNudge, thawNudge}},
		{"key frames only", []phase{play, freeze(2100 * time.Millisecond), {frames: 1, every: frame, clock: frame, pictures: 1}, freeze(3100 * time.Millisecond)}, []int{thawNudge, thawSeek}},
		{"waits for data", []phase{play, {frames: 300, every: frame}}, nil},
		{"window draws nothing", []phase{play, {frames: 10, every: 3 * time.Second, clock: 3 * time.Second}, play}, nil},
		{"paused or seeking", []phase{play, {frames: 300, every: frame, clock: frame, idle: true}, play}, nil},
		{"no picture yet", []phase{freeze(30 * time.Second)}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var f frozenPicture
			now, pos, pictures := time.Unix(1_800_000_000, 0), time.Duration(0), uint64(0)
			var got []int
			for _, ph := range tc.phases {
				for range ph.frames {
					now, pos, pictures = now.Add(ph.every), pos+ph.clock, pictures+ph.pictures
					if try := f.step(now, pos, pictures, !ph.idle); try != 0 {
						got = append(got, try)
					}
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("tried %v, want %v", got, tc.want)
			}
		})
	}
}

// #1511: an episode whose picture stays frozen opens again where it was, with
// the address it had; frozen again soon after, with Source Reader, for that
// episode only.
func TestHGFrozenPictureOpensAgain1511(t *testing.T) {
	t.Parallel()
	svc := &playerStubHGService{resolveFn: func(_ context.Context, id string) (hg.Playback, error) {
		return hg.Playback{EpisodeID: id, Duration: 2 * time.Minute, ExpiresAt: time.Now().Add(time.Hour), Streams: []hg.Stream{{
			Definition: "1080p", Codec: "h264", URL: "https://cdn.example/" + id + ".mp4",
		}}}, nil
	}}
	a, tt, _, _ := newHGPlayerTestEnv(t, svc, 2*time.Minute)
	a.switchMode(modeHongguo)
	a.hgOpenPlayer(hg.Series{ID: "s", Title: "测试剧"}, []hg.Episode{{ID: "e1", Index: 1}, {ID: "e2", Index: 2}}, 0)
	hp := a.hg.player
	var was *fakeHGVideoPlayer
	playing := func() *fakeHGVideoPlayer {
		t.Helper()
		waitUntil(t, a, tt, "episode playing", func() bool {
			p, ok := hp.pl.vp.(*fakeHGVideoPlayer)
			return ok && p != was && p.Playing() && !hp.loading
		})
		was = hp.pl.vp.(*fakeHGVideoPlayer)
		return was
	}
	freeze := func(at time.Duration) {
		hp.readerRetry = new(0) // as Media Engine leaves it on Windows
		was.setPos(at)
		was.setErr(errPictureFrozen)
		tt.Frame()
		if tt.HasText("重试") {
			t.Fatalf("an error flashes before it opens again: %q", tt.Texts())
		}
	}
	if p := playing(); p.opts.SourceReader {
		t.Fatal("opened with Source Reader")
	}
	freeze(40 * time.Second)
	if p := playing(); p.opts.SourceReader || p.Position() != 40*time.Second {
		t.Fatalf("after one freeze: Source Reader %v at %v, want Media Engine at 40s", p.opts.SourceReader, p.Position())
	}
	freeze(50 * time.Second)
	if p := playing(); !p.opts.SourceReader || p.Position() != 50*time.Second {
		t.Fatalf("frozen again: Source Reader %v at %v, want it at 50s", p.opts.SourceReader, p.Position())
	}
	if n := svc.resolveCount("e1"); n != 1 {
		t.Fatalf("resolved %d times, want 1", n)
	}
	a.hgPlayEpisode(1)
	if p := playing(); p.opts.SourceReader || a.hgSourceReader {
		t.Fatal("the next episode kept Source Reader")
	}
	hp.frozenAt = hp.frozenAt.Add(-hgFrozenAgain)
	freeze(30 * time.Second)
	if p := playing(); p.opts.SourceReader {
		t.Fatal("a freeze long after the last went to Source Reader")
	}
}
