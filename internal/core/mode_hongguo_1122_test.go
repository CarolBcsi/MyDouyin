package core

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/hg"
)

// fakeHG1122 is fakeHGMultiSeasonService with recommendations, counting
// the season lookups and telling when recommendations were first asked.
type fakeHG1122 struct {
	*fakeHGMultiSeasonService
	recommends []hg.Series
	seasons    atomic.Int32
	once       sync.Once
	related    chan struct{}
}

func (f *fakeHG1122) Seasons(_ context.Context, id string) ([]hg.Season, error) {
	f.seasons.Add(1)
	return f.seasonsByID[id], nil
}

func (f *fakeHG1122) SeriesRecommend(context.Context, string) ([]hg.Series, error) {
	f.once.Do(func() { close(f.related) })
	return f.recommends, nil
}

func hg1122Service(t *testing.T) *fakeHG1122 {
	cdn := fakeCDN(t)
	seasons := []hg.Season{
		{SeriesID: "s1", Title: "凡人第一季", EpisodeCount: 2, ReleaseStatus: hg.ReleaseFinished},
		{SeriesID: "s2", Title: "凡人第二季", EpisodeCount: 2, ReleaseStatus: hg.ReleaseReleased, Current: true},
		{SeriesID: "s3", Title: "凡人第三季", ReleaseStatus: hg.ReleaseUpcoming, StatusText: "待上线"},
	}
	eps := []hg.Episode{{ID: "e1", Index: 1, Duration: 90 * time.Second}, {ID: "e2", Index: 2, Duration: 90 * time.Second}}
	return &fakeHG1122{related: make(chan struct{}), fakeHGMultiSeasonService: &fakeHGMultiSeasonService{
		cdn: cdn.URL,
		seriesByID: map[string]hg.Series{
			"s2":   {ID: "s2", Title: "凡人第二季", EpisodeCount: 2, MultiSeason: true, Score: "9.2"},
			"solo": {ID: "solo", Title: "单季剧", EpisodeCount: 2, Score: "8.0"},
		},
		episodesByID: map[string][]hg.Episode{"s2": eps, "solo": eps},
		seasonsByID:  map[string][]hg.Season{"s2": seasons},
	}}
}

// #1122: a drama of several seasons plays with which season of how many
// and its score, for the tablet's 刷剧 capsule; one of a single season with
// its score, asking for no seasons.
func TestHongguoPlayTellsTheSeasonAndScore1122(t *testing.T) {
	svc := hg1122Service(t)
	swap(t, &newHGService, func(hg.Config) (hg.Service, error) { return svc, nil })
	c := startCore(t, Config{})

	session, _ := playAndFetch(t, c, PlayRequest{Source: ModeHongguo, ID: "s2"})
	if session.Drama == nil || *session.Drama != (DramaInfo{SeasonNumber: 2, SeasonCount: 3, Score: "9.2"}) {
		t.Fatalf("season 2 plays with %+v, want 第 2/3 季 and 9.2", session.Drama)
	}
	asked := svc.seasons.Load()
	session, _ = playAndFetch(t, c, PlayRequest{Source: ModeHongguo, ID: "solo"})
	if session.Drama == nil || *session.Drama != (DramaInfo{Score: "8.0"}) || svc.seasons.Load() != asked {
		t.Fatalf("a single season plays with %+v after %d season lookups, want only its score and none", session.Drama, svc.seasons.Load()-asked)
	}
}

// historyAfterRelated is an account whose watch history answers only once
// 相关 was asked for, failing after a second.
type historyAfterRelated struct {
	*fakeHGSyncAccount
	related <-chan struct{}
}

func (a historyAfterRelated) CloudHistory(ctx context.Context, bookType, offset, limit int) (hg.CloudHistoryPage, error) {
	select {
	case <-a.related:
	case <-time.After(time.Second):
		return hg.CloudHistoryPage{}, errors.New("history synced before 相关 was asked for")
	}
	return a.fakeHGSyncAccount.CloudHistory(ctx, bookType, offset, limit)
}

// #1122: signed in, the detail page loads 相关 while the account's history
// syncs rather than after it: a history that answers only once 相关 was
// asked for still gives the page its resume point, beside its seasons and
// recommendations.
func TestHongguoDetailLoadsRelatedWhileHistorySyncs1122(t *testing.T) {
	svc := hg1122Service(t)
	svc.recommends = []hg.Series{{ID: "rec", Title: "同类推荐", EpisodeCount: 60}}
	acct := &fakeHGSyncAccount{cloudHistory: []hg.CloudProgress{{Series: hg.Series{ID: "s2"}, EpisodeID: "e2", EpisodeIndex: 2, Position: 10 * time.Second, UpdatedAt: time.Now()}}}
	acct.signedIn.Store(true)
	swap(t, &newHGService, func(hg.Config) (hg.Service, error) { return svc, nil })
	swap(t, &newHGAccount, func(hg.Service, string) hgAccount { return historyAfterRelated{acct, svc.related} })
	c := startCore(t, Config{})

	var d Detail
	if code := call(t, c, "GET", "/api/v1/modes/hongguo/detail?id=s2", nil, &d); code != http.StatusOK {
		t.Fatalf("detail HTTP %d", code)
	}
	if d.ResumeEpisodeIndex != 1 || d.ResumePositionSec != 10 {
		t.Fatalf("detail resumes at episode %d, %d s; want the account's episode 2 at 10 s", d.ResumeEpisodeIndex+1, d.ResumePositionSec)
	}
	if seasons, _ := d.Card.Extra["seasons"].([]any); len(seasons) != 3 {
		t.Fatalf("detail seasons = %v, want 3", d.Card.Extra["seasons"])
	}
	if !slices.ContainsFunc(d.Related, func(m MediaCard) bool { return m.ID == "rec" }) {
		t.Fatalf("related = %+v, want the recommendation", d.Related)
	}
}

type hgDiscover1122 struct{ hg.Service }

func (hgDiscover1122) Discover(context.Context, string, string) (hg.Page[hg.Series], error) {
	return hg.Page[hg.Series]{Items: []hg.Series{{ID: "a"}, {ID: "watched"}, {ID: "b"}}}, nil
}

// #1122: 刷剧 plays the dramas not watched yet, here or on the account,
// before those watched, as the desktop's does.
func TestHongguoBingeFeedPutsWatchedLast1122(t *testing.T) {
	t.Parallel()
	hist, _ := hg.NewHistoryStore("")
	if err := hist.RecordProgress(hg.Series{ID: "watched"}, hg.Episode{ID: "w1", Index: 1}, time.Second); err != nil {
		t.Fatal(err)
	}
	h := hongguoMode{svc: hgDiscover1122{}, hist: hist}
	for ch, want := range map[string][]string{hgChRecommend: {"a", "b", "watched"}, hgChDiscover: {"a", "watched", "b"}} {
		page, err := h.Feed(t.Context(), FeedQuery{Channel: ch})
		var ids []string
		for _, it := range page.Items {
			ids = append(ids, it.ID)
		}
		if err != nil || !slices.Equal(ids, want) {
			t.Fatalf("Feed(%s) = %v, %v; want %v", ch, ids, err, want)
		}
	}
}
