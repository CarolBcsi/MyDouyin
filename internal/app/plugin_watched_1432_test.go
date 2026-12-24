package app

import (
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"douyin/internal/plugin"
)

// #1432: a plugin's 选集 marks 看过, in green, the episodes played through, as
// 红果's does: to the end, or left in the last stretch. One left midway is
// not, the one playing keeps its own look, and the marks are there after a
// restart.
func TestPluginDrawerMarksWatchedEpisodes(t *testing.T) {
	t.Parallel()
	env := newPluginTestEnv(t)
	a, tt := env.a, env.tt
	p := a.ensurePlugin("dongpian")
	a.mode = p.mode()
	a.pluginOpenWorkAt(p, plugin.CatalogCard{ID: "av_fanren_s1"}, "", 1, "", 0)
	playing := func(idx int) func() bool {
		return func() bool {
			pl := p.player
			return pl.epIdx == idx && pl.pl.vp != nil && !pl.loading && !pl.detailLoading
		}
	}
	marked := func() (out []string) {
		tile := ""
		for _, s := range tt.Texts() {
			if strings.HasPrefix(s, "第") && strings.Contains(s, "集") {
				tile, _, _ = strings.Cut(s, " · ")
			} else if s == "看过" {
				out = append(out, tile)
			}
		}
		return out
	}

	env.wait(t, "episode 1", playing(0))
	env.lastVideo().setPos(10 * time.Minute)
	tt.Frame()
	if err := tt.Click("第2集"); err != nil { // 1 left midway
		t.Fatal(err)
	}
	env.wait(t, "episode 2", playing(1))
	env.lastVideo().setPos(23*time.Minute + 30*time.Second)
	tt.Frame()
	if err := tt.Click("第3集"); err != nil { // 2 left in its credits
		t.Fatal(err)
	}
	env.wait(t, "episode 3", playing(2))
	vp := env.lastVideo()
	vp.setPos(24 * time.Minute)
	vp.mu.Lock()
	vp.err = io.EOF
	vp.mu.Unlock()
	env.wait(t, "episode 4 after 3 ended", playing(3))
	if got := marked(); !slices.Equal(got, []string{"第2集", "第3集"}) {
		t.Fatalf("看过 on %v, want 2 and 3; texts %q", got, tt.Texts())
	}
	shot(t, tt, "1432-watched.png")

	hist, err := plugin.NewHistoryStore(a.pluginHistoryPath("dongpian"))
	if err != nil {
		t.Fatal(err)
	}
	p.hist = hist
	a.pluginPlayEpisodeFor(p, 1)
	env.wait(t, "episode 2 again", playing(1))
	if got := marked(); !slices.Equal(got, []string{"第3集"}) {
		t.Fatalf("playing 2 again after a restart: 看过 on %v, want 3 alone", got)
	}
}
