package app

import (
	"context"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"douyin/internal/bili"
)

// #1567: with 播完移出 on, a video played through from 稍后再看 leaves it, a
// video of parts only after its last. 连播 goes on as before, and with it off
// the player stays where it ended. Off, which it is at first, nothing leaves.
func TestBiliWatchLater1567DropsPlayed(t *testing.T) {
	t.Parallel()
	wl := makeBiliTestVideos("dp", 5)
	svc := newBiliPlaylistTestService(wl, nil, map[string][]bili.Page{
		wl[1].BVID: {
			{CID: wl[1].CID, Index: 1, Part: "第一P", Duration: time.Minute},
			{CID: wl[1].CID + 100, Index: 2, Part: "第二P", Duration: time.Minute},
		},
	})
	var mu sync.Mutex
	var removed []int64
	svc.remWatchLaterFn = func(_ context.Context, aid int64) error {
		mu.Lock()
		defer mu.Unlock()
		removed = append(removed, aid)
		return nil
	}
	a, tt, _ := newBiliTestApp(t, svc)
	a.switchMode(modeBili)
	tt.Frame()
	waitUntil(t, a, tt, "auth checked", func() bool { return a.bili.authChecked && a.bili.signedIn })
	a.biliOpenMineTab(biliMineTabWatchLater)
	waitUntil(t, a, tt, "watch later loaded", func() bool { return a.bili.mine.watchLaterLoaded })
	tt.Frame()

	a.biliAutoNext = true
	playing := func(v bili.Video, part int) {
		t.Helper()
		waitUntil(t, a, tt, v.Title, func() bool {
			bp := a.bili.player
			return bp != nil && bp.detailLoaded && bp.video.BVID == v.BVID && bp.partIdx == part && bp.pl.vp != nil
		})
	}
	finish := func() { a.biliFinish(a.bili.player, time.Minute, time.Minute) }
	left := func(want ...bili.Video) {
		t.Helper()
		waitUntil(t, a, tt, "the removal answered", func() bool { return len(a.bili.watchLaterBusy) == 0 })
		same := func(got []bili.Video) bool {
			return slices.EqualFunc(got, want, func(x, y bili.Video) bool { return x.BVID == y.BVID })
		}
		if got := a.bili.mine.watchLater; !same(got) || !same(a.bili.player.playlist.items) {
			t.Fatalf("稍后再看 keeps %d videos, 播放列表 %d, want %d", len(got), len(a.bili.player.playlist.items), len(want))
		}
	}

	click(t, tt, wl[0].Title)
	playing(wl[0], 0)
	finish() // 播完移出 is off
	playing(wl[1], 0)
	left(wl...)

	a.biliPop()
	tt.Frame()
	click(t, tt, "播完移出")
	tt.Frame()
	shot(t, tt, "1567-watchlater.png")
	click(t, tt, wl[1].Title)
	playing(wl[1], 0)
	finish()
	playing(wl[1], 1)
	left(wl...) // its second part is still to come
	finish()
	playing(wl[2], 0)
	left(wl[0], wl[2], wl[3], wl[4])

	a.biliAutoNext = false
	finish()
	left(wl[0], wl[3], wl[4])
	tt.Frame()
	if bp := a.bili.player; bp.video.BVID != wl[2].BVID || !bp.finished {
		t.Fatalf("连播 off, the player went on to %s", bp.video.Title)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(removed, []int64{wl[1].AID, wl[2].AID}) {
		t.Fatalf("removed %v", removed)
	}

	a.settingsFile = filepath.Join(t.TempDir(), "settings.json")
	if err := a.flushSettings(); err != nil {
		t.Fatal(err)
	}
	again := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	again.loadSettings(a.settingsFile)
	if !again.settingsSave.biliWatchLaterDrop {
		t.Fatal("播完移出 is forgotten")
	}
}

// A tab in the background plays through its 稍后再看 the same way (#1567).
func TestBiliWatchLater1567BackgroundTab(t *testing.T) {
	t.Parallel()
	wl := makeBiliTestVideos("bg", 2)
	svc := newBiliPlaylistTestService(wl, nil, nil)
	svc.remWatchLaterFn = func(context.Context, int64) error { return nil }
	a, tt, _ := newBiliTestApp(t, svc)
	a.switchMode(modeBili)
	tt.Frame()
	waitUntil(t, a, tt, "auth checked", func() bool { return a.bili.authChecked && a.bili.signedIn })
	a.settingsSave.biliWatchLaterDrop = true
	a.biliOpenWatchLaterPlaylist(wl, 0, biliPlayOrderSeq)
	waitUntil(t, a, tt, "playing", func() bool {
		bp := a.bili.player
		return bp != nil && bp.detailLoaded && bp.pl.vp != nil
	})
	b := a.bili
	tab := &browserTab{id: 99, kind: browserTabMode, mode: modeBili, bili: b}
	a.browser.tabs = append(a.browser.tabs, tab)
	a.bili = nil
	bp := b.player
	bp.paused, bp.finished, bp.seeking = false, false, false
	bp.lastAt = bp.duration() - time.Second // and back at the start: it ended
	a.browserTickBackgroundBili(tab)
	if !bp.finished {
		t.Fatal("the video did not end")
	}
	waitUntil(t, a, tt, "taken off the list", func() bool {
		return len(b.watchLaterBusy) == 0 && len(bp.playlist.items) == 1
	})
	if bp.playlist.items[0].BVID != wl[1].BVID {
		t.Fatalf("%s is left", bp.playlist.items[0].Title)
	}
}
