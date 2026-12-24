package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"douyin/internal/yt"
)

// TikTok's and YouTube's subtitle switches are apart (#758); a file from
// before they were gives both what it had for the two.
func TestSubtitleSwitchesAreEachPlatformsOwn(t *testing.T) {
	t.Parallel()
	type switches struct{ tt, ttZh, yt, ytZh bool }
	of := func(a *app) switches {
		return switches{!a.subtitlesOff, !a.subTranslateOff, !a.ytSubtitlesOff, !a.ytSubTranslateOff}
	}
	for _, tc := range []struct {
		name, file string
		opens      switches
		mode       appMode
		clicks     []string
		then       switches
	}{
		{"new, YouTube's off", `{}`, switches{true, true, true, true},
			modeYouTube, []string{"YouTube 显示字幕开关", "YouTube 字幕译中开关"}, switches{true, true, false, false}},
		{"new, TikTok's off", `{}`, switches{true, true, true, true},
			modeTikTok, []string{"显示字幕开关", "字幕自动译为中文开关"}, switches{false, false, true, true}},
		{"old file with both off, YouTube's on", `{"subtitles":false,"subTranslate":false}`, switches{},
			modeYouTube, []string{"YouTube 显示字幕开关", "YouTube 字幕译中开关"}, switches{false, false, true, true}},
		{"old file with both off, TikTok's on", `{"subtitles":false,"subTranslate":false}`, switches{},
			modeTikTok, []string{"显示字幕开关", "字幕自动译为中文开关"}, switches{true, true, false, false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			file := filepath.Join(t.TempDir(), "settings.json")
			if err := os.WriteFile(file, []byte(tc.file), 0o600); err != nil {
				t.Fatal(err)
			}
			a, tt, _ := ytPlayerHarness(t, file, nil, nil)
			if got := of(a); got != tc.opens {
				t.Fatalf("opened with %+v, want %+v", got, tc.opens)
			}
			a.openModeSettings(tc.mode)
			tt.Frame()
			for _, label := range tc.clicks {
				tvClickScrolled(t, a, tt, label)
				tt.Frame()
			}
			if got := of(a); got != tc.then {
				t.Fatalf("after the switches %+v, want %+v", got, tc.then)
			}
			flushTestSettings(t, a)
			next := &app{}
			next.loadSettings(file)
			if got := of(next); got != tc.then {
				t.Fatalf("the next launch has %+v, want %+v", got, tc.then)
			}
		})
	}
}

// 仅显示译文 stays for the next video and the next launch (#758).
func TestYTTranslationOnlyIsKept(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	a, tt, _ := ytPlayerHarness(t, file, nil, nil)
	svc := a.yt.svc.(*stubYTService)
	watch := svc.watchFn
	svc.watchFn = func(ctx context.Context, id string) (*yt.WatchSession, error) {
		ws, err := watch(ctx, id)
		ws.Subtitles = []yt.SubtitleTrack{{Name: "English", Lang: "en", BaseURL: "https://example.test/sub"}}
		return ws, err
	}
	svc.fetchSubFn = func(context.Context, yt.SubtitleTrack) ([]yt.SubtitleCue, error) {
		return []yt.SubtitleCue{{End: time.Hour, Text: "Good morning", Translated: "早上好"}}, nil
	}
	a.ytSubTranslateOff = true // the cues come translated

	ytOpenAndWait(t, a, tt, "first")
	waitYTPost(t, a, tt, func() bool { return tt.HasText("早上好") })
	if !tt.HasText("Good morning") {
		t.Fatalf("subtitles should start with both languages: %q", tt.Texts())
	}
	a.yt.player.subtitleOpen = true
	tt.Frame()
	if err := tt.Click("✓ 中英双语字幕"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("Good morning") || !tt.HasText("早上好") {
		t.Fatalf("仅显示译文 still shows the original: %q", tt.Texts())
	}

	ytOpenAndWait(t, a, tt, "second")
	waitYTPost(t, a, tt, func() bool { return tt.HasText("早上好") })
	if tt.HasText("Good morning") {
		t.Fatal("the next video is back to both languages")
	}
	flushTestSettings(t, a)
	next := &app{}
	next.loadSettings(file)
	if !next.ytSubTransOnly {
		t.Fatal("the next launch is back to both languages")
	}
}
