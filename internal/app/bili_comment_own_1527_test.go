package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
)

// commentsApp1527 plays a video with 40 comments; the first has five replies,
// of which Bilibili previews two.
func commentsApp1527(t *testing.T, svc *stubBiliService) (*app, *ui.Tester, *biliPlayer) {
	t.Helper()
	svc.loggedIn, svc.account = true, bili.Account{MID: 42, Name: "我"}
	reply := func(i int) bili.Comment {
		return bili.Comment{RPID: int64(500 + i), Author: "路人", Content: fmt.Sprintf("第%d条回复", i)}
	}
	svc.commentsFn = func(context.Context, int64, string, int) (bili.CommentPage, error) {
		var items []bili.Comment
		for i := range 40 {
			items = append(items, bili.Comment{RPID: int64(100 + i), Author: "观众", Content: fmt.Sprintf("第%d条评论", i+1)})
		}
		items[0].ReplyCount, items[0].PreviewReplies = 5, []bili.Comment{reply(1), reply(2)}
		return bili.CommentPage{Items: items, Total: 45}, nil
	}
	svc.repliesFn = func(context.Context, int64, int64, int) (bili.CommentPage, error) {
		own := bili.Comment{RPID: 901, Author: "我", Content: "我的回复"} // Bilibili lists it by now
		return bili.CommentPage{Items: []bili.Comment{reply(1), reply(2), reply(3), reply(4), reply(5), own}, Total: 6}, nil
	}
	a, tt := newBiliPlayingApp(t, svc)
	bp := a.bili.player
	bp.drawerTab, bp.paused = biliDrawerTabComments, true
	tt.SetSize(1280, 800)
	tt.Frame()
	return a, tt, bp
}

func rpids1527(items []bili.Comment) []int64 {
	var ids []int64
	for _, cm := range items {
		ids = append(ids, cm.RPID)
	}
	return ids
}

// A comment just posted shows at the top at once, even from far down the
// list, can be liked by its own ID, and comes once when the list loads on.
func TestBiliOwnCommentShowsAtOnce1527(t *testing.T) {
	t.Parallel()
	var liked atomic.Int64
	svc := &stubBiliService{
		postCommentFn: func(_ context.Context, _, _, _ int64, msg string) (bili.Comment, error) {
			return bili.Comment{RPID: 900, Author: "我", Content: msg}, nil
		},
		likeCommentFn: func(_ context.Context, _, rpid int64, _ bool) error {
			liked.Store(rpid)
			return nil
		},
	}
	a, tt, bp := commentsApp1527(t, svc)
	f := bp.comments
	f.list.ScrollTo(30, ui.Start)
	tt.Frame()
	tt.Frame()
	if tt.HasText("第1条评论") {
		t.Fatal("not scrolled down")
	}
	f.items = append(f.items, bili.Comment{RPID: 900, Author: "我", Content: "刚发的评论"}) // a page that came first has it
	f.seen[900] = true
	bp.cmDraft = "刚发的评论"
	clickAll(t, tt, "发布")
	waitUntil(t, a, tt, "posted", func() bool { return !f.sending && bp.cmDraft == "" })
	tt.Frame()
	sort, _ := tt.Find("最热")
	own, ok := tt.Find("刚发的评论")
	if !ok || own.Y < sort.Y || own.Y > sort.Y+120 {
		t.Fatalf("the new comment is at %+v (%v), the list's head at %+v", own, ok, sort)
	}
	if ids := rpids1527(f.items); ids[0] != 900 || slices.Contains(ids[1:], 900) || f.total != 46 {
		t.Fatalf("comments %v, total %d", ids, f.total)
	}
	f.appendUnique([]bili.Comment{{RPID: 900}})
	if len(f.items) != 41 {
		t.Fatal("listed twice once loaded")
	}
	clickAll(t, tt, "点赞评论")
	waitUntil(t, a, tt, "liked", func() bool { return liked.Load() == 900 && f.items[0].Liked })
}

// A reply shows under what it answers with the thread's other replies, and
// is counted; a like in the thread shows on the reply pressed.
func TestBiliOwnReplyShowsInItsThread1527(t *testing.T) {
	t.Parallel()
	svc := &stubBiliService{
		postCommentFn: func(_ context.Context, _, root, parent int64, msg string) (bili.Comment, error) {
			if root != 100 || parent != 501 {
				return bili.Comment{}, fmt.Errorf("answers %d in %d", parent, root)
			}
			return bili.Comment{RPID: 901, Author: "我", Content: msg}, nil
		},
	}
	a, tt, bp := commentsApp1527(t, svc)
	f := bp.comments
	bp.cmReplyRoot, bp.cmReplyParent, bp.cmReplyToName = 100, 501, "路人"
	bp.cmDraft = "我的回复"
	tt.Frame()
	clickAll(t, tt, "发布")
	waitUntil(t, a, tt, "the whole thread", func() bool { th := f.threads[100]; return !f.sending && th != nil && th.loaded && !th.loading })
	tt.Frame()
	if ids := rpids1527(f.threads[100].items); !slices.Equal(ids, []int64{501, 901, 502, 503, 504, 505}) {
		t.Fatalf("thread %v", ids)
	}
	if f.items[0].ReplyCount != 6 || f.total != 46 || !tt.HasText("我的回复") || !tt.HasText("第5条回复") {
		t.Fatalf("replies %d, total %d, screen %q", f.items[0].ReplyCount, f.total, tt.Texts())
	}

	svc.mu.Lock()
	svc.likeCommentFn = func(context.Context, int64, int64, bool) error { return errors.New("点赞太快了") }
	svc.mu.Unlock()
	bw := &biliWindow{app: a, speed: 1} // the same comments in a window of their own
	panel := bp.commentPanel()
	panel.player = &biliPlayer{owner: bw, comments: f}
	a.biliToggleCommentLike(panel, 501)
	if !f.threads[100].items[0].Liked || !f.items[0].PreviewReplies[0].Liked {
		t.Fatal("the like does not show both in the open thread and folded")
	}
	waitUntil(t, a, tt, "refused", func() bool { return bw.toast == "点赞太快了" })
	if f.threads[100].items[0].Liked || f.items[0].PreviewReplies[0].Liked {
		t.Fatal("still liked once refused")
	}
}
