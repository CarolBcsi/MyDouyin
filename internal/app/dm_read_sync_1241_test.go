package app

import (
	"bytes"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"douyin/internal/dy"
	"github.com/egoist/mygo/ui"
)

// #1241 inbound: when a DM is read on the official Douyin mobile app without
// replying, the next poll's server read_index clears the Desktop red dot,
// tray badge, and persisted dm-unread.json.
func TestDMReadOnPhoneClearsDesktopRedDot(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	a, notices := dmTestApp(t)
	a.settingsFile = file
	t.Cleanup(a.flushDiskWriters)
	tr := &fakeTray{}
	a.newTray = func() (trayHandle, error) { return tr, nil }
	a.setAlwaysShowTray(true)

	now := a.clockNow()
	chat := dy.Chat{
		ID: "c1", ShortID: 11, Peer: dy.User{Name: "小明"}, ReadIndex: 100,
		Msgs: []dy.Message{{Index: 100, Text: "history", Time: now.Add(-time.Hour)}},
	}
	pollTestDMs(t, a, chat)
	if a.dmUnread() != 0 {
		t.Fatalf("baseline unread = %d, want 0", a.dmUnread())
	}

	// Friend sends two messages; server ReadIndex is still 100.
	chat.Msgs = append(chat.Msgs,
		dy.Message{Index: 200, Text: "在吗", Time: now},
		dy.Message{Index: 300, Text: "看下这个", Time: now.Add(time.Second)},
	)
	pollTestDMs(t, a, chat)
	if a.dmUnread() != 2 || len(*notices) != 1 || tr.tip != "MyDouyin (2 条未读私信)" {
		t.Fatalf("after incoming: unread=%d notices=%d tip=%q", a.dmUnread(), len(*notices), tr.tip)
	}

	// User reads the conversation on official mobile app (no reply sent):
	// server advances ReadIndex to 300.
	chat.ReadIndex = 300
	pollTestDMs(t, a, chat)
	if a.dmUnread() != 0 || !bytes.Equal(tr.icon, trayPNG) || tr.tip != "MyDouyin" {
		t.Fatalf("after phone read: unread=%d tip=%q iconEqual=%v", a.dmUnread(), tr.tip, bytes.Equal(tr.icon, trayPNG))
	}

	// Persisted state also stays cleared across restart.
	a.stopDMWatch()
	a.flushDiskWriters()
	b, bNotices := dmTestApp(t)
	b.settingsFile = file
	t.Cleanup(b.flushDiskWriters)
	pollTestDMs(t, b, chat)
	if b.dmUnread() != 0 || len(*bNotices) != 0 {
		t.Fatalf("after restart: unread=%d notices=%d", b.dmUnread(), len(*bNotices))
	}
}

// #1241 inbound: messages read on mobile before Desktop polls (or partially
// read before a newer message arrives) never leave stale red dots.
func TestDMReadOnPhoneBeforePollAndPartialRead(t *testing.T) {
	t.Parallel()
	a, notices := dmTestApp(t)
	now := a.clockNow()
	chat := dy.Chat{
		ID: "c1", ShortID: 11, Peer: dy.User{Name: "小红"}, ReadIndex: 100,
		Msgs: []dy.Message{{Index: 100, Text: "old", Time: now.Add(-time.Hour)}},
	}
	pollTestDMs(t, a, chat)

	// Message arrives and is read on mobile before Desktop's poll runs.
	chat.Msgs = append(chat.Msgs, dy.Message{Index: 200, Text: "already read", Time: now})
	chat.ReadIndex = 200
	pollTestDMs(t, a, chat)
	if a.dmUnread() != 0 || len(*notices) != 0 {
		t.Fatalf("pre-read message caused unread=%d notices=%+v", a.dmUnread(), *notices)
	}

	// Two new unread messages arrive on Desktop.
	chat.Msgs = append(chat.Msgs,
		dy.Message{Index: 300, Text: "one", Time: now.Add(time.Second)},
		dy.Message{Index: 400, Text: "two", Time: now.Add(2 * time.Second)},
	)
	pollTestDMs(t, a, chat)
	if a.dmUnread() != 2 || len(*notices) != 1 {
		t.Fatalf("two unread: unread=%d notices=%d", a.dmUnread(), len(*notices))
	}

	// User reads up to 400 on mobile, then friend immediately sends 500.
	chat.ReadIndex = 400
	chat.Msgs = append(chat.Msgs, dy.Message{Index: 500, Text: "three", Time: now.Add(3 * time.Second)})
	pollTestDMs(t, a, chat)
	if a.dmUnread() != 1 || len(*notices) != 2 || (*notices)[1].Body != "three" {
		t.Fatalf("after partial read: unread=%d notices=%+v", a.dmUnread(), *notices)
	}
}

