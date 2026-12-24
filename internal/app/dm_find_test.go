package app

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
)

func TestDMFind1396(t *testing.T) {
	t.Parallel()
	a, _ := dmTestApp(t)
	ch := dy.Chat{ID: "group", ShortID: 2, Group: true, Peer: dy.User{Name: "旅行群"}}
	for i := range 32 {
		ch.Msgs = append(ch.Msgs, dy.Message{Index: uint64(100 + i), Text: fmt.Sprintf("消息 %d", i)})
	}
	ch.Msgs[1].Sender = dy.User{ID: "u", Name: "小舟", Nickname: "River"}
	ch.Msgs[30].Text = "River 集合地点"
	pollTestDMs(t, a, ch)
	a.openDMs()
	drain(t, a, func() bool { return !a.dmFetching })
	tt := newTester(a)
	tt.Frame()
	click(t, tt, "旅行群")
	d := a.dms
	d.draft = "草稿"
	click(t, tt, "查找聊天内容")
	tt.Type("river")
	tt.Frame()
	if d.find.selected() != 30 || len(d.find.hits) != 2 {
		t.Fatalf("find=%+v", d.find)
	}
	bottom := d.scroll.Y
	click(t, tt, "上一个匹配")
	tt.Frame()
	if d.find.selected() != 1 || d.scroll.Y >= bottom {
		t.Fatalf("previous match %d y=%v bottom=%v", d.find.selected(), d.scroll.Y, bottom)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if d.find.selected() != 30 || d.draft != "草稿" || d.sending {
		t.Fatal("Enter must advance without sending the draft")
	}
	a.fetchEarlierDMs = func(chat dy.Chat, cursor uint64) ([]dy.Message, uint64, error) {
		if chat.ID != ch.ID || cursor != 100 {
			return nil, 0, fmt.Errorf("wrong cursor %d", cursor)
		}
		return []dy.Message{{Index: 99, Text: "分享", Share: dy.Share{ID: "42", Title: "River 日出"}}, ch.Msgs[0]}, 0, nil
	}
	click(t, tt, "加载更早消息")
	drain(t, a, func() bool { return !d.find.busy })
	tt.Frame()
	if len(d.chats[0].Msgs) != 33 || len(d.find.hits) != 3 || d.find.selected() != 0 || !d.find.done {
		t.Fatalf("earlier match: %+v", d.find)
	}
	ch.Msgs = ch.Msgs[28:]
	pollTestDMs(t, a, dy.Chat{ID: "other"}, ch)
	tt.Frame()
	if d.open != 1 || len(d.chats[1].Msgs) != 33 || d.find.selected() != 0 {
		t.Fatal("poll discarded the loaded history")
	}
	click(t, tt, "下一个匹配")
	if d.find.selected() != 2 {
		t.Fatal("next match lost after refresh")
	}
	click(t, tt, "返回私信列表")
	if d.find != nil {
		t.Fatal("search leaked into inbox")
	}
}

func TestPrivateDMFind1396(t *testing.T) {
	t.Parallel()
	ch := dy.Chat{Peer: dy.User{Name: "好友", Nickname: "Alice"}, Msgs: []dy.Message{{Text: "电影"}, {Text: "电影", Mine: true}}}
	f := dmFind{query: "Alice 电影"}
	f.update(&ch, nil, "我")
	if len(f.hits) != 1 || f.selected() != 0 {
		t.Fatal("private nickname also matched my reply")
	}
}
