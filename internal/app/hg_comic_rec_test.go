package app

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"

	"douyin/internal/hg"
)

func TestHGComicDetailSwitchSeasonKeepsComicRecommendsAndExcludesSeasons(t *testing.T) {
	t.Parallel()
	comicCatalog := []hg.Series{
		{ID: "c1", Title: "鬼域新序", EpisodeCount: 80},
		{ID: "c2", Title: "鬼域新序第二季", EpisodeCount: 60},
		{ID: "c3", Title: "末世星主", EpisodeCount: 90, Score: "5120.0万热度"},
		{ID: "c4", Title: "全民领主", EpisodeCount: 100, Score: "4680.0万热度"},
		{ID: "c5", Title: "天灾末世", EpisodeCount: 75, Score: "3910.0万热度"},
		{ID: "c6", Title: "拔剑三千年", EpisodeCount: 120, Score: "3500.0万热度"},
		{ID: "c7", Title: "修仙聊天群", EpisodeCount: 68, Score: "2980.0万热度"},
		{ID: "c8", Title: "御兽纪元", EpisodeCount: 84, Score: "2760.0万热度"},
	}
	liveGenericRecs := []hg.Series{
		{ID: "l1", Title: "无缰之王", EpisodeCount: 70},
		{ID: "l2", Title: "乘风", EpisodeCount: 65},
		{ID: "l3", Title: "我的逆袭人生", EpisodeCount: 82},
	}

	svc := &stubHGService{
		discoverFn: func(_ context.Context, channel, _ string) (hg.Page[hg.Series], error) {
			if channel == "漫剧" {
				return hg.Page[hg.Series]{Items: comicCatalog}, nil
			}
			return hg.Page[hg.Series]{}, nil
		},
		getSeriesFn: func(_ context.Context, id string) (hg.Series, error) {
			switch id {
			case "c1":
				return hg.Series{ID: "c1", Title: "鬼域新序", Category: "玄幻", EpisodeCount: 80}, nil
			case "c2":
				// Second season omits explicit comic tags and ContentType on detail.
				return hg.Series{ID: "c2", Title: "鬼域新序第二季", Category: "玄幻", EpisodeCount: 60}, nil
			default:
				return hg.Series{ID: id}, nil
			}
		},
		episodesFn: func(_ context.Context, id string) ([]hg.Episode, error) {
			return []hg.Episode{{ID: id + "-e1", Index: 1, Title: "第1集"}}, nil
		},
		seasonsFn: func(_ context.Context, id string) ([]hg.Season, error) {
			return []hg.Season{
				{SeriesID: "c1", Title: "鬼域新序", Label: "第1季", EpisodeCount: 80, Current: id == "c1"},
				{SeriesID: "c2", Title: "鬼域新序第二季", Label: "第2季", EpisodeCount: 60, Current: id == "c2"},
			}, nil
		},
		recommendFn: func(_ context.Context, _ string) ([]hg.Series, error) {
			return liveGenericRecs, nil
		},
	}

	a, tt := newHGTestApp(t, svc)
	a.switchMode(modeHongguo)
	a.hgSelectRoot(hgRootDiscover)
	tt.Frame()

	// Enter 发现 -> 漫剧 and open 《鬼域新序》.
	if err := tt.Click("漫剧"); err != nil {
		t.Fatalf("click 漫剧: %v", err)
	}
	tt.Frame()
	waitUntil(t, a, tt, "漫剧 discover loaded", func() bool {
		return tt.HasText("鬼域新序")
	})

	if err := tt.Click("鬼域新序"); err != nil {
		t.Fatalf("open 鬼域新序: %v", err)
	}
	tt.Frame()
	waitUntil(t, a, tt, "season 1 detail & comic recommends", func() bool {
		p := a.hg.top()
		return p != nil && p.kind == hgPageDetail && !p.loading && !p.seasonsLoading && !p.recLoading && len(p.recommends) > 0
	})

	p := a.hg.top()
	if !p.isComic || p.recFallback {
		t.Fatalf("season 1 comic flags = (isComic=%v, fallback=%v), want (true, false)", p.isComic, p.recFallback)
	}
	assertComicRecsClean := func(stage string, p *hgPage) {
		t.Helper()
		if gotTitle := hgDetailRecTitle(p); gotTitle != "相关推荐" {
			t.Fatalf("%s: rec title = %q, want 相关推荐", stage, gotTitle)
		}
		if len(p.recommends) != 6 {
			t.Fatalf("%s: len(recommends) = %d, want 6: %+v", stage, len(p.recommends), p.recommends)
		}
		for _, rec := range p.recommends {
			if rec.ID == "c1" || rec.ID == "c2" {
				t.Fatalf("%s: season item %q leaked into recommends", stage, rec.ID)
			}
			if slices.Contains([]string{"l1", "l2", "l3"}, rec.ID) {
				t.Fatalf("%s: live-action item %q (%s) mixed into comic recommends", stage, rec.ID, rec.Title)
			}
		}
	}
	assertComicRecsClean("season 1", p)

	// Switch to 《鬼域新序第二季》 and verify comic identity & recommends survive.
	if err := tt.Click("第2季"); err != nil {
		t.Fatalf("click 第2季: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	waitUntil(t, a, tt, "season 2 detail & comic recommends", func() bool {
		cur := a.hg.top()
		return cur != nil && cur.seriesID == "c2" && !cur.loading && !cur.seasonsLoading && !cur.recLoading && len(cur.recommends) > 0
	})
	p = a.hg.top()
	if !p.isComic || p.recFallback {
		t.Fatalf("season 2 comic flags = (isComic=%v, fallback=%v), want (true, false)", p.isComic, p.recFallback)
	}
	assertComicRecsClean("season 2", p)
}

