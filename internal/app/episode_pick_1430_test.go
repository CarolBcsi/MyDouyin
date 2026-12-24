package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/hg"
	"douyin/internal/media"
)

func TestParseEpisodeRanges(t *testing.T) {
	t.Parallel()
	for in, want := range map[string][][2]int{
		"1-10":                 {{1, 10}},
		"第3集":                  {{3, 3}},
		" 1 - 3、15，20~22 ":     {{1, 3}, {15, 15}, {20, 22}},
		"10到8":                 {{8, 10}},
		"5,,":                  {{5, 5}},
		"":                     nil,
		"0":                    nil,
		"1-":                   nil,
		"-3":                   nil,
		"1-2-3":                nil,
		"前十集":                  nil,
		"99999999999999999999": nil,
	} {
		if got, ok := parseEpisodeRanges(in); !slices.Equal(got, want) || ok != (want != nil) {
			t.Errorf("parseEpisodeRanges(%q) = %v, %v, want %v", in, got, ok, want)
		}
	}
}

// pickClicker clicks what tt shows by its label, a frame on.
func pickClicker(t *testing.T, tt *ui.Tester) func(string) {
	return func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %s: %v; texts %q", label, err, tt.Texts())
		}
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
	}
}

// #1430: 选集下载 in a plugin's drawer queues the episodes picked and no
// other: by number, by tile, and with one saved already out of reach.
func TestPluginPickEpisodesToDownload(t *testing.T) {
	dir := t.TempDir()
	useDownloads(t, dir)
	env, pl := pluginDownloadEnv(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, r.URL.Path) })
	a, tt := env.a, env.tt
	click := pickClicker(t, tt)
	a.pluginDownload(a.activePlugin(), pl)
	drainUntil(t, a, "episode 1 saved", func() bool { return a.dl.jobs[0].Completed })

	click("选集下载")
	if err := tt.Click("要选中的集数"); err != nil {
		t.Fatal(err)
	}
	tt.Type("70-80")
	click("选中")
	if !tt.HasText("没有可选的第 70-80 集") || len(a.epPick.chosenPlaces()) != 0 {
		t.Fatalf("beyond the last episode: chosen %v, texts %q", a.epPick.chosen, tt.Texts())
	}
	a.epPick.text = "1-3、64-99"
	tt.Frame()
	click("选中")
	click("第5集")
	click("第3集") // and off again
	shot(t, tt, "1430-plugin.png")
	if got := a.epPick.chosenPlaces(); !slices.Equal(got, []int{1, 4, 63, 64}) {
		t.Fatalf("chosen places %v, want episodes 2, 5, 64 and 65", got)
	}
	click("下载所选 (4)")
	if a.epPick.open {
		t.Fatal("the dialog stayed open")
	}
	drainUntil(t, a, "the picked episodes", func() bool { return !a.hasActiveDownloads() })
	var ids []string
	for _, j := range a.dl.jobs {
		if !j.Completed {
			t.Fatalf("%s: %s", j.ID, j.state())
		}
		ids = append(ids, strings.TrimPrefix(j.ID, "dongpian/tok_av_fanren_s1_"))
	}
	if !slices.Equal(ids, []string{"1", "2", "5", "64", "65"}) {
		t.Fatalf("downloaded %v", ids)
	}
	if _, err := os.Stat(filepath.Join(dir, "凡人修仙传", "凡人修仙传 - 第64集.mp4")); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(a.toast, "下载完成：4 集，失败 0 集") {
		t.Fatalf("toast %q", a.toast)
	}
}

// 红果's drawer has the same 选集下载, and a second pick counts only its own.
func TestHGPickEpisodesToDownload(t *testing.T) {
	downloads := t.TempDir()
	useDownloads(t, downloads)
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "ep.mp4", time.Time{}, strings.NewReader("episode "+r.URL.Path))
	}))
	defer cdn.Close()
	svc := &playerStubHGService{resolveFn: func(_ context.Context, id string) (hg.Playback, error) {
		return hg.Playback{EpisodeID: id, Duration: time.Minute, Streams: []hg.Stream{{Definition: "720p", Codec: "h264", URL: cdn.URL + "/" + id + ".mp4"}}}, nil
	}}
	a, tt, _, _ := newHGPlayerTestEnv(t, svc, time.Minute)
	a.dl.gap = time.Millisecond
	a.exposeStream = func(_ context.Context, src string, _ media.StreamOptions, _ bool) (string, func(), error) {
		return src, func() {}, nil
	}
	a.switchMode(modeHongguo)
	var eps []hg.Episode
	for i := range 40 {
		eps = append(eps, hg.Episode{ID: fmt.Sprintf("s%d", i+1), Index: i + 1, Duration: time.Minute})
	}
	a.hgOpenPlayer(hg.Series{ID: "s", Title: "短剧", EpisodeCount: 40}, eps, 0)
	hp := a.hg.player
	hp.showEpisodes()
	waitUntil(t, a, tt, "playing", func() bool { return hp.pl.vp != nil && !hp.loading })
	click := pickClicker(t, tt)
	shot(t, tt, "1430-hg-drawer.png")

	saved := func() (out []string) {
		files, _ := filepath.Glob(filepath.Join(downloads, "短剧", "*.mp4"))
		for _, f := range files {
			out = append(out, filepath.Base(f))
		}
		return out
	}
	pick := func(numbers, button string) {
		t.Helper()
		click("选集下载")
		a.epPick.text = numbers
		tt.Frame()
		click("选中")
		shot(t, tt, "1430-hg.png")
		click(button)
		drainUntil(t, a, numbers, func() bool { return !a.hasActiveDownloads() })
	}
	pick("2-3", "下载所选 (2)")
	if got := saved(); !slices.Equal(got, []string{"第002集.mp4", "第003集.mp4"}) {
		t.Fatalf("saved %v", got)
	}
	pick("3-4", "下载所选 (1)")
	if got := saved(); !slices.Equal(got, []string{"第002集.mp4", "第003集.mp4", "第004集.mp4"}) || a.toast != "「短剧」下载完成：1 集，失败 0 集" {
		t.Fatalf("saved %v, toast %q", got, a.toast)
	}
}
