package app

import (
	"errors"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
	"douyin/internal/hub"
)

const (
	dyFilterAll   = ""
	dyFilterLive  = "live"
	dyFilterVideo = "video"
)

func dyLiveIDOf(v dy.Video) string {
	if v.Live == nil {
		return ""
	}
	rid := strings.TrimSpace(v.Live.WebRID)
	if rid == "" {
		rid = strings.TrimSpace(v.Live.RoomID)
	}
	if rid == "" {
		rid = strings.TrimPrefix(strings.TrimSpace(v.ID), "live:")
	}
	if rid == "" {
		return ""
	}
	return "live:" + rid
}

func dyLiveKey(v dy.Video) string {
	if v.Live == nil {
		return v.ID
	}
	if v.Live.WebRID != "" {
		return "web:" + v.Live.WebRID
	}
	if v.Live.RoomID != "" {
		return "room:" + v.Live.RoomID
	}
	if v.AuthorID != "" {
		return "author:" + v.AuthorID
	}
	return v.ID
}

func normalizeLiveCardVideo(v dy.Video) dy.Video {
	if v.Live == nil {
		return v
	}
	if id := dyLiveIDOf(v); id != "" {
		v.ID = id
	}
	if strings.TrimSpace(v.Desc) == "" && v.Author != "" {
		v.Desc = v.Author + "的直播"
	}
	if v.Cover == "" {
		v.Cover = v.Poster
	}
	if v.Cover == "" {
		v.Cover = v.Avatar
	}
	if v.Poster == "" {
		v.Poster = v.Cover
	}
	return v
}

// recordDouyinLiveWatch records a Douyin live room in the local watch timeline
// with Live=true and a canonical "live:<web_rid>" ID so history preserves live
// rooms separately from VOD videos and can reopen them cleanly.
func (a *app) recordDouyinLiveWatch(v dy.Video) {
	if a.isTikTok() || v.Live == nil {
		return
	}
	id := dyLiveIDOf(v)
	if id == "" {
		return
	}
	title := strings.TrimSpace(v.Desc)
	if title == "" && v.Author != "" {
		title = v.Author + "的直播"
	}
	cover := v.Cover
	if cover == "" {
		cover = v.Poster
	}
	if cover == "" {
		cover = v.Avatar
	}
	a.recordItem(hub.Item{
		Source: hub.Douyin,
		ID:     id,
		Title:  title,
		Author: v.Author,
		UID:    v.AuthorID,
		Cover:  cover,
		Live:   true,
	})
}

// douyinLiveHistoryVideos returns locally recorded Douyin live rooms from the
// watch timeline, newest first, as preview dy.Video items that refresh on play.
func (a *app) douyinLiveHistoryVideos() []dy.Video {
	if a.hub == nil {
		return nil
	}
	recent := a.hub.Recent(0)
	var out []dy.Video
	seen := map[string]bool{}
	for _, it := range recent {
		if it.Source != hub.Douyin || (!it.Live && !strings.HasPrefix(it.ID, "live:")) {
			continue
		}
		rid := strings.TrimPrefix(strings.TrimSpace(it.ID), "live:")
		if rid == "" {
			continue
		}
		id := "live:" + rid
		if seen[id] {
			continue
		}
		seen[id] = true
		title := strings.TrimSpace(it.Title)
		if title == "" {
			if it.Author != "" {
				title = it.Author + "的直播"
			} else {
				title = "直播间"
			}
		}
		out = append(out, dy.Video{
			ID:        id,
			Desc:      title,
			Author:    it.Author,
			AuthorID:  it.UID,
			Cover:     it.Cover,
			Poster:    it.Cover,
			Created:   it.WatchedAt,
			WatchedAt: it.WatchedAt,
			Live:      &dy.Live{WebRID: rid, RoomID: rid},
		})
	}
	return out
}

// douyinHistoryPager is Douyin's history of videos watched with this
// machine's of live rooms, by when each was watched, or one of the two, as
// a.historyFilter ("", "live", "video") says.
func (a *app) douyinHistoryPager() dy.Pager[dy.Video] {
	filter := a.historyFilter
	var remote dy.Pager[dy.Video]
	if a.c != nil {
		remote = a.c.History()
	}
	return a.douyinHistoryPagerFrom(filter, remote)
}

func (a *app) douyinHistoryPagerFrom(filter string, remote dy.Pager[dy.Video]) dy.Pager[dy.Video] {
	if remote == nil || filter == dyFilterLive {
		remote = func() ([]dy.Video, error) { return nil, nil }
	}
	if filter != dyFilterVideo {
		remote = dy.WithWatched(remote, a.douyinLiveHistoryVideos)
	}
	seen := map[string]bool{}
	return func() ([]dy.Video, error) {
		for {
			vs, err := remote()
			if err != nil || len(vs) == 0 {
				return nil, err
			}
			var out []dy.Video
			for _, v := range vs {
				if filter == dyFilterVideo && v.Live != nil {
					continue
				}
				if v.ID != "" {
					if seen[v.ID] {
						continue
					}
					seen[v.ID] = true
				}
				out = append(out, v)
			}
			if len(out) > 0 {
				return out, nil
			}
		}
	}
}

