package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
)

// Douyin's live chat follows its latest message, lets a wheel notch scroll up
// from it, and follows again after it is hidden and shown at the end.
func TestDouyinLiveChatWheel(t *testing.T) {
	a := &app{}
	chat := &liveRoomView{room: &dy.Live{WebRID: "1"}, started: time.Now()}
	var id uint64
	say := func(n int) {
		var ms []dy.LiveMessage
		for range n {
			id++
			ms = append(ms, dy.LiveMessage{ID: id, User: "观众", Text: fmt.Sprintf("第 %d 条", id)})
		}
		a.addLiveMessages(chat, &slot{}, ms, time.Now())
	}
	shown := true
	tt := ui.NewTester(func(c *ui.Context) {
		if shown {
			a.liveMessagePanel(c, chat)
		}
	}, 360, 640)
	atEnd := func(when string) {
		t.Helper()
		tt.Frame()
		if chat.scroll.MaxY == 0 || chat.scroll.Y != chat.scroll.MaxY {
			t.Fatalf("%s: chat at %v of %v", when, chat.scroll.Y, chat.scroll.MaxY)
		}
	}
	say(2) // less than the panel holds
	tt.Frame()
	shown = false
	tt.Frame()
	shown = true
	tt.Frame()
	say(60)
	atEnd("messages after the panel came back")

	tt.Move(180, 300)
	tt.Wheel(180, 300, 0, -120)
	tt.Advance(200 * time.Millisecond)
	reading := chat.scroll.Y
	if reading >= chat.scroll.MaxY {
		t.Fatal("wheel stuck at the bottom")
	}
	say(3)
	tt.Frame()
	if chat.scroll.Y != reading {
		t.Fatalf("new messages moved the chat from %v to %v", reading, chat.scroll.Y)
	}
	tt.Scroll(180, 300, 0, chat.scroll.MaxY)
	atEnd("scrolled back down")
	say(3)
	atEnd("messages after scrolling back down")
}
