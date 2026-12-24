package app

import (
	"context"
	"testing"
	"time"

	"douyin/internal/hg"
)

// #1113: playing season 3, never followed, the 选集 drawer previewing season
// 1, followed, shows that season's 已追剧 lit; its button toggles season 1
// alone (#1078), and back on season 3 the button is season 3's again.
func TestHGDrawerFollowIsThePreviewedSeason1113(t *testing.T) {
	t.Parallel()
	svc := &playerStubHGService{resolveFn: func(_ context.Context, id string) (hg.Playback, error) {
		return hg.Playback{EpisodeID: id, Duration: time.Minute, Streams: []hg.Stream{{Definition: "720p", Codec: "h264", URL: "https://cdn.example/" + id + ".mp4"}}}, nil
	}}
	svc.seasonsFn = func(context.Context, string) ([]hg.Season, error) {
		return []hg.Season{
			{SeriesID: "s1", Label: "第1季", Title: "凡人第一季"},
			{SeriesID: "s2", Label: "第2季", Title: "凡人第二季"},
			{SeriesID: "s3", Label: "第3季", Title: "凡人第三季", Current: true},
		}, nil
	}
	svc.episodesFn = func(_ context.Context, id string) ([]hg.Episode, error) {
		return []hg.Episode{{ID: id + "-1", Index: 1}, {ID: id + "-2", Index: 2}}, nil
	}
	a, tt, _, _ := newHGPlayerTestEnv(t, svc, time.Minute)
	a.switchMode(modeHongguo)
	tt.Frame()
	h := a.hg
	for _, s := range []hg.Series{{ID: "s1", Title: "凡人第一季"}, {ID: "s2", Title: "凡人第二季"}} {
		a.hgSetFavorite(s, true)
	}
	a.hgOpenPlayer(hg.Series{ID: "s3", Title: "凡人第三季"}, []hg.Episode{{ID: "s3-1", Index: 1}}, 0)
	hp := h.player
	hp.showEpisodes()
	waitUntil(t, a, tt, "seasons", func() bool { return hp.pl.vp != nil && len(hp.seasons) == 3 })
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%v: %q", err, tt.Texts())
		}
		tt.Frame()
	}
	shows := func(want, not string) {
		t.Helper()
		if !tt.HasText(want) || tt.HasText(not) {
			t.Fatalf("want %q without %q: %q", want, not, tt.Texts())
		}
	}
	shows("追剧", "已追剧")

	click("第1季")
	waitUntil(t, a, tt, "season 1 previewed", func() bool { return hp.preview != nil && len(hp.preview.episodes) > 0 })
	shows("第1季 已追剧", "第1季 追剧")

	click("第1季 已追剧")
	if h.hist.IsFavorited("s1") || !h.hist.IsFavorited("s2") || h.hist.IsFavorited("s3") {
		t.Fatalf("unfollowing season 1 from the drawer: s1=%v s2=%v s3=%v", h.hist.IsFavorited("s1"), h.hist.IsFavorited("s2"), h.hist.IsFavorited("s3"))
	}
	shows("第1季 追剧", "第1季 已追剧")
	click("第1季 追剧")
	if !h.hist.IsFavorited("s1") || h.hist.IsFavorited("s3") || hp.series.ID != "s3" {
		t.Fatalf("following season 1 again: s1=%v s3=%v playing %s", h.hist.IsFavorited("s1"), h.hist.IsFavorited("s3"), hp.series.ID)
	}

	click("第2季")
	waitUntil(t, a, tt, "season 2 previewed", func() bool {
		return hp.preview != nil && hp.preview.season.SeriesID == "s2" && len(hp.preview.episodes) > 0
	})
	shows("第2季 已追剧", "第2季 追剧")

	click("第3季")
	if hp.preview != nil {
		t.Fatal("the playing season stays previewed")
	}
	shows("追剧", "已追剧")
}
