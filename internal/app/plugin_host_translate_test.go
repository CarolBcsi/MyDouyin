package app

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"douyin/internal/yt"
)

// fakeTranslator puts 译: before each line, or refuses while down.
type fakeTranslator struct {
	yt.Service
	down     atomic.Bool
	requests atomic.Int32
}

func (f *fakeTranslator) TranslateSubtitles(_ context.Context, cues []yt.SubtitleCue, _ string) ([]yt.SubtitleCue, error) {
	f.requests.Add(1)
	if f.down.Load() {
		return cues, errors.New("down")
	}
	out := append([]yt.SubtitleCue(nil), cues...)
	for i := range out {
		out[i].Translated = "译:" + out[i].Text
	}
	return out, nil
}

func TestRedditTranslatesPostsAndReplies(t *testing.T) {
	env := newPluginTestEnv(t)
	registerFakeReddit(t, env.a, makeRichRedditFixture())
	env.tt.SetSize(1440, 900)
	env.a.switchMode(pluginMode("reddit"))
	p := env.a.activePlugin()
	svc := &fakeTranslator{}
	p.tl.host.svc = svc

	const title = "Go 1.26 Green Tea GC slashes tail latency by 40% in production services"
	has := func(want string) func() bool {
		return func() bool { return strings.Contains(strings.Join(env.tt.Texts(), "\n"), want) }
	}
	env.wait(t, "title and text translated by themselves", func() bool {
		return env.tt.HasText("译:"+title) && has("译:We rolled out")() && has("由 Google 翻译")()
	})
	if n := svc.requests.Load(); n > 2 {
		t.Fatalf("the posts of one page took %d requests, want them batched", n)
	}

	// 译 off puts the originals back.
	if err := env.tt.Click("自动翻译"); err != nil {
		t.Fatal(err)
	}
	env.tt.Frame()
	if !env.tt.HasText(title) || has("译:Go 1.26")() {
		t.Fatalf("originals should be back: %q", env.tt.Texts())
	}
	if err := env.tt.Click("自动翻译"); err != nil {
		t.Fatal(err)
	}
	env.tt.Frame()

	// The post open has its replies translated too.
	if err := env.tt.Click("译:" + title); err != nil {
		t.Fatal(err)
	}
	env.wait(t, "a reply translated", func() bool {
		for key := range p.tl.transFetched {
			if strings.HasPrefix(key, "cm:") {
				return true
			}
		}
		return false
	})
}

func TestRedditTranslationFailureCanBeRetried(t *testing.T) {
	env := newPluginTestEnv(t)
	registerFakeReddit(t, env.a, makeRichRedditFixture())
	env.tt.SetSize(1440, 900)
	env.a.switchMode(pluginMode("reddit"))
	p := env.a.activePlugin()
	svc := &fakeTranslator{}
	svc.down.Store(true)
	p.tl.host.svc = svc
	env.wait(t, "failure shown, with the way to ask again", func() bool {
		return env.tt.HasText("翻译失败") && env.tt.HasText("翻译帖子")
	})
	svc.down.Store(false)
	if err := env.tt.Click("翻译帖子"); err != nil {
		t.Fatal(err)
	}
	env.wait(t, "translated on asking again", func() bool {
		return strings.Contains(strings.Join(env.tt.Texts(), "\n"), "译:")
	})
}
