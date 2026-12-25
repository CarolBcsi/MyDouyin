package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
)

// Whether a video's author is live comes with the lists that say so (推荐)
// and with every profile the app reads anyway. For the others (App 推荐,
// 相关推荐…) the profile of the author of the video being watched is asked
// for, seldom enough not to trip Douyin's verification: once the video has
// played authorLiveDwell, never two within authorLiveGap, an author not again
// for authorLiveFor, and nobody for authorLiveBackoff after a failure.
const (
	authorLiveDwell   = 3 * time.Second
	authorLiveGap     = 30 * time.Second
	authorLiveFor     = 5 * time.Minute
	authorLiveBackoff = 10 * time.Minute
)

type authorLiveState struct {
	known    map[string]authorLiveKnown // by sec_uid, as a profile had it
	over     map[string]bool            // rooms found off the air, by ID, that lists may still name
	watching *slot                      // the video being watched, since when
	since    time.Time
	next     time.Time // when the next profile may be asked for
	entering bool      // a press on the avatar is looking its room up
}

type authorLiveKnown struct {
	onAir bool
	at    time.Time
}

// noteAuthorLive takes from a profile just read whether its account is live.
func (a *app) noteAuthorLive(u dy.User) {
	if u.ID == "" {
		return
	}
	if a.authorLive.known == nil {
		a.authorLive.known = map[string]authorLiveKnown{}
	}
	a.authorLive.known[u.ID] = authorLiveKnown{onAir: u.OnAir, at: a.clockNow()}
}

// authorLiveNow is whether v's author is live, and whether that is known.
func (a *app) authorLiveNow(v dy.Video) (onAir, known bool) {
	if k, ok := a.authorLive.known[v.AuthorID]; ok && a.clockNow().Sub(k.at) < authorLiveFor {
		return k.onAir, true
	}
	return v.AuthorRoom != "" && v.AuthorRoom != "0" && !a.authorLive.over[v.AuthorRoom], v.AuthorRoom != ""
}

// authorOnAir is whether the avatar of v's author shows them live.
func (a *app) authorOnAir(v dy.Video) bool {
	if a.isTikTok() || v.Live != nil || v.AuthorID == "" || v.AuthorID == a.me.ID || isLocalVideo(v) {
		return false
	}
	onAir, _ := a.authorLiveNow(v)
	return onAir
}

// watchAuthorLive asks whether the author of s, the video on the stage, is
// live, where nothing has said. A failure goes unsaid: the avatar stays as is.
func (a *app) watchAuthorLive(s *slot) {
	st, now := &a.authorLive, a.clockNow()
	if st.watching != s {
		st.watching, st.since = s, now
	}
	if a.c == nil || a.paused || a.isTikTok() || s.v.Live != nil || s.v.AuthorID == "" || s.v.AuthorID == a.me.ID || isLocalVideo(s.v) ||
		now.Sub(st.since) < authorLiveDwell || now.Before(st.next) {
		return
	}
	if _, known := a.authorLiveNow(s.v); known {
		return
	}
	st.next = now.Add(authorLiveGap)
	c, id := a.c, s.v.AuthorID
	go func() {
		u, err := c.Profile(id)
		a.post(func() {
			if err != nil {
				a.authorLive.next = a.clockNow().Add(authorLiveBackoff)
				return
			}
			a.noteAuthorLive(u)
		})
	}()
}

// enterAuthorLive opens the room the author of s is live in. One off the air
// by now only says so, and the video stays.
func (a *app) enterAuthorLive(s *slot) {
	if a.c == nil || a.authorLive.entering {
		return
	}
	a.authorLive.entering = true
	c, v, nav := a.c, s.v, a.lastNav
	go func() {
		u, err := c.Profile(v.AuthorID)
		a.post(func() {
			a.authorLive.entering = false
			if err == nil {
				a.noteAuthorLive(u)
				if !u.OnAir && v.AuthorRoom != "" {
					if a.authorLive.over == nil {
						a.authorLive.over = map[string]bool{}
					}
					a.authorLive.over[v.AuthorRoom] = true
				}
			}
			if a.shownVideo() != s || a.lastNav != nav {
				return // gone on to something else meanwhile
			}
			switch {
			case err != nil || u.OnAir && u.Live == nil:
				a.toast = "没能进入直播间，请稍后重试"
			case !u.OnAir:
				a.toast = "主播已下播"
			default:
				a.openAccountLive(*u.Live)
			}
		})
	}()
}

// liveRipples draws the rings that spread from a live author's avatar, size
// wide, which a frame painted into the picture itself never does. Like
// playingBars they repaint alone, only while on screen, and stand still while
// the video is paused.
func (a *app) liveRipples(c *ui.Context, size float32) {
	const reach, period = 8, 1800 // how far out in DIP, in how many ms
	moving := !a.paused
	ui.Box(c.Key("live-ripples")).Absolute().Top(-reach).Left(-reach).Size(size+2*reach, size+2*reach).PassThrough().Draw(func(p *ui.Painter, r ui.Rect) {
		if !moving || p.Preferences().ReduceMotion {
			return
		}
		for i := range 2 {
			t := float32((p.Now().UnixMilli()+int64(i)*period/2)%period) / period
			in := reach * (1 - t)
			ring := ui.Rect{X: r.X + in, Y: r.Y + in, W: r.W - 2*in, H: r.H - 2*in}
			p.Stroke(ring, vid.accent.Alpha(0.9*float32(math.Pow(float64(1-t), 1.5))), ring.W/2, 2)
		}
		p.AnimationFrameRate(playingBarsFPS)
	})
}

// liveTag is the 直播 tag atop a live author's avatar, size wide.
func (a *app) liveTag(c *ui.Context, size float32) {
	const h = 16
	ui.Row(c.Key("live-tag")).Absolute().Top(-h / 2).Left(-6).Width(size + 12).Justify(ui.Center).PassThrough().Children(func() {
		ui.Row(c).Height(h).PaddingX(5).Gap(3).Radius(h/2).AlignItems(ui.Center).Background(vid.accent).Border(1, white).Children(func() {
			a.beatingBars(c, "live-tag-bars", 8, 8, 2)
			ui.Text(c, tl("直播")).FontSize(9.5).FontWeight(boldWeight(700)).TextColor(white).SingleLine()
		})
	})
}