func (a *app) setHistoryFilter(mode string) {
	if a.historyFilter == mode {
		return
	}
	a.historyFilter = mode
	if h := a.mine["观看历史"]; h != nil && h.restart != nil {
		a.refresh(h)
	}
}

func (a *app) historyFilterSelect(c *ui.Context) {
	cur := "全部"
	switch a.historyFilter {
	case dyFilterLive:
		cur = "直播"
	case dyFilterVideo:
		cur = "视频"
	}
	if trSelect(c.Key("history-filter"), &cur, []string{"全部", "直播", "视频"}).Width(88).Label(tl("历史筛选")).Changed() {
		switch cur {
		case "直播":
			a.setHistoryFilter(dyFilterLive)
		case "视频":
			a.setHistoryFilter(dyFilterVideo)
		default:
			a.setHistoryFilter(dyFilterAll)
		}
	}
}

func (a *app) setFollowFilter(mode string) {
	if a.followFilter == mode {
		return
	}
	a.followFilter = mode
	if a.follow != nil && a.follow.restart != nil {
		a.refresh(a.follow)
	}
}

func (a *app) followFilterSelect(c *ui.Context) {
	cur := "全部"
	switch a.followFilter {
	case dyFilterLive:
		cur = "直播中"
	case dyFilterVideo:
		cur = "视频"
	}
	if trSelect(c.Key("follow-filter"), &cur, []string{"全部", "直播中", "视频"}).Width(96).Label(tl("关注筛选")).Changed() {
		switch cur {
		case "直播中":
			a.setFollowFilter(dyFilterLive)
		case "视频":
			a.setFollowFilter(dyFilterVideo)
		default:
			a.setFollowFilter(dyFilterAll)
		}
	}
}

func (a *app) followLivePager() dy.Pager[dy.Video] {
	done := false
	return func() ([]dy.Video, error) {
		if done {
			return nil, nil
		}
		done = true
		var rooms []dy.Video
		if a.c != nil {
			var err error
			rooms, err = a.c.FollowLive()
			if err != nil {
				if len(a.followLive) > 0 {
					rooms = a.followLive
				} else {
					return nil, err
				}
			}
		} else {
			rooms = a.followLive
		}
		out := make([]dy.Video, 0, len(rooms))
		for _, r := range rooms {
			out = append(out, normalizeLiveCardVideo(r))
		}
		return out, nil
	}
}

func filterNonLivePager(next dy.Pager[dy.Video]) dy.Pager[dy.Video] {
	return func() ([]dy.Video, error) {
		for {
			vs, err := next()
			if err != nil || len(vs) == 0 {
				return nil, err
			}
			var out []dy.Video
			for _, v := range vs {
				if v.Live == nil {
					out = append(out, v)
				}
			}
			if len(out) > 0 {
				return out, nil
			}
		}
	}
}

// searchLiveRooms collects live rooms for a search page's header strip from
// both matched live accounts (p.users[i].Live) and SearchLive results.
func (a *app) searchLiveRooms(p *page) []dy.Video {
	if a.isTikTok() || p == nil {
		return nil
	}
	var out []dy.Video
	seen := map[string]bool{}
	add := func(v dy.Video) {
		if v.Live == nil {
			return
		}
		v = normalizeLiveCardVideo(v)
		if v.Live.WebRID == "" && v.Live.RoomID == "" {
			return
		}
		key := dyLiveKey(v)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, v)
	}
	for _, u := range p.users {
		if u.Live != nil {
			add(*u.Live)
		}
	}
	for _, v := range p.searchLive {
		add(v)
	}
	return out
}

