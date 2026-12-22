package app

import (
	"testing"

	"douyin/internal/dy"
)

// The user's remark for an account they follow shows after its name on the
// video, its page and 关注, as Douyin's web page shows it, while a press still
// opens the account by its own name. Without one the name shows alone (#1350).
func TestAuthorRemark1350(t *testing.T) {
	p := stub("推荐", 1)
	p.list[0].v.Author, p.list[0].v.AuthorID = "郭庆梓律师", "sec-a"
	a := withRoots(&app{pages: []*page{p}, signedIn: true, me: dy.User{ID: "me"}})
	var opened string
	a.openAuthorFn = func(_ *page, name, id string) { opened = name + " " + id }
	a.follows = []dy.User{{ID: "sec-b", Name: "乙"}, {ID: "sec-a", Name: "郭庆梓律师"}}
	tt := newTester(a)
	tt.Frame()
	if !tt.HasText("@郭庆梓律师") {
		t.Fatalf("without a remark: %q", tt.Texts())
	}

	a.follows[1].Remark = "朋友"
	tt.Frame()
	if !tt.HasText("@郭庆梓律师（朋友）") {
		t.Fatalf("video: %q", tt.Texts())
	}
	click(t, tt, "@郭庆梓律师（朋友）")
	if opened != "郭庆梓律师 sec-a" {
		t.Fatalf("opened %q", opened)
	}

	a.relations = relationDialog{open: true, lists: [...]*relationList{relFollowing: {users: a.follows, done: true}, relFollowers: {done: true}}}
	tt.Frame()
	if !tt.HasText("郭庆梓律师（朋友）") || !tt.HasText("乙") {
		t.Fatalf("关注 list: %q", tt.Texts())
	}
	a.relations.open = false
	a.pages = []*page{{title: "@郭庆梓律师", authorID: "sec-a", grid: true, done: true, user: &a.follows[1]}}
	tt.Frame()
	if !tt.HasText("郭庆梓律师（朋友）") {
		t.Fatalf("author's page: %q", tt.Texts())
	}

	// The remark is the user's own words: the English interface leaves it be.
	uiEnglish.Store(true)
	defer uiEnglish.Store(false)
	a.pages = []*page{p}
	tt.Frame()
	if !tt.HasText("@郭庆梓律师（朋友）") {
		t.Fatalf("English: %q", tt.Texts())
	}
}
