package app

import (
	"context"
	"io"
	"path/filepath"
	"testing"

	"douyin/internal/yt"
)

type ytMixService struct{ *stubYTService }

func (s ytMixService) WatchDetailInPlaylist(_ context.Context, id, channel, list string) (yt.VideoDetail, error) {
	if list != "RDmix" {
		return yt.VideoDetail{}, nil
	}
	tracks := []yt.Video{
		{ID: "aaaaaaaaaaa", Title: "第一首", Author: "歌手 A", DurationText: "3:01", PlaylistID: list},
		{ID: "bbbbbbbbbbb", Title: "第二首", Author: "歌手 B", DurationText: "2:58", PlaylistID: list},
		{ID: "ccccccccccc", Title: "第三首", Author: "歌手 C", DurationText: "4:11", PlaylistID: list},
	}
	if id == tracks[0].ID {
		tracks = tracks[:2]
	} else {
		tracks = tracks[1:]
	}
	return yt.VideoDetail{Playlist: yt.Playlist{Title: "每日精选", Items: tracks}, Related: []yt.Video{{ID: "ddddddddddd", Title: "其他视频"}}}, nil
}

func TestYTMixPlayback(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	a, tt, _ := ytPlayerHarness(t, file, nil, nil)
	svc := a.yt.svc.(*stubYTService)
	page := yt.FeedPage{Items: []yt.Video{
		{ID: "aaaaaaaaaaa", Title: "单曲"},
		{ID: "aaaaaaaaaaa", Title: "常听的歌", PlaylistID: "RDmix", IsMix: true, PlaylistBadge: "50+ 首曲目"},
	}}
	svc.mu.Lock()
	svc.homeFn = func(context.Context, string) (yt.FeedPage, error) { return page, nil }
	svc.searchFn = func(context.Context, string, string) (yt.FeedPage, error) { return page, nil }
	svc.mu.Unlock()
	a.yt.svc = ytMixService{svc}
	a.ytLoadHome(true)
	waitYTPost(t, a, tt, func() bool { return a.yt.home.loaded })
	if !tt.HasText("合辑") || !tt.HasText("单曲") || !tt.HasText("50+ 首曲目") {
		t.Fatalf("home cards = %q", tt.Texts())
	}
	a.ytSearch("常听的歌")
	waitYTPost(t, a, tt, func() bool { return a.yt.top().results.loaded })
	if !tt.HasText("合辑") || !tt.HasText("单曲") {
		t.Fatalf("search cards = %q", tt.Texts())
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %s: %v, texts = %q", label, err, tt.Texts())
		}
	}
	waitTrack := func(id, visible string) {
		t.Helper()
		waitYTPost(t, a, tt, func() bool {
			p := a.yt.player
			return p != nil && p.video.ID == id && p.pl.vp != nil && !p.paused && tt.HasText(visible)
		})
	}
	click("常听的歌")
	waitTrack("aaaaaaaaaaa", "第二首")
	if !tt.HasText("每日精选") || !tt.HasText("正在播放") || !tt.HasText("自动连播") || a.autoNext {
		t.Fatalf("initial queue = %q, autoplay = %v", tt.Texts(), a.autoNext)
	}
	click("自动连播开关")
	flushTestSettings(t, a)
	reloaded := &app{}
	reloaded.loadSettings(file)
	if !reloaded.autoNext {
		t.Fatal("autoplay was not saved")
	}
	finish := func() {
		fp := a.yt.player.pl.vp.(*fakeHGVideoPlayer)
		fp.Seek(fp.Duration())
		tt.Frame()
	}
	finish()
	waitTrack("bbbbbbbbbbb", "第三首")
	if !tt.HasText("第一首") || len(a.yt.player.playlist.Items) != 3 {
		t.Fatalf("refreshed radio = %q", tt.Texts())
	}
	click("第三首")
	waitTrack("ccccccccccc", "第二首")
	finish()
	if !a.yt.player.paused || a.yt.player.video.ID != "ccccccccccc" {
		t.Fatal("end of queue advanced into recommendations")
	}
	click("上一首")
	waitTrack("bbbbbbbbbbb", "第一首")
	click("自动连播开关")
	finish()
	if a.autoNext || !a.yt.player.paused || a.yt.player.video.ID != "bbbbbbbbbbb" {
		t.Fatal("autoplay off should pause on the second track")
	}
	click("下一首")
	waitTrack("ccccccccccc", "正在播放")
}

func TestYTPlaylistArrivesAfterEOF(t *testing.T) {
	t.Parallel()
	a, tt, _ := ytPlayerHarness(t, filepath.Join(t.TempDir(), "settings.json"), nil, nil)
	a.autoNext = true
	// The original Service can still supply a queue through WatchDetail.
	svc := a.yt.svc.(*stubYTService)
	release := make(chan struct{})
	svc.watchDetailFn = func(ctx context.Context, id, channel string, needPage bool) (yt.VideoDetail, error) {
		select {
		case <-release:
		case <-ctx.Done():
			return yt.VideoDetail{}, ctx.Err()
		}
		return yt.VideoDetail{Playlist: yt.Playlist{Items: []yt.Video{{ID: "A"}, {ID: "B"}}}}, nil
	}
	a.ytOpenVideo(yt.Video{ID: "A", PlaylistID: "RDmix"})
	waitYTPost(t, a, tt, func() bool { return a.yt.player.pl.vp != nil })
	p := a.yt.player
	a.ytUpdatePlayback(p, p.duration(), p.duration())
	close(release)
	waitYTPost(t, a, tt, func() bool { return a.yt.player.video.ID == "B" && a.yt.player.pl.vp != nil })
	if a.yt.player.video.PlaylistID != "RDmix" || a.yt.player.paused {
		t.Fatal("late queue should start B in the same playlist")
	}
}

func TestYTRelatedAutoAdvance(t *testing.T) {
	t.Parallel()
	a, tt, _ := ytPlayerHarness(t, filepath.Join(t.TempDir(), "settings.json"), nil, nil)
	svc := a.yt.svc.(*stubYTService)
	watch := svc.watchFn
	svc.watchFn = func(ctx context.Context, id string) (*yt.WatchSession, error) {
		ws, err := watch(ctx, id)
		ws.Detail.Related = []yt.Video{{ID: "live", Title: "直播", IsLive: true}, {ID: "A", Title: "第一条"}}
		if id == "A" {
			ws.Detail.Related = append(ws.Detail.Related, yt.Video{ID: "mix", Title: "音乐推荐", PlaylistID: "RDmix"}, yt.Video{ID: "B", Title: "第二条"})
		}
		return ws, err
	}
	p := ytOpenAndWait(t, a, tt, "A")
	if !tt.HasText("合辑") || !tt.HasText("自动连播") {
		t.Fatalf("related panel = %q", tt.Texts())
	}
	if err := tt.Click("自动连播开关"); err != nil {
		t.Fatal(err)
	}
	p.pl.vp.(*fakeHGVideoPlayer).err = io.EOF
	tt.Frame()
	waitYTPost(t, a, tt, func() bool { return a.yt.player.video.ID == "B" && a.yt.player.pl.vp != nil })
	p = a.yt.player
	a.ytUpdatePlayback(p, p.duration(), p.duration())
	if a.yt.player != p || !p.paused || !p.finished {
		t.Fatal("B should stop instead of returning to A or jumping to a live stream")
	}
}
