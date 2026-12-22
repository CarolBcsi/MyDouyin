package app

import (
	"testing"

	"douyin/internal/media"
	"douyin/internal/plugin"
)

func TestPluginEmbeddedSubtitleMatching(t *testing.T) {
	subs := []media.SubtitleTrack{
		{TrackNum: 1, Language: "de", Label: "Deutsch"},
		{TrackNum: 2, Language: "zh-Hans", Label: "简体中文 · Simplified"},
		{TrackNum: 3, Language: "en-GB", Label: "English · British"},
		{TrackNum: 4, Language: "de", Label: "Deutsch 2"},
	}
	if got := pluginFindEmbeddedSubtitle(subs, plugin.SubtitleTrack{Lang: "chi", Label: "简体中文"}); got != 2 {
		t.Fatalf("Chinese match = %d, want 2", got)
	}
	if got := pluginFindEmbeddedSubtitle(subs, plugin.SubtitleTrack{Lang: "eng", Label: "英语（英国）"}); got != 3 {
		t.Fatalf("English match = %d, want 3", got)
	}
	if got := pluginFindEmbeddedSubtitle(subs, plugin.SubtitleTrack{Lang: "ger", Label: "德语"}); got != 1 && got != 4 {
		t.Fatalf("German match = %d, want 1 or 4", got)
	}
	if got := pluginFindEmbeddedSubtitle(subs, plugin.SubtitleTrack{Lang: "jpn", Label: "日语"}); got != 0 {
		t.Fatalf("unmatched language = %d, want 0", got)
	}
}

func TestPluginPickInitialSubtitleTrustsPluginDefault(t *testing.T) {
	tracks := []plugin.SubtitleTrack{
		{ID: "de", Lang: "ger", Label: "德语", URL: "https://example.test/de.srt"},
		{ID: "en", Lang: "eng", Label: "英语", URL: "https://example.test/en.srt", Default: true},
		{ID: "zh", Lang: "chi", Label: "简体中文", URL: "https://example.test/zh.srt"},
	}
	if got := pluginPickInitialSubtitle(tracks, "zh-Hans"); got != 1 {
		t.Fatalf("plugin default should win over host preference, got %d", got)
	}
	tracks[1].Default = false
	if got := pluginPickInitialSubtitle(tracks, "zh-Hans"); got != -1 {
		t.Fatalf("no language match must leave subtitles off, got %d", got)
	}
	if got := pluginPickInitialSubtitle(tracks, "en"); got != -1 {
		t.Fatalf("host preference must not override plugin language=off, got %d", got)
	}
}
