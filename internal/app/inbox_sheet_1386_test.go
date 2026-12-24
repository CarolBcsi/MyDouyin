package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
)

// commentsUnderInbox is a video with its comments open: scrolled, a thread
// unfolded and a draft unsent. asked counts the pages of comments fetched.
func commentsUnderInbox(t *testing.T) (a *app, tt *ui.Tester, asked *int) {
	t.Helper()
	a, _ = dmTestApp(t)
	pollTestDMs(t, a, dy.Chat{ID: "chat", Peer: dy.User{Name: "小林"}, Msgs: []dy.Message{{Text: "在吗", Time: a.clockNow().Add(-time.Hour)}}})
	p := stub("推荐", 2)
	for i, s := range p.list {
		s.v.ID = fmt.Sprint("v", i)
		ready(t, s)
	}
	a.pages, a.feed = []*page{p}, p
	asked = new(int)
	sh := &sheet{v: p.list[0].v, total: 40, next: func() ([]dy.Comment, error) { *asked++; return nil, nil }}
	for i := range 40 {
		sh.items = append(sh.items, dy.Comment{ID: fmt.Sprint("c", i), Author: "甲", Text: fmt.Sprintf("第%d条评论", i)})
	}
	sh.items[12].Replies = 1
	sh.threads = map[string]*thread{"c12": {video: "v0", cid: "c12", open: true, done: true, items: []dy.Comment{{ID: "r", Author: "乙", Text: "展开的回复"}}}}
	sh.draft.buf.Set("没发出的草稿")
	p.list[0].comments = sh
	a.comments(p.list[0])
	tt = newTester(a)
	tt.Frame()
	sh.list.ScrollTo(12, ui.Start)
	tt.Frame()
	tt.Frame()
	if !tt.HasText("展开的回复") {
		t.Fatalf("comments not scrolled to the thread: %q", tt.Texts())
	}
	return a, tt, asked
}

// Closing the inbox or the notifications, however they are closed, goes back
// to the comments they were opened over, as those were left (#1386).
func TestInboxGivesCommentsBack(t *testing.T) {
	t.Parallel()
	esc := func(t *testing.T, tt *ui.Tester) { tt.Key(0, ui.KeyEscape) }
	press := func(label string) func(*testing.T, *ui.Tester) {
		return func(t *testing.T, tt *ui.Tester) { click(t, tt, label) }
	}
	for name, steps := range map[string][]func(*testing.T, *ui.Tester){
		"私信, 关闭私信":   {press("私信"), press("关闭私信")},
		"私信, 收起私信":   {press("私信"), press("收起私信")},
		"私信, Esc":    {press("私信"), esc},
		"通知, 关闭通知":   {press("通知"), press("关闭通知")},
		"通知, 收起通知":   {press("通知"), press("收起通知")},
		"私信, 通知, 私信": {press("私信"), press("通知"), press("私信"), press("关闭私信")},
	} {
		t.Run(name, func(t *testing.T) {
			a, tt, asked := commentsUnderInbox(t)
			sh, was := a.sheet, *asked
			before, _ := tt.Find("展开的回复")
			for i, step := range steps {
				step(t, tt)
				tt.Frame()
				if i < len(steps)-1 && tt.HasText("展开的回复") {
					t.Fatal("the comments show beside the inbox")
				}
			}
			after, ok := tt.Find("展开的回复")
			if !ok || a.sheet != sh || after != before {
				t.Fatalf("comments back %v at %v, want them at %v", a.sheet == sh, after, before)
			}
			if got := sh.draft.buf.String(); got != "没发出的草稿" || *asked != was {
				t.Fatalf("draft %q, fetched %d times more", got, *asked-was)
			}
		})
	}
}

// The tab beside the comments comes back too, and none does once another
// video plays, or where none was open.
func TestInboxGivesBackOnlyItsVideosPanel(t *testing.T) {
	t.Parallel()
	a, tt, _ := commentsUnderInbox(t)
	a.sheet.author = &sheetFeed{of: a.sheet.v, done: true, items: []dy.Video{{ID: "w", Desc: "作品"}}}
	a.sheet.tab = sheetTabAuthor
	click(t, tt, "私信")
	click(t, tt, "关闭私信")
	tt.Frame()
	if a.sheet == nil || a.sheet.tab != sheetTabAuthor {
		t.Fatalf("TA的作品 did not come back: %+v", a.sheet)
	}

	click(t, tt, "私信")
	a.lastNav = time.Time{}
	a.step(1)
	tt.Frame()
	if a.dms == nil {
		t.Fatal("the next video closed the inbox")
	}
	a.lastNav = time.Time{}
	a.step(-1)
	click(t, tt, "关闭私信")
	tt.Frame()
	if a.sheet != nil {
		t.Fatal("the comments came back after another video played")
	}

	click(t, tt, "私信")
	click(t, tt, "关闭私信")
	tt.Frame()
	if a.sheet != nil {
		t.Fatal("comments opened that were not open before")
	}
}

// Another tab closes the inbox, and the tab it was open in has its comments
// again; the tab gone to gets none of them.
func TestInboxGivesCommentsBackToItsTab(t *testing.T) {
	t.Parallel()
	a, _, _ := newTestBrowserApp()
	s := stub("", 1).list[0]
	s.v.ID, s.comments = "v", &sheet{done: true}
	ready(t, s)
	a.feed = &page{title: "推荐", done: true, list: []*slot{s}}
	a.pages = []*page{a.feed}
	a.setBrowserMode(true)
	first := a.browser.tabs[0]
	a.comments(s)
	a.openNotes()
	a.openModeBrowserTab(modeDouyin, false)
	if a.sheet != nil || a.notes != nil {
		t.Fatal("the new tab opened with the first one's panel")
	}
	a.activateBrowserTab(first.id)
	if a.sheet == nil || a.sheet != s.comments {
		t.Fatal("the first tab lost its comments")
	}
}
