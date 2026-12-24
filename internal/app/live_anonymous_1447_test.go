package app

import (
	"context"
	"sync/atomic"
	"testing"

	livepkg "douyin/internal/live"
	"douyin/internal/live/livehub"
)

func TestMyLiveAnonymous1447(t *testing.T) {
	t.Parallel()
	env := newMyLiveTestEnv(t)
	a := env.a
	var cfg livehub.Config
	a.newLiveService = func(c livehub.Config, _ *livehub.Hub) liveService { cfg = c; return env.backend }
	var calls atomic.Int32
	env.backend.followsFn = func(context.Context) []livepkg.AccountFollows {
		calls.Add(1)
		return []livepkg.AccountFollows{{Platform: livepkg.PlatformDouyin, Sync: livepkg.FollowSynced, Rooms: []livepkg.RoomStatus{{Platform: livepkg.PlatformDouyin, RoomID: "123", State: livepkg.StateLive}}}}
	}
	a.signedIn = true
	a.switchMode(modeLive)
	env.settle()
	if len(a.ml.accountChannels()) != 1 || cfg.DouyinChat == nil {
		t.Fatal("account follows missing by default")
	}
	if _, _, err := a.ml.follows.Add(livepkg.Channel{Platform: livepkg.PlatformBili, RoomID: "456", Name: "local"}); err != nil {
		t.Fatal(err)
	}
	a.liveOpenRoomInSlot(0, livepkg.PlatformDouyin, "123", "", "", "", "")
	env.settle()
	if len(a.hub.Recent(10)) != 1 {
		t.Fatal("normal playback did not record history")
	}
	before := calls.Load()
	a.openModeSettings(modeLive)
	env.settle()
	if err := env.tt.Click(tl("账号隔离开关")); err != nil {
		t.Fatal(err)
	}
	env.settle()
	if !a.liveAnonymous || a.ml.cells[0].hasRoom() || len(a.ml.accountChannels()) != 0 || len(a.ml.follows.List()) != 1 {
		t.Fatalf("anonymous=%t room=%t account=%d local=%d", a.liveAnonymous, a.ml.cells[0].hasRoom(), len(a.ml.accountChannels()), len(a.ml.follows.List()))
	}
	if cfg.Douyin == nil || cfg.Douyin == a.c || cfg.Douyin.SignedIn() || cfg.DouyinChat != nil || cfg.Bili == a.bili.svc || cfg.Bili.LoggedIn() || cfg.HuyaCookies != nil || cfg.DouyuCookies != nil || cfg.DouyuCookiesUpdated != nil || a.ml.ytSvc == a.yt.svc || a.ml.ytSvc.HasSession() {
		t.Fatal("guest inherited account services")
	}
	a.settingsOpen = false
	a.liveOpenRoomInSlot(0, livepkg.PlatformDouyin, "789", "", "", "", "")
	env.settle()
	if calls.Load() != before || len(a.hub.Recent(10)) != 1 || env.backend.resolveCount(livepkg.PlatformDouyin, "789") == 0 {
		t.Fatal("guest playback must not sync follows or add history")
	}
	flushTestSettings(t, a)
	restarted := newMyLiveTestEnv(t)
	restarted.a.loadSettings(a.settingsFile)
	if !restarted.a.liveAnonymous {
		t.Fatal("isolation lost on restart")
	}
	a.setLiveAnonymous(false)
	env.settle()
	if len(a.ml.accountChannels()) != 1 || cfg.HuyaCookies == nil || cfg.DouyinChat == nil {
		t.Fatal("account services did not return")
	}
}
