package app

import (
	"fmt"
	"testing"
	"time"

	"douyin/internal/dy"
)

func TestDMChatScroll(t *testing.T) {
	t.Parallel()
	a, _ := dmTestApp(t)
	chat := dy.Chat{ID: "chat", ShortID: 1, Peer: dy.User{Name: "Alice"}}
	for i := range 30 {
		chat.Msgs = append(chat.Msgs, dy.Message{Text: fmt.Sprintf("message %d", i)})
	}
	other := dy.Chat{ID: "other", Peer: dy.User{Name: "Bob"}, Msgs: chat.Msgs[:20]}
	pollTestDMs(t, a, chat, other)
	a.openDMs()
	drain(t, a, func() bool { return !a.dmFetching })
	tt := newTester(a)
	tt.Frame()
	checkLatest := func(text string) {
		t.Helper()
		tt.Frame()
		last, ok := tt.Find(text)
		input, found := tt.Find("私信回复内容")
		if !ok || !found || last.H <= 0 || last.Y <= 0 || last.Y+last.H > input.Y || a.dms.scroll.Y != a.dms.scroll.MaxY {
			t.Fatalf("%q outside chat: message=%v input=%v", text, last, input)
		}
	}
	click(t, tt, "Alice")
	checkLatest("message 29")
	tt.SetSize(1100, 620)
	checkLatest("message 29")
	chat.Msgs = append(chat.Msgs, dy.Message{Text: "incoming"})
	pollTestDMs(t, a, other, chat)
	checkLatest("incoming")
	a.sendDM = func(dy.Chat, string) (dy.Message, error) { return dy.Message{Text: "outgoing"}, nil }
	a.dms.draft = "outgoing"
	a.sendDirectMessage(a.dms)
	drain(t, a, func() bool { return !a.dms.sending })
	checkLatest("outgoing")

	last, _ := tt.Find("outgoing")
	old, _ := tt.Find("message 24")
	tt.Scroll(last.X, last.Y-100, 0, -320)
	tt.Frame()
	before, ok := tt.Find("message 24")
	if !ok || before.Y <= old.Y || before.H <= 0 {
		t.Fatalf("wheel did not reveal earlier messages: %v", before)
	}
	chat.Msgs = append(a.dms.chats[0].Msgs, dy.Message{Text: "later", Time: time.Now().Add(time.Second)})
	pollTestDMs(t, a, chat, other)
	tt.Frame()
	if after, ok := tt.Find("message 24"); !ok || before.Y != after.Y {
		t.Fatalf("refresh moved earlier message from %v to %v", before, after)
	}
	click(t, tt, "返回私信列表")
	click(t, tt, "Alice")
	checkLatest("later")
	if !a.openDMNotice("dy-dm:A:other") {
		t.Fatal("notification rejected")
	}
	checkLatest("message 19")
}

func TestDMChatWheel(t *testing.T) {
	t.Parallel()
	a, _ := dmTestApp(t)
	chat := dy.Chat{ID: "group", ShortID: 1, Group: true, Peer: dy.User{Name: "Group"}}
	for i := range 30 {
		chat.Msgs = append(chat.Msgs, dy.Message{Text: fmt.Sprintf("msg %d", i)})
	}
	pollTestDMs(t, a, chat)
	a.openDMs()
	drain(t, a, func() bool { return !a.dmFetching })
	tt := newTester(a)
	tt.Frame()
	click(t, tt, "Group")
	d := a.dms
	d.outgoing = []dmOutgoing{{chat: chat.ID, text: "reply"}}
	tt.Frame()
	last, ok := tt.Find("msg 29")
	if !ok || d.scroll.Y == 0 || d.scroll.Y != d.scroll.MaxY {
		t.Fatal("chat did not open at the bottom")
	}

	// A wheel notch, unlike a precise trackpad scroll, starts moving on the next frame.
	x, y := last.X, last.Y-80
	tt.Move(x, y)
	tt.Wheel(x, y, 0, -120)
	tt.Advance(200 * time.Millisecond)
	reading := d.scroll.Y
	if reading >= d.scroll.MaxY {
		t.Fatal("wheel stuck at the bottom")
	}
	a.dmTextDone(d, chat, "reply", "reply", dy.Message{Text: "reply"}, nil)
	tt.Frame()
	if d.scroll.Y != reading {
		t.Fatalf("send confirmation moved chat from %v to %v", reading, d.scroll.Y)
	}

	// A shorter list clamps the offset. This isn't the user scrolling back down.
	chat = d.chats[d.open]
	short := chat
	short.Msgs = chat.Msgs[12:]
	pollTestDMs(t, a, short)
	for range 3 {
		tt.Frame()
	}
	clamped := d.scroll.Y
	if clamped >= reading || clamped != d.scroll.MaxY {
		t.Fatal("shorter list did not clamp the scroll position")
	}
	pollTestDMs(t, a, chat)
	tt.Frame()
	if d.scroll.Y != clamped {
		t.Fatalf("refresh moved chat from %v to %v", clamped, d.scroll.Y)
	}
	tt.Scroll(x, y, 0, d.scroll.MaxY-2-clamped)
	tt.Frame()
	if d.scroll.Y != d.scroll.MaxY {
		t.Fatal("scrolling down near the end did not resume following")
	}
}

// A window made taller brings the end into view: what comes next shows too.
func TestDMChatFollowsAfterResize(t *testing.T) {
	t.Parallel()
	a, _ := dmTestApp(t)
	chat := dy.Chat{ID: "chat", ShortID: 1, Peer: dy.User{Name: "Alice"}}
	for i := range 30 {
		chat.Msgs = append(chat.Msgs, dy.Message{Text: fmt.Sprintf("message %d", i)})
	}
	pollTestDMs(t, a, chat)
	a.openDMs()
	drain(t, a, func() bool { return !a.dmFetching })
	tt := newTester(a)
	tt.SetSize(1100, 620)
	tt.Frame()
	click(t, tt, "Alice")
	tt.Frame()
	last, _ := tt.Find("message 29")
	tt.Scroll(last.X, last.Y-80, 0, -60)
	tt.Frame()
	if a.dms.scroll.Y >= a.dms.scroll.MaxY {
		t.Fatal("chat did not scroll up")
	}
	tt.SetSize(1100, 760)
	tt.Frame()
	tt.Frame()
	chat.Msgs = append(chat.Msgs, dy.Message{Text: "incoming"})
	pollTestDMs(t, a, chat)
	tt.Frame()
	if a.dms.scroll.Y != a.dms.scroll.MaxY {
		t.Fatalf("new message is below the view: %v of %v", a.dms.scroll.Y, a.dms.scroll.MaxY)
	}
}
