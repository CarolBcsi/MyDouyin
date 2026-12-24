package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"douyin/internal/dy"
	"github.com/egoist/mygo/ui"
)

// A caption's #话题 is Douyin's yellow and a shade lighter under the pointer;
// an @某人 keeps the caption's own white.
func TestCaptionLinkInk(t *testing.T) {
	t.Parallel()
	caption := ui.RGBA(255, 255, 255, 0.88)
	tag := descLinkInk('#', caption, false)
	if tag.R != 0xf1 || tag.G != 0xc9 || tag.B != 0x41 || tag.A != 0xff {
		t.Fatalf("hashtag ink = %+v, want #f1c941", tag)
	}
	hover := descLinkInk('#', caption, true)
	if hover.R <= tag.R || hover.G <= tag.G || hover.B <= tag.B {
		t.Fatalf("hover ink %+v is not lighter than %+v", hover, tag)
	}
	if at := descLinkInk('@', caption, false); at != caption {
		t.Fatalf("mention ink = %+v, want the caption's %+v", at, caption)
	}
	if at := descLinkInk('@', caption, true); at.R != 255 || at.G != 255 || at.B != 255 || at.A != 255 {
		t.Fatalf("hovered mention ink = %+v, want white", at)
	}
}

// A caption's #话题 and @某人 are found whole, with the Chinese punctuation
// after them left out of the name.
func TestSplitDescLinks(t *testing.T) {
	t.Parallel()
	text := "看 #风景#旅行@某人，还有 @甲　@乙#末。邮件 x@example.com 网站 https://example.com/#锚点"
	got := splitDescLinks(text)
	want := []string{"#风景", "#旅行", "@某人", "@甲", "@乙", "#末", "https://example.com/#"}
	if len(got) != len(want) {
		t.Fatalf("links = %+v", got)
	}
	for i, w := range want {
		if text[got[i].start:got[i].end] != w {
			t.Fatalf("link %d = %+v, want %q", i, got[i], w)
		}
	}
	for _, text := range []string{"", "没有标签也没有提到谁", "# @"} {
		if links := splitDescLinks(text); len(links) != 0 {
			t.Fatalf("%q found links: %+v", text, links)
		}
	}
}

