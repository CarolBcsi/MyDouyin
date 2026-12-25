package core

import (
	"testing"
	"time"

	"douyin/internal/dy"
)

// #1525: the phone's 私信 badge adds up each conversation's unread, so one
// muted (免打扰) has none until it no longer is.
func TestDouyinDMInboxMutedHasNoUnread1525(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	api := &fakeDYAPI{chats: []dy.Chat{{ID: "c1"}, {ID: "g1", Group: true, Muted: true}}}
	m := newTestDYMode(t, api, true)
	m.nowFunc = func() time.Time { return now }
	unread := func() [2]int {
		t.Helper()
		inbox, err := m.DMInbox(true)
		if err != nil || len(inbox.Conversations) != 2 {
			t.Fatalf("inbox %+v, %v", inbox, err)
		}
		return [2]int{inbox.Conversations[0].Unread, inbox.Conversations[1].Unread}
	}
	unread()
	for i := range api.chats {
		api.chats[i].Msgs = []dy.Message{{Text: "在吗", Time: now.Add(time.Second)}}
	}
	if got := unread(); got != [2]int{1, 0} {
		t.Fatalf("unread %v, want the muted group's left out", got)
	}
	api.chats[1].Muted = false
	if got := unread(); got != [2]int{1, 1} {
		t.Fatalf("unmuted: unread %v", got)
	}
}
