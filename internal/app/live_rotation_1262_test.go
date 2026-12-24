package app

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	livepkg "douyin/internal/live"
)

func TestLiveRotationGridMenuIndependentAndLifecycle(t *testing.T) {
	t.Parallel()
	env := newMyLiveTestEnv(t)
	a := env.a
	a.switchMode(modeLive)
	a.liveSetLayout(liveLayout1x2)
	a.liveOpenRoomInSlot(0, livepkg.PlatformHuya, "1001", "", "一号直播间", "主播甲", "")
	a.liveOpenRoomInSlot(1, livepkg.PlatformDouyu, "2002", "", "二号直播间", "主播乙", "")
	env.settle()

	l := a.ml
	cell0 := l.cells[0]
	cell1 := l.cells[1]
	if cell0.surface.rotation != &cell0.rotation || cell1.surface.rotation != &cell1.rotation {
		t.Fatalf("expected each cell surface to bind its own rotation state")
	}

	// Find each cell's stage center via its visible fit button or bounds.
	// In 1x2 layout on 1280x800 with sidebar, right-clicking the left and right panes hits cell0 and cell1.
	chooseGridMenu := func(x, y float32, item string) {
		t.Helper()
		env.tt.RightClickAt(x, y)
		env.tt.Frame()
		if !slices.Contains(env.tt.Menu(), tl("镜像与旋转")) {
			t.Fatalf("grid context menu at (%.0f,%.0f) missing %q: %q", x, y, tl("镜像与旋转"), env.tt.Menu())
		}
		if err := env.tt.ChooseMenuItem(tl("镜像与旋转"), item); err != nil {
			t.Fatalf("ChooseMenuItem(%q, %q): %v, menu=%q", tl("镜像与旋转"), item, err, env.tt.Menu())
		}
		env.settle()
	}

	// Rotate and mirror cell 0 via the real grid right-click menu; cell 1 stays upright.
	chooseGridMenu(480, 360, "顺时针旋转 90°")
	chooseGridMenu(480, 360, "水平镜像翻转")
	want0 := orientation{turns: 1, flipV: true} // screen horizontal flip after 90° CW flips picture's V axis
	if got := cell0.rotation.of(cell0.pl.vp); got != want0 {
		t.Fatalf("cell0 orientation = %+v, want %+v", got, want0)
	}
	if got := cell1.rotation.of(cell1.pl.vp); got != (orientation{}) {
		t.Fatalf("cell1 orientation polluted by cell0: %+v", got)
	}

	// Give cell 1 its own distinct rotation (180°).
	chooseGridMenu(1020, 360, "旋转 180°")
	want1 := orientation{turns: 2}
	if got := cell1.rotation.of(cell1.pl.vp); got != want1 {
		t.Fatalf("cell1 orientation = %+v, want %+v", got, want1)
	}

	// Swapping cells preserves each room's orientation even after liveCellStage redraws at the new slotIdx.
	a.liveSwapCells(0, 1)
	env.settle()
	if l.cells[0] != cell1 || l.cells[1] != cell0 {
		t.Fatalf("swapCells did not swap slots")
	}
	if got := cell1.rotation.of(cell1.pl.vp); got != want1 {
		t.Fatalf("cell1 lost orientation after swap: %+v, want %+v", got, want1)
	}
	if got := cell0.rotation.of(cell0.pl.vp); got != want0 {
		t.Fatalf("cell0 lost orientation after swap: %+v, want %+v", got, want0)
	}

	// Reloading the SAME room preserves its orientation across the new player instance.
	oldVP := cell1.pl.vp
	a.liveOpenBroadcastForCell(cell1, liveChanDrag{
		Platform: livepkg.PlatformDouyu,
		RoomID:   "2002",
		Title:    "二号直播间",
		Name:     "主播乙",
	})
	env.settle()
	if cell1.pl.vp == nil || cell1.pl.vp == oldVP {
		t.Fatalf("expected same-room reload to attach a fresh player")
	}
	if got := cell1.rotation.of(cell1.pl.vp); got != want1 {
		t.Fatalf("same-room reload lost orientation: %+v, want %+v", got, want1)
	}

	// Switching to a DIFFERENT room in the same cell resets orientation.
	a.liveOpenBroadcastForCell(cell1, liveChanDrag{
		Platform: livepkg.PlatformDouyu,
		RoomID:   "3003",
		Title:    "三号直播间",
		Name:     "主播丙",
	})
	env.settle()
	if got := cell1.rotation.of(cell1.pl.vp); got != (orientation{}) {
		t.Fatalf("switching to a different room kept old orientation: %+v", got)
	}

	// Reset menu item restores default orientation, and clearRoom() clears orientation.
	chooseGridMenu(1020, 360, "恢复默认方向")
	if got := cell0.rotation.of(cell0.pl.vp); got != (orientation{}) {
		t.Fatalf("恢复默认方向 left %+v", got)
	}
	chooseGridMenu(1020, 360, "逆时针旋转 90°")
	if got := cell0.rotation.of(cell0.pl.vp); got != (orientation{turns: 3}) {
		t.Fatalf("逆时针旋转 90° got %+v", got)
	}
	cell0.clearRoom()
	if cell0.rotation != (videoRotation{}) {
		t.Fatalf("clearRoom did not reset cell.rotation: %+v", cell0.rotation)
	}
}

