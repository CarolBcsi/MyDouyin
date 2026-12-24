package app

import (
	"testing"
	"time"

	"douyin/internal/dy"
)

// A refresh that saves the list stops the video playing in it, keeping its
// place for Back; closing the page then leaves nothing playing (#1220).
func TestRefreshHistoryStopsTheVideoPlaying1220(t *testing.T) {
	t.Parallel()
	p := &page{title: "推荐", done: true}
	p.restart = func() dy.Pager[dy.Video] { return func() ([]dy.Video, error) { return nil, nil } }
	fp := &fakeHGVideoPlayer{playing: true, pos: 33 * time.Second, dur: time.Minute}
	playing := &slot{v: dy.Video{ID: "old"}, players: players{vp: fp}}
	p.list, p.idx = []*slot{{v: dy.Video{ID: "first"}}, playing}, 1
	a := withRoots(&app{pages: []*page{p}, mode: modeDouyin, refreshSavesProgress: true})

	a.refresh(p)
	if !fp.closed || fp.Playing() || playing.vp != nil {
		t.Fatalf("the video before the refresh plays on: closed %v playing %v player %v", fp.closed, fp.Playing(), playing.vp != nil)
	}
	if !a.refreshHistoryGoBack() || len(p.list) != 2 || p.idx != 1 || p.list[1] != playing {
		t.Fatalf("Back did not bring the list before the refresh: %d videos at %d", len(p.list), p.idx)
	}
}
