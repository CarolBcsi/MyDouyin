package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// A room opened from 关注's 直播中 strip goes on to the strip's others with the
// wheel, in the avatars' order, no faster than liveStripWait, and 连播 leaves
// it alone (#758).
func TestLiveStripWheel758(t *testing.T) {
	t.Parallel()
	a, tt, _ := newLiveFeed995(t, true, func(a *app, p *page) {
		p.list[0].v.Live = nil
		a.follow = &page{title: "关注", grid: true, done: true}
		for _, id := range []string{"1", "2", "3"} {
			a.followLive = append(a.followLive, testLiveVideo(id, "主播"+id))
		}
		a.pages = append(a.pages, a.follow)
	})
	click(t, tt, "观看主播2的直播")
	p := a.cur()
	shows := func(author string) bool { return p.plays() && p.list[p.idx].v.Author == author }
	if len(p.list) != 3 || !shows("主播2") {
		t.Fatalf("opened room %d of %d on %q", p.idx, len(p.list), p.title)
	}
	if p.list[1].v.Live == a.followLive[1].Live {
		t.Fatal("the page's room is the strip's own")
	}
	run(a, tt, 2*liveSkipWait)
	if !shows("主播2") {
		t.Fatal("连播 left the room picked")
	}

	wheel := func(since time.Duration, dy float32) {
		t.Helper()
		a.lastNav = time.Now().Add(-since)
		tt.Wheel(500, 400, 0, dy)
		tt.Frame()
	}
	wheel(600*time.Millisecond, 100)
	if !shows("主播2") {
		t.Fatal("a second notch within liveStripWait went on to another room")
	}
	wheel(liveStripWait+100*time.Millisecond, 100)
	if !shows("主播3") {
		t.Fatalf("the wheel down is on room %d, want the next avatar's", p.idx)
	}
	wheel(liveStripWait+100*time.Millisecond, 100)
	if !shows("主播3") {
		t.Fatal("the wheel went past the last room")
	}
	a.lastNav = time.Time{}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if !shows("主播2") {
		t.Fatalf("↑ is on room %d, want the one before", p.idx)
	}

	a.openAccountLive(testLiveVideo("4", "主播4"))
	if q := a.cur(); len(q.list) != 1 || q.title != "主播4的直播" {
		t.Fatalf("an account's room opened as %q with %d rooms", q.title, len(q.list))
	}
}