func TestLiveRotationIndependentWindowPopOutAndDockBack(t *testing.T) {
	env := newMyLiveTestEnv(t)
	a := env.a
	a.switchMode(modeLive)
	a.liveOpenRoomInSlot(0, livepkg.PlatformHuya, "669", "", "独立窗旋转", "主播甲", "")
	env.settle()

	l := a.ml
	cell := l.cells[0]
	cell.rotation.show(rotationTarget{item: cell}, cell.pl.vp)
	cell.rotation.turn(1)

	// detachSurface (used during pop-out and dock-back) must preserve cell.rotation.
	lw := a.livePopOutCell(0)
	if lw == nil || lw.cell != cell {
		t.Fatalf("livePopOutCell failed")
	}
	env.settle()
	if cell.rotation.orientation != (orientation{turns: 1}) {
		t.Fatalf("pop-out wiped cell.rotation: %+v", cell.rotation.orientation)
	}

	// Independent window stage rebinds cell.surface.rotation and exposes 镜像与旋转 in lw.menu.
	wt := ui.NewTester(lw.view, 1080, 680)
	wt.Frame()
	if cell.surface.rotation != &cell.rotation || cell.surface.rotation.of(cell.pl.vp) != (orientation{turns: 1}) {
		t.Fatalf("independent window did not bind preserved rotation: surface=%v orient=%+v", cell.surface.rotation, cell.rotation.of(cell.pl.vp))
	}

	wt.RightClickAt(400, 300)
	wt.Frame()
	if !slices.Contains(wt.Menu(), tl("镜像与旋转")) {
		t.Fatalf("independent window menu missing %q: %q", tl("镜像与旋转"), wt.Menu())
	}
	if err := wt.ChooseMenuItem(tl("镜像与旋转"), "垂直镜像翻转"); err != nil {
		t.Fatalf("ChooseMenuItem(镜像与旋转, 垂直镜像翻转) in independent window: %v, menu=%q", err, wt.Menu())
	}
	wt.Frame()
	want := orientation{turns: 1, flipH: true} // screen vertical flip after 90° CW flips picture's H axis
	if got := cell.rotation.of(cell.pl.vp); got != want {
		t.Fatalf("independent window orientation after mirror = %+v, want %+v", got, want)
	}

	// Docking back to the main grid preserves the orientation set in the independent window.
	lw.dockToMain()
	env.settle()
	if !lw.closed || cell.owner != nil || l.cells[cell.idx] != cell {
		t.Fatalf("dockToMain did not return cell to grid")
	}
	if cell.surface.rotation != &cell.rotation || cell.surface.rotation.of(cell.pl.vp) != want {
		t.Fatalf("dock-back lost orientation: surface=%v orient=%+v, want %+v", cell.surface.rotation, cell.rotation.of(cell.pl.vp), want)
	}
}

func TestLiveRotationPiPBindingAndNoLeakToNonLive(t *testing.T) {
	t.Parallel()
	env := newMyLiveTestEnv(t)
	a := env.a
	a.pages = []*page{stub("推荐", 1)}
	ready(t, a.pages[0].list[0])

	a.switchMode(modeLive)
	a.liveOpenRoomInSlot(0, livepkg.PlatformHuya, "777", "", "小窗旋转", "主播甲", "")
	env.settle()

	cell := a.ml.cells[0]
	cell.rotation.show(rotationTarget{item: cell}, cell.pl.vp)
	cell.rotation.turn(1)
	cell.rotation.mirror(true)
	want := cell.rotation.orientation

	a.liveTogglePip(0)
	pt := newPipTester(a, 480, 270)
	pt.Frame()
	if a.pipVideo.rotation != &cell.rotation {
		t.Fatalf("MyLive PiP did not bind pipVideo.rotation to &cell.rotation: got %p, want %p", a.pipVideo.rotation, &cell.rotation)
	}
	if got := a.pipVideo.rotation.of(cell.pl.vp); got != want {
		t.Fatalf("MyLive PiP orientation = %+v, want %+v", got, want)
	}

	// Switching PiP to non-live mode (Douyin) must clear pipVideo.rotation so live rotation never leaks.
	a.ml.pipSlot = -1
	a.mode = modeDouyin
	pt.Frame()
	if a.pipVideo.rotation != nil {
		t.Fatalf("non-live PiP leaked MyLive pipVideo.rotation: %+v", a.pipVideo.rotation)
	}
}
