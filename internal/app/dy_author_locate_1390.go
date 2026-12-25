package app

import (
	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
)

func init() {
	enText["刚刚看过"] = "Just watched"
}

// An author's page opened from a video of theirs starts where that video is,
// among the works before and after it, as TA的作品 does once 正在播放 is
// pressed: the same reads (worksAround), and a sheetFeed whose page it is for
// the newer works above (moreNewerWorks).

// locateWork has q, an author's page not open yet, load the works around v.
// Where Douyin has v on neither page asked for, being deleted, private or
// another's, q begins at the newest as ever.
func (a *app) locateWork(q *page, v dy.Video) {
	v.AuthorID = q.authorID // a 共创 is among the works of each who made it
	sh := &sheet{v: v}
	f := sh.feed(sheetTabAuthor)
	find := a.worksAround(sh, nil)
	q.cameFrom, q.worksFeed, q.fetching, f.busy = v.ID, f, true, true
	gen := q.gen
	go func() {
		w, err := find()
		a.post(func() {
			if gen != q.gen {
				return
			}
			q.fetching, f.busy = false, false
			if err != nil {
				q.worksFeed = nil // the grid asks for the newest, and says what is wrong
				return
			}
			f.land(w)
			f.page = q
			q.next, q.done, q.loadedAt = w.next, len(w.items) == 0, a.clockNow()
			for _, v := range w.items {
				if !a.skips(q, v) {
					q.list = append(q.list, &slot{v: v})
				}
			}
			q.worksGrid.show = v.ID
		})
	}()
}

// worksAbove reports whether p, an author's page opened from a video, has
// newer works than those it lists, or is still looking for the video.
func (p *page) worksAbove() bool {
	return p.worksFeed != nil && (p.worksFeed.busy || p.worksFeed.canLoadNewer())
}

// worksFromNewest loads p, an author's page, anew from the newest work.
func (a *app) worksFromNewest(p *page) {
	f := p.worksFeed
	f.gen++
	p.next = a.feedPager(&sheet{v: f.of}, sheetTabAuthor, 0)
	p.worksFeed, p.worksGrid = nil, worksGrid{}
	a.empty(p)
	a.fill()
}

// worksGrid is how an author's page keeps its rows as newer works come above
// them: whole, the first one short at its left by lead cells until the newest
// work is there, so that what is in view stays put.
type worksGrid struct {
	show  string // the work to bring to the middle as the grid is next laid out
	added int    // works come above since it was last laid out
	lead  int
	cols  int
}

// placeWorksGrid has the grid of p, cols to a row, stay on the works it
// showed, or go to the one to show, and asks for more newer ones while its
// top is in view.
func (a *app) placeWorksGrid(c *ui.Context, p *page, f *sheetFeed, cols int) {
	g := &p.worksGrid
	first, last := p.gridList.Visible()
	at := p.workAt(g.show)
	switch {
	case at >= 0:
		g.lead = 0
		p.gridList.ScrollTo(at/cols, ui.Center)
	case g.cols != cols: // the window or a panel beside the grid sized it anew
		if g.cols > 0 && last >= first {
			p.gridList.ScrollTo(max(0, first*g.cols-g.lead+g.added)/cols, ui.Start)
		}
		g.lead = 0
	case g.added > 0:
		g.lead = ((g.lead-g.added)%cols + cols) % cols
	case g.lead > 0 && !f.canLoadNewer(): // the newest is there: its row closes up, the list where it is
		g.lead = 0
		p.gridList.KeepOffset = true
	}
	g.cols, g.added = cols, 0
	if g.lead > 0 && !f.canLoadNewer() {
		c.AnimationFrame()
	}
	g.show = ""
	if f.prevWaitLayout {
		f.prevWaitLayout = false
		return
	}
	if last < first || first > 1 || !f.canLoadNewer() || f.prevBusy || f.prevMsg != "" {
		return
	}
	if f.justJumped { // the works above came too few to have the video in the middle
		f.recenterID = p.cameFrom
	}
	f.justJumped = false
	a.moreNewerWorks(f)
}

// workAt is where the work id is in p's list, or -1.
func (p *page) workAt(id string) int {
	if id != "" {
		for i, s := range p.list {
			if s.v.ID == id {
				return i
			}
		}
	}
	return -1
}

// worksAboveBar is beside the order of p's works while there are newer ones
// than it lists: the way to the newest, and why those above did not load.
func (a *app) worksAboveBar(c *ui.Context, p *page) {
	if !p.worksAbove() {
		return
	}
	f := p.worksFeed
	ui.Row(c.Key("works-above")).Padding(0, 0, 10, 0).Gap(10).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
		if ui.Button(c.Key("works-newest"), tl("↑ 回到最新作品")).Clicked() {
			a.worksFromNewest(p)
			return
		}
		if f.prevMsg == "" {
			return
		}
		ui.Text(c, tl(f.prevMsg)).FontSize(12).TextColor(pal.faint).SingleLine().Shrink(1).MinWidth(0)
		if ui.Button(c.Key("works-newer-retry"), tl("重试")).Clicked() {
			a.moreNewerWorks(f)
		}
	})
}

// cameFromMark is over the cover of the video an author's page was opened
// from, as 播放中 is in TA的作品.
func cameFromMark(c *ui.Context) {
	ui.Column(c.Key("came-from")).Absolute().Top(0).Left(0).Right(0).Bottom(0).Radius(10).PassThrough().
		Background(workPlayingShade).Border(2, pal.accent).Center().Children(func() {
		ui.Text(c, tl("刚刚看过")).FontSize(13).FontWeight(boldWeight(600)).TextColor(white).SingleLine()
	})
}