// An @某人 in a caption is a press that opens that author: the video's own
// author needs no lookup.
func TestCaptionMentionOpensAuthor(t *testing.T) {
	t.Parallel()
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	p := a.cur()
	p.list[0].v = dy.Video{ID: "v", Author: "甲", AuthorID: "u1", Desc: "看 @甲 与 #风景"}
	var opened []string
	a.openAuthorFn = func(_ *page, name, id string) { opened = append(opened, name+" "+id) }
	tt := newTester(a)
	tt.Frame()
	if !tt.HasText("@甲") || !tt.HasText("#风景") {
		t.Fatalf("caption links not drawn: %q", tt.Texts())
	}
	if err := tt.Click("@甲"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(opened) != 1 || opened[0] != "甲 u1" {
		t.Fatalf("mention presses = %q", opened)
	}
	if p.playing {
		t.Fatal("the feed played under the mention")
	}
}

// An @name Douyin names in the caption opens by the sec_uid it gave, not by
// searching the nickname, which two people may share.
func TestCaptionMentionOpensNamedUser(t *testing.T) {
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	p := a.cur()
	p.list[0].v = dy.Video{ID: "v", Author: "乙 · 名", AuthorID: "u1", Desc: "看 @乙 · 名#中间@乙 · 名", Mentions: []dy.Mention{
		{Start: len("看 "), End: len("看 @乙 · 名"), SecUID: "s2"},
		{Start: len("看 @乙 · 名#中间"), End: len("看 @乙 · 名#中间@乙 · 名"), SecUID: "s3"},
	}}
	var opened []string
	a.openAuthorFn = func(_ *page, name, id string) { opened = append(opened, name+" "+id) }
	tt := ui.NewTester(func(c *ui.Context) {
		a.descText(c, p, p.list[0], p.list[0].v.Desc, 14, white, white, nil)
	}, 480, 100)
	if err := tt.Click("@乙 · 名"); err != nil {
		t.Fatal(err)
	}
	gap, ok := tt.Find("#中间")
	if !ok {
		t.Fatalf("missing text between mentions: %q", tt.Texts())
	}
	tt.ClickAt(gap.X+gap.W+8, gap.Y+gap.H/2)
	if len(opened) != 2 || opened[0] != "乙 · 名 s2" || opened[1] != "乙 · 名 s3" {
		t.Fatalf("mention presses = %q", opened)
	}
}

func TestSignatureMentionDropsLookupAfterBack(t *testing.T) {
	t.Parallel()
	a := withRoots(&app{pages: []*page{stub("首页", 1), stub("作者", 1)}, posted: make(chan func(), 1)})
	p := a.cur()
	lookup := make(chan struct{})
	a.openAuthorFn = func(_ *page, name, id string) { t.Fatalf("opened stale mention %q %s", name, id) }
	a.searchMention(p, "乙", func(string) (dy.User, error) {
		<-lookup
		return dy.User{ID: "s2", Name: "乙"}, nil
	})
	a.back()
	close(lookup)
	select {
	case apply := <-a.posted:
		apply()
	case <-time.After(2 * time.Second):
		t.Fatal("mention lookup did not finish")
	}
	if len(a.pages) != 1 {
		t.Fatalf("returned to %d pages", len(a.pages))
	}
}

// #424: short captions show no 展开 toggle, while long captions show 展开,
// unfold into a scrollable box where wheel scrolling reads the text instead of
// skipping to the next video, keep #话题/@某人 on later lines clickable, stay
// pinned over idle playback, and fold back on 收起 or video step.
func TestDouyinLongCaptionExpandScrollAndCollapse(t *testing.T) {
	t.Parallel()
	a := withRoots(&app{pages: []*page{stub("推荐", 2)}})
	p := a.cur()
	p.playing = true
	p.list[0].v = dy.Video{ID: "short-v", Author: "甲", AuthorID: "u1", Desc: "简短的一句话作品简介"}
	p.list[1].v = dy.Video{ID: "next-v", Author: "乙", AuthorID: "u2", Desc: "下一条视频"}

	tt := newTester(a)
	tt.Frame()
	tt.Frame()
	if tt.HasText("展开") || tt.HasText("收起") {
		t.Fatalf("short caption should not show 展开/收起: %q", tt.Texts())
	}

	var b strings.Builder
	for i := range 24 {
		fmt.Fprintf(&b, "第 %d 行详细教程步骤说明，记录完整配料与时间节点。\n", i+1)
	}
	b.WriteString("最后感谢 @尾部作者 分享 #长简介测试")
	longDesc := b.String()
	mentionStart := strings.Index(longDesc, "@尾部作者")
	p.list[0].v = dy.Video{
		ID:       "long-v",
		Author:   "甲",
		AuthorID: "u1",
		Desc:     longDesc,
		Mentions: []dy.Mention{{Start: mentionStart, End: mentionStart + len("@尾部作者"), SecUID: "sec-tail"}},
	}

	tt.Frame()
	tt.Frame()
	if !tt.HasText("展开") {
		t.Fatalf("truncated long caption did not show 展开: %q", tt.Texts())
	}

	if err := tt.Click("展开"); err != nil {
		t.Fatalf("click 展开: %v", err)
	}
	tt.Frame()
	s := p.list[0]
	if !s.descOpen || !tt.HasText("收起") {
		t.Fatalf("caption did not unfold: descOpen=%v texts=%q", s.descOpen, tt.Texts())
	}
	if s.descScroll.MaxY <= 0 {
		t.Fatalf("expected unfolded long caption to bound height and scroll, got MaxY=%v", s.descScroll.MaxY)
	}

	// Wheel scrolling over the unfolded caption box scrolls the caption text
	// instead of stepping p.idx to the next video.
	collapseBtn, ok := tt.Find("收起")
	if !ok {
		t.Fatalf("missing 收起 button: %q", tt.Texts())
	}
	tt.Scroll(collapseBtn.X+20, collapseBtn.Y-40, 0, 180)
	tt.Frame()
	if p.idx != 0 {
		t.Fatalf("wheel over unfolded caption jumped to video %d, want 0", p.idx)
	}
	if s.descScroll.Y <= 0 {
		t.Fatalf("wheel over unfolded caption did not advance scroll offset: Y=%v MaxY=%v", s.descScroll.Y, s.descScroll.MaxY)
	}

	// Scroll to the bottom of the caption and click the @mention hidden on the last line.
	s.descScroll.Y = s.descScroll.MaxY
	tt.Frame()
	var opened []string
	a.openAuthorFn = func(_ *page, name, id string) { opened = append(opened, name+" "+id) }
	if err := tt.Click("@尾部作者"); err != nil {
		t.Fatalf("click tail mention in unfolded caption: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if len(opened) != 1 || opened[0] != "尾部作者 sec-tail" {
		t.Fatalf("expected tail mention to open sec-tail, got %q", opened)
	}

	// Clicking 收起 folds back to 2 lines.
	if err := tt.Click("收起"); err != nil {
		t.Fatalf("click 收起: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if s.descOpen || !tt.HasText("展开") {
		t.Fatalf("expected 收起 to fold caption back to 2 lines; descOpen=%v texts=%q", s.descOpen, tt.Texts())
	}

	// Unfold again, then scroll on the upper video stage outside the caption box:
	// feed steps to the next video and resets the previous slot's descOpen.
	if err := tt.Click("展开"); err != nil {
		t.Fatalf("re-click 展开: %v", err)
	}
	tt.Frame()
	a.lastNav = time.Time{}
	tt.Scroll(240, 80, 0, 160)
	tt.Frame()
	if p.idx != 1 {
		t.Fatalf("wheel on upper video stage did not step to next video: idx=%d", p.idx)
	}
	if s.descOpen {
		t.Fatal("stepping to next video did not fold previous slot's descOpen")
	}
}
