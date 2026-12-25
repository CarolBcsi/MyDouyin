package app

import (
	"context"
	"testing"
	"time"

	"douyin/internal/hg"
)

func TestHGOldVega1561(t *testing.T) {
	t.Parallel()
	for id, want := range map[string]bool{
		`PCI\VEN_1002&DEV_15DD&REV_CB`:          true,  // Ryzen 3 2200GE, Vega 8
		`pci\ven_1002&dev_1636&subsys_12345678`: true,  // Renoir, as Windows may spell it
		`PCI\VEN_1002&DEV_164E`:                 false, // Raphael, RDNA 2, "AMD Radeon(TM) Graphics" too
		`PCI\VEN_1002&DEV_687F`:                 false, // Radeon RX Vega 64, a card
		`PCI\VEN_1002&DEV_744C`:                 false, // Radeon RX 7900 XTX
		`PCI\VEN_10DE&DEV_15DD`:                 false, // another maker's
		`pci\ven_10de&dev_2820&subsys_14161462`: false,
		`Root\GameViewerIddDriver`:              false,
		``:                                      false,
	} {
		if got := hgOldVega([]string{`Root\MuMuIddDriver`, id}); got != want {
			t.Errorf("%q: %v, want %v", id, got, want)
		}
	}
}

// 单解码引擎 turned on in 设置 closes the episode open ahead and opens none
// beside the one playing; the next still plays at the switch. It is kept, and
// turned off it overrules what the GPU needs.
func TestHGOneEngineSetting1561(t *testing.T) {
	t.Parallel()
	const dur = 100 * time.Second
	svc := &playerStubHGService{resolveFn: func(_ context.Context, id string) (hg.Playback, error) {
		return hg.Playback{EpisodeID: id, Duration: dur, ExpiresAt: time.Now().Add(time.Hour), Streams: []hg.Stream{
			{Definition: "720p", Codec: "h264", URL: "https://cdn.example/" + id, Height: 720},
		}}, nil
	}}
	a, tt, opened, mu := newHGPlayerTestEnv(t, svc, dur)
	a.loadSettings(wave12TempSettings(t))
	a.hgOpenAhead = true
	a.switchMode(modeHongguo)
	a.hgOpenPlayer(hg.Series{ID: "one-engine", EpisodeCount: 2}, []hg.Episode{{ID: "one", Index: 1}, {ID: "two", Index: 2}}, 0)
	waitUntil(t, a, tt, "episode 1 playing", func() bool { return a.hg.player != nil && a.hg.player.pl.vp != nil })
	mu.Lock()
	first := (*opened)[0].player
	mu.Unlock()
	first.setPos(95 * time.Second)
	tt.Frame()
	waitUntil(t, a, tt, "episode 2 open ahead", func() bool {
		ahead := a.hg.player.prefetchAhead
		return ahead != nil && ahead.isDone()
	})

	toggle := func() {
		t.Helper()
		a.openModeSettings(modeHongguo)
		tt.Frame()
		tvClickScrolled(t, a, tt, "红果单解码引擎开关")
		a.settingsOpen = false
		tt.Frame()
	}
	toggle()
	if !a.oneEngine() || a.hg.player.prefetchAhead != nil {
		t.Fatalf("on: one engine %v, still open ahead %v", a.oneEngine(), a.hg.player.prefetchAhead != nil)
	}
	flushTestSettings(t, a)
	next := &app{}
	next.loadSettings(a.settingsFile)
	if !next.oneEngine() {
		t.Fatal("the choice is not kept")
	}
	a.hgFinish(a.hg.player, dur, dur)
	waitUntil(t, a, tt, "episode 2 playing", func() bool {
		hp := a.hg.player
		return hp.pl.vp != nil && hp.pb.EpisodeID == "two" && !hp.loading
	})

	a.hgOneEngine = true // an old GPU
	toggle()
	if a.oneEngine() || !a.hgOpensAhead() {
		t.Fatal("off does not overrule the GPU")
	}
}
