package app

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
)

const locateBaseSec = int64(1790000000)

// authorOfSixty is Douyin with 作者's works v00, the newest, to v59, a day
// apart, and an old one pinned atop them.
func authorOfSixty() ([]timelinePost, http.HandlerFunc) {
	chrono := make([]timelinePost, 60)
	for i := range chrono {
		chrono[i] = timelinePost{id: fmt.Sprintf("v%02d", i), sec: locateBaseSec - int64(i)*86400}
	}
	return chrono, serveAuthorTimeline([]timelinePost{{id: "pin", sec: locateBaseSec - 500*86400, pinned: true}}, chrono)
}

func work(id string, sec int64) dy.Video {
	return dy.Video{ID: id, Desc: "正在看" + id, AuthorID: "au", Author: "作者", Created: time.Unix(sec, 0)}
}

// authorPageFrom opens the author's page by the press on their name over v
// playing, and has it load.
func authorPageFrom(t *testing.T, h http.HandlerFunc, v dy.Video) (*app, *ui.Tester, *page, func() []string) {
	t.Helper()
	c, asked := fakeDouyin(t, h)
	rec := stub("推荐", 3)
	rec.idx, rec.list[1].v = 1, v
	ready(t, rec.list[1])
	a := withRoots(&app{c: c, pages: []*page{rec}, posted: make(chan func(), 128)})
	tt := newTester(a)
	tt.Move(500, 300)
	tt.Advance(300 * time.Millisecond)
	click(t, tt, "@作者")
	p := a.cur()
	if p == rec {
		t.Fatal("the author's page did not open")
	}
	drain(t, a, func() bool { return p.user != nil && !p.fetching })
	settleWorks(t, a, tt, p)
	return a, tt, p, func() (cursors []string) {
		for _, u := range asked() {
			if strings.Contains(u.Path, "/aweme/post/") {
				cursors = append(cursors, u.Query().Get("max_cursor"))
			}
		}
		return cursors
	}
}

// settleWorks frames until p's grid asks for nothing more.
func settleWorks(t *testing.T, a *app, tt *ui.Tester, p *page) {
	t.Helper()
	for range 6 {
		tt.Frame()
		drain(t, a, func() bool { return !p.fetching && (p.worksFeed == nil || !p.worksFeed.prevBusy) })
		tt.Advance(50 * time.Millisecond)
	}
	tt.Frame()
}

func workIDs(p *page) (ids []string) {
	for _, s := range p.list {
		ids = append(ids, s.v.ID)
	}
	return ids
}

// An author's page opened from their video shows it marked in the grid's
// middle, newer works above and older below, on to both ends; back, the video
// is where it was (#1390).
func TestAuthorPageStartsAtTheVideo(t *testing.T) {
	t.Parallel()
	chrono, h := authorOfSixty()
	a, tt, p, _ := authorPageFrom(t, h, work("v40", chrono[40].sec))

	mark, ok := tt.Find("刚刚看过")
	cell, _ := tt.Find("作品v40")
	if !ok || mark.Y < 200 || mark.Y > 650 || mark.X < cell.X || mark.X > cell.X+cell.W || mark.Y < cell.Y || mark.Y > cell.Y+cell.H {
		t.Fatalf("v40, at %v, marked %v at %v; the page lists %v", cell, ok, mark, workIDs(p))
	}
	if !tt.HasText("作品v39") || !tt.HasText("作品v41") {
		t.Fatalf("the works beside v40 do not show: %q", tt.Texts())
	}

	f := p.worksFeed
	for n, prev := range []int{1, 4, 6} { // newer works come above without moving what is in view, a whole row or not
		f.prevBusy = true
		var newer []dy.Video
		for i := range prev {
			newer = append(newer, work(fmt.Sprintf("x%d%d", n, i), locateBaseSec))
		}
		a.prependWorks(f, newer)
		tt.Frame()
		tt.Frame()
		if now, _ := tt.Find("刚刚看过"); now != mark {
			t.Fatalf("%d newer works moved v40 from %v to %v", prev, mark, now)
		}
	}
	p.list = slices.DeleteFunc(p.list, func(s *slot) bool { return s.v.ID[0] == 'x' })
	f.prevBusy = false

	for step := 0; step < 80 && f.canLoadNewer(); step++ {
		tt.Wheel(600, 500, 0, -300)
		settleWorks(t, a, tt, p)
	}
	for range 80 {
		if p.done {
			break
		}
		tt.Wheel(600, 500, 0, 400)
		settleWorks(t, a, tt, p)
	}
	want := []string{"pin"}
	for _, w := range chrono {
		want = append(want, w.id)
	}
	if got := workIDs(p); !slices.Equal(got, want) {
		t.Fatalf("both ways, the page lists %v", got)
	}

	a.back()
	if q := a.cur(); q.idx != 1 || a.shownVideo().v.ID != "v40" || a.shownVideo().vp == nil {
		t.Fatalf("back on video %d", q.idx)
	}
}

