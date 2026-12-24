package livehub

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"douyin/internal/dy"
	"douyin/internal/live"
)

// hotLister is a provider that lists its most watched rooms by page, from 1.
type hotLister interface {
	HotRooms(ctx context.Context, page int) (rooms []live.SearchRoom, more bool, err error)
}

func (p *douyuProvider) HotRooms(ctx context.Context, page int) ([]live.SearchRoom, bool, error) {
	return p.c.HotRooms(ctx, page)
}

func (p *biliProvider) HotRooms(ctx context.Context, page int) ([]live.SearchRoom, bool, error) {
	if p.h.bili == nil {
		return nil, false, nil
	}
	list, more, err := p.h.bili.LiveRecommend(ctx, page)
	rooms := make([]live.SearchRoom, 0, len(list))
	for _, r := range list {
		if r.RoomID > 0 {
			rooms = append(rooms, biliRoom(r))
		}
	}
	return rooms, more, err
}

var hotPlatforms = []live.Platform{
	live.PlatformHuya, live.PlatformDouyu, live.PlatformBili, live.PlatformDouyin,
	live.PlatformTwitch, live.PlatformYouTube,
}

const (
	hotBudget         = 12 * time.Second
	hotOverseasBudget = 4 * time.Second // beside the other platforms, which wait on it
	hotStalePages     = 3               // a list that only repeats itself has ended
)

// Hot pages through the most watched rooms on air of platform, or of every
// platform in turn with "": each call is the next page, none after the last.
// A call that fails can be repeated for the same page. ctx is for the whole
// list, not one page.
func (h *Hub) Hot(ctx context.Context, platform live.Platform) dy.Pager[live.SearchRoom] {
	if platform != "" {
		return h.hotOf(ctx, platform, hotBudget)
	}
	type source struct {
		platform live.Platform
		next     dy.Pager[live.SearchRoom]
		rooms    []live.SearchRoom
		err      error
	}
	var left []*source
	for _, p := range hotPlatforms {
		if h.providers[p] == nil {
			continue
		}
		budget := hotBudget
		if overseasHot(p) {
			if !h.reachable(p) {
				continue
			}
			budget = hotOverseasBudget
		}
		left = append(left, &source{platform: p, next: h.hotOf(ctx, p, budget)})
	}
	shown := false
	return func() ([]live.SearchRoom, error) {
		var wg sync.WaitGroup
		for _, s := range left {
			wg.Go(func() { s.rooms, s.err = s.next() })
		}
		wg.Wait()
		var out []live.SearchRoom
		var firstErr error
		for i, more := 0, true; more; i++ {
			more = false
			for _, s := range left {
				if i < len(s.rooms) {
					out, more = append(out, s.rooms[i]), true
				}
			}
		}
		for _, s := range left {
			if firstErr == nil {
				firstErr = s.err
			}
		}
		// One platform failing is no reason to hold back the others; it is
		// asked again with the next page.
		left = slices.DeleteFunc(left, func(s *source) bool { return s.err == nil && len(s.rooms) == 0 })
		if len(out) == 0 && !shown {
			return nil, firstErr
		}
		shown = true
		return out, nil
	}
}

func overseasHot(p live.Platform) bool {
	return p == live.PlatformTwitch || p == live.PlatformYouTube
}

func (h *Hub) hotOf(ctx context.Context, p live.Platform, budget time.Duration) dy.Pager[live.SearchRoom] {
	fetch := func() ([]live.SearchRoom, bool, error) { return nil, false, nil }
	if p == live.PlatformDouyin {
		if h.dy != nil {
			next := h.dy.LiveRoomsContext(ctx)
			fetch = func() ([]live.SearchRoom, bool, error) {
				videos, err := next()
				var rooms []live.SearchRoom
				for _, v := range videos {
					if r, ok := douyinRoom(v); ok {
						rooms = append(rooms, r)
					}
				}
				return rooms, len(videos) > 0, err
			}
		}
	} else if lister, ok := h.providers[p].(hotLister); ok {
		page := 1
		fetch = func() ([]live.SearchRoom, bool, error) {
			pctx, cancel := context.WithTimeout(ctx, budget)
			defer cancel()
			rooms, more, err := lister.HotRooms(pctx, page)
			if overseasHot(p) && ctx.Err() == nil {
				h.noteReach(p, err)
			}
			if err == nil {
				page++
			}
			return rooms, more, err
		}
	}
	seen := map[string]bool{}
	done := false
	return func() ([]live.SearchRoom, error) {
		for stale := 0; !done && stale < hotStalePages; stale++ {
			rooms, more, err := fetch()
			if err != nil {
				return nil, err
			}
			done = !more
			// Rooms move between pages as their viewers change.
			rooms = slices.DeleteFunc(rooms, func(r live.SearchRoom) bool {
				key := r.RoomID + ":" + r.VideoID
				dup := r.RoomID == "" || seen[key]
				seen[key] = true
				return dup
			})
			if len(rooms) > 0 {
				return rooms, nil
			}
		}
		done = true
		return nil, nil
	}
}

// An overseas platform is often out of reach without a proxy. Lists of every
// platform leave it out for a while once it couldn't be reached, so the
// others don't wait on it; asking for it alone always tries.
const unreachableFor = 10 * time.Minute

func (h *Hub) reachable(p live.Platform) bool {
	h.reachMu.Lock()
	defer h.reachMu.Unlock()
	return !time.Now().Before(h.downUntil[p])
}

func (h *Hub) noteReach(p live.Platform, err error) {
	h.reachMu.Lock()
	defer h.reachMu.Unlock()
	delete(h.downUntil, p)
	if err != nil && !errors.Is(err, context.Canceled) {
		h.downUntil[p] = time.Now().Add(unreachableFor)
	}
}

// TwitchReachable is false for a while after Twitch couldn't be reached.
func (h *Hub) TwitchReachable() bool { return h.reachable(live.PlatformTwitch) }
