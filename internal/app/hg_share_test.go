package app

import (
	"context"
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
	"douyin/internal/hg"
)

func TestHGShareDetailAndPlayer(t *testing.T) {
	s := hg.Series{ID: "7601365416262257726", Title: "半夏", EpisodeCount: 80}
	a, tt := newHGTestApp(t, &stubHGService{getSeriesFn: func(context.Context, string) (hg.Series, error) { return s, nil }})
	a.switchMode(modeHongguo)
	a.hgOpenDetail(s)
	tt.Frame()
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%v: %q", err, tt.Texts())
		}
		tt.Frame()
	}
	var copied string
	old := copyText
	t.Cleanup(func() { copyText = old })
	copyText = func(text string) error { copied = text; return nil }
	click("分享")
	if !tt.HasText("在抖音模式登录账号后，可一键私信分享给抖音好友") {
		t.Fatal(tt.Texts())
	}
	click("复制分享文案")
	const link = "https://hongguoduanju.com/detail?series_id=7601365416262257726"
	if copied != "《半夏》 全80集\n"+link {
		t.Fatalf("clipboard: %q", copied)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.hgModalOpen() || a.hg.top() == nil {
		t.Fatal("Escape should return to detail")
	}
	a.signedIn = true
	a.hg.shareChats = func() ([]dy.Chat, error) {
		return []dy.Chat{
			{ID: "friend", ShortID: 42, Peer: dy.User{Name: "阿梨"}},
			{ID: "group", ShortID: 43, Peer: dy.User{Name: "追剧小组"}, Group: true},
		}, nil
	}
	var sent string
	a.sendDM = func(ch dy.Chat, text string) (dy.Message, error) { sent = ch.ID + " " + text; return dy.Message{}, nil }
	eps := make([]hg.Episode, 80)
	for i := range eps {
		eps[i] = hg.Episode{ID: fmt.Sprint(i + 1), Index: i + 1}
	}
	a.hgOpenPlayer(s, eps, 4)
	tt.Frame()
	a.hg.player.drawerOpen = false
	tt.Move(360, 420)
	tt.Frame()
	click("分享")
	waitUntil(t, a, tt, "Douyin chats", func() bool { return tt.HasText("阿梨") && tt.HasText("追剧小组") })
	click("搜索朋友")
	tt.Type("梨")
	tt.Frame()
	if tt.HasText("追剧小组") || !tt.HasText("阿梨") {
		t.Fatal(tt.Texts())
	}
	click("发送")
	waitUntil(t, a, tt, "sent", func() bool { return tt.HasText("已发送") })
	if sent != "friend 《半夏》 全80集 · 第 5 集\n"+link {
		t.Fatalf("sent: %q", sent)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	a.hg.player.drawerOpen = true
	tt.Frame()
	a.sendDM = func(ch dy.Chat, text string) (dy.Message, error) { return dy.Message{}, dy.ErrVerify }
	click("分享")
	waitUntil(t, a, tt, "group", func() bool { return tt.HasText("追剧小组") })
	click("搜索朋友")
	tt.Type("小组")
	tt.Frame()
	click("发送")
	waitUntil(t, a, tt, "verify", func() bool { return tt.HasText("请在抖音模式完成身份验证后重试") })
}