// mergeFollowLiveUsers cross-references searched users against the latest
// in-memory FollowLive snapshot so followed streamers who just started live
// show on air even if they ranked outside the top search-profile probe cap.
func (a *app) mergeFollowLiveUsers(us []dy.User) []dy.User {
	if len(us) == 0 || len(a.followLive) == 0 {
		return us
	}
	byID := make(map[string]dy.Video, len(a.followLive))
	byUID := make(map[string]dy.Video, len(a.followLive))
	for _, v := range a.followLive {
		if v.Live == nil || v.Live.Ended {
			continue
		}
		if v.AuthorID != "" {
			byID[v.AuthorID] = v
		}
		if v.AuthorUID != "" {
			byUID[v.AuthorUID] = v
		}
	}
	out := slices.Clone(us)
	for i := range out {
		if out[i].Live != nil {
			continue
		}
		v, ok := byID[out[i].ID]
		if !ok && out[i].UID != "" {
			v, ok = byUID[out[i].UID]
		}
		if !ok {
			continue
		}
		liveCopy := *v.Live
		v.Live = &liveCopy
		v.Author = firstNonEmptyStr(v.Author, out[i].Name)
		v.AuthorID = firstNonEmptyStr(v.AuthorID, out[i].ID)
		v.AuthorUID = firstNonEmptyStr(v.AuthorUID, out[i].UID)
		v.Avatar = firstNonEmptyStr(v.Avatar, out[i].Avatar)
		v.AuthorFollow = max(v.AuthorFollow, out[i].FollowStatus)
		out[i].Live = &v
	}
	return out
}

// loadSearchHeader fetches (or re-fetches on refresh) the search page's
// matched accounts and live rooms, guarding against stale generations (#1301).
func (a *app) loadSearchHeader(p *page) {
	if p == nil || p.query == "" {
		return
	}
	q := p.query
	gen := p.gen
	if a.isTikTok() {
		tt := a.tt
		if tt == nil {
			return
		}
		go func() {
			if us, err := tt.SearchUsers(q); err == nil {
				a.post(func() {
					if p.gen == gen {
						p.users = us
					}
				})
			}
		}()
		return
	}
	c := a.c
	if c == nil {
		return
	}
	liveTab := p.searchTab == "live" || p.isLiveOnly()
	if liveTab {
		p.searchLive = nil
	}
	go func() {
		us, err := c.SearchUsers(q)
		if err == nil {
			a.post(func() {
				if p.gen == gen {
					p.users = a.mergeFollowLiveUsers(us)
				}
			})
		}
		// Run SearchLive sequentially after SearchUsers (only when SearchUsers
		// did not hit verify/login and the grid itself isn't already SearchLive)
		// so live streamers appear in desktop search without tripping Douyin's
		// anti-bot fan-out limit (#459, #467, #1301).
		if !liveTab && (err == nil || (!errors.Is(err, dy.ErrVerify) && !errors.Is(err, dy.ErrNeedLogin))) {
			if rooms, lerr := c.SearchLive(q)(); lerr == nil {
				a.post(func() {
					if p.gen == gen {
						p.searchLive = rooms
					}
				})
			}
		}
	}()
}

// searchLiveTabPager wraps SearchLive for the 直播 search tab: when Douyin's
// /aweme/v1/web/live/search/ index lags behind a newly started stream and
// returns zero rooms on page 1, it falls back to real-time live rooms found via
// SearchUsers (which cross-checks user profiles) (#1301).
func (a *app) searchLiveTabPager(q string) dy.Pager[dy.Video] {
	c := a.c
	next := c.SearchLive(q)
	first := true
	return func() ([]dy.Video, error) {
		vs, err := next()
		if !first {
			return vs, err
		}
		first = false
		if err != nil || len(vs) > 0 {
			return vs, err
		}
		users, uerr := c.SearchUsers(q)
		if uerr != nil {
			return nil, nil
		}
		var rooms []dy.Video
		seen := map[string]bool{}
		for _, u := range users {
			if u.Live == nil {
				continue
			}
			v := normalizeLiveCardVideo(*u.Live)
			key := dyLiveKey(v)
			if seen[key] {
				continue
			}
			seen[key] = true
			rooms = append(rooms, v)
		}
		return rooms, nil
	}
}

func (a *app) searchTabLabel(p *page) string {
	if p != nil && (p.searchTab == "live" || p.isLiveOnly()) {
		return "直播"
	}
	return onOff(a.searchVideos, "视频", "综合")
}

// setSearchTab switches a Douyin search page between 综合, 视频, and 直播.
// Picking 综合 or 视频 keeps the persisted a.searchVideos preference (#358);
// picking 直播 switches this search page to live rooms without altering the
// default video/general preference.
func (a *app) setSearchTab(p *page, label string) {
	if p == nil || p.query == "" {
		return
	}
	switch label {
	case "直播":
		if p.searchTab == "live" && p.liveOnly {
			return
		}
		p.searchTab = "live"
		p.liveOnly = true
		p.covers = liveCovers
		a.refresh(p)
	case "视频":
		changed := p.searchTab == "live" || p.liveOnly || !a.searchVideos
		p.searchTab = ""
		p.liveOnly = false
		p.covers = 0
		a.searchVideos = true
		if changed {
			a.refresh(p)
		}
	default:
		changed := p.searchTab == "live" || p.liveOnly || a.searchVideos
		p.searchTab = ""
		p.liveOnly = false
		p.covers = 0
		a.searchVideos = false
		if changed {
			a.refresh(p)
		}
	}
}
