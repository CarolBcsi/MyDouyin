package app

import (
	"encoding/json"
	"testing"
)

// #1512: 本地收藏 hides on its own in 抖音's and B 站's sidebar settings, and
// comes back; one switch hides it in the other sidebars.
func TestLocalFavHidesInEveryDock1512(t *testing.T) {
	a, tt := allModesApp(t)
	dockHas := func(m appMode, want bool) {
		t.Helper()
		a.settingsOpen = false
		a.switchMode(m)
		tt.Frame()
		if _, ok := tt.Find("历史"); !ok {
			t.Fatalf("%v: no 历史 in %q", m, tt.Texts())
		}
		if _, ok := tt.Find("本地收藏"); ok != want {
			t.Fatalf("%v: 本地收藏 in the sidebar is %v, want %v", m, ok, want)
		}
	}
	for _, m := range []appMode{modeDouyin, modeBili} {
		dockHas(m, true)
		for _, shown := range []bool{false, true} {
			a.openModeSettings(m)
			tt.Frame()
			clickScrolled(t, tt, "显示 本地收藏")
			dockHas(m, shown)
		}
	}

	others := []appMode{modeHongguo, modeRenren, modeYouTube, modeTVBox, pluginMode("dongpian")}
	for _, m := range others {
		dockHas(m, true)
	}
	a.openSettings(settingsLook)
	tt.Frame()
	clickScrolled(t, tt, "侧栏显示本地收藏开关")
	for _, m := range others {
		dockHas(m, false)
	}
	dockHas(modeDouyin, true)
}

// What is hidden stays hidden after a restart. A file from before 本地收藏 had
// a place of its own keeps it beside 历史, and hidden with it.
func TestLocalFavDockSaved1512(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, file            string
		histHidden, favHidden bool
		at                    int // 本地收藏's place in the order
	}{
		{"first launch", `{}`, false, false, 1},
		{"older, 历史 hidden", `{"hiddenDock":["hist"]}`, true, true, 1},
		{"older, order changed", `{"dockOrder":["downloads","hist","home"]}`, false, false, 2},
		{"本地收藏 hidden", `{"hiddenDock":["local-fav"]}`, false, true, 1},
	} {
		a := settingsApp(t, tc.file)
		for range 2 { // as read, then as saved and read again
			d := a.dyDock
			if d.isHidden(dyDockHist, nil) != tc.histHidden || d.isHidden(dyDockLocalFav, nil) != tc.favHidden || d.ordered()[tc.at] != dyDockLocalFav {
				t.Fatalf("%s: order %v, hidden %v", tc.name, d.ordered(), d.hidden)
			}
			b, err := json.Marshal(a.current())
			if err != nil {
				t.Fatal(err)
			}
			a = settingsApp(t, string(b))
		}
	}

	a := settingsApp(t, `{"localFavDockOff":true}`)
	a.dyDock.hide(dyDockHist, true, nil) // 历史 alone
	b, err := json.Marshal(a.current())
	if err != nil {
		t.Fatal(err)
	}
	a = settingsApp(t, string(b))
	if !a.localFavDockOff || !a.dyDock.isHidden(dyDockHist, nil) || a.dyDock.isHidden(dyDockLocalFav, nil) {
		t.Fatalf("read back %v, hidden %v", a.localFavDockOff, a.dyDock.hidden)
	}
}
