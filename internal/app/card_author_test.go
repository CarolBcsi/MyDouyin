package app

import (
	"testing"

	"douyin/internal/dy"
)

func TestCardAuthorOpensAuthorNotVideo(t *testing.T) {
	t.Parallel()
	for _, label := range []string{"搜索", "精选"} {
		t.Run(label, func(t *testing.T) {
			a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
			p := stub(label, 2)
			p.grid = true
			if label == "精选" {
				a.picks = p
			}
			a.open(p)
			p.list[0].v = dy.Video{ID: "v1", Desc: "第一个", Author: "作者甲", AuthorID: "u1"}
			p.list[1].v = dy.Video{ID: "v2", Desc: "第二个"}
			var opened []string
			a.openAuthorFn = func(_ *page, name, id string) { opened = append(opened, name+" "+id) }
			tt := newTester(a)
			if err := tt.Click("@作者甲"); err != nil {
				t.Fatal(err)
			}
			if len(opened) != 1 || opened[0] != "作者甲 u1" || p.playing {
				t.Fatalf("author presses = %q, playing = %v", opened, p.playing)
			}

			cover, ok := tt.Find("第一个")
			if !ok {
				t.Fatal("missing card")
			}
			tt.ClickAt(cover.X+cover.W/2, cover.Y+cover.H/4)
			if !p.playing || p.idx != 0 || len(opened) != 1 {
				t.Fatalf("cover press: playing = %v, idx = %d, author presses = %q", p.playing, p.idx, opened)
			}
			a.back()
			tt.Frame()
			if err := tt.Click("第一个"); err != nil {
				t.Fatal(err)
			}
			if !p.playing || len(opened) != 1 {
				t.Fatalf("title press: playing = %v, author presses = %q", p.playing, opened)
			}

			a.back()
			p.list[0].v.AuthorID = ""
			tt.Frame()
			name, ok := tt.Find("@作者甲")
			if !ok {
				t.Fatal("missing byline for an author without an ID")
			}
			tt.ClickAt(name.X+name.W/2, name.Y+name.H/2)
			if !p.playing || p.idx != 0 || len(opened) != 1 {
				t.Fatalf("unlinked author press: playing = %v, idx = %d, author presses = %q", p.playing, p.idx, opened)
			}

			a.back()
			p.list[0].v.Author = ""
			tt.Frame()
			if tt.HasText("@") {
				t.Fatalf("missing authors have a placeholder link: %q", tt.Texts())
			}
		})
	}
}
