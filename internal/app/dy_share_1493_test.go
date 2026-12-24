package app

import (
	"errors"
	"image/png"
	"os"
	"testing"
	"time"

	"douyin/internal/dy"
)

// #1493: a share that fails says why under the friend, and offers the link in
// a message, which does not go by Douyin's share panel, or on the clipboard.
func TestShareFailureOffersTheLink1493(t *testing.T) {
	oldCopy := copyText
	defer func() { copyText = oldCopy }()
	copied := ""
	copyText = func(s string) error { copied = s; return nil }

	p := stub("推荐", 1)
	p.list[0].v = dy.Video{ID: "42", Desc: "雪山", Author: "作者"}
	ready(t, p.list[0])
	a := withRoots(&app{pages: []*page{p}, posted: make(chan func(), 8), signedIn: true})
	friend := dy.Sharee{ID: "sec-a", Name: "甲"}
	a.friendsToShare = func() ([]dy.Sharee, error) { return []dy.Sharee{friend, {ID: "sec-b", Name: "乙"}}, nil }
	a.prepareShare = func(dy.Video) error { return nil }
	shareErr := errors.New("没分享出去：分享面板没打开")
	a.sendShare = func(dy.Video, dy.Sharee) error { return shareErr }
	a.fetchDMs = func() ([]dy.Chat, error) {
		return []dy.Chat{{ID: "c-a", Peer: dy.User{ID: "sec-a", Name: "甲"}}}, nil
	}
	texts := make(chan string, 2)
	a.sendDM = func(ch dy.Chat, text string) (dy.Message, error) {
		texts <- ch.ID + " " + text
		return dy.Message{}, nil
	}
	tt := newTester(a)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%s: %v in %q", label, err, tt.Texts())
		}
		tt.Frame()
	}
	click("分享")
	waitFor(t, a, tt, func() bool { return len(a.shareFriends) == 2 })
	tt.Frame()
	click("分享给甲")
	waitFor(t, a, tt, func() bool { return tt.HasText("没分享给甲：没分享出去：分享面板没打开") })
	if out := os.Getenv("DY_SHARE_PNG"); out != "" {
		tt.Advance(time.Second)
		tt.Frame()
		f, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		_ = png.Encode(f, tt.Image())
		f.Close()
	}
	click("复制视频链接")
	if copied != "https://www.douyin.com/video/42" {
		t.Errorf("copied %q", copied)
	}
	click("改发链接")
	waitFor(t, a, tt, func() bool { return a.shared["42|sec-a"] == "done" })
	tt.Frame()
	if got := <-texts; got != "c-a 雪山\nhttps://www.douyin.com/video/42" || tt.HasText("改发链接") || !tt.HasText("已分享") {
		t.Errorf("sent %q; %q", got, tt.Texts())
	}

	// No chat with them yet: it says so rather than sending elsewhere.
	click("分享给乙")
	waitFor(t, a, tt, func() bool { return tt.HasText("改发链接") })
	click("改发链接")
	waitFor(t, a, tt, func() bool { return tt.HasText("没分享给乙：私信里没找到和 乙 的会话") })

	// Signed out, the share asks to sign in.
	shareErr = dy.ErrNeedLogin
	click("分享给乙")
	waitFor(t, a, tt, func() bool { return !a.signedIn })
}

// #1493: Douyin asking for a verification opens it, and says to share again.
func TestShareOpensVerification1493(t *testing.T) {
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, posted: make(chan func(), 8), signedIn: true})
	a.loginOpen, a.login = true, login{verify: true, stop: func() {}}
	a.shareOpen = true
	key := "42|sec-a"
	a.imSendFailed("share", dy.ErrVerify, "分享", func(msg string) { a.shareFailed(key, dy.Sharee{Name: "甲"}, msg) })
	if a.shareFail[key] != "没分享给甲：需要完成验证，验证后请再点分享" || len(a.login.retry) != 1 {
		t.Fatalf("says %q, %d waiting on the verification", a.shareFail[key], len(a.login.retry))
	}
	a.login.retry[0].run()
	if a.shareFail[key] != "没分享给甲：验证已完成，请再点分享" {
		t.Errorf("after it: %q", a.shareFail[key])
	}
}
