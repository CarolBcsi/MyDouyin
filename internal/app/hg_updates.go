package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/fq"
	"douyin/internal/hg"
)

const hgUpdateInterval = 15 * time.Minute

type hgTrackSnapshot struct {
	SeenEpisodes   int       `json:"seenEpisodes"`
	LatestEpisodes int       `json:"latestEpisodes"`
	NewSeasonID    string    `json:"newSeasonID,omitempty"`
	NewSeasonTitle string    `json:"newSeasonTitle,omitempty"`
	SeenSeasonID   string    `json:"seenSeasonID,omitempty"`
	Finished       bool      `json:"finished,omitempty"`
	CheckedAt      time.Time `json:"checkedAt"`
	// ListedAt is when LatestEpisodes was read from the series' own list or
	// detail; zero for a count from elsewhere (#1472).
	ListedAt time.Time `json:"listedAt,omitzero"`
	// Drama is the whole drama's size, from its season list (#1167).
	Drama hgDramaSize `json:"drama,omitzero"`
}

// hgDramaSize is a drama's released seasons and their episodes in all;
// Episodes is 0 while a season's count is unknown.
type hgDramaSize struct {
	Seasons  int `json:"seasons,omitempty"`
	Episodes int `json:"episodes,omitempty"`
}

func hgDramaSizeOf(seasons []hg.Season) hgDramaSize {
	var d hgDramaSize
	known := true
	for _, s := range seasons {
		if s.SeriesID == "" || s.IsUpcoming() {
			continue
		}
		d.Seasons++
		d.Episodes += s.EpisodeCount
		known = known && s.EpisodeCount > 0
	}
	if !known {
		d.Episodes = 0
	}
	return d
}

func (s hgTrackSnapshot) badge() string {
	if s.NewSeasonID != "" && s.NewSeasonID != s.SeenSeasonID {
		return "有新季"
	}
	if s.SeenEpisodes > 0 && s.LatestEpisodes > s.SeenEpisodes {
		return fmt.Sprintf("更新至%d集", s.LatestEpisodes)
	}
	return ""
}

type hgTrackUpdates struct {
	path    string
	byID    map[string]hgTrackSnapshot
	version hgTrackVersion
	next    time.Time
	busy    bool
	empty   bool
	unread  int
}

func loadHGTrackUpdates(dir string) hgTrackUpdates {
	u := hgTrackUpdates{}
	if dir != "" {
		u.path = filepath.Join(dir, "hg-track-updates.json")
		if data, err := os.ReadFile(u.path); err == nil {
			if json.Unmarshal(data, &u.byID) != nil {
				u.byID = nil
			}
		}
	}
	if u.byID == nil {
		u.byID = make(map[string]hgTrackSnapshot)
	}
	return u
}

func (h *hgApp) saveTrackUpdates() {
	h.trackRev++
	if h.updates.path != "" {
		writeJSONAtomic(h.updates.path, h.updates.byID)
	}
}

// listedEpisodes keeps n as the episodes of series id, as its own episode
// list or detail has just said. Hongguo's season list counts episodes it does
// not have (92 for a season of 91), which a drama never got to the end of (#1472).
func (h *hgApp) listedEpisodes(id string, n int) {
	if id == "" || n <= 0 {
		return
	}
	h.hist.SetListedEpisodes(id, n)
	h.trackRev++
	if s, ok := h.updates.byID[id]; ok {
		s.list(n, time.Now())
		h.updates.byID[id] = s
		h.saveTrackUpdates()
	}
}

func (s *hgTrackSnapshot) list(n int, at time.Time) {
	s.LatestEpisodes, s.ListedAt = n, at
	s.SeenEpisodes = min(s.SeenEpisodes, n)
}

func (h *hgApp) seenTrackUpdate(id string) {
	if id == "" {
		return
	}
	changed := false
	for key, s := range h.updates.byID {
		before := s
		if key == id {
			s.SeenEpisodes = s.LatestEpisodes
			s.SeenSeasonID = s.NewSeasonID
		} else if s.NewSeasonID == id {
			s.SeenSeasonID = id
		}
		if s != before {
			h.updates.byID[key] = s
			changed = true
		}
	}
	if changed {
		h.saveTrackUpdates()
	}
}

