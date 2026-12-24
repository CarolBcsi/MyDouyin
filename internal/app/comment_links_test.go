package app

import (
	"slices"
	"strings"
	"testing"

	"douyin/internal/dy"
	"github.com/egoist/mygo/ui"
)

func TestPinBadgeOnlyOnWorks(t *testing.T) {
	t.Parallel()
	p := stub("@作者", 3)
	p.grid, p.authorID = true, "author"
	p.list[0].v.Pinned, p.list[1].v.Pinned = true, true
	tt := newTester(withRoots(&app{pages: []*page{p}}))
	countBadges := func() int {
		return len(slices.DeleteFunc(tt.Texts(), func(s string) bool { return s != "置顶" }))
	}
	if got := countBadges(); got != 2 {
		t.Fatalf("works grid: %d pin badges, want 2", got)
	}
	p.authorID = "" // the same videos in a search or a feed
	tt.Frame()
	if got := countBadges(); got != 0 {
		t.Fatalf("other grid: %d pin badges, want 0", got)
	}
}

func TestCommentInlineLinkClickAndGroupEscape(t *testing.T) {
	t.Parallel()
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	var opened []string
	a.openExternalURL = func(u string) error { opened = append(opened, u); return nil }
	const target = "https://example.org/comment"
	const text = "看看这个链接，后面还有正文"
	start := strings.Index(text, "链接")
	a.sheet = &sheet{done: true, items: []dy.Comment{{Author: "甲", Text: text, Links: []dy.CommentLink{
		{Start: start, End: start + len("链接"), Kind: dy.CommentURL, Target: target},
	}}}}
	tt := newTester(a)
	if err := tt.Click("链接"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(opened, []string{target}) {
		t.Fatalf("opened %v", opened)
	}
	if !tt.HasText("，后面还有正文") {
		t.Fatalf("after the link: %q", tt.Texts())
	}

	a.group = groupPreview{open: true, data: &groupDetails{group: dy.CommentGroup{Name: "车友群", Members: 12}}}
	a.group.data.group.Owner.Name, a.group.data.group.Owner.SecUID = "小王", "owner-id"
	tt.Frame()
	if !tt.HasText("群主 · 小王") || !tt.HasText("车友群 · 12 人") {
		t.Fatalf("group preview: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	if a.group.open || a.sheet == nil {
		t.Fatal("Escape should close the invite, leaving comments open")
	}
}

func TestCommentAuthorAvatarAndNameOpenProfile(t *testing.T) {
	t.Parallel()
	var a *app
	a = withRoots(&app{
		pages: []*page{stub("推荐", 1)},
		openAuthorFn: func(_ *page, name, id string) {
			a.open(&page{title: "@" + name, authorID: id, grid: true, done: true})
		},
	})
	sh := &sheet{
		done: true,
		items: []dy.Comment{{
			ID:       "c1",
			Author:   "评论甲",
			AuthorID: "sec-jia",
			Text:     "你好",
			Replies:  1,
		}},
		threads: map[string]*thread{
			"c1": {
				open: true,
				done: true,
				items: []dy.Comment{{
					ID:        "r1",
					Author:    "回复乙",
					AuthorID:  "sec-yi",
					ReplyTo:   "被回复丙",
					ReplyToID: "sec-bing",
					Text:      "回你",
				}},
			},
		},
	}
	a.sheet = sh
	tt := newTester(a)

	if err := tt.Click("评论甲"); err != nil {
		t.Fatalf("click comment author name: %v", err)
	}
	if cur := a.cur(); cur.authorID != "sec-jia" || cur.title != "@评论甲" || a.sheet != nil {
		t.Fatalf("author page not opened from name: cur=%+v sheet=%v", cur, a.sheet != nil)
	}

	// Return and click avatar of a reply.
	a.back()
	a.sheet = sh
	tt.Frame()
	if err := tt.Click("查看 回复乙 主页"); err != nil {
		t.Fatalf("click reply avatar: %v", err)
	}
	if cur := a.cur(); cur.authorID != "sec-yi" || cur.title != "@回复乙" {
		t.Fatalf("author page not opened from reply avatar: cur=%+v", cur)
	}

	// Return and click ReplyTo target name.
	a.back()
	a.sheet = sh
	tt.Frame()
	if err := tt.Click("被回复丙"); err != nil {
		t.Fatalf("click reply-to name: %v", err)
	}
	if cur := a.cur(); cur.authorID != "sec-bing" || cur.title != "@被回复丙" {
		t.Fatalf("author page not opened from reply-to name: cur=%+v", cur)
	}
}

// Douyin links in comments open in the app: a user's page as their videos,
// a video or note as itself; a link elsewhere is left to the browser.
func TestDouyinLinksOpenInApp(t *testing.T) {
	t.Parallel()
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	var authors []string
	a.openAuthorFn = func(_ *page, _ string, id string) { authors = append(authors, id) }
	if !a.openDouyinLink("https://www.douyin.com/user/MS4wLjABAAAAx-y_z.1?from_tab_name=main") || len(authors) != 1 || authors[0] != "MS4wLjABAAAAx-y_z.1" {
		t.Fatalf("user link opened %v", authors)
	}
	for _, u := range []string{
		"https://www.douyin.com/video/7441234567890123456",
		"https://www.iesdouyin.com/share/video/7441234567890123456/?region=CN",
		"https://www.douyin.com/discover?modal_id=7441234567890123456",
		"https://www.douyin.com/note/7441234567890123456",
	} {
		if !a.openDouyinLink(u) {
			t.Errorf("%s not taken as a video", u)
		}
	}
	for _, u := range []string{"https://example.org/video/7441234567890123456", "https://www.douyin.com/hot"} {
		if a.openDouyinLink(u) {
			t.Errorf("%s taken in the app", u)
		}
	}
}

// #215: a comment's text selects by dragging and copies with ⌘C, and its
// menu copies a comment with a link in it whole; the link still opens.
func TestCommentTextCopies(t *testing.T) {
	t.Parallel()
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	var opened []string
	a.openExternalURL = func(u string) error { opened = append(opened, u); return nil }
	const linked = "看看这个链接，后面还有正文"
	start := strings.Index(linked, "链接")
	a.sheet = &sheet{done: true, items: []dy.Comment{
		{ID: "1", Author: "甲", Text: "这条评论可以复制"},
		{ID: "2", Author: "乙", Text: linked, Links: []dy.CommentLink{{Start: start, End: start + len("链接"), Kind: dy.CommentURL, Target: "https://example.org/c"}}},
	}}
	tt := newTester(a)
	r, ok := tt.Find("这条评论可以复制")
	if !ok {
		t.Fatalf("no comment: %q", tt.Texts())
	}
	tt.Press(r.X+1, r.Y+r.H/2)
	tt.Move(r.X+r.W-1, r.Y+r.H/2)
	tt.Release(r.X+r.W-1, r.Y+r.H/2)
	tt.Key(ui.Cmd, ui.KeyC)
	if got := tt.Clipboard(); got != "这条评论可以复制" {
		t.Fatalf("dragged over the comment and pressed ⌘C: copied %q", got)
	}

	for _, item := range []string{"Select All", "Copy"} {
		if err := tt.RightClick(linked); err != nil {
			t.Fatal(err)
		}
		if err := tt.ChooseMenuItem(item); err != nil {
			t.Fatalf("%s: %v; menu %q", item, err, tt.Menu())
		}
	}
	if got := tt.Clipboard(); got != linked {
		t.Fatalf("Select All, Copy on the linked comment: copied %q", got)
	}
	if err := tt.Click("链接"); err != nil || len(opened) != 1 {
		t.Fatalf("the link in a selectable comment: %v, opened %q", err, opened)
	}
}
