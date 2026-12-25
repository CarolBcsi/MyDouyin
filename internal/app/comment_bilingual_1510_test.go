package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"douyin/internal/media"
	"douyin/internal/plugin"
	"douyin/internal/yt"
)

// #1510: 一键翻译 translates every foreign comment loaded, many to a request;
// 自动双语 does so by itself, the next page's too, with each original kept,
// and off puts the originals back. A refused batch drops the rest.
func TestYTCommentsTranslateAllAndBilingual(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var batches [][]string
	refuse := false
	more := func(from, n int) (out []yt.Comment) {
		for i := range n {
			out = append(out, yt.Comment{ID: fmt.Sprint("c", from+i), Author: "Ken", Text: fmt.Sprint("comment ", from+i)})
		}
		return out
	}
	svc := &stubYTService{
		watchFn: func(_ context.Context, videoID string) (*yt.WatchSession, error) {
			return &yt.WatchSession{
				VideoID:      videoID,
				ServerABRURL: "https://rr1.googlevideo.com/videoplayback", UstreamerConfig: []byte("cfg"),
				Formats: []yt.Format{{Itag: 137, MimeType: "video/mp4", Codecs: "avc1.640028", Height: 1080, Width: 1920, FPS: 30, IsVideo: true}},
				Detail:  yt.VideoDetail{Video: yt.Video{ID: videoID, Title: "Comments", DurationSec: 120}, CommentsToken: "cm"},
			}, nil
		},
		commentsFn: func(context.Context, string) (yt.CommentPage, error) {
			return yt.CommentPage{Items: append([]yt.Comment{{ID: "zh", Author: "小明", Text: "这是一条中文评论"}}, more(0, 14)...)}, nil
		},
		transSubFn: func(_ context.Context, cues []yt.SubtitleCue, _ string) ([]yt.SubtitleCue, error) {
			mu.Lock()
			defer mu.Unlock()
			var texts []string
			out := slices.Clone(cues)
			for i := range out {
				texts = append(texts, out[i].Text)
				out[i].Translated = strings.Replace(out[i].Text, "comment", "评论", 1)
			}
			batches = append(batches, texts)
			if refuse {
				return cues, errors.New("yt: translate HTTP 429")
			}
			return out, nil
		},
	}
	a := withRoots(&app{
		pages:        []*page{stub("推荐", 1)},
		posted:       make(chan func(), 128),
		settingsFile: filepath.Join(t.TempDir(), "settings.json"),
		volume:       1,
		newYTService: func(yt.Config) yt.Service { return svc },
		prepareYTSABR: func(_ context.Context, _ yt.Service, ws *yt.WatchSession) (string, []byte, error) {
			return ws.ServerABRURL, nil, nil
		},
		openYTStream: func(context.Context, string, media.StreamOptions, bool) (players, error) {
			return players{vp: &fakeHGVideoPlayer{dur: 120e9, volume: 1, speed: 1}}, nil
		},
	})
	tt := newTester(a)
	t.Cleanup(func() { a.ytClose() })
	a.switchMode(modeYouTube)
	a.ytOpenVideo(yt.Video{ID: "M7lc1UVf-VE"})
	waitYTPost(t, a, tt, func() bool { return a.yt.player != nil && len(a.yt.player.comments.items) == 15 })
	a.yt.player.drawerTab = ytDrawerTabComments
	tt.Frame()
	cf := a.yt.player.comments
	sent := func() (sizes []int) {
		mu.Lock()
		defer mu.Unlock()
		for _, b := range batches {
			if slices.Contains(b, "这是一条中文评论") {
				t.Fatal("a Chinese comment was sent")
			}
			sizes = append(sizes, len(b))
		}
		slices.Sort(sizes)
		return sizes
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	idle := func() bool { return cf.transRunning == 0 && len(cf.transQueue) == 0 }

	if len(sent()) != 0 {
		t.Fatal("nothing should translate until asked")
	}
	click("一键翻译")
	waitYTPost(t, a, tt, func() bool { return idle() && tt.HasText("评论 0") })
	if got := sent(); !slices.Equal(got, []int{2, 12}) {
		t.Fatalf("batches of %v, want 14 comments in 12 and 2", got)
	}
	if countText(tt, "comment 0") != 0 {
		t.Fatal("without 自动双语 the translation replaces the comment")
	}

	click("自动双语：关")
	if countText(tt, "comment 0") == 0 || countText(tt, "评论 0") == 0 {
		t.Fatalf("自动双语 should show both: %q", tt.Texts())
	}
	cf.items = append(cf.items, more(14, 3)...) // the next page
	tt.Frame()
	waitYTPost(t, a, tt, func() bool { return idle() && cf.trans["c16"] != nil })
	if got := sent(); !slices.Equal(got, []int{2, 3, 12}) || cf.trans["c16"].text != "评论 16" {
		t.Fatalf("batches of %v: the next page alone should have been sent", got)
	}
	flushTestSettings(t, a)
	reloaded := &app{}
	reloaded.loadSettings(a.settingsFile)
	if !reloaded.commentBilingual {
		t.Fatal("自动双语 was not kept")
	}

	click("自动双语：开")
	if countText(tt, "comment 0") == 0 || countText(tt, "评论 0") != 0 {
		t.Fatalf("off should put the originals back: %q", tt.Texts())
	}

	refuse = true
	cf.items = append(cf.items, more(17, 60)...)
	tt.Frame()
	if n := len(sent()); n != 3 {
		t.Fatalf("%d batches: off should not translate a new page", n)
	}
	click("一键翻译")
	waitYTPost(t, a, tt, idle)
	if n := len(sent()); n > 3+commentTransParallel {
		t.Fatalf("%d batches sent: a refusal should drop the rest", n-3)
	}
	if tr := cf.trans["c76"]; tr == nil || !tr.failed || tr.busy {
		t.Fatalf("the last comment should say it failed: %+v", tr)
	}
}

// X's replies: the same two, through X's own translation, two at a time.
func TestTimelineRepliesTranslateAllAndBilingual(t *testing.T) {
	t.Parallel()
	env := newPluginTestEnv(t)
	post := plugin.CatalogCard{ID: "p1", Title: "Big news", Description: "Big news", ContentKind: plugin.ContentKindGallery, Actors: []string{"OpenAI"}, AuthorID: "openai"}
	reply := func(id, text string) plugin.CommentItem {
		return plugin.CommentItem{ID: id, Author: id, AuthorID: id, Text: text}
	}
	first := reply("r1", "This is wonderful")
	first.Replies = []plugin.CommentReplyItem{{CommentItem: reply("r2", "I agree with you")}}
	inline := reply("r4", "Feels instant")
	inline.Translation = &plugin.PostTranslation{Text: "感觉瞬间完成", SourceLang: "en", Provider: "Grok"}
	fake := &fakeTimelinePlugin{
		signedIn:   true,
		cardsByKey: map[string][]plugin.CatalogCard{"home:home": {post}},
		details:    map[string]plugin.WorkDetail{"p1": {Card: post, Description: "Big news"}},
		comments:   map[string]plugin.CommentsPage{"p1": {Comments: []plugin.CommentItem{first, reply("r3", "这条是中文回复"), inline}}},
		translations: map[string]plugin.PostTranslation{
			"r1": {Text: "太棒了", SourceLang: "en", Provider: "Google"},
			"r2": {Text: "我同意你", SourceLang: "en", Provider: "Google"},
		},
	}
	registerFakeTimelineTwitter(t, env.a, fake)
	env.tt.SetSize(1280, 1400)
	env.a.switchMode(pluginMode("twitter"))
	p := env.a.activePlugin()
	env.wait(t, "the timeline", func() bool { return env.tt.HasText("Big news") })
	env.a.pluginOpenCardFor(p, post)
	env.wait(t, "the replies", func() bool { return env.tt.HasText("这条是中文回复") })
	calls := func() []string {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		out := slices.Clone(fake.transCalls)
		slices.Sort(out)
		return out
	}
	click := func(label string) {
		t.Helper()
		if err := env.tt.Click(label); err != nil {
			t.Fatal(err)
		}
		env.tt.Frame()
	}

	if len(calls()) != 0 || env.tt.HasText("Feels instant") {
		t.Fatalf("before asking: calls %q, texts %q", calls(), env.tt.Texts())
	}
	click("自动双语：关")
	env.wait(t, "both languages", func() bool {
		return env.tt.HasText("太棒了") && env.tt.HasText("我同意你") && env.tt.HasText("感觉瞬间完成") &&
			env.tt.HasText("This is wonderful") && env.tt.HasText("I agree with you") && env.tt.HasText("Feels instant")
	})
	if want := []string{"r1->zh", "r2->zh"}; !slices.Equal(calls(), want) {
		t.Fatalf("asked %q, want %q", calls(), want)
	}
	click("自动双语：开")
	if env.tt.HasText("太棒了") || !env.tt.HasText("This is wonderful") {
		t.Fatalf("off should put the originals back: %q", env.tt.Texts())
	}
	click("一键翻译")
	if !env.tt.HasText("太棒了") || env.tt.HasText("This is wonderful") || len(calls()) != 2 {
		t.Fatalf("一键翻译 should show the translations it has, without asking again: %q", env.tt.Texts())
	}
}
