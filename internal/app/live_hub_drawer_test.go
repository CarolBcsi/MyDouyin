package app

import (
	"slices"
	"testing"
	"time"

	livepkg "douyin/internal/live"
)

// #1105: full screen, the pointer resting at the right edge slides out the
// followed rooms, on air first; a click switches the room on screen without
// leaving full screen, and the list slides back once the pointer leaves it.
// A pointer only crossing the edge leaves it be.
func TestMyLiveFullscreenQuickSwitchDrawer(t *testing.T) {
	t.Parallel()
	env := newMyLiveTestEnv(t)
	a, tt := env.a, env.tt
	a.switchMode(modeLive)
	a.liveSetAllDanmaku(false)
	env.settle()
	l := a.ml
	for _, s := range []struct {
		id, name string
		state    livepkg.LiveState
	}{{"101", "正在看的主播", livepkg.StateLive}, {"202", "下播的主播", livepkg.StateOffline}, {"303", "开播的主播", livepkg.StateLive}} {
		env.backend.statuses["huya:"+s.id] = livepkg.RoomStatus{Platform: livepkg.PlatformHuya, RoomID: s.id, Anchor: s.name, Title: "直播 " + s.id, State: s.state}
		if _, _, err := l.follows.Add(livepkg.Channel{Platform: livepkg.PlatformHuya, RoomID: s.id, Name: s.name, RemarkLocked: true}); err != nil {
			t.Fatal(err)
		}
	}
	a.liveRefreshStatuses()
	env.settle()
	var order []string
	for _, ch := range l.drawerChannels() {
		order = append(order, ch.RoomID)
	}
	if !slices.Equal(order, []string{"101", "303", "202"}) {
		t.Fatalf("drawer order %v, want the rooms on air first", order)
	}

	a.liveOpenRoomInSlot(0, livepkg.PlatformHuya, "101", "", "正在看的主播", "", "")
	env.settle()
	tt.Move(400, 400)
	env.settle()
	if tt.HasText("快速换台") {
		t.Fatal("the drawer showed outside full screen")
	}
	a.liveToggleFullScreen(0)
	env.settle()
	if !a.fullScreen() || tt.HasText("快速换台") {
		t.Fatal("full screen should start with the drawer hidden")
	}

	edge := float32(1360 - 2)
	tt.Move(edge, 400)
	env.settle()
	tt.Move(900, 400)
	env.advance(liveDrawerDwell + 100*time.Millisecond)
	if l.drawer.open {
		t.Fatal("a pointer crossing the edge slid out the drawer")
	}

	tt.Move(edge, 400)
	env.advance(liveDrawerDwell + 300*time.Millisecond) // it waits, then slides in
	if !l.drawer.open || !tt.HasText("快速换台") || !tt.HasText("开播的主播") || !tt.HasText("正在看") {
		t.Fatal("resting at the right edge did not slide out the drawer marking the room on screen")
	}
	if err := tt.Click("开播的主播"); err != nil {
		t.Fatal(err)
	}
	env.settle()
	if cell := l.cells[0]; cell.roomID != "303" || !a.fullScreen() || !l.drawer.open {
		t.Fatalf("after the click: room %q, full screen %v, drawer %v", cell.roomID, a.fullScreen(), l.drawer.open)
	}

	tt.Move(400, 400)
	env.settle()
	if !l.drawer.open {
		t.Fatal("the drawer closed at once, with no grace for a slip of the pointer")
	}
	env.advance(liveDrawerLinger + 300*time.Millisecond)
	if l.drawer.open || tt.HasText("快速换台") {
		t.Fatal("the drawer stayed after the pointer left it")
	}
	if !a.fullScreen() {
		t.Fatal("switching rooms left full screen")
	}
}
