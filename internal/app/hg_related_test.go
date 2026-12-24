package app

import (
	"context"
	"errors"
	"testing"

	"douyin/internal/hg"
)

func TestHGDetailRelatedNovelAdaptationsComicRecsAndNavigation(t *testing.T) {
	t.Parallel()
	svc := &stubHGService{
		getSeriesFn: func(_ context.Context, id string) (hg.Series, error) {
			switch id {
			case "1001":
				return hg.Series{
					ID:           "1001",
					Title:        "好一个乖乖女（第一季）",
					Category:     "都市甜宠",
					ContentType:  hg.ContentTypeShortPlay,
					EpisodeCount: 88,
					Score:        "6100.0万热度",
					Actors:       []string{"柯淳", "余茵"},
					RelatedNovel: &hg.RelatedNovel{
						BookID:     "book-99",
						Title:      "《好一个乖乖女》",
						ShortTitle: "好一个乖乖女",
						Status:     0,
						Reads:      1250000,
						Tags:       []string{"都市", "甜宠"},
					},
				}, nil
			case "2002":
				return hg.Series{
					ID:           "2002",
					Title:        "好一个乖乖女（漫剧版）",
					Category:     "都市甜宠",
					ContentType:  hg.ContentTypeMotionComic,
					EpisodeCount: 60,
					Score:        "2890.0万热度",
					RelatedNovel: &hg.RelatedNovel{
						BookID:     "book-99",
						Title:      "《好一个乖乖女》",
						ShortTitle: "好一个乖乖女",
					},
				}, nil
			default:
				return hg.Series{ID: id, Title: "剧集 " + id}, nil
			}
		},
		episodesFn: func(_ context.Context, id string) ([]hg.Episode, error) {
			return []hg.Episode{{ID: id + "-e1", Index: 1, Title: "第1集"}}, nil
		},
		seasonsFn: func(_ context.Context, id string) ([]hg.Season, error) {
			if id == "1001" {
				return []hg.Season{
					{SeriesID: "1001", Title: "好一个乖乖女（第一季）", Label: "第1季", EpisodeCount: 88, ReleaseStatus: hg.ReleaseFinished, Current: true},
				}, nil
			}
			return nil, nil
		},
		searchFn: func(_ context.Context, query, _ string, filter hg.SearchFilter) (hg.Page[hg.Series], error) {
			if filter == hg.SearchComic && query == "都市甜宠" {
				return hg.Page[hg.Series]{
					Items: []hg.Series{
						{ID: "2002", Title: "好一个乖乖女（漫剧版）"}, // already in adaptations -> deduped
						{ID: "4001", Title: "甜宠漫剧甲", EpisodeCount: 72},
						{ID: "4002", Title: "甜宠漫剧乙", EpisodeCount: 64, Score: "3100.0万热度"},
					},
				}, nil
			}
			if filter == hg.SearchAll && query == "好一个乖乖女" {
				return hg.Page[hg.Series]{
					Items: []hg.Series{
						{ID: "1001", Title: "好一个乖乖女（第一季）"},
						{ID: "2001", Title: "好一个乖乖女（新版）", EpisodeCount: 76},
						{ID: "2002", Title: "好一个乖乖女（漫剧版）", EpisodeCount: 60},
						{ID: "9999", Title: "无关短剧", EpisodeCount: 50},
					},
				}, nil
			}
			return hg.Page[hg.Series]{}, nil
		},
		batchFn: func(_ context.Context, ids []string) ([]hg.Series, error) {
			details := map[string]hg.Series{
				"2001": {
					ID:           "2001",
					Title:        "好一个乖乖女（新版）",
					EpisodeCount: 76,
					Score:        "4520.0万热度",
					ContentType:  hg.ContentTypeShortPlay,
					Actors:       []string{"王凯沐", "马秋元"},
					RelatedNovel: &hg.RelatedNovel{BookID: "book-99", Title: "《好一个乖乖女》"},
				},
				"2002": {
					ID:           "2002",
					Title:        "好一个乖乖女（漫剧版）",
					EpisodeCount: 60,
					Score:        "2890.0万热度",
					ContentType:  hg.ContentTypeMotionComic,
					RelatedNovel: &hg.RelatedNovel{BookID: "book-99", Title: "《好一个乖乖女》"},
				},
				"4001": {
					ID:           "4001",
					Score:        "1980.0万热度",
					EpisodeCount: 72,
					ContentType:  hg.ContentTypeMotionComic,
				},
			}
			var out []hg.Series
			for _, id := range ids {
				if d, ok := details[id]; ok {
					out = append(out, d)
				}
			}
			return out, nil
		},
		recommendFn: func(_ context.Context, _ string) ([]hg.Series, error) {
			return []hg.Series{
				{ID: "2001", Title: "好一个乖乖女（新版）"}, // deduped against adaptations
				{ID: "4001", Title: "甜宠漫剧甲"},      // deduped against comic recs
				{ID: "3001", Title: "同类真人推荐", EpisodeCount: 70, Score: "950.0万热度"},
			}, nil
		},
	}

	a, tt := newHGTestApp(t, svc)
	a.switchMode(modeHongguo)
	a.hgOpenDetail(hg.Series{ID: "1001", Title: "好一个乖乖女（第一季）"})
	tt.Frame()

	waitUntil(t, a, tt, "detail related works loaded", func() bool {
		p := a.hg.top()
		return p != nil && p.seriesID == "1001" && !p.loading && p.relatedLoaded && !p.recLoading
	})
	tt.Frame()

	p := a.hg.top()
	if len(p.related.Adaptations) != 3 {
		t.Fatalf("Adaptations len = %d, want 3 (current + live-action + comic): %+v", len(p.related.Adaptations), p.related.Adaptations)
	}
	if !p.related.Adaptations[0].Current || p.related.Adaptations[0].Series.ID != "1001" {
		t.Fatalf("expected current series first in adaptations: %+v", p.related.Adaptations[0])
	}
	if len(p.related.ComicRecs) != 2 || p.related.ComicRecs[0].ID != "4001" || p.related.ComicRecs[1].ID != "4002" {
		t.Fatalf("ComicRecs = %+v, want [4001, 4002] deduped against 2002", p.related.ComicRecs)
	}
	if p.related.ComicRecs[0].Score != "1980.0万热度" {
		t.Fatalf("expected hydrated heat on 4001, got %q", p.related.ComicRecs[0].Score)
	}
	remaining := hgDetailRemainingRecommends(p)
	if len(remaining) != 1 || remaining[0].ID != "3001" {
		t.Fatalf("remaining recommends = %+v, want only [3001]", remaining)
	}

	// Verify UI renders 「相关作品」, 「原著 → 改编作品」, current badge, format badges, and 「同类型漫剧推荐」.
	for _, want := range []string{
		"相关作品",
		"原著 → 改编作品",
		"番茄原著",
		"正在观看",
		"真人短剧",
		"漫剧",
		"好一个乖乖女（新版）",
		"好一个乖乖女（漫剧版）",
		"同类型漫剧推荐",
		"甜宠漫剧甲",
		"1980.0万热度",
	} {
		if !tt.HasText(want) {
			t.Fatalf("detail UI missing %q; texts=%q", want, tt.Texts())
		}
	}

	// Verify detail cache persisted related works.
	if cached := a.hg.detailCache["1001"]; cached == nil || !cached.relatedLoaded || len(cached.related.Adaptations) != 3 {
		t.Fatalf("detail cache did not persist related works: %+v", cached)
	}

	// Scroll the detail view so the adaptation row is within the viewport, then click it.
	tt.Scroll(400, 300, 0, 300)
	tt.Frame()
	if err := tt.Click("好一个乖乖女（漫剧版）"); err != nil {
		t.Fatalf("click adaptation 好一个乖乖女（漫剧版）: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	waitUntil(t, a, tt, "navigated to adaptation detail", func() bool {
		top := a.hg.top()
		return top != nil && top.kind == hgPageDetail && top.seriesID == "2002" && !top.loading
	})
	if top := a.hg.top(); top == nil || top.seriesID != "2002" || !top.isComic {
		t.Fatalf("expected navigation to comic adaptation 2002, got %+v", top)
	}
}