func TestHGComicDetailFallsBackToMoreDramasTitleAndEnglish(t *testing.T) {
	svc := &stubHGService{
		discoverFn: func(_ context.Context, channel, _ string) (hg.Page[hg.Series], error) {
			if channel == "漫剧" {
				return hg.Page[hg.Series]{}, errors.New("comic channel unavailable")
			}
			return hg.Page[hg.Series]{}, nil
		},
		searchFn: func(_ context.Context, _, _ string, _ hg.SearchFilter) (hg.Page[hg.Series], error) {
			return hg.Page[hg.Series]{}, nil
		},
		getSeriesFn: func(_ context.Context, id string) (hg.Series, error) {
			return hg.Series{ID: id, Title: "鬼域新序", ContentType: hg.ContentTypeMotionComic, EpisodeCount: 80}, nil
		},
		episodesFn: func(_ context.Context, _ string) ([]hg.Episode, error) {
			return []hg.Episode{{ID: "e1", Index: 1}}, nil
		},
		recommendFn: func(_ context.Context, _ string) ([]hg.Series, error) {
			return []hg.Series{
				{ID: "l1", Title: "无缰之王", EpisodeCount: 70},
				{ID: "l2", Title: "乘风", EpisodeCount: 65},
			}, nil
		},
	}

	a, tt := newHGTestApp(t, svc)
	a.switchMode(modeHongguo)
	a.hgOpenDetail(hg.Series{ID: "c1", Title: "鬼域新序", ContentType: hg.ContentTypeMotionComic})
	tt.Frame()

	waitUntil(t, a, tt, "fallback generic recommends", func() bool {
		p := a.hg.top()
		return p != nil && !p.recLoading && len(p.recommends) == 2
	})
	p := a.hg.top()
	if !p.isComic || !p.recFallback {
		t.Fatalf("expected comic fallback flags (true, true), got (%v, %v)", p.isComic, p.recFallback)
	}
	if got := hgDetailRecTitle(p); got != "更多好剧" {
		t.Fatalf("rec title = %q, want 更多好剧", got)
	}

	setUILang(langEnglish)
	defer setUILang("")
	if got := tl(hgDetailRecTitle(p)); got != "More Dramas" {
		t.Fatalf("English fallback title = %q, want More Dramas", got)
	}
}

