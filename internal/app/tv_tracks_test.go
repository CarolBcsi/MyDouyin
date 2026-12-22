package app

import (
	"context"
	"sync"
	"testing"
	"time"

	"douyin/internal/media"
	"douyin/internal/tvbox"
)

type fakeMKVPlayer struct {
	*fakeHGVideoPlayer
	mu          sync.RWMutex
	audioTracks []media.AudioTrack
	activeAudio uint64
	subTracks   []media.SubtitleTrack
	cues        map[uint64][]media.SubtitleCue
	picture     func(trackNum uint64, at time.Duration) (*media.SubtitlePicture, time.Duration, bool)
}

func (f *fakeMKVPlayer) MKVTracks() ([]media.AudioTrack, uint64, []media.SubtitleTrack) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.audioTracks, f.activeAudio, f.subTracks
}

func (f *fakeMKVPlayer) MKVSubtitleAt(trackNum uint64, at time.Duration) string {
	f.mu.RLock()
	defer f.mu.RUnlock()
	for _, c := range f.cues[trackNum] {
		if at >= c.Start && at < c.End {
			return c.Text
		}
	}
	return ""
}

func (f *fakeMKVPlayer) MKVSubtitlePicture(trackNum uint64, at time.Duration) (*media.SubtitlePicture, time.Duration, bool) {
	if f.picture == nil {
		return nil, 0, false
	}
	return f.picture(trackNum, at)
}

func (f *fakeMKVPlayer) addCue(trackNum uint64, cue media.SubtitleCue) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cues == nil {
		f.cues = make(map[uint64][]media.SubtitleCue)
	}
	f.cues[trackNum] = append(f.cues[trackNum], cue)
}

