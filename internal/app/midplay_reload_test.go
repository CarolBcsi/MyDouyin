package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/bili"
)

// #1427: a 4K video slowed down or went black after half an hour, and only
// changing the line or opening it again, which ask B 站 for addresses, helped.
func TestBiliLongVideoGetsNewAddresses(t *testing.T) {
	t.Parallel()
	var asks, encode atomic.Int32
	svc := &stubBiliService{playURLFn: func(_ context.Context, bvid string, cid int64, _ int) (bili.Playback, error) {
		n := asks.Add(1)
		audio := bili.DASHMedia{ID: 30280, URLs: []string{fmt.Sprintf("https://upos-sz-mirrorcos.bilivideo.com/upgcxcode/a.m4s?sig=%d", n)}, InitRange: "0-99", IndexRange: "100-199", Codecs: "mp4a.40.2"}
		video := func(id int, codecs string) *bili.DASHStream {
			return &bili.DASHStream{
				Video: bili.DASHMedia{ID: id, URLs: []string{fmt.Sprintf("https://upos-sz-mirrorcos.bilivideo.com/upgcxcode/%d.m4s?sig=%d", id, n)}, InitRange: "0-99", IndexRange: fmt.Sprintf("100-%d", 199+encode.Load()), Codecs: codecs},
				Audio: &audio,
			}
		}
		return bili.Playback{BVID: bvid, CID: cid, Quality: 120, Duration: 40 * time.Minute, AudioTracks: []bili.DASHMedia{audio},
			DASH: video(120, "hev1.1.6.L153.90"), FallbackDASH: []*bili.DASHStream{video(80, "avc1.640032")}}, nil
	}}
	a, tt, opened := newBiliTestApp(t, svc)
	a.switchMode(modeBili)
	a.biliOpenVideo(bili.Video{BVID: "BV1long1427", CID: 1, Title: "4K"})
	bp := a.bili.player
	playing := func(n int) func() bool {
		return func() bool { return opened.len() == n && bp.pl.vp != nil && !bp.loading }
	}
	waitUntil(t, a, tt, "opened", playing(1))

	refresh := opened.at(0).opts.DASH.Refresh
	if refresh == nil {
		t.Fatal("the proxy cannot ask for addresses")
	}
	before := asks.Load()
	got, err := refresh(t.Context())
	sig := fmt.Sprintf("sig=%d", before+1)
	if err != nil || len(got.Video) == 0 || !strings.Contains(got.Video[0], "/120.m4s?"+sig) || len(got.Audio) == 0 || !strings.Contains(got.Audio[0], "/a.m4s?"+sig) {
		t.Fatalf("addresses anew: %+v, %v", got, err)
	}
	// Another encode's index does not fit the one read.
	encode.Add(1)
	if got, err := refresh(t.Context()); err == nil {
		t.Fatalf("took another file's addresses: %+v", got)
	}

	// The proxy could not help: the video opens again where it stopped.
	play := func(fp *fakeHGVideoPlayer, from, to time.Duration) {
		for at := from; at <= to; at += time.Second {
			fp.mu.Lock()
			fp.pos, fp.seeking = at, false
			fp.mu.Unlock()
			a.biliTick(bp, at, bp.duration())
		}
	}
	fail := func(fp *fakeHGVideoPlayer) {
		fp.mu.Lock()
		fp.err = errors.New("video: Media Foundation could not play the video (error 3, 0xc00d2ee7)")
		fp.mu.Unlock()
		a.biliTick(bp, fp.Position(), bp.duration())
	}
	play(opened.at(0), 100*time.Second, 103*time.Second)
	before = asks.Load()
	fail(opened.at(0))
	waitUntil(t, a, tt, "opened again", playing(2))
	second := opened.at(1)
	if asks.Load() != before+1 || !strings.Contains(second.url, "/120.m4s") || len(second.seeks) == 0 || second.seeks[0] != 103*time.Second {
		t.Fatalf("opened %s with %d asks, seeks %v; want 4K at 1m43s with new addresses", second.url, asks.Load()-before, second.seeks)
	}

	// It fails again at once: the next codec's turn, not the same again.
	fail(second)
	waitUntil(t, a, tt, "fallback", playing(3))
	if third := opened.at(2); !strings.Contains(third.url, "/80.m4s") || asks.Load() != before+1 {
		t.Fatalf("after a second failure opened %s, %d asks", third.url, asks.Load()-before)
	}
}

// #1434: an anime on 懂片帝 stood still partway, until the user left it and
// opened the same episode again: that resolves its line anew.
func TestPluginMidplayFailureResolvesTheLineAgain(t *testing.T) {
	t.Parallel()
	for _, autoOff := range []bool{false, true} {
		t.Run(fmt.Sprintf("autoLineOff=%v", autoOff), func(t *testing.T) {
			r := newPluginLineRig(t, autoOff, func(string) string { return "ok" })
			r.settle("opened", func() bool { return r.pl().pl.vp != nil && !r.pl().loading })
			pl, primary := r.pl(), r.pl().stream.StreamURL
			play := func(d time.Duration) time.Duration {
				vp := pl.pl.vp.(*fakePluginClockVideo)
				r.step(0) // a seek settles first
				for end := vp.Position() + d; vp.Position() < end; {
					vp.setPos(vp.Position() + time.Second)
					r.step(time.Second)
				}
				return vp.Position()
			}
			fail := func() {
				vp := pl.pl.vp.(*fakePluginClockVideo)
				vp.mu.Lock()
				vp.err = errNoPicture
				vp.mu.Unlock()
				r.step(0)
				r.settle("settled", func() bool { return !pl.loading })
			}

			at := play(40 * time.Second)
			fail()
			if got := r.urls(); len(got) != 2 || got[1] != primary || pl.errMsg != "" {
				t.Fatalf("opened %q (error %q), want the same line again", got, pl.errMsg)
			}
			if pos := pl.pl.vp.(*fakePluginClockVideo).Position(); pos != at {
				t.Fatalf("goes on at %v, stopped at %v", pos, at)
			}

			// It fails again before it has played for long: no endless reopening.
			play(5 * time.Second)
			fail()
			got := r.urls()
			if autoOff {
				if len(got) != 2 || pl.pl.vp.Err() == nil {
					t.Fatalf("opened %q again, want its error shown", got)
				}
				return
			}
			if len(got) != 3 || got[2] != dp4K {
				t.Fatalf("opened %q, want the next line third", got)
			}

			// That one plays on, so its own failure starts over.
			play(40 * time.Second)
			fail()
			if got = r.urls(); len(got) != 4 || len(pl.autoTried) > 1 {
				t.Fatalf("opened %q, tried %v", got, pl.autoTried)
			}
		})
	}
}
