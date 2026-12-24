package app

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/media"
	"douyin/internal/plugin"
	"douyin/internal/tvbox"
)

// pgsBox is a subtitle of one box in fill, in the middle of a line's place on
// a 1920×1080 frame.
func pgsBox(fill color.Color) *media.SubtitlePicture {
	im := image.NewRGBA(image.Rect(0, 0, 400, 60))
	draw.Draw(im, im.Rect, image.NewUniform(fill), image.Point{}, draw.Src)
	return &media.SubtitlePicture{W: 1920, H: 1080, Parts: []media.SubtitlePart{{X: 760, Y: 960, Image: im}}}
}

var pgsRed, pgsGreen = color.RGBA{255, 0, 0, 255}, color.RGBA{0, 255, 0, 255}

func pgsPlayer(rawURL string, opts media.StreamOptions, extra ...media.SubtitleTrack) *fakeMKVPlayer {
	pics := map[uint64]*media.SubtitlePicture{3: pgsBox(pgsRed), 4: pgsBox(pgsGreen)}
	return &fakeMKVPlayer{
		fakeHGVideoPlayer: &fakeHGVideoPlayer{url: rawURL, opts: opts, dur: 20 * time.Minute, pos: 5 * time.Second, volume: 1, speed: 1},
		subTracks: append([]media.SubtitleTrack{
			{TrackNum: 4, Codec: "S_HDMV/PGS", Language: "eng", Label: "English · PGS", Default: true},
			{TrackNum: 3, Codec: "S_HDMV/PGS", Language: "chi", Label: "中文 · PGS"},
		}, extra...),
		cues: map[uint64][]media.SubtitleCue{9: {{End: time.Minute, Text: "文本字幕"}}},
		picture: func(num uint64, _ time.Duration) (*media.SubtitlePicture, time.Duration, bool) {
			return pics[num], 0, false
		},
	}
}

// stageInk counts the pixels of c the window shows.
func stageInk(tt *ui.Tester, c color.RGBA) (n int) {
	tt.Frame()
	im := tt.Image()
	for i := 0; i < len(im.Pix); i += 4 {
		if im.Pix[i] == c.R && im.Pix[i+1] == c.G && im.Pix[i+2] == c.B {
			n++
		}
	}
	return n
}

// MyEmby shows a disc's PGS subtitles where there are no text ones: that of
// its 默认字幕语言 unasked, and the one picked or none from then on, through
// 服务器转码, which has none to offer, and back (#1355).
func TestPluginEmbyPGSSubtitles(t *testing.T) {
	open := func(t *testing.T, lang string, extra ...media.SubtitleTrack) (*pluginTestEnv, *pluginApp, func(url string)) {
		t.Helper()
		env := newPluginTestEnv(t)
		env.a.openPluginStream = func(_ context.Context, rawURL string, opts media.StreamOptions, _ bool) (players, error) {
			if strings.HasSuffix(rawURL, ".m3u8") {
				return players{vp: &fakeHGVideoPlayer{url: rawURL, dur: 20 * time.Minute, pos: 5 * time.Second, volume: 1, speed: 1}}, nil
			}
			return players{vp: pgsPlayer(rawURL, opts, extra...)}, nil
		}
		fake := newFakeEmbyDesktopPlugin()
		fake.configured = true
		fake.episodes = []plugin.EpisodeItem{{ID: "1", Number: 1, Title: "一", Token: "1"}}
		fake.stream = plugin.ResolvedStream{StreamURL: "http://emby.local/stream.mkv", URLKind: "mkv", SubtitleLang: lang}
		m := registerFakeEmbyDesktop(env.a, fake)
		m.ID = "emby"
		env.a.ensurePluginRegistry().RegisterCustom(m, func(man plugin.Manifest, _ plugin.RuntimeConfig, hist *plugin.HistoryStore) (plugin.Instance, error) {
			fake.M, fake.Hist = man, hist
			return fake, nil
		})
		internPluginManifest(m)
		env.a.switchMode(pluginMode("emby"))
		p := env.a.activePlugin()
		settled := func() {
			env.wait(t, "the stream", func() bool {
				return p.player != nil && !p.player.loading && p.player.pl.vp != nil && len(p.player.episodes) == 1
			})
		}
		env.a.pluginOpenCardFor(p, plugin.CatalogCard{ID: "work", Title: "漫长的季节", ContentKind: "movie"})
		settled()
		return env, p, func(url string) {
			fake.mu.Lock()
			fake.stream.StreamURL = url
			fake.mu.Unlock()
			env.a.pluginResolveAndPlay(p, p.player, "1", "", 0)
			settled()
		}
	}
	shows := func(t *testing.T, env *pluginTestEnv, when string, red, green bool) {
		t.Helper()
		if r, g := stageInk(env.tt, pgsRed) > 0, stageInk(env.tt, pgsGreen) > 0; r != red || g != green {
			t.Fatalf("%s: Chinese %v, English %v; want %v, %v", when, r, g, red, green)
		}
	}
	pick := func(t *testing.T, env *pluginTestEnv, p *pluginApp, label string) {
		t.Helper()
		p.player.subtitleOpen = true
		env.tt.Frame()
		if err := env.tt.Click(label); err != nil {
			t.Fatalf("pick %s: %v; texts=%q", label, err, env.tt.Texts())
		}
	}

	env, p, reopen := open(t, "zh-Hans")
	shows(t, env, "默认字幕语言 简体中文", true, false)
	pick(t, env, p, "内嵌 · English · PGS")
	shows(t, env, "picked English", false, true)
	reopen("http://emby.local/again.mkv")
	shows(t, env, "opened again", false, true)
	reopen("http://emby.local/master.m3u8")
	shows(t, env, "服务器转码", false, false)
	p.player.subtitleOpen = true
	env.tt.Frame()
	if slices.ContainsFunc(env.tt.Texts(), func(s string) bool { return strings.Contains(s, "PGS") }) {
		t.Fatalf("服务器转码 offers PGS: %q", env.tt.Texts())
	}
	p.player.subtitleOpen = false
	reopen("http://emby.local/again.mkv")
	shows(t, env, "back from it", false, true)
	pick(t, env, p, "关闭字幕")
	shows(t, env, "关闭字幕", false, false)
	reopen("http://emby.local/stream.mkv")
	shows(t, env, "关闭字幕, opened again", false, false)

	env, _, _ = open(t, "en")
	shows(t, env, "默认字幕语言 英语", false, true)
	env, _, _ = open(t, "off")
	shows(t, env, "默认字幕语言 关闭", false, false)
	env, _, _ = open(t, "zh-Hans", media.SubtitleTrack{TrackNum: 9, Codec: "S_TEXT/UTF8", Language: "chi", Label: "中文"})
	shows(t, env, "beside a text track", false, false)
	if !env.tt.HasText("文本字幕") {
		t.Fatalf("the text track is not shown: %q", env.tt.Texts())
	}
}

