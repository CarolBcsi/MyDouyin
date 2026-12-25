package app

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
)

// #1530: a video of 稍后再看's 播放列表 is deleted where it is listed, off
// 稍后再看 as well, without a click reaching the row under the button.
func TestBiliWatchLater1530DeleteFromPlaylist(t *testing.T) {
	t.Parallel()
	wl := makeBiliTestVideos("rm", 5)
	svc := newBiliPlaylistTestService(wl, nil, nil)
	calls := make(chan int64, 10)
	answer := make(chan error)
	svc.remWatchLaterFn = func(_ context.Context, aid int64) error {
		calls <- aid
		return <-answer
	}
	a, tt, _ := newBiliTestApp(t, svc)
	a.switchMode(modeBili)
	tt.Frame()
	waitUntil(t, a, tt, "auth checked", func() bool { return a.bili.authChecked && a.bili.signedIn })
	a.biliSelectRoot(biliRootMine)
	a.bili.mine.tab = biliMineTabWatchLater
	tt.Frame()
	waitUntil(t, a, tt, "watch later loaded", func() bool { return a.bili.mine.watchLaterLoaded })

	a.biliOpenWatchLaterPlaylist(a.bili.mine.watchLater, 2, biliPlayOrderSeq)
	playing := func(v bili.Video) func() bool {
		return func() bool {
			bp := a.bili.player
			return bp != nil && bp.detailLoaded && bp.video.BVID == v.BVID && bp.pl.vp != nil
		}
	}
	waitUntil(t, a, tt, "video 3 playing", playing(wl[2]))
	pl := a.bili.player.playlist
	click(t, tt, "播放列表")
	tt.Frame()
	shot(t, tt, "bili-watchlater-delete.png")

	// The button sits at the same place in every row.
	find := func(s string) ui.Rect {
		t.Helper()
		r, ok := tt.Find(s)
		if !ok {
			t.Fatalf("no %q: %q", s, tt.Texts())
		}
		return r
	}
	first, btn := find(wl[0].Title), find("从稍后再看移除")
	del := func(v bili.Video) {
		t.Helper()
		r := find(v.Title)
		tt.ClickAt(btn.X+btn.W/2-first.X+r.X, btn.Y+btn.H/2-first.Y+r.Y)
		tt.Frame()
	}
	left := func(what string, pos int, want ...bili.Video) {
		t.Helper()
		same := func(got []bili.Video) bool {
			return slices.EqualFunc(got, want, func(x, y bili.Video) bool { return x.BVID == y.BVID })
		}
		if !same(pl.items) || !same(a.bili.mine.watchLater) || len(pl.queue) != len(want) || pl.pos != pos {
			t.Fatalf("%s: playlist %d at %d, 稍后再看 %d; want %d at %d", what, len(pl.items), pl.pos, len(a.bili.mine.watchLater), len(want), pos)
		}
	}
	idle := func() bool { return len(a.bili.watchLaterBusy) == 0 }

	// Refused: nothing goes, and it says why.
	del(wl[0])
	if got := <-calls; got != wl[0].AID {
		t.Fatalf("asked to remove %d, want %d", got, wl[0].AID)
	}
	left("while asking", 2, wl...)
	answer <- errors.New("网络断了")
	waitUntil(t, a, tt, "refusal shown", func() bool { return tt.HasText("移出稍后再看没成功：网络断了") })
	left("refused", 2, wl...)

	// One before the video playing, its button clicked twice.
	del(wl[0])
	<-calls
	del(wl[0])
	answer <- nil
	waitUntil(t, a, tt, "video 1 gone", idle)
	if len(calls) != 0 {
		t.Fatal("a second click asked again")
	}
	left("video 1 deleted", 1, wl[1:]...)
	if bp := a.bili.player; bp.video.BVID != wl[2].BVID || !tt.HasText("2 / 4") {
		t.Fatalf("deleting another video changed the one playing to %s; %q", bp.video.BVID, tt.Texts())
	}

	// The one playing: on to the next.
	waitUntil(t, a, tt, "row 2 first", func() bool { _, ok := tt.Find(wl[1].Title); return ok })
	a.biliRemoveWatchLater(a.bili.player, wl[2])
	<-calls
	answer <- nil
	waitUntil(t, a, tt, "video 4 playing", playing(wl[3]))
	left("video 3 deleted", 1, wl[1], wl[3], wl[4])

	// The last of the list as it plays: it plays on, 上一条 the one before it.
	if !a.biliStepPlaylist(1) {
		t.Fatal("no video 5")
	}
	waitUntil(t, a, tt, "video 5 playing", playing(wl[4]))
	a.biliRemoveWatchLater(a.bili.player, wl[4])
	<-calls
	answer <- nil
	waitUntil(t, a, tt, "video 5 gone", idle)
	left("video 5 deleted", 2, wl[1], wl[3])
	if bp := a.bili.player; bp.video.BVID != wl[4].BVID || bp.paused || pl.hasNext() || !pl.hasPrev() || a.biliStepPlaylist(1) {
		t.Fatalf("the last one deleted: playing %s, paused %v, next %v, prev %v", bp.video.BVID, bp.paused, pl.hasNext(), pl.hasPrev())
	}
	if !a.biliStepPlaylist(-1) {
		t.Fatal("上一条 went nowhere")
	}
	waitUntil(t, a, tt, "video 4 again", playing(wl[3]))

	// All of them, from 稍后再看's page as it were: the player plays on.
	for _, v := range []bili.Video{wl[1], wl[3]} {
		a.biliRemoveWatchLater(nil, v)
		<-calls
		answer <- nil
		waitUntil(t, a, tt, v.Title+" gone", idle)
	}
	tt.Frame()
	if bp := a.bili.player; bp == nil || bp.video.BVID != wl[3].BVID || bp.hasPlaylist() || bp.drawerTab != biliDrawerTabComments {
		t.Fatal("an emptied list stopped the video or kept its tab")
	}
}