func TestTVMKVMultiAudioAndEmbeddedSubtitlesUI(t *testing.T) {
	svc := &fakeTVService{
		cfg: &tvbox.LoadedConfig{
			SourceURL: "http://sub.test/cfg.json",
			Sites:     []tvbox.Site{{Key: "pan", Name: "网盘测试", Type: tvbox.SiteCMSJSON, API: "http://pan.test/api"}},
		},
		detail: &tvbox.VodDetail{
			Vod: tvbox.Vod{SiteKey: "pan", SiteName: "网盘测试", ID: "mkv-1", Title: "双音轨内嵌字幕测试片"},
			Routes: []tvbox.PlayRoute{{
				Flag:     "原盘MKV",
				Episodes: []tvbox.Episode{{Name: "正片", URL: "ep-mkv-1"}},
			}},
		},
		play: &tvbox.PlayResult{URL: "http://cdn.test/movie.mkv"},
	}

	a, tt, _ := newTVTestApp(t, svc)
	a.switchMode(modeTVBox)
	a.tvAddSubscription("", "http://sub.test/cfg.json")
	waitTV(t, a, tt, "config loaded", func() bool {
		if a.tv == nil || a.tv.loaded == nil {
			return false
		}
		_, ok := a.tv.site("pan")
		return ok
	})

	audioTracks := []media.AudioTrack{
		{TrackNum: 2, Codec: "AAC", Language: "chi", Name: "国语", Channels: 2, Default: true, Label: "国语 · AAC 2.0"},
		{TrackNum: 3, Codec: "E-AC-3", Language: "en-US", Channels: 6, Default: false, Label: "English · E-AC-3 5.1"},
	}
	subTracks := []media.SubtitleTrack{
		{TrackNum: 4, Codec: "S_TEXT/UTF8", Language: "zh-Hans", Name: "简中", Default: true, Label: "简中"},
		{TrackNum: 5, Codec: "S_TEXT/ASS", Language: "eng", Name: "ASS 双语", Default: false, Label: "English · ASS 双语"},
	}

	var mu sync.Mutex
	var openOpts []media.StreamOptions
	var curPlayer *fakeMKVPlayer

	a.openTVStream = func(_ context.Context, rawURL string, opts media.StreamOptions, _ bool, _ bool) (players, error) {
		active := uint64(2)
		if opts.AudioTrack != 0 {
			active = opts.AudioTrack
		}
		fp := &fakeMKVPlayer{
			fakeHGVideoPlayer: &fakeHGVideoPlayer{url: rawURL, opts: opts, dur: 120 * time.Second, volume: 1, speed: 1},
			audioTracks:       audioTracks,
			activeAudio:       active,
			subTracks:         subTracks,
			cues: map[uint64][]media.SubtitleCue{
				4: {{Start: 1 * time.Second, End: 4 * time.Second, Text: "第一行\n第二行 & 字幕"}},
				5: {{Start: 1 * time.Second, End: 4 * time.Second, Text: "Hello,\nWorld!"}},
			},
		}
		mu.Lock()
		openOpts = append(openOpts, opts)
		curPlayer = fp
		mu.Unlock()
		return players{vp: fp}, nil
	}

	a.tvOpenVod(tvbox.Vod{SiteKey: "pan", SiteName: "网盘测试", ID: "mkv-1", Title: "双音轨内嵌字幕测试片"})
	waitTV(t, a, tt, "mkv stream opened", func() bool {
		return a.tv.player != nil && a.tv.player.pl.vp != nil && !a.tv.player.loading
	})

	tp := a.tv.player
	if tp.audioTrackNum != 2 || len(tp.audioTracks) != 2 {
		t.Fatalf("audioTracks = %+v active=%d, want 2 tracks active=2", tp.audioTracks, tp.audioTrackNum)
	}
	if tp.embedSubNum != 4 {
		t.Fatalf("auto-picked embedded subtitle = %d, want 4 (Chinese default)", tp.embedSubNum)
	}

	// 1. Embedded UTF-8 subtitle renders at 2s.
	mu.Lock()
	p0 := curPlayer
	mu.Unlock()
	p0.Seek(2 * time.Second)
	tt.Frame()
	if !tt.HasText("第一行\n第二行 & 字幕") {
		t.Fatalf("expected embedded UTF-8 subtitle at 2s, got texts: %q", tt.Texts())
	}

	// 2. Live streaming cue arrival after seeking to 10s (no static reload needed).
	p0.Seek(10 * time.Second)
	tt.Frame()
	if tt.HasText("跳转后的字幕") {
		t.Fatalf("unexpected future cue before segment streamed")
	}
	p0.addCue(4, media.SubtitleCue{Start: 9 * time.Second, End: 12 * time.Second, Text: "跳转后的字幕"})
	p0.addCue(5, media.SubtitleCue{Start: 10 * time.Second, End: 13 * time.Second, Text: "After Seek\nSecond Line"})
	tt.Frame()
	if !tt.HasText("跳转后的字幕") {
		t.Fatalf("expected live-collected embedded cue at 10s, got texts: %q", tt.Texts())
	}

	// 3. Open 「字幕」 menu and switch to the embedded ASS subtitle track.
	if err := tt.Click("字幕：字幕"); err != nil {
		t.Fatalf("open subtitle menu: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("内嵌") || !tt.HasText("简中") || !tt.HasText("English · ASS 双语") {
		t.Fatalf("embedded subtitle entries missing in menu: %q", tt.Texts())
	}
	if err := tt.Click("内嵌 · English · ASS 双语"); err != nil {
		t.Fatalf("select embedded ASS track: %v; texts=%q", err, tt.Texts())
	}
	p0.Seek(11 * time.Second)
	tt.Frame()
	if tp.embedSubNum != 5 {
		t.Fatalf("embedSubNum = %d, want 5", tp.embedSubNum)
	}
	if !tt.HasText("After Seek\nSecond Line") {
		t.Fatalf("expected embedded ASS cue at 11s, got texts: %q", tt.Texts())
	}

	// 4. Open 「音轨」 menu and switch to track 3 while playing at 11s.
	if err := tt.Click("音轨：国语 · AAC 2.0"); err != nil {
		t.Fatalf("open audio menu: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("国语 · AAC 2.0") || !tt.HasText("English · E-AC-3 5.1") {
		t.Fatalf("audio track options missing in menu: %q", tt.Texts())
	}
	if err := tt.Click("English · E-AC-3 5.1"); err != nil {
		t.Fatalf("click second audio track: %v; texts=%q", err, tt.Texts())
	}
	waitTV(t, a, tt, "reopened with audio track 3", func() bool {
		mu.Lock()
		n := len(openOpts)
		mu.Unlock()
		return n >= 2 && !tp.loading && tp.pl.vp != nil
	})
	mu.Lock()
	gotOpt := openOpts[1]
	p1 := curPlayer
	mu.Unlock()
	if gotOpt.AudioTrack != 3 || tp.audioTrackNum != 3 {
		t.Fatalf("audio switch: opt=%d active=%d, want 3", gotOpt.AudioTrack, tp.audioTrackNum)
	}
	if tp.paused {
		t.Fatal("audio switch while playing unexpectedly paused playback")
	}
	if pos := p1.Position(); pos != 11*time.Second {
		t.Fatalf("reopened stream position = %v, want 11s", pos)
	}
	if tp.embedSubNum != 5 {
		t.Fatalf("embedded subtitle selection lost across audio switch: got %d, want 5", tp.embedSubNum)
	}

	// 5. Pause playback, then switch back to audio track 2: must preserve paused state and position.
	a.tvTogglePlay()
	if !tp.paused {
		t.Fatal("expected player to be paused")
	}
	p1.Seek(25 * time.Second)
	tt.Frame()
	if err := tt.Click("音轨：English · E-AC-3 5.1"); err != nil {
		t.Fatalf("reopen audio menu: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("国语 · AAC 2.0"); err != nil {
		t.Fatalf("switch back to audio track 2: %v; texts=%q", err, tt.Texts())
	}
	waitTV(t, a, tt, "reopened paused with audio track 2", func() bool {
		mu.Lock()
		n := len(openOpts)
		mu.Unlock()
		return n >= 3 && !tp.loading && tp.pl.vp != nil
	})
	mu.Lock()
	gotOpt2 := openOpts[2]
	p2 := curPlayer
	mu.Unlock()
	if gotOpt2.AudioTrack != 2 || tp.audioTrackNum != 2 {
		t.Fatalf("second audio switch: opt=%d active=%d, want 2", gotOpt2.AudioTrack, tp.audioTrackNum)
	}
	if !tp.paused || p2.Playing() {
		t.Fatalf("audio switch while paused did not preserve paused state: tp.paused=%v playing=%v", tp.paused, p2.Playing())
	}
	if pos := p2.Position(); pos != 25*time.Second {
		t.Fatalf("paused audio switch position = %v, want 25s", pos)
	}

	// 6. Disable subtitles via 「关闭字幕」 and verify it stays off after another audio switch.
	if err := tt.Click("字幕：字幕"); err != nil {
		t.Fatalf("open subtitle menu for off: %v", err)
	}
	tt.Frame()
	if err := tt.Click("关闭字幕"); err != nil {
		t.Fatalf("click 关闭字幕: %v", err)
	}
	p2.Seek(2 * time.Second)
	tt.Frame()
	if tp.embedSubNum != 0 || tt.HasText("Hello,\nWorld!") || tt.HasText("第一行\n第二行 & 字幕") {
		t.Fatalf("subtitle did not turn off: embedSubNum=%d texts=%q", tp.embedSubNum, tt.Texts())
	}
}

func TestTVMKVSingleAudioHidesMenuAndEnglishTranslations(t *testing.T) {
	svc := &fakeTVService{
		cfg: &tvbox.LoadedConfig{
			SourceURL: "http://sub.test/cfg.json",
			Sites:     []tvbox.Site{{Key: "pan", Name: "Netdisk", Type: tvbox.SiteCMSJSON, API: "http://pan.test/api"}},
		},
		detail: &tvbox.VodDetail{
			Vod: tvbox.Vod{SiteKey: "pan", SiteName: "Netdisk", ID: "mkv-2", Title: "Demo MKV"},
			Routes: []tvbox.PlayRoute{{
				Flag:     "MKV",
				Episodes: []tvbox.Episode{{Name: "EP1", URL: "ep-mkv-2"}},
			}},
		},
		play: &tvbox.PlayResult{URL: "http://cdn.test/single.mkv"},
	}

	a, tt, _ := newTVTestApp(t, svc)
	a.switchMode(modeTVBox)
	a.tvAddSubscription("", "http://sub.test/cfg.json")
	waitTV(t, a, tt, "config loaded", func() bool {
		if a.tv == nil || a.tv.loaded == nil {
			return false
		}
		_, ok := a.tv.site("pan")
		return ok
	})

	// Single audio track: 「音轨」 button must stay hidden.
	a.openTVStream = func(_ context.Context, rawURL string, opts media.StreamOptions, _ bool, _ bool) (players, error) {
		return players{vp: &fakeMKVPlayer{
			fakeHGVideoPlayer: &fakeHGVideoPlayer{url: rawURL, opts: opts, dur: 60 * time.Second, volume: 1, speed: 1},
			audioTracks:       []media.AudioTrack{{TrackNum: 2, Codec: "AAC", Channels: 2, Default: true, Label: "国语 · AAC 2.0"}},
			activeAudio:       2,
		}}, nil
	}
	a.tvOpenVod(tvbox.Vod{SiteKey: "pan", SiteName: "Netdisk", ID: "mkv-2", Title: "Demo MKV"})
	waitTV(t, a, tt, "single-audio mkv opened", func() bool {
		return a.tv.player != nil && a.tv.player.pl.vp != nil && !a.tv.player.loading
	})
	tt.Frame()
	if tt.HasText("音轨") {
		t.Fatalf("audio button should be hidden with only 1 audio track: %q", tt.Texts())
	}

	// English UI check with multi-audio + embedded subtitle.
	setUILang(langEnglish)
	defer setUILang("")
	tp := a.tv.player
	tp.audioTracks = []media.AudioTrack{
		{TrackNum: 2, Codec: "AAC", Language: "chi", Name: "国语", Channels: 2, Default: true, Label: "国语 · AAC 2.0"},
		{TrackNum: 3, Codec: "E-AC-3", Language: "eng", Channels: 6, Label: "English · E-AC-3 5.1"},
	}
	tp.embedSubs = []media.SubtitleTrack{
		{TrackNum: 4, Codec: "S_TEXT/UTF8", Language: "zh-Hans", Default: true, Label: "简体中文"},
	}
	tp.embedSubNum = 4
	tt.Frame()
	if !tt.HasText("Audio") {
		t.Fatalf("expected English 'Audio' button, got: %q", tt.Texts())
	}
	if err := tt.Click(tl("字幕：字幕")); err != nil {
		t.Fatalf("open English subtitle menu: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if !tt.HasText("Embedded") || !tt.HasText("Simplified Chinese") {
		t.Fatalf("expected English embedded subtitle labels, got: %q", tt.Texts())
	}
}
