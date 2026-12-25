package app

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
)

// #1532: 倒序显示 turns 稍后再看 over, and what is played from it follows the
// order shown: the 播放列表, 上一条, 下一条 and 删除. The choice is kept.
func TestBiliWatchLater1532Reverse(t *testing.T) {
	t.Parallel()
	wl := makeBiliTestVideos("rv", 5)
	svc := newBiliPlaylistTestService(wl, nil, nil)
	var removed []int64
	svc.remWatchLaterFn = func(_ context.Context, aid int64) error {
		removed = append(removed, aid)
		return nil
	}
	a, tt, _ := newBiliTestApp(t, svc)
	a.switchMode(modeBili)
	tt.Frame()
	waitUntil(t, a, tt, "auth checked", func() bool { return a.bili.authChecked && a.bili.signedIn })
	a.biliSelectRoot(biliRootMine)
	a.bili.mine.tab = biliMineTabWatchLater
	tt.Frame()
	waitUntil(t, a, tt, "watch later loaded", func() bool { return a.bili.mine.watchLaterLoaded })
	tt.Frame()

	// before reports whether x's card comes before y's in the grid.
	before := func(x, y bili.Video) bool {
		t.Helper()
		p, ok1 := tt.Find(x.Title)
		q, ok2 := tt.Find(y.Title)
		if !ok1 || !ok2 {
			t.Fatalf("cards not shown: %q", tt.Texts())
		}
		return p.Y < q.Y || p.Y == q.Y && p.X < q.X
	}
	if !before(wl[0], wl[4]) {
		t.Fatal("the list starts out reversed")
	}
	click(t, tt, "倒序显示")
	tt.Frame()
	shot(t, tt, "1532-reversed.png")
	for i := range wl[1:] {
		if !before(wl[i+1], wl[i]) {
			t.Fatalf("倒序显示: video %d is not before video %d", i+2, i+1)
		}
	}

	playing := func(what string, v bili.Video) {
		t.Helper()
		waitUntil(t, a, tt, what, func() bool {
			bp := a.bili.player
			return bp != nil && bp.detailLoaded && bp.video.BVID == v.BVID && bp.pl.vp != nil
		})
	}
	queued := func(what string, pos int, want ...bili.Video) {
		t.Helper()
		pl := a.bili.player.playlist
		var got []string
		for i := range pl.queue {
			v, _ := pl.entryAt(i)
			got = append(got, v.BVID)
		}
		if !slices.EqualFunc(got, want, func(id string, v bili.Video) bool { return id == v.BVID }) || pl.pos != pos {
			t.Fatalf("%s: 播放列表 %q at %d", what, got, pl.pos)
		}
	}

	// The second card shown, not the second of Bilibili's list.
	click(t, tt, wl[3].Title)
	playing("video 4", wl[3])
	queued("a card pressed", 1, wl[4], wl[3], wl[2], wl[1], wl[0])
	if !a.biliStepPlaylist(1) {
		t.Fatal("no 下一条")
	}
	playing("video 3", wl[2])
	if !a.biliStepPlaylist(-1) {
		t.Fatal("no 上一条")
	}
	playing("video 4 again", wl[3])

	// 删除 the row after the one playing, then the one playing.
	click(t, tt, "播放列表")
	tt.Frame()
	shot(t, tt, "1532-playlist.png")
	first, btn := mustFind(t, tt, wl[4].Title), mustFind(t, tt, "从稍后再看移除") // the first row's
	del := func(v bili.Video) {
		t.Helper()
		r := mustFind(t, tt, v.Title)
		tt.ClickAt(btn.X+btn.W/2-first.X+r.X, btn.Y+btn.H/2-first.Y+r.Y)
		waitUntil(t, a, tt, v.Title+" gone", func() bool {
			return len(a.bili.watchLaterBusy) == 0 && !slices.ContainsFunc(a.bili.mine.watchLater, func(o bili.Video) bool { return o.BVID == v.BVID })
		})
	}
	del(wl[2])
	queued("video 3 deleted", 1, wl[4], wl[3], wl[1], wl[0])
	a.biliRemoveWatchLater(a.bili.player, wl[3])
	playing("video 2, after video 4 was deleted", wl[1])
	queued("video 4 deleted", 1, wl[4], wl[1], wl[0])
	if !slices.Equal(removed, []int64{wl[2].AID, wl[3].AID}) {
		t.Fatalf("removed %v from 稍后再看", removed)
	}

	// Back on the page, what is left is still turned over, and 播放全部 starts at its top.
	a.biliPop()
	tt.Frame()
	if !before(wl[4], wl[1]) || !before(wl[1], wl[0]) {
		t.Fatal("the page lost its order")
	}
	click(t, tt, "播放全部")
	playing("播放全部", wl[4])
	queued("播放全部", 0, wl[4], wl[1], wl[0])

	// Kept for the next launch, and turned back by another press.
	path := filepath.Join(t.TempDir(), "settings.json")
	a.settingsFile = path
	if err := a.flushSettings(); err != nil {
		t.Fatal(err)
	}
	again := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	again.loadSettings(path)
	if !again.settingsSave.biliWatchLaterReverse {
		t.Fatal("倒序显示 was not kept")
	}
	a.biliPop()
	tt.Frame()
	click(t, tt, "倒序显示")
	tt.Frame()
	if !before(wl[0], wl[4]) {
		t.Fatal("a second press did not turn the list back")
	}
}

func mustFind(t *testing.T, tt *ui.Tester, s string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(s)
	if !ok {
		t.Fatalf("no %q: %q", s, tt.Texts())
	}
	return r
}
