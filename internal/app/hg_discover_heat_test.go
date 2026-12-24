package app

import (
	"context"
	"errors"
	"sync"
	"testing"

	"douyin/internal/hg"
)

func TestHGDiscoverHydratesHeatAcrossChannelsAndLeavesMissingBlank(t *testing.T) {
	t.Parallel()
	var (
		mu         sync.Mutex
		batchCalls [][]string
	)
	svc := &stubHGService{
		discoverFn: func(_ context.Context, channel, _ string) (hg.Page[hg.Series], error) {
			switch channel {
			case "推荐":
				return hg.Page[hg.Series]{
					Items: []hg.Series{
						{ID: "7701", Title: "推荐热剧", EpisodeCount: 80},
						{ID: "7702", Title: "推荐无热度剧", EpisodeCount: 60},
					},
				}, nil
			case "真人剧":
				return hg.Page[hg.Series]{
					Items: []hg.Series{
						{ID: "7703", Title: "真人热门剧", EpisodeCount: 92},
					},
				}, nil
			case "漫剧":
				return hg.Page[hg.Series]{
					Items: []hg.Series{
						{ID: "7704", Title: "漫剧热门番", EpisodeCount: 114},
					},
				}, nil
			default:
				return hg.Page[hg.Series]{}, nil
			}
		},
		batchFn: func(_ context.Context, ids []string) ([]hg.Series, error) {
			mu.Lock()
			batchCalls = append(batchCalls, append([]string(nil), ids...))
			mu.Unlock()
			out := make([]hg.Series, 0, len(ids))
			for _, id := range ids {
				switch id {
				case "7701":
					out = append(out, hg.Series{ID: "7701", Score: "380.0万热度", EpisodeCount: 80, Category: "都市"})
				case "7702":
					// No heat returned from upstream -> Score stays empty.
					out = append(out, hg.Series{ID: "7702", EpisodeCount: 60})
				case "7703":
					out = append(out, hg.Series{ID: "7703", Score: "4463.4万热度", EpisodeCount: 92, Category: "爱情"})
				case "7704":
					out = append(out, hg.Series{ID: "7704", Score: "4263.8万热度", EpisodeCount: 114, Category: "玄幻"})
				}
			}
			return out, nil
		},
	}

	a, tt := newHGTestApp(t, svc)
	a.switchMode(modeHongguo)
	a.hgSelectRoot(hgRootDiscover)
	tt.Frame()

	waitDiscover := func(desc string, wantTexts ...string) {
		t.Helper()
		waitUntil(t, a, tt, desc, func() bool {
			for _, want := range wantTexts {
				if !tt.HasText(want) {
					return false
				}
			}
			return true
		})
	}

	// 1. 推荐: shows episode count on bottom-left + hydrated heat on bottom-right,
	//    while items without heat still show episode count and omit empty heat.
	waitDiscover("推荐 discover heat", "推荐热剧", "全80集", "380.0万热度", "推荐无热度剧", "全60集")
	if got := a.hg.discoverList("推荐").items[1].Score; got != "" {
		t.Fatalf("expected empty score for 7702, got %q", got)
	}

	// 2. 真人剧: switching channel loads & hydrates heat.
	if err := tt.Click("真人剧"); err != nil {
		t.Fatalf("click 真人剧: %v", err)
	}
	tt.Frame()
	waitDiscover("真人剧 discover heat", "真人热门剧", "全92集", "4463.4万热度")

	// 3. 漫剧: switching channel loads & hydrates heat.
	if err := tt.Click("漫剧"); err != nil {
		t.Fatalf("click 漫剧: %v", err)
	}
	tt.Frame()
	waitDiscover("漫剧 discover heat", "漫剧热门番", "全114集", "4263.8万热度")

	mu.Lock()
	defer mu.Unlock()
	if len(batchCalls) < 3 {
		t.Fatalf("expected GetSeriesBatch calls for all 3 discover channels, got %v", batchCalls)
	}
}

func TestHGDiscoverHeatFailureLeavesCardsUsableWithoutError(t *testing.T) {
	t.Parallel()
	svc := &stubHGService{
		discoverFn: func(_ context.Context, _, _ string) (hg.Page[hg.Series], error) {
			return hg.Page[hg.Series]{
				Items: []hg.Series{{ID: "7710", Title: "离线容错剧", EpisodeCount: 45}},
			}, nil
		},
		batchFn: func(_ context.Context, _ []string) ([]hg.Series, error) {
			return nil, errors.New("batch timeout")
		},
	}

	a, tt := newHGTestApp(t, svc)
	a.switchMode(modeHongguo)
	a.hgSelectRoot(hgRootDiscover)
	tt.Frame()

	waitUntil(t, a, tt, "discover card without heat", func() bool {
		return tt.HasText("离线容错剧") && tt.HasText("全45集")
	})
	l := a.hg.discoverList("推荐")
	if l.err.Kind != hg.ErrKindNone {
		t.Fatalf("batch heat error must not surface as discover error: %+v", l.err)
	}
	if l.items[0].Score != "" {
		t.Fatalf("expected empty score when batch fails, got %q", l.items[0].Score)
	}
}