// #1241 inbound: truncated server message window must not falsely clear
// unread messages when ReadIndex hasn't advanced into the window, yet must
// clear once ReadIndex covers the latest message.
func TestDMReadReconcileTruncatedWindow(t *testing.T) {
	t.Parallel()
	a, _ := dmTestApp(t)
	now := a.clockNow()
	pollTestDMs(t, a)
	chat := dy.Chat{
		ID: "c1", ShortID: 11, ReadIndex: 100,
		Msgs: []dy.Message{
			{Index: 200, Text: "m1", Time: now},
			{Index: 300, Text: "m2", Time: now.Add(time.Second)},
		},
	}
	pollTestDMs(t, a, chat)
	if a.dmUnread() != 2 {
		t.Fatalf("unread = %d, want 2", a.dmUnread())
	}
	// Server returns only the latest message (index 300) with unchanged ReadIndex 100.
	truncated := dy.Chat{
		ID: "c1", ShortID: 11, ReadIndex: 100,
		Msgs: []dy.Message{{Index: 300, Text: "m2", Time: now.Add(time.Second)}},
	}
	pollTestDMs(t, a, truncated)
	if a.dmUnread() != 2 {
		t.Fatalf("truncated window shrank unread to %d, want 2", a.dmUnread())
	}
	// Once phone reads through 300, unread clears to 0.
	truncated.ReadIndex = 300
	pollTestDMs(t, a, truncated)
	if a.dmUnread() != 0 {
		t.Fatalf("after reading all on phone: unread = %d, want 0", a.dmUnread())
	}
}

// #1241 outbound: reading a chat in Desktop (on open, on foreground delivery,
// on refocus, or even for pre-baseline unread chats) calls MarkChatRead
// upstream and deduplicates repeated renders.
func TestDMReadInDesktopSyncsUpstream(t *testing.T) {
	a, _ := dmTestApp(t)
	now := a.clockNow()
	var mu sync.Mutex
	var marked []dy.Chat
	var failNext bool
	a.markDMRead = func(ch dy.Chat) error {
		mu.Lock()
		defer mu.Unlock()
		if failNext {
			failNext = false
			return errors.New("temporary offline")
		}
		marked = append(marked, ch)
		return nil
	}
	markedCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(marked)
	}

	// Pre-baseline chat is already unread on server (ReadIndex 100 < Msg Index 200).
	chat := dy.Chat{
		ID: "c1", ShortID: 42, InboxType: 1, Peer: dy.User{Name: "老王"}, ReadIndex: 100,
		Msgs: []dy.Message{{Index: 200, Text: "before startup", Time: now.Add(-time.Minute)}},
	}
	pollTestDMs(t, a, chat)
	a.openDMs()
	drain(t, a, func() bool { return !a.dmFetching })

	tt := ui.NewTester(func(c *ui.Context) {
		if a.dms != nil {
			a.dmPanel(c, a.dms)
		}
	}, 360, 610)
	tt.Frame()
	if tt.HasText("查看私信不会标为已读") {
		t.Fatal("obsolete unread disclaimer is still rendered")
	}

	// Clicking the chat opens it and dispatches MarkChatRead even though local
	// dmUnread() was 0 (message predated baseline).
	click(t, tt, "老王")
	drain(t, a, func() bool { return a.dmReadBusy == 0 })
	if markedCount() != 1 || marked[0].ID != "c1" || marked[0].LastMsgIndex() != 200 {
		t.Fatalf("open mark calls = %+v", marked)
	}
	if a.dms.chats[a.dms.open].ReadIndex != 200 {
		t.Fatalf("local ReadIndex = %d, want 200", a.dms.chats[a.dms.open].ReadIndex)
	}

	// Re-rendering frames must not re-send duplicate MarkChatRead requests.
	tt.Frame()
	tt.Frame()
	drain(t, a, func() bool { return a.dmReadBusy == 0 })
	if markedCount() != 1 {
		t.Fatalf("duplicate mark calls on frame: %d", markedCount())
	}

	// New message arrives while chat is open in foreground: marks read upstream.
	chat.ReadIndex = 200
	chat.Msgs = append(chat.Msgs, dy.Message{Index: 300, Text: "live msg", Time: now.Add(time.Second)})
	pollTestDMs(t, a, chat)
	drain(t, a, func() bool { return a.dmReadBusy == 0 })
	if a.dmUnread() != 0 || markedCount() != 2 || marked[1].LastMsgIndex() != 300 {
		t.Fatalf("foreground delivery: unread=%d marked=%+v", a.dmUnread(), marked)
	}

	// New message arrives while window is unfocused: stays unread and does NOT
	// mark read upstream until the user returns focus.
	a.awayMainOff = true
	chat.ReadIndex = 300
	chat.Msgs = append(chat.Msgs, dy.Message{Index: 400, Text: "while away", Time: now.Add(2 * time.Second)})
	pollTestDMs(t, a, chat)
	drain(t, a, func() bool { return a.dmReadBusy == 0 })
	if a.dmUnread() != 1 || markedCount() != 2 {
		t.Fatalf("while unfocused: unread=%d marked=%d", a.dmUnread(), markedCount())
	}

	// Transient failure on refocus backs off instead of hammering every frame,
	// and succeeds when explicitly reopened.
	mu.Lock()
	failNext = true
	mu.Unlock()
	a.awayMainOff = false
	tt.Frame()
	drain(t, a, func() bool { return a.dmReadBusy == 0 })
	if a.dmUnread() != 0 || markedCount() != 2 {
		t.Fatalf("after failed refocus mark: unread=%d marked=%d", a.dmUnread(), markedCount())
	}
	// Next frame within cooldown does not retry.
	tt.Frame()
	drain(t, a, func() bool { return a.dmReadBusy == 0 })
	if markedCount() != 2 {
		t.Fatalf("retried during backoff: marked=%d", markedCount())
	}
	// Explicit openChat bypasses backoff and succeeds.
	a.openChat(a.dms, 0)
	drain(t, a, func() bool { return a.dmReadBusy == 0 })
	if markedCount() != 3 || marked[2].LastMsgIndex() != 400 {
		t.Fatalf("explicit retry: marked=%+v", marked)
	}
}
