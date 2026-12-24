package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"douyin/internal/media"
	"douyin/internal/plugin"
)

func TestPluginEmbeddedSubtitleMatching(t *testing.T) {
	subs := []media.SubtitleTrack{
		{TrackNum: 1, Language: "fre", Name: "SDH", Label: "Français · SDH"},
		{TrackNum: 2, Language: "chi", Name: "繁體中文", Label: "繁體中文"},
		{TrackNum: 3, Language: "zh-Hans", Name: "Simplified", Label: "简体中文 · Simplified"},
		{TrackNum: 4, Language: "en-GB", Name: "Forced", Label: "English · Forced", Forced: true},
		{TrackNum: 5, Language: "en-GB", Name: "British", Label: "English · British"},
		{TrackNum: 6, Language: "it", Label: "Italiano"},
		{TrackNum: 7, Language: "est", Label: "EST"},
		{TrackNum: 8, Name: "导演评论", Label: "导演评论"},
	}
	for _, tc := range []struct {
		lang, label string
		forced      bool
		want        uint64
	}{
		{"chi", "简体中文 (SUBRIP)", false, 3},
		{"chi", "Chinese Traditional (繁體中文 SUBRIP)", false, 2},
		{"eng", "English (SUBRIP)", false, 5},
		{"eng", "English (Forced SUBRIP)", true, 4},
		{"eng", "SDH (English SUBRIP)", false, 5}, // not the French SDH
		{"ita", "Italian (SUBRIP)", false, 6},
		{"spa", "Spanish (SUBRIP)", false, 0}, // Estonian's est is not es
		{"jpn", "Japanese", false, 0},
		{"", "导演评论 (SUBRIP)", false, 8},
		{"", "Undetermined (SUBRIP)", false, 0},
	} {
		if got := pluginFindEmbeddedSubtitle(subs, plugin.SubtitleTrack{Lang: tc.lang, Label: tc.label, Forced: tc.forced}); got != tc.want {
			t.Errorf("%s %q stands in as track %d, want %d", tc.lang, tc.label, got, tc.want)
		}
	}
}

// subtitleEnv plays an MKV of three embedded subtitles through the plugin id.
// Its server's tracks load empty, but for ext.srt; hold, set, keeps an answer.
type subtitleEnv struct {
	*pluginTestEnv
	p    *pluginApp
	fake *fakeEmbyDesktopPlugin
	mu   sync.Mutex
	hold chan struct{}
}