// Recount only when the shelf changes. In particular, a cloud shelf can arrive
// after the first frame and a sign-out must hide its dots without losing history.
func (a *app) hgUpdateTick(c *ui.Context, manual bool) {
	h := a.hg
	u := &h.updates
	now := c.Now()
	v := hgTrackVersion{local: h.trackRev, cloud: h.auth.trackRev, account: h.auth.gen, signedIn: h.auth.signedIn}
	if a.fq != nil {
		v.fqRev = a.fq.videoRev
	}
	if !manual && v == u.version && (u.empty || now.Before(u.next)) {
		if !u.empty {
			c.After(u.next.Sub(now))
		}
		return
	}
	var fqFavs []fq.CloudVideoFavorite
	if a.fq != nil {
		fqFavs = a.fq.videoFavs
	}
	favs := hgMergedFavoritesWithFanqie(h, fqFavs)
	if u.byID == nil {
		*u = loadHGTrackUpdates(h.cfg.ProfileDir)
	}
	u.version = v
	u.empty = len(favs) == 0
	u.unread = 0
	for _, e := range favs {
		s, ok := u.byID[e.SeriesID]
		if !ok {
			u.byID[e.SeriesID] = hgTrackSnapshot{SeenEpisodes: e.EpisodeCount, LatestEpisodes: e.EpisodeCount}
		} else if s.badge() != "" {
			u.unread++
		}
	}
	if u.empty || u.busy || h.svc == nil || (!manual && now.Before(u.next)) {
		return
	}
	u.next = now.Add(hgUpdateInterval)
	c.After(hgUpdateInterval)
	ids := u.batch(favs, now, manual)
	if len(ids) == 0 {
		return
	}
	u.busy = true
	svc := h.svc
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), hgRequestTimeout)
		defer cancel()
		series, err := svc.GetSeriesBatch(ctx, ids)
		seasons := make([][]hg.Season, len(series))
		var wg sync.WaitGroup
		for worker := range 2 {
			wg.Go(func() {
				for i := worker; i < len(series) && ctx.Err() == nil; i += 2 {
					s := series[i]
					if s.MultiSeason || s.AlbumID != "" && s.AlbumID != "0" {
						seasons[i], _ = svc.Seasons(ctx, s.ID)
					}
				}
			})
		}
		wg.Wait()
		a.post(func() {
			u.busy = false
			if a.hg != h || h.auth.gen != v.account {
				return
			}
			// Missing IDs must rotate out too, or ten removed titles can starve the entire shelf.
			for _, id := range ids {
				if s, ok := u.byID[id]; ok {
					s.CheckedAt = now
					u.byID[id] = s
				}
			}
			if err != nil || len(series) == 0 {
				h.saveTrackUpdates()
				if manual {
					a.toast = "追剧更新检查失败，请稍后重试"
				}
				return
			}
			for i, s := range series {
				h.applyTrackUpdate(s, seasons[i], favs)
			}
			h.saveTrackUpdates()
			if manual {
				a.toast = fmt.Sprintf("已检查 %d 部追剧", len(series))
			}
		})
	}()
}

// One SDK batch. Break ties in shelf order, and give ongoing series a head
// start over finished ones while still rotating through older seasons. One
// part watched counts as ongoing: its count may be what keeps it so (#1472).
func (u *hgTrackUpdates) batch(favs []hgTrackEntry, now time.Time, manual bool) []string {
	priority := func(e hgTrackEntry) time.Time {
		s := u.byID[e.SeriesID]
		if s.Finished && (e.EpisodeIndex == 0 || hgSeriesDone(e.WatchEntry)) {
			return s.CheckedAt.Add(6 * time.Hour)
		}
		return s.CheckedAt
	}
	slices.SortStableFunc(favs, func(x, y hgTrackEntry) int { return priority(x).Compare(priority(y)) })
	var ids []string
	for _, e := range favs {
		if !manual && now.Sub(u.byID[e.SeriesID].CheckedAt) < hgUpdateInterval {
			continue
		}
		ids = append(ids, e.SeriesID)
		if len(ids) == 10 {
			break
		}
	}
	return ids
}

func (h *hgApp) applyTrackUpdate(s hg.Series, seasons []hg.Season, favs []hgTrackEntry) {
	snap, ok := h.updates.byID[s.ID]
	if !ok {
		return
	} // unfollowed during the request
	snap.Finished = s.Finished || s.ReleaseStatus == hg.ReleaseFinished
	firstUnknown := snap.SeenEpisodes == 0
	if firstUnknown {
		snap.SeenEpisodes = s.EpisodeCount
	}
	if s.EpisodeCount > 0 {
		snap.list(s.EpisodeCount, time.Now())
		h.hist.SetListedEpisodes(s.ID, s.EpisodeCount)
	}
	if len(seasons) > 0 {
		snap.Drama = hgDramaSizeOf(seasons)
	}
	if next, ok := hgLaterSeason(seasons, s.ID); ok {
		snap.NewSeasonID, snap.NewSeasonTitle = next.SeriesID, next.Title
		progress, _ := hgMergedProgress(h, next.SeriesID)
		if firstUnknown || progress.EpisodeIndex > 0 || slices.ContainsFunc(favs, func(e hgTrackEntry) bool { return e.SeriesID == next.SeriesID }) {
			snap.SeenSeasonID = next.SeriesID
		}
	}
	if snap.badge() != "" {
		delete(h.detailCache, s.ID)
		if top := h.top(); top != nil && top.series.ID == s.ID && (top.kind == hgPageDetail || top.kind == hgPagePlayer) {
			snap.SeenEpisodes, snap.SeenSeasonID = snap.LatestEpisodes, snap.NewSeasonID
		}
	}
	h.updates.byID[s.ID] = snap
}

func hgUpdateBadge(c *ui.Context, e hgTrackEntry) {
	if e.update == "" {
		return
	}
	ui.Row(c).Height(21).PaddingX(7).Gap(4).Radius(11).AlignItems(ui.Center).Background(ui.Hex("#dc3348")).Children(func() {
		ui.Box(c).Size(5, 5).Radius(3).Background(white)
		ui.Text(c, tl(e.update)).FontSize(11).FontWeight(boldWeight(700)).TextColor(white).SingleLine()
	})
}

// Seasons is ordered by the server's season index. Only consider released
// successors after finding the current season, never a same-title search hit.
func hgLaterSeason(seasons []hg.Season, id string) (hg.Season, bool) {
	var next hg.Season
	current := false
	for _, s := range seasons {
		if s.SeriesID == id {
			current = true
			continue
		}
		if current && s.SeriesID != "" && !s.IsUpcoming() && s.EpisodeCount > 0 {
			next = s
		}
	}
	return next, next.SeriesID != ""
}