// An empty server track gives way to the file's text track of its language,
// and to its PGS one where that is all there is.
func TestPluginEmptySubtitlePrefersEmbeddedText(t *testing.T) {
	pgs := media.SubtitleTrack{TrackNum: 1, Codec: "S_HDMV/PGS", Language: "zh-Hans", Name: "简中", Label: "简中 · PGS"}
	text := media.SubtitleTrack{TrackNum: 2, Codec: "S_TEXT/ASS", Language: "chi", Label: "中文"}
	want := plugin.SubtitleTrack{Lang: "chi", Label: "简中 (SUBRIP)"}
	if got := pluginFindEmbeddedSubtitle([]media.SubtitleTrack{pgs, text}, want); got != 2 {
		t.Errorf("with a text track: %d, want 2", got)
	}
	if got := pluginFindEmbeddedSubtitle([]media.SubtitleTrack{pgs}, want); got != 1 {
		t.Errorf("with PGS alone: %d, want 1", got)
	}
}

// 影视 plays the same files: a Chinese PGS track shows unasked, and turned off
// it stays off through another quality.
func TestTVPGSSubtitles(t *testing.T) {
	svc := &fakeTVService{
		cfg: &tvbox.LoadedConfig{SourceURL: "http://sub.test/cfg.json", Sites: []tvbox.Site{{Key: "pan", Name: "网盘", Type: tvbox.SiteCMSJSON, API: "http://pan.test/api"}}},
		detail: &tvbox.VodDetail{Vod: tvbox.Vod{SiteKey: "pan", SiteName: "网盘", ID: "1", Title: "原盘"},
			Routes: []tvbox.PlayRoute{{Flag: "原盘", Episodes: []tvbox.Episode{{Name: "正片", URL: "ep"}}}}},
		play: &tvbox.PlayResult{URL: "http://cdn.test/a.mkv", Streams: []tvbox.PlayStream{{Label: "原画", URL: "http://cdn.test/a.mkv"}, {Label: "备用", URL: "http://cdn.test/b.mkv"}}},
	}
	a, tt, _ := newTVTestApp(t, svc)
	a.openTVStream = func(_ context.Context, url string, opts media.StreamOptions, _, _ bool) (players, error) {
		return players{vp: pgsPlayer(url, opts)}, nil
	}
	a.switchMode(modeTVBox)
	a.tvAddSubscription("", "http://sub.test/cfg.json")
	waitTV(t, a, tt, "config", func() bool { return a.tv != nil && a.tv.loaded != nil })
	a.tvOpenVod(tvbox.Vod{SiteKey: "pan", ID: "1", Title: "原盘"})
	playing := func() bool { return a.tv.player != nil && !a.tv.player.loading && a.tv.player.pl.vp != nil }
	waitTV(t, a, tt, "playing", playing)
	if stageInk(tt, pgsRed) == 0 || stageInk(tt, pgsGreen) > 0 {
		t.Fatal("the Chinese PGS track does not show")
	}
	a.tv.player.subMenuOpen = true
	tt.Frame()
	if err := tt.Click("关闭字幕"); err != nil {
		t.Fatal(err)
	}
	if stageInk(tt, pgsRed) > 0 {
		t.Fatal("关闭字幕 left it on screen")
	}
	a.tvSelectStream(a.tv.player, 1)
	waitTV(t, a, tt, "the other quality", playing)
	if stageInk(tt, pgsRed) > 0 {
		t.Fatal("another quality turned it on again")
	}
}