func newSubtitleEnv(t *testing.T, id string, def string) *subtitleEnv {
	t.Helper()
	e := &subtitleEnv{pluginTestEnv: newPluginTestEnv(t)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		hold := e.hold
		e.mu.Unlock()
		if hold != nil {
			<-hold
		}
		switch {
		case r.URL.Path == "/ext.srt":
			io.WriteString(w, "1\n00:00:00,000 --> 00:01:00,000\n外挂字幕\n")
		case r.URL.Path == "/broken.srt":
			http.Error(w, "gone", http.StatusNotFound)
		default:
			io.WriteString(w, "WEBVTT\n\n")
		}
	}))
	t.Cleanup(srv.Close)
	e.a.openPluginStream = func(_ context.Context, rawURL string, opts media.StreamOptions, _ bool) (players, error) {
		vp := &fakeHGVideoPlayer{url: rawURL, opts: opts, dur: 20 * time.Minute, pos: 5 * time.Second, volume: 1, speed: 1}
		if strings.HasSuffix(rawURL, ".m3u8") {
			return players{vp: vp}, nil
		}
		cue := func(s string) []media.SubtitleCue { return []media.SubtitleCue{{End: 20 * time.Second, Text: s}} }
		return players{vp: &fakeMKVPlayer{fakeHGVideoPlayer: vp,
			subTracks: []media.SubtitleTrack{
				{TrackNum: 1, Language: "ger", Label: "Deutsch", Default: true},
				{TrackNum: 2, Language: "eng", Label: "English"},
				{TrackNum: 3, Language: "zh-Hans", Label: "简体中文"},
			},
			cues: map[uint64][]media.SubtitleCue{1: cue("Deutsch hier"), 2: cue("English here"), 3: cue("内嵌简中")},
		}}, nil
	}
	tracks := []plugin.SubtitleTrack{
		{ID: "de", Lang: "ger", Label: "德语 (SUBRIP)", Format: "srt", URL: srv.URL + "/de.srt"},
		{ID: "en", Lang: "eng", Label: "英语 (SUBRIP)", Format: "srt", URL: srv.URL + "/en.srt"},
		{ID: "zh", Lang: "chi", Label: "简中 (SUBRIP)", Format: "srt", URL: srv.URL + "/zh.srt"},
		{ID: "ext", Lang: "chi", Label: "简中外挂", Format: "srt", URL: srv.URL + "/ext.srt"},
		{ID: "broken", Lang: "eng", Label: "坏字幕", Format: "srt", URL: srv.URL + "/broken.srt"},
	}
	for i := range tracks {
		tracks[i].Default = tracks[i].ID == def
	}
	e.fake = newFakeEmbyDesktopPlugin()
	e.fake.configured = true
	e.fake.episodes = []plugin.EpisodeItem{{ID: "1", Number: 1, Title: "一", Token: "1"}, {ID: "2", Number: 2, Title: "二", Token: "2"}}
	e.fake.stream = plugin.ResolvedStream{StreamURL: "http://emby.local/stream.mkv", URLKind: "mkv", Subtitles: tracks}
	m := registerFakeEmbyDesktop(e.a, e.fake)
	m.ID = id
	e.a.ensurePluginRegistry().RegisterCustom(m, func(man plugin.Manifest, _ plugin.RuntimeConfig, hist *plugin.HistoryStore) (plugin.Instance, error) {
		e.fake.M, e.fake.Hist = man, hist
		return e.fake, nil
	})
	internPluginManifest(m)
	e.a.switchMode(pluginMode(id))
	e.p = e.a.activePlugin()
	return e
}

func (e *subtitleEnv) open(t *testing.T) {
	t.Helper()
	e.a.pluginOpenCardFor(e.p, plugin.CatalogCard{ID: "work", Title: "片", ContentKind: "movie"})
	e.settled(t)
}

// settled waits until the stream plays and its subtitle is read.
func (e *subtitleEnv) settled(t *testing.T) {
	t.Helper()
	e.wait(t, "the stream and its subtitle", func() bool {
		pl := e.p.player
		return pl != nil && !pl.loading && pl.pl.vp != nil && !pl.subLoading && len(pl.subTracks) > 0
	})
}

// shows checks the subtitle on screen; "" for none.
func (e *subtitleEnv) shows(t *testing.T, when, want string) {
	t.Helper()
	e.tt.Frame()
	if got := e.p.player.activeSubtitle(5 * time.Second); got != want {
		t.Fatalf("%s: subtitle %q, want %q", when, got, want)
	}
}

func (e *subtitleEnv) pick(t *testing.T, label string) {
	t.Helper()
	e.p.player.subtitleOpen = true
	e.tt.Frame()
	if err := e.tt.Click(label); err != nil {
		t.Fatalf("pick %s: %v", label, err)
	}
	e.settled(t)
}

func (e *subtitleEnv) reopen(t *testing.T, url string) {
	t.Helper()
	e.fake.mu.Lock()
	e.fake.stream.StreamURL = url
	e.fake.mu.Unlock()
	e.a.pluginResolveAndPlay(e.p, e.p.player, "1", "", 0)
	e.settled(t)
}

func assertSubtitleFollowsPluginDefault(t *testing.T, id string) {
	t.Helper()
	e := newSubtitleEnv(t, id, "ext")
	e.a.subtitleLang = "en"
	e.open(t)
	e.shows(t, "默认字幕语言 外挂", "外挂字幕")

	e = newSubtitleEnv(t, id, "en")
	e.open(t)
	e.shows(t, "默认字幕语言 英语", "English here")

	e = newSubtitleEnv(t, id, "")
	e.open(t)
	e.shows(t, "默认字幕语言 关闭", "")

	e = newSubtitleEnv(t, id, "broken")
	e.open(t)
	e.shows(t, "a track that failed to load", "")
}