// 回到最新作品, and 最热, whose order is of the newest works, leave the works
// around the video for the newest.
func TestAuthorPageBackToNewest(t *testing.T) {
	t.Parallel()
	for _, press := range []string{"↑ 回到最新作品", "最热"} {
		chrono, h := authorOfSixty()
		a, tt, p, _ := authorPageFrom(t, h, work("v40", chrono[40].sec))
		if p.workAt("v00") >= 0 {
			t.Fatalf("%s: the newest work is there already", press)
		}
		click(t, tt, press)
		settleWorks(t, a, tt, p)
		if ids := workIDs(p); len(ids) < 19 || !slices.Contains(ids, "pin") || !slices.Contains(ids, "v00") || slices.Contains(ids, "v40") && press != "最热" {
			t.Fatalf("%s: the page lists %v", press, ids)
		}
		if !tt.HasText("作品v00") || tt.HasText("↑ 回到最新作品") {
			t.Fatalf("%s: shows %q", press, tt.Texts())
		}
	}
}

// With no place among the works to go to, the page begins at the newest, each
// page asked for once: a pinned video is marked there, one Douyin no longer
// lists is not, and a jump that fails leaves the usual list.
func TestAuthorPageFallsBackToNewest(t *testing.T) {
	t.Parallel()
	chrono, h := authorOfSixty()
	failFirst := func(w http.ResponseWriter, r *http.Request) {
		if c := r.URL.Query().Get("max_cursor"); strings.Contains(r.URL.Path, "/aweme/post/") && c != "0" && c != fmt.Sprint(chrono[17].sec*1000) {
			fmt.Fprint(w, `{"status_code":8,"status_msg":"稍后再试"}`)
			return
		}
		h(w, r)
	}
	for _, tc := range []struct {
		name   string
		v      dy.Video
		h      http.HandlerFunc
		marked bool
	}{
		{"pinned", work("pin", locateBaseSec-500*86400), h, true},
		{"deleted", work("gone", chrono[30].sec+3600), h, false},
		{"no time", dy.Video{ID: "v40", AuthorID: "au", Author: "作者"}, h, false},
		{"failing", work("v40", chrono[40].sec), failFirst, false},
	} {
		_, tt, p, asked := authorPageFrom(t, tc.h, tc.v)
		if ids := workIDs(p); len(ids) < 19 || ids[0] != "pin" || ids[1] != "v00" || p.worksAbove() {
			t.Fatalf("%s: the page lists %v", tc.name, ids)
		}
		if tt.HasText("刚刚看过") != tc.marked {
			t.Fatalf("%s: marked %v", tc.name, !tc.marked)
		}
		got := asked()
		slices.Sort(got)
		if len(got) > 3 || len(slices.Compact(slices.Clone(got))) != len(got) {
			t.Fatalf("%s: asked for the works from %v", tc.name, got)
		}
	}
}

// A card's author, a search's or a list's, opens their page at the newest.
func TestAuthorPageFromACardStartsNewest(t *testing.T) {
	t.Parallel()
	chrono, h := authorOfSixty()
	c, _ := fakeDouyin(t, h)
	found := &page{title: "搜索：猫", grid: true, done: true, list: []*slot{{v: work("v40", chrono[40].sec)}}}
	a := withRoots(&app{c: c, pages: []*page{stub("推荐", 1), found}, posted: make(chan func(), 64)})
	tt := newTester(a)
	tt.Frame()
	click(t, tt, "@作者")
	p := a.cur()
	drain(t, a, func() bool { return p.user != nil && !p.fetching })
	settleWorks(t, a, tt, p)
	if ids := workIDs(p); p == found || len(ids) < 2 || ids[0] != "pin" || ids[1] != "v00" || p.worksAbove() || tt.HasText("刚刚看过") {
		t.Fatalf("the page lists %v", ids)
	}
}
