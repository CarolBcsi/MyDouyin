package app

import (
	"testing"
	"time"

	"douyin/internal/tvbox"
)

// 无痕模式 hides MyTV's own 继续观看 and adds nothing to it; what was there
// shows again once it is off (#1151).
func TestTVIncognitoHidesAndKeepsHistory(t *testing.T) {
	t.Parallel()
	a, tt, _ := newTVTestApp(t, newFakeTVService())
	a.switchMode(modeTVBox)
	a.tvAddSubscription("", "http://nas/t4/tok")
	waitTV(t, a, tt, "config", func() bool { return a.tv.loaded != nil })
	_ = a.tv.store.SaveHistory(tvbox.HistoryEntry{SiteKey: "alist", VodID: "old", Title: "看过的旧片",
		Position: time.Minute, Duration: 40 * time.Minute, UpdatedAt: time.Now()})

	a.incognito = true
	a.applyIncognito()
	a.tvOpenVod(tvbox.Vod{SiteKey: "alist", ID: "v1", Title: "漫长的季节"})
	waitTV(t, a, tt, "playing", func() bool { return a.tv.player != nil && a.tv.player.pl.vp != nil })
	a.tv.player.pl.vp.(*fakeHGVideoPlayer).setPos(10 * time.Minute)
	a.tvCheckpoint(true)
	if h, ok := a.tv.store.LookupHistory("alist", "v1"); ok {
		t.Errorf("a play in 无痕模式 was recorded: %+v", h)
	}

	a.tvSelectRoot(tvRootMine)
	tt.Frame()
	if tt.HasText("看过的旧片") {
		t.Fatalf("我的 shows the history in 无痕模式: %q", tt.Texts())
	}
	a.incognito = false
	a.applyIncognito()
	tt.Frame()
	if !tt.HasText("看过的旧片") {
		t.Fatalf("the history is not back after 无痕模式: %q", tt.Texts())
	}
}
