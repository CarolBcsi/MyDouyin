package app

import (
	"context"
	"sync/atomic"
	"testing"

	"douyin/internal/hg"
)

func TestHGInfoDrawerAuthorLazyLoadAndSwitch1268(t *testing.T) {
	t.Parallel()
	cur := hg.Series{
		ID:       "cur-1",
		Title:    "当前热剧",
		Author:   "墨白",
		Abstract: "剧情简介内容",
		Score:    "9.2分",
	}
	sameSeason := hg.Series{ID: "season-2", Title: "当前热剧2", Author: "墨白"}
	otherByAuthor := hg.Series{ID: "author-2", Title: "墨白另一部剧", Author: "墨白", Score: "9.5分", EpisodeCount: 60}
	unrelated := hg.Series{ID: "other-9", Title: "无关短剧", Author: "路人"}

	var searchCalls atomic.Int32
	svc := &stubHGService{
		getSeriesFn: func(_ context.Context, id string) (hg.Series, error) {
			switch id {
			case cur.ID:
				return cur, nil
			case otherByAuthor.ID:
				return otherByAuthor, nil
			default:
				return hg.Series{ID: id, Title: "剧集 " + id}, nil
			}
		},
		episodesFn: func(_ context.Context, id string) ([]hg.Episode, error) {
			return []hg.Episode{{ID: id + "-ep1", Index: 1, Title: "第1集"}}, nil
		},
		searchFn: func(_ context.Context, _ string, _ string, _ hg.SearchFilter) (hg.Page[hg.Series], error) {
			searchCalls.Add(1)
			return hg.Page[hg.Series]{Items: []hg.Series{cur, sameSeason, otherByAuthor, unrelated}}, nil
		},
	}

	a, tt := newHGTestApp(t, svc)
	a.switchMode(modeHongguo)
	a.hgOpenPlayer(cur, []hg.Episode{{ID: "cur-1-ep1", Index: 1, Title: "第1集"}}, 0)
	hp := a.hg.player
	hp.drawerOpen = true
	hp.drawerTab = hgDrawerTabInfo
	hp.relatedLoaded = true
	hp.related = hg.RelatedWorks{
		Adaptations: []hg.Adaptation{
			{Series: cur, Kind: hg.AdaptationSeason, Current: true},
			{Series: sameSeason, Kind: hg.AdaptationSeason},
		},
	}

	// Opening 简介 shows the author without issuing any author-works Search RPC.
	tt.Frame()
	if !tt.HasText("墨白") || !tt.HasText("查看同作者剧集") {
		t.Fatalf("expected author row in 简介 drawer, texts=%q", tt.Texts())
	}
	if got := searchCalls.Load(); got != 0 {
		t.Fatalf("author search called %d times before expanding, want 0", got)
	}

	// Clicking the author row expands and lazily fetches same-author dramas once.
	if err := tt.Click("查看同作者剧集"); err != nil {
		t.Fatalf("click 查看同作者剧集: %v", err)
	}
	waitUntil(t, a, tt, "player author works loaded", func() bool {
		return hp.authorWorks.loaded
	})
	tt.Frame()

	if got := searchCalls.Load(); got != 1 {
		t.Fatalf("author search calls = %d, want 1", got)
	}
	if !tt.HasText("同作者其他剧集") || !tt.HasText("墨白另一部剧") {
		t.Fatalf("expected same-author drama rendered, texts=%q", tt.Texts())
	}
	if tt.HasText("无关短剧") {
		t.Fatalf("unrelated author drama should be filtered out")
	}

	// Clicking the same-author drama jumps straight into playing it.
	if err := tt.Click("墨白另一部剧"); err != nil {
		t.Fatalf("click 墨白另一部剧: %v", err)
	}
	tt.Frame()
	if a.hg.player == nil || a.hg.player.series.ID != otherByAuthor.ID {
		t.Fatalf("player series after click = %q, want %q", a.hg.player.series.ID, otherByAuthor.ID)
	}
}

func TestHGDetailAuthorLazyLoadAndOpen1268(t *testing.T) {
	t.Parallel()
	cur := hg.Series{ID: "d-1", Title: "详情主剧", Author: "青衫", EpisodeCount: 40}
	other := hg.Series{ID: "d-2", Title: "青衫新作", Author: "青衫", EpisodeCount: 50}

	var authorSearchCalls atomic.Int32
	svc := &stubHGService{
		getSeriesFn: func(_ context.Context, id string) (hg.Series, error) {
			if id == other.ID {
				return other, nil
			}
			return cur, nil
		},
		episodesFn: func(_ context.Context, id string) ([]hg.Episode, error) {
			return []hg.Episode{{ID: id + "-e1", Index: 1, Title: "第1集"}}, nil
		},
		searchFn: func(_ context.Context, q string, _ string, _ hg.SearchFilter) (hg.Page[hg.Series], error) {
			if q == "青衫" {
				authorSearchCalls.Add(1)
				return hg.Page[hg.Series]{Items: []hg.Series{cur, other}}, nil
			}
			return hg.Page[hg.Series]{}, nil
		},
	}

	a, tt := newHGTestApp(t, svc)
	a.switchMode(modeHongguo)
	a.hgOpenDetail(cur)
	waitUntil(t, a, tt, "detail loaded", func() bool {
		p := a.hg.top()
		return p != nil && p.kind == hgPageDetail && !p.loading && p.epLoaded
	})
	tt.Frame()

	// Detail page shows author without fetching same-author dramas until opened.
	if !tt.HasText("青衫") {
		t.Fatalf("detail missing author 青衫: %q", tt.Texts())
	}
	if got := authorSearchCalls.Load(); got != 0 {
		t.Fatalf("author search called %d times before opening, want 0", got)
	}

	if err := tt.Click("青衫"); err != nil {
		t.Fatalf("click author pill: %v", err)
	}
	waitUntil(t, a, tt, "detail author works loaded", func() bool {
		p := a.hg.top()
		return p != nil && p.authorWorks.loaded
	})
	tt.Frame()

	if got := authorSearchCalls.Load(); got != 1 {
		t.Fatalf("author search calls = %d, want 1", got)
	}
	if !tt.HasText("青衫新作") {
		t.Fatalf("expected same-author card 青衫新作: %q", tt.Texts())
	}
}