// A subtitle lies on the video as on the disc's frame, at any window size,
// also on a video whose black bars were cut off; the controls push it up.
func TestSubtitlePictureRects(t *testing.T) {
	t.Parallel()
	pic := &media.SubtitlePicture{W: 1920, H: 1080, Parts: []media.SubtitlePart{
		{X: 480, Y: 40, Image: image.NewRGBA(image.Rect(0, 0, 960, 40))},
		{X: 480, Y: 960, Image: image.NewRGBA(image.Rect(0, 0, 960, 40))},
		{X: 480, Y: 1010, Image: image.NewRGBA(image.Rect(0, 0, 960, 40))},
	}}
	for _, tc := range []struct {
		name         string
		vw, vh       int
		w, h, bottom float32
		want         [3]ui.Rect
	}{
		{"half size", 1920, 1080, 960, 540, 0, [3]ui.Rect{{X: 240, Y: 20, W: 480, H: 20}, {X: 240, Y: 480, W: 480, H: 20}, {X: 240, Y: 505, W: 480, H: 20}}},
		{"a 4K video", 3840, 2160, 960, 540, 0, [3]ui.Rect{{X: 240, Y: 20, W: 480, H: 20}, {X: 240, Y: 480, W: 480, H: 20}, {X: 240, Y: 505, W: 480, H: 20}}},
		{"bars at the sides", 1920, 1080, 1160, 540, 0, [3]ui.Rect{{X: 340, Y: 20, W: 480, H: 20}, {X: 340, Y: 480, W: 480, H: 20}, {X: 340, Y: 505, W: 480, H: 20}}},
		{"controls", 1920, 1080, 960, 540, 78, [3]ui.Rect{{X: 240, Y: 20, W: 480, H: 20}, {X: 240, Y: 417, W: 480, H: 20}, {X: 240, Y: 442, W: 480, H: 20}}},
		{"a cropped video, bars on the stage", 1920, 800, 960, 540, 0, [3]ui.Rect{{X: 240, Y: 20, W: 480, H: 20}, {X: 240, Y: 480, W: 480, H: 20}, {X: 240, Y: 505, W: 480, H: 20}}},
		{"a cropped video filling the stage", 1920, 800, 960, 400, 0, [3]ui.Rect{{X: 240, Y: 0, W: 480, H: 20}, {X: 240, Y: 355, W: 480, H: 20}, {X: 240, Y: 380, W: 480, H: 20}}},
	} {
		for i, got := range subtitlePictureRects(pic, tc.vw, tc.vh, tc.w, tc.h, tc.bottom) {
			w := tc.want[i]
			if d := math.Abs(float64(got.X-w.X)) + math.Abs(float64(got.Y-w.Y)) + math.Abs(float64(got.W-w.W)) + math.Abs(float64(got.H-w.H)); d > 0.01 {
				t.Errorf("%s: part %d at %+v, want %+v", tc.name, i, got, w)
			}
		}
	}
}

// The view is built again for the next subtitle, sooner at a higher speed, and
// not at all while the video is paused.
func TestSubtitlePictureFollowsTheClock(t *testing.T) {
	var asked atomic.Int32
	f := &fakeMKVPlayer{fakeHGVideoPlayer: &fakeHGVideoPlayer{}, picture: func(uint64, time.Duration) (*media.SubtitlePicture, time.Duration, bool) {
		asked.Add(1)
		return pgsBox(pgsRed), 2 * time.Second, false
	}}
	paused := false
	var sp subtitlePicture
	tt := ui.NewTester(func(c *ui.Context) {
		sp.draw(c, "s", f, 3, f, orientation{}, 0, paused, 2, ui.Rect{W: 960, H: 540}, 0)
	}, 960, 540)
	tt.Frame()
	n := asked.Load()
	tt.Advance(900 * time.Millisecond)
	if asked.Load() != n {
		t.Fatal("built before the subtitle changes")
	}
	tt.Advance(200 * time.Millisecond)
	if asked.Load() == n {
		t.Fatal("2 s of video at 2x did not build the view after 1 s")
	}
	paused = true
	tt.Frame()
	n = asked.Load()
	tt.Advance(5 * time.Second)
	if asked.Load() != n {
		t.Fatal("a paused video keeps building the view")
	}
}
