package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"douyin/internal/dy"
)

// #1525: messages of a 免打扰 chat are in no badge and notify nobody, after a
// restart too. Its row still counts them, and they count again once it is
// no longer muted.
func TestDMMutedChatStaysOutOfBadge1525(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	a, notices := dmTestApp(t)
	a.settingsFile = file
	t.Cleanup(a.flushDiskWriters)
	tr := &fakeTray{}
	a.newTray = func() (trayHandle, error) { return tr, nil }
	a.setAlwaysShowTray(true)
	now := a.clockNow()
	group := dy.Chat{ID: "g", Group: true, Muted: true, Peer: dy.User{Name: "同学群"}}
	friend := dy.Chat{ID: "f", Peer: dy.User{Name: "小明"}}
	pollTestDMs(t, a, group, friend)

	// Only the muted chat has something new.
	group.Msgs = []dy.Message{{Text: "一", Time: now}, {Text: "二", Time: now.Add(time.Second)}}
	pollTestDMs(t, a, group, friend)
	if a.dmUnread() != 0 || len(*notices) != 0 || strings.Contains(tr.tip, "未读") {
		t.Fatalf("muted alone: unread %d, notices %v, tip %q", a.dmUnread(), *notices, tr.tip)
	}
	a.openDMs()
	drain(t, a, func() bool { return !a.dmFetching })
	tt := newTester(a)
	if !tt.HasText("免打扰") || !tt.HasText("2") {
		t.Fatalf("the muted chat's row: %q", tt.Texts())
	}

	// Both have.
	friend.Msgs = []dy.Message{{Text: "在吗", Time: now.Add(2 * time.Second)}}
	group.Msgs = append(group.Msgs, dy.Message{Text: "三", Time: now.Add(3 * time.Second)})
	pollTestDMs(t, a, group, friend)
	if a.dmUnread() != 1 || len(*notices) != 1 || string((*notices)[0].Title) != string(rawStr("小明")) || tr.tip != "MyDouyin (1 条未读私信)" {
		t.Fatalf("both: unread %d, notices %v, tip %q", a.dmUnread(), *notices, tr.tip)
	}

	// Kept across a restart, before the inbox is read again.
	a.stopDMWatch()
	a.flushDiskWriters()
	b, fresh := dmTestApp(t)
	b.settingsFile = file
	t.Cleanup(b.flushDiskWriters)
	w := &dmWatch{}
	b.bindDMAccount(w, "A")
	if w.total != 1 || w.unread["g"] != 3 {
		t.Fatalf("after restart: total %d, unread %v", w.total, w.unread)
	}

	// 免打扰 turned off on the phone: its three count, and it notifies again.
	group.Muted = false
	pollTestDMs(t, b, group, friend)
	if b.dmUnread() != 4 || len(*fresh) != 0 {
		t.Fatalf("unmuted: unread %d, notices %v", b.dmUnread(), *fresh)
	}
	group.Msgs = append(group.Msgs, dy.Message{Text: "四", Time: now.Add(4 * time.Second)})
	pollTestDMs(t, b, group, friend)
	if b.dmUnread() != 5 || len(*fresh) != 1 {
		t.Fatalf("a new one: unread %d, notices %v", b.dmUnread(), *fresh)
	}

	// And on again: gone from the badge at once.
	group.Muted = true
	pollTestDMs(t, b, group, friend)
	if b.dmUnread() != 1 {
		t.Fatalf("muted again: unread %d", b.dmUnread())
	}
}
