package app

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
)

// An opened 楼中楼 pages by 加载更多回复 alone unless 楼中楼回复自动加载 is
// on: scrolling to its end loads nothing by itself (#1164).
func TestBiliReplyThreadAutoLoadSwitch1164(t *testing.T) {
	var calls int
	svc := &stubBiliService{repliesFn: func(_ context.Context, _, _ int64, page int) (bili.CommentPage, error) {
		calls++
		return bili.CommentPage{Items: []bili.Comment{{RPID: int64(100 + page), Content: fmt.Sprint("回复第", page, "页")}}, HasMore: true}, nil
	}}
	b := &biliApp{svc: svc}
	a := &app{bili: b, posted: make(chan func(), 8)}
	f := newBiliCommentFeed(1)
	f.loaded = true
	f.items = []bili.Comment{{RPID: 1, Author: "观众", Content: "一级评论", ReplyCount: 200}}
	th := &biliReplyThread{open: true, loaded: true, hasMore: true, page: 2, items: []bili.Comment{{RPID: 2, Content: "第一条回复"}}}
	f.threads[1] = th
	panel := biliCommentPanel{biliCommentComposer: &biliCommentComposer{}, comments: f}
	tt := ui.NewTester(func(c *ui.Context) { a.biliCommentsDrawerBody(c, b, panel) }, 420, 900)

	for range 3 {
		tt.Advance(time.Second)
	}
	if th.loading || calls != 0 {
		t.Fatalf("off by default, the thread loaded by itself: loading %v, %d pages", th.loading, calls)
	}
	if err := tt.Click("加载更多回复"); err != nil {
		t.Fatal(err)
	}
	drainPost(t, a)
	tt.Frame()
	if calls != 1 || len(th.items) != 2 {
		t.Fatalf("加载更多回复 loaded %d pages, %d replies", calls, len(th.items))
	}
	tt.Advance(time.Second)
	if th.loading {
		t.Fatal("a click on 加载更多回复 went on loading by itself")
	}

	a.settingsSave.biliReplyAutoLoad = true
	tt.Frame()
	tt.Advance(time.Second)
	if !th.loading {
		t.Fatal("on, the thread did not load at its end")
	}
	drainPost(t, a)
	if calls != 2 {
		t.Fatalf("on: %d pages in all", calls)
	}
}

func TestBiliReplyAutoLoadSettingPersists1164(t *testing.T) {
	t.Parallel()
	a, tt, _ := newBiliTestApp(t, &stubBiliService{})
	a.loadSettings(a.settingsFile)
	if a.settingsSave.biliReplyAutoLoad {
		t.Fatal("楼中楼回复自动加载 is on by default")
	}
	a.openModeSettings(modeBili)
	tt.Frame()
	clickScrolled(t, tt, "楼中楼回复自动加载开关")
	tt.Frame()
	flushTestSettings(t, a)
	next, _, _ := newBiliTestApp(t, &stubBiliService{})
	next.loadSettings(a.settingsFile)
	if !next.settingsSave.biliReplyAutoLoad || !next.current().BiliReplyAutoLoad {
		t.Fatal("楼中楼回复自动加载 did not persist")
	}
}
