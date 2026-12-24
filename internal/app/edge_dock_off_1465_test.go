package app

import (
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// saveShot writes what tt shows to $MYDOUYIN_SHOTS/name.png, to look at.
func saveShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("MYDOUYIN_SHOTS")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

// #1465: the platform icons at the window's left edge come out by default;
// turned off in 设置 → 外观与窗口 they stay away, and the menu at top left
// still switches platforms.
func TestEdgeDockTurnedOffInSettings(t *testing.T) {
	a, tt := allModesApp(t)
	edgeOut(tt)
	if !a.edge.open {
		t.Fatal("the left edge did not bring out the platform icons by default")
	}
	saveShot(t, tt, "1465-default")
	tt.Move(600, 400)
	settleEdge(tt)

	a.openSettings(settingsLook)
	tt.SetSize(1280, 900)
	tt.Frame()
	tt.Wheel(800, 600, 0, 260)
	settleEdge(tt)
	saveShot(t, tt, "1465-settings")
	if err := tt.Click("左边缘弹出平台菜单开关"); err != nil {
		t.Fatal(err)
	}
	a.settingsOpen = false
	tt.Frame()
	edgeOut(tt)
	saveShot(t, tt, "1465-off")
	if _, ok := shownAt(tt, "切换到 "+a.modeTitle(modeHongguo)); ok || a.edge.open {
		t.Fatal("the platform icons still came out with the switch off")
	}

	if err := tt.Click("切换模式"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("切换到 " + a.modeTitle(modeHongguo)); err != nil {
		t.Fatal(err)
	}
	if a.mode != modeHongguo {
		t.Fatalf("the menu at top left went to %v", a.mode)
	}
}

func TestEdgeDockOffSettingPersists(t *testing.T) {
	t.Parallel()
	first := settingsApp(t, `{}`)
	if first.dockOff {
		t.Fatal("off on a first launch")
	}
	if b, err := json.Marshal(first.current()); err != nil || strings.Contains(string(b), "edgeDockOff") {
		t.Fatalf("a first launch saves %s, %v", b, err)
	}
	a := settingsApp(t, `{"edgeDockOff":true}`)
	if !a.dockOff || !a.current().EdgeDockOff {
		t.Fatalf("read back %v, saved %v", a.dockOff, a.current().EdgeDockOff)
	}
}

// The words a user would search for find the switch (#1465).
func TestEdgeDockSettingFound(t *testing.T) {
	a, tt := allModesApp(t)
	a.openSettings(settingsLook)
	for _, q := range []string{"平台菜单", "最左", "左边缘"} {
		a.settingsQuery = q
		tt.Frame()
		if _, ok := tt.Access("左边缘弹出平台菜单开关"); !ok {
			t.Errorf("searching %q does not find the switch", q)
		}
	}
}
