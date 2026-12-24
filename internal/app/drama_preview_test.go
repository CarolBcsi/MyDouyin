package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"douyin/internal/hg"
	"douyin/internal/media"
	"douyin/internal/plugin"
	"douyin/internal/rr"
)

func TestDramaHoverSettings1488(t *testing.T) {
	env := newPluginTestEnv(t)
	a, tt := env.a, env.tt
	a.openSettings(settingsWatch)
	tt.Frame()
	clickScrolled(t, tt, "预览默认静音开关")
	clickScrolled(t, tt, "悬停封面预览开关")
	tt.Frame()
	flushTestSettings(t, a)
	next := newPluginTestEnv(t)
	next.a.loadSettings(a.settingsFile)
	next.a.switchMode(pluginMode("dongpian"))
	next.wait(t, "poster", func() bool { return next.tt.HasText("凡人修仙传") })
	hoverPluginCard(t, next.tt, "凡人修仙传", time.Second)
	if !next.a.current().DramaPreviewOff || !next.a.current().DramaPreviewSound || next.a.hoverPreview != nil || next.lastVideo() != nil {
		t.Fatal("disabled previews must persist and skip episode lookup")
	}
}

func TestDramaHoverLifecycle1488(t *testing.T) {
	env := newPluginTestEnv(t)
	a, tt := env.a, env.tt
	a.volume = 0.8
	a.switchMode(pluginMode("dongpian"))
	p := a.activePlugin()
	env.wait(t, "home", func() bool { return p.homeLoaded })
	p.hist.Put(plugin.HistoryEntry{VariantID: "av_fanren_s1", Title: "续看动画", ContentKind: "anime", EpisodeNum: 7, PositionSec: 40, DurationSec: 100})
	tt.Frame()
	hoverPluginCard(t, tt, "续看动画", dramaHoverDelay-time.Millisecond)
	if a.hoverPreview == nil || a.hoverPreview.player != nil || env.lastVideo() != nil {
		t.Fatal("quick hover should only schedule the delay")
	}
	tt.Advance(time.Millisecond)
	env.wait(t, "muted preview", func() bool { return tt.HasText("暂停预览") })
	v := env.lastVideo()
	if !strings.Contains(env.lastStreamURL(), "tok_av_fanren_s1_7") || !v.muted || !v.Playing() || p.player != nil {
		t.Fatal("preview did not resume episode 7 muted and independently")
	}
	click(t, tt, "预览打开声音")
	if v.muted || v.vol == 0 {
		t.Fatal("sound toggle did not reach the player")
	}
	tt.Move(2, 2)
	tt.Frame()
	if v.Playing() {
		t.Fatal("mouse exit left preview playing")
	}
	a.dramaPreviewSound = true
	hoverPluginCard(t, tt, "续看动画", dramaHoverDelay)
	env.wait(t, "sound preview", func() bool { return tt.HasText("暂停预览") })
	v = env.lastVideo()
	if v.muted {
		t.Fatal("saved sound preference ignored")
	}
	r, _ := tt.Find("续看动画")
	tt.Wheel(r.X+8, r.Y+10, 0, 60)
	tt.Frame()
	if v.Playing() {
		t.Fatal("wheel did not stop preview")
	}
	a.hgOneEngine = true
	hoverPluginCard(t, tt, "续看动画", time.Second)
	if a.hoverPreview != nil || v.Playing() {
		t.Fatal("preview started on a single-engine driver")
	}
	if saved, _ := p.hist.Get("av_fanren_s1"); saved.PositionSec != 40 {
		t.Fatal("preview changed watch history")
	}
}