// A 收藏夹's 播放列表 has no 删除: it would not be 稍后再看's to delete.
func TestBiliWatchLater1530OnlyForWatchLater(t *testing.T) {
	t.Parallel()
	fav := makeBiliTestVideos("fv", 2)
	a, tt, _ := newBiliTestApp(t, newBiliPlaylistTestService(nil, map[int][]bili.Video{1: fav}, nil))
	a.switchMode(modeBili)
	tt.Frame()
	waitUntil(t, a, tt, "auth checked", func() bool { return a.bili.authChecked && a.bili.signedIn })
	a.biliOpenPlaylist(newBiliPlaylist(biliPlaylistFavFolder, 501, "学习资料", fav, 0, biliPlayOrderSeq, false, 1))
	waitUntil(t, a, tt, "playing", func() bool { return a.bili.player != nil && a.bili.player.detailLoaded })
	click(t, tt, "播放列表")
	tt.Frame()
	if _, ok := tt.Find("从稍后再看移除"); ok || !tt.HasText(fav[1].Title) {
		t.Fatalf("收藏夹's list: 删除 shown %v; %q", ok, tt.Texts())
	}
}

// #1530: whatever the order, with the video playing removed 下一条 is the one
// that followed it and 上一条 the one before, also after the order changes.
func TestBiliPlaylist1530RemoveKeepsNeighbours(t *testing.T) {
	t.Parallel()
	at := func(pl *biliPlaylist, i int) string { v, _ := pl.entryAt(i); return v.BVID }
	for _, order := range []biliPlayOrder{biliPlayOrderSeq, biliPlayOrderReverse, biliPlayOrderShuffle} {
		pl := newBiliPlaylist(biliPlaylistWatchLater, 0, "", makeBiliTestVideos("nb", 6), 3, order, false, 7)
		pl.jump(2)
		var queue []string
		for i := range pl.queue {
			queue = append(queue, at(pl, i))
		}
		pl.remove(queue[5])
		pl.remove(queue[0])
		pl.remove(queue[2]) // the one playing
		pl.remove("BV-not-here")
		if _, ok := pl.current(); ok || len(pl.queue) != 3 || at(pl, pl.pos-1) != queue[1] || at(pl, pl.nextPos()) != queue[3] {
			t.Fatalf("%s: pos %d next %d of %v", order.label(), pl.pos, pl.nextPos(), pl.queue)
		}
		pl.setOrder(onOff(order == biliPlayOrderSeq, biliPlayOrderReverse, biliPlayOrderSeq))
		if at(pl, pl.nextPos()) != queue[3] {
			t.Fatalf("%s, then another order: next %s, want %s", order.label(), at(pl, pl.nextPos()), queue[3])
		}
		pl.jump(pl.nextPos())
		if v, ok := pl.current(); !ok || v.BVID != queue[3] {
			t.Fatalf("%s: stepped to %s, want %s", order.label(), v.BVID, queue[3])
		}
	}
}
