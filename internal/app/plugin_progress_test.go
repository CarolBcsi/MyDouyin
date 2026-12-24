package app

import (
	"douyin/internal/plugin"
	"testing"
)

func TestDramaPosterProgress1486(t *testing.T) {
	env := newPluginTestEnv(t)
	env.a.switchMode(pluginMode("dongpian"))
	p := env.a.activePlugin()
	env.wait(t, "home", func() bool { return p.homeLoaded })
	p.hist.Put(plugin.HistoryEntry{VariantID: "av_fanren_s1", Title: "凡人修仙传", ContentKind: "anime", Counts: plugin.EpisodeCounts{Current: 65, Total: 120}, EpisodeNum: 52, PositionSec: 95, DurationSec: 190})
	p.hist.Put(plugin.HistoryEntry{VariantID: "done", Title: "已完结剧", ContentKind: "series", Remarks: "全 2 集", EpisodeNum: 2, PositionSec: 600, DurationSec: 600, Watched: map[string]bool{"a": true, "b": true}})
	env.tt.Frame()
	for _, text := range []string{"已看完：1 部，合计：2 集", "共 120 集", "已看到第 52 集 · 01:35", "全集 2 集", "全12集"} {
		if !env.tt.HasText(text) {
			t.Errorf("missing %s: %q", text, env.tt.Texts())
		}
	}
	p.hist.Remove("done")
	env.tt.Frame()
	if !env.tt.HasText("已看完：0 部，合计：0 集") {
		t.Error("deleted title still counted")
	}
	defer setUILang("")
	setUILang("en")
	env.tt.Frame()
	if !env.tt.HasText("Finished: 0 titles, 0 episodes") || !env.tt.HasText("Reached Ep. 52 · 01:35") {
		t.Error(env.tt.Texts())
	}
}