func TestDramaCoverSources1488(t *testing.T) {
	t.Run("Hongguo", func(t *testing.T) {
		svc := &playerStubHGService{}
		svc.discoverFn = func(context.Context, string, string) (hg.Page[hg.Series], error) {
			return hg.Page[hg.Series]{Items: []hg.Series{{ID: "s1", Title: "红果样片", EpisodeCount: 1}}}, nil
		}
		svc.episodesFn = func(context.Context, string) ([]hg.Episode, error) { return []hg.Episode{{ID: "ep1", Index: 1}}, nil }
		svc.resolveFn = func(context.Context, string) (hg.Playback, error) {
			return hg.Playback{EpisodeID: "ep1", Streams: []hg.Stream{{Definition: "480p", Codec: "h264", URL: "https://example.org/hg.mp4"}}}, nil
		}
		a, tt, opened, _ := newHGPlayerTestEnv(t, svc, time.Minute)
		a.switchMode(modeHongguo)
		a.hgSelectRoot(hgRootDiscover)
		waitUntil(t, a, tt, "home", func() bool { return tt.HasText("红果样片") })
		hoverPluginCard(t, tt, "红果样片", dramaHoverDelay)
		waitUntil(t, a, tt, "preview", func() bool { return tt.HasText("暂停预览") })
		v := (*opened)[0].player
		if !v.muted || svc.totalResolves() != 1 {
			t.Fatal("expected a single muted preview")
		}
		a.switchMode(modeBili)
		if !v.isClosed() {
			t.Fatal("mode switch did not release player")
		}
	})
	t.Run("Renren", func(t *testing.T) {
		svc := &stubRRService{categoriesFn: func(context.Context) ([]rr.Channel, error) {
			return []rr.Channel{{ID: "rec", Name: "精选", Position: "RECOMMEND"}}, nil
		}, homePageFn: func(context.Context, string, int) (rr.HomePage, error) {
			return rr.HomePage{Sections: []rr.Section{{ID: "rec", Name: "热门", Items: []rr.Drama{{ID: "1", Title: "人人样片"}}}}}, nil
		}, dramaPageFn: func(context.Context, string, string, bool) (rr.DramaDetail, error) {
			return rr.DramaDetail{AuthorityRestricted: 2, Trailers: []rr.Trailer{{URL: "https://example.org/trailer.mp4"}}}, nil
		}}
		a, tt, opened := newRRTestApp(t, svc, nil)
		a.switchMode(modeRenren)
		waitRRPost(t, a, tt, func() bool { return tt.HasText("人人样片") })
		hoverPluginCard(t, tt, "人人样片", dramaHoverDelay)
		waitRRPost(t, a, tt, func() bool { return tt.HasText("暂停预览") })
		v := opened.at(0)
		if !v.muted || !strings.HasSuffix(v.url, "trailer.mp4") {
			t.Fatal("expected trailer only")
		}
		a.pauseForTray()
		if !v.isClosed() {
			t.Fatal("tray did not release preview")
		}
	})
	t.Run("MyTV", func(t *testing.T) {
		a, tt, opened := newTVTestApp(t, newFakeTVService())
		a.switchMode(modeTVBox)
		a.tvAddSubscription("", "http://nas/t4/tok")
		waitTV(t, a, tt, "home", func() bool { return tt.HasText("首页推荐") })
		hoverPluginCard(t, tt, "首页推荐", dramaHoverDelay)
		waitTV(t, a, tt, "preview", func() bool { return tt.HasText("暂停预览") })
		url, vod, headers, v := opened.last()
		if !vod || !v.muted || headers["Referer"] != "http://nas/" || url != "http://cdn/ep.m3u8" {
			t.Fatal("expected muted direct stream with headers")
		}
		tt.Move(0, 0)
		tt.Frame()
		if !v.isClosed() {
			t.Fatal("preview still open")
		}
	})
}

func TestDramaCancelledOpen1488(t *testing.T) {
	env := newPluginTestEnv(t)
	a, tt := env.a, env.tt
	begin := make(chan context.Context, 1)
	finish := make(chan struct{})
	late, next := &fakeHGVideoPlayer{}, &fakeHGVideoPlayer{}
	var overlap bool
	a.openPluginStream = func(ctx context.Context, url string, _ media.StreamOptions, _ bool) (players, error) {
		if strings.Contains(url, "av_manchang") {
			overlap = !late.isClosed()
			return players{vp: next}, nil
		}
		begin <- ctx
		<-finish
		return players{vp: late}, nil
	}
	a.switchMode(pluginMode("dongpian"))
	env.wait(t, "home", func() bool { return tt.HasText("凡人修仙传") })
	hoverPluginCard(t, tt, "凡人修仙传", dramaHoverDelay)
	env.wait(t, "opening", func() bool { return len(begin) > 0 })
	ctx := <-begin
	hoverPluginCard(t, tt, "漫长的季节", dramaHoverDelay)
	close(finish)
	if ctx.Err() == nil {
		t.Fatal("pending open not cancelled")
	}
	env.wait(t, "next preview", func() bool { return tt.HasText("暂停预览") })
	if overlap || late.Playing() || !late.isClosed() || !next.Playing() {
		t.Fatal("new preview must wait for the cancelled player to close")
	}
	click(t, tt, "漫长的季节")
	if !next.isClosed() {
		t.Fatal("main player did not release the preview")
	}
}