func TestHGDetailRelatedDegradesGracefullyWhenUpstreamFails(t *testing.T) {
	t.Parallel()
	svc := &stubHGService{
		getSeriesFn: func(_ context.Context, id string) (hg.Series, error) {
			return hg.Series{ID: id, Title: "独立短剧", Category: "悬疑", EpisodeCount: 50}, nil
		},
		episodesFn: func(_ context.Context, id string) ([]hg.Episode, error) {
			return []hg.Episode{{ID: id + "-e1", Index: 1, Title: "第1集"}}, nil
		},
		seasonsFn: func(context.Context, string) ([]hg.Season, error) {
			return nil, errors.New("offline: seasons")
		},
		searchFn: func(context.Context, string, string, hg.SearchFilter) (hg.Page[hg.Series], error) {
			return hg.Page[hg.Series]{}, errors.New("offline: search")
		},
		batchFn: func(context.Context, []string) ([]hg.Series, error) {
			return nil, errors.New("offline: batch")
		},
		recommendFn: func(context.Context, string) ([]hg.Series, error) {
			return nil, errors.New("offline: recommend")
		},
		discoverFn: func(context.Context, string, string) (hg.Page[hg.Series], error) {
			return hg.Page[hg.Series]{}, errors.New("offline: discover")
		},
	}

	a, tt := newHGTestApp(t, svc)
	a.switchMode(modeHongguo)
	a.hgOpenDetail(hg.Series{ID: "5001", Title: "独立短剧"})
	tt.Frame()

	waitUntil(t, a, tt, "detail loaded despite related RPC failures", func() bool {
		p := a.hg.top()
		return p != nil && !p.loading && p.relatedLoaded && !p.recLoading && p.epLoaded
	})
	tt.Frame()

	p := a.hg.top()
	if p.err.Kind != hg.ErrKindNone || p.epErr.Kind != hg.ErrKindNone {
		t.Fatalf("unexpected detail/episode error on related failure: err=%+v epErr=%+v", p.err, p.epErr)
	}
	if !tt.HasText("独立短剧") || !tt.HasText("第1集") {
		t.Fatalf("core detail content missing: %q", tt.Texts())
	}
	if tt.HasText("相关作品") || tt.HasText("重试") {
		t.Fatalf("expected no related section or error banner on graceful degradation; texts=%q", tt.Texts())
	}
}

