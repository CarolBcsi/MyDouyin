package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
)

const albumMusic = "https://x.test/m.mp3"

// A picture turned to by hand stays, whichever way it was turned to, and 连播
// does not go on to the next video; the music plays on, and the pictures
// still turn by hand (#1388).
func TestAlbumStaysWhereTurnedTo(t *testing.T) {
	t.Parallel()
	for how, turn := range map[string]func(*testing.T, *ui.Tester){
		"key":      func(_ *testing.T, tt *ui.Tester) { tt.Key(0, ui.KeyRight) },
		"arrow":    func(t *testing.T, tt *ui.Tester) { click(t, tt, "下一张") },
		"swipe":    func(_ *testing.T, tt *ui.Tester) { tt.Scroll(500, 300, 40, 2) },
		"progress": func(t *testing.T, tt *ui.Tester) { pressProgress(t, tt, 0.5, 0.5) },
	} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			a, tt, fm := newAlbumApp(t, albumVideo("p", 3, albumMusic), albumVideo("q", 2, ""))
			a.autoNext = true
			s := a.cur().list[0]
			tt.Move(500, 300)
			tt.Frame()
			turn(t, tt)
			run(a, tt, 4*albumDwell)
			if a.cur().idx != 0 || s.clock.idx != 1 || !fm.Playing() {
				t.Fatalf("post %d, picture %d, music %v; want the second picture of the first, playing", a.cur().idx, s.clock.idx, fm.Playing())
			}
			tt.Key(0, ui.KeyRight)
			run(a, tt, 4*albumDwell)
			if a.cur().idx != 0 || s.clock.idx != 2 {
				t.Fatalf("turned to the last: post %d, picture %d", a.cur().idx, s.clock.idx)
			}
		})
	}
}

// Paused and played, the slideshow goes on, after the picture's dwell anew;
// a pause the app makes itself and a double Space, which likes, leave it be.
func TestAlbumPlayedOnMovesAgain(t *testing.T) {
	t.Parallel()
	a, tt, _ := newAlbumApp(t, albumVideo("p", 4, albumMusic))
	a.setLiked = func(string, bool) error { return nil }
	s := a.cur().list[0]
	at := func(how string, want int) {
		t.Helper()
		if a.paused || s.clock.idx != want {
			t.Fatalf("%s: paused %v, picture %d, want %d", how, a.paused, s.clock.idx, want)
		}
	}
	tt.Key(0, ui.KeyRight)
	run(a, tt, 2*albumDwell)

	a.blurAction = blurPause
	a.leaveAs(blurPause)
	run(a, tt, time.Second)
	a.cameBack()
	run(a, tt, 2*albumDwell)
	at("back in the window", 1)

	tt.Key(0, ui.KeySpace)
	tt.Advance(100 * time.Millisecond)
	tt.Key(0, ui.KeySpace)
	run(a, tt, 2*albumDwell)
	at("liked with a double Space", 1)

	tt.Key(0, ui.KeySpace)
	run(a, tt, time.Second)
	tt.Key(0, ui.KeySpace)
	run(a, tt, albumDwell-500*time.Millisecond)
	at("played on, within the dwell", 1)
	run(a, tt, time.Second)
	at("played on", 2)
}

// Swiped away and back, a post plays by itself again; back from a page
// opened over it, it is still on the picture it was turned to.
func TestAlbumLeftAndBack(t *testing.T) {
	t.Parallel()
	a, tt, _ := newAlbumApp(t, albumVideo("p", 3, albumMusic), albumVideo("q", 2, ""))
	a.autoNext = true
	s := a.cur().list[0]
	tt.Key(0, ui.KeyLeft) // round to the last
	run(a, tt, 2*albumDwell)
	a.open(stub("搜索", 1))
	run(a, tt, time.Second)
	a.back()
	run(a, tt, 2*albumDwell)
	if a.cur().idx != 0 || s.clock.idx != 2 {
		t.Fatalf("back from a page: post %d, picture %d, want the last still", a.cur().idx, s.clock.idx)
	}

	for _, d := range []int{1, -1} {
		a.lastNav = time.Time{}
		a.step(d)
		run(a, tt, time.Second)
	}
	run(a, tt, albumDwell)
	if a.cur().idx != 0 || s.clock.idx != 1 {
		t.Fatalf("swiped back: post %d, picture %d, want the second by itself", a.cur().idx, s.clock.idx)
	}
}

// Turned back just as the last picture ends, the post stays rather than
// giving way to the next video.
func TestAlbumTurnedAsItEnds(t *testing.T) {
	t.Parallel()
	a, tt, _ := newAlbumApp(t, albumVideo("p", 2, ""), albumVideo("q", 2, ""))
	a.autoNext = true
	s := a.cur().list[0]
	run(a, tt, albumDwell)
	for len(a.posted) == 0 && a.cur().idx == 0 {
		tt.Advance(50 * time.Millisecond)
	}
	a.stepPhoto(s, -1)
	run(a, tt, 2*albumDwell)
	if a.cur().idx != 0 || s.clock.idx != 0 || !s.clock.running() {
		t.Fatalf("post %d, picture %d, running %v", a.cur().idx, s.clock.idx, s.clock.running())
	}
}

// A 实况 picture turned to plays its clip once, then shows still, and the
// badge plays it again, the picture staying.
func TestAlbumHeldLivePhoto(t *testing.T) {
	t.Parallel()
	o := &clipOpener{}
	a, tt, _ := newAlbumAppWith(t, func(a *app) { a.openLivePhoto = o.open }, []dy.Video{liveAlbum("p", 3, "", map[int]time.Duration{1: 1500 * time.Millisecond})}...)
	s := a.cur().list[0]
	tt.Key(0, ui.KeyRight)
	for _, how := range []string{"turned to", "played again"} {
		waitFor(t, a, tt, func() bool { return showsClip(tt, 400, 300) })
		run(a, tt, 1500*time.Millisecond)
		if showsClip(tt, 400, 300) {
			t.Fatalf("%s: the clip loops", how)
		}
		run(a, tt, 2*albumDwell)
		if s.clock.idx != 1 || showsClip(tt, 400, 300) {
			t.Fatalf("%s: picture %d, clip shown %v", how, s.clock.idx, showsClip(tt, 400, 300))
		}
		click(t, tt, "再播一遍实况")
	}
}