func assertSubtitleKeepsUserPick(t *testing.T, id string) {
	t.Helper()
	const mkv, hls = "http://emby.local/again.mkv", "http://emby.local/master.m3u8"
	e := newSubtitleEnv(t, id, "en")
	e.open(t)
	e.pick(t, "简中外挂")
	e.shows(t, "picked the server's", "外挂字幕")
	e.reopen(t, mkv)
	e.shows(t, "the server's, opened again", "外挂字幕")

	e.pick(t, "内嵌 · Deutsch")
	e.reopen(t, mkv)
	e.shows(t, "the embedded one, opened again", "Deutsch hier")

	e.pick(t, "简中 (SUBRIP)")
	e.shows(t, "an empty one", "内嵌简中")
	e.reopen(t, hls)
	e.shows(t, "a line without embedded tracks", "")
	e.reopen(t, mkv)
	e.shows(t, "back from it", "内嵌简中")

	e.pick(t, "关闭字幕")
	e.reopen(t, mkv)
	e.shows(t, "关闭字幕, opened again", "")
}

// MyEmby plays the track its 默认字幕语言 marks, the embedded one of that
// language where the server's is empty, and none where it marks none.
func TestPluginEmbySubtitleFollowsItsDefaultLanguage(t *testing.T) {
	assertSubtitleFollowsPluginDefault(t, "emby")
}

// MyJellyfin follows its own 默认字幕语言 identically to MyEmby.
func TestPluginJellyfinSubtitleFollowsItsDefaultLanguage(t *testing.T) {
	assertSubtitleFollowsPluginDefault(t, "jellyfin")
}

// Every other plugin's subtitle is picked as before: the app's language over
// the plugin's default, and an empty one stays empty.
func TestPluginSubtitlePickOfOtherPluginsIsUnchanged(t *testing.T) {
	e := newSubtitleEnv(t, "other", "en")
	e.a.subtitleLang = "zh-Hans"
	e.open(t)
	if pl := e.p.player; pl.subIdx != 2 || pl.embedSubNum != 0 {
		t.Fatalf("picked track %d, embedded %d; want the Chinese one", pl.subIdx, pl.embedSubNum)
	}
}

// What the user picked, or 关闭字幕, stays through the same episode opened
// again, and a server track with text can still be picked beside an embedded
// one of its language.
func TestPluginEmbySubtitleKeepsWhatTheUserPicked(t *testing.T) {
	assertSubtitleKeepsUserPick(t, "emby")
}

func TestPluginJellyfinSubtitleKeepsWhatTheUserPicked(t *testing.T) {
	assertSubtitleKeepsUserPick(t, "jellyfin")
}

// An answer that comes after the user turned subtitles off, or after the next
// episode opened, changes nothing.
func TestPluginEmbyLateEmptySubtitleIsDropped(t *testing.T) {
	for _, next := range []bool{false, true} {
		e := newSubtitleEnv(t, "emby", "en")
		hold := make(chan struct{})
		release := sync.OnceFunc(func() { close(hold) })
		t.Cleanup(release)
		e.hold = hold
		e.a.pluginOpenCardFor(e.p, plugin.CatalogCard{ID: "work", Title: "片", ContentKind: "movie"})
		e.wait(t, "the subtitle on its way", func() bool { return e.p.player != nil && e.p.player.subLoading && len(e.p.player.episodes) == 2 })
		if next {
			e.fake.mu.Lock()
			e.fake.stream.Subtitles = slices.Clone(e.fake.stream.Subtitles)
			for i := range e.fake.stream.Subtitles { // the next episode has none in that language
				e.fake.stream.Subtitles[i].Default = false
			}
			e.fake.mu.Unlock()
			e.a.pluginPlayEpisodeFor(e.p, 1)
			e.settled(t)
		} else {
			e.pick(t, "关闭字幕")
		}
		release()
		frames := 0
		e.wait(t, "the late answer", func() bool { frames++; return frames > 25 })
		e.shows(t, fmt.Sprintf("next episode %v", next), "")
	}
}