func TestHGPlayerDrawerInfoInlinesAdaptationsAndSwitchesDirectly(t *testing.T) {
	t.Parallel()
	svc := &stubHGService{
		getSeriesFn: func(_ context.Context, id string) (hg.Series, error) {
			switch id {
			case "p1":
				return hg.Series{
					ID:           "p1",
					Title:        "引她入室",
					Abstract:     "一场精心设计的反向猎杀。",
					Category:     "悬疑",
					ContentType:  hg.ContentTypeShortPlay,
					EpisodeCount: 68,
					FollowCount:  120000,
					RelatedNovel: &hg.RelatedNovel{BookID: "bk-1", Title: "《引她入室》", ShortTitle: "引她入室"},
				}, nil
			case "p2":
				return hg.Series{
					ID:           "p2",
					Title:        "引她入室（漫剧版）",
					Category:     "悬疑",
					ContentType:  hg.ContentTypeMotionComic,
					EpisodeCount: 50,
				}, nil
			default:
				return hg.Series{ID: id}, nil
			}
		},
		episodesFn: func(_ context.Context, id string) ([]hg.Episode, error) {
			return []hg.Episode{{ID: id + "-e1", Index: 1, Title: "第1集"}}, nil
		},
		searchFn: func(_ context.Context, query, _ string, filter hg.SearchFilter) (hg.Page[hg.Series], error) {
			if filter == hg.SearchAll && query == "引她入室" {
				return hg.Page[hg.Series]{
					Items: []hg.Series{
						{ID: "p1", Title: "引她入室"},
						{ID: "p2", Title: "引她入室（漫剧版）", EpisodeCount: 50},
					},
				}, nil
			}
			if filter == hg.SearchComic && query == "悬疑" {
				return hg.Page[hg.Series]{
					Items: []hg.Series{
						{ID: "c9", Title: "悬疑漫剧", EpisodeCount: 40, Score: "1500.0万热度"},
					},
				}, nil
			}
			return hg.Page[hg.Series]{}, nil
		},
		batchFn: func(_ context.Context, ids []string) ([]hg.Series, error) {
			var out []hg.Series
			for _, id := range ids {
				if id == "p2" {
					out = append(out, hg.Series{
						ID:           "p2",
						Title:        "引她入室（漫剧版）",
						ContentType:  hg.ContentTypeMotionComic,
						EpisodeCount: 50,
						Score:        "2100.0万热度",
						RelatedNovel: &hg.RelatedNovel{BookID: "bk-1", Title: "《引她入室》"},
					})
				}
			}
			return out, nil
		},
	}

	a, tt := newHGTestApp(t, svc)
	a.switchMode(modeHongguo)
	// Simulate 刷剧 opening a minimal feed card (no RelatedNovel or Category yet)
	// so GetSeries hydration and inline 简介 related works work end-to-end.
	feedCard := hg.Series{ID: "p1", Title: "引她入室", EpisodeCount: 68}
	a.hg.root = hgRootFeed
	a.hg.feed = []hg.Series{feedCard}
	a.hg.feedIdx = 0
	a.hgFeedOpen(feedCard)
	a.hg.player.drawerOpen = true
	tt.Frame()

	if tt.HasText("相关") {
		t.Fatalf("expected no separate 相关 drawer tab; texts=%q", tt.Texts())
	}

	// Switch drawer to 「简介」 tab.
	if err := tt.Click("简介"); err != nil {
		t.Fatalf("click 简介 tab: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	waitUntil(t, a, tt, "player Info drawer detail + related loaded", func() bool {
		hp := a.hg.player
		return hp != nil && hp.series.RelatedNovel != nil && hp.relatedLoaded &&
			len(hp.related.Adaptations) == 2 && len(hp.related.ComicRecs) == 1
	})
	tt.Frame()

	for _, want := range []string{
		"基本信息",
		"一场精心设计的反向猎杀。",
		"原著 → 改编作品",
		"共 2 部改编",
		"番茄原著",
		"正在观看",
		"引她入室（漫剧版）",
		"同类型漫剧推荐",
		"悬疑漫剧",
	} {
		if !tt.HasText(want) {
			t.Fatalf("player drawer 简介 missing %q; texts=%q", want, tt.Texts())
		}
	}

	// Clicking another adaptation switches playback directly and keeps 刷剧 feed entry synced.
	if err := tt.Click("引她入室（漫剧版）"); err != nil {
		t.Fatalf("click adaptation in 简介 drawer: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if hp := a.hg.player; hp == nil || hp.series.ID != "p2" || !hp.feed {
		t.Fatalf("expected feed player switched to adaptation p2, got %+v", hp)
	}
	if a.hg.feed[0].ID != "p2" {
		t.Fatalf("expected h.feed[0] synced to p2, got %+v", a.hg.feed[0])
	}
	if top := a.hg.top(); top == nil || top.kind != hgPagePlayer || top.seriesID != "p2" {
		t.Fatalf("expected top page to stay hgPagePlayer for p2, got %+v", top)
	}
}

func TestHGRelatedEnglishTranslations(t *testing.T) {
	setUILang(langEnglish)
	defer setUILang("")

	for zh, want := range map[string]string{
		"相关作品":      "Related Works",
		"原著 → 改编作品": "Source Novel → Adaptations",
		"正在观看":      "Watching",
		"真人短剧":      "Live-Action",
		"同类型漫剧推荐":   "Similar Motion Comics",
	} {
		if got := tl(zh); got != want {
			t.Errorf("tl(%q) = %q, want %q", zh, got, want)
		}
	}
}