func TestHGComicDetailUpgradesRecommendsWhenGetSeriesRevealsMotionComic(t *testing.T) {
	t.Parallel()
	svc := &stubHGService{
		discoverFn: func(_ context.Context, channel, _ string) (hg.Page[hg.Series], error) {
			if channel == "漫剧" {
				return hg.Page[hg.Series]{
					Items: []hg.Series{
						{ID: "m1", Title: "异界漫剧甲", EpisodeCount: 90},
						{ID: "m2", Title: "异界漫剧乙", EpisodeCount: 110},
					},
				}, nil
			}
			return hg.Page[hg.Series]{}, nil
		},
		batchFn: func(_ context.Context, ids []string) ([]hg.Series, error) {
			out := make([]hg.Series, 0, len(ids))
			for _, id := range ids {
				out = append(out, hg.Series{ID: id, Score: "4200.0万热度", ContentType: hg.ContentTypeMotionComic})
			}
			return out, nil
		},
		getSeriesFn: func(_ context.Context, id string) (hg.Series, error) {
			return hg.Series{ID: id, Title: "隐藏漫剧", ContentType: hg.ContentTypeMotionComic, Category: "奇幻", EpisodeCount: 60}, nil
		},
		episodesFn: func(_ context.Context, _ string) ([]hg.Episode, error) {
			return []hg.Episode{{ID: "e1", Index: 1}}, nil
		},
		recommendFn: func(_ context.Context, _ string) ([]hg.Series, error) {
			return []hg.Series{{ID: "l1", Title: "真人热剧", EpisodeCount: 80}}, nil
		},
	}

	a, tt := newHGTestApp(t, svc)
	a.switchMode(modeHongguo)
	// Opened with a bare seed (e.g. from 推荐 or history) lacking comic metadata.
	a.hgOpenDetail(hg.Series{ID: "c99", Title: "隐藏漫剧"})
	tt.Frame()

	waitUntil(t, a, tt, "upgraded comic recommends with heat", func() bool {
		p := a.hg.top()
		return p != nil && p.isComic && !p.recLoading && len(p.recommends) == 2 && p.recommends[0].ID == "m1"
	})
	p := a.hg.top()
	if p.recFallback {
		t.Fatal("expected non-fallback comic recommendations after GetSeries revealed motion comic")
	}
	if p.recommends[0].Score != "4200.0万热度" {
		t.Fatalf("expected hydrated heat on supplemented comic card, got %q", p.recommends[0].Score)
	}
}

func TestHGLiveActionDetailRecommendsUnchanged(t *testing.T) {
	t.Parallel()
	var comicDiscoverHits atomic.Int32
	svc := &stubHGService{
		discoverFn: func(_ context.Context, channel, _ string) (hg.Page[hg.Series], error) {
			if channel == "漫剧" {
				comicDiscoverHits.Add(1)
				return hg.Page[hg.Series]{}, nil
			}
			if channel == "真人剧" {
				return hg.Page[hg.Series]{
					Items: []hg.Series{{ID: "la1", Title: "都市霸总剧", EpisodeCount: 80}},
				}, nil
			}
			return hg.Page[hg.Series]{}, nil
		},
		getSeriesFn: func(_ context.Context, id string) (hg.Series, error) {
			return hg.Series{ID: id, Title: "都市霸总剧", Category: "都市", ContentType: 1, EpisodeCount: 80}, nil
		},
		episodesFn: func(_ context.Context, _ string) ([]hg.Episode, error) {
			return []hg.Episode{{ID: "e1", Index: 1}}, nil
		},
		recommendFn: func(_ context.Context, _ string) ([]hg.Series, error) {
			return []hg.Series{
				{ID: "la2", Title: "无缰之王", EpisodeCount: 70},
				{ID: "la3", Title: "乘风", EpisodeCount: 65},
			}, nil
		},
	}

	a, tt := newHGTestApp(t, svc)
	a.switchMode(modeHongguo)
	a.hgSelectRoot(hgRootDiscover)
	tt.Frame()

	if err := tt.Click("真人剧"); err != nil {
		t.Fatalf("click 真人剧: %v", err)
	}
	tt.Frame()
	waitUntil(t, a, tt, "真人剧 loaded", func() bool {
		return tt.HasText("都市霸总剧")
	})

	comicDiscoverHits.Store(0)
	if err := tt.Click("都市霸总剧"); err != nil {
		t.Fatalf("open 都市霸总剧: %v", err)
	}
	tt.Frame()
	waitUntil(t, a, tt, "live-action detail recommends", func() bool {
		p := a.hg.top()
		return p != nil && !p.loading && !p.recLoading && len(p.recommends) == 2
	})

	p := a.hg.top()
	if p.isComic || p.recFallback {
		t.Fatalf("live-action flags = (isComic=%v, fallback=%v), want (false, false)", p.isComic, p.recFallback)
	}
	if got := hgDetailRecTitle(p); got != "相关推荐" {
		t.Fatalf("rec title = %q, want 相关推荐", got)
	}
	if p.recommends[0].Title != "无缰之王" || p.recommends[1].Title != "乘风" {
		t.Fatalf("unexpected live-action recommends: %+v", p.recommends)
	}
	if comicDiscoverHits.Load() != 0 {
		t.Fatalf("live-action detail should not query 漫剧 discover, got %d hits", comicDiscoverHits.Load())
	}
}
